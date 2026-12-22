type Workload = { id: string; image: string; host_port: number; node: string; status: string };
const el = (id: string) => document.getElementById(id)!;
const input = (id: string) => el(id) as HTMLInputElement;
let selected = "";
input("token").value = sessionStorage.getItem("token") ?? "";

async function call(path: string, method = "GET", body?: unknown): Promise<any> {
  const res = await fetch(path, {
    method,
    headers: { Authorization: `Bearer ${input("token").value}` },
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json();
  if (!res.ok) throw new Error(data.error ?? res.statusText);
  return data;
}

function button(label: string, action: () => unknown) {
  const b = document.createElement("button");
  b.textContent = label;
  b.onclick = () => run(action);
  return b;
}

async function refresh() {
  if (!input("token").value) return;
  const list: Workload[] = await call("/v1/workloads");
  el("list").replaceChildren(...list.map((w) => {
    const li = document.createElement("li");
    li.textContent = `${w.image} · ${w.status} · ${w.node || "no node"} · port ${w.host_port || "none"} `;
    li.append(
      button("Logs", () => { selected = w.id; el("title").textContent = `Logs: ${w.image} (${w.id})`; }),
      button("Delete", async () => { if (confirm(`Delete ${w.image}?`)) await call(`/v1/workloads/${w.id}`, "DELETE"); }),
    );
    return li;
  }));
  if (selected && list.some((w) => w.id === selected))
    el("logs").textContent = (await call(`/v1/workloads/${selected}/logs`)).logs || "No logs yet.";
}

async function run(action: () => unknown) {
  try { await action(); await refresh(); el("msg").textContent = ""; }
  catch (e) { el("msg").textContent = (e as Error).message; }
}

el("connect").onclick = () => run(() => sessionStorage.setItem("token", input("token").value));
el("deploy").onclick = () => run(async () => {
  const [host_port, port] = (input("ports").value || "0:0").split(":").map(Number);
  await call("/v1/workloads", "POST", { image: input("image").value.trim(), host_port, port, volume: input("volume").value.trim(),
    env: Object.fromEntries(input("env").value.split("\n").filter((l) => l.includes("=")).map((l) => [l.slice(0, l.indexOf("=")), l.slice(l.indexOf("=") + 1)])), });
});
setInterval(() => run(() => {}), 5000);
run(() => {});
