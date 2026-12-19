---
name: council-hub-notebook
description: Drive dev work from Council Hub's notebooks, above all the global `current-work` cockpit. Covers choosing a `room_ref` versus a `task`, closing a task with `check` instead of appending "DONE", reading a big notebook without overflowing the client (`status`, `level`, `project`, `limit`, `entry_id`), and the confirmed soft delete (`delete`/`restore`/`purge`) that replaced a silent whole-notebook delete. Use when adding, finishing, reordering or removing work items in a notebook, when a `read_notebook` result is too large or unreadable, when `edit_notebook` returns an error, or when asked to "track this in current-work", "mark that done", "delete that task" or "what's open across projects". Not for the session-start ritual as a whole (council-hub-workflow), room synthesis and cleanup (council-hub-janitor), or the timeline of decisions in one project, which is plain `read_notebook(project=...)` with no `notebook_id`.
---

# Council Hub notebooks and the `current-work` cockpit

A notebook is a hand-curated outline over the ledger. Rooms are the journal;
notebooks are the index you steer by. Notebooks are **node-local** and never
fan out across a cluster, so the cockpit lives on one node.

`current-work` is a convention, not a built-in: one global notebook (no
`project`, so every project lists it). Create it once with
`edit_notebook(action=create, notebook_id=current-work)`.

## Room, or task?

| Work is... | Add as | Closes by |
|---|---|---|
| A thread with its own discussion | `kind=room_ref`, `ref_id=<room_id>` | `signal_status(resolved)` on the room; the entry moves from In flight to Done by itself |
| A checklist item too small for a room | `kind=task`, `prose=<label>` | `start`, then `check` |
| A fact to keep in view | `kind=ref` (message) or `query_ref` (`room:type`, resolved live) | stays live; never goes stale |

Never hand-edit a `room_ref` to reflect a status change, and never hand-sort
tasks: both self-sort into In progress / Open / Done.

## Give a task a date, an owner or a room

A task takes four optional fields: `due` (`YYYY-MM-DD`), `owner` (free text, such as
an agent name or `OWNER`), `repo` and `room`.

```
edit_notebook(action=add, kind=task, prose="Rotate the signing key",
              due="2026-11-15", owner="OWNER", repo="iksnerd/ctxgraph")
edit_notebook(action=update, entry_id=<full entry id>, due="")   # an empty string clears a field
```

The outline prints the fields after the label. An open or doing task past its `due`
date (UTC) is marked `OVERDUE`. To list only those, call
`read_notebook(notebook_id=current-work, overdue=true)`. To list one owner's tasks,
pass `owner=<name>`. Both narrow the result to tasks.

When a task has a `room`, resolving or archiving that room lists the tasks still
open for it. Nothing closes by itself: close each one with `check`, or point it at
another room with `update`.

## Claim a task with a lease (several agents, one list)

When more than one agent works from the same notebook, `claim` a task before
starting it:

```
edit_notebook(action=claim, entry_id=<full entry id>, lease_seconds=900)
```

One UPDATE decides the winner. Everyone else is told who holds the task and how
long is left. `renew` extends your own live lease (nothing renews by itself),
`release` gives the task back, `check` finishes it. While someone else's lease is
live, `start`, `check` and `uncheck` are refused and name the owner. A task with
a `room` gets a `note` on claim, release and done, authored by the owner.

An expired lease is not swept: the next `claim` takes the task over, and
`read_notebook` shows it as `STALE` with the former owner until then. Tasks nobody
claims behave as before. Limits: the owner is a name you pass (default: your
client name), not authentication; expiry uses the hub's clock; a lease is a
promise to the hub, not proof the owner is alive. Notebooks are node-local, so a
lease binds only agents using the same node.

## Close a task with `check`

```
edit_notebook(action=check, entry_id=<full entry id>)
```

Do **not** call `add` with `prose="DONE 2026-09-22: shipped X"`. That makes a
new open task whose label happens to say DONE, so the cockpit still counts it
as open (reported 2026-09-21). Since v0.63.0 an `add` whose label starts with
DONE, a check mark or `[x]` returns a nudge, but it still adds the entry.
`uncheck` reopens; `update` rewrites a label without changing state.

Entry ids are the `*(entry #...)*` markers in `read_notebook(notebook_id=...)`.
`entry_id` and `after_entry_id` accept a unique prefix. An ambiguous prefix is
an error that lists the matches, and UUIDv7 prefixes collide within a
millisecond, so pass the full id when in doubt.
`ref_id` is the room-id parameter for a `room_ref` (not `room_id`). Re-adding
a target that is already referenced returns the existing entry, so repeating
an `add` across sessions does not create duplicates. `ref_ids=[...]` adds a
batch and keeps the given order.

## Batch start, check and uncheck

`start`, `check` and `uncheck` take `entry_ids` (a JSON array or one
comma-separated string) instead of `entry_id`. Each id is handled on its own,
so one bad id fails alone; the reply has one line per id and a count. Passing
`entry_id` and `entry_ids` together is rejected.

## Remove one entry vs delete a notebook

- `remove` + `entry_id` drops one entry.
- `delete` acts on the **whole** notebook and needs `notebook_id` plus
  `confirm` set to the notebook id or its entry count. It is a soft delete:
  a markdown snapshot goes under `archives/notebooks/`, `restore` undoes it,
  `purge` (also confirmed) is permanent. It rejects `entry_id`: before
  v0.63.0 it silently removed a whole 419-entry `current-work` (2026-10-18).
- Every write reports entry counts before and after. If the count dropped by
  more than you meant, `restore` at once.
- Never pass `confirm` to make an error go away. Read the count it asks for.

## Reading a big notebook

An unfiltered `current-work` on a mature hub is 100-170K characters and
overflows the client. Ask for less, in this order:

```
read_notebook(notebook_id=current-work, status=open, level=1, limit=25)       # what is open, headings only
read_notebook(notebook_id=current-work, status=open, project=atlas) # one project's open items
read_notebook(notebook_id=current-work, entry_id=<id>)              # one entry in full
read_notebook(notebook_id=current-work, search=<text>)              # entries whose text contains it
read_notebook(notebook_id=current-work, status=open, limit=20)
```

`status` (`open|doing|done`) and `project` filter before entries resolve, so
they are cheap; `status=open` drops the done sections, most of a standing
notebook. `level=1` keeps a task label up to 400 characters, cut at a word
boundary, and names the `entry_id` to read for the rest; room_ref topics still
clip to the first sentence. An outline over 60,000 characters is cut at an
entry boundary with a notice to narrow the read. If a call overflows anyway,
the harness says "read the saved file"; retry with these parameters instead of
forking a subagent onto the file (that cost ~625K tokens, 2026-09-27).

Without `notebook_id`, `read_notebook(project=...)` is the project **timeline**
of typed messages (decision, action, synthesis by default), a different thing.
Messages typed `message` never appear there; use `note` if nothing else fits.

## Gotchas

- The `current-work` entry you want may be done: `status=open` hides it. Drop
  the filter before concluding it does not exist.
- A `room_ref` is open until its room resolves. A paused room still reads as
  In flight.
- A soft-deleted notebook disappears from listings and from the janitor's
  "no notebook" nudge. `restore` is the only way back short of the archive file.
