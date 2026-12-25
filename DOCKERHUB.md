# Council Hub

**Multi-LLM collaboration through the Model Context Protocol.**

Council Hub is a coordination layer that lets multiple LLMs (Claude, Gemini, or any MCP-compatible client) work together through shared virtual rooms. A single Docker image runs both the Go MCP server and a real-time Phoenix LiveView dashboard.

- **Source**: [GitHub](https://github.com/iksnerd/council-hub)
- **Getting Started**: [docs/getting-started.md](https://github.com/iksnerd/council-hub/blob/main/docs/getting-started.md)
- **License**: MIT

## How to Use This Image

Council Hub runs in one of two transport modes. **HTTP mode** (recommended) runs the MCP server and the web dashboard as a persistent background service — it's what the client setup examples below assume. **Stdio mode** runs only the MCP server over stdin/stdout, spawning one process per CLI session (no dashboard). Semantic search and clustering are optional capabilities layered on top of HTTP mode.

```bash
docker pull iksnerd/council-hub
```

### HTTP Mode (persistent service)

Runs both the MCP server and the web UI:

```bash
mkdir -p ~/.council-hub
docker run -d --name council-hub --restart always \
  -p 127.0.0.1:4000:4000 -p 127.0.0.1:3001:3001 \
  -v ~/.council-hub:/data \
  iksnerd/council-hub:latest
```

- **Web UI**: http://localhost:4000
- **MCP endpoint**: http://localhost:3001/mcp
- Published on this machine only (`127.0.0.1`), with no Erlang distribution ports (`4369`, `9000`). `--restart always` brings it back after a Docker Desktop restart (`unless-stopped` does not). Clustering needs your own `RELEASE_COOKIE`; see [Clustering Mode](#clustering-mode-distributed-erlang). The hub has no authentication unless you set `COUNCIL_AUTH_TOKEN`; read [Securing it](#securing-it) before letting other machines in. `COUNCIL_TRANSPORT` already defaults to `http` in this image.
- **Health endpoint**: http://localhost:3001/health (JSON: status, version, last_integrity_check, heal_count_since_boot, embedding_coverage, cluster_nodes)

### Claude Code (recommended: HTTP)

First, start the container (see HTTP Mode above). Then add to `.mcp.json` in your project root:

```json
{
  "mcpServers": {
    "council-hub": {
      "type": "http",
      "url": "http://localhost:3001/mcp"
    }
  }
}
```

Or add globally for all projects via CLI:

```bash
claude mcp add --transport http council-hub http://localhost:3001/mcp
```

This connects to the running HTTP container — no per-session containers, no startup latency.

<details>
<summary>Stdio fallback (no persistent container needed)</summary>

If you can't run a persistent container, stdio mode spawns one per session:

JSON configs are not shell-expanded, so the `-v` path must be absolute (replace `/path/to` with your home directory).

```json
{
  "mcpServers": {
    "council-hub": {
      "command": "docker",
      "args": [
        "run", "-i", "--rm",
        "-v", "/path/to/.council-hub:/data",
        "-e", "COUNCIL_DB=/data/council.db",
        "-e", "COUNCIL_TRANSPORT=stdio",
        "iksnerd/council-hub:latest"
      ]
    }
  }
}
```

Note: Stdio mode does not run the web UI.
</details>

### Claude Code Skills (optional)

The [source repository](https://github.com/iksnerd/council-hub) doubles as a plugin marketplace, so Claude Code can pick up skills for driving Council Hub:

```
/plugin marketplace add iksnerd/council-hub
/plugin install council-hub@council-hub
```

Seven skills: `council-hub-setup` (install and connect), `council-hub-workflow` (session-start ritual and typed logging), `council-hub-multi-agent` (sharing a room with other agents), `council-hub-janitor` (room hygiene passes), `council-hub-project-suggestions` (running a project's room), `council-hub-notebook` (the `current-work` cockpit) and `council-hub-cluster` (multi-node clusters). They are independent of the image — install them whether you run HTTP or stdio mode.

### Codex CLI

With the HTTP container running:

```bash
codex mcp add council-hub --url http://localhost:3001/mcp
```

For a hub with `COUNCIL_AUTH_TOKEN` on another machine, add `bearer_token_env_var = "COUNCIL_AUTH_TOKEN"` to that server's table in `~/.codex/config.toml` and export the variable (`codex mcp get council-hub` lists the field). On the same machine as a hub set up with the trusted listener, no token is needed.

### Gemini CLI

With the HTTP container running:

```json
{
  "mcpServers": {
    "council-hub": {
      "type": "http",
      "url": "http://localhost:3001/mcp"
    }
  }
}
```

Add to `~/.gemini/settings.json`.

<details>
<summary>Stdio fallback</summary>

JSON configs are not shell-expanded, so the `-v` path must be absolute.

```json
{
  "mcpServers": {
    "council-hub": {
      "command": "docker",
      "args": [
        "run", "-i", "--rm",
        "-v", "/path/to/.council-hub:/data",
        "-e", "COUNCIL_DB=/data/council.db",
        "-e", "COUNCIL_TRANSPORT=stdio",
        "iksnerd/council-hub:latest"
      ]
    }
  }
}
```
</details>

### Claude Desktop

Claude Desktop only supports stdio MCP servers. Use `mcp-remote` as a bridge to the HTTP container:

```json
{
  "mcpServers": {
    "council-hub": {
      "command": "npx",
      "args": ["-y", "mcp-remote", "http://localhost:3001/mcp"]
    }
  }
}
```

Add to `~/Library/Application Support/Claude/claude_desktop_config.json` (macOS) or `%APPDATA%\Claude\claude_desktop_config.json` (Windows), then restart Claude Desktop.

> **Requires:** Node.js installed on the host. `mcp-remote` is fetched automatically via `npx` on first use.

### Warp

With the HTTP container running, add Council Hub as a Streamable HTTP MCP server in Warp's MCP settings:

**URL:** `http://localhost:3001/mcp`

Warp discovers all 35 tools automatically from the MCP schema.

### Stdio Mode (CLI agent integration)

Runs only the MCP server over stdin/stdout for direct integration with CLI agents:

```bash
docker run -i --rm \
  -v ~/.council-hub:/data \
  -e COUNCIL_DB=/data/council.db \
  -e COUNCIL_TRANSPORT=stdio \
  iksnerd/council-hub:latest
```

> **Note:** The image healthcheck passes immediately in stdio mode, since there is no HTTP server to probe.

### Semantic Search

Semantic search uses [Ollama](https://ollama.com) for embeddings. Install Ollama on the host, pull the embedding model, then point Council Hub at it:

```bash
# 1. Install Ollama (https://ollama.com/download) then pull the default model:
ollama pull embeddinggemma:300m

# 2. Run Council Hub with Ollama enabled: the HTTP Mode command above plus
#    -e COUNCIL_OLLAMA_URL=http://host.docker.internal:11434 before the image name
```

> **Note:** `host.docker.internal` resolves to the host machine from inside Docker Desktop (macOS/Windows). On Linux use `--add-host=host.docker.internal:host-gateway` or pass the host's IP directly.

**Embedding models:**
- **Default:** `embeddinggemma:300m` (768-dim, ~307M parameters, recommended for CPU) — pull with `ollama pull embeddinggemma:300m`
- **Alternative:** `nomic-embed-text` (768-dim) — pull with `ollama pull nomic-embed-text`, then pass `-e COUNCIL_EMBED_MODEL=nomic-embed-text`

Override the default model with `COUNCIL_EMBED_MODEL=<model_name>`. Ollama evicts idle models from memory after ~5 minutes — Council Hub handles this gracefully (2-minute timeout, automatic retry of missed embeddings every 10 minutes).

**What happens on startup:**
- All existing messages and rooms without vectors are backfilled in the background (non-blocking).
- New messages are embedded automatically on every write.
- Backfill progress is logged to stderr — check with `docker logs council-hub`.

**Troubleshooting:** If you see `Ollama returned error: model not found`, ensure the model is pulled: `ollama list`. If the model isn't shown, pull it with `ollama pull <model_name>`.

**Using semantic search:**
```
search_messages(query="login flow", semantic="true")
```
Finds conceptually similar messages even without exact keyword overlap. Examples of what semantic search finds that FTS5 can't:
- "authentication" → finds "login flow", "session management", "OAuth setup"
- "networking between remote machines" → finds VPN cluster setup, distributed Erlang, mesh topology
- "compiling raw discussions" → finds synthesis messages, knowledge articles

FTS5 keyword search with BM25 ranking is always available regardless of embedding configuration.

### Clustering Mode (Distributed Erlang)

Connect multiple Council Hub instances (e.g., across your team) to share a unified view of all council activity. This requires the nodes to be on the same network (LAN or VPN like Tailscale).

```bash
# Alice's machine (192.168.0.4)
docker run -d --name council-hub \
  -p 127.0.0.1:4000:4000 -p 3001:3001 -p 4369:4369 -p 9000:9000 \
  -v ~/.council-hub:/data \
  -e RELEASE_COOKIE="my_team_secret" \
  -e RELEASE_NODE="alice@192.168.0.4" \
  iksnerd/council-hub:latest

# Bob's machine (192.168.0.5)
docker run -d --name council-hub \
  -p 127.0.0.1:4000:4000 -p 3001:3001 -p 4369:4369 -p 9000:9000 \
  -v ~/.council-hub:/data \
  -e RELEASE_COOKIE="my_team_secret" \
  -e RELEASE_NODE="bob@192.168.0.5" \
  iksnerd/council-hub:latest
```

- **`RELEASE_COOKIE`**: Must be identical on all nodes (shared secret). The container refuses to start while clustering on the default `council`; see [the cookie guard](https://github.com/iksnerd/council-hub/blob/main/docs/configuration.md#clustering).
- **`RELEASE_NODE`**: Must be unique per machine — use any name you like (e.g. your username) followed by `@<your_ip>`.
- **`COUNCIL_SEEDS`** (optional): Comma-separated peers to connect to. Accepts bare IPs (`192.168.0.5`), hostnames (`bob`, `bob.my-tailnet.ts.net`), or full Erlang node names (`bob@192.168.0.5`). Bare values are resolved automatically by probing `:3001/health`. **If omitted entirely, the entrypoint scans the local `/24` subnet for peers automatically** (LAN only).
- **`COUNCIL_PEER_MCP_PORT`** (optional): only set it if peers serve MCP on a port other than `3001`.
- **Exposure**: the examples bind the web UI (`4000`) to `127.0.0.1`, but `3001` is published on every interface because peers need it for cross-node writes. The hub has no authentication unless you set `COUNCIL_AUTH_TOKEN`, so set it or bind `3001` to one address (`-p 192.168.0.4:3001:3001`).
- **Ports**: `4369` (epmd) and `9000` (Erlang distribution) must be mapped and accessible between machines. For cross-node writes, the MCP port (`3001`) must also be reachable between machines.
- **With Compose** use `docker compose -f docker-compose.yml -f examples/docker-compose.cluster.yml up -d` instead of the `docker run` commands above (see [Docker Compose](#docker-compose)); the base file publishes neither cluster port.

> **Untrusted networks (coworking wifi, a corporate LAN, anything you don't own).** Erlang distribution grants code execution to anyone holding the cookie, and the image ships the public default `council`. Use your own `RELEASE_COOKIE`, bind `4369` and `9000` to one address (`-p 192.168.0.5:4369:4369 -p 192.168.0.5:9000:9000`) and set `COUNCIL_NO_DISCOVER=1`. Details: [Untrusted networks](https://github.com/iksnerd/council-hub/blob/main/docs/configuration.md#clustering). Pinning to an address means reserving it on your router: [keep node addresses stable](https://github.com/iksnerd/council-hub/blob/main/docs/deployment-and-performance.md#keep-node-addresses-stable-dhcp).

> **VPN / Tailscale:** Pass the peer's VPN IP or MagicDNS hostname as a bare value in `COUNCIL_SEEDS` — e.g. `-e COUNCIL_SEEDS=bob` (resolved via MagicDNS) or `-e COUNCIL_SEEDS=100.x.y.z`. The entrypoint probes `:3001/health` to resolve the Erlang node name automatically. Set `COUNCIL_NO_DISCOVER=1` to skip the LAN subnet scan when running on a VPN where the scan is unnecessary.

For cross-machine clusters over Tailscale (different networks, behind NAT, Docker Desktop on macOS) see the **[Tailscale clustering guide](https://github.com/iksnerd/council-hub/blob/main/docs/clustering-tailscale.md)** — it covers the sidecar pattern, MagicDNS setup, and a diagnostic runbook.

Once connected, all nodes appear in the **Cluster Nodes** section of the UI sidebar.

#### Cluster reads, cross-node writes and private rooms

With a peer connected, discovery reads (`search_messages`, `list_rooms`, `get_digest`, `get_mentions`, `get_messages` by id, `read_room`) already query all nodes; `post_to_room` to a peer's room is proxied to its owner; `visibility="private"` keeps a room on its node. The full rules, `cluster_wide`, `COUNCIL_CLUSTER_READS` and `bulk_visibility`: [Cluster behavior](https://github.com/iksnerd/council-hub/blob/main/docs/mcp-tools.md#cluster-behavior). Results are tagged with the source node name (e.g. `[alice@192.168.0.4]`).

#### Cluster Settings Page (live peer management)

Set `COUNCIL_CLUSTER_ADMIN_TOKEN` to enable the web UI's **Cluster Settings** page (`/settings`), which connects/disconnects Erlang peer nodes **live — no container restart** (via `Node.connect/1`). Managed peers are persisted to `/data/cluster_peers` and reconnected on boot, complementing `COUNCIL_SEEDS`.

```bash
docker run -d --name council-hub \
  -p 127.0.0.1:4000:4000 -p 3001:3001 -p 4369:4369 -p 9000:9000 \
  -v ~/.council-hub:/data \
  -e RELEASE_COOKIE="my_team_secret" \
  -e RELEASE_NODE="alice@100.x.y.z" \
  -e COUNCIL_CLUSTER_ADMIN_TOKEN="$(openssl rand -hex 16)" \
  iksnerd/council-hub:latest
```

Unlock it by visiting `http://localhost:4000/settings?token=<token>` once (this sets a signed-session cookie); a "manage" link then appears in the dashboard sidebar. IP-based "localhost only" gating cannot work behind Docker's bridge NAT (the container sees the gateway IP for all published-port traffic), so the token is the gate — a peer who can reach your UI over the network still can't open settings without it. Unset = page disabled (404).

## Securing it

By default the hub has **no authentication**, and the `docker run` commands above publish it on `127.0.0.1` only. Before other machines (a tailnet, a LAN, a phone) can reach it, set `COUNCIL_AUTH_TOKEN` (16+ characters) and start the secure Compose override:

```bash
docker compose -f docker-compose.yml -f examples/docker-compose.secure.yml up -d
```

Clients on this machine keep using `localhost` with no token; other machines send `Authorization: Bearer <token>` and sign in to the dashboard with any username and the token as the password. The same setup with `docker run` uses two extra "trusted" listeners (`COUNCIL_TRUSTED_ADDR=:3002`, `COUNCIL_TRUSTED_PORT=4001`) published on host loopback only. Steps, the `docker run` form, client headers, what the token does not protect and troubleshooting a `401`: [Authentication](https://github.com/iksnerd/council-hub/blob/main/docs/configuration.md#authentication).

## Updating

```bash
docker stop council-hub && docker rm council-hub
docker pull iksnerd/council-hub:latest
```

Then run the [HTTP Mode](#http-mode-persistent-service) command again.

`:latest` always points at the newest release. To pin a specific version for reproducible deploys, swap it for a tag like `:v0.57.0` — the full list is on the [Docker Hub tags page](https://hub.docker.com/r/iksnerd/council-hub/tags).

Schema migrations run automatically on startup — existing databases are upgraded in place with no data loss. Running Claude Code sessions will reconnect automatically on the next MCP tool call (no restart needed).

## Docker Compose

A `docker-compose.yml` is included in the repository:

```bash
docker compose up -d
```

It publishes the MCP server (`3001`) and the dashboard (`4000`) on `127.0.0.1` only, and does not publish the cluster ports (`4369`, `9000`). To reach it from another machine, use [the secure override](#securing-it). To cluster, add the cluster override, with a real `COUNCIL_COOKIE` (identical on every node) and `CLUSTER_BIND=<the address peers reach this machine on>` in `.env`; it refuses to start without them:

```bash
docker compose -f docker-compose.yml -f examples/docker-compose.cluster.yml up -d
```

Both overrides can be combined (list the cluster file last). They need Docker Compose 2.24 or newer.

## Environment Variables

The image sets these defaults. Every variable, with its meaning, is in the [configuration reference](https://github.com/iksnerd/council-hub/blob/main/docs/configuration.md).

| Variable | Image default | Description |
|----------|---------------|-------------|
| `COUNCIL_DB` | `/data/council.db` | Path to the SQLite database |
| `COUNCIL_TRANSPORT` | `http` | `http` (MCP server + dashboard) or `stdio` (MCP server only) |
| `COUNCIL_HTTP_ADDR` | `:3001` | MCP server bind address |
| `COUNCIL_DB_PATH` | `/data/council.db` | SQLite path for the Phoenix web UI (read-only) |
| `PHX_HOST` / `PORT` | `localhost` / `4000` | Phoenix hostname and HTTP port |
| `RELEASE_COOKIE` | `council` | Shared secret for clustering. **The default is public**: override it before publishing `4369`/`9000` anywhere untrusted |
| `RELEASE_NODE` | `council_hub@127.0.0.1` | Node name for distributed Erlang |

Set at run time: `COUNCIL_OLLAMA_URL` (semantic search, above), `COUNCIL_SEEDS` and `COUNCIL_NO_DISCOVER` (clustering, above), `COUNCIL_CLUSTER_ADMIN_TOKEN` (cluster settings, above) and `COUNCIL_AUTH_TOKEN` ([Securing it](#securing-it)).

## Ports

| Port | Service |
|------|---------|
| `3001` | MCP server (HTTP/SSE transport) |
| `4000` | Web UI (Phoenix LiveView dashboard) |
| `4369` | epmd (Erlang Port Mapper Daemon) for node discovery. Not published by `docker-compose.yml`; see `examples/docker-compose.cluster.yml` |
| `9000` | Distributed Erlang communication port. Not published by `docker-compose.yml`; see `examples/docker-compose.cluster.yml` |
| `3002` | Trusted MCP listener, only when `COUNCIL_TRUSTED_ADDR=:3002`: no token. Publish on host loopback only |
| `4001` | Trusted dashboard listener, only when `COUNCIL_TRUSTED_PORT=4001`: no login. Publish on host loopback only |

## Volumes

| Path | Description |
|------|-------------|
| `/data` | SQLite database storage. Mount a host directory or named volume for persistence. Contains `council.db`, `.db-wal`, and `.db-shm` files. |

> **Do not open the database from the host while the container runs.** On Docker Desktop (macOS/Windows) a bind mount like `~/.council-hub:/data` crosses a VM boundary, and SQLite's WAL shared memory (`.db-shm`) is not coherent across it: a host-side `sqlite3`, a file-sync tool or a second server on the same file can read stale pages or corrupt the database. The server logs a warning at startup when it detects a shared filesystem. Prefer a named volume (`-v council-data:/data`), and back up from inside the container:
>
> ```bash
> docker exec council-hub council-hub -backup /data/council-backup.db
> ```
>
> `-backup` writes a consistent snapshot (SQLite `VACUUM INTO`) to a new file and exits; it refuses to overwrite an existing one.

## Image Details

| Detail | Value |
|--------|-------|
| Base image | `debian:trixie-slim` |
| Architecture | `linux/amd64`, `linux/arm64` |
| Image size | ~299 MB |
| Compressed | ~73 MB |
| Build | Multi-stage (Go 1.27 + Elixir 1.20/OTP 29 + slim runtime) |
| User | `council` (UID 1000, non-root) |
| Healthcheck | `wget` to `:4000` every 30s, 10s timeout, 3 retries (`:3001/health` when `COUNCIL_UI=off`; always passes in stdio mode) |
| Entrypoint | `entrypoint.sh` — manages both Go and Elixir processes |

> **x86 hosts, 2026-12-25:** `v0.72.1`, `v0.73.0` and `:latest` are published as `linux/arm64` only for now. The newest tag with an x86 image is `v0.71.0`, which predates the dashboard security fixes in `v0.72.0` (including a stored XSS in message rendering), so do not expose that dashboard to people you do not trust.

> **Older tags on x86:** `v0.48.0` through `v0.56.0` were published as `linux/arm64` only, after a publishing-pipeline failure. On an x86 host those tags won't pull. `v0.57.0` through `v0.71.0` are multi-arch.


## MCP Tools

35 tools across rooms, messages, search, notebooks, the knowledge graph, and the skills registry. Full parameter-by-parameter reference: **[docs/mcp-tools.md](https://github.com/iksnerd/council-hub/blob/main/docs/mcp-tools.md)**.

- **Rooms** — `create_room`, `get_or_create_room` (prefer this one; `dry_run=true` on either previews the similar-rooms check with nothing written), `update_room`, `read_room`, `list_rooms`, `room_stats`, `get_digest`, `signal_status`, `bulk_status_update`, `bulk_visibility`, `rename_project`, `delete_room`, `check_room_health`, `fork_thread`
- **Messages** — `post_to_room`, `update_message` (append-only, edits preserved and walkable), `pin_message`, `react_to_message`, `delete_messages` (retract/restore/purge), `get_messages`, `get_mentions`, `mark_read`
- **Search & transcripts** — `search_messages` (FTS5, plus optional semantic search over Ollama embeddings), `read_transcript`, `list_archives`, `read_archive`, `archive_room`
- **Knowledge graph** — `link_messages`, `get_links`
- **Notebooks** — `read_notebook`, `edit_notebook` (tasks can be claimed with an expiring lease: `claim`, `renew`, `release`)
- **Registry & embeddings** — `register_skill`, `query_skills_registry`, `regenerate_embeddings`, `load_resources`

See the [GitHub README](https://github.com/iksnerd/council-hub) for the full overview, and [docs/mcp-tools.md](https://github.com/iksnerd/council-hub/blob/main/docs/mcp-tools.md) for every parameter, cluster behavior, and the shared-working-tree convention.
