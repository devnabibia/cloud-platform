use std::collections::{HashMap, HashSet};
use std::sync::{Arc, Mutex};
use std::{io::Write, os::unix::fs::OpenOptionsExt};
use std::{env, process::Command, thread, time::{Duration, Instant, SystemTime, UNIX_EPOCH}};

#[derive(serde::Deserialize)]
struct Workload { id: String, image: String, port: u16, host_port: u16, #[serde(default)] team: String, #[serde(default)] volume: String, #[serde(default)] env: HashMap<String, String> }

fn docker(args: &[&str]) -> Result<String, String> {
    let o = Command::new("docker").args(args).output().map_err(|e| e.to_string())?;
    if o.status.success() {
        Ok(String::from_utf8_lossy(&o.stdout).into_owned())
    } else {
        Err(String::from_utf8_lossy(&o.stderr).trim().to_string())
    }
}

/// id -> container state, only for containers this node owns.
fn retry_delay(attempt: u32) -> Duration {
    let exponent = attempt.saturating_sub(1).min(4);
    Duration::from_secs((5u64 << exponent).min(60))
}

fn normalize_state(state: &str) -> &'static str {
    match state {
        "running" => "running",
        "created" => "created",
        "exited" | "dead" => "exited",
        "restarting" => "pending",
        _ => "error",
    }
}

fn running(node: &str) -> Result<HashMap<String, String>, String> {
    let filter = format!("label=ncp.node={node}");
    let out = docker(&["ps", "-a", "--filter", &filter, "--format", "{{.Label \"ncp.id\"}} {{.State}}"])?;
    Ok(out.lines().filter_map(|l| l.split_once(' '))
        .map(|(id, state)| (id.to_string(), normalize_state(state).to_string()))
        .collect())
}

/// Convert the API's name:/container/path syntax into a Docker named-volume mount.
fn volume_mount(team: &str, volume: &str) -> Option<(String, String)> {
    if volume.is_empty() { return None; }
    let (name, target) = volume.split_once(':')?;
    let owner = if team.is_empty() { "admin" } else { team };
    Some((format!("ncp-vol-{owner}-{name}"), target.to_string()))
}

fn start(node: &str, w: &Workload) -> Result<String, String> {
    // Remove a stopped/failed prior instance before recreating the desired workload.
    // The caller only invokes start for workloads not currently running.
    let name = format!("ncp-{}", w.id);
    let _ = docker(&["rm", "-f", &name]);
    // One bridge network per team; Docker blocks traffic between bridges.
    let net = if w.team.is_empty() { "ncp-admin".to_string() } else { format!("ncp-team-{}", w.team) };
    if docker(&["network", "inspect", &net]).is_err() {
        if let Err(e) = docker(&["network", "create", &net]) {
            docker(&["network", "inspect", &net]).map_err(|_| e)?;
        }
    }
    let id = format!("ncp.id={}", w.id);
    let owner = format!("ncp.node={node}");
    let ports = format!("{}:{}", w.host_port, w.port);
    let mut a = vec!["run", "-d", "--network", &net, "--name", &name, "--label", &id, "--label", &owner,
        "--restart", "unless-stopped", "--memory", "512m", "--memory-swap", "512m",
        "--cpus", "1", "--pids-limit", "256", "--ulimit", "nofile=1024:2048", "--init",
        "--cap-drop", "ALL", "--security-opt", "no-new-privileges"]; // Docker applies its default seccomp profile unless overridden.
    if w.host_port != 0 { a.extend(["-p", &ports]); }
    let mount = volume_mount(&w.team, &w.volume);
    let mount_arg = mount.as_ref().map(|(name, target)| format!("{name}:{target}"));
    if let Some(ref spec) = mount_arg { a.extend(["-v", spec]); }

    // A private, unique file keeps values out of the process list. Never set
    // them on the Docker CLI's own environment (for example, DOCKER_HOST).
    let stamp = SystemTime::now().duration_since(UNIX_EPOCH)
        .map_err(|e| e.to_string())?.as_nanos();
    let path = env::temp_dir().join(format!("ncp-{}-{}-{stamp}.env", std::process::id(), w.id));
    let text: String = w.env.iter().map(|(k, v)| format!("{k}={v}\n")).collect();
    let write_result = std::fs::OpenOptions::new().write(true).create_new(true).mode(0o600).open(&path)
        .and_then(|mut f| f.write_all(text.as_bytes()));
    if let Err(e) = write_result {
        let _ = std::fs::remove_file(&path);
        return Err(e.to_string());
    }
    let file = path.to_string_lossy().into_owned();
    a.extend(["--env-file", &file, &w.image]);
    let result = docker(&a);
    let _ = std::fs::remove_file(&path);
    result
}

/// Last lines of stdout and stderr, capped so a sync stays small.
fn tail(id: &str) -> String {
    let name = format!("ncp-{id}");
    match Command::new("docker").args(["logs", "--tail", "100", &name]).output() {
        Ok(o) => {
            let text = [o.stdout, o.stderr].concat();
            let start = text.len().saturating_sub(8000);
            String::from_utf8_lossy(&text[start..]).into_owned()
        }
        Err(e) => e.to_string(),
    }
}

fn main() {
    let get = |k: &str| env::var(k).unwrap_or_else(|_| panic!("{k} is required"));
    let (url, token, node) = (get("CONTROL_URL"), get("NODE_TOKEN"), get("NODE_NAME"));
    let http = ureq::AgentBuilder::new().timeout(Duration::from_secs(10)).build();
    let errors: Arc<Mutex<HashMap<String, String>>> = Arc::default();
    let retries: Arc<Mutex<HashMap<String, (Instant, u32)>>> = Arc::default();
    let starting: Arc<Mutex<HashSet<String>>> = Arc::default();
    loop {
        match running(&node) {
            Err(e) => eprintln!("docker: {e}"),
            Ok(have) => {
                let mut status = have.clone();
                status.extend(errors.lock().unwrap().clone());
                let res = http.post(&format!("{url}/agent/{node}/sync"))
                    .set("Authorization", &format!("Bearer {token}"))
                    .send_json(&status)
                    .map_err(|e| e.to_string())
                    .and_then(|r| r.into_json::<Vec<Workload>>().map_err(|e| e.to_string()));
                match res {
                    Err(e) => eprintln!("sync: {e}"),
                    Ok(want) => {
                        let desired: HashSet<String> = want.iter().map(|w| w.id.clone()).collect();
                        for id in have.keys().filter(|id| !desired.contains(*id)) {
                            if let Err(e) = docker(&["rm", "-f", &format!("ncp-{id}")]) { eprintln!("rm: {e}"); }
                        }
                        errors.lock().unwrap().retain(|id, _| desired.contains(id));
                        retries.lock().unwrap().retain(|id, _| desired.contains(id));
                        let logs: HashMap<&str, String> = want.iter()
                            .filter(|w| have.contains_key(&w.id))
                            .map(|w| (w.id.as_str(), tail(&w.id)))
                            .collect();
                        if let Err(e) = http.post(&format!("{url}/agent/{node}/logs"))
                            .set("Authorization", &format!("Bearer {token}"))
                            .send_json(&logs) { eprintln!("logs: {e}"); }
                        for w in want.into_iter().filter(|w| have.get(&w.id).map(|state| state != "running" && state != "pending").unwrap_or(true)) {
                            let due = retries.lock().unwrap().get(&w.id)
                                .map(|(at, _)| *at <= Instant::now()).unwrap_or(true);
                            if !due || !starting.lock().unwrap().insert(w.id.clone()) { continue; }
                            let (node, starting, errors, retries) =
                                (node.clone(), starting.clone(), errors.clone(), retries.clone());
                            thread::spawn(move || {
                                match start(&node, &w) {
                                    Ok(_) => {
                                        errors.lock().unwrap().remove(&w.id);
                                        retries.lock().unwrap().remove(&w.id);
                                    }
                                    Err(e) => {
                                        eprintln!("start {}: {e}", w.id);
                                        let _ = docker(&["rm", "-f", &format!("ncp-{}", w.id)]);
                                        errors.lock().unwrap().insert(w.id.clone(), "error".into());
                                        let mut retry = retries.lock().unwrap();
                                        let attempt = retry.get(&w.id).map(|(_, count)| count.saturating_add(1)).unwrap_or(1);
                                        retry.insert(w.id.clone(), (Instant::now() + retry_delay(attempt), attempt));
                                    }
                                }
                                starting.lock().unwrap().remove(&w.id);
                            });
                        }
                    }
                }
            }
        }
        thread::sleep(Duration::from_secs(5));
    }
}

#[cfg(test)]
mod tests {
    use super::{normalize_state, retry_delay, volume_mount};

    #[test]
    fn persistent_volume_mount_preserves_container_path() {
        assert_eq!(volume_mount("blue", "db:/var/lib/postgres"), Some(("ncp-vol-blue-db".into(), "/var/lib/postgres".into())));
    }

    #[test]
    fn admin_volumes_have_valid_names() {
        assert_eq!(volume_mount("", "cache:/cache"), Some(("ncp-vol-admin-cache".into(), "/cache".into())));
    }

    #[test]
    fn empty_volume_is_omitted() {
        assert_eq!(volume_mount("blue", ""), None);
    }

    #[test]
    fn retry_backoff_is_bounded() {
        assert_eq!(retry_delay(1), std::time::Duration::from_secs(5));
        assert_eq!(retry_delay(2), std::time::Duration::from_secs(10));
        assert_eq!(retry_delay(3), std::time::Duration::from_secs(20));
        assert_eq!(retry_delay(4), std::time::Duration::from_secs(40));
        assert_eq!(retry_delay(5), std::time::Duration::from_secs(60));
        assert_eq!(retry_delay(100), std::time::Duration::from_secs(60));
    }

    #[test]
    fn stopped_containers_are_classified_for_reconciliation() {
        assert_eq!(normalize_state("running"), "running");
        assert_eq!(normalize_state("exited"), "exited");
        assert_eq!(normalize_state("dead"), "exited");
        assert_eq!(normalize_state("restarting"), "pending");
        assert_eq!(normalize_state("paused"), "error");
    }
}