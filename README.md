# Cloud platform (v0.1)

## Deploy (Linux server with Docker, DNS pointing at it)
    printf 'DOMAIN=cloud.example.com\nAPI_TOKEN=%s\nNODE_TOKEN=%s\n' $(openssl rand -hex 24) $(openssl rand -hex 24) > .env
    chmod 600 .env
    docker compose up -d --build

## Use
    cd cli && npm install && npm run build
    export NCP_URL=https://cloud.example.com API_TOKEN=...   # from .env
    node ncp.js deploy nginx:1.27 8081:80
    node ncp.js ls

## Dashboard
Open https://your-domain and paste the API token. Logs show the last 100 lines
(up to 8000 bytes) and may contain secrets your apps print.

## Users and teams
With the admin API_TOKEN:

    node ncp.js user-add amina web     # token is shown once
    node ncp.js user-rm amina

Users see and manage only their team's workloads, in the CLI or dashboard.
Each team has its own Docker network per node (no networking across nodes) and may
run TEAM_QUOTA workloads (default 10, set in .env), each capped at 512 MB and 1 CPU.
Teams still share the host kernel, and published ports are reachable by everyone.
Containers created by an older version keep their old network: delete and redeploy.

## Storage
    node ncp.js deploy nginx:1.27 8081:80 site:/usr/share/nginx/html

A volume belongs to your team, survives delete and redeploy, and stays on one node.
If that node is down, the workload waits for it. No size limit, backups or delete
command: remove with `docker volume rm` on the node.

## Environment variables
    node ncp.js deploy postgres:16 0:0 db:/var/lib/postgresql/data db.env

db.env holds KEY=value lines, such as POSTGRES_PASSWORD=... The API shows values
as ***, but they are stored unencrypted in the state file and visible to anyone
with Docker access on the node. Apps may print them in logs.

## Extra nodes
Build ./agent on the node, run it with CONTROL_URL=https://..., a unique NODE_NAME,
NODE_TOKEN and the Docker socket mounted.

## Limits
- All nodes share one token; teams are not strong sandboxes: trusted users and nodes only.
- The agent has the Docker socket, which is root on that host.
- Published ports are public and can bypass ufw. Use a cloud firewall.
- A node cut off for 30s has its workloads rescheduled, so they can run twice.
- State is a JSON file; back up the data volume. Single control plane.
- Not included: quotas, billing, networking, VMs.
