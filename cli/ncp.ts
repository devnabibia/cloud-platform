import { readFileSync } from "node:fs";

const url = process.env.NCP_URL ?? "http://localhost:8080";
const token = process.env.API_TOKEN;

async function call(method: string, path: string, body?: unknown) {
  const res = await fetch(url + path, {
    method,
    headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json();
  if (!res.ok) throw new Error(data.error ?? res.statusText);
  return data;
}

// KEY=value per line; blank lines and # comments are skipped.
function parseEnv(text: string) {
  const lines = text.split(/\r?\n/).filter((l) => l.trim() && !l.startsWith("#"));
  return Object.fromEntries(lines.map((l) => {
    const i = l.indexOf("=");
    if (i < 1) throw new Error("env file lines must be KEY=value");
    return [l.slice(0, i), l.slice(i + 1)];
  }));
}

async function main() {
  const [cmd, arg, ports, volume, envFile] = process.argv.slice(2);
  if (cmd === "ls") console.table(await call("GET", "/v1/workloads"));
  else if (cmd === "deploy" && arg) {
    const [host_port, port] = (ports ?? "0:0").split(":").map(Number);
    console.log(await call("POST", "/v1/workloads", { image: arg, host_port, port, volume: volume === "-" ? "" : volume, env: envFile ? parseEnv(readFileSync(envFile, "utf8")) : undefined }));
  } else if (cmd === "rm" && arg) console.log(await call("DELETE", `/v1/workloads/${encodeURIComponent(arg)}`));
  else if (cmd === "users") console.log(await call("GET", "/v1/users"));
  else if (cmd === "user-add" && arg && ports) console.log(await call("POST", "/v1/users", { name: arg, team: ports }));
  else if (cmd === "user-rm" && arg) console.log(await call("DELETE", `/v1/users/${encodeURIComponent(arg)}`));
  else console.log("usage: ncp ls | deploy <image> [host:container|0:0] [volume:/path|-] [env-file] | rm <id> | users | user-add <name> <team> | user-rm <name>");
}

main().catch((e) => { console.error(e.message); process.exit(1); });
