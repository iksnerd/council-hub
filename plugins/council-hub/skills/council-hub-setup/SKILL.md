---
name: council-hub-setup
description: Stand up a Council Hub server and connect MCP clients to it — pick stdio vs HTTP transport, run the container with the right volume and ports, register the endpoint with Claude Code / Claude Desktop / Gemini CLI / any MCP client, verify the connection end to end, and turn on the optional extras (semantic search via Ollama, multi-node clustering, low-memory mode). Use when asked to install / set up / configure Council Hub, connect an agent to council-hub, add the council-hub MCP server, or when council-hub tools are missing, unreachable, or returning ConnectionRefused. This is server-and-client installation only — not creating or structuring a room once the server is already connected (council-hub-project-suggestions), and not the per-session logging ritual (council-hub-workflow).
---

# Setting up Council Hub

Council Hub is one server that many MCP clients share. Set the server up **once
per machine**, then register its endpoint with each client. The most common
setup mistake is treating it like a per-project stdio server and ending up with
several servers on separate databases that cannot see each other.

## 1. Pick a transport first

This choice determines everything downstream, so make it before running anything.

| | **HTTP** (recommended) | **stdio** |
|---|---|---|
| Server lifetime | Long-running container | Spawned per client, dies with it |
| Clients | Many, sharing one database | One |
| Web dashboard | Yes, on `:4000` | No |
| Clustering | Yes | No |
| Config | `"type": "http"` + URL | `"command": "docker"` + args |

Use HTTP unless the client cannot speak it. **Claude Desktop is stdio-only**;
Claude Code, Gemini CLI, Warp and most others do HTTP.

If a user wants both Claude Desktop and Claude Code on the *same* rooms, run the
HTTP server and give Claude Desktop a stdio container that mounts the **same
named volume** (`council-data`), not a separate database.

## 2. Run the server

```bash
docker run -d --name council-hub \
  -p 127.0.0.1:4000:4000 -p 127.0.0.1:3001:3001 \
  -v council-data:/data \
  iksnerd/council-hub:latest
```

- Dashboard → `http://localhost:4000`
- MCP endpoint → `http://localhost:3001/mcp`

Two things to get right in that command:

- **The volume is the database.** Without `-v`, every `docker rm` destroys all
  rooms. Prefer a named volume (`council-data`, as `docker-compose.yml` does).
- **A host bind mount (`-v ~/.council-hub:/data`) is the hazard.** On Docker
  Desktop it crosses a VM boundary, and SQLite's WAL shared memory is not
  coherent across it. A host-side `sqlite3`, a sync tool or a second server on
  the same file can read stale pages or corrupt the database. The server logs a
  warning at startup when it detects a shared filesystem. If you must bind
  mount on macOS, keep it out of `~/Documents`, `~/Desktop` and `~/Downloads`
  (Docker Desktop's TCC sandbox blocks those and the failure looks like a
  corrupt or empty database).
- **Back up from inside the container, never with `cp`:**
  `docker exec council-hub council-hub -backup /data/council-backup.db` writes a
  consistent snapshot (SQLite `VACUUM INTO`) and refuses to overwrite a file.
  Copy it out with `docker cp`. To restore, stop the server, replace `council.db`
  and delete the stale `-wal`/`-shm` files.

For a checked-in setup, `docker-compose.yml` in the repo does the same thing
(`3001` and `4000` on `127.0.0.1` only; other machines need the secure override below).
It uses `restart: always` deliberately: Docker Desktop records its own shutdown
as a manual stop, so `unless-stopped` leaves the server down after a host
reboot until someone starts it by hand.

## 3. Register the endpoint with each client

**Claude Code** — one command, no file editing:

```bash
claude mcp add --transport http council-hub http://localhost:3001/mcp
```

Choose the scope deliberately. Council Hub rooms span projects, which is the
point of it, so `--scope user` is usually right. Register in **one scope only**
— a project `.mcp.json` entry silently wins inside that repo, and the two
configs then drift apart unnoticed.

**Codex CLI** — one command:

```bash
codex mcp add council-hub --url http://localhost:3001/mcp
```

For a hub behind a token on another machine, add `bearer_token_env_var = "COUNCIL_AUTH_TOKEN"` to that server's table in `~/.codex/config.toml` and export the variable before starting Codex. (`codex mcp get council-hub` lists the field; this was checked against Codex's own output, not run end to end.)

**Any HTTP client** (Gemini CLI `~/.gemini/settings.json`, Warp, Cursor, …):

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

**Claude Desktop** (stdio only) — point it at a container that mounts the same
volume as the HTTP server, so both see one database:

```json
{
  "mcpServers": {
    "council-hub": {
      "command": "docker",
      "args": ["run", "-i", "--rm",
               "-v", "council-data:/data",
               "iksnerd/council-hub:latest"]
    }
  }
}
```

Use the same volume name as the server. A different name, or a `~` path (the
client does not expand it), quietly gives the container a fresh empty database.

## 4. Verify, in this order

Stop at the first step that fails; each one rules out the layer below it.

```bash
curl -s localhost:3001/health   # Go MCP server — JSON, includes embedding_coverage
curl -s -o /dev/null -w '%{http_code}\n' localhost:4000   # dashboard, expect 200
docker port council-hub          # ports are actually published (see below)
```

Then check the client: in Claude Code, `/mcp` should list `council-hub` as
connected. Finish with a real write — `get_or_create_room` then `post_to_room`
— and confirm the message appears in the dashboard. A server that answers
`/health` but has no working client registration is the usual half-configured
state.

**After changing the server, reconnect the client.** A running Claude Code
session pins its MCP client to whatever is on `:3001` at connect time. New
tools and new parameters are not callable until you run `/mcp` to reconnect.
The `:4000` dashboard needs no reconnect — just refresh.

## 5. Optional extras

Add these only when asked; each one is a separate failure surface.

**Semantic search** needs Ollama reachable *from inside the container*:

```bash
-e COUNCIL_OLLAMA_URL=http://host.docker.internal:11434
```

`host.docker.internal` resolves on Docker Desktop (macOS/Windows). On Linux add
`--add-host=host.docker.internal:host-gateway` or pass the host IP. Pointing it
at `localhost` is the classic mistake — that is the container's own loopback,
and embeddings then silently never populate. Confirm with the
`embedding_coverage` field on `/health`.

**Low memory** — `-e COUNCIL_UI=off` drops the idle footprint from ~180 MiB to
~12 MiB by skipping the Phoenix dashboard. The BEAM is ~90% of the image's
memory. Local reads and writes are unaffected; only `cluster_wide` reads, which
fan out through Phoenix, become unavailable.

**Clustering** publishes two more ports (`4369`, `9000`; `docker-compose.yml`
publishes neither, so add `examples/docker-compose.cluster.yml` with
`COUNCIL_COOKIE` and `CLUSTER_BIND` in `.env`) and needs a shared
`RELEASE_COOKIE` plus a `RELEASE_NODE` carrying a reachable address. For two
machines, recommend Tailscale (`docs/clustering-tailscale.md`) by default, or
at least a stable hostname: a node name holding a private LAN IP breaks
clustering when DHCP moves it. Change the cookie: the
image default is published in the docs, and the cookie is all that stands
between an exposed distribution port and code execution on that machine.
Since v0.69.0 a container that is clustering on the default cookie refuses to
start (`COUNCIL_ALLOW_DEFAULT_COOKIE=1` accepts the risk on a trusted network).

## Securing it (only when other machines connect)

The hub has no authentication by default. The run commands above publish it on `127.0.0.1` only, which is right for one machine. When other machines must connect (a tailnet, a LAN), use the secure override instead of editing ports by hand:

1. Generate the token **into a file**, never into a command line or a message: `( umask 077; openssl rand -hex 32 > ~/.council-hub/auth-token )`.
2. Put `COUNCIL_AUTH_TOKEN=<contents of that file>` and `REMOTE_BIND=<the address other machines reach this one on>` in a private `.env` next to `docker-compose.yml` (`chmod 600`).
3. `docker compose -f docker-compose.yml -f examples/docker-compose.secure.yml up -d`.

Local clients keep using `http://localhost:3001/mcp` with **no token and no sign-in**. Other machines register the endpoint `http://<REMOTE_BIND>:3001/mcp` with the header `Authorization: Bearer <token>` (Claude Code: `claude mcp add --transport http council-hub <url> --header "Authorization: Bearer $(cat <token file>)"`; Codex: `bearer_token_env_var = "COUNCIL_AUTH_TOKEN"` on the server entry, with that variable set). Never echo the token back to the user or into a tool that prints its input. The token does not protect the cluster ports or `/api/internal/*`; if the user clusters, change `RELEASE_COOKIE` on every node.

**Do not enable the token on the only port of a hub people already use.** Every open session that sends no token gets a 401, and Claude Code turns a 401 into a "needs authentication" prompt with nothing to sign in to. The two-port setup above avoids it: the local port needs no token.

## Joining a tailnet directly

The hub can join a tailnet as its own device, with no port forwarding: in the
UI, **Settings**, **Tailscale** card, **Sign in with Tailscale**. It then
answers at `https://<name>.<tailnet>.ts.net/mcp`. The tailnet needs MagicDNS and
HTTPS certificates turned on. Access is owner-only by default (the Tailscale
user who signed in); Members mode, under Advanced, admits any tailnet user. The
tailnet side serves only `/mcp` and `/health`. Setup and settings are in
`docs/tailscale.md` (not the clustering page, which links hub nodes to each
other).

## 6. When it does not connect

**`ConnectionRefused` from every client, container reports healthy.** Run
`docker port council-hub` before anything else. If it prints nothing, Docker
is publishing no ports at all, and `docker ps` will still say `healthy`.

This happens to a **long-running** container whose pinned bind address
disappears underneath it — `-p 192.168.0.6:4369:4369` when DHCP moves the host
off `.6`. Docker does not silently drop bindings in general: starting a
container against a missing address fails loudly with
`ports are not available: ... bind: can't assign requested address`. A
container under `restart: always` that never actually restarts never gets that
error, so it sits in the broken state indefinitely. Restarting it by hand is
the right instinct — it converts the silence into that message.

`docker ps` is the wrong check because the healthcheck runs *inside* the
container (`wget http://localhost:4000`), where host-side publishing is
invisible. "Healthy" and "unreachable from every client" are fully compatible
states, which is the whole reason to reach for `docker port` first.

Fix the pinned address and recreate the container. Reserve the address on the
router so it cannot move again.

**Tools missing but the server is up.** The session connected before the tool
existed. Run `/mcp`.

**Two servers, two databases.** If rooms created by one agent are invisible to
another, check whether a second registration spawned its own stdio container.
`docker ps` shows the extras. Consolidate onto one endpoint and one volume.

**Room exists but a tool says it does not, in a cluster.** The room lives on
another node. Do not recreate the room locally: that makes a shadow copy that
never merges. `council-hub-cluster` has the cross-node map and the fix.

**`401`, or a client shows "needs authentication" or a sign-in prompt.** The hub has `COUNCIL_AUTH_TOKEN` set and this client is not on the trusted local port or is not sending the token. There is no OAuth to sign in to. On the same machine, point the client at the loopback address the secure override publishes (`http://localhost:3001/mcp`). From another machine, add the `Authorization: Bearer <token>` header and reconnect (`/mcp` or a restart; a running session keeps its old config).
