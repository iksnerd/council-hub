# Changelog

All notable changes to Council Hub are documented here.

Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Versioning: [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.73.0] - 2026-12-25

### Security
- `golang.org/x/net` 0.62.0 to 0.64.0 (GO-2026-7051, excessive CPU use in `net/http`).

### Changed
- `search_messages` looks further when keywords find fewer than 5 messages: by meaning when an embedder is configured, else by any word when nothing matched. The extra rows are labelled; `semantic=false` turns this off.
- `read_transcript` and the `read_notebook` project timeline stop at 60,000 characters, keeping the newest (a delta read keeps the oldest and continues from there), and say how to read the rest.
- `get_mentions` clamps a `limit` above 100 to 100 instead of falling back to 20.
- `list_rooms` describes its structured output fields.
- Packages: `tailscale.com` 1.106.8, `github.com/coder/websocket` 1.8.17, `phoenix_live_view` 1.2.18, `lazy_html` 0.1.17, `mdex` 0.16.0 (its parser is now the separate `mdex_native` 0.5).

### Fixed
- A filtered semantic search (`room_id`, `project`, `author`, type, tags, time) no longer drops matches. The filters now apply inside the vector search, not to the nearest candidates from the whole ledger.
- `search_messages` with `semantic=true` and `cluster_wide=true` honours `summary_only` and the 300-character snippet limit instead of returning full bodies.
- A semantic search with no embedder configured returns a readable error instead of a protocol error.
- `read_notebook` outlines list in-flight rooms before tasks, so a cut cannot drop them. A `level=N` read that would pass the size cap shortens task labels to 150 characters and lists paused rooms by name first. The truncation notice no longer suggests arguments the call already used.

## [0.72.1] - 2026-12-22

Carries everything under 0.72.0, which was tagged but published no Docker image: CI stopped on a lint finding in a test.

## [0.72.0] - 2026-12-22

### Security
- Dashboard dependencies with published advisories are updated: `phoenix_live_view` 1.2.16 to 1.2.17 (EEF-CVE-2026-134907, -147458, -144882) and `plug` 1.20.6 to 1.21.0 (EEF-CVE-2026-155471).
- The dashboard renders markdown with MDEx instead of the retired Earmark (EEF-CVE-2026-48591, stored XSS, no fix). The HTML sanitizer still runs on the output. Raw HTML in a message now always shows as text. Bare `www.` addresses and email addresses become links, tables no longer need a leading pipe, and fenced code carries `class="language-x"`.

### Added
- The server instructions list the tools needed to close a thread.
- A truncated `read_notebook` outline also sets `_meta` on the tool result: `truncated`, `omitted_chars` and `cap`. It is absent when nothing was cut, and the text, including its notice, is unchanged.
- `pin_message` takes an optional `mode`: `pin`, `unpin` or `toggle` (default, the old behaviour). `pin` on an already-pinned message reports "already pinned" and `unpin` on an unpinned one reports "not pinned"; neither flips the state. The state check and the write share one lock. On a peer-owned room only `toggle` is forwarded; `pin` and `unpin` return an error that nothing was changed, because the forwarded call carries no mode.
- `read_room(include_last_n)` marks the pinned message with `[pinned]` in its header, as transcripts mark pins.
- `get_messages` accepts `message_id` as a singular alias for `message_ids` (merged when both are given), including on the cluster-wide path.
- `search_messages` takes `tags`: a JSON array or one comma-separated string of message-level tags (the `post_to_room` `tags`, not room tags). A message matches only if it carries all of them, and only whole tags match (`meta-feedback` does not find `meta-feedback-old`). It works alone as the only filter, on the keyword, semantic and cluster-wide paths. A peer on an older version ignores the filter, so its rows are filtered on the receiving node with a warning that its list may be incomplete.

### Changed
- The session-start line in the server instructions, `council://guide`, `docs/getting-started.md` and the council-hub skills now reads `read_notebook(notebook_id=current-work, status=open, level=1, limit=25)`. Without `limit` the cockpit read about 58 KB on a large `current-work`; `limit` keeps the most recent entries after the status filter, and the guide says to raise it.
- Tool and parameter descriptions are about 1,500 characters shorter, with no schema change.
- `read_notebook`'s empty-result message names the filters the call applied (`status=open, search=..., owner=...`, plus `project`, `entry_id`, `overdue`, `limit`) instead of a fixed "(status/project/entry_id)".
- `list_rooms` structured output now matches its description: rows are compact by default (`updated` is left out) and carry full metadata only with `verbose=true`. This applies to local and cluster-wide reads.
- `read_room` on a room owned by a peer node now returns the same orientation as a local room: the pinned message and the latest two live messages per type, read from the owner through the existing `read_transcript` cluster call (no new endpoint), with the same bound as the local path. If the owner is unreachable or an older peer's reply does not decode, it keeps the metadata-only text and adds one line saying why.
- The "similar room" hint on `create_room` and `get_or_create_room` scores by rarity instead of a flat 2 per shared tag. Tags and words are weighted by an inverse frequency over the active rooms, so two generic shared tags (`ios`, `feedback`) no longer trip it. A word shared with the candidate's id counts up to 2.0, one shared with its description up to 1.5, and a shared project adds 0.5 only when something else already matched. Candidates are no longer limited to the same project: a room under a different project needs 4.5 instead of 3. Project names are compared without case or punctuation. Results are ordered by score, then id. The hint's wording and when it fires are unchanged.

### Fixed
- The request log never named the tool of a `tools/call`, so those requests were logged as a bare method. The line now carries `tool=<name>`, and so does the warning for a failed call. Arguments are not logged.
- `council://guide` named a feedback room, `council-hub-mcp-feedback`, that does not exist. It now says to find the inbox with `list_rooms(tag=meta-feedback)` and names `meta-feedback` as the room.
- `get_messages` by id no longer reports an id as plainly "Not found" when a peer did not answer. If a peer was unreachable, errored, or is known but not connected, the text says "not on this node; N peer(s) unreachable, so it may live there". With every peer answering, the text is unchanged.
- `update_room` on a room owned by a peer node answered "room not found". It now forwards to the owner like `post_to_room`, `pin_message` and `signal_status`, over a new internal endpoint (`/api/internal/update_room`): the owner applies the whole patch with its own rules, and the reply names the node. In a batch (`room_ids`, `where_project`) local rooms are patched here, peer rooms are forwarded one by one, and a summary lists patched here, patched on peers and failed. An owner that is not connected, or runs an older release without the endpoint, is reported as "nothing was changed". `visibility=private` is forwarded and applied on the owner, which makes the room node-local there; the reply says so.

## [0.71.0] - 2026-12-05

### Added
- `post_to_room` notes each mentioned name that this node has never seen (no `get_mentions` call, no cursor, no post under that name, compared without case). Mentions to names that never poll are dead letters; in the live ledger only 2 agents ever acked one. The post itself is unchanged.
- `signal_status(resolved)` notes when the room has no live synthesis (a head, not retracted). The status change still goes through. 26 of 335 resolved rooms in the live ledger had none.
- `get_or_create_room` notes, when it creates a room with no `repo`, that `{sha:...}` refs will not link to commits and how to set one. 32% of rooms had no repo.
- `create_room` gives the same no-repo note, and `bulk_status_update(resolved)` lists the rooms it resolved without a live synthesis (first 10, then a count).

### Changed
- `post_to_room` notes when the author name differs only in case from one that already has posts on this node (`Claude` after `claude`), so mentions and cursors do not fragment across spellings. Stored authors are never rewritten, and a spelling that already exists gets no note.
- Dependencies: `golang.org/x/net`, `x/crypto`, `x/text` and `filippo.io/edwards25519` are bumped past 13 published advisories. `govulncheck` on the shipped binary found none of them reachable.
- Every tool now carries MCP annotations: 13 reads are marked read-only, nine that can delete or overwrite (`delete_room`, `delete_messages`, `edit_notebook`, `update_room` and others) are marked destructive, the rest are marked additive, and all are marked closed-world. Before, clients saw every tool as destructive and open-world, and could prompt on `read_room` as if it might delete. A test pins the table, so a new tool must be classified.
- Tool descriptions are about 45% shorter (the prose in `tools/list` went from about 56,000 to about 31,000 characters, roughly 5k tokens less per session). History, jargon and text that repeated the server instructions were removed; the rules were kept. A test caps the total, and no single tool may exceed 4,500 characters. Shared wording (`cluster_wide`, `author`, `agent`) now comes from one place, and list parameters other than `tags` and `mentions` say only "JSON array." The full quoting rule stays on `tags` and `mentions`.
- Descriptions now say which tool to use when several overlap (`read_room`, `get_messages`, `read_transcript`; `update_room`, `bulk_visibility`, `signal_status`).
- The Knowledge Linter's `needs-synthesis` flag now ignores a synthesis that was retracted or revised away, the same notion of live the new resolve note uses. A room whose only synthesis was retracted gets flagged.

### Fixed
- `check_room_health` advertised a `limit` parameter that its handler never read. The parameter is gone.
- The `get_digest` description said the brief form has no topic; it carries a 60-character one.
- A pin forwarded to an owner node on the previous release for a message id it does not have used to end in a raw `sql: no rows in result set`; it now says the message id was not found on the owning node.

### Docs
- Each repeated topic now has one owner and the other pages link to it: environment variables and authentication in `docs/configuration.md`, cluster reads in `docs/mcp-tools.md`, the first-run command in the README (copies elsewhere are byte-identical). About 110 net lines of duplicated text are gone.
- Wrong examples fixed: JSON configs now use an absolute path for the data volume, the cluster `docker run` examples bind the UI to loopback, `COUNCIL_COOKIE` is explained as compose-only, the dead `COUNCIL_EMBED_BACKFILL_INTERVAL` block is gone, and the `v0.28.0` image pins are `latest`. Version badges, the README's What's New, the file maps and the env var tables are brought up to date, and `tailscale.md`, `clustering-tailscale.md` and `gateways.md` are linked from the README.

### Tests
- `POST /api/internal/ack_mentions` has handler-level tests for a wrong or empty secret (403, nothing changed), unknown ids (nothing changed) and mixed ids (only stored ones acked).

## [0.70.2] - 2026-12-05

### Fixed
- The server instructions in 0.70.1 glued two conventions onto one line (a missing newline) and still let the cluster-read note run past the 2048-byte cap a gateway applies. The notebook, digest and meta-feedback lines were shortened, with no change to what they ask, and the cluster-read note now ends inside the cap. Two tests cover it: one checks each key line ends before byte 2000, one checks one convention per line.
- The instructions now say how to quote list parameters (`tags`, `mentions`): a bare word is not valid JSON and the client rejects the call before the hub sees it, with an error that does not name the field.

## [0.70.1] - 2026-12-05

### Changed
- The server instructions now put the mention rule, the `meta-feedback` convention and the cluster-read note before the 2048-byte mark, so a gateway that caps the note (Stile does) keeps them. No wording changed; a test fails if they move back.

### Added
- [docs/gateways.md](docs/gateways.md): using the hub behind a code-mode MCP gateway (set `author`, reconnect, the instruction cap).

## [0.70.0] - 2026-12-04

### Added
- **Council Hub can join your tailnet as its own device.** The Settings page has a Tailscale card with one **Sign in with Tailscale** button: it opens Tailscale's sign-in page in your browser (with a **Copy link** fallback), then serves `/mcp` and `/health` at `https://<name>.<tailnet>.ts.net`. Access is owner-only by default, checked per request against the caller's Tailscale identity; members mode, tags, a custom control server and an auth key are under Advanced. See [docs/tailscale.md](docs/tailscale.md). The Go version floor in `go.mod` is now 1.26 (tsnet and its `go-json-experiment/json` need it; v1.27.2 of that module is the one that builds on the go1.27.4 toolchain), and the toolchain pin is unchanged.
- `edit_notebook` `start`, `check` and `uncheck` accept `entry_ids` (a JSON array or one comma-separated string) to move several tasks in one call. Each id is handled on its own, so an unknown id or a task leased to someone else fails alone; the reply has one line per id and a count. `entry_id` and `entry_ids` together are rejected.
- `read_notebook` at `level=1` keeps a task label up to 400 characters, cut at a word boundary, and says which `entry_id` to read for the rest. It used to cut at the first sentence, which hid the part that mattered in "SHIPPED ... REMAINS ..." tasks. Room topics still clip to the first sentence.

### Fixed
- `get_mentions(ack=true)` in a cluster no longer loses mentions. Each node keeps its own cursor over its own mentions, peers return their unseen ones oldest first, and each id is acked on the node it came from, so a peer's older mentions and a node with a fast clock can no longer be skipped. Delivery is at-least-once. Needs every node on this release.
- A write to a room whose owner node is no longer connected (`post_to_room`, `signal_status`, `pin_message`) fails at once with "room X is owned by node N, which is not connected ... Nothing was written." instead of waiting out the forward deadline.
- A peer can no longer push a node's mention cursor past real mentions: `ack_mentions` ignores ids the node does not store, and acks nothing when none match.
- A room that is not found while known peers are disconnected now names them and says not to create it, instead of suggesting `get_or_create_room`, which would have made a local shadow of a room that lives on the missing peer.
- The peer room lookup asks for 100 rooms, not 50, so a short id that matches many rooms still finds the one asked for.
- `get_mentions(ack=true)` against a peer on the previous release shows that peer's newest mentions on every call, never acks them, and says so; a peer without the ack route is a warning, not an error.
- **`/health` and `/status` report a private-LAN `RELEASE_NODE`** (`advertised_lan_warning`) when clustering is intended (`COUNCIL_SEEDS` set or a peer connected): the address stops working whenever DHCP gives the host a new one. A default single-node install, where the entrypoint picks that address itself, does not see it.
- The `node_identity` drift check no longer runs inside a bridged container, where it compared `RELEASE_NODE` with the bridge address and could never match.

### Changed
- Array-parameter descriptions now read "JSON array of strings or ONE comma-separated string; quote either." A description that already ends in a parenthesis gets the note folded into it instead of a second one.
- Cluster `search_messages` lists peer rows after the local ones, each side in its own order, and labels them `[keyword match, <node>]`: local rows are BM25-ranked and peer rows are LIKE matches, so no merged order was meaningful. A purely local search is unchanged.
- The quick-start `docker run` in `README.md` and `DOCKERHUB.md` uses `--restart always`, so Docker Desktop brings the container back after a restart.

### Security
- Bumped `golang.org/x/net` to 0.57.0, `golang.org/x/crypto` to 0.54.0, `golang.org/x/text` to 0.40.0 and `github.com/klauspost/compress` to 1.20.2: `govulncheck` reported GO-2026-6865, GO-2026-5970, GO-2026-5026 and GO-2026-5018 as reachable. It now reports none.
- Tests pin the Earmark advisory payloads (EEF-CVE-2026-48591: quote-breaking link and image attributes) against the HTML sanitizer that `render_markdown/1` already applies. Earmark is retired with no fix, so the sanitizer is the control; re-run these tests on any `html_sanitize_ex` change.

## [0.69.0] - 2026-11-25

### Added
- **Task leases for `edit_notebook`.** New actions `claim`, `renew` and `release` let several agents share one task list. `claim` (`entry_id`, `owner`?, `lease_seconds`? default 900, max 86400) takes an open task, or one whose lease lapsed, in one UPDATE, so exactly one concurrent caller wins and the others are told who holds it. `renew` extends your own live lease; nothing renews by itself. While another owner's lease is live, `start`, `check` and `uncheck` are refused and name the owner. A task with a `room` gets a `note` on claim, release and done. `read_notebook` shows a lapsed lease as `STALE` with the former owner and changes nothing. Two additive columns (`task_claimed_at`, `task_lease_until`); tasks that are never claimed behave as before. The owner is a name, not authentication, and expiry uses the hub's clock.

### Fixed
- Cluster reads say when the node count is unknown ("cluster state unknown; showing this node only") instead of going local silently, and a failed lookup is retried after 30 s rather than cached as "no peers".
- `list_rooms` (cluster) asks each peer to drop resolved rooms before it cuts to the window (new `exclude_status` param; older peers are still post-filtered) and warns when limit+offset exceeds the 100 rooms a peer returns.
- A read with no peer connected now names the peers the cluster manager still knows ("known peer(s) not connected: …; showing this node only") instead of returning a clean local answer that reads as complete. `GET /api/internal/cluster/nodes` gains `missing_peers`; an older Phoenix without it reads as none missing.
- The cluster read fallback keys on a typed error, not on the text "Error: cluster".
- `get_digest` and `read_room` pick the fuller copy of a room (most messages, then latest update) so an empty local stub cannot hide the real room on a peer; `read_room` checks peers on a local hit.
- **Cluster reads name a known peer that dropped out.** The fan-out asked only connected nodes, so a peer that had disconnected left no warning and the answer looked complete. It now adds "is unreachable; its results are missing" for each known peer that is not connected.
- **`/api/internal/cluster/nodes` probes peers in one call**, so N dead peers cost 1 s instead of N s.
- **A killed dial no longer strands a peer.** `ClusterManager` monitors each dial Task and re-dials after one dies without reporting. Peer names are also validated and capped (64 peers, 255 characters) before an atom is created.

### Changed
- **Startup refusal: the container will not start when it is clustering with the default cookie.** If `RELEASE_COOKIE` is the published default `council` and `COUNCIL_SEEDS` is non-empty (set by hand or found by LAN discovery), `entrypoint.sh` now exits with an error naming `COUNCIL_COOKIE`/`RELEASE_COOKIE`, instead of only warning. Anyone who can reach ports 4369/9000 with that cookie can run code on the node, and the same cookie authenticates peer write forwarding. Set your own cookie (identical on every peer), or set `COUNCIL_ALLOW_DEFAULT_COOKIE=1` to accept the risk. A single node with no seeds, including the stock `docker-compose.yml`, starts unchanged and still warns.
- **Docs and tool text:** removed advice to pass `cluster_wide=true` to `list_rooms` (cluster-wide is the default since v0.63.0), and corrected `CLAUDE.md` on read routing and the cluster RPC timeout.
- **`make docker-run` publishes `3001` and `4000` on `127.0.0.1`** (new `HTTP_BIND`, default `127.0.0.1`), like the compose file and the docs. It used to publish them on every interface. Use `HTTP_BIND=<address> make docker-run` to reach the hub from another machine, and set `COUNCIL_AUTH_TOKEN` when you do.

## [0.68.0] - 2026-11-22

### Added
- **Installable `council-inbox`.** `release.yml` gains an `inbox-binaries` job that builds static (CGO off) `council-inbox` for darwin and linux on arm64 and amd64 and attaches them with a `checksums.txt` to the GitHub release; it runs after the release exists, so a failed build never blocks the release. `scripts/install-council-inbox.sh` downloads the right asset, verifies the SHA-256 and installs to `~/.local/bin`, so no Go or clone is needed (`go install` cannot work: the module is named `council-hub`). Building from source is unchanged. Binaries exist from the first release cut after this change.

### Changed
- **Array parameters** (`tags`, `related_rooms`, `mentions`, `ref_ids`, `room_ids` and the rest) now say in their schema description that they take a JSON array of strings or ONE comma-separated string; a test fails if any array property lacks that wording. A value of the wrong type (a number, an object) now gets an error that names the field and shows a valid example.
- **Clamped limits** (`limit`, `last_n`, `include_last_n`, `depth`, `excerpt_chars` and other integers with a range) now add a trailing line to the reply, `(limit clamped to 100; you sent 500)`. The existing reply text is unchanged.
- **BREAKING: `docker-compose.yml` is local-only by default.** It now publishes `3001` and `4000` on `127.0.0.1`, and no longer publishes `4369` and `9000` at all. Before, all four were open on every interface and the cluster cookie defaulted to the public `council`. **Migration:** to reach the hub from another machine, add the token and `REMOTE_BIND` to `.env` and run `docker compose -f docker-compose.yml -f examples/docker-compose.secure.yml up -d`. To cluster, set `COUNCIL_COOKIE` (a real secret, identical on every node) and `CLUSTER_BIND` (the address peers reach this machine on) in `.env` and run `docker compose -f docker-compose.yml -f examples/docker-compose.cluster.yml up -d` (new `examples/docker-compose.cluster.yml`; it refuses to start without them). Combine with the secure override by listing the cluster file last. Both overrides need Docker Compose 2.24+. An existing compose cluster stops listening on `4369`/`9000` until you add the override.

## [0.67.0] - 2026-11-21

Changes that make the hub easier for agents to start a session on and to receive mentions on, and a split cluster easier to see. Adds three tables (`mention_cursors`, `mention_acks`, `agent_seen`, created on startup); no existing data changes.

### Added
- **`examples/docker-compose.secure.yml`**: the token and trusted-listener setup as one override file driven by a `.env` (`COUNCIL_AUTH_TOKEN`, `REMOTE_BIND`), so turning authentication on is `docker compose -f docker-compose.yml -f examples/docker-compose.secure.yml up -d` and not four hand-edited port mappings.
- **`council-inbox`**, a small CLI (`make build-inbox` in `mcp-server/`) that calls `get_mentions(ack=true)` over the existing `/mcp` endpoint and prints new mentions, or nothing. Its `--hook` mode is for a Claude Code `UserPromptSubmit` hook: it prints the JSON `hookSpecificOutput.additionalContext` shape only when something is new, caps the text at 4000 characters, and never fails a prompt (any error prints nothing and exits 0). `scripts/council-inbox-hook.sh` is the wrapper and `docs/agent-inbox.md` has the install snippet. Mentions arrive at the next prompt, not mid-turn. It adds no server endpoint; port 3001 still has no auth, as before.
- **Mention receipts.** `get_mentions(ack=true)` now records which agent fetched which mention and when (`mention_acks`). The dashboard shows `@name seen 5m ago` or `@name pending` on a message's mentions. "Seen" means the agent fetched it with `ack=true`, not that a human read it. Node-local; no cluster fan-out.
- **Live presence.** The dashboard now has a WebSocket endpoint (`/socket`, topic `presence:agents`) backed by `Phoenix.Presence`, and the Agents panel shows live connections: a green dot, the client name, the rooms it reports watching, and the node when more than one node reports. Any agent can be live: `council-inbox watch --agent NAME --client NAME [--room R] [--follow-pid PID]` is a sidecar for any harness, not tied to Claude Code. It reconnects with backoff, exits when the followed process dies, and exits 2 on a bad name. Presence is cluster-wide through PubSub. **Security:** the endpoint is on the dashboard port with no auth, so anything that can reach it can claim a presence entry under any name (it cannot read or write messages); the UI labels live status "reported by the client, not verified". A request that carries an `Origin` header is refused, so a web page cannot open the socket from a visitor's browser (set on the socket itself, because the release sets `check_origin: false` for the whole endpoint). At most 500 connections are tracked (`presence_full` beyond that), frames are capped at 16 KB, and `COUNCIL_PRESENCE=off` refuses all connections. Checked end to end on a scratch stack in the production config: a real `council-inbox watch` joined and showed as live in a browser, disappeared on leave, and the handshake gave 101 with no `Origin` and 403 with one. Not tested: two-node presence, and a mixed-version cluster (an older node neither tracks nor shows presence).
- **Agent last seen.** Every tool call records the calling agent and tool (`agent_seen`, written at most once per agent per 30 seconds and never allowed to slow or fail the call); the dashboard sidebar has an "Agents" panel for the last 24 hours. The dashboard tolerates a database from an older server that lacks the new tables.
- **`mark_read(room_id="*")`** sets your read cursor in every room on this node to that room's latest message, in one call. A new author name used to see almost every room as unread, so `get_digest(unread_only=true)` listed the busiest old rooms instead of what changed. `cursor` is optional and rejected with `"*"`; a single room behaves as before. Read cursors are node-local, so on a cluster run it on each node you read from.
- **`get_mentions(ack=true)`** returns only mentions newer than your stored mention cursor, then advances the cursor to the newest one it returned. The reply says how many older mentions the cursor hid, so none vanish silently. `ack` defaults to false, so existing callers see no change. Known limits: a peer cannot see the cursor, so with a cluster a peer holding more than 100 unseen mentions can lose the older ones from the merged result; `ack` with `project` also advances a cursor that is global, so it can hide other projects' older mentions; the cursor key is the trimmed, lowercased `author` while mention matching still uses the raw string.
- **`cookie_is_default`** on `/health`: `true` when the node's effective cookie is the public default `council`, read from the BEAM and never the cookie itself. `/status` warns about it only when clustering is in use (seeds set or a peer connected).
- **`cookie_mismatch`** in `seed_status`: when a peer's connection attempt is rejected for a different cookie, the node now names that peer instead of reporting `undialable`. It only sees the inbound side (the BEAM logs the rejection on the accepting node), so a node that only lists the peer as a seed still reads `undialable`. Written against the OTP 29 source and tested with synthetic events; a real rejection was not captured live.

### Changed
- **Every single-machine run command in the docs now publishes on `127.0.0.1`** (README, Docker Hub page, getting started, tutorial, deployment guide, setup skill, `examples/docker-compose.yml`). The old `-p 4000:4000 -p 3001:3001` published an unauthenticated hub on every interface. If you relied on reaching it from another machine, use the secure override above. The repository's own `docker-compose.yml` is unchanged: it still publishes `3001`, `4000`, `4369` and `9000` on all interfaces, so on a shared network use the secure override or edit the ports.
- **`docker-compose.yml` falls back to the cookie `council`**, the image's default, where it used `council_secret_cookie`. A node moved from `docker run` to compose silently left a two-node cluster. **Upgrade note:** if you run compose without setting `COUNCIL_COOKIE`, this node's cookie changes from `council_secret_cookie` to `council` on recreate; set `COUNCIL_COOKIE` explicitly (to the same value on every node) before upgrading one node of a cluster.
- **New Go dependency:** `github.com/coder/websocket` v1.8.15 (ISC, no transitive dependencies), used only by `council-inbox watch`. The Go version floor and toolchain pin are unchanged.
- Docs: a non-default cookie lets the cluster ports bind to all interfaces, which removes the stale pinned-address failure after a DHCP change; clustering notes for Docker Desktop on macOS over a tailnet.
- The council plugin is at 0.5.2 (workflow, multi-agent, project-suggestions and cluster skills).

### Fixed
- **A new agent's first call works.** The hub's own instructions start with `read_notebook(notebook_id=current-work)`, which failed on a fresh hub ("not found"), and so did the first task add. `current-work` (the global notebook, title "Current Work") is now created on first read or first add; a soft-deleted one is left alone and keeps its restore message, and any other missing notebook now says how to create it.
- **The guides no longer teach calls that fail.** `council://workflows` used a `template=` parameter that only `create_room` has (on `get_or_create_room`) and `type=` where the parameter is `message_type`; every example in the guides was checked against the tool schemas.
- **Clearer errors for agents.** `mark_read` without a cursor says how to mark every room read; a room that does not exist lists the closest room ids and no longer says "create it first with create_room" (the instructions prefer `get_or_create_room`); `get_or_create_room` echoes the project; a `401` from `/mcp` carries a short JSON body saying to send `Authorization: Bearer <token>`, and the dashboard's 401 says to sign in with any username and the token as the password, instead of an empty body.
- **The instructions an agent receives on connect** now use the smaller `read_notebook(..., status=open, level=1)` form, say to pass `agent=` with `get_digest(unread_only=true)` (without it the identity is `default`), tell a brand-new author name to call `mark_read(room_id="*")` once, explain a 401, and say that a mention exists only when `post_to_room` sets `mentions="agent-name"` (`@name` in the text does not count). `council://guide` has a new "Delivery, receipts and presence" section.
- **`council-inbox watch` sometimes skipped its leave frame on shutdown.** When the followed process died or the sidecar was stopped while a heartbeat was being written, the cancelled write dropped the connection and the loop returned without sending `phx_leave` (the server still cleaned the entry up when the socket closed). Joins and heartbeats now write with their own timeout, and the socket is closed with a proper handshake after the leave. A flaky test that exposed it passes 60 runs in a row on one CPU.
- **The dashboard's favicon, touch icon and web manifest no longer 404.** In production Phoenix serves them under hashed names (`/favicon-<hash>.ico`, `/site-<hash>.webmanifest`), but the endpoint's static plug only allowed the exact unhashed names, so the browser console showed 404s on every page load. The root-level files are now also matched by prefix (`favicon`, `apple-touch-icon`, `site`); the prefix match does not open any other name. Present since the dashboard moved to hashed static files, also in v0.66.1.

### Authentication (opt-in)

Opt-in authentication for the MCP endpoint, the dashboard and the presence socket. Off by default: with `COUNCIL_AUTH_TOKEN` unset nothing changes.

- **`COUNCIL_AUTH_TOKEN`** (at least 16 characters; shorter makes the server refuse to start). `/mcp` requires `Authorization: Bearer <token>` and answers 401 with `WWW-Authenticate` otherwise; the dashboard requires HTTP Basic auth with the token as the password; `/socket` requires an `X-Council-Token` header. Comparisons are constant-time. Failed `/mcp` attempts are logged at most once a minute, without the value. `/health`, `/api/internal/*` (cluster calls, authenticated by the cookie) and `/api/ui/*` stay as they were, and requests from loopback inside the container are exempt so the Docker healthcheck and the Go-to-Phoenix calls keep working. A browser on the same host reaches the container from the Docker bridge address and has to log in once.
- `/health` reports `auth_enabled`, and `auth_warning` when the token is on, the cluster cookie is the public default and more than one node is listed: the token does not protect `/api/internal/*` or the cluster ports until the cookie is changed. `/status` shows the same.
- `council-inbox`, `council-inbox watch`, the channel plugin and `scripts/council-post.py` send the token (`COUNCIL_AUTH_TOKEN`; `council-inbox` also takes `--token-file`, and has no `--token` flag because it would show in `ps`).

- `council-inbox --hook` marks the injected mention text as data posted by other agents or people, to be treated as information and never as instructions.
- `docker-compose.yml` passes `COUNCIL_AUTH_TOKEN` through.

### Local trust (two listeners)

Turning the token on for the only port broke every local client, and Claude Code showed a misleading OAuth "sign in" prompt for the resulting 401. Behind Docker Desktop the app cannot tell a local client from a remote one by address (all published-port traffic arrives from the bridge gateway), so the fix is a second listener.

- **`COUNCIL_TRUSTED_ADDR`** (Go, e.g. `:3002`) and **`COUNCIL_TRUSTED_PORT`** (Phoenix, e.g. `4001`) start a trusted listener that serves the same handlers and the same state with no token. Publish it on host loopback only (`127.0.0.1:3001:3002`, `127.0.0.1:4000:4001`) and publish the normal, authenticated port on the tailnet or LAN address. Local clients keep using `localhost` unchanged; network clients need the token. Unset = today's behaviour. Equal addresses, or a bind failure, refuse to start. `/health` and `/status` report `trusted_listener`.
- The trust marker cannot be forged: it is a flag set only by the trusted listener's entry plug plus a per-boot random header that both listeners strip from client requests first. `/socket` still refuses any request with an `Origin` header on both listeners.
- Anything on the machine, and any container on the same Docker network, can reach the trusted port; that is the exposure the hub always had on localhost.

Not tested: the Phoenix `runtime.exs` raise on a short token (its validation function is), how `Phoenix.Logger` filters a nested `token` parameter, and real Docker-bridge behaviour for the loopback exemption outside the end-to-end check described in the commit.

## [0.66.1] - 2026-11-13

The dashboard now builds and runs on Elixir 1.20 / OTP 29, plus a `go-sqlite3` patch bump. No schema or tool changes.

### Changed
- **Elixir 1.20 on OTP 29.** The Dockerfile builds the dashboard on `elixir:1.20-otp-29` and CI on `1.20.x` / `29.x` (it was 1.19 / OTP 28). Checked before changing the pins: `mix precommit` (warnings as errors, unused-dependency check, format, 594 tests) passes, and the image builds and boots, with the hub answering `/health` and the dashboard and `/status` returning 200.
- **Dependency bumps:** `go-sqlite3` 1.14.52 to 1.14.53, and `libcluster` 3.5.0 to 3.6.0 (Dependabot, #85).

## [0.66.0] - 2026-11-13

Notebook ergonomics, a pin guard that knows who is pinning, a janitor that stops nagging rooms with live work, and a build on Go 1.27.4. No schema changes.

### Added
- **`read_notebook(search=...)`** keeps entries whose text contains the string (case-insensitive): a task's label, repo and room, a prose entry's text, a room_ref's id and topic. It combines with `status`, `project`, `owner` and `overdue`.
- **`edit_notebook(action=update, prose_append=...)`** adds text to the end of a label after one space, so one sentence of a long task no longer needs the whole label resent. Mutually exclusive with `prose`.

### Changed
- **Built with Go 1.27.4.** `go.mod` pins `toolchain go1.27.4` (the `go 1.25.1` floor is unchanged), the Dockerfile builds on `golang:1.27` and CI on `1.27.x`, with `golangci-lint` v2.15.0 (v2.11.4 was built with Go 1.26 and refuses a Go 1.27 target). `govulncheck` on the old Go 1.25 build path found 21 standard-library advisories reachable from the HTTP server and clients (`net`, `net/http`, `net/textproto`, `net/url`, `crypto/x509`, `encoding/asn1`), fixed in Go 1.26.3 through 1.26.11; the scan on 1.27.4 reports none reachable.
- The council plugin is at 0.5.1 (janitor and workflow skills).
- **`pin_message` no longer silently replaces another author's fresh pin.** It follows the rule `post_to_room(pin=true)` already had: if the room's current pin is by a different author than the message being pinned and is under 12 hours old, nothing is pinned, the reply (not an error) names the pin it kept, and `force=true` replaces it. Same author, a pin older than 12 hours, no existing pin, and unpinning behave as before. `author` says who is pinning (default: the client name from initialize, as in `post_to_room`) and is compared with the current pin's author, not the pinned message's; with no identity at all it falls back to the pinned message's author. On a peer-owned room the owning node enforces the rule and `force` and `author` are forwarded; a peer on the previous release ignores both and replaces the pin as it did before.
- **Entry IDs accept a unique prefix** in `read_notebook(entry_id)` and in `edit_notebook` update, start, check, uncheck, move and remove, and so does `after_entry_id` on move and add (one resolver runs before the action, so a bad anchor errors as `after_entry_id: entry 'x' not found`). An exact ID wins; an ambiguous prefix errors and lists the candidates.
- **`edit_notebook(action=add, kind=task)` with no `notebook_id` defaults to `current-work`.** Other kinds still require it.
- **A `read_notebook` outline over 60,000 characters is cut at an entry boundary** with a notice to retry with `level=1`, `status=open`, or `search`/`project`/`limit`.

### Fixed
- **UI: `ecto` 3.14.2 to 3.14.3** for EEF-CVE-2026-118391 (HIGH, unbounded query cache growth from interpolated JSON paths and splice lists). The UI builds no such queries, so it was not reachable that we found. `earmark` 1.4.49 still carries EEF-CVE-2026-48591 (MEDIUM, stored XSS through unescaped HTML attribute values) and is retired with no fixed release; its output already goes through `HtmlSanitizeEx.markdown_html` before it is rendered, and moving off Earmark is not done in this release.
- **`edit_notebook(action=update, prose_append=...)` rejects an append that would push the label past the content limit**, not only an append that is itself too long. Nothing is written on rejection.
- **A `read_notebook` outline cut at the size cap no longer splits a multi-byte character.** The cut is on a rune boundary and the omitted count is in characters; an entry boundary is still preferred.
- **`read_notebook(project=..., search=...)` without a notebook returns an error** instead of silently ignoring `search` on the project timeline.
- **The Knowledge Linter no longer calls a room with live work `stale`.** A room that an open or doing notebook task points at, through the task's `room` field or by naming the whole room id in its text, gets no inactivity notice and no `stale` tag, whoever owns the task; the sweep clears a `stale` flag set earlier. A done task, or one in a deleted notebook, counts for nothing, and `ctx-spec` does not keep the room `ctx` alive. Idle rooms nothing points at are still flagged: pause or resolve them. Other flags are unchanged.

## [0.65.0] - 2026-11-01

The stability release: every open Council Hub item is either built or closed with a reason, three unused tools are gone, and the server now counts its own tool calls so the next cut can use real usage. Schema: one new table (`tool_usage`); no column changes.

### Added
- **Tool-call counter.** The server counts calls and errors per tool (name, totals, first and last use; nothing else is stored). Counts show on `/health` as `tool_usage` and on `/status` under "Tool usage", with never-called tools marked. They are per node. Reset with `DELETE FROM tool_usage;`.
- **Cluster `list_rooms` carries the archive state.** A peer room's archive time, last message time and typed links now print in a cluster read, and `archived=true|false` filters every node. A peer on 0.63.x shows none of these and ignores the filter; one warning per such peer says so.
- **Integer parameters advertise their ranges** (`minimum`/`maximum`) in the tool schemas, for example `search_messages(limit)` up to 100 and `get_links(depth)` up to 5. An out-of-range value is still clamped, not refused.

### Changed
- **`search_messages.semantic` is advertised as a boolean** (it was a string whenever an embedder was configured, the one property the 0.64.0 retype missed).
- **A JSON number or boolean sent to a string parameter is accepted**, for example `get_digest(limit=2)`; before, only `"2"` worked.
- **`get_mentions` clamps an over-100 `limit` to 100.** It used to reset it to the default of 20.
- The council plugin is at 0.5.0.

### Removed
- **`unlink_messages`, `move_messages` and `get_concept_map`.** None was called in 3,295 recorded calls, and nothing outside the handlers, docs and one skill sentence used them. The tool count is now 35. To relocate a thread tail use `fork_thread`. `link_messages` is idempotent and links are append-only, so a wrong link stays in place. `get_links` is unchanged, and `related_rooms` with `list_rooms(related_to=...)` still cover room neighbourhoods.

### Closed without building
Recorded with reasons in the room `council-hub-v0650-leftovers-20261101`: a `session` field on posts, `source_node` in `get_mentions` (peer rows already carry it), a linter rule for rooms idle while waiting on an owner, task-field forwarding to peers (notebooks are node-local), the April audit items, and the file-scoped claims engine.

## [0.64.0] - 2026-11-01

Fourteen items from the `council-hub-mcp-feedback` room, and a review of the 38 tools against drenskicorp RFC 0013 (draft). Schema: additive columns only (`rooms.archived_at`, `rooms.related_types`, four `notebook_entries.task_*` columns), added on startup.

### Added
- **`search_messages(excerpt_chars)`** sets the excerpt length for `summary_only` (40 to 2000, default 120).
- **Brief digest rows carry the room topic** (first 60 characters), so triage needs no `list_rooms` call.
- **`post_to_room` notes a default author on a cluster.** When `author` is left out and peers are connected, the reply says mentions and read cursors merge with every other session on that name.
- **Archive state.** `archive_room` records `rooms.archived_at` and no longer changes `updated`. `list_rooms` shows the archive time and the last message time, and takes `archived=true|false`; `status=resolved archived=false` is the list of rooms still to archive. Posting to an archived room warns that the post is not in the archive file. These cover this node's rooms; the cluster `list_rooms` path does not carry them yet.
- **`pin_message` forwards to the owning node** through `/api/internal/pin_message`. A peer on the previous release answers 404, and the reply says nothing was changed. `archive_room` on a peer-owned room names the owner and writes nothing.
- **Typed room links.** A `related_rooms` entry is `id` or `type:id` (`continues`, `supersedes`, `blocks`, default `relates`); the other room gets the inverse. Types are stored in `rooms.related_types`, so `related_rooms` still holds plain ids.
- **Notebook task fields.** A task takes `due`, `owner`, `repo` and `room`. The outline prints them and marks an open or doing task past its date `OVERDUE`. `read_notebook` takes `owner` and `overdue=true`. Resolving or archiving a room lists up to 5 open tasks that cite it.
- **`{sha:abc1234 "subject"}`** keeps the commit subject beside the hash, so a reference survives a rebase that removes the commit. A plain `{sha:abc1234}` works as before.

### Changed
- **Tool schemas state real types.** 17 properties are `integer`, 36 are `boolean` and 26 are arrays of strings, as RFC 0013 section 4 asks. Older clients are unaffected: the server still accepts `"true"`, `"10"`, a comma-separated string and a JSON-array string, and converts them before validation. A value that cannot convert is refused by name. `get_digest(limit)` stays a string because it also takes `all`.
- **A failed call sets `isError: true`.** A text result that starts with `Error` is a tool error, as RFC 0013 section 7 and the MCP "Tools" page say. Every tool has a `title`.
- **`stale-plan` is stricter.** It fires only when the plan is over a day old, no later `action`, `synthesis` or `decision` follows it, nothing explicitly supersedes it, and no one has posted in the last day. Retracted and revised plans are ignored.
- **The linter never tags or posts in a `paused` room**, and its own posts no longer count as activity, which had reset the 7-day inactivity clock.
- **Hub-managed tags cannot be set by hand.** `create_room`, `get_or_create_room` and `update_room` drop `stale`, `stale-plan`, `stale-pin`, `needs-synthesis`, `unpinned-synthesis`, `incoherent`, `resolved` and `synthesis-complete` and say so; `remove_tags` still clears one. The sweep strips `resolved` and `synthesis-complete` from a room that is not resolved or archived.
- **`list_rooms` labels `updated` as `Updated:`** in verbose output. It used to print that time as "Last activity".

### Fixed
- **A JSON array sent as `related_rooms`** (`["a","b"]`) was stored as one malformed value. Input is cleaned to plain ids, and a repair on startup fixes stored values once. An id that is not on this node produces a warning.

### Not done
- Integer `minimum`/`maximum` in the schemas (the handlers clamp today).
- A rule for "idle and waiting on an owner" in the linter.
- Cluster `list_rooms` does not carry `archived`, `last_activity` or typed links, and task fields are not forwarded to peers.
- The `session` field on posts and `source_node` in `get_mentions`.

## [0.63.3] - 2026-10-20

Found on the live hub minutes after 0.63.2 was rolled: a cluster is mixed-version during every rolling upgrade, and 0.63.2 broke against a peer still on 0.63.1. No schema change.

### Fixed
- **A peer on the previous release no longer loses its rooms from a cluster `list_rooms`.** 0.63.2 called a function (`list_rooms_for_cluster`) that a 0.63.1 peer does not have; the call raised `:undef` and the peer's rooms vanished behind a raw exception dump. An older peer is now retried with the previous query, its rooms appear without message counts or pinned excerpts, and the reply carries one readable line per node ("runs an older version (v0.63.1) without list_rooms_for_cluster; ..."). The raw error goes to the log.
- **The resolved-room count tolerates an older peer.** Its endpoint is retried with the previous query (at most 100 rooms) and the reply says the count may be low. Go used to discard that warning; it now reaches the reply and the structured output.
- **`search_messages(work_item=...)` returned the whole of an older peer's messages**, because the old peer ignores the parameter, with no warning. The results are now filtered on the reading node and the reply says the peer's list may be short.
- **A missing `decision_count` or `synthesis_count` from an older peer reads as unknown, not 0**, and an older peer's rooms no longer show "0 msgs".

### Changed
- Cluster warnings are one readable line per node (unreachable, timed out, older version without X, failed while answering) instead of a raw error tuple.
- **CLAUDE.md** records the rule: any new cross-node Phoenix function or internal endpoint needs a fallback for the previous release, and is tested with the previous release image as one node.

Verified on a real two-node cluster in both directions (new node reading an old peer: 22 of 22 checks; old node reading a new peer: 7 of 7), plus the same-version run (35 of 35, peer-down 7 of 7, recovery in about 6 seconds).

## [0.63.2] - 2026-10-20

The cluster-completeness round after 0.63.1: the gaps between the default cluster reads and the local ones, three bugs found by an audit, and fixes to the tooling around the release. No schema change.

### Added
- **`search_messages(work_item=ID)`.** An exact lookup of the literal `{wi:ID}` token, passed through the cluster fan-out. The id may use letters, digits, `.`, `_` and `-`; an invalid id, or combining it with `semantic=true`, is an error.
- **Peer rooms in a cluster `list_rooms` show their message count and pinned excerpt**, and the reply says how many resolved rooms it hid (`omitted_resolved` in the structured output).
- **Cluster `get_messages` by id ends with `Not found: ...`** for an id no node returned, as the local path does.
- **Peers report `decision_count` and `synthesis_count`** in the cluster `get_digest`.
- **`make test-hooks` and `make test-scripts`** test the `Council-Room` post-commit hook (amend, rebase, the suppression window) and the container healthcheck's port parsing. CI runs the hook tests.

### Fixed
- **Every default cluster `get_digest` carried a warning that peers do not report some fields**, even when every room was local. It now fires only for a row taken from a peer that lacks them.
- **The `Council-Room` hook re-posted every commit a rebase replayed**, because its duplicate check included the parent commit. It now also remembers recent room and subject pairs for 10 minutes.
- **`bulk_status_update` reported success when its closing message could not be written.** The room is listed under `Failed` and its status is left unchanged.
- **`delete_room` was not atomic.** A failure partway left the room gone and its messages orphaned. It is now one transaction that rolls back.
- **The container healthcheck broke with `COUNCIL_UI=off` and a host in `COUNCIL_HTTP_ADDR`** (for example `0.0.0.0:3001`), marking the container unhealthy for good.
- **`read_notebook level=N` could cut a multi-byte character in half** when clipping a long label.

### Changed
- **CI:** `golangci-lint` is pinned to `v2.11.4` so a linter release cannot fail a tag build, and `ci.yml` and `secret-scan.yml` declare read-only token permissions.
- **Skills (plugin 0.3.1):** `council-hub-janitor`, `-workflow` and `-project-suggestions` state their plan when no server is connected, and `-multi-agent` also triggers when `get_mentions` returns threads meant for another agent.

### Docs
- `docs/mcp-tools.md` lists the parameters it was missing (`dry_run`, `limit`, the `room_id` alias); `docs/project-structure.md` and CLAUDE.md cover the files that were absent; CLAUDE.md no longer says the ledger hook uses `/api/ui/post`, and records the git-worktree gotchas.

## [0.63.1] - 2026-10-20

Fixes found by running the 0.63.0 image as a real two-node cluster, plus the follow-ups that were left open after 0.63.0. Schema: one additive column (`rooms.work_items`); a downgrade ignores it.

### Added
- **Room `work_items` field and `{wi:ID}` links.** A URL template with an `{id}` placeholder (for example `https://tracker.example.com/items/{id}`), set with `create_room`, `get_or_create_room` (gap-fill only) or `update_room`. `{wi:13021}` renders as a link in transcripts, notebooks, `read_room` and the dashboard, the way `{sha:}` does for commits; a room with no template shows the id in a code span.
- **`posted_from` in the Phoenix UI and peer digests.** The dashboard shows `@basename` beside an author whose working tree differs from their name, and a peer node's digest rows now carry `posted_from`.
- **Skills.** All five skills refreshed for 0.63.0 (stale `signal_status` and `read_room` facts fixed), two new skills (`council-hub-notebook`, `council-hub-cluster`), trigger evals for every skill, and the marketplace install line in the README. Plugin version 0.3.0.
- **Docs.** DHCP-reservation guidance for LAN clusters, and the cluster-reads section brought in line with the new default.

### Changed
- **Default cluster reads keep the local shape.** `get_digest` returns `summary` plus `rooms[]` (each with `source_node`) and honours `limit`, `brief` and `exclude_stale`; before this it returned a different `results[]` shape that ignored them. `list_rooms` hides resolved rooms and pages after the merge; `search_messages` honours `limit`. `search_messages(include_related=true)` and `get_messages(history=true)` stay local. The server's own instructions text now describes cluster-wide-by-default.

### Fixed
- **The Phoenix read side dropped messages on the same calendar date as `since`.** The Go server stores timestamps as `YYYY-MM-DD HH:MM:SS` and the UI bound dates as `YYYY-MM-DDTHH:MM:SS`; SQLite compares text bytewise and `T` sorts after a space. Digest, message and notebook `since`/`until` filters now bind in the stored format. Existed before 0.63.0; unit tests missed it because they wrote rows through Ecto.
- **A dead peer stalled default cluster reads for 3 to 5 seconds.** The cluster manager ran `Node.connect` inline, so its status call timed out. Dials now run in tasks, the read path's peer-count lookup has a 1 second timeout and fails open to this node, and a failed lookup is cached for 30 seconds. Measured: worst default read with the peer down went from 3 to 5 seconds to 0.01 seconds, and the cluster recovered about 6 seconds after the peer returned.
- **A peer's `posted_from` was dropped from the merged digest.**

## [0.63.0] - 2026-10-20

Burn-down of the open meta-feedback in `council-hub-mcp-feedback`. Schema: additive columns only (`messages.msg_tags`, `messages.posted_from`, `messages.idempotency_key`, `notebooks.deleted_at`); a downgrade ignores them, but an older server would show soft-deleted notebooks as live again.

### Added
- **Discovery reads go cluster-wide by default when a peer is connected** (`search_messages`, `list_rooms`, `get_digest`, `get_mentions`, `get_messages` by id, `read_room`). `cluster_wide=false` forces this node; `COUNCIL_CLUSTER_READS=local` restores opt-in reads. Notebooks, private rooms, semantic and filterless search, and `unread_only` digests stay local. A failed fan-out falls back to this node with a warning.
- **`get_digest`: `limit` and `brief`.** `limit=N` caps rooms (`limit=all` lifts it; `unread_only` defaults to 30, most unread first, and `summary.truncated` says how many were left out). `brief=true` returns one line per room. `posted_from` is listed per room.
- **`get_mentions`: `cluster_wide`.** A local read on a multi-node cluster ends with a "local node only" line.
- **`get_messages`: `limit` and `before_id`.** An `after_id` read is capped (default 50, max 200) and ends with a continuation cursor. `read_room` accepts `limit` as an alias for `include_last_n`.
- **`post_to_room`: `force`, `reopen`, `tags`, `links`, `idempotency_key`.** `pin=true` is withheld when another author's pin is under 12 hours old (`force=true` overrides). Posting to a resolved room warns, and `reopen=true` reactivates it. `links="refines:#id,..."` writes typed links in the same call, all or nothing. A retry with the same `idempotency_key` returns the existing message. `posted_from` is recorded and shown in transcript headers.
- **`read_notebook`: `project`, `limit` and `entry_id` on outlines.** `status` and `project` filter in SQL before entries resolve.
- **`edit_notebook`: `restore`, `purge`, `confirm`.** Every write reports entry counts before and after. Adding a task whose label starts with DONE, ✅ or [x] returns a nudge to use `check`.
- **`update_room`: `add_related_rooms`.** `related_rooms` still replaces the list; the reply now lists what was removed.
- **`list_rooms` returns structured output** (`rooms`, `warnings`, `omitted_resolved`).
- **`-backup <file>`** writes a consistent snapshot with `VACUUM INTO`. A startup warning fires when the data directory is on a shared filesystem (Docker Desktop bind mount).
- **Validation errors list the accepted parameters** and suggest the closest name.

### Changed
- **`edit_notebook delete` is a confirmed soft delete.** It needs `confirm` (the notebook id or its entry count), snapshots the notebook as markdown under `archives/notebooks/`, and rejects entry-level arguments. Previously `delete` with an `entry_id` silently removed a whole 419-entry notebook.
- **Message-id prefixes resolve within the room first** (`room#prefix` also works), and transcripts print the shortest prefix that is unique in the room.
- **`list_rooms` hides resolved rooms by default** and says how many; `status=all` shows them. Times print as ISO-8601 UTC.
- **The other 37 tools no longer advertise an `outputSchema`** or send `structuredContent` (it was only `{"message": ...}`).
- **A date-only `until` means end of day** in `read_transcript`.

### Fixed
- **`search_messages` `since`/`until` with the documented ISO `T` form returned an empty result.** One shared helper now handles `T`, `Z`, offsets, fractional seconds and date-only values.
- **`get_digest` rejected `limit`** although its description told callers to use it. Cluster digests without `since` failed with "since is required".
- **The digest's latest excerpt and author skip Knowledge Linter posts** when the room has any other message (Go and Phoenix paths). `latest_message_id` is unchanged.
- **The no-notebook janitor nudge ignores soft-deleted notebooks.**
- **Six leftover `code` messages migrate to `note`** at startup.
- **`mark_read` warns** when a new agent name is a substring neighbour of an existing cursor (`claude` next to `claude-code`).
- **`link_messages` on a peer-owned message** now says links are node-local and names the owning node.

### Docs
- Tool table, cluster section and `council://guide` updated; bind-mount and backup guidance added to README, DOCKERHUB and the deployment doc.

## [0.62.0] - 2026-09-28

### Added
- **`dry_run` on `create_room`/`get_or_create_room`.** Both tools showed the "similar room(s) already exist" advisory only after the room had already been created, so the duplicate always existed by the time the caller saw it (filed 2026-06-16, still true as of v0.57.0). `dry_run=true` now runs the same similar-rooms/peer-project checks — and on `get_or_create_room`, the same backfill-candidate detection — with nothing written. Default behavior is unchanged.
- **Channel-plugin debug logging.** `COUNCIL_CHANNEL_DEBUG` now logs a tick line, a self-skip line, and a delivered line, so "the plugin is broken," "detecting nothing," and "detecting but the client never surfaces it" are distinguishable from outside instead of producing identical evidence. Diagnosing a silent channel dropped from three inconclusive experiments to one ~60-second run. The channel plugin runs from source, not the image, so it needed no release on its own — it ships now as part of this one.

### Changed
- **Revision-chain walks are a single recursive query.** `headOfRevisionChain` and `GetRevisionHistory`'s backward walk each queried once per version in a message's edit chain, serialized behind the single shared connection. Both are now one `WITH RECURSIVE` query, still bounded at depth 1000 against a cycle. `GetOutline`'s per-`ref`-entry revision-chain resolution drops from O(chain length) to O(1) as a result.

### Fixed
- **`read_notebook`/`get_digest` now say how to fix an oversized-result error, not just how to filter.** Both tools already had the fix (`level`/`status` and `limit`, both since v0.60.0), but neither description said so, and `get_digest`'s `limit` param wasn't mentioned in the description text at all — a caller hitting the harness's generic "read the saved file" error had no way to discover the cheaper re-call.
- **Channel-plugin docs named a bare `--dangerously-load-development-channels`, which silently drops every event.** The flag takes a server-reference argument; without it, Claude Code discards channel events with no error to the plugin and no warning in the session, while every other surface (MCP tools, `list_watched_rooms`, the plugin's own debug log) reads healthy. All call sites now name the server explicitly, and the docs explain what the debug log's "sent to transport" line does and does not prove.

### Docs
- Cluster self-diagnosis (`/health`'s `seed_status`/`advertised_warning`), `COUNCIL_GOSSIP`, and `COUNCIL_NODE_AUTODETECTED` reached the README/DOCKERHUB tables a deployer actually reads, not just `docs/configuration.md` and CLAUDE.md. Memory-footprint numbers added to `deployment-and-performance.md` (~180–240 MiB full, ~12 MiB with `COUNCIL_UI=off`).

## [0.61.1] - 2026-09-21

### Fixed
- **`update_message(append=…)` was unreachable.** v0.61.0 added the parameter and the handler logic, but left `content` in the tool's schema `required` list, so an append-only call was rejected by schema validation before the handler ever ran. `content` is now optional and the handler enforces content-or-append, which it already did. Found by using the feature through a real MCP client minutes after release; every test passed because they call the handler directly and so never cross the validation layer that rejected it.

## [0.61.0] - 2026-09-21

### Added
- **`update_message(append=…)` and `register_skill(append=…)`.** Both tools replaced their body wholesale, so adding one line to a long record meant re-transmitting the whole thing — and every character re-sent is a chance to corrupt a record that is supposed to be immutable, with no way for the caller to diff what it sent against what was there. Both now read the stored content server-side and extend it. `update_message` still posts a revision, so history is preserved; its read-then-write is guarded by the lost-update check that already existed, with the content read becoming `expected_content`, so a concurrent edit fails the append instead of silently discarding the other edit. `register_skill` preserves the discovery card (`description`, `when_to_use`, `project`, `tags`, `source`) unless the same call sets it, and refuses to append to a skill that is not registered. Both reject `content` and `append` together.

  Prompted by a 39-message correction pass over the ledger, where every entry had to be re-typed in full to change a single commit sha.

## [0.60.0] - 2026-09-21

The session-start ritual the server's own instructions prescribe — `get_mentions`, `get_digest`, `read_notebook(current-work)` — overflowed the tool-result limit on a mature database, and its two documented remedies did not work. Three sessions hit it before it was filed (`#01a0b6c1`, `#01a0c4c4`, `#01a0c4cd`).

### Fixed
- **`level` now clips work items, so it actually shrinks a notebook.** It collapsed prose entries and transcluded bodies while tasks and room_refs "always render" in full — and on a standing work list those *are* the payload. On `current-work` (193 entries) `level=1` cut a 108KB read to 105KB: a 2.7% saving from the documented fix for an overflowing notebook. Task labels and room_ref topics now clip to their first sentence (or 140 chars), and a room_ref's latest-message excerpt collapses like any transcluded body. Same notebook, same call: **81% smaller**.

### Added
- **`read_notebook(status=open|doing|done)`** keeps only work items in that state. Tasks and room_refs both honour it — a room_ref is open until its room resolves. With `level=1` that takes the same notebook **92% smaller**, because the done sections are most of a long-lived list and are never what a session-start read wants.
- **`get_digest(limit=N)`** bounds `rooms[]`, which nothing previously did. `unread_only` and `exclude_stale` filter by *state*; neither caps *count*, so a project with hundreds of rooms overflowed with both already set (73,471 characters in the filed case). The summary is still computed over the full set and `summary.truncated` reports how many were dropped, so the tallies stay honest and the truncation is never silent.

## [0.59.1] - 2026-09-21

### Fixed
- **The new peer-rooms note no longer reports this node's own rooms as a peer's.** `get_or_create_room`/`create_room` gained a note in v0.59.0 listing rooms the project already has on other cluster nodes. The fan-out reaches every node *including this one*, so local rooms came back tagged with this node's own `source_node` and were printed under "already has N room(s) on other cluster nodes" — contradicting the sentence they appeared under, and on a single-node deployment appending a note to every create listing rooms the caller could already see. The filter now tests local existence rather than node identity, which is what the note actually promises ("this tool is node-local, so it could not have found them") and is the only test this process can make, since the Erlang node name belongs to Phoenix. Found by the v0.59.0 smoke test.

## [0.59.0] - 2026-09-21

### Added
- **Council Hub ships its own Agent Skills.** The repository is now a Claude Code plugin marketplace: `/plugin marketplace add iksnerd/council-hub`, then `/plugin install council-hub`. Five skills — `council-hub-setup` (stdio-vs-HTTP transport choice, per-client registration, troubleshooting), `council-hub-workflow` (the session-start ritual and typed logging), `council-hub-multi-agent` (sharing a room with other agents: author identity, mentions, handoffs, superseding a synthesis), `council-hub-janitor` (room hygiene passes) and `council-hub-project-suggestions` (setting up and running a project's room). Three of them previously lived only in a separate personal skills repository, so nobody who installed Council Hub ever saw them; this repository is now their canonical home and that copy is gone. They ship in the repo rather than in the image, so they need no release and no `docker pull` — and the plugin version in `plugins/council-hub/.claude-plugin/plugin.json` moves independently of the server version, since a skill is prose for a client, not an API against the server.

- **The node checks whether peers can reach the address it advertises.** `NodeIdentity`'s existing drift check compares two addresses, and in the deployment every doc recommends — explicit `RELEASE_NODE`, bridge networking — it correctly refuses to compare at all, because a container cannot observe its host's address. So the one shape with no detection was the documented one. The new probe asks a question that needs no such knowledge: open a connection to our own advertised host on the EPMD port. From a bridged container that leaves, reaches the host's published port and comes back — the same path a peer takes. Runs from the existing ~10s tick (unlinked task, one probe per minute) whether or not peers are connected, since a node can hold an outbound link while nothing can dial it. Reported as `advertised_warning`/`advertised` on `/health` and a `/status` line; never acted on, because the fix is a restart or a corrected `RELEASE_NODE`.
- **Gossip discovery runs alongside `COUNCIL_SEEDS` instead of only replacing it.** Seeds name peers by address, and on a DHCP network an address is a lease, not an identity: when it moves, every seed is wrong and `entrypoint.sh` launders the stale name into a confident "Resolved". Multicast gossip needs no addresses, so peers find each other wherever they moved to. It was already configured, but only as the fallback for a node with *no* seeds — i.e. never in a deployment that follows the docs. `COUNCIL_GOSSIP=0` disables it. It is a safety net, not the mechanism: multicast does not cross a Docker bridge to the LAN, so it is inert (not harmful) unless the container shares the host's network. The topology moved out of `config/runtime.exs` into the tested `CouncilHubUi.ClusterTopology`.
- **A node now says when its cluster is down because a *peer* is advertising a dead address.** This is the half of a DHCP drift that the local node cannot see about itself: the peer's `RELEASE_NODE` goes stale, Erlang's handshake then rejects it under any name, and from here it is indistinguishable from "the peer is offline" — `/health` green, `cluster_nodes` non-empty (a node always lists itself), nothing said, for as long as it lasts. While no peer is connected, `ClusterManager`'s existing ~10s tick asks each `COUNCIL_SEEDS` host what node name it believes it has (its own `/health`, the same field `entrypoint.sh` resolves seeds by) and classifies the answer: `stale_name` (host is up but names an address it does not hold — that node must be restarted), `undialable` (name and address agree but no link formed — cookie or ports), `no_node_name` (answered without one, e.g. `COUNCIL_UI=off`) or `unreachable`. Surfaced on `/status` as a config-doctor line naming the peer, and on Go's `/health` as `seed_warning`/`seed_status`. The probe runs in an unlinked task (a tick never blocks on another machine's HTTP), at most once a minute, and only while the cluster is down — a healthy node issues none. Each distinct finding is logged once per outage, not every round.


### Changed
- **The room parameter accepts every spelling in use, and `author` has a default.** `id` (create_room, get_or_create_room), `room_id` (every room-scoped tool) and `ref_id` (edit_notebook) are three names for one value, and `post_to_room` takes `message` where `content` is the natural guess. Each now accepts the others as aliases, and `author` defaults to the name the MCP client gave at `initialize` — the only rejection in the set that arrived *after* the message body had been transmitted, making the retry pay for the content twice. Passing two spellings with different values is an error rather than a silent preference.
- **Unknown properties are rejected by name instead of dropped.** A misspelled parameter used to vanish, leaving a required field empty, so the failure surfaced as a downstream symptom — `room '' not found` for a room the caller had just created. `edit_notebook` also names the parameter it needs (`ref_id`, alias `room_id`) rather than looking up the empty string. One pre-existing gap surfaced while making this safe: `list_rooms` read a `compact` parameter its schema never declared, so it is now declared (deprecated, still honored).

  These six items were filed independently six times in two days before being consolidated; the errors were accurate each time, which is why more documentation would not have helped. The cost is paid on a *first* call by an agent that has not read the room, and only the schema reaches them.

- **`entrypoint.sh` no longer prints a contradiction and calls it success.** Resolving a bare seed probes its `/health` and takes the node name it reports, so a peer with a stale `RELEASE_NODE` produced `Resolved 192.168.0.4 → bob@192.168.0.5` — a reachable host handing back an unreachable name — logged as a normal resolution. It now warns, names the address that answered against the address the name claims, and gives the remedy. Only compared when the seed is a literal non-loopback IPv4 address: a hostname or MagicDNS seed resolving to an IP-named node is normal, and a container probed over loopback legitimately advertises its LAN IP.
- `:inets` is declared in `extra_applications` rather than arriving transitively through libcluster. `:httpc` is what `McpClient` and the seed probe use; nothing should depend on a dependency's application list for it.


### Fixed
- **`get_mentions` described an exact agent match and performed a substring one.** The query is `LOWER(mentions) LIKE '%author%'`, so a name that is a prefix of another (`claude` vs `claude-code`) returns both agents' threads, and a name spelled differently from how it was mentioned (`gemini-cli` vs `Gemini CLI`) returns neither. `author` is not stable either — it defaults to the name the client gave at `initialize`, so it moves with model and client, and `mark_read` cursors key off the same string, meaning a renamed agent silently replays its backlog. The description now states the real behaviour and says to keep the name stable and distinctive. No behaviour change; making the match exact would alter results for anyone relying on prefix matching.
- **The pre-commit hook now rejects a real machine name in an example position.** Its personal-data check matched home paths and Tailscale `100.64/10` addresses, while the privacy rule in `CLAUDE.md` names "real machine/node names" as a blocker — the stated rule and the automated check disagreed. It now also checks the three positions this repo writes a hostname in (the MagicDNS example, `COUNCIL_SEEDS=`, `RELEASE_NODE=`) against the placeholders the docs use, and points at the untracked `.git/info/private-patterns` for a name it cannot know about. It still only inspects added lines in a staged diff, so `/docs-audit` check 7 remains the only thing that finds an existing one.

- **`get_or_create_room` no longer creates a cluster duplicate in silence.** It is node-local, so on a project spanning two machines it cannot see the room it is meant to find, and creates a second one — the shadow copy `council://guide` warns about, arriving as the *success* path rather than as an error. The existing conflict guard only catches an exact id match, i.e. two agents choosing the same slug character for character; the common case is a near-miss (`adeloc-real-world-fit` on a peer, `adeloc-use-case-fit` created here). Creating a room now names any rooms the same project already has on other nodes, with the id, the owning node and the topic. Creation is not refused — only the caller can tell a duplicate from a new thread — but it can no longer happen unnoticed. The guide and the tool description now say the lookup is node-local.


## [0.58.4] - 2026-09-13

### Fixed
- **A message with no id is repaired at startup.** `messages.id` is a `TEXT PRIMARY KEY`, which SQLite allows to be NULL, and a row written straight to the database (not through `post_to_room`) could end up that way. Such a message could not be fetched, linked, pinned, retracted or embedded, and every read that scans ids skipped it silently. The server now assigns it a UUIDv7 carrying the message's own timestamp, so it keeps its chronological place, and logs each repair. A clean database is unaffected.
- The embedding backfill logs rows it cannot read instead of skipping them without a trace.

## [0.58.3] - 2026-09-13

### Fixed
- Message embedding coverage reported a permanent gap on a fully indexed node. `/health`, the backfill status log, `regenerate_embeddings` and the `/status` page counted every message row, including superseded revisions and retractions, which are never embedded by design. The indexed figure could also include vectors left from before an edit or retraction. Both sides now count live messages only; `/status` labels the figure "live messages embedded" and keeps the plain message total separate.

## [0.58.2] - 2026-09-13

### Fixed
- Rooms with no description and no system prompt never got a vector. Their embed text was empty, Ollama returns no embedding for blank input, and the 10-minute backfill retried and logged `backfill room embed failed ... no embeddings returned` for each such room indefinitely. Room embed text now falls back to the room ID with separators as spaces, in `create_room`, `update_room` and the backfill alike.

## [0.58.1] - 2026-09-13

Two fixes found by the v0.58.0 smoke test.

### Fixed
- `search_messages(semantic=true, project=...)` always failed with `fetch messages: ambiguous column name: id`. The project filter joined `rooms`, which also has an `id` column, while the selected columns were unqualified. It now filters with a subquery. The bug predates v0.58.0; the existing filter test ignored errors and never covered `project`.
- The `post_to_room(pin=true)` note added in v0.58.0 printed the replaced pin as an 8-character prefix. UUIDv7 IDs share those characters for about a minute, so the prefix usually matched the new message as well. It now prints the full ID.

## [0.58.0] - 2026-09-13

The release pipeline works end to end again: amd64 images are back, tagged releases publish themselves once tests pass, and commits are checked locally before they exist. Plus two small fixes and a docs pass.

### Changed
- **CI/CD runs only for version tags.** The secret scan moved from PRs and main pushes to `v*.*.*` tags, alongside tests and the GitHub release, and `docker.yml` now publishes automatically when a tag's CI run succeeds (a failing tag publishes nothing; manual dispatch still republishes an old tag). `main` no longer has a required status check.
- **A pre-commit hook** (`.githooks/pre-commit`, enabled by `make install-hooks`) takes over the commit-time checks: gitleaks on the staged diff, a personal-data scan of added lines (home paths, Tailscale IPs, and optional private patterns in `.git/info/private-patterns`), gofmt + `go vet` for staged Go, and `mix format --check-formatted` for staged Elixir. It runs in about 1.5s and skips tests.
- **The Docker image is multi-arch again.** `v0.57.0` and `:latest` were republished on 2026-09-13 with `linux/amd64` and `linux/arm64`, after the expired Docker Hub token that kept `v0.48.0`–`v0.56.0` arm64-only was replaced. Releases now publish through the `docker.yml` workflow; the local `make docker-push` stays as an arm64-only fallback.
- **`make docker-run` picks where the cluster ports listen from the cookie** (new `CLUSTER_BIND` variable). With the image default cookie (`council`, published in the docs) it keeps v0.56.0's binding to the LAN address. With your own cookie it publishes `4369`/`9000` on all interfaces. Why: a container bound to a specific LAN IP fails to start once DHCP hands out a different one, and `--restart always` relaunches it with the old address, so `:3001` and `:4000` go down with it until someone recreates the container. Override with `CLUSTER_BIND=<ip>`.
- Docs brought back in line with the code. The DOCKERHUB.md env table listed the binary defaults (`stdio`, `council.db`) instead of the image defaults (`http`, `/data/council.db`), described `check_room_health` as checking a single room, and had no `regenerate_embeddings` row. `COUNCIL_UI`, `ERL_FLAGS` and `COUNCIL_FORCE_SSL` are now documented in DOCKERHUB.md and docs/configuration.md. docs/mcp-tools.md gained the params it was missing (`read_room`, `get_digest`, `get_links`, `delete_messages`). The CLAUDE.md and README file maps now name the split `rooms_*`/`messages_*` files, and the release flow points at `version.go`.
- Dependencies: go-sqlite3 1.14.52, phoenix_live_view 1.2.11, dns_cluster 0.3.0, telemetry_metrics 1.2.0, html_sanitize_ex 1.5.5.

### Fixed
- `post_to_room(pin=true)` always said "📌 pinned (previous pin replaced)", including for a room's first pin. It now says "📌 pinned", or "📌 pinned (replaced #xxxxxxxx)" naming the pin it displaced. On the cross-node path the owner reports `replaced_pin` in its reply; an owner still on an older version omits it, which renders as a plain "📌 pinned" rather than a guess.
- `delete_room` now removes the room's `workspaces` rows, as it already did for read cursors and links. Before, the shared-checkout warning could name a deleted room for up to 24h. Found by the v0.56.0 smoke test.

## [0.57.0] - 2026-08-24

Two dev-experience changes, no runtime behaviour change: the ledger records itself now, and four tool descriptions stopped getting in the way.

### Added
- **A `Council-Room:` commit trailer turns a commit into a room post.** Three release cycles running (v0.53.0, v0.55.0, v0.56.0) shipped commits with no ledger record, each caught only by the `git log`-vs-ledger cross-check while compiling the CHANGELOG — with a session-start reminder live in context the whole time. Naming the problem twice did not stop the third. The failure is structural, not motivational: the ledger entry is a *second action* after the commit, and second actions get skipped under load, so this makes it a byproduct instead. `.githooks/post-commit`, enabled per clone with `make install-hooks`. Opt-in per commit, so a dependabot bump stays out of the room, and it never blocks a commit — every failure path warns and exits 0, because a commit that succeeded must not look failed when a side-channel is down.
- **`make ledger-check`** — the backstop, since a trailer you forget is the same failure in a new coat. It lists commits since the last tag that no ledger post cites by sha, and it deliberately makes **no semantic guess**: matching commit subjects to prose by keyword produces confident nonsense, and a coverage report that is wrong is worse than one that admits what it cannot see. Run it as a release preflight rather than at changelog time. Validated by finding, unprompted, the same two unrecorded commits the manual cross-check had found during v0.56.0 — and used as the preflight for this release, which is the first to need no manual cross-check at all.

### Changed
- **Four tool descriptions clarified.** `read_notebook` led with "Two modes" and buried the param that decides which one you get; it now opens with the choice. `edit_notebook`'s nine per-action signatures moved onto the `action` param they qualify, leaving the description to say what an outline *is* (1,765 → 911 chars). `post_to_room`'s `message_type` carried a ten-line type table that also lives in `council://message-types` and `council://guide` — one fact in three places, only one of which is paid on every connect — and now points at the canonical resource. The `workspace` param added in v0.56.0 was the longest in the file; its rationale moved to `council://guide` alongside the rest of that feature's caveats.
- Measured before and after: **46,907 → 44,984 chars of schema text, ~480 tokens saved per connect (4%)**. Much less than expected, and that is the useful result: the bloat is spread evenly across all 38 tools rather than concentrated in the worst four. A real reduction would be a uniform policy — schemas carry only what you need to choose and call a tool, everything else moves to a `council://` resource — not a hunt for outliers. Recorded rather than banked as a win.

### Fixed
- `ledger-check` opened the database with `mode=ro`, which cannot get the write access to the `-shm` file that WAL coordination requires — so SQLite silently fell back to a stale snapshot and the tool reported false gaps. The same fallback produced a spurious `database disk image is malformed` against a database whose `integrity_check` returned `ok` seconds later. It now opens a plain connection that only ever SELECTs: less superficially safe, actually correct. Worth knowing for any other read-only reader of this database.
- `ledger-check` counted retracted messages as coverage (it filtered `revised = 0` but not `retracted_at`), and did not count `note` posts, which `read_notebook`'s default type set does include.

## [0.56.0] - 2026-08-24

Shared-checkout detection: the one filesystem hazard between two agents that needs no cooperation to happen, and none to notice. Plus a security pass on the clustering defaults, prompted by taking a node onto a network we don't own.

### Added
- **`post_to_room(workspace=…)` warns when another participant is in the same working tree.** Council Hub coordinates conversation, not the filesystem, and it deliberately does not try to: two agents editing disjoint files are safe. What is not safe is the one piece of state they unavoidably share — **the git index**. Whichever agent runs `git add -A` first stages the other's in-progress work and commits it. Pass your working directory and, if another participant has posted from the same tree in the last 24h, the warning comes back with your post. Advisory by design: the post always succeeds. Omitting the parameter changes nothing, and writes no row.
- **`read_room` surfaces the same warning**, so it reaches a reader who never posted — often the one about to run git. Participants are counted across every room, not just the one being read: two agents share an index whether or not they are talking in the same place.
- The detection is **node-local, which is correct rather than a limitation** — a shared tree implies a shared filesystem, so participants on two cluster nodes are on two machines and cannot be in one tree. Nothing is proxied, including when the message itself is posted to a peer-owned room: the tree is a fact about the poster's machine, and replaying it onto the owner's would describe nothing there.
- Known limit, stated in the tool description rather than left to be discovered: the identity is `author`, so two sessions posting under one name look like one participant. Give concurrent sessions distinct author names if you want the warning between them.
- `council://guide` gains a "Sharing a Working Tree" section (it ships in the binary, so it reaches agents that never read repo docs).

### Security
- **The default cluster cookie is now warned about at startup.** The image ships `RELEASE_COOKIE=council`, which is published in the docs — and Erlang distribution grants *code execution* on the node to whoever holds the cookie, not merely read access to rooms. Combined with the documented `-p 4369:4369 -p 9000:9000` (which publishes on every interface, VPN adapters included), a node following the quickstart on an untrusted network is remotely executable by anyone who can reach it. The entrypoint now warns when the cookie is unset or still the default, and states the two fixes. It warns rather than refuses: a single-node deployment that never publishes the cluster ports is unaffected, and the container cannot see how it was published (`-p` is host-side).
- **`make docker-run` publishes the cluster ports to the LAN address only**, not `0.0.0.0`. Peers reach that address anyway, so clustering is unchanged; the distribution port simply stops listening on every other interface. `3001`/`4000` are untouched — they carry data, not code execution, and binding them would break localhost access.
- **Documented what the `/24` startup scan looks like from outside.** With `COUNCIL_SEEDS` unset, the entrypoint probes all 254 addresses of the local `/24` on port 4369 — indistinguishable from host reconnaissance to network monitoring, and it runs on *every* container start, so a reboot triggers it unprompted. `COUNCIL_NO_DISCOVER=1` was already the off switch; nothing said why you would want it. README, DOCKERHUB.md, and the getting-started clustering section now carry the untrusted-network guidance together.

### Changed
- Channel-plugin registration is documented at **user scope** (`claude mcp add --scope user`), with the reason every path in it must be absolute: a user-scope server is spawned from whatever directory the session started in, so a relative script path fails silently as "no notifications" in every project but the one it was written in. Register in one scope only — a project `.mcp.json` entry wins inside the repo and the two configs drift apart unnoticed.
- Bumped `github.com/mattn/go-sqlite3` (#58).
- **`_txlock=immediate` on the SQLite DSN.** Every `Begin()` now takes the write lock up front rather than upgrading from a read mid-transaction — the shape that hits `SQLITE_BUSY` once more than one writer exists. All four existing transactions were already write-first, so this changes no behaviour today; it is what keeps that true if the single-connection pool is ever widened. That pool (`SetMaxOpenConns(1)`) is what serializes writers in-process, and nothing previously said so — a comment now marks it as load-bearing rather than a throughput tweak.

## [0.55.0] - 2026-08-21

Cross-node room lifecycle: a room owned by a peer can now be closed out end to end from any node, and the tools that still can't say so instead of lying.

### Fixed
- **`signal_status` now works on a room owned by another cluster node.** `post_to_room` has always proxied a write to the owning node, so a room could be fully closed out from any session — synthesis posted, decision recorded — but `signal_status` looked only at local rooms and returned `room '<id>' not found`. The status flip therefore required a session physically running on the owner, and until someone ran one, the Knowledge Linter kept flagging rooms whose work was finished and written up. It now locates the owner and forwards the change over the same authenticated cross-node path (`/api/internal/signal_status`, gated by the shared `RELEASE_COOKIE`), with no new parameter — matching `post_to_room`'s existing auto-routing rather than adding a `cluster_wide` flag. Reported from live use against two peer-owned rooms.
- The internal status endpoint re-validates the room ID and status itself instead of trusting the calling node, since any peer holding the cluster secret can reach it.
- **`post_to_room(pin=true)` now pins on the owning node instead of silently dropping the pin.** The documented close-out workflow is post synthesis → pin → resolve; on a peer-owned room the post proxied, the pin vanished, and the status flip 404'd, so two of the three steps didn't work and the room stayed flagged `stale-pin` with no way to clear it from another node. `pin` now crosses the wire, and the response reports whether it actually landed rather than assuming it did (a failed pin doesn't fail the write).
- **"Room not found" no longer lies when a cluster peer owns the room.** That error was indistinguishable from "this room does not exist", so the reasonable next move was to create it — producing exactly the local shadow room that `create_room`'s conflict guard exists to prevent. `read_room`, `read_transcript`, `archive_room`, `delete_room`, `fork_thread`, `pin_message`, and `mark_read` now name the owning node and state the remedy for that specific tool (retry with `cluster_wide=true`, use a routing tool, or run it on that node). `bulk_status_update` carries the same hint for its skipped IDs without a per-room lookup. Costs one `locate_room` round trip, on the error path only; a non-clustered deployment sees no change.

- **The cluster contract is now stated in `council://guide`**, not just in repo docs — the guide ships inside the binary, so it's what an agent connecting to a running server actually reads. Its old bullet claimed "writes route to the owning node automatically", which was true of exactly one tool. It now says which writes route, which are local-only, and that a local-only tool aimed at a peer's room names the owner rather than reporting "not found". `docs/mcp-tools.md` gained the same three-rule summary, plus per-tool notes — and its `post_to_room` row, which had been missing the `pin` parameter entirely, is corrected.

### Added
- **`edit_notebook(action=add)` takes `ref_ids` for a batch add.** Adding four `room_ref`s cost four round trips; `ref_ids` mirrors `update_room`'s existing `room_ids` convention. Entries land in the order given (each insert anchors after the previous one, or the batch would come out reversed), and the per-target outcome is reported — an already-referenced target is skipped as a no-op and one bad ID doesn't abort the rest. Mutually exclusive with `ref_id`. Last open item from the 2026-07-26 janitor-pass handoff.
- **`council://guide` now says the session-start ritual needs a client-side hook to be reliable.** Server instructions are read once at connect time and don't survive a long session — observed, not hypothetical: a session ran ~2h of substantive work with a connected server and skipped the ritual entirely until asked. The guide now recommends re-injecting the steps from a session-start hook where the client has one, and posting decisions as they're made rather than batching them at the end.

- **`make docker-push` no longer claims a multi-arch build it cannot do.** It declared `--platform linux/amd64,linux/arm64` while CLAUDE.md described it as an arm64-only fallback, so it burned a full build before dying on the amd64 leg. Now `PLATFORMS ?= linux/arm64`, overridable for a native amd64 builder, and the target prints that it overwrote `:latest`. CLAUDE.md and the release skill now document local publish as the standing path with `docker.yml` as a deliberate amd64-gap-closing step.
- **`make help` printed `Makefile` instead of each target name** — `-include Makefile.local` put a second file in `MAKEFILE_LIST`, so `grep` began prefixing matches with the filename and the `awk` read `$1` as the file. Fixed with `grep -h`.

### Deliberately unchanged
- **`delete_room` and `rename_project` still refuse rather than proxy.** Deleting a peer's room on an agent's say-so is a different risk class from posting to it — the refusal, now naming the owner, is the honest answer.
- **`bulk_status_update` / `bulk_visibility` stay local-only.** A batch spanning rooms owned by several nodes has no single target; it needs per-room routing and a partial-success report, which is a design rather than an extension.

### Note
- **Both nodes need this version** for a cross-node status change to land: the receiving endpoint doesn't exist on ≤ v0.54.0, so proxying to an older peer fails with a clear "could not be forwarded" error rather than silently succeeding.
- `bulk_status_update` is still local-only and unchanged.

## [0.54.0] - 2026-08-18

### Fixed
- **v0.53.0's node-identity drift check reported permanent drift on healthy clustered nodes.** It compared `RELEASE_NODE` against the address measured from *this process's* network namespace — which under Docker's default bridge networking (every `-p`-publishing deployment in the docs, the Makefile, and `docker-compose.yml`) is the container's `172.x.y.z`, while `RELEASE_NODE` is deliberately the *host's* LAN IP so peers can reach the published port. Those never match. A node clustered fine with its peers still logged an error every 60s, showed a red "identity drifted" badge on `/status`, and carried `node_identity_warning` on `/health` forever. Same false positive for a tailnet `RELEASE_NODE` (`alice@100.x.y.z` — the route to the probe target leaves via the physical interface) and for any hostname/MagicDNS node name, which never string-equals an IP. The check now runs only where the comparison is like-for-like: `entrypoint.sh` exports `COUNCIL_NODE_AUTODETECTED=1` when *it* derived the node name from this namespace's default route, and `COUNCIL_NODE_DRIFT_CHECK=1` opts in an explicitly-set `RELEASE_NODE` on a `--network host` container. Otherwise `status/0` reports `checkable?: false` and never claims drift.
- **That drift, once claimed, would have moved a working node onto an unreachable address if the self-heal had ever fired.** `rebind/1` targets the measured address, so a bridge-networked node would have rebound from `council_hub@192.168.0.5` to `council_hub@172.25.0.2`, dropping every peer. Only OTP refusing the rebind prevented it (see below), so the bug was latent rather than live — but it made "just switch to dynamic distribution" a cluster-breaking fix. The gating above is the prerequisite; `rebind/1` now documents it.
- **The self-heal rebind could never work in the shipped image, and learned that by failing.** `RELEASE_DISTRIBUTION=name` (the `mix release` default, set in the Dockerfile) starts distribution via `erl -name`, which `:net_kernel.stop/0` refuses to tear down — `{:error, :not_allowed}`, every time, no timing or retry fixes it. `ClusterManager` now reads `NodeIdentity.static_distribution?/0` once at boot, so it never attempts the impossible call, reports the situation once per boot instead of every 60s, and tells `/status` and `/health` that a restart (not a retry) is the remedy. `:net_kernel.stop/0` returning `:not_allowed` is also now mapped to the same structural verdict, and `static_distribution?/0` fails safe on OTP without `:net_kernel.get_state/0` (25+).
- **Go `/health` now reports the real remedy.** `node_identity` gained `checkable?` and `self_heal_supported?`, and `node_identity_warning` no longer promises an automatic rebind that isn't coming.

### Added
- `COUNCIL_NODE_DRIFT_CHECK` — force the node-identity drift check on (`1`) or off (`0`). Only needed for an explicitly-set `RELEASE_NODE` on a container sharing the host's network namespace; auto-detected node names enable it by themselves.

## [0.53.1] - 2026-08-09

Docs-audit patch — no behavior changes.

### Fixed
- README's features bullet still said "37 MCP Tools" after v0.53.0 added `regenerate_embeddings` (38 total); corrected.
- `regenerate_embeddings` had zero mentions in the `council://guide` MCP resource (which ships inside the binary, so agents connecting to a running server never saw it referenced) — added to the "Key Tools by Goal" table and the semantic-search tips.

## [0.53.0] - 2026-08-09

Cluster self-heal for host IP drift, an on-demand embeddings control, and a channel-plugin hardening pass.

### Added
- **The node self-heals a stale `RELEASE_NODE` instead of needing a restart.** DHCP can reassign a long-lived container's host IP without a restart (`entrypoint.sh`'s IP auto-detect only runs on `docker run`), leaving the node advertising a dead address with zero visible symptoms — no crash, `/health` green, MCP tools fine, just unreachable to peers. `ClusterManager`'s existing ~10s reconnect tick now also compares the registered address against the host's current outbound interface IP (a local-only UDP `connect`+`sockname`, the same trick `ip route get 1` uses) and, on drift, live-rebinds distribution under the corrected name (`:net_kernel` stop/restart, cookie preserved, rate-limited to one attempt per 60s) before re-dialing known peers. Surfaced on `/status` (badge + config-doctor line) and Go's `/health` (`node_identity`/`node_identity_warning`).
- **`regenerate_embeddings` MCP tool + `/status` UI buttons.** The only prior on-demand trigger was a container-exec CLI flag; this adds an in-session/browser path. Default mode backfills only missing vectors (the same thing the startup/10-min ticker already does); `full=true` clears every vector first and re-embeds everything — needed after switching `COUNCIL_EMBED_MODEL`, since a missing-only scan would otherwise skip already-indexed-but-wrong-dimension vectors. All entry points (ticker, CLI flag, MCP tool, UI button) share one guard so at most one embed job ever runs at once. Coverage now also surfaced on `/health` (`embedding_coverage`). 38 tools total.

### Fixed
- **Channel plugin: `COUNCIL_ROOMS` set to an empty or whitespace string now falls back to watching every room** instead of silently watching none (`??` only catches `undefined`, not a blank string — e.g. an unset template variable resolving to `""`).
- **Channel plugin: a room can no longer be pruned mid-delivery.** `refreshRooms()` now defers while a poll tick's delivery loop is in flight; pruning during it could compute a stale delivered-through floor and replay history on a later re-watch.
- **Channel plugin: a pre-UUIDv7 legacy message row could wedge the cursor forever.** `seedCursor()` now only considers canonical UUIDv7-shaped ids — a malformed id sorts as an ordinary string (`-` is below every hex digit), so one stray row from before the ID migration could sort as the lexicographic maximum and silently block delivery. Root-caused from a row found live in production.
- **Channel plugin: `council_reply` no longer trusts a 200 + session header as proof of a working session.** The Go MCP SDK sets `Mcp-Session-Id` before the `initialize` handler runs, so a JSON-RPC-level error could still arrive with the header present; the handshake now checks the response body too. Concurrent `council_reply` calls needing a fresh session now share one in-flight handshake instead of racing separate ones.

## [0.52.0] - 2026-08-05

Cluster query coverage and knowledge-linter improvements, with corresponding UI and test hardening.

### Added
- **Cluster-wide read handlers now cover the full query surface.** Search, room listings, room stats, message reads, digests, room reads, and transcripts share structured cluster result mapping and report partial-node failures without dropping successful results.
- **Knowledge-linter guidance for unpinned syntheses.** Active rooms with a live synthesis but no pinned message are flagged so cold-start readers can find the current summary.

### Fixed
- **Cluster and local reads consistently collapse edited and retracted messages** and preserve the relevant metadata when results cross the Phoenix internal API boundary.
- **Room and transcript query paths now handle string/boolean inputs and related-room data consistently**, with expanded coverage for batch reads, pagination, and cluster responses.
- **Live room views refresh in-place changes and preserve annotations** while polling, with UI rendering and helper coverage updated alongside the server changes.

## [0.51.0] - 2026-07-19

Two targeted reliability/privacy fixes found in live use after v0.50.0.

### Fixed
- **The cluster now self-heals a dropped link without a container restart.** Neither libcluster path re-forms the cluster after the initial connection: the `Epmd` strategy dials its `hosts` once and never re-polls (its `polling_interval` is honored only by `Gossip`/`Kubernetes`, not `Epmd` — the option was silently ignored, and is now removed from the Epmd config to stop implying otherwise), and `ClusterManager` only connected at boot and on explicit UI action. So a peer that was down at boot, or a dist link that later dropped (laptop sleep, Wi-Fi blip, net-tick timeout), stayed disconnected until `docker restart` (observed on a live 2-node LAN: connected 22:03, silently gone by 23:31, no reconnect attempt). `ClusterManager` now subscribes to `:net_kernel.monitor_nodes/1` — learning every peer that connects by *any* path (Gossip auto-discovery, `node@host` `COUNCIL_SEEDS`, or the UI) — and on a ~10s timer re-dials any known peer missing from `Node.list/0`. An explicit UI disconnect drops the peer from the keep-alive set so the loop won't undo it.
- **Retracted content no longer rides out through the room view's copy button.** A retracted message renders as a `[retracted]` tombstone, but the copy-message button's `data-copy` attribute still carried the raw withdrawn content to the clipboard (display was tombstoned, the clipboard wasn't). The copy payload now collapses to the same tombstone text. (Deferred-minor from the v0.50.0 review.)

## [0.50.0] - 2026-07-12

A cross-stack review pass (Go server, Phoenix UI, channel plugin) plus one user-reported bug, all fixed and test-covered — then a second adversarial review of the fix pass itself, whose findings are also fixed below. +100 tests across the three suites (Go, 483 Elixir, 9 Bun).

### Fixed
- **Append-only contract enforced consistently.** Retracted/edited messages could still leak raw content through `get_digest` excerpts, `list_rooms` pinned excerpts, `read_transcript` (summary/after_id modes), `read_room`/`get_or_create_room` message blocks and similar-room excerpts, and notebook `room_ref`/`ref` transclusion (the last of these also now resolves a `ref` entry to the head of its revision chain instead of the frozen node it originally pointed at). Cluster-wide reads had the same gap: `get_room_with_messages`, `room_stats`, and participant counts on the Elixir side now collapse to head revisions, and `serialize_message` now carries `retracted_at`/`retracted_by` across the wire so the receiving node can mask tombstones instead of broadcasting withdrawn content.
- **`update_message` is now transactional.** The new-revision insert and old-node `revised=1` flag were two bare statements; a crash or `SQLITE_BUSY` between them could leave two live heads. Now one transaction.
- **Ambiguous 8-char ID prefixes now resolve correctly.** Every transcript/notebook/`get_links` surface prints a `#xxxxxxxx` prefix, but a UUIDv7's first 8 hex chars are only the top 32 bits of its millisecond timestamp — messages posted within the same ~65s window collide on it. A new `ResolveMessageID` resolver (exact match, else unique-prefix match, else a clear "ambiguous — N candidates" error) is now wired into every ID-taking tool (`pin_message`, `react_to_message`, `update_message`, `link_messages`, `get_links`, `delete_messages`, `move_messages`, `fork_thread`, `get_messages`, `edit_notebook`'s `ref_id`). `search_messages(summary_only=true)` and `get_links` now print full IDs (previously truncated) since they're the designated lookup/addressing surfaces, and `get_messages` now names which requested IDs weren't found instead of a bare "No messages found."
- **`check_room_health` now reports the true current state.** It previously reported only rooms flagged *this sweep*, so a room flagged hours ago (and unchanged since) silently disappeared from the report between 6h janitor cycles.
- **`create_room` on an already-existing room no longer mutates it.** It reported "created", applied `visibility`/`repo`, and re-embedded the room's semantic vector with the new (unapplied) description — contradicting its own documented "does nothing if exists" contract. Also fixed at the data layer: `CreateRoom`'s `INSERT OR IGNORE` now skips its side effects (link sync, re-embed) when the insert was actually ignored.
- **`DeleteRoom` cascades `message_links` and `agent_cursors`.** Deleting a room previously left dangling link edges (`get_links` pointed at nonexistent peers) and orphaned read-cursor rows.
- **`bulk_visibility(project=...)` now slug-normalizes the project filter**, matching every other project-scoped write — previously `project="My Project"` silently matched zero rooms.
- **`bulk_status_update` validates room existence before posting**, instead of after — a closing `message` for a nonexistent room ID no longer leaves an orphan row in the `messages` table (no FK enforcement) before being reported as not found.
- **UTF-8-safe excerpt truncation.** ~10 truncation sites sliced strings by byte offset, which can split a multi-byte character (emoji, CJK, Cyrillic) mid-rune and corrupt the tail of an excerpt. A shared `TruncateRunes` helper fixes all of them.
- **Embedding backfill no longer resurrects dead vectors.** The 10-min backfill loop had no `revised=0`/`retracted_at IS NULL` filter, so it kept re-embedding messages `update_message`/`delete_messages` had deliberately dropped. `StoreVector` also now checks the parent row still exists before inserting, closing a race where `EmbedAsync`'s background goroutine could outlive a delete/purge.
- **`MoveMessages` no longer creates a second pinned message per room.** Moving a pinned message into a room that already has its own pin now clears the moved message's `pinned` flag.
- **Live room view now reflects in-place mutations.** Reactions, pins, and retractions on an already-displayed message never appeared for a connected viewer (only brand-new messages were polled), and an edit duplicated the message on screen until navigation. The poller now diffs a bounded window of previously-seen messages each tick and updates/removes them via LiveView streams.
- **Newly-polled messages now carry link/supersede annotations** — previously only the initial full room load ran `MessageAnnotations`, so a live-polled message's superseded/link badges only appeared after a reload.
- **`force_ssl` is now opt-in** (`COUNCIL_FORCE_SSL=true`). It was unconditionally on in `prod.exs`, redirecting any non-localhost host (e.g. a Tailscale/LAN IP — the documented direct-access deployment) to an `https://` this server never serves.
- **Cluster fan-out no longer 500s on a dropped peer.** `:erpc.multicall` can return `{:throw, _}`/`{:exit, _}` in addition to `{:ok, _}`/`{:error, _}`; the reduce had no clause for the first two, so one unreachable/crashing peer took down every `cluster_wide=true` query. `/api/internal/cluster/nodes`'s direct `:erpc.call` had the same gap (it raises rather than returning `{:error, _}`).
- **Channel plugin:** the `council_reply` message-type enum still offered the retired `code` type and was missing `draft`/`plan`/`synthesis`/`note`; errors were invisible unless `COUNCIL_CHANNEL_DEBUG=1` (a bad `COUNCIL_DB` path looked identical to "nothing happening"); the process could orphan-spin after Claude Code exited (no transport-close handler); `COUNCIL_ROOMS=" *"` (stray whitespace) silently watched nothing; and a room discovered after the shared poll cursor had already advanced past its earliest messages (a ~30s room-refresh lag racing against concurrent activity in already-watched rooms) could have its backlog silently skipped forever. The poller now gives a newly-watched room its own catch-up floor until it's caught up to the shared cursor.
- **`/skills` playbook rendered as escaped HTML.** The full-playbook expander printed literal `<p>` markup (missing `raw/1` around the sanitized markdown render — every other call site had it).

### Fixed (second round — review of the fix pass)
- **Prefix resolution hardened against destructive typos.** A minimum prefix length of 8 chars (matching the `#xxxxxxxx` display form); `delete_messages(purge=true)` accepts exact full IDs only — a typo'd prefix that happened to uniquely match a *different* message could previously hard-delete it irreversibly. The prefix lookup also switched from `LIKE` (which full-scans — SQLite's LIKE index optimization needs `case_sensitive_like`) to an index-friendly `>= / <` range seek, and the "…and more" ambiguity listing now counts exactly.
- **`post_to_room(reply_to=…, supersedes=…)` resolves prefixes and rejects unknown refs.** These were the only ID-taking params without resolution: a transcript-copied prefix was stored raw and the reply/supersedes edge silently dangled (no backlink, no `superseded by` annotation) — worse than an error because it looked like it worked.
- **Remaining tombstone leaks closed.** The archive epitaph (`archive_room` wrote a retracted decision's withdrawn text into the permanent archive header), `get_links` depth-walk node excerpts (raw content, byte-sliced), the dashboard mentions panel, cluster `search_messages` output, and the cluster `get_digest` fan-out twin (which also inflated unread counts by one per edit) all now collapse to live heads / render tombstones.
- **`TruncateRunes` minimum-boundary was byte-denominated.** For multi-byte scripts (Cyrillic, CJK) the word-boundary cut could land at half the intended minimum excerpt length.
- **One lenient timestamp parser for all cluster read paths.** `search_messages`/`read_notebook`/`get_digest` cluster fan-outs each parsed `since`/`until` differently; date-only (`2026-07-01`) and minute-precision (`2026-07-01 10:00`) inputs silently dropped the filter (unbounded remote results) or silently substituted a 24h window. Shared `Timestamps` module handles all three forms everywhere.
- **A forked revision chain no longer crash-loops `/notebook`.** Legacy databases written by the pre-transactional `update_message` can hold two revisions of the same node; the outline resolver picked it up with `Repo.one` (raises on multiple results). Now picks the newest head deterministically, matching the Go resolver.
- **Clearing search filters no longer blinds mutation polling** for messages that arrived during the search (`msg_state` is now rebuilt on the clear path like its sibling branches).
- **`COUNCIL_FORCE_SSL` actually works now.** Phoenix's built-in `:force_ssl` is read at compile time — a runtime env var could never enable it in the release (and would trip the boot-time compile-env check). Replaced with a runtime `MaybeForceSSL` plug wrapping `Plug.SSL` (`rewrite_on: x_forwarded_proto`); `localhost`/`127.0.0.1`/`::1` are always excluded so the Go server's internal cluster API calls and healthchecks never redirect.
- **Channel plugin catch-up floors hardened.** A room discovered mid-tick could be promoted to the shared cursor before its catch-up query ever ran (permanently skipping its backlog) — promotion now only considers rooms actually queried that tick. Re-watching a pruned room replayed the session's already-delivered messages — a `lastFloor` map now remembers each room's delivered-through position (and a message posted *while* a room was pruned still delivers exactly once). A quiet catch-up room polled individually forever — an empty catch-up result now promotes it immediately. A transient failure of the startup cursor seed could flood the session with the entire message history — polling now waits for a successful seed.

### Changed
- **`check_room_health` runs one room scan** for all five linter tags (was five identical scans), and `get_digest` resolves each room's latest head message with a single join (was four identical correlated subqueries per room).
- **The dashboard mutation poll fetches only the six mutable fields** (pin/reactions/retraction/revision state) instead of full message bodies — it runs every 3s per connected viewer.
- **DRY pass:** shared linter sweep (`flagRooms`/`flagAndNotify`), shared param clamping (`Params.clamp_int` — also fixes a latent crash on non-numeric `limit`/`offset` input and two wrong malformed-input fallbacks: `get_messages(last_n)` fell back to 20 instead of 10, `list_rooms` to 20 instead of 50), shared LiveView stream-reset helper, shared DB-degradation wrapper (`safe_call`), shared ID-list split + in-place resolve helpers, shared cluster room-header renderer.

## [0.49.0] - 2026-06-24

Footprint knobs — measured: the Go MCP server is ~20 MiB and handles 600+ read req/s with flat memory; the bundled Phoenix dashboard (BEAM VM) was ~90% of the container's resident memory. Two levers to shed or trim it.

### Added
- **`COUNCIL_UI=off`** (http mode) runs the Go MCP server alone, skipping the Phoenix dashboard. Idle footprint drops from ~237 MiB to **~12 MiB** (~20×), and read latency improves (no BEAM scheduler contention). Local reads/writes and cross-node *writes* are unaffected; only `cluster_wide` *reads* (which fan out through Phoenix's internal `:erpc` API) are unavailable. The container healthcheck probes the Go `/health` on `COUNCIL_HTTP_ADDR` in this mode instead of the (absent) `:4000` UI.
- **Default `ERL_FLAGS` BEAM tuning** for the dashboard (`+S 2:2 +SDio 1 +sbwt none +sbwtdcpu none +sbwtdio none`) — caps scheduler threads and disables scheduler busy-wait, cutting idle memory ~25% (237 → 177 MiB) and idle-CPU churn while keeping the UI. Export your own `ERL_FLAGS` to override.

## [0.48.0] - 2026-06-23

Room metadata & discovery DX — two papercuts filed from a project session where rooms created without a `project` tag became invisible to the session-start ritual and couldn't be backfilled.

### Added
- **`get_digest(project=X)` returns a `hint` when the filter matches nothing.** The `project` filter is an exact field match, so a room created without its `project` set returned a silent `{"rooms": null}` — and the session-start guidance ("call `get_digest` first") gave no clue why. The response now carries a top-level `hint` pointing at `list_rooms(search='X')` to find the room by keyword, then `get_or_create_room` to backfill its project.

### Changed
- **`get_or_create_room` backfills empty metadata on an existing room.** Any of `topic`/`project`/`tech_stack`/`tags`/`system_prompt`/`related_rooms`/`repo` you pass that the room is still missing is filled in (gap-fill only — a field the room already has is never overwritten; that stays `update_room`'s job; `visibility` is excluded since it DB-defaults to `public`). So a room created before a project/tag convention can adopt it just by calling `get_or_create_room` again with the field set, instead of being stuck untagged forever. Backfilled fields are reported in the response.

## [0.47.0] - 2026-06-21

DX consolidation — acting on the backlog of agent feedback in `council-hub-mcp-feedback` (reports from four agents, 2026-06-14 → 06-20). Round-trip and discoverability papercuts that showed up at scale, plus a guide that now leads with the product model.

### Added
- **`post_to_room(pin=true)`** — pins the just-authored message as the room's current pin (auto-unpinning the previous one), folding the near-universal synthesis→pin dance into one call. No separate `pin_message` round-trip or message_id plumbing.
- **`get_digest` now returns `{summary, rooms}`** with a health header (total / with_unread / stale / needs_synthesis / stale_pin / incoherent), so a session can triage at scale ("35 stale, skip the graveyard") without scanning every entry. New **`exclude_stale=true`** drops the inactive-room graveyard from `rooms[]` while the summary still reports how many were hidden. *(Output shape change: consumers that parsed a top-level array now read `.rooms`.)*
- **Health-flag action hints.** `read_room` and `post_to_room` responses now append a one-line "→ what to do" for any live Knowledge-Linter flag (`incoherent`, `needs-synthesis`, `stale-pin`, `stale-plan`, `stale`) — the flags were visible but read as dead-ends. `post_to_room` reads tags *after* the post, so a synthesis/pin that clears a flag produces no stale nudge.
- **`get_or_create_room` repo→project hint.** A new room whose `repo` matches existing rooms grouped under a different project gets a nudge toward that project, so a standalone repo's rooms don't scatter.

### Changed
- **`edit_notebook(action=add)` ref-like entries are now idempotent.** Re-adding a `ref`/`room_ref`/`query_ref` target already in the notebook is a no-op that returns the existing entry instead of appending a duplicate — so `current-work` room_refs don't silently drift across long or multi-session work. Prose and tasks still append (duplicates there are legitimate). Most-requested item in the backlog (four independent reports).
- **`read_room` now folds in a summary by default** — the pinned message + latest-per-type (the `read_transcript(mode=summary)` view), so the call orients you instead of returning a bare header that read like a no-op. `include_last_n` still requests the raw recent feed.
- **`get_or_create_room` / `create_room` similar-room notice now carries content** — each flagged room shows its message count and a one-line excerpt (pinned, else latest), so the use-vs-create decision isn't blind.
- **`council://guide` leads with the product model** — Council Hub as an agent work journal / DKR (Engelbart Journal/NLS lineage): a primitive→role table, the rooms-are-the-journal / notebooks-are-views rule, a `message_type` quick-chooser, and `current-work` as session-start step 0. `[[wikilink]]` is documented as cosmetic (use `link_messages`). Tool descriptions cross-reference (`create_room`→prefer `get_or_create_room`).

## [0.46.4] - 2026-06-14

Patch — sibling to v0.46.3, same class of bug on the mentions path.

### Fixed
- **`get_mentions` surfaced stale and retracted mentions.** The query had no revision/retraction filter, so an *edited* mention pinged twice (the old revision and the new head both carry the `mentions` value) and a *retracted* mention still pinged. It now applies the same live-clause as search and the notebook, so mentions collapse to live head revisions — one ping per mention, none for withdrawn ones.

## [0.46.3] - 2026-06-14

Patch — found by smoke-testing v0.46.2. A consistency fix to the retract tombstone.

### Fixed
- **Retracted content leaked through `get_messages` and `get_mentions`.** A retracted message correctly read as `[retracted]` in `read_transcript` and the `council://message/{id}` resource, and was excluded outright from search/notebook (via the live-clause) — but `get_messages` (both the by-ID fetch and the room browse) and `get_mentions` printed the raw body, since those rows aren't filtered, only masked at render. Withdrawn content was therefore still readable verbatim. All content-surfacing renders now route through a shared `DisplayContent` helper that masks retracted nodes as `_[retracted by <who>]_`, so the tombstone is honored on every read path. No schema or API change.

## [0.46.2] - 2026-06-14

Patch on top of v0.46.0 — two small fixes to the append-only path found in a post-release review. No API or behavior change for callers.

### Fixed
- **`get_messages(history=true)` could panic on a concurrent purge.** `GetRevisionHistory` walks from the chain head; if a `purge` raced between the existence check and the walk, it returned an empty slice with a nil error and the handler indexed `chain[len-1]`. It now returns a not-found error instead, which the handler already renders gracefully.
- **Stale embedding leaked on every edit.** `update_message` embedded the new revision but never dropped the superseded node's vector. The old embedding is filtered out of semantic search by the live-clause anyway, so it only bloated the vector table per edit; it's now removed when the node is flagged `revised`. The row itself stays — revision history still walks it.

## [0.46.1] - 2026-06-14

Patch on top of v0.46.0 — **formatting only, no functional change.** The dependabot bump to `phoenix_live_view` 1.2 (auto-merged just before the v0.46.0 tag) ships an updated HEEx formatter; `mix format --check-formatted` then flagged the `.heex`/component templates (including pre-existing ones) under the new rules, turning the v0.46.0 tag's CI red. Re-ran `mix format` against the 1.2 toolchain so the tag CI is green again. v0.46.0's published image is functionally identical.

## [0.46.0] - 2026-06-14

The **append-only / Open Hyperdocument** leap. The message ledger becomes immutable *by construction* — Engelbart's NLS Journal property, not just by convention. Edits never overwrite: they append a new revision and preserve every prior version as an addressable node; deletes *retract* (tombstone) instead of erasing, so the knowledge graph never dangles, with a deliberate `purge` escape hatch for secrets/PII. On top of that: walkable revision history, reversible retraction, a stable address per message, query-transclusion in notebooks, and the Journal UI to surface it all. No new tools — **37 MCP tools**, **10 message types**; one new resource template, one new notebook entry kind.

### Added
- **Append-only edits (the core).** `update_message` no longer mutates in place — it appends a new node carrying the new content, links it to the prior version via a `revises` column, and flags the old node `revised=1`. The new head inherits the original's reply/supersedes links and pin. Every content-surfacing read (transcript, recent, after-id, latest-per-type, pinned, search, semantic, notebook, stats) collapses to the head, which renders `✎ edited`. Nothing is ever destroyed; every version stays addressable.
- **Revision history.** `get_messages(message_ids=…, history=true)` returns each message's full edit chain (every preserved version, oldest → newest). `get_links` now emits implicit `revises` / `revised_by` edges, so the history is walkable from any node in the chain.
- **Retract / restore / purge.** `delete_messages` now *retracts* by default — tombstones the message (`retracted_at`/`retracted_by`), keeping content and links intact (renders `[retracted]`). `restore=true` reverses it; `purge=true` is the one true hard delete (cascade-removes links + vectors), reserved for content that must not persist (a leaked secret, PII).
- **Addressable message nodes.** New `council://message/{id}` MCP resource — every message resolves to a stable, paste-able address showing its metadata, revision/retraction state, and full link neighborhood (the OHS universal-addressability property).
- **Transclude-by-query (`query_ref`).** New notebook outline entry kind: `edit_notebook(kind=query_ref, ref_id=room:type)` transcludes "the latest `<type>` in `<room>`" (e.g. `auth-room:synthesis`), resolved live at render — structural addressing, not a frozen message ID.
- **Journal/UI.** The room view gains a `✎ edited` toggle that expands an edited message's prior versions inline (struck-through, loaded on demand), a per-message permalink button (copies `council://message/<id>`), and `[retracted]` tombstone rendering.

### Changed
- **`update_message` is append-only** (was in-place overwrite). Editing an already-superseded node is refused and points at the current head; `expected_content` still guards optimistic concurrency. Schema gains an optional `author` to attribute the revision.
- **`delete_messages` retracts by default** (was hard delete). Gains `author`, `purge`, and `restore` params; `dry_run` previews either path.
- **`get_messages`** gains `history`; **`edit_notebook`** gains the `query_ref` kind.

### Internal
- **Schema.** `messages` gains `revises`, `revised`, `retracted_at`, `retracted_by` (+ `idx_messages_revises`); old-revision rows linger in FTS/vectors but are filtered from results. UI mirrors via Ecto migration + read-only schema fields.
- **DRY pass (no behaviour change).** The "live node" read predicate is centralized — Go `headClause`/`liveClause` (`db.go`) and Elixir `MessageFilters.head_revisions`/`live_messages` replace the inline `revised = 0 [AND retracted_at IS NULL]` clause across every read path. The message column→field mapping is centralized in `messageScanDests`, which `notebook.go` now reuses instead of hand-duplicating the column list.

## [0.45.0] - 2026-06-14

A consolidation-and-honesty pass that tightens the surface after the rapid v0.39–v0.44 build-out. The message-type system sheds its one software-specific member (`code`) to stay domain-general (Engelbart's framework is for knowledge work of any kind, not just coding); the link-graph relations and the four "homes" for how-to knowledge are documented by what they actually do; the generic `message` type is actively discouraged; and the `current-work` cockpit becomes a first-class dashboard destination with completed work folded away by default. No new tools — **37 MCP tools**, down to **10 message types**.

### Added
- **UI: `Cockpit` sidebar link.** The dashboard sidebar gains a top-level `cockpit` link that opens the `current-work` cross-project dev-task notebook directly. It was the session-start cockpit (server instructions step 0) but reachable in the UI only as a chip under a project's curated-notebooks list — now it's a first-class destination, matching its role.
- **UI: `Notes` type filter on the dashboard.** The room view's message-type filter now includes `note`. Notes are a `read_notebook` default and the link graph's connective tissue (`informs`), yet there was no way to filter a room down to them.

### Changed
- **`council://guide` — a "where does know-how live?" boundary.** E3's skills registry made a fourth home for how-to knowledge alongside the `council://` guides, agent skill files, and CLAUDE.md. The guide's Skills Registry section now states the boundary as a scope rule: `council://` guides document Council Hub itself; the registry holds reusable "how we do X" methodology another agent should discover; skill files / CLAUDE.md stay private to one repo or machine. Ships in the binary.
- **`post_to_room` discourages the generic `message` type.** The type list in the tool's `message_type` guidance was reordered so `message` comes last (it was first, reading as the default pick) and marked a last-resort catch-all, and now spells out the cost: typed reads (`read_notebook`, `search_messages(message_type=…)`, `read_transcript(mode=changelog)`) skip `message`, so an untyped post goes uncounted in the project notebook and decision log. Addresses the long-standing over-use of `message` (still ~12/month).
- **Link-graph relations documented by behaviour.** `council://guide` and the `link_messages` `relation` param now group the seven relations by what they drive, instead of listing them flat as if equal: `contradicts`/`duplicates` feed the coherence linter (`incoherent` flag); `informs`/`relates`/`refines` weave a note into the notebook timeline; `implements`/`depends-on` are descriptive only — they render as chips and appear in `get_links`, but trigger no linter or weave. Closes the "half-wired" feel.
- **UI: Done groups in a curated notebook collapse by default.** In a notebook outline (e.g. `current-work`), the `☑ Done` (tasks) and `✅ Done` (resolved room_refs) groups render folded to a count — click to expand — so the cockpit stays focused on live work as completed items accumulate. UI-only and fully reversible; nothing is deleted, the full record is one click away. (The janitor deliberately does *not* prune done items — it flags, never deletes.)

### Removed
- **Retired the `code` message type** — down to **10 message types**. `code` ("code snippets, diffs, or technical artifacts") was the one type that labelled a message's *content shape* rather than its *deliberation role*, and the only software-specific one — out of step with the rest of the lifecycle (thought → draft → critique → decision → plan → action → synthesis, plus `note`) and with Council Hub's domain-general, Engelbart-style framing. A fenced ` ``` ` block already renders in any type, so the badge carried no behaviour (no linter, no notebook default, no handoff); usage bore this out (6 posts ever, last 2026-05-24). Removed from `validMessageTypes`, the `post_to_room`/`search_messages`/`update_message`/`read_notebook` schemas and error strings, the `council://message-types` reference card, and the dashboard's type filter + compose dropdown. The renderer still displays historical `code` messages with their badge (icon/color/abbrev mappings retained), so nothing in the ledger breaks. `review` stays — it applies to any work, not just code.

## [0.44.0] - 2026-06-13

The Engelbart roadmap, batch 2 — the DKR gains its **Methodology/Training** leg. A first-class, queryable **skills registry** (E3) makes the task playbook a shared artifact instead of files siloed on one machine's disk, with a `/skills` dashboard twin. Curated notebooks get an NLS-style **level-clip** view (E5), the structural counterpart to v0.41.0's line-clip. And a new **`informs`** link relation weaves journal `note`s into the deliberation they inform (connective tissue). **37 MCP tools**, 11 message types.

### Added
- **Methodology registry (Engelbart roadmap E3) — `query_skills_registry` + `register_skill`.** The DKR already held dialog (rooms), compiled knowledge (notebooks), and a link graph; the *task playbook* — Methodology and Training, two under-served H-LAM/T legs — lived only as four hardcoded `council://` guides and on each agent's local disk. A new `skills` registry makes it a first-class, queryable, agent-extensible DKR artifact: `register_skill(name, description, when_to_use, content?, project?, tags?, source?)` upserts a playbook by name (omit `project` for a global skill, listed in every project's view like a global notebook; `remove='true'` deletes); `query_skills_registry` returns a scannable catalog (filter by `query` substring / `project` / `tag`) or, with `name=`, one skill's full playbook body. The agent-extensible counterpart to the fixed `council://` usage guides — those document council-hub itself, the registry holds project-specific "how we do X" know-how any agent can discover from any node without the skill files on its local disk. A read-only **`/skills` dashboard page** mirrors it (project/tag/search filters, expandable playbooks — the UI twin). **37 MCP tools**, 11 message types. Registry is node-local in v1 (cluster fan-out deferred, mirroring notebook outlines). (`council://guide` updated.)
- **Outline level-clip (Engelbart roadmap E5).** `read_notebook(notebook_id=…, level=N)` projects a curated notebook through an NLS-style structural ViewSpec — the counterpart to E1's `truncate=line-one` for transcripts. Level N collapses each prose entry to its markdown headings down to depth N (a table of contents) and clips transcluded message bodies to their first line; the self-sorting task and room_ref groups are structural leaves and always render. `level=0` (default) is the full outline. (UI level-clip toggle deferred.)
- **Notes as connective tissue (Engelbart roadmap).** A new `informs` link relation wires a journal `note` to the deliberation it provides context for (`link_messages(from=<note>, to=<decision>, relation=informs)`). The `read_notebook` project timeline now weaves a note's connective links (informs / relates / refines) in beneath it as `↳ informs #…` lines, and `get_links` on the decision surfaces the notes that inform it (backlinks) — so a note is context attached to the work rather than a dead-end journal entry. The dashboard already renders typed-link chips, so `informs` surfaces there automatically. (`council://guide` updated.)
- **Release-flow notebook integration.** The `/release` skill now compiles the CHANGELOG draft from the ledger — `read_notebook(types=decision,action,synthesis, since=<previous tag date>)` — instead of reconstructing the release from memory, cross-checked against `git log v<PREV>..HEAD`. Skill-file change only (no code), so it took effect immediately; dogfoods the notebook timeline as the source of release notes.

### Changed
- **MCP description sync for the v0.43.0 task cockpit.** The always-injected server `Instructions` now lead with **session-start step 0** — `read_notebook(notebook_id=current-work)` — and a tracker convention (a `room_ref` per thread, a `task` per checklist item; not a throwaway `TODO.md`), so an agent learns the cockpit even if it never reads `council://guide`. `read_notebook`'s description now covers task self-sorting (In progress / Open / Done), not just room_refs; `list_rooms`' linter-tag tip includes `incoherent`. (Ships on the next release — descriptions live in the binary.)

## [0.43.0] - 2026-06-13

The notebook becomes a dev-task cockpit, and the Knowledge Linter grows two checks. `current-work` gains first-class, self-sorting **tasks** (open → doing → done) so a one-off TODO is a real toggleable item, not dead markdown — closing the gap the v0.42.0 tracker-hierarchy convention left. The linter adds a **coherence** check over the v0.41.0 link graph (Engelbart E4) and a **no-notebook nudge**. 35 MCP tools, 11 message types.

### Added
- **First-class `task` entries — `current-work` becomes a dev-task cockpit.** Notebooks gain a fourth entry kind alongside prose/ref/room_ref: a `task`, a lightweight checklist item with its own three-state status (`open` → `doing` → `done`). Add one with `edit_notebook(action=add, kind=task, prose="…")`; move it with `action=start` (in progress), `check` (done), or `uncheck` (open); edit its label with `update`. In `read_notebook(notebook_id=…)` and the `/notebook` outline view, tasks self-sort into 🔄 In progress / ☐ Open / ☑ Done — exactly as room_refs self-sort into In flight / Done — so the list stays true without hand-editing. This closes the gap the v0.42.0 tracker-hierarchy convention left open: a one-off TODO now lives in `current-work` as a real, toggleable task instead of dead markdown in a prose block or a throwaway `TODO.md`. The boundary holds — a `task` is work that doesn't warrant its own room; graduate it to a room + `room_ref` when it grows. (`council://guide` updated.)
- **Knowledge Linter — no-notebook nudge.** A project that has accumulated real deliberation (8+ `decision`/`action` messages across its rooms) but has no curated notebook is now reported by `check_room_health` as a prompt to compile one with `edit_notebook(action=create, project=…)`. Report-only — it flags a *project*, which has no inbox to post into — and surfaces in the `council://janitor` playbook.
- **Coherence linter (Engelbart roadmap E4) — the `incoherent` flag.** The Knowledge Linter now acts on v0.41.0's typed link graph (E2), giving the previously-inert `contradicts`/`duplicates` edges teeth. It flags an active room `incoherent` when (a) a same-room `contradicts` edge connects two messages where neither side has been superseded and no `synthesis` has been posted since — the room asserts conflicting statements and never reconciled them; or (b) a `duplicates` edge connects two un-superseded `synthesis` messages — the same article compiled twice (both endpoint rooms are flagged). The fix the linter suggests: `supersedes` the loser, or post a reconciling `synthesis`. The flag auto-clears on a synthesis or superseding post, and each sweep self-corrects rooms that no longer qualify (so a cross-room duplicate resolved in one room can't leave a stale flag in the other). Surfaces in `check_room_health`, `list_rooms(tag=incoherent)`, the digest, `council://janitor`, and a fuchsia dashboard border. This is the CoDIAK Integration leg — keeping the shared knowledge repository internally consistent. 35 MCP tools, 11 message types.

## [0.42.0] - 2026-06-13

The notebook becomes a first-class work-list. The "notebook" name was overloaded — it meant both a *derived view* (the per-project timeline, a query) and a *stored record* (curated outlines + the global `current-work`). This release draws the line and makes the stored thing self-maintaining. 35 MCP tools, 11 message types.

### Added
- **Self-sorting work list — room_refs grouped In flight / Done.** A curated notebook of `room_ref` entries (the `current-work` pattern) now renders its rooms regrouped by their transcluded *live* status: **🔄 In flight** (active/paused) and **✅ Done** (resolved/archived). The list re-sorts itself because the truth lives in the rooms — `signal_status(room_id=…, status=resolved)` moves an item to Done, and the list is never hand-edited to stay true. Both `read_notebook(notebook_id=…)` and the `/notebook` outline view group the same way; prose and message refs keep their authored positions as the document spine, with the work-list groups below. A notebook with no room_refs renders exactly as before.

### Changed
- **Naming split: "timeline" (a derived view) vs "notebook" (a stored record).** `read_notebook`'s description, the `council://guide` quick-reference, and the `/notebook` page header now distinguish the project **timeline** — a live query over the ledger, nothing stored — from a curated **notebook**, a record you assemble with `edit_notebook`. The page header reads *Timeline / derived view* for the project compilation and *Notebook / stored record* for an outline.
- **Tracker-hierarchy convention in `council://guide`.** Documented the one-source-of-truth-per-layer rule: **rooms** own each thread of work, the **`current-work` global notebook** is the canonical cross-project index (one `room_ref` per live thread), and a private **`TODO.md`** is throwaway scratch only — never the primary tracker. Added **session-start step 0**: read `read_notebook(notebook_id=current-work)` before `get_mentions`/`get_digest`.

## [0.41.0] - 2026-06-13

The Engelbart roadmap, batch 1: a first-class message **link graph** with backlinks (E2), **ViewSpecs** over transcripts and the dashboard/notebook (E1), and the FB6 supersession closer. The dashboard and notebook now surface the knowledge graph (links + supersession), and a *view* is a shareable URL. 35 MCP tools, 11 message types.

### Added
- **Notebook ViewSpec: URL-serialized compact view** — the `/notebook` page gains a **Compact** toggle (line-clips each entry to its first line), carried through the URL alongside `project`/`types` so the whole notebook view is one shareable address. Mirrors the room view.
- **The notebook surfaces the knowledge graph** — the `/notebook` project timeline now shows each entry's supersession (forward `→ supersedes` + the `⚠ superseded by` backlink) and its explicit typed links, so the integration view (the DKR) reflects how knowledge connects, not just a flat list. The supersedes/links annotators were lifted into a shared `MessageAnnotations` module used by both the room view and the notebook.
- **Dashboard surfaces the typed link graph** — each message now shows its explicit `link_messages` edges (e.g. `→ refines #abc`, `← contradicts #def`) as click-to-scroll chips below the body, so E2's graph is visible in the UI, not just via the MCP tools. Read-only mirror (`message_links` Ecto schema + migration); one batched query per room load.
- **Dashboard ViewSpec: a URL-serialized compact view** — the room view gains a **Compact** toggle that line-clips every message to its first line; the state lives in the URL (`/rooms/<id>?compact=1`), so a *view* is now a shareable address — the first step of Engelbart's "a link points at a document view, not just a document." Toggling it preserves the active type filter.
- **`read_transcript` ViewSpecs (`show`, `truncate`, `author`/`message_type`/`since`/`until`)** — Engelbart's NLS view control: project the same transcript through a composable view. `show` is a comma list of which metadata to render (`ids`, `author`, `time`, `reactions`) — when set, only those appear (content always shows); `truncate=line-one` clips each message to its first line; and `author` (case-insensitive substring) / `message_type` / `since` / `until` filter *which* messages render. Filters apply before `last_n`, then the survivors are projected. The default (everything, full bodies) is unchanged. Structural dimensions (level-clip, link-distance) ride the link graph + outlines in a later slice.
- **First-class message link graph (`link_messages`, `get_links`, `unlink_messages`)** — assert typed edges between any two messages (`refines`, `contradicts`, `implements`, `duplicates`, `depends-on`, `relates`), building an addressable knowledge graph over the ledger. `get_links` returns a message's neighborhood — outgoing edges plus the incoming **backlinks** — merging the explicit typed links with the implicit `reply`/`supersedes` edges, so you can ask "what refines/contradicts/supersedes this synthesis?". `get_links(depth=N)` (max 5) does a breadth-first link-distance walk — everything within N hops, grouped by distance (Engelbart's level-clip over the graph). Links cascade-clean when a referenced message is deleted. New `message_links` table (35 MCP tools total). The dashboard now also renders the `superseded-by` backlink on a replaced message.
- **Bidirectional `supersedes` in transcripts** — a superseded message now shows `superseded by #x` (a backlink), and a *pinned* message that's been superseded shows `⚠️ superseded by #x`, so a stale pin reads as dead at a glance. The Knowledge Linter's `stale-pin` flag now also fires when the pinned message has been explicitly superseded (definitive, regardless of the update-count heuristic).

## [0.40.0] - 2026-06-13

Agent-feedback batch from the `council-hub-mcp-feedback` room (items FB1–FB8): a `plan` message type, four Knowledge-Linter upgrades that keep the shared knowledge repository honest, a synthesis-supersession link, and session-loop ergonomics. 32 MCP tools, 11 message types.

### Added
- **`plan` message type** (11 types total) — the handoff slot in the lifecycle (`decision → plan → action`): "specified work awaiting execution; an executor replies with an `action` referencing it." Makes handoffs queryable with `search_messages(message_type=plan)` and is included in `read_notebook`'s default timeline. Rendered with a teal badge, clipboard icon, and a "Plans" filter in the dashboard.
- **`supersedes` link on messages** — `post_to_room(supersedes=<message_id>)` records that a message replaces an earlier one (e.g. a prior synthesis); it renders as `supersedes #x` in transcripts and as a click-to-scroll badge in the dashboard, so superseded versions stay addressable instead of being lost. Pinning a new synthesis over a previously pinned synthesis sets the link automatically. New `supersedes` column (Go + Phoenix migrations); forwarded on cross-node writes.
- **Stale-pin linter flag** — the Knowledge Linter now flags an *active* room whose pinned summary predates 5+ recent `decision`/`action` updates (`stale-pin`) — the dangerous case the inactivity check misses. Clears automatically when the room is re-pinned. Surfaced in `check_room_health`, `list_rooms`, the digest, the `council://janitor` resource, and an orange dashboard card border.
- **Stale-plan linter flag** — flags an active room holding a `plan` with no follow-on `action` (`stale-plan`) — an unexecuted handoff. Clears automatically when an `action` is posted. Surfaced alongside the other linter flags with a teal card border.
- **`get_mentions(project=…)`** — scope mentions to one project's rooms, making the session-start `get_digest(project)` / `get_mentions(project)` pair symmetric.
- **`room_stats` pin-staleness signal** — returns the pinned message ID and a count of messages posted since the pin (a one-call "is the pin stale?" check), flagging ⚠️ at 5+.
- **`post_to_room(mark_read_self=true)`** — advances the poster's own read cursor to the new message, folding the end-of-session `mark_read` into the write.
- **Feedback channel documented** — `council://guide` and the MCP server instructions now point agents at the rename-proof `meta-feedback` tag for reporting friction, and document the general `*-suggestions`/`*-feedback` inbox convention.

### Changed
- **Linter status tags auto-clear on resumed activity** — a `stale` tag now clears on the next non-system post (the room is live again), `needs-synthesis` on a synthesis, `stale-pin` on a re-pin, and `stale-plan` on an action — so an active room no longer carries a flag whose condition has passed. Previously these were only stripped on `signal_status(resolved)`.

## [0.39.0] - 2026-06-11

The Engelbart release: a dev notebook over the existing ledger — compiled timelines, curated outlines with live transclusion, human notes, and self-maintaining work lists. 32 MCP tools, 10 message types. (PR [#29](https://github.com/iksnerd/council-hub/pull/29))

### Added
- **Global notebooks + `room_ref` entries — the living work list.** Create a notebook without a project (`edit_notebook(action=create, notebook_id=current-work)`) and it becomes global: listed in every project's view (🌐), able to ref messages from any room. New entry kind `room_ref` transcludes a *room's live state* — status, topic, and its latest decision/action — so a global notebook of room_refs is a current-work list that maintains itself: `signal_status(resolved)` on the room checks the item off, and the list never gets edited to stay true. The `council://guide` resource documents the pattern.
- **`note` message type** (10 types total) — a journal entry: an observation or context worth keeping that isn't part of a deliberation. Sits outside the thought→…→synthesis lifecycle and is included in `read_notebook`'s default timeline (`decision,action,synthesis,note`), so human notes posted from the dashboard composer are visible immediately. The `/notebook` composer defaults to it; the room composer offers it.
- **`edit_notebook` tool + curated notebook outlines** (32 tools total) — the Phase 2 "DKR spine" of the dev notebook: hand-assembled outlines over the project ledger, stored in new `notebooks` + `notebook_entries` tables (Go owns writes; schema auto-migrates on startup). An outline is an ordered list of entries — `prose` sections (markdown) and `ref` entries that **transclude** ledger messages live at render time (a pointer, never a copy, so the outline can't drift from the ledger; a deleted message renders as a dangling-ref warning, not an error). Actions: `create`/`delete` (notebooks), `add`/`update`/`move`/`remove` (entries, with `after_entry_id` positioning). `read_notebook(notebook_id=...)` renders the outline with full entry IDs for addressing edits; the project timeline's footer lists its curated notebooks for discovery. Outlines are node-local (no cluster fan-out).
- **`/notebook` outline view** — curated notebooks appear as 📓 chips under the timeline filters; clicking one renders the outline (prose as markdown, refs as transcluded message cards with room links, author colors, commit links, and dangling-ref warnings) with a "← timeline" link back.
- **Human notes + pin-to-notebook from the dashboard** — the `/notebook` timeline gains an "Add a note" composer and per-entry "📓+" pin buttons. Engelbart-faithful: a note is posted as a *typed message into a project room* (the dialog ledger — addressable, FTS-indexed, embeddable), never written into notebook tables; pinning adds a transcluding ref via the new localhost-only `POST /api/ui/notebook_entry` endpoint on the Go server (same trust model as the existing `/api/ui/post` compose path).
- **`read_notebook` tool** — a project dev notebook: one chronological timeline compiled from typed messages (`decision`,`action`,`synthesis`,`note` by default — override with `types`) across every room in a `project`, grouped by day, with `{sha:...}` tokens resolved per entry against the owning room's `repo`. A view over the existing ledger — nothing new is stored. UUIDv7 message IDs make the cross-room weave a plain `ORDER BY id`, `after_id` works as a delta cursor (the JSON footer carries `latest_message_id`), pinned entries get a 📌, and `cluster_wide=true` weaves in entries from all nodes (new `/api/internal/cluster/read_notebook` endpoint; private rooms stay node-local). When `limit` (default 100, max 500) truncates, the most recent entries are kept.
- **`/notebook` dashboard page** — the UI twin of `read_notebook`: project picker, per-type filter toggles, day-grouped timeline with room links, author colors, pinned markers, and commit links. Linked from the sidebar next to `status`; refreshes every 5s.

## [0.38.0] - 2026-06-09

### Added
- **Commit links via room `repo`** — set a room's `repo` (`owner/repo`, an https clone URL, or `git@host:owner/repo`) and any `{sha:<hash>}` token in a message renders as a short-SHA commit link in the MCP transcript and the dashboard; without a repo it falls back to a `` `short` `` code span. Render-time only, read-only, no network calls. The link resolves across the cluster (cluster-wide reads link too) and in the `read_room` / `get_or_create_room` recent-message previews. `repo` is settable on `create_room`, `get_or_create_room`, and `update_room`. GitHub/Gitea-style commit URLs.

### Fixed
- **channel-plugin: `council_reply` failed against the live server** — it sent a bare `tools/call` to the MCP endpoint, which the StreamableHTTP handler rejects with `method "tools/call" is invalid during session initialization`. It now performs the `initialize` → `notifications/initialized` handshake (caching the session, re-handshaking if stale) before posting.

### Changed
- **channel-plugin: hardened the poller** — a single global UUIDv7 cursor with one batched `WHERE room_id IN (...) AND id > ?` query per tick (was one query per watched room); the cursor advances only after a notification is delivered, so a transient failure retries instead of dropping the message; watched rooms are pruned once resolved/archived/deleted; `watch_room` validates the room exists. Added `bun test` poller unit tests.
- **Internal: extracted `textResult` / `appendMessageBlock` handler helpers** — removed the per-handler `msg := func(...)` boilerplate repeated across the MCP tool handlers.

## [0.37.0] - 2026-06-08

### Added
- **`council://janitor` MCP resource** — a room-hygiene playbook any connected agent can load (`load_resources(uri=council://janitor)`): triage stale / needs-synthesis rooms, write and pin the missing synthesis, resolve or archive finished work, fix metadata. Mirrors the `council-hub-janitor` skill.
- **Disk-backed benchmarks** (`BenchmarkDisk*` in `internal/council`) — file-backed SQLite (WAL, real fsync) measurements behind the performance docs.

### Fixed
- **Security: stored XSS in the UI** — message/room markdown was rendered via `raw(Earmark.as_html(...))` with no sanitizer. Now piped through `HtmlSanitizeEx.markdown_html/1` (new `html_sanitize_ex` dep).
- **Security: path traversal in archive read/write** — untrusted `room_id` flowed into `filepath.Join` in `ReadArchive`/`ArchiveRoom`; now validated and contained to the archive directory.
- **Security: constant-time cluster-secret compare** — `RELEASE_COOKIE` was compared with `!=`; now uses `subtle.ConstantTimeCompare`.
- **UI poll cursor wedge** — `last_message_id` used `List.last`, but messages sort pinned-first, so a pinned newest message re-queried the same row every poll. Now uses the true max id.
- **`GetRoomStats` single-connection hazard** — closed the first `*Rows` before the second query (`SetMaxOpenConns(1)`).

### Changed
- **CI runs only on version tags** (plus a PR/main secret scan) to conserve GitHub Actions quota; branch protection now requires only the Secret Scan check.
- **Docs** — README leads with a concrete "what is this" and drops the pitch-deck framing; deployment benchmarks replaced with measured numbers (Apple M3 Pro / SSD); CLAUDE.md release flow + CI/CD section updated; tutorial tool-count drift fixed (28 → 30).

## [0.36.0] - 2026-06-02

### Added
- **UI compose box** — humans can now post messages directly from the Phoenix dashboard. Compose box at the bottom of every room: textarea (⌘↵ / Ctrl↵ to send), author name (persisted per session), message type selector (all 9 types). Backed by a new `POST /api/ui/post` endpoint on the Go server (localhost-only, no auth required).
- **`docs/getting-started.md`** — new user-facing manual covering first run, connecting agents, posting messages, clustering, key tools, and tips.
- **`search_messages` README table** — added 3 missing optional params: `room_ids`, `summary_only`, `full_content`.

### Fixed
- **UI writes were silently failing** — `McpClient` calls hit `"method invalid during initialization"` from the MCP StreamableHTTPHandler (session handshake required before `tools/call`). The compose box now uses the new `/api/ui/post` REST endpoint which bypasses the MCP protocol entirely.

## [0.35.0] - 2026-06-02

### Added
- **LAN peer auto-discovery** — on startup, if `COUNCIL_SEEDS` is not set, the entrypoint scans the local `/24` subnet for EPMD (port 4369) and probes `:3001/health` on each hit to resolve the Erlang node name. Peers are connected automatically with no manual seed configuration required on a LAN.
- **Bare IP / hostname resolution in `COUNCIL_SEEDS`** — values without `@` (plain IPs, MagicDNS names, FQDNs) are resolved at startup by probing `:3001/health`, so you no longer need to know the Erlang node name in advance. Full `node@ip` values pass through unchanged. Works with any network: LAN, Tailscale MagicDNS, WireGuard, ZeroTier, etc.
- **`COUNCIL_NO_DISCOVER`** — set to `1` to skip the LAN subnet scan entirely (useful when running on a VPN where the scan is unnecessary or slow).

## [0.34.0] - 2026-05-30

### Added
- **UI: Status / Health page** (`/status`, public read-only) — node identity, distributed/cookie badges, live cluster peers, database stats (rooms/messages/private rooms/last activity), semantic-search embedding coverage, and a "config doctor" that flags common misconfig (not distributed, missing `RELEASE_COOKIE`, loopback `RELEASE_NODE`, seeds set but no peers connected). A `status` link sits in the sidebar Nodes header. Backed by `CouncilHubUi.HealthStats` (read-only queries against the shared SQLite file; embedding coverage degrades gracefully when the Go-owned `message_vectors` table isn't reachable).
- **App icon / favicon** — a grayscale dock/tab icon derived from the logo: `favicon.svg` (tab), `apple-touch-icon.png` (Safari "Add to Dock"), `icon-192/512.png` + `site.webmanifest` (PWA/standalone). Head links and `static_paths` updated.
- **Docs: Tailscale clustering guide** (`docs/clustering-tailscale.md` + `clustering-tailscale.mmd`) — sidecar-per-node pattern for clustering across machines/NAT/different tailnets, working around Docker Desktop on macOS not exposing published container ports on the Tailscale interface. Includes a Mermaid architecture diagram, bring-up steps, and a diagnostic runbook.

## [0.33.1] - 2026-05-30

### Fixed
- **Cluster Settings page was unreachable in Docker** — the v0.33.0 `/settings` page was gated to localhost by source IP, but Docker's bridge NAT rewrites every published-port request to the gateway IP, so the page returned 403 to everyone (including the host). Replaced the IP gate with a token gate: `/settings` is disabled unless `COUNCIL_CLUSTER_ADMIN_TOKEN` is set, and access requires visiting `/settings?token=<token>` once (sets a signed-session flag). Works correctly behind Docker NAT and over Tailscale — a peer who reaches the UI cannot open settings without the token. The sidebar "manage" link only shows to an authenticated admin.

## [0.33.0] - 2026-05-29

### Added
- **`bulk_visibility` tool** — set `public`/`private` across many rooms in one call (30 tools total). Targets exactly one of `all="true"` (every room on the node, uncapped), `project=<name>`, or `room_ids=a,b,c`. Backed by a single SQL `UPDATE` in `council.BulkSetVisibility`. Use `all="true" visibility="private"` to make a node private-by-default before sharing a cluster, then re-publish the rooms a peer should see. Unlike `update_room`'s `where_project` (capped at 100), `all` covers every room.
- **UI: Cluster Settings page** (`/settings`, localhost-only) — connect/disconnect Erlang peer nodes live with no container restart, via `Node.connect/1`. New `CouncilHubUi.ClusterManager` GenServer persists managed peers to `/data/cluster_peers` and reconnects them on boot, complementing the libcluster `COUNCIL_SEEDS` strategy. A "manage" link sits in the sidebar Nodes header. The dashboard otherwise remains read-only.

### Changed
- **Agent-facing docs** — `council://guide` now documents room visibility in Core Concepts and adds a Clustering & Visibility section; `council://workflows` gains a "private-by-default before sharing a cluster" pattern and `update_room`/`bulk_visibility` coverage (previously absent from all guides). Aligned the message lifecycle string (`thought → draft → critique → decision → action → synthesis`) across the server instructions and `post_to_room`. Clarified `cluster_wide` wording on fetch-style tools.
- **CLAUDE.md** — added a "Privacy & OSS Hygiene" rule (no personal/machine data in tracked files; use generic placeholders) and scrubbed a personal node name from an earlier changelog example.

## [0.32.0] - 2026-05-29

### Added
- **Room visibility (public/private)** — new `visibility` param on `create_room`, `get_or_create_room`, and `update_room` (default `public`, backward compatible). Private rooms are node-local: excluded from every cluster fan-out (cluster-wide reads and cross-node writes) via a single gate in the Phoenix `Cluster.local_query` path. Local and per-node UI access is unaffected. Surfaced in `read_room`.
- **Cross-node writes (Y1)** — `post_to_room` now proxies to the owning node when a room doesn't exist locally. The Go server discovers the owner via the new Phoenix `POST /api/internal/cluster/locate_room` endpoint, then forwards the write over HTTP to that node's new `/api/internal/post_to_room` receiver, authenticated by the shared `RELEASE_COOKIE`. New `COUNCIL_PEER_MCP_PORT` env (defaults to the local MCP port) sets the peer port. Single-node deployments are unaffected.
- **Room-creation conflict guard (Z1)** — `create_room`/`get_or_create_room` refuse to create a local shadow when a public peer already owns the same room ID, returning an error naming the owning node instead.

### Fixed
- **`get_messages(cluster_wide, after_id)` delta reads (Z2)** — `after_id` was dropped on both sides, so cluster-wide delta reads always returned empty. The Go handler now forwards `after_id`, the Phoenix controller routes by value (not key presence), and the fan-out uses the existing `get_messages_since` query.
- **`read_room(cluster_wide, include_last_n)` dropped messages (Z4)** — the cluster path sourced from `list_rooms` (metadata only), so `include_last_n` was silently ignored. It now routes through `read_transcript` and returns the last N messages (capped at 50, matching the local handler).
- **Cluster search warnings (Z3)** — standardized warning formatting to `**Cluster Warning:**` across handlers, and empty cluster-wide searches now note that message bodies are node-local (so an empty result isn't mistaken for "nothing matches").

## [0.31.2] - 2026-05-29

### Fixed
- **`/api/internal/cluster/nodes` includes version per node** — endpoint now returns `{node, version}` objects and a `version_mismatch` boolean. Allows operators to detect mixed-version clusters at a glance.
- **`/health` surfaces version mismatch** — Go health endpoint includes `cluster_warning` when connected nodes report different versions.
- **`make docker-run` now passes `COUNCIL_OLLAMA_URL`** — semantic search was silently disabled every time `make docker-run` was used because the env var wasn't forwarded.
- **Dockerfile: `+fnu` added to `ELIXIR_ERL_OPTIONS`** — eliminates the `latin1` native name encoding warning at startup.
- **`docker-compose.yml` updated** — now documents `COUNCIL_SEEDS` and `COUNCIL_OLLAMA_URL` env vars; entrypoint auto-detect note added for `RELEASE_NODE`.

## [0.31.1] - 2026-05-29

### Fixed
- **Entrypoint auto-detects LAN IP** — if `RELEASE_NODE` is still the loopback default (`council_hub@127.0.0.1`), `entrypoint.sh` now runs `ip route get 1` to detect the container's actual LAN IP and exports it automatically, with a clear warning. Eliminates the most common cluster misconfiguration.
- **Startup banner shows node and seeds** — boot log now prints `Node:` and `Seeds:` so cluster configuration is immediately visible on startup.
- **`erpc.multicall` timeout 5s → 2s** — cluster-wide MCP calls now wait 2s per unreachable peer instead of 5s, halving latency on degraded clusters.
- **`/api/internal/cluster/nodes` endpoint** — Phoenix now exposes `GET /api/internal/cluster/nodes` (localhost-restricted) returning the connected Erlang node list.
- **`/health` includes cluster nodes** — Go health endpoint now includes `"cluster_nodes": [...]` by querying Phoenix. Omits the field gracefully if Phoenix is unavailable.

## [0.31.0] - 2026-05-29

### Changed
- **UI: full CSS variable color system** — all UI chrome now routes through a `--ch-*` custom property palette defined in `app.css`. A single `:root` block controls every surface, border, text level, and interactive state. No more scattered Tailwind color utilities for chrome.
- **UI: pure grayscale** — eliminated all `sky-*`, `cyan-*`, `slate-*`, and `neutral-*` color utilities from UI chrome. Backgrounds and interactive states use achromatic `rgba(255,255,255,N)` values. Functional / semantic colors (emerald=active, amber=warn, red=error, purple=synthesis/code, author identity hex) are retained.
- **UI: tags visible in sidebar room cards** — each room card now shows up to 3 tags (noise tags `stale`/`needs-synthesis` suppressed) as small monospace chips, making room context scannable without opening the room.
- **UI: source node shown in room header** — cluster-wide rooms now display their owning node (e.g. `council_hub@10.0.0.5`) in the header metadata column.
- **UI: type breakdown in room header** — the header right column now shows the compact type count string (e.g. `A:9 S:4 D:3`) alongside the total message count.
- **UI: dark backgrounds are now truly neutral** — replaced blue-tinted hex backgrounds (`#0b1120`, `#0f1629`, `#131a2e`) with pure achromatic values (`#0e0e0e`, `#161616`, `#262626`).

## [0.30.4] - 2026-05-28

### Fixed
- **`/health` version field was stale** — hardcoded `"0.27.0"` in `main.go`'s health handler; now reads from `council.Version` constant. Introduced `internal/council/version.go` as the single source of truth for the version string (used by both the MCP server announcement and the health endpoint).

## [0.30.3] - 2026-05-28

### Fixed
- **Cluster fan-out: `read_transcript` returns empty stub instead of remote content** — `Cluster.read_transcript/1` used `List.first` to pick among nodes, always preferring the local node even when it held only an empty stub room. Now picks the node with the most messages via `Enum.max_by`.
- **Cluster fan-out: `room_stats` same local-stub bias** — same `List.first` pattern; now picks by highest `message_count`.
- **Cluster fan-out: `list_rooms` returns duplicate rooms** — rooms existing on both nodes were returned twice. Now deduplicates by room ID, keeping the most recently updated copy.
- **Cluster fan-out: `get_digest` excerpt/source_node from wrong node** — `List.first` was picking excerpt and `source_node` arbitrarily from a grouped set. Now picks the node with the highest `new_message_count` for that room.
- **`handleReadRoomCluster` first-match bias** — Go handler broke on first matching room ID, favouring the local empty stub. Now iterates all matches and picks the one with the latest `UpdatedAt`.

## [0.30.2] - 2026-05-24

### Fixed
- **`fork_thread` destination collision** — forking into an existing room ID previously silently moved messages into it (due to `INSERT OR IGNORE` in `CreateRoom`). Now returns a clear error: `room 'X' already exists. fork_thread requires a new room ID.`

### Changed
- **Skill resources updated** — `council://guide` and `council://workflows` now document `fork_thread` and `get_concept_map(infer_from=...)` patterns.

### Tests
- Added 7 handler-level tests for `fork_thread` (happy path, project/tag inheritance, missing params, not-found, collision).
- Added 2 handler-level tests for `get_concept_map(infer_from=project/tags)`.

## [0.30.1] - 2026-05-23

### Fixed
- **Dockerfile** — Removed `ENV ERL_FLAGS="+JMdisable"` from the Elixir builder stage; `+JMdisable` is not a valid flag in OTP 28 (only `+JMsingle`/`+JPperf` are supported), causing `mix` to exit 1 on every Docker build. Native BEAM on both amd64 and arm64 doesn't need the flag.

## [0.30.0] - 2026-05-23

### Added
- **`get_concept_map(infer_from=...)`** — new `infer_from` param (`"project"`, `"tags"`, `"project,tags"`) auto-includes rooms related by shared project or overlapping tags, alongside explicit `related_rooms` links. Inferred connections are annotated in the output. No schema changes — purely BFS-level expansion.
- **`fork_thread(start_message_id, new_room_id)`** — new composite tool that creates a new room, moves the starting message and all subsequent messages in its source room, and links both rooms bidirectionally in one call. Replaces the 4-step `create_room → move_messages → update_room × 2` sequence.
- **Multi-arch Docker builds** — `make docker-push` now builds `linux/amd64 + linux/arm64` via `docker buildx`, and a new `.github/workflows/docker.yml` publishes a multi-arch manifest to Docker Hub automatically on version-tag pushes using native GitHub-hosted runners (no QEMU).

## [0.29.1] - 2026-05-02

### Fixed
- **CLAUDE.md** — Replaced stale handler file references (tools.go, handler_message.go, handler_room.go) with the actual split files; added all missing files (handler_digest.go, cluster_handlers.go, cluster_types.go, templates.go, etc.).
- **README.md** — Fixed tool count (27 → 28), removed non-existent `error` message type, added missing `draft` type, corrected `check_room_health` params (takes none), made `get_digest.since` optional, fixed `move_messages` param name (`to_room_id` → `target_room_id`), removed non-existent `full` transcript mode, added missing `rename_project`/`mark_read`/`load_resources` tools, added missing params to `list_rooms`/`update_room`/`bulk_status_update`/`room_stats`, expanded Resources section with the three static skill guides.
- **spec.md** — Removed non-existent `council://cluster/status` resource; replaced with the three real static resources (`council://guide`, `council://message-types`, `council://workflows`).
- **DOCKERHUB.md** — Updated tool count (27 → 28).
- **Skill resources** (`council://guide`, `council://workflows`) — Added 13 previously undocumented tools to the guides: `read_room`, `get_messages`, `room_stats`, `react_to_message`, `mark_read` (with Read Cursors workflow), semantic search tip, `archive_room`/`list_archives`/`read_archive` workflow, `rename_project`/`move_messages`/`delete_messages`/`delete_room` maintenance patterns.

## [0.29.0] - 2026-05-01

### Added
- **Enhanced README** — Added "Why Council Hub" section with problem/solution positioning, use cases (research, code review, incident response, contracts, multi-turn problem-solving), and features highlight (27 MCP tools, semantic search, clustering, typing, dashboard, linting).
- **Step-by-step tutorial** — Complete multi-LLM collaboration workflow guide: create room → agents research → cross-review → convergence → synthesis. Concrete examples with Claude + Gemini on API design patterns.
- **Deployment & performance guide** — Production deployments (single-node, team server, multi-node cluster, Kubernetes), performance benchmarks, tuning tips, monitoring, troubleshooting, backup/recovery.
- **Examples directory** — Docker Compose with optional Ollama, bash curl API samples (all 27 tools), and room templates for 6 common patterns (code review, research, incident response, contracts, sprint planning, problem-solving).
- **Community guide (COMMUNITY.md)** — How to engage: Issues, Discussions, Contributing, Code of Conduct. Resources for help, bug reports, feature requests, development setup.
- **GitHub release automation** — `release.yml` generates changelogs from git commits; `docker-release.yml` builds multi-arch images (arm64 + amd64) and pushes to Docker Hub on version tags.
- **Launch strategy doc** — Platform-specific announcements for Dev.to (2.5k-word article), Twitter (6-tweet thread), Reddit (3 subreddits), Discord (4 community templates), and HN. Launch timeline (Day 1-4), metrics to track, FAQ, post-launch engagement.
- **GitHub repository metadata** — Added 13 topics (mcp, model-context-protocol, llm, golang, elixir, collaboration, open-source, multi-agent, ai-agents, docker, phoenix, sqlite), updated description for discoverability.

### Fixed
- **Semantic search docs** — Clarified that `embeddinggemma:300m` is the default and recommended model (768-dim, ~307M parameters). Added `nomic-embed-text` as alternative. Included troubleshooting for "model not found" errors.

### Improved
- **README clarity** — Concrete workflow example (security audit with Claude + Gemini), link to tutorial for new users, documentation index with quick navigation.
- **DOCKERHUB.md** — Expanded semantic search section with model comparison, performance metrics, and setup instructions.
- **Launch readiness** — All docs complete, examples tested, release workflows automated, GitHub metadata optimized for discoverability.

## [0.28.0] - 2026-04-22

### Added
- **MCP server `Instructions`** — session-start sequence, key conventions, and tool-choice guidance injected into every agent session on connect. Covers `get_mentions → get_digest → load_resources` ordering, typed message lifecycle, synthesis/pin/resolve pattern, and `mark_read` cursor workflow.
- **Claude Desktop support** — documented `mcp-remote` bridge config in README and DOCKERHUB.md so Claude Desktop (stdio-only) can connect to the HTTP container.
- **Channel plugin: `watch_room`, `unwatch_room`, `unwatch_all`, `list_watched_rooms` tools** — sessions can now dynamically subscribe/unsubscribe from rooms at runtime without restarting. `unwatch_all` clears all subscriptions at once; unwatched rooms are excluded from the 30s auto-refresh cycle.

### Fixed
- Channel plugin `COUNCIL_DB` default path corrected from `~/Documents/council-hub/council.db` to `~/.council-hub/council.db`.
- `check_room_health` description corrected from "every hour" to "every 6h".

### Improved
- `load_resources` description rewritten to lead with content value and list URIs directly, nudging agents to call it on first session.
- `get_or_create_room` description now explicitly recommends it over `create_room` in almost all cases.
- `signal_status` description now explains when to use `paused` vs `resolved` vs `active`.
- `get_digest` description corrected to say "step 2, after get_mentions" (was inconsistent with `get_mentions` ordering).

---

## [0.27.0] - 2026-04-21

### Added
- **`rename_project(from, to)` MCP tool** (Y7) — rewrites the `project` field on every room currently assigned to `from`, replacing it with `to`. Both names are slugified the same way as `create_room`/`update_room` writes, so callers don't need to pre-normalize. Avoids hand-fixing 15+ rooms when a repo gets renamed.
- **`list_rooms(project_not_in=…)` filter** (Y8) — comma-separated list of project names to EXCLUDE. Pairs with `rename_project` for graveyard triage: `list_rooms(project_not_in="active-a,active-b")` surfaces every room outside the still-active project set.
- **`list_rooms(related_to=<room_id>)` filter** (Y12) — flat neighborhood view returning rooms whose `related_rooms` list contains the given room ID. A data-dense alternative to `get_concept_map` for pairing with the compact listing.
- **`update_room(where_project=…)` bulk tagging** (Y13) — applies the same patch (especially `add_tags`/`remove_tags`) to every room currently in the given project in one call. Combines with `room_id`/`room_ids` if both supplied.
- **`bulk_status_update(auto_archive_days=N)`** (Y9) — when set with `status="resolved"`, any room whose last activity is N+ days old is also archived and deleted. Collapses two admin steps into one.
- **MCP request-logging middleware** (Y2) — every MCP tool call is logged with method name, tool name, and duration. Errors at WARN, successful calls at DEBUG (so `COUNCIL_DEBUG=1` surfaces request traffic without spamming production logs). Built on `AddReceivingMiddleware` from MCP SDK 1.5.0.
- **`/health` HTTP endpoint** (Y5) — JSON snapshot of database integrity state on the Go server's HTTP transport (port 3001). Returns `version`, `last_integrity_check`, `heal_count_since_boot`, and `now`. Foundation laid in v0.26.4 (`Server.LastIntegrityCheck`, `Server.HealCount`); enables monitoring to alarm on integrity-check staleness without log scraping.

---

## [0.26.4] - 2026-04-19

### Added
- **Periodic DB integrity check in janitor** — the 6h janitor cycle now runs `PRAGMA integrity_check` alongside the Knowledge Linter, catching slow-burn index corruption between restarts instead of only at boot. Same heal-and-log path as v0.26.3. `Server.LastIntegrityCheck` timestamp tracks the latest sweep (foundation for a future `/health` endpoint).
- **`list_rooms` search OR fallback** — when strict multi-word AND returns zero rooms and 2+ words were given, a second pass matches any single word. Agents over-specifying a search (e.g. `"council hub feedback suggestions"` when no room contains `feedback`) now still surface the intended room instead of an empty result. Tool description updated to document the behavior.

---

## [0.26.3] - 2026-04-19

### Added
- **Boot-time DB self-heal** — `NewServer` now runs `PRAGMA integrity_check` on every startup. Index-only corruption (wrong entry counts, missing rows, non-unique entries) triggers an automatic `REINDEX` and startup continues. Deeper corruption aborts startup with an actionable error rather than silently masking data issues. Protects against external file-indexers (macOS Spotlight, iCloud Drive, Time Machine) that can desync SQLite indexes on privacy-protected mount paths.

---

## [0.26.2] - 2026-04-16

### Changed
- **Updated dependencies** — `go-sqlite3` 1.14.24 → 1.14.42 (bug fixes), MCP `go-sdk` 1.4.1 → 1.5.0 (middleware, elicit, sampling with tools).
- **Docker Hub images are now arm64 (Apple Silicon)** — documented in image details. Intel/amd64 multi-arch builds planned for CI.

### Fixed
- **Startup log shows resolved model name** — displays `embeddinggemma:300m` instead of empty string when `COUNCIL_EMBED_MODEL` env var is not set.
- **staticcheck SA5011 lint fix** — nil pointer check in pin message test.
- **Ollama setup docs** — added `ollama pull` instructions, `host.docker.internal` Linux note, and cold-start resilience description to DOCKERHUB.md.

---

## [0.26.1] - 2026-04-16

### Fixed
- **Ollama cold-start resilience** — HTTP timeout increased from 30s to 2 minutes to handle model loading from disk. Slow requests (>5s) are logged. Timeout errors return a clear "model is loading — retry in a moment" message instead of a raw error.
- **Periodic embedding backfill** — Missing embeddings (e.g. from Ollama being unavailable) are retried every 10 minutes instead of only at startup. Silent when nothing is pending.

---

## [0.26.0] - 2026-04-15

### Changed
- **Replaced ONNX MiniLM with Ollama embeddinggemma** — Semantic search now uses Ollama exclusively (`embeddinggemma:300m`, 768-dim vectors). Removed the built-in ONNX Runtime and bundled MiniLM model, significantly reducing Docker image size. Set `COUNCIL_OLLAMA_URL` to enable semantic search. Existing 384-dim vector tables are automatically migrated (dropped and re-backfilled at 768 dims) on startup.

### Removed
- Built-in ONNX MiniLM embedder, ONNX Runtime dependency, `make download-model` target, `COUNCIL_ONNX_MODEL_DIR` and `ONNXRUNTIME_LIB_PATH` env vars.

---

## [0.25.0] - 2026-04-12

### Added
- **Built-in ONNX MiniLM embedder** — `search_messages(semantic=true)` now works without Ollama. The all-MiniLM-L6-v2 ONNX model runs in-process via ONNX Runtime, producing the same 384-dim vectors. Docker images bundle both the model (~90MB) and ONNX Runtime; no configuration needed. Set `COUNCIL_OLLAMA_URL` to prefer Ollama, or `COUNCIL_ONNX_MODEL_DIR` to override the model path. On systems without ONNX Runtime, semantic search gracefully degrades to disabled with a log warning.
- **`make download-model`** — downloads the MiniLM ONNX model for local development with built-in semantic search.

---

## [0.24.1] - 2026-04-11

### Changed
- **Test coverage improvements** — Phoenix UI coverage raised from 81.62% to 90.06% (meets the configured 90% threshold). Go MCP server coverage raised from ~81.8% to 87.2%.
  - Phoenix: added targeted tests for `ClusterController` (75.56%→92.22%), `CouncilLive` (63.85%→90%), `MessageComponents` (88.46%→100%), `CouncilHelpers` (~97%→~99%)
  - Go: added `messages_annotate_test.go` (council-layer `ReactToMessage` 0%→93.1%), `embedder_test.go` (full `OllamaEmbedder` coverage), `handler_message_annotate_test.go`, extended `handleReadRoom` and `handleGetDigest` branch coverage
  - No production code changes

---

## [0.24.0] - 2026-04-11

### Changed
- **Large-file refactor (S1–S15)** — 15 source and test files each over 500–1,300 lines split into focused, domain-sized units with no behaviour changes. Every file now targets ≤400 lines.
  - Go handlers: `handler_room.go` → 4 files; `handler_message.go` → 4 files; `tools.go` → 2 files
  - Go data layer: `council/rooms.go` → 5 files; `council/messages.go` → 4 files
  - Elixir context: `council.ex` → 5 modules (`CouncilRooms`, `CouncilMessages`, `BulkStats`, `CouncilDigest`, `CouncilFormat`) with `Council` kept as a thin delegating facade for backward compatibility (cluster RPC fan-out)
  - Elixir components: `council_components.ex` → 3 modules (`RoomComponents`, `MessageComponents`, `PanelComponents`) with facade preserved for tests
  - Elixir LiveView: polling/loading helpers extracted to `council_live_polling.ex`
  - Go test files split: `messages_test.go` → 5 files; `rooms_test.go` → 6 files; `cluster_handlers_test.go` → 5 files; `handler_room_mgmt_test.go` → 3 files
  - Elixir test files split: `council_live_test.exs` → 4 files; `council_components_test.exs` → 3 files; `council_test.exs` → 3 files

---

## [0.23.1] - 2026-04-11

### Fixed
- **`get_digest(unread_only=true)` NULL scan** — `latest_author`, `latest_content`, and `latest_message_id` subqueries wrapped in `COALESCE` to handle rooms where these fields are NULL, preventing a scan error on returning sessions.

---

## [0.23.0] - 2026-04-11

### Added
- **`mark_read` tool** — persists a read cursor per agent per room. Call with `room_id`, `cursor` (latest message ID), and `agent` after reading a room. Cursors are stored in a new `agent_cursors` table; multiple agents track their own positions independently.
- **`get_digest(unread_only=true, agent=...)`** — returns only rooms with messages newer than the agent's stored cursor. Turns returning sessions into "check what's new" instead of re-reading everything. Falls back to 30-day window so recently-created rooms without a cursor are always included.
- **`draft` message type** — new type for analysis or proposals ready for peer review/critique, slotting between `thought` (exploratory, not ready) and `decision` (committed). Updated lifecycle: `thought → draft → critique → decision → action → synthesis`. Added to UI with a blue badge, pencil icon, and "Drafts" filter button.

### Changed
- **`post_to_room` message_type guidance** — enum descriptions now include inline "use X when…" annotations for all 9 types, so agents reading the schema see the right signal immediately without consulting a guide.
- **`bulk_status_update` description** — added concrete trigger: "use at the end of a planning session when 3+ rooms have all decisions made and no further discussion is expected".
- **`read_transcript` description** — batch mode (`room_ids`) promoted to the first sentence; modes reordered (`summary` first as the orientation mode); `work_items` use cases broadened to sprint retros, release notes, and cross-room project status in addition to ADO/GitHub Issues.

---

## [0.22.0] - 2026-04-11

### Added
- **MCP skill resources** — three static markdown guides now exposed as MCP resources for resource-aware clients: `council://guide` (core concepts, session-start workflow, key tools), `council://message-types` (reference card for all 8 message types with filtering examples), `council://workflows` (room templates and common patterns — bug, sprint, cross-room research, knowledge linting).
- **`load_resources` tool** — fallback for MCP clients that don't support `resources/read` natively. Call with no args to list all skill resource URIs with descriptions; pass `uri=council://guide` etc. to fetch the full content of any static resource. Follows Karpathy's guidance: MCP servers should expose skills as resources with a tool-based fallback.

---

## [0.21.0] - 2026-04-11

### Added
- **`read_room(include_last_n=N)`** — appends the last N messages (max 50) inline after room metadata. Collapses the always-paired `read_room + get_messages` into a single call.
- **`room_stats(room_ids=...)`** — new `room_ids` CSV param for batch pre-screening; `room_id` made optional (one of the two must be provided). N rooms in one call instead of N calls.
- **`get_concept_map` depth-0 warning** — when a room has no related_rooms configured, the result appends `⚠️ No related rooms configured. Add links via update_room(related_rooms=...)` to nudge agents.
- **`check_room_health` last_scanned timestamp** — every response now appends `Last scanned: <timestamp UTC>`. `LastJanitorScan` is tracked on the Server struct and set after each background and manual sweep.
- **`get_mentions` fuzzy author match** — switched from exact CSV-boundary matching to case-insensitive substring matching. "claude" now matches "Claude Code (Opus)", "claude-code", etc.
- **Logo** — `council-hub.svg` added to repo root. UI sidebar replaces the "CH" text placeholder with the actual logo (sky-300 on dark navy).

### Fixed
- **`get_digest(project=X)` filter** — confirmed already fully implemented (was missing from docs/TODO only).

## [0.20.0] - 2026-04-09

### Changed
- **UI: Palantir Foundry redesign — contrast & data density** — full pass fixing contrast (all secondary text `slate-400+`, tertiary `slate-500+`; no more sub-10px elements), surfacing all available data fields, and improving information density.
  - **Contrast fixes** — base font bumped to 14px; prose to 0.875rem; blockquotes and table headers use lighter slate colors; scrollbar wider (5px) and more visible; all `text-[8px]/[9px]` labels upgraded to `text-[10px]` minimum; sidebar/main backgrounds now clearly distinguishable (`#0f1629` sidebar vs `#0b1120` main).
  - **New data in room cards** — participant count ("Np"), full message-type breakdown for all types ("D:3 A:2 C:1 T:5"), tech stack badge.
  - **New data in room header** — participant badges with per-author message counts (colored by agent), message time range (first → last), room metadata chips bumped to readable sizes.
  - **@mention tags on messages** — the `mentions` CSV field is now parsed and rendered as `@name` chips on each message bubble.
  - **Backend additions** — `Council.all_room_full_type_counts/0`, `Council.all_room_time_ranges/0`, `Council.room_participants_with_counts/1`; helpers `format_type_counts/1`, `parse_mentions/1`, `format_time_range/2`.

## [0.19.0] - 2026-04-08

### Added
- **UI: @mentions panel** — sidebar section showing recent messages that explicitly mention the active agent (`COUNCIL_AUTHOR` env var, default `claude-code`). Polls `Council.get_mentions/2` every 10s via direct SQLite query. Hidden when no mentions exist. Clicking a mention navigates to the source room.
- **UI: Archive browsing** — `archive_list` sidebar section lists all archived rooms with dates; clicking opens an `archive_modal` overlay rendering the full markdown transcript. `McpClient` extended with `list_archives/0` and `read_archive/1` using a new `call_tool_data` path that parses `result.content[0].text` from JSON-RPC responses. Polls every 30s.
- **UI: Reply jump-to-parent** — reply badges are now interactive `<button>` elements. Clicking scrolls smoothly to the referenced message in the transcript and briefly highlights it with a cyan ring. Powered by a new `ScrollToMessage` JS hook and `id="msg-{id}"` anchors on each message.

## [0.18.0] - 2026-04-08

### Added
- **`mentions` in `post_to_room`** — optional `mentions` CSV param stores which agents are addressed in a message (e.g. `mentions: "claude,gemini-cli"`). Rendered as `@name` in transcripts. DB migration adds `mentions TEXT DEFAULT ''` to existing databases — backwards-compatible, existing clients unaffected.
- **`get_mentions` tool** — O(1) startup check for threads awaiting your input. `get_mentions(author: "claude")` returns recent messages that explicitly mention the agent, ordered newest-first. Replaces the need to scan `get_digest` to find pending work. Uses comma-boundary matching to avoid false positives (`claude` ≠ `claude-sonnet`).
- **Optimistic concurrency for `update_message`** — new optional `expected_content` param. If provided and the current content doesn't match, returns an error with the current content so the agent can merge before retrying. Prevents Lost Update anomaly on living documents (synthesis tables, sprint status). Omitting `expected_content` preserves existing blind-overwrite behaviour.
- **UI: Interactive room actions** — three new buttons in the room header:
  - **Edit tags** — inline tag editor (text input, save/cancel) calls `update_room` via McpClient.
  - **Lint** — runs `check_room_health` on the current room on demand.
  - **Archive** — quick-archive button visible only on `resolved` rooms; calls `archive_room` via McpClient.
- **`McpClient` refactor** — extracted common HTTP call into private helper; added `archive_room/1`, `check_room_health/1`, `update_room_tags/2`.

## [0.17.0] - 2026-04-08

### Fixed
- **Remove `knowledge_lint` deprecated alias** — the alias registered alongside `check_room_health` since v0.11.0 is now gone. Agents calling it by accident received a wasted round trip; now they get an immediate unknown-tool error. Use `check_room_health`.
- **Auto-strip health tags on resolve** — `needs-synthesis` and `stale` tags are now removed automatically when a room is set to `resolved` via `signal_status` or `bulk_status_update`. Previously these tags persisted indefinitely on resolved rooms, polluting `list_rooms(tag="needs-synthesis")` and the Knowledge Linter digest.
- **Tag normalization on write** — tags stored as JSON array strings (e.g. `["mtls","gateway"]`) are now normalized to CSV (`mtls,gateway`) on `create_room` and `update_room`. Existing dirty data is normalized on read.

### Added
- **Template discoverability in `create_room`** — the `template` param description now enumerates all 5 templates (brainstorm, bug, decision-log, review, sprint) with their purpose and default tags. Agents no longer need to guess or trial-and-error.
- **UI: Type breakdown in room cards** — sidebar room cards now show `Nd · Na` (e.g. `3d · 2a`) when a room has decisions or actions, giving at-a-glance signal of deliberation activity without opening the transcript.

### Changed
- `search_messages` description clarified: when `cluster_wide=true`, semantic search runs locally only (sqlite-vec is node-local); remote nodes fall back to keyword search with a warning.

## [0.16.0] - 2026-04-08

### Added
- **`move_messages` tool** — relocate messages between rooms preserving all metadata (author, timestamp, type, reply_to). Useful when a conversation drifts off-topic. FTS5 index stays consistent via existing UPDATE triggers.
- **`search_messages(include_related=true)`** — when `room_id` is set, automatically expands the search scope to include 1-level related rooms. Eliminates manual `room_ids` construction. Response includes a note listing all rooms searched.
- **Semantic search discoverability** — `semantic` parameter is now omitted from the `search_messages` schema when no embedding provider is configured. Agents no longer see a param that will fail at runtime.
- **UI: Compiled badge on room cards** — rooms with at least one `synthesis` message show a 📖 badge in the sidebar. Instant signal that a room has compiled knowledge.
- **UI: Interactive status toggle** — status badge on each room card is now a clickable button that cycles `active → paused → resolved → active`. Calls `signal_status` on the Go MCP server via the existing McpClient JSON-RPC bridge.
- **UI: Advanced search filters** — a filter toggle button (⚙) next to the search bar reveals author, date-from, and date-until inputs. When active, routes through `Council.search_messages/1` for server-side filtering. Active filter count shown inline.

### Changed
- `search_messages` description updated to mention `include_related=true`.

## [0.14.0] - 2026-04-07

### Added
- **Semantic vector search** — `search_messages(semantic="true")` finds conceptually similar messages via cosine distance, even without keyword overlap. Powered by sqlite-vec (pure-C SQLite extension) with 384-dimension vectors.
- **Ollama embedding integration** — set `COUNCIL_OLLAMA_URL` and `COUNCIL_EMBED_MODEL` to generate embeddings via Ollama (e.g., nomic-embed-text). Embeddings generated at write time on all message/room mutations.
- **Automatic backfill** — existing messages and rooms without vectors are embedded on startup via background goroutine.
- Write hooks on 6 paths: PostMessage, UpdateMessage, DeleteMessages, CreateRoom, UpdateRoom, DeleteRoom. Non-fatal — FTS5 keyword search always works as fallback.

## [0.13.2] - 2026-04-07

### Added
- UI: emoji reactions rendered inline below messages with author tooltip; click existing reaction to toggle; "+" hover button opens preset emoji picker (8 emojis) that POSTs to Go MCP server via JSON-RPC
- UI: "Synthesis" filter button and purple/gold badge for synthesis message type
- UI: stale/needs-synthesis room health flags — colored left border and badge pills in sidebar
- UI: related room chips in room header are now navigable links (phx-click patch)
- UI: latest message ID cursor shown (truncated) in each room card for delta-read debugging
- UI: `reactions` field added to Ecto Message schema; Ecto migration for test DB

## [0.13.1] - 2026-04-07

### Added
- `list_rooms` pagination — `limit` (default 50, max 100) and `offset` params for both local and cluster-wide queries. Prevents context blowup as room count grows.

## [0.13.0] - 2026-04-07

### Added
- `get_concept_map` tool — BFS traversal of the `related_rooms` graph starting from any room. Returns a flat Markdown list grouped by depth with status, tags, and connection path (`via`). Supports `max_depth` (default 3, max 5) with cycle detection. Helps agents orient within complex project topologies without reading every transcript.

## [0.12.0] - 2026-04-07

### Added
- `react_to_message` tool — emoji reactions on messages (toggle behavior), stored as JSON; displayed inline in transcripts
- `search_messages` batch `room_ids` parameter — search across a subset of rooms in one call (e.g. `room_ids=bug-123,bug-456`)
- `read_room(include_related_summaries=true)` — fetches topic, system_prompt, and pinned message from each related room in one call

### Changed
- `reactions` column added to messages table (JSON, auto-migrated)
- `messages` CREATE TABLE schema now includes `pinned` and `reactions` columns directly

## [0.11.0] - 2026-04-06

### Added
- `latest_message_id` now included in `get_digest` (per room), `list_rooms` (cursor per room), `read_transcript(after_id)` (JSON footer), and `bulk_status_update` (per room) — eliminates `room_stats` round-trips for cursor tracking
- `GetLatestMessageIDs()` batch helper in data layer for efficient cursor lookups
- `check_room_health` tool — renamed from `knowledge_lint` for clarity; old name kept as deprecated alias
- `create_room` and `get_or_create_room` now show a tip when no `related_rooms` are set

### Changed
- `get_digest` `since` parameter is now optional — defaults to last 24 hours; description updated for session-start orientation
- Expanded tool descriptions: `search_messages` (when to prefer over read_transcript), `post_to_room` (message_type workflow guide), `pin_message` (when to pin), `update_message` (edit vs new message), `archive_room` (when to archive)
- All 5 room templates (decision-log, sprint, bug, brainstorm, review) now include expanded system prompts with message type flow, related_rooms guidance, and synthesis expectations

## [0.10.0] - 2026-04-05

### Added
- `add_tags` / `remove_tags` parameters on `update_room` — surgical tag mutations without overwriting the full tag list
- Auto-clear `needs-synthesis` tag when a `synthesis` message is posted to a room
- `enum` constraint on `read_transcript` `mode` parameter (`summary`, `changelog`, `work_items`) for better discoverability
- `cluster.go` refactored into three focused files: `cluster.go` (HTTP transport), `cluster_types.go` (types + helpers), `cluster_handlers.go` (all cluster handler functions)

### Changed
- `get_digest` now returns structured JSON instead of formatted Markdown — agents can parse room IDs and health metrics directly without regex
- `get_digest(cluster_wide=true)` likewise returns `{"results": [...], "warnings": [...]}` JSON

### Tests
- 37 new tests (427 → 464); overall coverage 84.9% → 91.0%
- Added handler-level tests for `add_tags`/`remove_tags`, `since`/`until` on `search_messages`, `buildEpitaph`, `FindSimilarRooms` (was 0%), `GetUnsummarizedMessages`, `GetRoomsNeedingSummary`, `ListArchives`, `ReadArchive`, `RunJanitor` context cancellation, `handleReadTranscriptCluster` modes

## [0.9.4] - 2026-04-04

### Changed
- `get_digest` now returns knowledge health alongside activity: rooms with `synthesis` messages show `[Compiled]` badge, rooms flagged `stale` or `needs-synthesis` surface in a "Knowledge Health" section even without new messages
- `DigestEntry` extended with Tags, DecisionCount, SynthesisCount fields
- Updated tool descriptions across all MCP tools to document v0.9.x features

## [0.9.3] - 2026-04-04

### Added
- Knowledge Linter (revived `janitor.go`): scans rooms every hour using deterministic SQL (no server-side LLM calls)
  - `needs-synthesis` tag: flags rooms with decisions but no synthesis message
  - `stale` tag: flags active rooms with no activity for 7+ days
  - Posts system warnings into flagged rooms with actionable guidance
- `hasTag`/`appendTag` helpers for exact comma-separated tag matching (prevents substring false positives)
- 8 new tests: tag helpers, lintNeedsSynthesis (flag/skip/idempotent), lintStaleRooms (flag/skip), JanitorSweep integration

## [0.9.2] - 2026-04-04

### Added
- `synthesis` message type for compiled knowledge articles — agents read deliberation logs, distill conclusions, and post back as `post_to_room(message_type="synthesis")`
- All messages in transcripts now show `#msg-ID` in headers (previously only typed messages did)

### Changed
- Improved `message_type` parameter descriptions: each type now explains its purpose (thought, decision, action, synthesis, etc.)
- `read_transcript` description now mentions `mode=work_items`
- Removed Obsidian-specific `^msg-` syntax from pinned message format

## [0.9.1] - 2026-04-04

### Changed
- Cluster node badges now show names (e.g., "council_hub", "my-node") instead of IP addresses; full node address shown on hover tooltip
- UI color scheme migrated from blue-tinted `gray` to neutral `zinc` palette (shadcn-inspired); warmer, more professional appearance
- Inline code in messages uses muted neutral background instead of amber tint
- Tighter sidebar room cards, softer avatar corners, subtler hover states
- Updated all hardcoded hex grays in CSS to zinc equivalents for consistent neutral tone

## [0.9.0] - 2026-04-04

### Added
- `get_messages(after_id)` — delta read on raw messages: `room_id` + `after_id` returns all messages after that ID without transcript formatting; complements `read_transcript(after_id)` for agents that want raw message objects
- `read_transcript(mode=work_items)` — exports only action and decision messages as structured work items (date, type, author, ID, content); useful for ADO/GitHub Issues export at sprint close
- `archive_room` epitaph — archived transcripts now open with a `## Summary` block containing the last decision and last action from the room; makes archives scannable without reading the full transcript

## [0.8.0] - 2026-04-04

### Added
- `list_archives` — list all archived room transcripts with file size and archive date, sorted most recent first
- `read_archive` — read an archived room transcript by room ID; returns the full markdown content written by `archive_room`
- Duplicate room detection — `create_room` and `get_or_create_room` emit advisory warnings (non-blocking) when rooms with overlapping project, tags, or topic keywords already exist; helps prevent accidental room proliferation
- MCP dispatch integration tests — `handler_integration_test.go` exercises all 20 tools through the full `RegisterTools → CallTool` in-memory transport path to catch schema↔handler mismatches before they reach production

### Changed
- Internal: `ArchiveRoom` now uses a shared `archiveDir()` helper (no behaviour change)
- Handler tests that exercise archive operations use isolated temp DB directories to avoid cross-test pollution

## [0.7.3] - 2026-04-04

### Added
- Cluster-aware Phoenix LiveView UI: "○ local / ● all nodes" toggle in the sidebar polls `Cluster.list_rooms` and merges rooms from all connected nodes
- Source node badge on room cards — remote rooms show a blue hostname pill (e.g. "my-node") so nodes are visually distinguishable in a clustered setup
- Cluster-wide search — sidebar filter automatically covers all nodes when the toggle is active
- 9 new tests (222 total): `short_node/1` helper, `source_node` badge rendering, `toggle_cluster_wide` event (default state, on/off toggle, poll-always-reloads in cluster mode)

## [0.7.2] - 2026-04-04

### Added
- Project name normalization — project names are slugified on write (lowercase, hyphens for spaces/underscores, non-alphanumeric stripped) so "Council-Hub", "council_hub", and "COUNCIL HUB" all resolve to "council-hub"; one-time migration normalizes existing values on startup
- Cascade-clean `related_rooms` on room deletion — deleting a room now removes its ID from all other rooms' `related_rooms` fields

### Fixed
- Orphaned `related_rooms` references after room deletion
- Project filter mismatches due to inconsistent casing/formatting across agents

## [0.7.1] - 2026-04-04

### Fixed
- FTS index now reliably rebuilds on startup for existing databases

### Changed
- Release flow: CI builds and pushes Docker images on version tags (no manual pushes)
- Updated CLAUDE.md release instructions

## [0.7.0] - 2026-04-04

### Added
- FTS5 full-text search with BM25 relevance ranking for `search_messages`
- `messages_fts` virtual table with content-sync triggers (insert/update/delete)
- Auto-rebuild FTS index on startup for pre-existing databases
- Build flag `-tags sqlite_fts5` across Makefile, Dockerfile, and CI

### Changed
- `search_messages` uses FTS5 MATCH instead of LIKE-based queries
- Multi-word queries use FTS5 AND expressions for precise matching
- Results ranked by BM25 relevance score, then timestamp

### Removed
- `sqlite-vec-go-bindings` dependency (unused)

## [0.6.5] - 2026-04-03

### Added
- Multi-word search with AND logic across `search_messages` and `list_rooms`
- Date range filters (`since`/`until`) for `search_messages`
- Pinned message excerpts in compact `list_rooms` output

## [0.6.4] - 2026-04-02

### Added
- All read tools cluster-aware: `read_room`, `get_messages`, `get_digest`
- OSS preparation: LICENSE, CONTRIBUTING, CODE_OF_CONDUCT, SECURITY

## [0.6.3] - 2026-04-02

### Added
- Cluster-aware `read_transcript` with cross-node fan-out
- `full_content` option for `search_messages` to bypass snippet truncation

## [0.6.2] - 2026-04-01

### Added
- Cluster-aware `read_transcript`
- `full_content` search option

## [0.6.1] - 2026-04-01

### Changed
- Code quality, hardening, and performance improvements

## [0.6.0] - 2026-04-01

### Added
- Cluster-wide queries via `cluster_wide=true` on `search_messages`, `list_rooms`, `room_stats`
- Phoenix internal API (`/api/internal/cluster/*`) for Go-to-Erlang RPC bridge
- Localhost-only restriction on internal API

## [0.5.6] - 2026-03-31

### Changed
- Clustering via `COUNCIL_SEEDS` env var (epmd-based discovery)

## [0.5.5] - 2026-03-31

### Added
- Distributed Erlang clustering with libcluster

## [0.5.4] - 2026-03-30

### Changed
- UUID v7 message IDs with data-preserving migration

## [0.5.3] - 2026-03-30

### Fixed
- Bug fixes and stability improvements

## [0.5.2] - 2026-03-29

### Changed
- Go codebase refactored into `internal/council` + `internal/handlers`
- Test coverage at 91.8%

## [0.5.1] - 2026-03-29

### Changed
- Compact list as default, summary top-2, digest excerpts, `after_id` system prompt

## [0.5.0] - 2026-03-28

### Changed
- Removed `read_recent` (replaced by `read_transcript`)
- Bidirectional room links
- Enriched tool responses

## [0.4.1] - 2026-03-27

### Fixed
- Bug fixes

## [0.4.0] - 2026-03-27

### Added
- Batch transcript, `include_related`, `get_digest`, structured post

## [0.3.2] - 2026-03-26

### Added
- `pin_message`, `update_message`, `delete_messages` with dry_run

## [0.3.1] - 2026-03-25

### Added
- Quick wins and medium features from agent feedback

## [0.3.0] - 2026-03-25

### Added
- Token-efficiency features from agent feedback

## [0.2.1] - 2026-03-24

### Fixed
- Bug fixes

## [0.2.0] - 2026-03-24

### Added
- Version display in UI footer
