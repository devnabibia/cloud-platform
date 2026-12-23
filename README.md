# Nabibia Cloud Platform

A self-hostable container deployment control plane built with Go, Rust and TypeScript. The control service exposes a small workload API, Rust agents reconcile workloads on Docker nodes, and the browser console provides deployment and log visibility.

> **Project status:** early-stage MVP. This repository is not yet a hardened public multi-tenant cloud. Read the security notes before exposing it to the internet or running untrusted workloads.

## What is included

- Go control plane with bearer-token authentication, team-scoped workloads and PostgreSQL-backed state (with JSON-file fallback for development).
- Rust node agent that polls the control plane, starts/stops Docker containers and forwards recent logs.
- TypeScript CLI for deployments and team-user administration.
- Browser console for deployments, workload status, filtering and logs.
- Docker Compose setup with Caddy-managed HTTPS.
- Team workload quotas and per-team Docker bridge networks.
- API security headers, bounded agent log ingestion and validated node status reports.
- Separate liveness and readiness probes, plus graceful control-plane shutdown.
- Stale node heartbeats are pruned and the in-memory node registry has a fixed capacity.
- Aggregate workload overview endpoint with team-scoped counts.
- Bounded platform audit history for workload and user administration, available only to the platform admin.

## Architecture

```text
Browser / ncp CLI
       |
       | HTTPS + bearer token
       v
Caddy -> Go control plane -> persistent state
                ^
                | node heartbeat / desired state / logs
                |
          Rust node agent
                |
             Docker
                |
          workloads
```

## Quick start (Linux host with Docker Compose)

1. Point a DNS A/AAAA record for your chosen hostname at the server.
2. Create a private environment file:

```bash
cat > .env <<EOF
DOMAIN=cloud.example.com
API_TOKEN=$(openssl rand -hex 32)
NODE_TOKEN_NODE_1=$(openssl rand -hex 32)
TEAM_QUOTA=10
EOF
printf 'NODE_TOKENS={"node-1":"%s"}\n' "$NODE_TOKEN_NODE_1" >> .env
chmod 600 .env
```

3. Start the control plane, Caddy and the first agent:

```bash
docker compose up -d --build
docker compose logs -f
```

4. Open `https://cloud.example.com` and connect with the `API_TOKEN` value from your private `.env` file.

For a durable deployment, configure `DATABASE_URL` with a PostgreSQL connection string and keep `SECRET_ENCRYPTION_KEY` in a protected secret store. Generate the key with `openssl rand -hex 32`; back it up separately from the database. The control plane imports existing JSON state into PostgreSQL on first startup when the database is empty.

The first agent is configured as `node-1`. Every agent must have its own unique token. The control plane reads the `NODE_TOKENS` JSON map; add a new node by generating a fresh token, adding its node-name/token pair to that map, and starting its agent with the matching `NODE_TOKEN` and unique `NODE_NAME`. Restart the control plane after changing the map. Never reuse a node token. Keep the Docker socket private.

## CLI

Requires Node.js 20 or newer.

```bash
cd cli
npm ci
npm run build
export NCP_URL=https://cloud.example.com
export API_TOKEN='your-platform-token'

node ncp.js ls
node ncp.js deploy nginx:1.27 8081:80
node ncp.js deploy postgres:16 5432:5432 db:/var/lib/postgresql/data postgres.env
node ncp.js rm WORKLOAD_ID
node ncp.js users
node ncp.js user-add amina web
node ncp.js user-rm amina
```

A team user receives a token once at creation. Store it securely. The user can see and manage only workloads belonging to their team. The platform admin token can administer all teams.

For a workload without a published port, use `0:0`. For a persistent named volume, use `volume-name:/container/path`. Environment files use one `KEY=value` per line.

## Configuration

| Variable | Required | Purpose |
| --- | --- | --- |
| `DOMAIN` | Yes for Compose | Public hostname used by Caddy |
| `API_TOKEN` | Yes | Platform administrator token (minimum 24 characters) |
| `NODE_TOKENS` | Yes | JSON map of node names to unique agent tokens (minimum 24 characters each) |
| `TEAM_QUOTA` | No | Maximum workloads per team; defaults to 10 |
| `STATE_FILE` | No | JSON fallback state path; defaults to `state.json` |
| `DATABASE_URL` | No | PostgreSQL connection URL; enables database-backed state |
| `SECRET_ENCRYPTION_KEY` | Required for PostgreSQL and encrypted workload env values | 32-byte key encoded as 64 hexadecimal characters |
| `ADDR` | No | HTTP listen address; defaults to `:8080` |
| `CONTROL_URL` | Agent | Control-plane URL reachable by the node |
| `NODE_NAME` | Agent | Unique node identifier |

## Persistent volume backups and recovery

Named Docker volumes are local to the node that owns them. Back them up regularly and copy the resulting archives off the node. Stop or quiesce the workload before taking a backup if the application requires a consistent on-disk snapshot.

Back up one platform volume (replace the name with the actual Docker volume, for example `ncp-vol-blue-db`):

```bash
mkdir -p ./backups
sh scripts/backup-docker-volume.sh ncp-vol-blue-db ./backups
```

Restore an archive into an existing volume only after stopping the workload and verifying the archive. Restore overlays the volume contents; it does not delete files absent from the archive. The command requires an explicit confirmation:

```bash
CONFIRM_RESTORE=YES sh scripts/restore-docker-volume.sh ncp-vol-blue-db ./backups/ncp-vol-blue-db-YYYYMMDDTHHMMSSZ.tar.gz
```

Keep backups encrypted and off-host. Test restores on a separate volume before relying on them. These scripts back up Docker volume files; they do not provide application-aware database snapshots, cross-node replication, or automatic recovery.

For PostgreSQL, use a regular database-native backup (for example `pg_dump --format=custom "$DATABASE_URL" > cloud-platform.dump`) and test restoration with `pg_restore`. Keep database backups and `SECRET_ENCRYPTION_KEY` in separate protected locations; an encrypted state backup is unusable without its original key.

## Development and tests

Control plane:

```bash
cd control
sh ./build-ui.sh
go test ./...
go vet ./...
```

CLI:

```bash
cd cli
npm ci
npm run build
```

Agent:

```bash
cd agent
cargo check --locked
```

## Security and operational limitations

This MVP requires trusted operators and trusted tenants. In particular:

- The agent mounts the Docker socket. A compromised agent or workload with a Docker-socket path can gain host-level control. Never mount the socket into tenant containers.
- Workloads run with all Linux capabilities dropped, `no-new-privileges`, Docker default seccomp, a 512 MiB memory/swap ceiling, one CPU, a 256-process limit, a bounded file-descriptor limit and an init process. These defaults improve containment but do not provide VM-grade isolation. Docker bridge networks reduce direct cross-team reachability; published host ports may be internet-accessible, so use host/cloud firewalls.
- The API token is a bearer credential. Use HTTPS, keep it out of source control and rotate it if exposed. The browser stores the token in tab-scoped session storage.
- Each node has a distinct bearer token; the control plane binds that credential to the node name, preventing one enrolled node from impersonating another. Agent sync accepts only known lifecycle states, node identifiers are validated, and each forwarded log entry is limited to 64 KiB. These limits reduce accidental or malformed payloads; they are not a substitute for tenant isolation.
- Workload environment variables are encrypted with AES-256-GCM before state is written to PostgreSQL or the JSON fallback. Set `SECRET_ENCRYPTION_KEY` to 64 hex characters (32 random bytes). Keep a protected backup: losing the key makes stored workload environment values unrecoverable. Existing plaintext values are encrypted on the next successful state save.
- Set `DATABASE_URL` to use PostgreSQL; the control plane creates its single-row state table automatically and imports existing JSON state on first startup. Without it, JSON-file storage remains available for local development. PostgreSQL improves durability but is not yet a high-availability architecture; configure backups and test restores.
- The agent detects stopped containers and retries failed starts with bounded backoff (5–60 seconds). Stateless workloads can be reassigned to a live node after a heartbeat expires; this is best-effort reconciliation, not exactly-once scheduling.
- Named Docker volumes are local to their original node and are pinned there. If that node is permanently lost, the volume data is not failed over or restored automatically. Back up volume data and plan recovery before using stateful workloads.
- Node loss, duplicate execution, port collisions and persistent-volume recovery still need production-grade orchestration and safeguards before handling important workloads.
- There is no billing, subscription management, image registry, VM provisioning, managed Kubernetes, automatic backups, usage metering or SLA in this MVP.

## License

No license has been declared yet. All rights remain with the repository owner until a license is added.

---

Developed by **Nabibia Systems**.
