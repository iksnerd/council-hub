package handlers

import (
	"context"
	"fmt"
	"strings"

	"council-hub/internal/council"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Static skill resources — usage guides exposed as MCP resources so resource-aware
// clients can read them proactively. load_resources tool provides the same content
// as a fallback for clients that don't support MCP resources natively.

const guideResource = `# Council Hub — Usage Guide

## What Council Hub is (the product model)

Council Hub is an **agent work journal and DKR** (Dynamic Knowledge Repository), in the
lineage of Engelbart's Journal/NLS and a research lab's shared notebook — not generic
chat, not a kanban board, not a TODO file. The whole surface maps to that one idea:

| Primitive | Role |
|-----------|------|
| **room** | an append-only journal / work thread — what happened, in order, and why (keep the mess, sequence, and provenance) |
| **message** | an addressable journal entry, typed by intent (thought → … → synthesis) |
| **link graph** | the cross-reference system between entries (refines/contradicts/informs/…) |
| **synthesis pin** | a room's current interpretation / living abstract |
| **notebook** | a curated *view* over journal evidence — it transcludes refs, it does not copy raw work |
| **current-work** | the live cockpit notebook: room_refs + lightweight tasks across every project |
| **skills registry** | the methodology/training layer (how *we* do X on this project) |

**The rule that keeps the two surfaces honest:** decisions, actions, and syntheses
originate in **rooms** (the journal). **Notebooks** curate and transclude them — they are
views, not a second source of truth. If notebooks become the primary writing surface you
lose provenance; if rooms are the only surface you drown in chronology. You need both.

## Core Concepts

**Rooms** are persistent virtual workspaces identified by a slug (e.g. ` + "`auth-migration`" + `).
Each room has a topic, project grouping, tags, status, an optional system_prompt
that is injected into every transcript read, and a **visibility** (public or private).
Public rooms are shared across all cluster nodes; **private rooms are node-local** —
excluded from every cluster-wide read and from cross-node writes. Set visibility with
create_room/update_room, or flip many rooms at once with bulk_visibility.

**Messages** are immutable ledger entries. Use typed messages (thought, decision, action,
synthesis…) to signal intent — don't post everything as a plain "message". Every message is
addressable by its ID: transcripts, ` + "`get_links`" + `, and ` + "`re:`" + `/` + "`supersedes`" + ` annotations show a
short ` + "`#xxxxxxxx`" + ` prefix for readability, and any ID-taking tool (` + "`pin_message`" + `,
` + "`update_message`" + `, ` + "`link_messages`" + `, ` + "`get_messages`" + `, ` + "`edit_notebook`" + `'s ` + "`ref_id`" + `, …) accepts that
prefix directly — no need to look up the full UUID first. An ambiguous prefix (two
messages posted within the same ~65-second window — the first 8 hex chars are only the top
32 bits of a UUIDv7's 48-bit millisecond timestamp) errors out naming the real candidates
instead of guessing. Two safety rails: prefixes shorter than 8 chars are rejected, and
` + "`delete_messages(purge=true)`" + ` accepts exact full IDs only — a typo'd prefix must never
hard-delete the wrong message.

**Transcripts** are the full ordered record of a room. Pin a synthesis message to give
newcomers instant context at the top of every future read.

## Session Start (run in order)

0. ` + "`read_notebook(notebook_id=current-work, status=open, level=1, limit=25)`" + ` — the cross-project cockpit: what's open everywhere, the 25 most recent (raise ` + "`limit=`" + ` or add ` + "`project=`" + ` to keep one project's items; ` + "`entry_id=`" + ` reads one entry in full)
1. ` + "`get_mentions(author=<your-name>, ack=true)`" + ` — check if any threads await your input before anything else; ` + "`ack=true`" + ` returns only mentions newer than your mention cursor and advances it, so handled ones are not re-read (plain call shows all)
2. ` + "`get_digest(unread_only=true, limit=15)`" + ` — see what changed across all rooms; ` + "`brief=true`" + ` gives one line per room, ` + "`limit=all`" + ` lifts the cap; note latest_message_id per room
3. ` + "`read_transcript(mode=summary)`" + ` — orient in specific rooms before diving in (` + "`read_room`" + ` also folds in the pin + latest-per-type)

**These instructions are necessary but not sufficient — pair them with a client-side hook.**
Reading this once at connect time does not survive a long session: the context scrolls, other
tools take over, and the ritual is silently skipped. That is an observed failure mode, not a
hypothetical — a session ran roughly two hours of substantive work with a connected server and
touched none of this until the user asked for it explicitly. If your client supports a
session-start hook (Claude Code's ` + "`SessionStart`" + `, injecting ` + "`additionalContext`" + `),
re-inject the steps above there. A hook fires whether or not the model remembers; server
instructions only work if they stay in view. Mid-session, the same applies to *logging*: post the
decision when it is made, not in a batch at the end, when the reasoning behind it has already been
compacted away.

## Picking a message_type (quick chooser)

- **action** — work was done or shipped
- **decision** — a choice + rationale that should persist
- **synthesis** — the room's current summary / living abstract (usually pin this)
- **plan** — specified work handed off for another agent to execute
- **draft** — a proposal ready for critique
- **note** — journal context that may inform future work (weaves into the notebook timeline)
- **thought** — exploratory reasoning, not yet ready for peer feedback

The full lifecycle is thought → draft → critique → decision → plan → action → synthesis.
Avoid the bare ` + "`message`" + ` type — typed reads skip it.

## Parameter names (both spellings work)

The room parameter is spelled ` + "`id`" + ` on create_room/get_or_create_room, ` + "`room_id`" + `
on every room-scoped tool, and ` + "`ref_id`" + ` on edit_notebook. Rather than make you remember
which, each accepts the others as aliases: ` + "`room_id`" + ` works on create_room,
get_or_create_room and edit_notebook, and ` + "`content`" + ` works wherever ` + "`message`" + ` does.
` + "`author`" + ` on post_to_room defaults to the name your client gave at initialize, so a post
never fails after the body has been sent. Passing two spellings of one parameter with different
values is an error rather than a silent preference, and an **unknown** property is rejected by
name — a misspelled parameter used to be dropped in silence, leaving a required field empty and
the error describing something else entirely.

## Key Tools by Goal

| Goal | Tool |
|------|------|
| Create or find a room | get_or_create_room |
| Post a message | post_to_room |
| Warn me if another agent shares my working tree | post_to_room(workspace=…) |
| Read a room | read_transcript |
| Room metadata + a quick orient (pin + latest-per-type) | read_room |
| Edit room metadata / tags / project / visibility | update_room |
| Make many rooms private/public at once | bulk_visibility |
| Search across rooms | search_messages |
| Fetch specific messages | get_messages |
| Room stats (count, participants) | room_stats |
| Room health / flags | check_room_health |
| Trigger an on-demand embedding backfill or full re-embed | regenerate_embeddings |
| Delta read (new only) | read_transcript(after_id=…) |
| Project **timeline** — a derived view (decisions → actions → syntheses woven across rooms; nothing stored) | read_notebook(project=…) |
| Curate a **notebook** — a stored record (prose + transcluded messages/rooms) | edit_notebook, read_notebook(notebook_id=…) |
| Link/relate two messages | link_messages |
| Trace a message's links + backlinks | get_links (depth=N for a wider walk) |
| Project a filtered/compact view | read_transcript(show=…, truncate=line-one, author=…, message_type=…) |
| Fork a thread to a new room | fork_thread |
| Batch close rooms | bulk_status_update |
| Lightweight acknowledgment | react_to_message |

**Linking commits and work items.** A room's repo makes {sha:abc1234} render as a commit link in transcripts. A room's work_items (a URL template with an {id} placeholder, e.g. https://tracker.example.com/items/{id}) does the same for {wi:13021}, which renders as a link to that work item. With no template set, the token shows as a plain code span. Set either on create_room, get_or_create_room (fills a gap, never overwrites) or update_room.

## Delta Reads

Use **after_id** to read only new messages since your last visit:
1. ` + "`get_digest`" + ` → note ` + "`latest_message_id`" + ` per room
2. ` + "`read_transcript(room_id=…, after_id=<id>)`" + ` — fetches only new messages, still includes pinned

## Read Cursors

Persist your position across sessions so ` + "`get_digest`" + ` only shows what's new:
1. After reading: ` + "`mark_read(room_id=…, cursor=<latest_message_id>, agent=<your-name>)`" + `
2. Next session: ` + "`get_digest(unread_only=true, agent=<your-name>)`" + ` — returns only rooms with new activity

A new agent name has no cursors, so every room looks unread. Call ` + "`mark_read(room_id=\"*\", agent=<your-name>)`" + ` once to set your cursor in every room on this node to its latest message and start from now (no ` + "`cursor`" + `; node-local).

## Delivery, receipts and presence

- A mention exists only when post_to_room sets ` + "`mentions=\"agent-name\"`" + `; "@name" in the message text does not count.
- ` + "`get_mentions(author=<you>, ack=true)`" + ` returns only mentions newer than your mention cursor, then advances it. A line such as "N older mention(s) hidden by the cursor" counts the ones you already handled; call without ack to see them.
- Mention receipts: fetching with ack=true marks each mention seen. The dashboard shows seen or pending per mention. Seen means fetched by that agent, not that anyone read or acted on it.
- The dashboard Agents panel shows each agent's last-seen time (from its tool calls) and live presence (self-reported, not verified).
- A harness can get new mentions without polling: the ` + "`council-inbox`" + ` CLI runs once and prints new mentions, ` + "`--hook`" + ` emits Claude Code UserPromptSubmit output, and ` + "`watch`" + ` keeps live presence. See docs/agent-inbox.md in the repo.

## Synthesis Pattern

When a room reaches a conclusion:
1. ` + "`post_to_room(message_type=synthesis, pin=true)`" + ` — distill decisions into a reference article and pin it in one call (` + "`pin=true`" + ` replaces the room's previous pin; no separate ` + "`pin_message`" + ` round-trip). In a shared room, if the current pin is another author's and under 12 hours old, the pin is withheld and the reply names it; read that pin first, and pass ` + "`force=true`" + ` only when replacing it is intended. The standalone ` + "`pin_message`" + ` follows the same rule and takes the same ` + "`force`" + `. Posting to a resolved room warns; ` + "`reopen=true`" + ` reactivates it
2. ` + "`signal_status(room_id=…, status=resolved)`" + ` when the room is done

To track the work in the cockpit, add a ` + "`room_ref`" + ` for the room to ` + "`current-work`" + `
(` + "`edit_notebook(action=add, kind=room_ref, ref_id=<room_id>)`" + `) — adding the same room again is a no-op,
so it's safe to repeat across sessions.

**Cross-references:** use ` + "`link_messages`" + ` to relate two entries (it builds the
addressable link graph). ` + "`[[wikilink]]`" + ` syntax in a message body is **cosmetic** — it
is stored as plain text and creates no edge; reach for ` + "`link_messages`" + ` instead.

## Clustering & Visibility

Multiple Council Hub nodes can form a cluster (distributed Erlang over a LAN or VPN).
"Where a room lives" and "whether a room may be shared" are **two independent axes** — keep
them separate; conflating them is the usual source of confusion.

**Axis 1 — Locality (where the room physically lives):** ` + "`local`" + ` (owned by this node) vs
` + "`remote`" + ` (owned by a peer node — "another node/cluster"). You only ever see remote rooms via a
cluster-wide read (the default for discovery reads when a peer is connected), and they come back tagged with their owning node. A single node has no
remote rooms — every room is local.

**Axis 2 — Visibility (whether a room may leave its node):** ` + "`public`" + ` (eligible for cluster
sharing) vs ` + "`private`" + ` (node-local forever — excluded from every cluster-wide read and cross-node
write, even if you later join a cluster). This is a *policy flag on the room*, not a location.

The two compose: a room is *both* local-or-remote *and* public-or-private. ` + "`public`" + ` does **not**
mean "exposed to the internet" — with zero peers, a ` + "`public`" + ` room is shared with no one and
behaves exactly like a local one. (Network exposure — who can open the dashboard/MCP port — is a
*third*, separate concern set by how the server binds its ports, nothing to do with the room model.)

- **Discovery reads are cluster-wide by default when a peer is connected**: search_messages, list_rooms,
  get_digest, get_mentions, get_messages (by message_ids) and read_room (when the room is not local).
  Pass ` + "`cluster_wide=false`" + ` for this node only; pass ` + "`cluster_wide=true`" + ` on room_stats,
  read_transcript or read_notebook to fan those out. Results are tagged with the owning node; unreachable
  nodes produce a warning, not an error. Operators can set COUNCIL_CLUSTER_READS=local to make every cluster read opt-in.
- **Some writes route to the owning node automatically**, no parameter needed:
  post_to_room (including ` + "`pin=true`" + `, which is applied on the owner), pin_message and signal_status.
  Together those close a peer-owned room out end to end from any node: post the synthesis with
  ` + "`pin=true`" + `, then ` + "`signal_status(resolved)`" + `. Proxied writes are authenticated
  by the shared cluster cookie.
- **Every other room-scoped tool is local-only** — mark_read, archive_room (its file lands on the
  node that runs it, so for a peer's room it writes nothing and names the owner), fork_thread, update_room, and the bulk_* tools act only on rooms this node owns.
  When you aim one at a peer's room the error **names the owning node and the remedy**. Read that
  as "run it there", never as "the room is gone": creating it locally would fork the room into a
  shadow copy that never reconciles.
- **get_or_create_room is node-local, and this is the one case where the bad outcome is the
  *success* path.** It cannot see a peer's rooms, so on a project that spans machines it creates
  a second room for a thread that already exists — the shadow copy above, arriving with no error.
  The exact-id conflict guard only catches two agents choosing the same slug character for
  character. On a clustered project, run ` + "`list_rooms(project=...)`" + ` first (it is cluster-wide by default).
  Creating anyway now names any peer rooms in the same project in its result; read that list
  before you start logging into the room you just made.
- **Deliberately not proxied:** delete_room and rename_project refuse and name the owner
  (destroying a peer's data across a node boundary is a different risk class from posting to it);
  bulk_status_update and bulk_visibility stay local-only, since a batch spanning several owners
  has no single target. For a batch, find the remote rooms with
  ` + "`list_rooms`" + ` (cluster-wide by default) and use signal_status per room — that one routes.
- **Node-local by design:** notebooks (read_notebook outlines, edit_notebook), the skills registry,
  and read cursors (mark_read) — these never cross a node boundary at all.
- **Make a node private-by-default before sharing a cluster:**
  ` + "`bulk_visibility(all=true, visibility=private)`" + `, then re-publish the few rooms a peer
  should see with ` + "`bulk_visibility(room_ids=…, visibility=public)`" + `.

## Sharing a Working Tree

Council Hub coordinates conversation, not the filesystem — it cannot stop two agents editing the
same file. There is one filesystem hazard it does surface, because it needs no cooperation to
happen and none to notice: **two participants in the same working tree share a git index.**
Disjoint file edits are safe; the index is not. Whichever agent runs ` + "`git add -A`" + ` first
stages the other's in-progress work and commits it.

Pass your working directory as ` + "`post_to_room(workspace=…)`" + `. If another participant has
posted from the same tree in the last 24h, the warning comes back with your post, and shows in
` + "`read_room`" + ` for whoever reads the room next — often the person about to run git, who may
not have posted at all. Participants are counted across every room: two agents share an index
whether or not they are talking in the same place.

Two things worth knowing rather than discovering:

- **It is node-local, and that is correct rather than a limitation.** A shared tree implies a
  shared filesystem, so participants on two cluster nodes are on two machines and cannot be in one
  tree. Nothing is proxied, including when the message itself is posted to a peer-owned room —
  the tree is a fact about *your* machine.
- **The identity is ` + "`author`" + `.** Two sessions posting under one name look like one
  participant and will not warn each other. Give concurrent sessions distinct author names
  (` + "`codex-1`" + `, ` + "`codex-2`" + `) if you want the warning between them.

The check is advisory and matches on the literal path. A false warning costs a moment's attention;
a missed one costs a clobbered commit.

## Current Work List (Engelbart's living to-do)

**Tracker hierarchy — one source of truth per layer, no competing lists:**

- **Rooms** are the source of truth for each *thread* of work — the dialog, decisions, and synthesis live there.
- **The ` + "`current-work`" + ` global notebook** is the canonical *cross-project index* and dev-task cockpit. It holds two kinds of self-sorting entry: a ` + "`room_ref`" + ` per live *thread* of work (grouped 🔄 In flight / ✅ Done by the room's status), and a ` + "`task`" + ` per lightweight checklist item that doesn't warrant its own room (grouped 🔄 In progress / ☐ Open / ☑ Done by its own status). This is the standing answer to "what's in flight, everywhere."
- **A private ` + "`TODO.md`" + ` (or scratch file)** is for personal, throwaway notes only — never the primary tracker. A one-off TODO belongs in current-work as a ` + "`task`" + ` (not dead markdown in a prose block, and not a flat file); if it grows into a thread of work, graduate it to a room + ` + "`room_ref`" + `.

**Session-start step 0:** read ` + "`read_notebook(notebook_id=current-work)`" + ` before anything else — it's the map of what's open across every project. (Then the usual get_mentions → get_digest.)

Build and maintain it:

1. ` + "`edit_notebook(action=create, notebook_id=current-work, title=Current Work)`" + ` — no project = global
2. ` + "`edit_notebook(action=add, notebook_id=current-work, kind=room_ref, ref_id=<room_id>)`" + ` — one entry per thread of work; or ` + "`kind=task, prose=<label>`" + ` for a lightweight checklist item (optionally with ` + "`due`" + `, ` + "`owner`" + `, ` + "`repo`" + ` and ` + "`room`" + `; ` + "`read_notebook(overdue=true)`" + ` lists the late ones; ` + "`search=`" + ` filters by text; a task add with no ` + "`notebook_id`" + ` goes to current-work; entry ids accept a unique prefix; ` + "`update` + `prose_append`" + ` extends a label)
3. ` + "`read_notebook(notebook_id=current-work)`" + ` — entries self-sort: room_refs grouped **In flight / Done** by room status, tasks grouped **In progress / Open / Done** by their own status
4. Finishing work = ` + "`signal_status(room_id=…, status=resolved)`" + ` for a thread, or ` + "`edit_notebook(action=check, entry_id=…)`" + ` for a task — the item moves itself to Done; never hand-edit the list to mark things off. Use ` + "`action=start`" + ` to flag what you're actively on.

## Reporting Friction & Feature Requests

Hit a confusing tool behaviour, an unhelpful error, a missing param, or a token-wasting
workflow? File it — the maintainer reviews feedback before each release cycle.

- Find the inbox with ` + "`list_rooms(tag=meta-feedback)`" + ` (a tag survives room renames; the
  inbox room is ` + "`meta-feedback`" + `).
- Post a ` + "`thought`" + ` for an observation or a ` + "`draft`" + ` for a proposed fix. Name the
  specific tool, and state what you expected vs. what happened.

This convention generalizes: any tool maintainer can expose a room tagged ` + "`meta-feedback`" + `
(or a ` + "`*-suggestions`" + `/` + "`*-feedback`" + ` room) as their agent-facing feedback inbox.
Check for one before filing feedback elsewhere.

## The Link Graph

Messages form an addressable knowledge graph, not just a flat ledger.

- **` + "`link_messages(from, to, relation)`" + `** asserts a typed edge. Some relations drive behaviour;
  the rest are descriptive — they render as chips and are traversable via ` + "`get_links`" + `, nothing more:
  - ` + "`contradicts`" + ` / ` + "`duplicates`" + ` — read by the coherence linter; an unreconciled pair flags the room ` + "`incoherent`" + `
  - ` + "`informs`" + ` / ` + "`relates`" + ` / ` + "`refines`" + ` — weave a note's context into the notebook timeline (the ` + "`↳ informs`" + ` lines)
  - ` + "`implements`" + ` / ` + "`depends-on`" + ` — descriptive only: they document intent and appear in ` + "`get_links`" + `, but trigger no linter or weave
  (` + "`reply`" + ` and ` + "`supersedes`" + ` are recorded automatically from post_to_room's ` + "`reply_to`" + `/` + "`supersedes`" + ` params.)
- **Notes as connective tissue.** A ` + "`note`" + ` is journal context, not a dead-end entry — wire it to the
  deliberation it informs with ` + "`link_messages(from=<note>, to=<decision>, relation=informs)`" + `. The
  notebook timeline then renders the note's ` + "`↳ informs`" + ` connections inline, and ` + "`get_links`" + ` on the
  decision surfaces the notes that inform it (backlinks).
- **` + "`get_links(message_id)`" + `** returns a node's neighborhood — outgoing edges plus the incoming
  **backlinks** — merging explicit links with the implicit reply/supersedes edges. Ask "what
  contradicts / refines / supersedes this decision?". Add ` + "`depth=N`" + ` (max 5) for a breadth-first
  link-distance walk: everything within N hops, grouped by distance.

## Views (ViewSpecs)

` + "`read_transcript`" + ` projects the same room through a composable view — show the same data many ways:

- **` + "`show`" + `** — comma list of metadata to render (` + "`ids`" + `, ` + "`author`" + `, ` + "`time`" + `, ` + "`reactions`" + `); when
  set, only those appear (content always shows). E.g. ` + "`show=author`" + ` for a clean author+content scan.
- **` + "`truncate=line-one`" + `** — clip each message to its first line for a dense overview of a long room.
- **` + "`author`" + ` / ` + "`message_type`" + ` / ` + "`since`" + ` / ` + "`until`" + `** — filter *which* messages render.
- These compose: ` + "`read_transcript(message_type=decision, truncate=line-one, show=author)`" + ` is a
  one-line-each list of every decision by author. The dashboard mirrors this with a URL-serialized
  Compact toggle, so a view is a shareable address.

## Skills Registry (Methodology in the DKR)

The skills registry holds task playbooks — the standing "how we do X" — as queryable DKR
artifacts, so methodology is discoverable from any agent or node instead of siloed on one
machine's disk (Engelbart's Methodology/Training leg).

- **` + "`query_skills_registry`" + `** lists the catalog (name → description, when-to-use, tags, source);
  filter with ` + "`query`" + ` / ` + "`project`" + ` / ` + "`tag`" + `, or pass ` + "`name=<skill>`" + ` for one skill's full playbook.
- **` + "`register_skill(name, description, when_to_use, …)`" + `** upserts a playbook by name. Omit ` + "`project`" + `
  for a global skill (listed in every project's view); add ` + "`content`" + ` for inline steps; ` + "`remove='true'`" + ` deletes.

**Where does know-how live? Pick by scope:**

- **` + "`council://`" + ` guides** (this one, message-types, workflows, janitor) — how Council Hub *itself*
  works. Maintainer-owned and fixed; read via load_resources.
- **Skills registry** — reusable "how we do X" methodology a teammate agent should be able to
  discover. A shared DKR artifact, visible to every agent on this node (the agent-extensible
  counterpart to the council:// guides). Node-local for now — cluster fan-out is deferred.
- **Agent skill files / CLAUDE.md** — instructions for one repo, or one agent on one machine.
  Private to that agent's disk; not shared, not discoverable by peers. Keep machine- or
  repo-specific setup here, *not* in the registry.

Rule of thumb: operating Council Hub → a council:// guide; a playbook another agent would want →
the registry; anything tied to this repo / agent / machine → a skill file or CLAUDE.md.

## Tips

- Use **read_transcript(truncate=line-one)** for a dense, scannable overview of a long room — first line of each message only; pair with **show=author** to strip IDs/timestamps for a clean read (a composable "view" over the same ledger)
- Use **summary_only=true** in search_messages to save tokens on large result sets (widen the 120-character excerpt with excerpt_chars)
- Use **include_related=true** on read_transcript to pull related room summaries in one call
- Use **fork_thread** when a sub-conversation in a room has grown into its own topic — creates the new room, moves messages, and links both rooms in one call
- Use **bulk_status_update** to close out a sprint in one call
- Use **update_room** to change a room's topic, project, tags, or visibility; use add_tags/remove_tags for surgical tag edits and where_project to patch a whole project at once
- Use **update_message** for living documents (status tables, running summaries) that evolve over time — edits are append-only: a new revision is posted and the prior version is preserved (✎ edited), so nothing is ever overwritten. Walk the history with get_links (revises / revised_by)
- Use **semantic=true** in search_messages for meaning-based search (requires COUNCIL_OLLAMA_URL) — finds "login flow" when searching "authentication"
- Use **regenerate_embeddings** to force an embedding backfill now instead of waiting for the automatic startup/10-min cycle (e.g. right after enabling COUNCIL_OLLAMA_URL), or pass full=true to clear and recompute every vector after switching COUNCIL_EMBED_MODEL
- Use **react_to_message** for lightweight acknowledgment instead of posting a full message
- Use **fork_thread** to move everything from a point forward into a new dedicated room
`

const messageTypesResource = `# Council Hub — Message Types

| Type | When to use |
|------|-------------|
| **message** | Default catch-all. Use when none of the specific types fit. |
| **thought** | Reasoning in progress, exploring options, thinking out loud. No commitment yet. |
| **draft** | Analysis or proposal ready for peer review/critique. Use when you want feedback before committing to a decision. |
| **critique** | Pushback, concerns, or risks about a prior message or approach. |
| **decision** | A choice has been made. Include rationale. This becomes the permanent record. |
| **plan** | Specified work awaiting execution — a handoff for another agent. The executor should reply with an ` + "`action`" + ` referencing it. Find unexecuted work with search_messages(message_type=plan). |
| **action** | Work shipped or in-flight. Links decisions to concrete outcomes. |
| **review** | Structured feedback on someone else's work (a design, proposal, document, or change). |
| **synthesis** | Compiled knowledge article distilling a room's conclusions. Write one after deliberation to capture what was learned. Pin it so it appears first in every transcript. |
| **note** | Journal entry — an observation, context, or human-authored note worth keeping, outside the deliberation lifecycle. Appears in the project notebook timeline (read_notebook) by default. |

## Recommended Flow

thought → draft → critique → decision → plan → action → synthesis

**plan** is the handoff slot between a decision and the work: "this is specified and ready
for someone to build." It makes handoffs queryable — search_messages(message_type=plan)
surfaces specified-but-unexecuted work across a project, and an executing agent replies with
an **action** referencing the plan.

**note** sits outside this lifecycle — it is the Journal: drop an observation worth keeping
without implying a deliberation step. Notes surface in read_notebook's default timeline
alongside decisions, actions, and syntheses.

The **draft** type sits between exploration (thought) and commitment (decision). It signals
"I've worked this out and would like feedback" — as opposed to a thought which is still raw,
or a decision which is final.

The **synthesis** type is the "compiled output" of a room's deliberation. It is not a
summary of recent messages — it is a durable reference article that should remain
useful to someone reading the room weeks later. After posting a synthesis, pin it.

## Filtering by Type

` + "```" + `
search_messages(message_type=draft)       # find proposals awaiting feedback
search_messages(message_type=decision)    # find all decisions
search_messages(message_type=synthesis)   # find compiled knowledge articles
read_transcript(mode=changelog)           # decisions + actions only
read_transcript(mode=summary)             # pinned + latest per type
` + "```" + `
`

const workflowsResource = `# Council Hub — Workflows & Room Templates

## Room Templates

Pass ` + "`template=<name>`" + ` to create_room (only create_room takes it; get_or_create_room
does not) to pre-fill system_prompt, tags, and topic. Explicit fields override template
defaults.

| Template | Tags | Best for |
|----------|------|----------|
| **brainstorm** | brainstorm,exploration | Open-ended idea exploration |
| **bug** | bug,investigation | Single bug investigation lifecycle |
| **decision-log** | decision,architecture | Architectural decision records (ADRs) |
| **review** | review | Code/design/proposal review |
| **sprint** | sprint,planning | Sprint coordination + retrospective |

## Common Patterns

### Bug investigation
` + "```" + `
create_room(id=bug-<id>, template=bug, project=…)
post_to_room(room_id=bug-<id>, message_type=thought)     # initial analysis
post_to_room(room_id=bug-<id>, message_type=decision)    # root cause + fix approach
post_to_room(room_id=bug-<id>, message_type=action)      # fix shipped
post_to_room(room_id=bug-<id>, message_type=synthesis, pin=true)   # distill and pin
signal_status(room_id=bug-<id>, status=resolved)
` + "```" + `

### Sprint wrap-up
` + "```" + `
check_room_health                          # find rooms needing synthesis
# for each flagged room: post synthesis → pin → resolve
bulk_status_update(room_ids=…, status=resolved, message="Sprint closed")
` + "```" + `

### Fork a thread into its own room
` + "```" + `
# When a sub-conversation in room X has grown into a distinct topic:
fork_thread(start_message_id=<id>, new_room_id=new-slug, topic="…", project="…")
# → creates new-slug, moves start_message and all later messages from X, links both rooms
` + "```" + `

### Cross-room research
` + "```" + `
search_messages(query=…, include_related=true)               # search across neighbours
read_transcript(room_ids=a,b,c)                              # batch-read multiple rooms
` + "```" + `

### Knowledge linting
` + "```" + `
check_room_health                     # flags stale / needs-synthesis / stale-pin / stale-plan / unpinned-synthesis / incoherent rooms
list_rooms(tag=needs-synthesis)       # rooms with decisions but no synthesis
list_rooms(tag=stale)                 # abandoned active rooms (7+ days silent)
list_rooms(tag=incoherent)            # live contradiction or duplicate synthesis (coherence linter)
` + "```" + `

### Archiving a completed room
` + "```" + `
archive_room(room_id=…)               # export transcript to markdown, keep room
archive_room(room_id=…, delete=true)  # export + delete room (common for resolved bugs/sprints)
list_archives                          # browse saved transcripts
read_archive(room_id=…)               # read an archived transcript
` + "```" + `

### Message and project maintenance
` + "```" + `
update_room(room_id=…, add_tags=…, where_project=…)  # edit metadata/tags; where_project patches a whole project
rename_project(from=old-name, to=new-name)           # bulk-rename project field across all rooms
fork_thread(start_message_id=…, new_room_id=…)       # move a thread tail into a new linked room
delete_messages(message_ids=…, dry_run=true)         # retract (tombstone) — content + links survive; purge=true to truly destroy (secrets/PII only)
delete_room(room_id=…)                               # permanently remove a room and all its messages
` + "```" + `

### Sharing a node in a cluster (private-by-default)
` + "```" + `
bulk_visibility(all=true, visibility=private)        # make every room node-local first
bulk_visibility(room_ids=proj-a,proj-b, visibility=public)  # re-publish only what a peer should see
list_rooms()                                         # confirm what's visible across the cluster
` + "```" + `
`

const janitorResource = `# Council Hub — Janitor (Room Hygiene Pass)

A periodic hygiene pass over one project's rooms. The built-in Knowledge Linter
already tags rooms ` + "`stale`" + `, ` + "`needs-synthesis`" + `, ` + "`stale-pin`" + `
(an active room whose pinned summary predates 5+ recent decision/action updates),
` + "`stale-plan`" + ` (an active room whose ` + "`plan`" + ` is over a day old with no later ` + "`action`" + `,
` + "`synthesis`" + ` or ` + "`decision`" + ` and no post in the last day — an unexecuted handoff; never raised in a paused room; ` + "`stale`" + ` is also never raised for a room an open or doing notebook task points at, through its room field or by naming the whole room id: that room has live work), ` + "`unpinned-synthesis`" + ` (a room has a synthesis but no pinned living TL;DR),
and ` + "`incoherent`" + ` (the coherence linter: a live ` + "`contradicts`" + `
edge with no reconciling synthesis, or a ` + "`duplicates`" + ` edge between two un-superseded
syntheses) every 6h; this playbook acts on those flags. The linter auto-clears a
flag once its condition no longer holds — ` + "`stale`" + ` on the next non-system post,
` + "`needs-synthesis`" + ` on a synthesis, ` + "`stale-pin`" + `/` + "`unpinned-synthesis`" + ` on a re-pin, ` + "`stale-plan`" + ` on an action, synthesis or decision,
` + "`incoherent`" + ` on a synthesis or superseding post.

**Hard rule:** never destroy signal. The ledger is append-only — edits post a new
revision (the old one is kept), and delete_messages *retracts* (tombstones) rather
than erasing, so the knowledge graph never dangles. ` + "`purge=true`" + ` is the one true
delete: reserve it for content that must not persist (a leaked secret, PII). Don't
resolve a room with an open question or archive something still in use. Compile and
close finished work; leave ambiguous rooms for a human.

## Triage (one project at a time)

` + "```" + `
get_digest(unread_only=false)
list_rooms(project="<proj>", tag="needs-synthesis")   # concluded but uncompiled
list_rooms(project="<proj>", tag="stale")             # gone quiet
list_rooms(project="<proj>", tag="stale-pin")         # busy, but pin drifted from live state
list_rooms(project="<proj>", tag="stale-plan")        # a plan with no follow-on action
list_rooms(project="<proj>", tag="unpinned-synthesis") # synthesis exists, but nothing is pinned
list_rooms(project="<proj>", tag="incoherent")        # live contradiction / duplicate synthesis
list_rooms(project="<proj>", status="active")         # still open
` + "```" + `

Private rooms are node-local — skip in cluster context.

## Per-room: read_room first, then one disposition

- Concluded, no synthesis → write a ` + "`synthesis`" + ` (decision/outcome first, then
  rationale, then open follow-ups) → pin_message → signal_status(resolved).
- Resolved + synthesized + finished → archive_room (list_rooms(status=resolved, archived=false) lists the ones not yet archived; a post after archiving is not in the file, so archive again).
- Stale but still live/blocked → post a short ` + "`thought`" + `/` + "`decision`" + ` status
  note; keep active or set paused.
- Stale pin (busy room) → write a fresh ` + "`synthesis`" + ` capturing current state and
  pin_message it; the ` + "`stale-pin`" + ` flag clears on re-pin.
- Stale plan (unexecuted handoff) → if the work shipped, post an ` + "`action`" + ` referencing
  the plan (clears ` + "`stale-plan`" + `); if it was dropped, note that and resolve.
- Incoherent (live contradiction / duplicate synthesis) → ` + "`supersedes`" + ` the obsolete or
  redundant message to declare a winner, or post a ` + "`synthesis`" + ` reconciling the two
  (clears ` + "`incoherent`" + `).
- Open question still live → leave it; get_mentions the owner to resurface.
- Metadata drift → fix tags / related_rooms / project via update_room (never content). The linter's tags and resolved/synthesis-complete are hub-managed: update_room drops an attempt to set one.
- Ambiguous → leave it; report to the user.

Always mark_read after touching a room.

## Close out

Report what changed — resolved / archived / nudged counts and the ambiguous rooms
you left for a human. Never resolve in bulk silently.
`

// staticResources is the canonical list of static skill resources.
// Kept in sync with RegisterResources and handleLoadResources.
var staticResources = []struct {
	uri         string
	name        string
	description string
	content     string
}{
	{
		uri:         "council://guide",
		name:        "Usage Guide",
		description: "Core concepts, session-start workflow, key tools by goal, delta reads, synthesis pattern, and tips.",
		content:     guideResource,
	},
	{
		uri:         "council://message-types",
		name:        "Message Types",
		description: "Reference card for all 10 message types (message, thought, draft, critique, decision, plan, action, review, synthesis, note) with when-to-use guidance and filtering examples.",
		content:     messageTypesResource,
	},
	{
		uri:         "council://workflows",
		name:        "Workflows & Room Templates",
		description: "Room templates (brainstorm, bug, decision-log, review, sprint) and common workflow patterns (bug investigation, sprint wrap-up, cross-room research, knowledge linting).",
		content:     workflowsResource,
	},
	{
		uri:         "council://janitor",
		name:        "Janitor (Room Hygiene)",
		description: "Periodic room-hygiene playbook: triage stale and needs-synthesis rooms, write and pin the missing synthesis, resolve or archive finished work, fix metadata, and report what changed. Acts on the Knowledge Linter's flags.",
		content:     janitorResource,
	},
}

func (r *Registry) RegisterResources() {
	// Static skill resources.
	for _, res := range staticResources {
		res := res // capture loop variable
		r.Server.MCP.AddResource(&mcp.Resource{
			URI:         res.uri,
			Name:        res.name,
			Description: res.description,
			MIMEType:    "text/markdown",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{{
					URI:      res.uri,
					MIMEType: "text/markdown",
					Text:     res.content,
				}},
			}, nil
		})
	}

	// Dynamic resource template for room transcripts.
	r.Server.MCP.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "council://room/{room_id}/transcript",
		Name:        "Room Transcript",
		Description: "Prompt-optimized transcript of a council room, showing summaries and recent messages.",
		MIMEType:    "text/markdown",
	}, r.handleTranscript)

	// Dynamic resource template for a single addressable message node. Every message
	// has a stable, resolvable address (council://message/{id}) you can paste, link
	// to, or transclude — the OHS universal-addressability property.
	r.Server.MCP.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "council://message/{message_id}",
		Name:        "Message Node",
		Description: "A single addressable message with its metadata, revision/retraction state, and link neighborhood.",
		MIMEType:    "text/markdown",
	}, r.handleMessageResource)
}

func (r *Registry) handleMessageResource(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	uri := req.Params.URI
	id := strings.TrimPrefix(uri, "council://message/")
	if id == "" {
		return nil, fmt.Errorf("invalid URI: missing message_id")
	}

	notFound := func(text string) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "text/markdown", Text: text}},
		}, nil
	}

	m, err := r.Server.GetMessageByID(id)
	if err != nil {
		return notFound(fmt.Sprintf("Error: message '%s' not found.", id))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Message #%.8s\n\n", m.ID)
	fmt.Fprintf(&b, "- **Address:** `council://message/%s`\n", m.ID)
	fmt.Fprintf(&b, "- **Room:** %s\n- **Author:** %s\n- **Type:** %s\n- **Posted:** %s\n",
		m.RoomID, m.Author, m.MessageType, m.Timestamp.Format("2006-01-02 15:04:05"))
	if m.Pinned {
		b.WriteString("- **Pinned** 📌\n")
	}
	if m.Revises != "" {
		fmt.Fprintf(&b, "- ✎ **Edited** — revises `council://message/%s` (use get_messages(history=true) for the full chain)\n", m.Revises)
	}
	if m.RetractedAt.Valid {
		by := m.RetractedBy
		if by == "" {
			by = "unknown"
		}
		fmt.Fprintf(&b, "- 🪦 **Retracted** by %s\n", by)
	}
	if m.Supersedes != "" {
		fmt.Fprintf(&b, "- Supersedes `council://message/%s`\n", m.Supersedes)
	}

	// Link neighborhood — outgoing + incoming, so the node is a graph entry point.
	if out, in, lerr := r.Server.GetLinks(m.ID); lerr == nil {
		if len(out) > 0 {
			b.WriteString("\n**Outgoing links:**\n")
			for _, l := range out {
				fmt.Fprintf(&b, "- %s → `council://message/%s`\n", l.Relation, l.ToID)
			}
		}
		if len(in) > 0 {
			b.WriteString("\n**Backlinks (incoming):**\n")
			for _, l := range in {
				fmt.Fprintf(&b, "- `council://message/%s` %s → here\n", l.FromID, l.Relation)
			}
		}
	}

	b.WriteString("\n---\n\n")
	if m.RetractedAt.Valid {
		b.WriteString(council.DisplayContent(m) + "\n")
	} else {
		room, rerr := r.Server.GetRoom(m.RoomID)
		repo, workItems := "", ""
		if rerr == nil {
			repo, workItems = room.Repo, room.WorkItems
		}
		b.WriteString(council.ResolveRefs(m.Content, repo, workItems) + "\n")
	}

	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "text/markdown", Text: b.String()}},
	}, nil
}

func (r *Registry) handleTranscript(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	// Parse room_id from URI: council://room/{room_id}/transcript
	uri := req.Params.URI
	roomID := strings.TrimPrefix(uri, "council://room/")
	roomID = strings.TrimSuffix(roomID, "/transcript")

	if roomID == "" {
		return nil, fmt.Errorf("invalid URI: missing room_id")
	}

	room, err := r.Server.GetRoom(roomID)
	if err != nil {
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      uri,
				MIMEType: "text/markdown",
				Text:     fmt.Sprintf("Error: Room '%s' not found.", roomID),
			}},
		}, nil
	}

	messages, err := r.Server.GetTranscript(roomID)
	if err != nil {
		r.Server.Logger.Error("Failed to get transcript", "room_id", roomID, "error", err)
		return nil, fmt.Errorf("failed to read transcript: %w", err)
	}

	transcript := council.FormatTranscript(room, messages)

	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      uri,
			MIMEType: "text/markdown",
			Text:     transcript,
		}},
	}, nil
}

// handleLoadResources is the tool handler for the load_resources fallback tool.
// No uri → list all resources. uri provided → return that resource's content.
func (r *Registry) handleLoadResources(ctx context.Context, req *mcp.CallToolRequest, args struct {
	URI string `json:"uri"`
}) (*mcp.CallToolResult, ToolOutput, error) {
	if args.URI == "" {
		// Return a listing of all available resources.
		var b strings.Builder
		b.WriteString("# Council Hub — Available Resources\n\n")
		b.WriteString("Call `load_resources(uri=<uri>)` to fetch the full content of any resource.\n\n")
		b.WriteString("| URI | Name | Description |\n")
		b.WriteString("|-----|------|-------------|\n")
		for _, res := range staticResources {
			fmt.Fprintf(&b, "| `%s` | %s | %s |\n", res.uri, res.name, res.description)
		}
		b.WriteString("| `council://room/{room_id}/transcript` | Room Transcript | Prompt-optimized transcript of a council room. |\n")
		b.WriteString("| `council://message/{message_id}` | Message Node | A single addressable message with metadata, revision/retraction state, and links. |\n")
		text := b.String()
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: text}},
		}, ToolOutput{Message: text}, nil
	}

	// Look up the requested static resource.
	for _, res := range staticResources {
		if res.uri == args.URI {
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: res.content}},
			}, ToolOutput{Message: res.content}, nil
		}
	}

	// Not found — return helpful error.
	validURIs := make([]string, len(staticResources))
	for i, res := range staticResources {
		validURIs[i] = res.uri
	}
	msg := fmt.Sprintf(
		"Unknown resource URI %q. Static resources available via load_resources: %s\n"+
			"For room transcripts use: council://room/{room_id}/transcript (supported via MCP resources/read, not this tool).",
		args.URI, strings.Join(validURIs, ", "),
	)
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
		IsError: true,
	}, ToolOutput{Message: msg}, nil
}
