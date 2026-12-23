type Workload = { id:string; image:string; host_port:number; node:string; status:string; volume:string };
type Overview = { workloads:number; running:number; pending:number; errors:number; nodes:number };
const $ = (id:string) => document.getElementById(id)!;
const input = (id:string) => $(id) as HTMLInputElement;
const area = (id:string) => $(id) as HTMLTextAreaElement;
let workloads:Workload[] = [];
let overview:Overview = {workloads:0,running:0,pending:0,errors:0,nodes:0};
let selected = "";
let token = sessionStorage.getItem("ncp_token") ?? "";
input("token").value = token;

function message(text:string, bad=false) {
  const box=$("message"); box.textContent=text; box.classList.toggle("hidden",!text);
  box.classList.toggle("error",bad);
}
async function api(path:string, method="GET", body?:unknown):Promise<any> {
  const response=await fetch(path,{method,headers:{Authorization:"Bearer "+token,"Content-Type":"application/json"},body:body===undefined?undefined:JSON.stringify(body)});
  const data=await response.json().catch(()=>({error:"Unexpected server response"}));
  if(!response.ok) throw new Error(data.error ?? response.statusText);
  return data;
}
function parseEnv(raw:string):Record<string,string> {
  const result:Record<string,string>={};
  for(const line of raw.split(/\r?\n/)) {
    const trimmed=line.trim(); if(!trimmed||trimmed.startsWith("#")) continue;
    const at=line.indexOf("="); if(at<1) throw new Error("Environment lines must use KEY=value");
    const key=line.slice(0,at).trim(), value=line.slice(at+1);
    if(!/^[A-Za-z_][A-Za-z0-9_]{0,63}$/.test(key)||/[\r\n\0]/.test(value)) throw new Error("Invalid environment variable: "+key);
    if(Object.keys(result).length>=50) throw new Error("Maximum 50 environment variables");
    result[key]=value;
  }
  return result;
}
function statusClass(status:string) {
  const safe=status.toLowerCase();
  return ["running","error","pending","exited","created"].includes(safe)?safe:"pending";
}
function render() {
  const query=input("filter").value.trim().toLowerCase();
  const visible=workloads.filter(w=>(w.image+" "+w.id+" "+w.node+" "+w.status).toLowerCase().includes(query));
  $("total").textContent=String(overview.workloads);
  $("running").textContent=String(overview.running);
  $("pending").textContent=String(overview.pending);
  $("errors").textContent=String(overview.errors);
  $("nodes").textContent=String(overview.nodes);
  const body=$("list"); body.replaceChildren();
  for(const w of visible) {
    const tr=document.createElement("tr");
    const name=document.createElement("td"); name.textContent=w.image; const id=document.createElement("span"); id.className="sub"; id.textContent=w.id; name.append(id);
    const state=document.createElement("td"); const badge=document.createElement("span"); badge.className="status "+statusClass(w.status);
    const dot=document.createElement("i"); dot.className="dot"; badge.append(dot,document.createTextNode(w.status||"unknown")); state.append(badge);
    const node=document.createElement("td"); node.textContent=w.node||"Awaiting node";
    const port=document.createElement("td"); port.textContent=w.host_port?String(w.host_port):"—";
    const actions=document.createElement("td"); actions.className="actions";
    const logs=document.createElement("button"); logs.textContent="Logs"; logs.onclick=()=>run(()=>showLogs(w));
    const del=document.createElement("button"); del.textContent="Delete"; del.className="danger"; del.onclick=()=>run(async()=>{if(confirm("Delete workload "+w.image+"?")){await api("/v1/workloads/"+encodeURIComponent(w.id),"DELETE");if(selected===w.id){selected="";$("logs").textContent="Workload deleted."}}});
    actions.append(logs,del); tr.append(name,state,node,port,actions); body.append(tr);
  }
  $("empty").classList.toggle("hidden",visible.length!==0);
}
async function showLogs(w:Workload) {
  selected=w.id; $("log-title").textContent="Logs · "+w.image;
  const result=await api("/v1/workloads/"+encodeURIComponent(w.id)+"/logs");
  $("logs").textContent=result.logs||"No logs available yet.";
}
async function refresh() {
  if(!token) return;
  const [list,stats]=await Promise.all([api("/v1/workloads"),api("/v1/overview")]);
  workloads=list;overview=stats;
  render();
  if(selected) {const current=workloads.find(w=>w.id===selected);if(current) await showLogs(current);else selected="";}
}
async function run(action:()=>Promise<unknown>|unknown) {
  try { await action(); message(""); }
  catch(e) { message((e as Error).message,true); if((e as Error).message==="unauthorized"){disconnect();} }
}
function disconnect() {
  token="";sessionStorage.removeItem("ncp_token");input("token").value="";
  $("workspace").classList.add("hidden");$("auth-panel").classList.remove("hidden");
  $("connection").textContent="Not connected";workloads=[];selected="";message("Disconnected.");
}
$("connect").addEventListener("click",()=>{token=input("token").value.trim();if(!token){message("Enter an access token.",true);return;}sessionStorage.setItem("ncp_token",token);run(async()=>{await refresh();$("auth-panel").classList.add("hidden");$("workspace").classList.remove("hidden");$("connection").textContent="Connected";message("");});});
$("deploy").addEventListener("click",()=>run(async()=>{
  const image=input("image").value.trim();if(!image) throw new Error("Enter a container image.");
  const ports=(input("ports").value.trim()||"0:0").split(":");
  if(ports.length!==2||ports.some(p=>!/^(0|[1-9][0-9]{0,4})$/.test(p))) throw new Error("Ports must use host:container format.");
  const [host_port,port]=ports.map(Number);
  if((host_port===0)!==(port===0)||host_port>65535||port>65535) throw new Error("Use 0:0 for no published port or valid ports from 1 to 65535.");
  await api("/v1/workloads","POST",{image,host_port,port,volume:input("volume").value.trim(),env:parseEnv(area("env").value)});
  input("image").value="";area("env").value="";await refresh();message("Workload submitted. It will appear as its node starts it.");
}));
$("refresh").addEventListener("click",()=>run(refresh));
$("disconnect").addEventListener("click",disconnect);
input("filter").addEventListener("input",render);
if(token) { $("auth-panel").classList.add("hidden");$("workspace").classList.remove("hidden");input("token").value=token;$("connection").textContent="Restoring session";run(refresh); }
setInterval(()=>{if(token)run(refresh);},10000);