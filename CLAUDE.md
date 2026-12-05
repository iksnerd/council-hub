# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

Council Hub is a multi-LLM collaboration platform using the Model Context Protocol (MCP). It has two main components packaged into a single Docker image:

1. **Go MCP Server** (`mcp-server/`) — Central state manager with SQLite persistence, exposing MCP tools over stdio or HTTP/SSE transport
2. **Phoenix LiveView UI** (`ui/`) — Real-time read-only dashboard that polls the shared SQLite database, plus internal cluster API for cross-node queries

The Go server owns all writes. The Phoenix UI is read-only against the same SQLite file (WAL mode for concurrent access). In clustered deployments, the Go server calls Phoenix's internal API for cluster-wide queries via `:erpc.multicall`.

## Privacy & OSS Hygiene (this is a public repository)

**Never commit personal or machine-specific data.** Before writing to any tracked file (code, docs, configs, CHANGELOG, examples, tests), make sure it contains no:
- Real machine/node names (e.g. personal hostnames) — use generic examples like `council_hub@10.0.0.5`, `alice@…`, `bob@…`
- Real LAN/VPN IPs (`192.168.*`, `10.0.0.*` are fine as *fictional* examples; never paste an actual Tailscale `100.*` or home IP)
- Absolute paths containing a username (`/Users/<name>/…`), personal email addresses, or API keys/secrets/cookies

When you need an example, use the established placeholders above. Run `/docs-audit` (check #7) before any release or OSS milestone to catch leaks. Personal data in a committed file is a release blocker.

**Seed `.git/info/private-patterns` on every fresh clone** (one extended regex per line — real hostnames, usernames, LAN or tailnet addresses you actually use). The file is untracked, so it never ships, which is also why a clone starts without it and is unprotected until you write it. The built-in patterns in `.githooks/pre-commit` only match home paths and Tailscale `100.64/10` addresses: a bare hostname — a MagicDNS name, a LAN hostname — matches nothing, and that gap left a real machine name in a tracked comment for three months (fixed in `7793702`). Note the hook also only inspects *added* lines in a staged diff, so seeding it protects what you write next, never what is already committed; `/docs-audit` check #7 is the only thing that finds those.

## Build & Run Commands

### Docker (primary workflow)
```bash
make docker-build    # Build unified multi-stage image
make docker-run      # Run container (MCP :3001, UI :4000)
# docker-compose.yml: 3001/4000 on 127.0.0.1 only, cluster ports unpublished. Remote access:
# examples/docker-compose.secure.yml; clustering: examples/docker-compose.cluster.yml (needs COUNCIL_COOKIE in .env, which Compose maps to RELEASE_COOKIE, and CLUSTER_BIND; under plain `docker run` set RELEASE_COOKIE)
make docker-stop     # Stop and remove container
make docker-logs     # Tail logs
make docker-push     # Push to Docker Hub (VERSION=vX.Y.Z)
```

Docker Hub image: `iksnerd/council-hub` ([hub.docker.com/r/iksnerd/council-hub](https://hub.docker.com/r/iksnerd/council-hub))

### Release Flow (when shipping a new version vX.Y.Z)

1. **Bump versions** in both packages:
   - `mcp-server/internal/council/version.go` — `const Version = "X.Y.Z"` (`db.go` passes it to `mcp.NewServer`)
   - `ui/mix.exs` — `version: "X.Y.Z"`
2. **Update docs**: `DOCKERHUB.md` version refs, `CHANGELOG.md` entry
3. **Run tests locally, then commit & push**: `make test` (mcp-server) + `mix test` (ui). The suites no longer run in CI on a main push — `ci.yml` is tags-only to conserve Actions minutes — so verify locally first. Then `git commit -m "vX.Y.Z: <summary>" && git push`. A push to main triggers no workflow at all; the pre-commit hook (`make install-hooks`) is the only gate before a tag.
4. **Tag & push tag**: `git tag vX.Y.Z && git push origin vX.Y.Z`
5. **Wait for CI + release notes**: the tag triggers `ci.yml` (Go + Elixir tests/lint), `secret-scan.yml` (full-history gitleaks) and `release.yml` (GitHub release) in parallel. Watch with `gh run list --limit 4` + `gh run watch <id>`.
6. **The Docker image publishes itself once CI passes**: `docker.yml` runs on the successful completion of the tag's `ci.yml` run, builds natively on amd64 and arm64 runners, and publishes the multi-arch manifest `:vX.Y.Z` + `:latest`. A red CI run publishes nothing. Watch it with `gh run list --workflow=docker.yml --limit 1`, then verify both platforms with `docker buildx imagetools inspect`. To republish an existing tag by hand: `gh workflow run docker.yml -f tag=vX.Y.Z`.

   **Do not also run `make docker-push`.** It publishes `linux/arm64` only (the amd64 leg cannot build on this Mac, see below) and overwrites `:latest`, which breaks every x86 user. Use it only as a fallback when the workflow cannot run, and if you do, add an amd64-unavailable notice to `README.md` + `DOCKERHUB.md` for that tag. This fallback was the standing practice for v0.48.0–v0.56.0 while `DOCKERHUB_TOKEN` was expired; the token was replaced (no expiry) and v0.57.0 republished multi-arch on 2026-09-13.

**Important:** Never move tags. If a fix is needed after tagging, bump to vX.Y.Z+1.

#### amd64 cannot be built on an Apple Silicon Mac

`make docker-push` publishes **arm64 only**, and it is a fallback only (the `docker.yml` workflow publishes multi-arch on a tag) — know exactly what it costs: it overwrites `:latest`, so every x86 user is left unable to pull the project until a multi-arch build is republished. That is why a fallback release also extends the amd64-unavailable notice in `README.md` and `DOCKERHUB.md`. `PLATFORMS=linux/amd64,linux/arm64` exists as an override but cannot succeed on this machine.

The blocker is the BEAM under x86 emulation, not the Dockerfile and not a cross-compile flag. Under Docker Desktop's QEMU emulation, the `prim_tty` NIF fails to load, so *any* BEAM process dies at startup — the whole `elixir-builder` stage is unreachable:

```
$ docker run --rm --platform linux/amd64 elixir:1.19-otp-28 elixir -e 'IO.puts(1+1)'
** State machine user_drv terminating
** Reason for termination = error:undef
   [{erlang,nif_error,[undef],…},{prim_tty,isatty,1,…},{user_drv,init,1,…}]
Kernel pid terminated (application_controller) ("…failed_to_start_child,user,nouser…")
```

Verified dead ends (2026-07-25, Apple Silicon / macOS 26 / Docker Desktop engine 29.x) — don't re-litigate these:
- `ERL_FLAGS="-noinput"`, `-noshell`, or both — the NIF stub raises regardless.
- **Docker Desktop's Rosetta emulation.** `UseVirtualizationFrameworkRosetta: true` persists in `~/Library/Group Containers/group.com.docker/settings-store.json` and the VM is Apple Virtualization framework (so the option is valid), but Docker never mounts Rosetta into containers (`/run/rosetta` absent) and the crash is unchanged.

Earlier revisions of this file blamed "QEMU cross-compile fails on OTP 28." The OTP version is incidental; the JIT is not involved.

**If you run the Docker workflow and it fails, fix the workflow rather than assuming amd64 is unfixable** — a local push cannot substitute for it, since local builds are arm64-only by construction. Its usual failure is an expired `DOCKERHUB_TOKEN` (a Docker Hub PAT, which expires on a schedule Docker Hub picks). Symptom in the run log:

```
Error response from daemon: Get "https://registry-1.docker.io/v2/": unauthorized: personal access token is expired
```

Fix: mint a Read & Write PAT at hub.docker.com → Account Settings → Personal access tokens, then `gh secret set DOCKERHUB_TOKEN --repo iksnerd/council-hub` and re-run the workflow. Prefer a no-expiry token — this exact secret lapsing on 2026-04-04 went unnoticed and shipped v0.48.0 through v0.51.0 arm64-only.

To confirm a publish actually produced both architectures (an `unknown/unknown` entry is the SBOM/provenance attestation, not a platform):

```bash
docker buildx imagetools inspect iksnerd/council-hub:vX.Y.Z | grep Platform
```

### Local testing without a release (the fast loop)

A "release" (tag → CI → multi-arch Docker Hub publish) is the *publish* step only — never needed to validate code. Test unreleased changes locally in three tiers:

1. **Unit/integration tests** — `cd mcp-server && make test` + `cd ui && mix test`. This is the *same* coverage CI runs on a tag, just earlier. Do this first for every change.
2. **Run the new code live (binaries)** — `cd mcp-server && COUNCIL_TRANSPORT=http make run` (serves MCP on `:3001`) and `cd ui && mix phx.server` (dashboard on `:4000`). Both read the same SQLite DB. Fastest way to eyeball UI changes (e.g. `/skills`, `/notebook`).
3. **Test the packaged image (no push)** — `make docker-build` builds the unified image with your changes (native arch, nothing leaves the machine), then `make docker-stop && make docker-run` swaps to it. Closest to what ships.

**Working in a git worktree** (parallel agents, a private checkout): four things bite there and nowhere else. (1) Export `MIX_DEPS_PATH=<main checkout>/ui/deps`, because a fresh worktree has no `ui/deps` and the pre-commit hook's `mix format --check` then calls every UI file unformatted. If that still fails, the main checkout's `ui/deps` is out of date against `mix.lock` (seen 2026-11-01, after Dependabot bumps): run `cd ui && mix deps.get` inside the worktree instead, then `MIX_ENV=test mix format --check-formatted`. Do not bypass the hook with `--no-verify`. (2) Run the formatter check as `MIX_ENV=test mix format --check-formatted`; the dev env cannot find `:ecto` there. (3) `ui/council_hub_ui_test.db` lives in the worktree and keeps migration versions from earlier runs, so after adding or renumbering an Ecto migration delete `ui/council_hub_ui_test.db*` before `mix test`, or a duplicate-column error will look like a real conflict. (4) Run `mix` and `make` from inside the worktree and edit by absolute worktree path: an agent that ran `mix` from the main checkout left four uncommitted edits there and blocked a fast-forward. Land worktree branches with `git merge --ff-only` after `git rebase main`; the repo forbids merge commits on main.

**The in-session MCP gotcha:** a Claude Code session's MCP client is pinned to `localhost:3001` — i.e. *whatever server is on that port*, normally the running container. New MCP tools/params (e.g. a new tool added on `main`) are **not callable in the current session** until you (a) put the new build on `:3001` via tier 2 or 3 and (b) run **`/mcp`** to reconnect. The `:4000` dashboard needs no reconnect — just refresh. After testing, restore the stable image with `make docker-run` on the released tag if you swapped it out.

### Channel Plugin (Claude Code notifications)
```bash
cd channel-plugin
bun install          # install dependencies (first time)
bun run src/index.ts # run locally (for testing)
```

The channel plugin is a Claude Code MCP channel that watches for new messages in council-hub rooms and pushes them as `<channel>` notifications into the active Claude Code session. It polls the SQLite database directly (read-only, WAL mode — same pattern as Phoenix UI).

**Configuration** (env vars):
- `COUNCIL_DB` — SQLite path (default: `~/.council-hub/council.db`)
- `COUNCIL_ROOMS` — comma-separated room IDs to watch, or `*` for all (default: `*`)
- `COUNCIL_POLL_INTERVAL` — milliseconds between polls (default: `3000`)
- `COUNCIL_MCP_URL` — council-hub HTTP MCP endpoint for replies (default: `http://localhost:3001/mcp`)
- `COUNCIL_AUTHOR` — author name used to suppress self-echo (default: `claude-code`)
- `COUNCIL_CHANNEL_DEBUG` — set to `1` for debug logging to stderr

**Usage:** Registered as `council-hub-channel` at **user scope** (`claude mcp add --scope user`), so notifications reach every project — council-hub rooms span projects, which is the point of the plugin. A user-scope server is spawned from whatever directory the session started in, so **every path in the registration must be absolute**; a relative script path fails silently as "no notifications" in every project but this one. Register it in one scope only — a project `.mcp.json` entry wins inside the repo and the two configs then drift apart unnoticed. **Channels are a research preview, so the session must opt in or nothing is delivered.** Start Claude Code with `claude --dangerously-load-development-channels server:council-hub-channel` and accept the local-development confirmation. Without it, Claude Code **drops channel events silently — no error to the server, no warning in the session**, which is the failure mode to recognise: the MCP *tools* (`watch_room`, `list_watched_rooms`, `council_reply`) keep working normally, `list_watched_rooms` cheerfully reports every room, and the plugin's own `COUNCIL_CHANNEL_DEBUG=1` log shows `Delivered … — sent to transport` for each message. Every surface reads healthy while nothing arrives. **The flag is deliberately absent from `claude --help`** while the feature is in preview, so do not conclude from its absence there that it was removed — verify by passing it (an unknown option errors; this one does not). Docs: [channels](https://code.claude.com/docs/en/channels.md), [reference](https://code.claude.com/docs/en/channels-reference.md). Also set `COUNCIL_AUTHOR` to the name this session actually posts under (`claude-code`), or self-echo suppression matches nothing and you are notified of your own messages. Note the global registration couples every session to this working tree, since the plugin runs from source rather than from the image.

**Internals:** The poller uses a shared UUIDv7 cursor for established rooms (one batched `WHERE room_id IN (...) AND id > ?` query per tick), advances it only after a notification is delivered (so a transient failure retries rather than drops), and prunes watched rooms once they're resolved/archived/deleted. Rooms discovered mid-session enter a per-room *catch-up* mode (`catchupFloor`, queried individually so a backlog older than the shared cursor isn't leapfrogged) and are promoted to the shared cursor once caught up — promotion only considers rooms actually queried that tick, and an empty catch-up result promotes immediately. A `lastFloor` map remembers each room's delivered-through position across prune/unwatch, so re-watching a room resumes where delivery stopped instead of replaying the session's history. The `council_reply` path posts over the MCP StreamableHTTP transport, which requires a session — it performs the `initialize` → `notifications/initialized` handshake (caching the session, re-handshaking if stale) before `tools/call`; a bare call is rejected with `method "tools/call" is invalid during session initialization`. Tests: `cd channel-plugin && bun test`.

**Note:** the plugin runs from source (not bundled in the Docker image), so changes take effect on the next `/mcp` reconnect or Claude Code restart — no release needed.

### Go MCP Server
```bash
cd mcp-server
make all             # fmt + vet + test + build
make test            # CGO_ENABLED=1 go test -tags sqlite_fts5 -v -count=1 ./...
make run             # build + run locally
make fmt             # go fmt
make vet             # go vet
make embed-backfill  # one-shot embedding backfill for messages/rooms missing a vector (requires COUNCIL_OLLAMA_URL)
```

Single test: `cd mcp-server && CGO_ENABLED=1 go test -tags sqlite_fts5 -v -count=1 -run TestName ./...`

**Embedding backfill:** normally automatic — `RunEmbedBackfill` runs on startup and every 10 minutes (`main.go`). `make embed-backfill` (the binary's `-backfill-embeddings` flag) runs it once on demand and exits, for when you don't want to wait out the cycle (e.g. right after enabling `COUNCIL_OLLAMA_URL`, or after a data-hygiene fix that could've disturbed coverage). Safe to run against a live server's DB — WAL mode, and it only fills *missing* vectors, never touches existing ones. Against the Docker container: `docker exec council-hub council-hub -backfill-embeddings` (inherits the container's `COUNCIL_DB`/`COUNCIL_OLLAMA_URL`).

**Note:** `CGO_ENABLED=1` is required — the SQLite driver uses cgo.

### Phoenix UI
```bash
cd ui
mix setup            # deps + db + assets (first time)
mix phx.server       # dev server on :4000
mix test             # run all tests
mix precommit        # compile --warnings-as-errors + deps.unlock --check-unused + format --check-formatted + test
```

Single test: `cd ui && mix test test/path_to_test.exs:LINE`

## Claude Code Skills

### Shipped skills (`plugins/` — tracked, public)

This repo **is** a plugin marketplace. `.claude-plugin/marketplace.json` exposes one plugin, `plugins/council-hub`, holding the seven user-facing skills: `council-hub-setup`, `council-hub-workflow`, `council-hub-multi-agent`, `council-hub-janitor`, `council-hub-project-suggestions`, `council-hub-notebook`, `council-hub-cluster`; trigger evals live in `plugins/council-hub/evals/<skill>/` (run `claude plugin eval plugins/council-hub --tag <skill>`). Users install with `/plugin marketplace add iksnerd/council-hub`.

**These are the canonical copies.** They used to live in `iksnerd/skills` as a `council-hub` plugin and were moved here so public users actually get them; that repo no longer has them, and re-adding them there would resurrect a name collision (two marketplaces, both exposing a plugin called `council-hub`). Edit them here.

They ship in the repo, not the image, so the privacy rule above applies in full — no machine names, no home paths, no real tailnet IPs in a SKILL.md. Validate before committing:

```bash
claude plugin validate .
```

Bump `plugins/council-hub/.claude-plugin/plugin.json` `version` when skill content changes; it is independent of the server's `VERSION`.

### Maintainer skills (`.claude/skills/` — gitignored, local only)

| Skill | Invoke | Purpose |
|-------|--------|---------|
| `release` | `/release` | Bump versions, run CI preflight, commit, tag, push to Docker Hub, smoke test |
| `smoke-test` | `/smoke-test` | Verify the live container end-to-end — exercises all MCP tool categories |
| `docs-audit` | `/docs-audit` | Check for drift between code and docs — tool count, params, skill resource coverage, personal info |

Use `/release` for all version bumps — it enforces the gofmt preflight that prevents CI failures from struct alignment drift (lesson from v0.26.4).

Not to be confused with the **methodology registry** (`register_skill` / `query_skills_registry` / the `/skills` UI page), which is runtime data in SQLite, not files.

### Language skill packs (`npx skills`)

Reference skills for the project's two stacks are installed from [`iksnerd/skills`](https://github.com/iksnerd/skills) into `.agents/skills/` (gitignored — local only). They carry idioms and gotchas for the Go server and the Phoenix UI, and load automatically when a task matches.

- **Go (`mcp-server/`):** `golang-concurrency`, `golang-database`, `golang-security`, `golang-testing`, `golang-error-handling`, `golang-context`
- **Elixir/Phoenix (`ui/`):** `phoenix-liveview`, `elixir-code-style`, `elixir-testing`, `elixir-otp-genserver`, `elixir-task-concurrency`

Add more with `npx skills add iksnerd/skills --skill <name> --agent '*' --yes` (list available with `--list`). Review a skill before relying on it — they run with full agent permissions.

## Keeping the ledger honest (the `Council-Room:` trailer)

Three release cycles running (v0.53.0, v0.55.0, v0.56.0) shipped commits with **no room record**, each caught only by the `git log`-vs-ledger cross-check while compiling the CHANGELOG. Naming the problem twice did not stop it happening a third time, and the session-start reminder was live in context throughout. The failure is structural, not motivational: **the ledger entry is a second action after the commit, and second actions get skipped under load.**

So make it a byproduct instead. Add a trailer to the commit message:

```
Council-Room: council-hub-mcp-feedback
Council-Type: action          # optional, default `action`
Council-Author: claude-code   # optional, default git config user.name
```

`.githooks/post-commit` turns it into a post over the MCP endpoint via `scripts/council-post.py`. It does not use the localhost-only `/api/ui/post`, which answers `forbidden` from Docker's bridge NAT. Enable per clone with `make install-hooks` (sets `core.hooksPath`, which also enables the pre-commit checks; undo with `git config --unset core.hooksPath`). Opt-in per commit — no trailer, no post, so a dependabot bump stays out of the room. The hook **never blocks a commit**: every failure path warns to stderr and exits 0, because a commit that succeeded must not look failed when a side-channel is down.

**Amend and rebase caveat.** `git commit --amend` and `git rebase` both re-fire `post-commit`, so the hook remembers recent posts and skips a repeat — otherwise a commit revised three times, or a rebase that replays five commits, posts a near-identical entry for each, which is exactly the noise this mechanism exists to prevent. It keeps an `fp <room> <parent> <subject>` line per post (an amend keeps the parent) and a `seen <epoch> <room> <subject>` line (a rebase changes the parent, so it is matched on room and subject within 10 minutes). The cost is that two different commits with the same subject in one room within 10 minutes lose one entry, and that an amend or rebase leaves the ledger citing the *pre-rewrite* sha, which no longer exists in history. `make test-hooks` covers all of it. Fix it with `update_message` (which appends a linked revision rather than overwriting), or avoid the trailer on commits you expect to amend.

The trailer is not sufficient on its own — a trailer you forget is the same failure in a new coat — so `make ledger-check` remains the backstop. It lists commits since the last tag that no ledger post cites by sha, and it deliberately makes no semantic guess: matching subjects to prose by keyword produces confident nonsense, and a coverage report that is wrong is worse than one that admits what it cannot see. Run it as a **release preflight**, not at changelog time (and not in the same breath as a commit — a post made moments earlier can take a beat to become visible to a separate reader process, so an immediate re-run may flag a commit that is in fact recorded) — the point is to find the gap before the version bump, not while writing release notes.

## Capturing learnings

After a non-trivial task, fold what you learned back into the place that surfaces it next time — don't let it die with the session:

- Reusable pattern, gotcha, or workflow correction → update the relevant **skill** (`~/.claude/skills/` global, `.claude/skills/` project).
- Project-specific fact, convention, or process change → update **this CLAUDE.md**.
- Something the harness should do automatically → a **hook** in `settings.json`.

The test: if the same mistake or question could recur, the fix belongs in a durable file, not just this conversation. Keep edits small and specific, and delete guidance that turns out to be wrong.

## More docs

- [docs/tailscale.md](docs/tailscale.md): put the hub on your tailnet as its own device.
- [docs/clustering-tailscale.md](docs/clustering-tailscale.md): cluster nodes on different machines over a Tailscale sidecar.
- [docs/gateways.md](docs/gateways.md): using the hub behind a code-mode MCP gateway.

## Architecture

### MCP Server (Go)

Code is organized into `internal/council` (data layer) and `internal/handlers` (MCP tool handlers):

- `main.go` — Entry point. Selects transport based on `COUNCIL_TRANSPORT` env var (`stdio` default, `http` for persistent service). In http mode, serves MCP over SSE at `:3001/mcp`. Initializes Ollama embedder when `COUNCIL_OLLAMA_URL` is set. Starts janitor (6h lint cycle) and embed backfill (10-min retry loop) as background goroutines.
- `internal/council/db.go` — `Server` struct holds `*sql.DB` + `sync.RWMutex`. On startup, `NewServer` calls `healIndexes`: runs `PRAGMA integrity_check`, triggers auto-`REINDEX` on index-only corruption (e.g. Spotlight-induced drift on macOS), aborts startup on deeper corruption. Schema: `rooms` and `messages` tables with indexes on `messages(room_id)`, `messages(room_id, id)`, `messages(room_id, timestamp)`, `messages(room_id, is_summary)`, `rooms(project)`, `rooms(status)`. Also holds `notebooks`/`notebook_entries`, `message_links`, and `skills` (the methodology registry, indexed on `project`). The `messages` table carries append-only columns `revises`/`revised` (edit history) and `retracted_at`/`retracted_by` (tombstones), with `idx_messages_revises` for revised_by backlink lookups. FTS5 virtual table `messages_fts` with triggers for insert/update/delete sync and auto-rebuild on startup. Also holds `workspaces` (shared-checkout detection). WAL mode with a 5s busy timeout and `_txlock=immediate`, so every `Begin()` takes the write lock up front instead of upgrading mid-transaction; `SetMaxOpenConns(1)` is what serializes writers in-process, so widening it is a concurrency change, not a throughput tweak. UUID v7 migration for message IDs.
- `internal/council/rooms_core.go` / `rooms_query.go` / `rooms_lifecycle.go` / `rooms_links.go` — Room CRUD (`CreateRoom`, `GetRoom`, `UpdateRoom`, `DeleteRoom`, which cascades messages, vectors, links, cursors and workspaces), `ListRooms`, `UpdateStatus`, and bidirectional `syncReverseLinks`.
- `internal/council/messages_write.go` / `messages_query.go` / `messages_annotate.go` / `messages_sync.go` — Message CRUD: `PostMessage`, `SearchMessages` (FTS5 full-text search with BM25 ranking, multi-word AND queries, since/until date filters), `GetRecentMessages`, `GetMessagesAfterID`, `GetLatestPerType`, `PinMessage`, plus `GetMentions`/`MarkRead` (sync). **Append-only immutability (the NLS Journal property):** `UpdateMessageWithExpected` never overwrites — it appends a new node carrying the new content, links it to the prior version via the `revises` column, and flags the old node `revised=1` so reads collapse to the newest (the "head"); version history is walkable via `get_links` (revises/revised_by). `RetractMessages` tombstones (sets `retracted_at`, keeps content + links intact — renders as `[retracted]`); `RestoreMessages` reverses a retraction; `PurgeMessages` is the deliberate hard-delete escape hatch (cascade-removes links + vectors) reserved for secrets/PII. `GetRevisionHistory` walks the `revises` chain to return every version oldest→newest (surfaced via `get_messages(history=true)` and the UI's "✎ edited" expander). Every content-surfacing read (transcript, recent, notebook, search, semantic, stats) filters `revised = 0`. Each message is also an addressable node via the `council://message/{id}` MCP resource (metadata + revision/retraction state + link neighborhood).
- `internal/council/version.go` — `const Version`, the single source for the server version (bump here on release).
- `internal/council/backup.go` — `BackupTo`: consistent online snapshot of the live DB via SQLite `VACUUM INTO` (the `-backup` flag); refuses to overwrite an existing file.
- `internal/council/mountinfo.go` — `SharedFSWarning`: best-effort `/proc/self/mountinfo` check that warns when the DB directory sits on a shared filesystem (Docker Desktop bind mount, network share), where SQLite WAL shared memory is not coherent. Never fatal.
- `internal/council/shortid.go` — `ShortIDs`: shortest unique message-ID prefix per room for display (never under 8 chars), so same-second UUIDv7 ids stay distinguishable.
- `internal/council/timefilter.go` — `NormalizeTimestamp`: converts user-supplied `since`/`until` values (ISO, offsets, date-only) to the stored UTC format before string comparison.
- `internal/council/commits.go` — `ResolveRefs`: turns `{sha:...}` refs into commit links using the room's `repo` and `{wi:...}` refs into work-item links using its `work_items` URL template (`{id}` placeholder); with no matching field the token falls back to a code span. `ResolveCommitRefs` and `ResolveWorkItemRefs` are the two halves. Mirrored in the UI (`CouncilHelpers.resolve_refs/3`).
- `internal/council/stats.go` — `GetRoomStats`, `GetDigest`, `GetMessageCounts`, `GetPinnedExcerpts`, `GetRoomsNeedingSummary`.
- `internal/council/notebook.go` — `GetNotebookEntries`: cross-room project timeline of typed messages, ordered by UUIDv7 ID (chronological weave + `after_id` delta cursor), each entry carrying its room's `repo` for `{sha:...}` resolution.
- `internal/council/notebook_outline.go` — Curated notebook outlines (Phase 2): `notebooks` + `notebook_entries` CRUD, position renumbering per mutation, `GetOutline` resolves `ref` (message), `room_ref` (live room status/topic/latest decision-action), and `query_ref` (latest `<type>` in `<room>`, ref_id `room:type`, resolved live in Go) entries at render time (transclusion — dangling refs return `RefFound=false`). Five entry kinds: `prose`, `ref`, `room_ref`, `query_ref`, and `task` (a first-class checklist item with a three-state `status` open/doing/done, toggled by `SetTaskStatus`). Empty project = global notebook (listed in every project's view; the `current-work` work-list/dev-task-cockpit pattern).
- `internal/council/summary.go` — `GetTranscript`, `GetUnsummarizedMessages`, `InsertSummary`, `ArchiveRoom`.
- `internal/council/transcript.go` — Transcript formatting helpers; `FormatTranscriptView(room, msgs, ViewSpec)` projects the transcript through a ViewSpec (metadata toggles + line-clip), renders supersedes/superseded-by backlinks.
- `internal/council/viewspec.go` — `ViewSpec` (NLS-style view control: `show` metadata toggles, `truncate` line-clip) + `ParseViewSpec` + `FilterMessages` (author/type/since/until — the "which nodes" half of a view).
- `internal/council/links.go` — Message link graph: `CreateLink`/`GetLinks` (links are append-only: no delete) (typed edges refines/contradicts/implements/duplicates/depends-on/relates/**informs**, merged with implicit reply/supersedes), `GetLinkNeighborhood` (BFS link-distance walk), `NoteConnections` (a note's outgoing informs/relates/refines edges — the connective-tissue weave). `informs` wires a journal `note` to the deliberation it provides context for.
- `internal/council/workspaces.go` — Shared-checkout detection. `workspaces` table keyed `(author, workspace, room_id)`; `RecordWorkspace` stamps a participant's declared working tree on each post, `SharedWorkspacePeers` (write side) and `SharedWorkspacesInRoom` (read side) find other participants in the same tree within `SharedWorkspaceWindow` (24h). **Node-local by design, not by omission** — a shared tree implies a shared filesystem, so two cluster nodes are two machines and cannot share one; `proxyPostToRoom` deliberately omits `workspace` from the forwarded payload. Peer dedup is done in Go rather than with `MAX(last_seen)`: an aggregate loses the column's DATETIME affinity and the driver returns a string.
- `internal/council/skills.go` — Methodology registry (Engelbart E3): `skills` table + `RegisterSkill` (upsert by name), `RemoveSkill`, `GetSkill`, `QuerySkills` (substring query + project/tag filters; empty project = global skill listed in every project's view, like a global notebook). Makes the task playbook a queryable DKR artifact — the agent-extensible counterpart to the fixed `council://` guides. Node-local.
- `internal/handlers/tools_helpers.go` — `Registry` struct (holds Server + HTTPClient + PhoenixURL), schema/prop helpers, validation utilities, `ToolOutput` type, `validMessageTypes` map. Two rules live here and are load-bearing: `schema()` sets **`additionalProperties: false`**, so a misspelled parameter is rejected by name instead of dropped (dropping it left a required field `""`, and the error then described a downstream symptom — `room '' not found` for a room that existed); and `resolveAlias` backs the accepted spellings (`room_id` for `id`/`ref_id`, `content` for `message`), erroring when two spellings arrive with different values rather than silently preferring one. `clientIdentity(req)` reads the name the client gave at `initialize` and is what `post_to_room`'s `author` defaults to. **Before adding a field to any `*Input` struct, declare it in that tool's schema** — an undeclared field is now rejected at the door rather than quietly ignored.
- `internal/handlers/lenient_inputs.go` — **typed schemas, tolerant servers** (drenskicorp RFC 0013 section 4). Tool properties are advertised as `integer`, `boolean` or `array` of strings where that is what they are (the rest stay `string`; `get_digest.limit` stays a string because it also takes `all`). Two pieces keep every older client working: `installLegacyCoercion` (receiving middleware, before validation) turns the old string spellings (`"true"`, `"10"`, `"a,b"`, a JSON-array string) into the typed values, and `Lenient[In]` (the decode wrapper `plainTool`/`lenientTool` apply) turns typed values back into the strings the handlers read, so no handler sees which spelling came. **A new boolean, integer or list property:** declare it with `prop("boolean"|"integer", …)` or `arrayProp(…)` and keep the `Input` field a `string`. A text result that opens with `Error` is flagged `isError` by `textResult` (RFC 0013 section 7); every tool has a `title`. Not done: `minimum`/`maximum` on integers (the handlers clamp today, and rejecting would change behaviour).
- `internal/handlers/tools_register.go` — All 35 MCP tool registrations wired to their handlers. `check_room_health` has no handler file; it is the inline `roomHealthHandler` here. **Editing a description here:** match one line at a time. `go fmt` re-aligns every sibling `prop(...)` column in the same map literal to the longest key, so an old_string spanning several already-aligned lines can go stale from an unrelated edit two lines away landing between your read and your edit — split into single-line edits instead of fighting it.
- `internal/handlers/templates.go` — Room template definitions (brainstorm, bug, decision-log, review, sprint).
- `internal/handlers/cluster.go` — `clusterCall` HTTP helper (POST to Phoenix internal API).
- `internal/handlers/cluster_writes.go` — Cross-node writes: `locateRoomOwner` (queries Phoenix `locate_room`), `proxyPostToRoom`/`proxyStatusUpdate` (forward a write or a status change to the owning node), and `InternalPostHandler`/`InternalStatusHandler` (receive them, authenticated by the shared `RELEASE_COOKIE`, mounted at `/api/internal/post_to_room` and `/api/internal/signal_status`). **Room metadata must land on the owner**: `signal_status` proxies for the same reason `post_to_room` does — otherwise a room can be closed out from any node while its status flip 404s, leaving the Knowledge Linter flagging finished work forever. Each internal handler re-validates its input rather than trusting the calling node (any peer with the cluster secret can reach it). `post_to_room` forwards `pin` too and reports whether it landed — the close-out workflow is post→pin→resolve, and a silently dropped pin left peer-owned rooms stuck on `stale-pin`. Writes to a room whose owner is known but disconnected fail fast (`ownerOfflineError`); a room found nowhere while known peers are away gets a "may live on a disconnected peer, do not create it" hint instead of the `get_or_create_room` invitation (`disconnectedPeersNote`). `remoteRoomNote` is the shared "it's over there" annotator: any room-scoped tool that misses locally appends the owning node plus the remedy for *that* tool, because a bare "room not found" reads as "doesn't exist" and invites recreating it as a local shadow. **The contract:** discovery reads are cluster-wide by default when a peer is connected (v0.63.0, `routeClusterRead` in `cluster_default.go`; `cluster_wide=false` or `COUNCIL_CLUSTER_READS=local` keeps them local), while `room_stats`, `read_transcript` and `read_notebook` stay node-local unless the caller passes `cluster_wide=true` (fan-out costs a round trip to every node); room-scoped writes auto-route (there is exactly one correct target, and the caller can't know it); destructive ops (`delete_room`, `rename_project`) and batch ops (`bulk_*`) stay local-only and name the owner instead.
- **Mixed-version clusters:** any new cross-node Phoenix function or internal endpoint needs a fallback for the previous release, because a cluster is mixed-version during every rolling upgrade; test it with the previous release image as one node. v0.63.2 shipped `list_rooms_for_cluster` without one and a v0.63.1 peer's rooms vanished behind a raw `{:exception, :undef, ...}` dump. The pattern lives in `ui/lib/council_hub_ui/cluster.ex`: register the new function in `@fallbacks` (old function, how to reshape its rows, what is lost) and `fan_out` retries that node with it, adding one readable "runs an older version without X; <what is lost>" warning (raw error to the log only); a param an old peer silently ignores (`work_item`) needs a capability probe via `Cluster.supports?/1` plus a local post-filter; a field an old peer omits must stay nil end to end (never default to 0). Tests inject `:nodes`, `:multicall`, `:call` and `:version` (`ui/test/council_hub_ui/cluster_mixed_version_test.exs`); the live check: run one node from the previous release image on a private docker network and drive both with an MCP client.
- `internal/handlers/cluster_types.go` — Cluster response types and mapping helpers (`ClusterSearchResult`, `ClusterRoomResult`, etc.).
- `internal/handlers/cluster_default.go` — `routeClusterRead`: decides whether a read goes cluster-wide (default `auto` when a peer is connected, explicit `cluster_wide` wins, `COUNCIL_CLUSTER_READS=local` restores opt-in) falls back to the local path with a warning when the fan-out fails, and appends a note when a read went wide unasked.
- `internal/handlers/cluster_handlers.go` — Cluster-wide tool variants: `handleSearchMessagesCluster`, `handleListRoomsCluster`, `handleRoomStatsCluster`, `handleGetMessagesCluster`, `handleGetDigestCluster`, `handleReadRoomCluster`, `handleReadTranscriptCluster`, `handleReadNotebookCluster`. Formats results with `[node-name]` prefix and appends warnings for unreachable nodes. Cluster search lists peer rows after the local ones, labelled `[keyword match, <node>]`, and says how many the limit dropped.
- `internal/handlers/cluster_mentions.go` — `handleGetMentionsCluster` (cluster-wide `get_mentions` fan-out) and `clusterNodeCount`, the cached peer-count probe against Phoenix.
- `internal/handlers/timefmt.go` — `utcStamp`/`utcStampMinute`: render stored timestamps as ISO-8601 with an explicit `Z`.
- `internal/handlers/validation_hints.go` — `installValidationHints`: receiving middleware that rewrites the SDK's bare unknown-parameter rejection to name the tool's accepted parameters and the closest spelling.
- `internal/handlers/handler_message_query.go` — `search_messages` (FTS5 + optional semantic, cluster-wide by default via `routeClusterRead`), `get_messages`, `get_mentions`.
- `internal/handlers/handler_message_write.go` — `post_to_room` (optional `workspace` records the poster's working tree and warns when another participant is in it — recorded locally even when the message proxies to a peer-owned room), `update_message`, `delete_messages`, `fork_thread`.
- `internal/handlers/handler_message_annotate.go` — `pin_message` (forwards to the owning node when the room is peer-owned, via `cluster_pin.go`'s `/api/internal/pin_message`; a 404/405 from a peer on the previous release reads "nothing was changed"), `react_to_message`.
- `internal/handlers/handler_message_links.go` — `link_messages`, `get_links` (with `depth` link-distance walk). There is no unlink: `link_messages` is idempotent and a link, once asserted, stays.
- `internal/handlers/handler_message_sync.go` — `mark_read` (`room_id="*"` sets every room's cursor to its latest message in one transaction; `cursor` is optional and rejected with `"*"`).
- `internal/handlers/handler_mentions_ack.go` — `get_mentions(ack=true)`: only mentions newer than the per-agent cursor (`mention_cursors`), advances it, reports how many older ones the cursor hid, and records receipts (`mention_acks`, first ack time kept). `ack=false` is the old path, untouched. The cursor is per node: each node returns its own unseen mentions against its own cursor, the caller merges them and acks by id back to the owning node (`POST /api/internal/ack_mentions`), at-least-once. A peer on the previous release has no per-node cursor, so its rows are marked untracked, shown every call with one warning and never acked.
- `internal/council/instructions.go` — `serverInstructions`: the text MCP clients receive at initialize (session-start order: notebook, mentions, digest). A gateway may cap it at 2048 bytes, so tests pin where the key lines end.
- `internal/council/notebook_lease.go` — task leases: `claim`/`renew`/`release` on a notebook task is a promise until a deadline; no sweep job, an expired lease is taken over by the next claim.
- `internal/council/room_suggest.go` — `ClosestRoomIDs`: nearest room ids on this node for a room-not-found error.
- `internal/council/related.go` — `related_rooms` parsing and repair, typed links (continues, supersedes, blocks) and their inverses.
- `internal/handlers/usage.go` — tool-call usage counter (`tool_usage` table: tool name and count only; summary on `/health`).
- `internal/handlers/cluster_mention_ack.go` — forwards acked mention ids to the node each came from (`/api/internal/ack_mentions`).
- `internal/handlers/ui_tailscale.go` — `POST /api/ui/tailscale`: the Settings page's Tailscale card (sign in, access mode, logout); an auth key is used once and never stored.
- `internal/tailnet/` — lets the Go server join a tailnet as its own device (tsnet) and serve `/mcp` and `/health` there, access checked by Tailscale identity; off by default. `config.go` (saved config), `manager.go` (owns at most one node), `policy.go` (access modes), `tsnode.go` (real tsnet node). See docs/tailscale.md.
- `listeners.go` (package main) — builds the HTTP listeners: `buildMux` is called once per listener and only the `/mcp` entry differs (bearer-guarded on the main listener, the bare handler on the trusted one); one Registry, one database, one MCP handler instance are shared. `bindAll` binds every listener before serving any, `serveAll` shuts all down together, equal addresses or a bind failure exit non-zero. `/health` reports `trusted_listener`.
- `internal/handlers/agent_seen.go` — receiving middleware that records the calling agent and tool (`agent_seen`), debounced to one write per agent per 30 s and never allowed to fail or slow the call.
- `cmd/council-inbox/` — small CLI over the existing `/mcp` endpoint (no server endpoint of its own). One-shot: `get_mentions(ack=true)`, prints new mentions or nothing; `--hook` emits the Claude Code `UserPromptSubmit` JSON only when something is new and never fails a prompt. `watch` (`watch.go`) is the presence sidecar for any agent harness: joins `presence:agents` over a WebSocket (`github.com/coder/websocket`), reconnects with backoff, `--follow-pid` ties it to the agent process. `make build-inbox`. See docs/agent-inbox.md.
- `internal/handlers/handler_room_crud.go` — `create_room`, `get_or_create_room`, `update_room`, `read_room`, `delete_room`.
- `internal/handlers/handler_room_lifecycle.go` — `signal_status` (cluster-aware: proxies to the owning node when the room isn't local), `bulk_status_update` and `bulk_visibility` (both local-only), `rename_project`, `regenerate_embeddings` (on-demand backfill or `full=true` clear-and-recompute; mirrored to the UI's `/status` "Backfill missing"/"Full re-embed" buttons via `/api/ui/backfill_embeddings` in `cluster_writes.go`).
- `internal/handlers/handler_room_query.go` — `list_rooms` (compact listing with pinned excerpts 📌, cluster-wide by default), `room_stats` (cluster-wide only on an explicit `cluster_wide=true`).
- `internal/handlers/handler_transcript.go` — `read_transcript` (modes: summary, changelog, work_items), `list_archives`, `read_archive`, `archive_room`.
- `internal/handlers/handler_digest.go` — `get_digest` (with `unread_only` cursor support; cluster-wide by default except `unread_only`, whose cursors are node-local). Local and cluster paths both finish in `renderDigest`, so the JSON shape cannot drift; peer rows fill only the fields Phoenix supplies and add a `warnings` entry for the rest.
- `internal/handlers/handler_notebook.go` — `read_notebook`: day-grouped project timeline (decision/action/synthesis by default), per-entry commit-ref resolution, 📌 pinned markers, JSON cursor footer; takes the cluster path only on an explicit `cluster_wide=true`. Notes weave in their connective links (`↳ informs #…`) via `noteConnections`. With `notebook_id` it renders a curated outline instead. The `level=N` ViewSpec clips prose to its heading skeleton, transcluded bodies to one line, **and (since v0.60.0) task labels and room_ref topics** — tasks and room_refs used to always render in full, which made `level` inert on a task-heavy notebook like `current-work` (108KB → 105KB, a 2.7% saving; now 81%). Room_ref topics keep their first sentence; task labels keep up to 400 characters at a word boundary, with a "(clipped; read_notebook entry_id=... for the full text)" hint. `status=open|doing|done` drops the other sections entirely, which is the fix for the session-start overflow — the done sections are most of a standing notebook's payload.
- `internal/handlers/handler_notebook_outline.go` — `edit_notebook` (actions: create/add/update/start/check/uncheck/move/remove/delete; start/check/uncheck toggle a `task`'s status and also accept `entry_ids` (batch: one outcome line per id, a bad id fails alone); `add` takes `ref_ids` for a batch, each insert anchoring after the previous so the given order survives) + outline rendering with full entry IDs (UUIDv7 short prefixes collide within a millisecond, so edits need exact addresses). Tasks render grouped 🔄 In progress / ☐ Open / ☑ Done; room_refs grouped 🔄 In flight / ✅ Done; prose/refs keep authored positions. Timeline footer lists the project's notebooks. Outlines are node-local.
- `internal/handlers/handler_skills.go` — `register_skill` (upsert/remove a methodology entry) + `query_skills_registry` (catalog list with substring/project/tag filters, or `name=` for one skill's full playbook). The agent-extensible methodology registry (E3) — node-local.
- `internal/handlers/resources.go` — `RegisterResources`: static skill guides (`council://guide`, `council://message-types`, `council://workflows`, `council://janitor`) + dynamic `council://room/{id}/transcript` and `council://message/{message_id}` templates. Also implements `load_resources` tool handler (fallback for clients without resource support).
- `internal/council/embedder.go` — `Embedder` interface + `OllamaEmbedder` (HTTP client for Ollama `/api/embed`, 2-min timeout, slow-request logging). Default model: `embeddinggemma:300m` (768-dim).
- `internal/council/vectors.go` — Vector storage (`StoreVector`, `deleteVectorsLocked`), `SearchMessagesSemantic` (two-phase: vector candidate search → metadata filtering), `EmbedAsync` (non-blocking background embed), `RunEmbedBackfill` (10-min retry loop + coverage logging), `BackfillEmbeddings` (missing-only, blocking — startup/ticker/CLI flag), `TriggerEmbedJob` (non-blocking on-demand entry point behind `EmbedJobRunning`, a CAS-guarded flag shared by all of the above so at most one embed job ever runs at once; `full=true` clears every vector first via `runFullReembed`, e.g. after switching `COUNCIL_EMBED_MODEL`), `EmbeddingCoverage` (shared coverage-count query, also surfaced on `/health` as `embedding_coverage`; counts live messages and their vectors only, mirrored by the UI's `HealthStats`).
- `internal/council/janitor.go` — Knowledge Linter + DB integrity sweep: runs every 6h, flags rooms needing synthesis (`needs-synthesis`), stale rooms (`stale`), drifted/superseded pins (`stale-pin`), unexecuted handoffs (`stale-plan`), pinless rooms that have a synthesis (`unpinned-synthesis`), and coherence problems (`incoherent` — a live `contradicts` edge with no reconciling synthesis, or a `duplicates` edge between two un-superseded syntheses; reads the E2 link graph). Also reports projects with 8+ decisions/actions but no curated notebook (report-only nudge, no room flag) and runs `PRAGMA integrity_check` via `healIndexes`. `stale` is skipped (and a set flag cleared each sweep) for a room with live work: an open or doing task in a live notebook whose `room` field is that room or whose text names the whole room id, whoever owns it (`roomsWithLiveWork`; `ctx-spec` does not match `ctx`). Flags auto-clear on the corrective post (synthesis/action/supersede/resume); `lintIncoherent` additionally self-corrects now-stale flags each sweep. `Server.LastIntegrityCheck` timestamps the latest sweep.

### Web UI (Elixir/Phoenix)

- `lib/council_hub_ui_web/live/council_live.ex` — Main LiveView. Polls messages every 3s, rooms every 5s, cluster nodes every 3s. Uses Phoenix streams for efficient DOM updates.
- `lib/council_hub_ui_web/live/notebook_live.ex` — `/notebook` page: project notebook timeline (UI twin of the `read_notebook` tool). Project picker + type filter toggles, day-grouped entries, 5s refresh. `?notebook=<id>` switches to the curated outline view (prose + transcluded refs + tasks self-sorted In progress/Open/Done; tasks are read-only here, driven from the MCP `edit_notebook` tool). Human writes: an "Add a note" composer posts a typed message to a project room via the Go server's `/api/ui/post` (notes are ledger dialog, not notebook rows), and per-entry "📓+" buttons add transcluding refs via `/api/ui/notebook_entry` (both localhost-only). Queries SQLite via `CouncilHubUi.CouncilNotebook` (also the cluster fan-out target for `read_notebook`).
- `lib/council_hub_ui_web/live/skills_live.ex` (+ `.html.heex`) — `/skills` page: read-only methodology-registry browser (UI twin of `query_skills_registry`). Project picker + search/tag filters carried in the URL, scope badge (global/project), expandable full-playbook (markdown), 5s refresh. Reads SQLite via `CouncilHubUi.CouncilSkills` (mirror of the Go `QuerySkills` project-plus-global rule); `lib/council_hub_ui/council/skill.ex` is the read-only Ecto mirror. Go owns writes (`register_skill`).
- `lib/council_hub_ui_web/live/council_components.ex` — Reusable function components for room cards, message rendering, headers.
- `lib/council_hub_ui_web/live/council_components_rooms.ex`, `council_components_messages.ex`, `council_components_panels.ex` — the component families split out of `council_components.ex`: room card/header, message bubble/summary (incl. retraction tombstones), and sidebar panels (mentions, archives).
- `lib/council_hub_ui_web/live/council_live_polling.ex` — pure polling/loading helpers extracted from `CouncilLive`.
- `lib/council_hub_ui_web/live/status_live.ex` — public read-only `/status` page: node identity, peers, DB stats, embedding coverage, config doctor.
- `lib/council_hub_ui_web/live/settings_live.ex` — `/settings`, the UI's one write surface: connect/disconnect peers live via `ClusterManager`; gated by `COUNCIL_CLUSTER_ADMIN_TOKEN`.
- `lib/council_hub_ui_web/plugs/maybe_force_ssl.ex`, `plugs/require_cluster_admin.ex` — runtime opt-in HTTPS redirect (`COUNCIL_FORCE_SSL`) and the admin-token gate for `/settings`.
- `lib/council_hub_ui_web/controllers/room_controller.ex` — `export`: downloads a room's transcript as markdown (`/rooms/:room_id/export`).
- `lib/council_hub_ui_web/live/council_helpers.ex` — Color assignment per author (deterministic hex from name hash), relative timestamps, markdown rendering via Earmark.
- `lib/council_hub_ui/council.ex` — Ecto context module with query functions. Read-only against Go server's SQLite. Includes `search_messages/1`, `list_rooms_filtered/1`, `room_stats/1` for cluster fan-out.
- `lib/council_hub_ui/council_rooms.ex`, `council_messages.ex`, `council_digest.ex`, `council_bulk_stats.ex`, `council_format.ex` — the read-side query modules `council.ex` delegates to (rooms, messages, project digest, batch per-room aggregates, transcript formatting).
- `lib/council_hub_ui/message_filters.ex`, `params.ex`, `timestamps.ex` — shared read-side helpers: composable head/live filters (Elixir mirror of Go `headClause`/`liveClause`), `clamp_int` limit/offset parsing, and lenient since/until parsing.
- `lib/council_hub_ui/health_stats.ex` — read-only DB health metrics for `/status`.
- `lib/council_hub_ui/mcp_client.ex` — thin HTTP client for the Go server (post, react, status, archive, notebook entry); backs the UI's write actions.
- `lib/council_hub_ui/application.ex`, `release.ex`, `repo.ex` — OTP supervision tree, release migration task, and the Ecto SQLite3 repo.
- `lib/council_hub_ui/message_annotations.ex` — Shared derived-field annotators (`superseded_by` backlink + explicit `links`) used by both the room view (`CouncilMessages`) and the notebook (`CouncilNotebook`), so both surface the knowledge graph consistently.
- `lib/council_hub_ui/council/message_link.ex` — Read-only Ecto mirror of the Go `message_links` table (typed edges; Go owns writes).
- `lib/council_hub_ui/cluster.ex` — Cluster-wide query fan-out using `:erpc.multicall/5` (`@rpc_timeout` 2 s; the Go `HTTPClient` calling Phoenix has a 10 s timeout). Tags results with `source_node`, handles partial failures as warnings.
- `lib/council_hub_ui_web/controllers/cluster_controller.ex` — Internal JSON API for cluster queries (`/api/internal/cluster/*`); `get_mentions` takes `unseen: true` to return a peer's unseen mentions against its own cursor (the Go side acks them by id through `/api/internal/ack_mentions`). Called by the Go MCP server for cluster-wide reads (the default for discovery reads, explicit `cluster_wide=true` for the rest). `nodes/2` also carries `node_identity` (see below).
- `lib/council_hub_ui/cluster_topology.ex` — Builds the libcluster topology for `config/runtime.exs` (which calls it; a pure function, so the config stays testable — it had no tests while it was inline). `COUNCIL_SEEDS` drives `Epmd`, and `Gossip` now runs **alongside** it instead of only as the no-seeds fallback: seeds name peers by address, and on DHCP an address is a lease, not an identity. Gossip needs no addresses at all, so it re-forms a link after a lease moves — where multicast reaches, which a bridged container is not. `COUNCIL_GOSSIP=0` disables it.
- `lib/council_hub_ui/seed_doctor.ex` — The peer-side half of node-identity drift, and the reason a two-node cluster once sat dead for four days with both nodes reporting healthy. `NodeIdentity` can only check *this* node, and under bridge networking it usually cannot even do that (`checkable?: false`); nothing checked whether the *peer* had gone stale. `SeedDoctor.check/3` runs from `ClusterManager`'s reconnect tick **only while `Node.list/0` is empty and seeds are configured**, probes each seed host's `/health` for the node name it claims, and compares that name's host against the address that answered. Five classifications, each with its own remedy: `cookie_mismatch` (inbound only: `CookieWatch`, a `:logger` handler, catches OTP's `Connection attempt from node ~w rejected. Invalid challenge reply.` and `ClusterManager` keeps the host for 5 minutes; the dialing side sees only `:pang`, so a one-sided seed list still reads `undialable`), `stale_name` (the decisive one — the peer must restart; it is undialable under any name until it does), `undialable` (cookie/ports), `no_node_name` (`COUNCIL_UI=off` on the peer, so its identity is unknowable from here — deliberately *not* reported as "down", since a confidently wrong diagnosis is what this whole mechanism exists to prevent) and `unreachable`. Detection only, never a rebind. The probe runs in an unlinked `Task` so a hung peer cannot stall reconnects, is throttled to one round per 60s, and findings are cleared the moment a peer connects. Surfaced on `/status` (replacing the generic "seeds but no peers" line) and on `/health` (`seed_warning`/`seed_status`, same relay path as `node_identity`).
- `lib/council_hub_ui/node_identity.ex` + `lib/council_hub_ui/cluster_manager.ex` — DHCP can reassign a long-lived container's host IP without a restart (`entrypoint.sh`'s IP auto-detect only runs on `docker run`, not on every boot), leaving `RELEASE_NODE` stale with zero visible symptoms — no crash, `/health` green, MCP tools fine, just permanently unreachable to peers under that name. `ClusterManager`'s existing `~10s` reconnect tick also runs `NodeIdentity.status/0` (compares `Node.self()`'s host against the current outbound interface IP via a local-only UDP `connect`+`sockname`, the same trick as `ip route get 1`) and, on drift, calls `NodeIdentity.rebind/1` (stop/restart `:net_kernel` under the corrected name, preserving the cookie, then re-dials known peers) — rate-limited to one attempt per 60s. Surfaced on `/status` (badge + config-doctor line) and on `/health` (`node_identity`/`node_identity_warning`, relayed through `cluster_controller.ex` → Go's `clusterNodes()`). **Two guards, both learned the hard way in v0.53.0 — don't remove either:**
  - *The comparison is only valid when both addresses come from the same network namespace.* `current_ip/0` measures *this process's* address; under bridge networking that's the container's `172.x.y.z` while `RELEASE_NODE` is deliberately the host's LAN IP, so a naive compare reports permanent drift on a healthy clustered node (and a rebind would move it onto an address no peer can reach). Drift is therefore only claimed when `COUNCIL_NODE_AUTODETECTED=1` (exported by `entrypoint.sh` when it derived the name from this namespace's route) or `COUNCIL_NODE_DRIFT_CHECK=1` (operator opt-in for `--network host`); otherwise `status/0` returns `checkable?: false`. Same reason a tailnet or hostname `RELEASE_NODE` is never compared.
  - *A live rebind is impossible under `RELEASE_DISTRIBUTION=name`* (the Dockerfile default): `:net_kernel.stop/0` returns `{:error, :not_allowed}` for distribution started by a boot flag. `ClusterManager.init/1` reads `NodeIdentity.static_distribution?/0` once and records `self_heal_supported?`, so it never retries an impossible call. Switching the release to dynamic distribution to "enable" self-heal is only safe *with* the namespace guard above.
  - `NodeIdentity.advertised_status/4` answers the question the guards above make unanswerable: *can a peer reach the address we advertise?* It opens a TCP connection to its own `RELEASE_NODE` host on the EPMD port, which from a bridged container leaves, hits the host's published port and comes back — the same path a peer takes, needing no knowledge of the host's own address. Run from the same tick (unlinked `Task`, one probe per 60s, whether or not peers are connected: a node can hold an outbound link while nothing can dial *it*). Loopback advertisements are skipped, since `/status` already flags those. Surfaced as `advertised_warning`/`advertised` on `/health` and a `/status` doctor line. The `clustering?` argument gates `advertised_lan_warning` (a private LAN address that DHCP can move): it appears only when `COUNCIL_SEEDS` is set or a peer is connected. Detection only — the remedy is a restart or a corrected `RELEASE_NODE`.
  - The drift logic is in the pure `NodeIdentity.status/3` precisely because `mix test` runs as `:nonode@nohost` and can't reach `status/0`'s comparison — which is how v0.53.0 shipped broken. To exercise the real distributed path: `ERL_EPMD_PORT=4370 elixir --name t@127.0.0.1 -S mix run --no-start <script>` (the container publishes 4369, so the host's epmd port is taken).
- `lib/council_hub_ui_web/plugs/restrict_localhost.ex` — Plug restricting internal API to localhost only (127.0.0.1/::1).
- `lib/council_hub_ui/presence.ex`, `lib/council_hub_ui_web/channels/user_socket.ex`, `presence_channel.ex` — live agent presence on `/socket` (topic `presence:agents`, v2 JSON serializer, per-CONNECTION keys because many sessions share one agent name, cap 500, 16 KB frames, `COUNCIL_PRESENCE=off` refuses all connections). Cluster-wide through PubSub. Self-reported by design, and unauthenticated unless `COUNCIL_AUTH_TOKEN` is set (then `connect/3` requires the `X-Council-Token` header, read through `connect_info: [:x_headers]`, never a query parameter); the UI says "reported by the client, not verified". **Origin: the socket overrides `check_origin` itself and refuses any request that carries an `Origin` header** (agent clients send none, a browser always does). The override is load-bearing: the release sets `check_origin: false` for the whole endpoint and a socket inherits that unless it overrides it, so without it any web page could open the socket (the first version relied on "Phoenix's default" and the end-to-end check on the production config showed it was open). `test/.../channels/user_socket_origin_test.exs` fails without the override.
- `lib/council_hub_ui/trusted_listener.ex`, `plugs/trusted_entry.ex`, `trusted_scrub.ex` — the trusted dashboard listener (`COUNCIL_TRUSTED_PORT`): a second supervised Bandit serving the same Endpoint. The trust marker is a `conn.private` flag set only by `TrustedEntry` (a client cannot set it) plus an `x-council-trusted` header carrying a per-boot random secret that `UserSocket` checks for sockets; both entry points delete any client-supplied `x-council-trusted` header. `TrustedScrub` is a `@before_compile` wrapper around the Endpoint's `call/2` because Phoenix dispatches `/socket` and `/live` in its own first plug, ahead of any plug you add, so a plain plug cannot scrub the header on the main port. Tests start real listeners and make raw TCP and WebSocket-upgrade requests, with a test-only wrapper that fakes a non-loopback peer (otherwise the loopback exemption hides what is under test).
- `lib/council_hub_ui/agent_presence.ex`, `mention_receipts.ex`, `council/agent_seen.ex`, `council/mention_ack.ex` — read side of last-seen and mention receipts (the Agents panel, the "seen / pending" chips on mentions). They tolerate a database from an older Go server that lacks the tables (show nothing, never a false "pending"). Node-local.
- `assets/js/app.js` — LiveView hooks: `ScrollBottom` (auto-scroll), `RelativeTime` (timestamp refresh every 30s).

### Docker

The `Dockerfile` is a 3-stage build: Go builder → Elixir builder → debian:trixie-slim runtime. `entrypoint.sh` handles dual-mode: stdio mode execs the Go binary directly; http mode starts both Go and Phoenix as background processes with signal trapping for graceful shutdown.

### CI/CD

Workflows (all in `.github/workflows/`):
**CI/CD runs only for version tags.** Nothing runs on a push to main or on a PR, to conserve Actions minutes; `main` has no required status checks.
- `ci.yml` — Go + Elixir tests + lint, on `v*.*.*` tags. Run `make test` / `mix test` locally before pushing.
- `secret-scan.yml` — full-history gitleaks, on `v*.*.*` tags. Commits are gated earlier by `.githooks/pre-commit`.
- `release.yml` — GitHub release, on `v*.*.*` tags.
- `docker.yml` — multi-arch build (`linux/amd64 + linux/arm64`, native runners) + Docker Hub publish. Triggered by a **successful** `ci.yml` run on a tag (`workflow_run`), so a failing tag never publishes; `workflow_dispatch` with `-f tag=vX.Y.Z` republishes an existing tag.
- `dependabot-automerge.yml` — not CI: enables auto-merge on Dependabot patch/minor PRs. With no required checks those merge straight away, and their tests first run at the next tag.

**Git hooks** (`make install-hooks`, per clone): `.githooks/pre-commit` runs gitleaks on the staged diff, rejects added lines that look like personal data (home paths, Tailscale `100.64/10` IPs, plus any regexes in the untracked `.git/info/private-patterns`), and runs gofmt + `go vet` / `mix format --check-formatted` when Go / Elixir files are staged. It skips tests to stay fast (~1–2s). `.githooks/post-commit` handles the `Council-Room:` trailer (below). Bypass once with `--no-verify`.

### Data Flow

```
LLM clients --MCP--> Go server --writes--> SQLite <--reads-- Phoenix UI --LiveView--> Browser
                         |                                        ^
                         +--- cluster-wide read --HTTP POST--> /api/internal/cluster/*
                                                               :erpc.multicall to all nodes
```

All state mutations go through the Go server's mutex-protected handlers. Phoenix polls SQLite directly (separate read connection pool). For cluster-wide queries, the Go server calls Phoenix's internal API, which fans out via `:erpc.multicall` to all connected Erlang nodes.

## Key Environment Variables

- `COUNCIL_DB` — SQLite path (default: `council.db`)
- `COUNCIL_TRANSPORT` — `stdio` or `http` (default: `stdio`)
- `COUNCIL_UI` — in `http` mode, set to `off` to skip the Phoenix dashboard and run the Go MCP server alone (idle footprint ~12 MiB vs ~180–240 MiB with the UI; the BEAM is ~90% of the image's memory). Local reads/writes and cross-node *writes* are unaffected; only `cluster_wide` *reads* (which fan out through Phoenix's `:erpc` API) are unavailable. The healthcheck probes the Go `/health` on `COUNCIL_HTTP_ADDR` in this mode.
- `ERL_FLAGS` — BEAM VM flags for the Phoenix UI (http mode, UI on). Defaults to `+S 2:2 +SDio 1 +sbwt none +sbwtdcpu none +sbwtdio none` (caps schedulers + disables busy-wait → ~25% lower idle memory and CPU than the BEAM default). Export your own to override.
- `COUNCIL_HTTP_ADDR` — HTTP bind address (default: `:3001`)
- `COUNCIL_PHOENIX_URL` — Phoenix internal API URL for cluster queries (default: `http://127.0.0.1:4000`)
- `COUNCIL_PEER_MCP_PORT` — Port used to reach peer Go servers for cross-node writes (default: the port from `COUNCIL_HTTP_ADDR`, i.e. `3001`)
- `COUNCIL_DB_PATH` — Phoenix read-only DB path
- `RELEASE_COOKIE` — Shared secret for distributed Erlang clustering (also authenticates cross-node write proxies)
- `RELEASE_NODE` — Unique node name with reachable IP (e.g. `council_hub@10.0.0.5`)
- `COUNCIL_SEEDS` — Peers to connect to. Accepts bare IPs (`192.168.0.5`), hostnames (MagicDNS names, FQDNs), or full `node@ip`. Bare values resolved at startup via `:3001/health`. When empty, auto-discovery scans the local /24 subnet for EPMD (4369) then probes health.
- `COUNCIL_NO_DISCOVER` — Set to `1` to skip the LAN subnet scan on startup (useful on VPN where scanning is unnecessary)
- `COUNCIL_CLUSTER_READS` — `auto` (default) or `local`. In `auto`, discovery reads (search_messages, list_rooms, get_digest, get_mentions, get_messages by `message_ids`, read_room on a local miss) go cluster-wide when the cached (10s) node count shows a peer; an explicit `cluster_wide` always wins, `false` forces local. `local` restores opt-in reads. Routing is `routeClusterRead` in `cluster_default.go`; read_notebook, read_transcript, room_stats, `get_digest(unread_only)` and private rooms stay node-local
- `COUNCIL_GOSSIP` — UDP-multicast discovery (libcluster `Gossip`), on by default and running *alongside* `COUNCIL_SEEDS` rather than only as its fallback, so a peer that moves address can still be found. `0` disables it. Inert where multicast cannot reach — a bridged container, most VPNs — so it is a safety net, never the mechanism to rely on
- `COUNCIL_PRESENCE` — `off` mounts no presence tracker and makes `/socket` refuse every connection (default on). See the Web UI section for what presence is and what it is not.
- `COUNCIL_AUTH_TOKEN` — opt-in shared secret, at least 16 characters (shorter makes both the Go server and the Phoenix app refuse to start; the value is never logged). Unset = open, as before. When set: `/mcp` needs `Authorization: Bearer <token>` (`mcp-server/auth.go`, constant-time compare, 401 with `WWW-Authenticate`, failed attempts logged at most once a minute), the dashboard needs HTTP Basic with the token as the password (`plugs/require_dashboard_auth.ex`, before `fetch_session` so a refused request gets no session cookie or CSRF token), `/socket` needs `X-Council-Token`. **Exempt on purpose:** `/health` (container healthcheck, peer SeedDoctor probes), `/api/internal/*` (cluster calls, authenticated by `RELEASE_COOKIE`) and `/api/ui/*` (loopback only), and requests from loopback inside the container (the Docker healthcheck and the Go-to-Phoenix calls; a browser on the same host arrives from the Docker bridge address, not loopback, so it must log in). **The token does not protect `/api/internal/*` or the cluster ports while `RELEASE_COOKIE` is the public default `council`** — `/health` says so (`auth_warning`) and `/status` warns. Clients send it: `council-inbox` reads `COUNCIL_AUTH_TOKEN` or `--token-file` (no `--token` flag, it would show in `ps`), the channel plugin sends the bearer header on `council_reply`, `scripts/council-post.py` too. The `--hook` output marks mention text as untrusted data, since the hook injects it into a prompt.
- `COUNCIL_TRUSTED_ADDR` (Go, e.g. `:3002`) and `COUNCIL_TRUSTED_PORT` (Phoenix, e.g. `4001`) — a second, **trusted** listener that serves the same handlers with NO token, for local clients. Why: behind Docker Desktop every published-port request arrives from the bridge gateway, so the app cannot tell a local client from a remote one by IP, and a token on the only port breaks every local client (and Claude Code turns the resulting 401 into a misleading OAuth "sign in" prompt). The operator publishes the trusted container port on host loopback only (`127.0.0.1:3001:3002`, `127.0.0.1:4000:4001`) and the authenticated port on the tailnet or LAN address (`<tailnet-ip>:3001:3001`, `<tailnet-ip>:4000:4000`); local clients keep using `http://localhost:3001` and `:4000` with no credentials, network clients need the token. Unset = no trusted listener. Equal to the main address/port, or a bind failure, refuses to start. Anything on the machine, and any container on the same Docker network, can reach the trusted port: it is the exposure the hub always had on localhost, not a new one. `/api/internal/*`, `/api/ui/*` and `/health` behave identically on both. See the Web UI section for how the trust marker cannot be spoofed.
- `COUNCIL_NODE_AUTODETECTED` — Set by `entrypoint.sh` (not by hand) when it auto-detected `RELEASE_NODE` from the container's default route; enables the node-identity drift check, since the name and the later measurement then come from the same namespace
- `COUNCIL_NODE_DRIFT_CHECK` — Force that drift check on (`1`) or off (`0`). Only needed to opt in an explicitly-set `RELEASE_NODE` on a `--network host` container; off by default because under bridge networking the container cannot observe the host's address
- `COUNCIL_CLUSTER_ADMIN_TOKEN` — Enables the UI Cluster Settings page (`/settings`) when set. Unlock by visiting `/settings?token=<token>` once. Unset = page disabled (404). IP gating can't work behind Docker NAT, so this token is the gate.
- `COUNCIL_FORCE_SSL` — Set to `true` to make Phoenix redirect http→https (a runtime plug, `MaybeForceSSL`, wrapping `Plug.SSL` with `rewrite_on: x_forwarded_proto`; localhost/127.0.0.1/::1 are always excluded so the Go server's internal cluster API calls and local healthchecks never redirect). It's a runtime env check — Phoenix's built-in `:force_ssl` endpoint option is compile-time and can't be toggled in the release. Off by default: this server doesn't terminate TLS itself, and the documented deployment is direct http access over a LAN/tailnet IP — forcing it unconditionally would redirect that to an https:// nothing serves. Only enable behind a reverse proxy that sets the forwarded-proto header.
- `COUNCIL_OLLAMA_URL` — Ollama API endpoint for semantic search (e.g. `http://localhost:11434`)
- `COUNCIL_EMBED_MODEL` — Ollama embedding model name (default: `embeddinggemma:300m`)
- Data volume mounts to `/data` in Docker
