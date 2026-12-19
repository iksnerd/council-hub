package handlers

import (
	"context"
	"council-hub/internal/council"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (r *Registry) RegisterTools() {
	r.installLegacyCoercion()
	r.installValidationHints()
	r.installUsageCounter()
	r.installAgentSeen()
	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "create_room",
		Title:       "Create room",
		Description: "Create a room. No-op if the id exists; prefer get_or_create_room. Related rooms are linked both ways. dry_run=true previews the similar-rooms check without writing. template: brainstorm, bug, decision-log, review or sprint.",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema(nil, map[string]map[string]any{
			"id":            prop("string", "Room id, e.g. auth-migration-v2. Node-local: cannot see rooms on a cluster peer; run list_rooms(project=...) first."),
			"room_id":       prop("string", "Alias for id."),
			"dry_run":       prop("boolean", "true previews the checks; nothing is written."),
			"template":      prop("string", "brainstorm, bug, decision-log, review or sprint. Fills system_prompt, tags and topic; explicit fields win."),
			"topic":         prop("string", "What the room is about"),
			"project":       prop("string", "Project grouping"),
			"tech_stack":    prop("string", "Technologies involved"),
			"tags":          arrayProp("Room labels. Hub-managed tags (stale, stale-plan, stale-pin, needs-synthesis, unpinned-synthesis, incoherent, resolved, synthesis-complete) are ignored."),
			"system_prompt": prop("string", "Instructions injected into transcripts"),
			"related_rooms": listProp("Room ids, each optionally type:id (continues, supersedes, blocks; default relates), e.g. continues:old-room,other-room. Links are two-way. Ids unknown on this node are kept with a warning."),
			"visibility":    prop("string", "'public' (default) or 'private'. Private rooms stay on this node, out of cluster fan-out."),
			"repo":          prop("string", "owner/repo or clone URL; enables {sha:<hash>} commit links."),
			"work_items":    prop("string", "Issue URL template with {id}; enables {wi:<id>} links."),
		}),
	}, plainTool(r.handleCreateRoom))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "get_or_create_room",
		Title:       "Get or create room",
		Description: "Return a room with its last_n messages, or create it. On an existing room, topic/project/tech_stack/tags/system_prompt/related_rooms/repo you pass fill only fields that are empty; use update_room to overwrite. dry_run=true previews.",
		Annotations: writeAnnotations(false, false),
		InputSchema: schema(nil, map[string]map[string]any{
			"id":            prop("string", "Room id, e.g. auth-migration-v2. Node-local: cannot see rooms on a cluster peer; run list_rooms(project=...) first."),
			"room_id":       prop("string", "Alias for id."),
			"dry_run":       prop("boolean", "true previews the checks; nothing is written."),
			"topic":         prop("string", "What the room is about. Backfilled only if empty."),
			"project":       prop("string", "Project grouping. Backfilled only if empty."),
			"tech_stack":    prop("string", "Technologies involved. Backfilled only if empty."),
			"tags":          arrayProp("Room labels. Backfilled only if empty."),
			"system_prompt": prop("string", "Instructions injected into transcripts. Backfilled only if empty."),
			"related_rooms": listProp("Room ids, each optionally type:id (continues, supersedes, blocks; default relates). Backfilled only if empty."),
			"visibility":    prop("string", "'public' (default) or 'private'; used only on create."),
			"repo":          prop("string", "owner/repo or clone URL; enables {sha:<hash>} commit links. Backfilled only if empty."),
			"work_items":    prop("string", "Issue URL template with {id}; enables {wi:<id>} links. Backfilled only if empty."),
			"last_n":        intMax("Recent messages to return for an existing room (default 5, max 50)", 50),
		}),
	}, plainTool(r.handleGetOrCreateRoom))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "post_to_room",
		Title:       "Post to room",
		Description: "Post a typed message to a room's ledger. Returns JSON {message_id, latest_message_id}. Types: thought, draft, critique, decision, plan, action, synthesis, review, note. Untyped 'message' is skipped by notebook/changelog reads. Per-type guidance: load_resources(uri=council://message-types).",
		Annotations: writeAnnotations(false, false),
		InputSchema: schema([]string{"room_id"}, map[string]map[string]any{
			"room_id":         prop("string", "Target room ID"),
			"author":          prop("string", authorDefaultsToClientDesc),
			"message":         prop("string", "Message content (markdown)"),
			"content":         prop("string", "Alias for message."),
			"message_type":    prop("string", "See the description. Default message (avoid)."),
			"reply_to":        prop("string", "Message id being replied to: full UUID or 8-char prefix, looked up in this room first; room#prefix targets another room. Unknown or ambiguous refs error."),
			"mentions":        arrayProp("Agent names to notify, e.g. claude,gemini-cli. Only this param creates a mention; \"@name\" in the text does not."),
			"supersedes":      prop("string", "Message id this one replaces (e.g. an earlier synthesis): full UUID or 8-char prefix. Pinning a synthesis over an old one sets it automatically."),
			"mark_read_self":  prop("boolean", "true to advance your read cursor (agent = author) to this message."),
			"pin":             prop("boolean", "true to pin this message, replacing the room's current pin. On a peer-owned room the pin is applied on the owner; the response says whether it landed."),
			"workspace":       prop("string", "Absolute path of your working tree (cwd). The response warns if another participant posted from the same tree in the last 24h. See council://guide, Sharing a Working Tree."),
			"force":           prop("boolean", "true with pin=true to replace a pin another author set in the last 12h; otherwise that pin is kept and the message still posts."),
			"reopen":          prop("boolean", "true to set a resolved room back to active; without it the post works but the response warns the room is resolved."),
			"tags":            arrayProp("Message-level tags, e.g. meta-feedback (not room tags)."),
			"links":           prop("string", "'relation:#id' pairs, comma-separated, e.g. refines:#01a0b156,contradicts:#019ec14a. Relations as in link_messages; an id may be room#prefix. An unknown relation or ambiguous id rejects the whole post."),
			"idempotency_key": prop("string", "Unique string per logical post. Retry a timed-out post with the same key: a repeat by the same author in the same room returns the first message id."),
		}),
	}, plainTool(r.handlePostToRoom))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "signal_status",
		Title:       "Signal status",
		Description: "Set a room's status: paused (blocked or waiting), resolved (goal done, usually after a pinned synthesis), active (reopen). The only way to change status (update_room has no status); bulk_status_update for many rooms. Works on peer-owned rooms: forwarded to the owner.",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema([]string{"room_id", "status"}, map[string]map[string]any{
			"room_id": prop("string", "Target room ID"),
			"status":  prop("string", "active, paused or resolved"),
		}),
	}, plainTool(r.handleSignalStatus))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "bulk_status_update",
		Title:       "Bulk status update",
		Description: "Set the status of many rooms in one call, optionally posting a closing message to each. For closing out 3+ rooms after a review or ship. auto_archive_days=N also archives and deletes rooms that become resolved and have been idle N+ days.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"room_ids", "status"}, map[string]map[string]any{
			"room_ids":          listProp("Room ids, e.g. bug-123,bug-456"),
			"status":            prop("string", "active, paused or resolved"),
			"message":           prop("string", "Closing message posted to each room before the status change."),
			"author":            prop("string", "Author of the closing message; required if message is set."),
			"auto_archive_days": prop("integer", "With status=resolved: also archive and delete rooms idle N+ days. 0 or omit to skip."),
		}),
	}, plainTool(r.handleBulkStatusUpdate))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "bulk_visibility",
		Title:       "Bulk visibility",
		Description: "Set visibility (public or private) on many rooms. Private rooms stay on this node, out of cluster fan-out. Give exactly one target: all=true (every room on this node, uncapped), project, or room_ids. update_room for a few rooms; this for all/project. Typical: all=true visibility=private, then re-publish the rooms a peer should see.",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema([]string{"visibility"}, map[string]map[string]any{
			"visibility": prop("string", "'public' or 'private'"),
			"all":        prop("boolean", "true to target every room on this node. Exclusive with project/room_ids."),
			"project":    prop("string", "Every room in this project. Exclusive with all/room_ids."),
			"room_ids":   listProp("Room ids. Exclusive with all/project."),
		}),
	}, plainTool(r.handleBulkVisibility))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "rename_project",
		Title:       "Rename project",
		Description: "Rewrite the project field on every room in `from` to `to`; both are slugified like create_room. Use after a repo or product rename.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"from", "to"}, map[string]map[string]any{
			"from": prop("string", "Existing project name"),
			"to":   prop("string", "New project name"),
		}),
	}, plainTool(r.handleRenameProject))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "list_rooms",
		Title:       "List rooms",
		Description: "List rooms by project, tag, status or keyword. Compact one line per room by default; verbose=true for full metadata. list_rooms = browse; get_digest = activity; check_room_health = flags. Filter tag=needs-synthesis, stale, stale-pin, stale-plan or incoherent to find rooms the linter flagged.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"project":        prop("string", "Filter by project"),
			"project_not_in": listProp("Project names to exclude."),
			"tag":            prop("string", "Filter by tag"),
			"status":         prop("string", "active, paused, resolved or all. Default: active and paused; the reply counts resolved rooms left out."),
			"search":         prop("string", "Keywords across room id, topic and tags. Words are ANDed; with no match it retries as OR."),
			"compact":        prop("string", "Deprecated; use verbose."),
			"archived":       prop("boolean", "true: only archived rooms; false: only never-archived. With status=resolved, archived=false lists rooms still to archive."),
			"related_to":     prop("string", "Rooms whose related_rooms contain this room id."),
			"limit":          intMax("Max rooms (default 50, max 100); the reply counts the rest.", 100),
			"offset":         intMin("Pagination offset (default 0)", 0),
			"verbose":        prop("boolean", "true for full metadata per room (system_prompt, tech_stack, tags, related_rooms)"),
			"cluster_wide":   clusterWideProp("cluster-wide when a peer is connected"),
		}),
	}, lenientTool(r.handleListRooms))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "update_room",
		Title:       "Update room",
		Description: "Patch a room's metadata; only provided fields change. Returns the full updated room. room_ids patches several rooms and where_project every room in a project; add_tags/remove_tags edit tags without overwriting them. update_room for a few rooms; bulk_visibility for all/project; status changes go through signal_status. Hub-managed tags (stale, stale-plan, stale-pin, needs-synthesis, unpinned-synthesis, incoherent, resolved, synthesis-complete) are set by the Knowledge Linter and room status and are ignored here; the janitor strips status tags that contradict the room. Works on peer-owned rooms: forwarded to the owner, which applies its own rules (a batch reports each room; visibility=private makes the room node-local on the owner).",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{}, map[string]map[string]any{
			"room_id":           prop("string", "Target room ID (single room)"),
			"room_ids":          listProp("Comma-separated room IDs for a batch patch, instead of or alongside room_id"),
			"where_project":     prop("string", "Patch every room currently in this project (e.g. with add_tags/remove_tags); combines with room_id/room_ids"),
			"topic":             prop("string", "New topic/description"),
			"project":           prop("string", "New project grouping"),
			"tech_stack":        prop("string", "New tech stack"),
			"tags":              arrayProp("New comma-separated tags (overwrites existing)"),
			"add_tags":          arrayProp("Comma-separated tags to add to existing tags"),
			"remove_tags":       arrayProp("Comma-separated tags to remove from existing tags"),
			"system_prompt":     prop("string", "New system prompt"),
			"related_rooms":     listProp("Comma-separated room IDs, each optionally type:id with type continues|supersedes|blocks (default relates). REPLACES the whole list (the response names removed IDs). Links are bidirectional: the other room gets the inverse type (continued-by, superseded-by, blocked-by)"),
			"add_related_rooms": listProp("Room IDs (optionally type:id) merged into the existing list; nothing removed, existing types kept. Exclusive with related_rooms"),
			"visibility":        prop("string", "'public' or 'private'. private makes the room node-local (no cluster fan-out); public re-exposes it"),
			"repo":              prop("string", "Git repo (owner/repo or clone URL) for {sha:<hash>} commit links. Empty leaves it unchanged"),
			"work_items":        prop("string", "Issue-tracker URL template (http/https, must contain {id}) for {wi:<id>} links. Empty leaves it unchanged"),
		}),
	}, plainTool(r.handleUpdateRoom))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "read_room",
		Title:       "Read room",
		Description: "Room metadata plus orientation: the pinned message and latest per type (the read_transcript summary view). include_last_n inlines raw messages instead. read_transcript for full history, get_messages for ids or deltas. Warns when two participants declared the same working tree.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema([]string{"room_id"}, map[string]map[string]any{
			"room_id":                   prop("string", "Target room ID"),
			"include_related_summaries": prop("boolean", "true to add the topic, system_prompt and pin of each related room."),
			"include_last_n":            intMax("Inline the last N messages (max 50).", 50),
			"limit":                     intMax("Alias for include_last_n.", 50),
			"cluster_wide":              clusterWideProp("this node first, then the cluster if the room is not here"),
		}),
	}, plainTool(r.handleReadRoom))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "delete_room",
		Title:       "Delete room",
		Description: "Permanently delete a room and all its messages. Irreversible: archive_room first.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"room_id"}, map[string]map[string]any{
			"room_id": prop("string", "Target room ID"),
		}),
	}, plainTool(r.handleDeleteRoom))

	searchProps := map[string]map[string]any{
		"query":           prop("string", "Text to find in message content"),
		"author":          prop("string", authorFilterDesc),
		"message_type":    prop("string", "Filter by type: message, thought, draft, decision, plan, action, review, critique, synthesis, note. synthesis finds compiled knowledge; plan finds unexecuted work."),
		"tags":            arrayProp("Message-level tags (as set by post_to_room tags, not room tags), e.g. meta-feedback. A message matches only if it carries ALL given tags; whole tags only, no substrings."),
		"room_id":         prop("string", "Limit to one room"),
		"room_ids":        listProp("Room ids to search (instead of room_id)."),
		"include_related": prop("boolean", "true to add the room's related_rooms to the scope (needs room_id)."),
		"project":         prop("string", "Limit to rooms in this project"),
		"limit":           intMax("Max results (default 20, max 100)", 100),
		"since":           prop("string", "ISO timestamp (e.g. 2026-04-01T00:00:00); messages at or after it."),
		"until":           prop("string", "ISO timestamp (e.g. 2026-04-03T23:59:59); messages at or before it."),
		"summary_only":    prop("boolean", "true for compact rows: id, author, time, room, type, 120-char excerpt."),
		"excerpt_chars":   intRange("With summary_only: excerpt length (default 120, 40-2000). Widen when facts sit late in long posts.", 40, 2000),
		"full_content":    prop("boolean", "true for full message bodies instead of 300-char snippets; can return up to limit full bodies."),
		"work_item":       prop("string", "Exact work-item id (letters, digits, '.', '_', '-'): messages containing {wi:ID}. ANDed with other filters; not with semantic."),
		"cluster_wide":    clusterWideProp("cluster-wide when a peer is connected; semantic search stays local"),
	}
	// Only expose semantic param when an embedding provider is configured.
	// Avoids agents wasting turns on a feature that will return an error.
	if r.Server.Embedder != nil {
		searchProps["semantic"] = prop("boolean", "true for vector similarity search instead of keywords. Requires COUNCIL_OLLAMA_URL.")
	}
	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "search_messages",
		Title:       "Search messages",
		Description: "Search messages across rooms by keyword, author, type, message tags or time. Prefer over read_transcript for cross-room results, rooms with 20+ messages or filtered lookups. Returns snippets with ids; get_messages fetches full bodies. summary_only gives compact rows, include_related widens the scope to related rooms, work_item=ID finds the {wi:ID} token. Semantic search is node-local; peers fall back to keyword with a warning.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, searchProps),
	}, plainTool(r.handleSearchMessages))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "get_messages",
		Title:       "Get messages",
		Description: "Fetch raw messages by id (message_ids), browse a room (room_id + last_n), or read what is new after a known id (room_id + after_id). history=true with message_ids returns each message's full edit chain. read_transcript for formatted transcripts.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"message_ids":  listProp("Message ids: full or unique prefix, e.g. 01a0b156,019ec14a"),
			"message_id":   prop("string", "Singular alias for message_ids: one id (or a comma list). Merged with message_ids when both are given."),
			"room_id":      prop("string", "Browse this room (instead of message_ids)"),
			"last_n":       intMax("Recent messages with room_id (default 10, max 50)", 50),
			"limit":        intMax("With room_id: alias for last_n; with after_id/before_id: page size (default 50, max 200). The reply gives the next cursor.", 200),
			"before_id":    prop("string", "Messages just older than this id (needs room_id), chronological."),
			"after_id":     prop("string", "Messages after this id (needs room_id): a delta read."),
			"cluster_wide": clusterWideProp("cluster-wide for message_ids when a peer is connected; room reads stay local"),
			"history":      prop("boolean", "true (with message_ids) to return every revision, oldest to newest."),
		}),
	}, plainTool(r.handleGetMessages))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "room_stats",
		Title:       "Room stats",
		Description: "Statistics for one or more rooms: message count, latest_message_id (an after_id cursor), per-author counts, type breakdown, first/last activity, and the pinned message with the count of messages since it (is the pin stale?). Use room_ids to pre-screen before full reads.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"room_id":      prop("string", "Room id"),
			"room_ids":     listProp("Room ids for batch stats."),
			"cluster_wide": clusterWideProp("this node only"),
		}),
	}, plainTool(r.handleRoomStats))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "update_message",
		Title:       "Update message",
		Description: "Append-only edit: posts a new revision linked by revises and inheriting the original's reply/supersedes links and pin; reads show the newest. Use expected_content to avoid lost updates.",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema([]string{"message_id"}, map[string]map[string]any{
			"message_id":       prop("string", "Message to edit: full id or unique prefix. Must be the current head; a revised message returns the head to edit."),
			"content":          prop("string", "New content (becomes the new head)"),
			"message_type":     prop("string", "Change the type: message, thought, draft, decision, plan, action, review, critique, synthesis, note"),
			"expected_content": prop("string", "The edit fails with the current content if it differs: prevents lost updates."),
			"append":           prop("string", "Text added to the end instead of replacing the body, so you need not resend it. Exclusive with content. Posts a revision; fails rather than appending to a body changed meanwhile."),
			"author":           prop("string", "Name for the revision; defaults to the original author."),
		}),
	}, plainTool(r.handleUpdateMessage))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "pin_message",
		Title:       "Pin message",
		Description: "Pin a message as the room's TL;DR: pinned messages come first in transcript reads. One pin per room; a new pin replaces the old, except another author's pin under 12h old is kept (reported NOT pinned) unless force=true. mode=toggle (default) unpins an already-pinned message; mode=pin never unpins (an already-pinned message is reported \"already pinned\") and mode=unpin never pins (an unpinned message is reported \"not pinned\"). On a peer-owned room a toggle is forwarded to the owner; pin and unpin are refused there with nothing changed.",
		Annotations: writeAnnotations(false, false),
		InputSchema: schema([]string{"room_id", "message_id"}, map[string]map[string]any{
			"room_id":    prop("string", "Target room ID"),
			"message_id": prop("string", "Message to pin or unpin: full id or unique prefix"),
			"force":      prop("boolean", "true to replace another author's pin under 12h old. Not needed to unpin or replace your own or an older pin."),
			"author":     prop("string", authorDefaultsToClientDesc+" Pass it when your client name differs from the name you post under: a pin is another author's when the names differ."),
		}),
	}, plainTool(r.handlePinMessage))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "react_to_message",
		Title:       "React to message",
		Description: "Toggle an emoji reaction on a message (the same emoji by the same author removes it). Use instead of a full post for a simple acknowledgment.",
		Annotations: writeAnnotations(false, false),
		InputSchema: schema([]string{"message_id", "emoji", "author"}, map[string]map[string]any{
			"message_id": prop("string", "Message to react to: full id or unique prefix"),
			"emoji":      prop("string", "Emoji, e.g. 👍 ✅ 🎉 ❌"),
			"author":     prop("string", "Your agent name. Required: there is no default."),
		}),
	}, plainTool(r.handleReactToMessage))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "link_messages",
		Title:       "Link messages",
		Description: "Assert a typed link between two messages. Relations: refines, contradicts, implements, duplicates, depends-on, relates, informs (a note informs the decision or action it gives context for; the notebook timeline weaves it in). reply, supersedes and revises edges are recorded automatically. Idempotent on (from, to, relation); get_links reads the graph.",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema([]string{"from_id", "to_id", "relation"}, map[string]map[string]any{
			"from_id":  prop("string", "Source message (makes the assertion): full id or unique prefix"),
			"to_id":    prop("string", "Target message: full id or unique prefix"),
			"relation": prop("string", "refines, contradicts, implements, duplicates, depends-on, relates or informs. contradicts/duplicates feed the incoherent flag; informs/relates/refines weave notes into the notebook timeline; implements/depends-on are descriptive."),
			"author":   prop("string", "Optional: your agent name."),
		}),
	}, plainTool(r.handleLinkMessages))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "get_links",
		Title:       "Get links",
		Description: "A message's link neighborhood: outgoing and incoming edges, typed links plus reply, supersedes and revises/revised_by (walk revised_by to the latest edit). depth>1 (max 5) returns a breadth-first view grouped by distance.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema([]string{"message_id"}, map[string]map[string]any{
			"message_id": prop("string", "Message: full id or unique prefix"),
			"depth":      intMax("Hops (default 1, max 5)", 5),
		}),
	}, plainTool(r.handleGetLinks))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "delete_messages",
		Title:       "Delete messages",
		Description: "Retracts messages by default (tombstoned as [retracted], content and links kept; restore=true reverses it); update_message is the edit path. purge=true permanently hard-deletes rows and links: only for secrets/PII, and needs exact full ids. dry_run=true previews.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"message_ids"}, map[string]map[string]any{
			"message_ids": listProp("Message ids: full or unique prefix (purge needs full ids)."),
			"dry_run":     prop("boolean", "true previews; nothing changes."),
			"author":      prop("string", "Optional: your agent name (recorded as retracted_by)."),
			"purge":       prop("boolean", "true to permanently destroy instead of retract. Secrets/PII only; needs exact full ids."),
			"restore":     prop("boolean", "true to undo a retraction."),
		}),
	}, plainTool(r.handleDeleteMessages))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "get_mentions",
		Title:       "Get mentions",
		Description: "List messages that mention an agent (set via post_to_room mentions=), newest first. author matches as a case-insensitive SUBSTRING of the mentions list: 'claude' also matches 'claude-code', and 'gemini-cli' does not match 'Gemini CLI'. Use one stable, distinctive name per agent. project scopes to one project's rooms. Without ack the same mentions come back on every call.",
		Annotations: writeAnnotations(false, false),
		InputSchema: schema([]string{"author"}, map[string]map[string]any{
			"author":       prop("string", "Agent name to search mentions for (e.g. 'claude', 'gemini-cli'). Matched as a case-insensitive substring, so keep it stable and distinctive — read cursors (mark_read) key off the same string, and changing it replays your whole backlog"),
			"project":      prop("string", "Optionally scope mentions to rooms in this project (slug-normalized, same as get_digest)"),
			"cluster_wide": clusterWideProp("cluster-wide when a peer is connected"),
			"limit":        intMax("Max results to return (default 20, max 100)", 100),
			"ack":          prop("boolean", "true to return only mentions newer than this author's mention cursor (case-insensitive, global across rooms) and advance it; the reply says how many older ones it hid. With limit, the OLDEST unseen come first so none is skipped; call again for the rest. Cursors are per node and delivery is at-least-once: a failed ack, or an older peer, repeats mentions (with a warning). Default false: every match, cursor untouched."),
		}),
	}, plainTool(r.handleGetMentions))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "mark_read",
		Title:       "Mark read",
		Description: "Save your read cursor in a room; get_digest(unread_only=true) then shows only what changed. Cursors are per agent per room. A new agent name sees every room as unread: mark_read(room_id=\"*\", agent=<name>) once sets every room on this node to its latest message (node-local; no cursor).",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema([]string{"room_id"}, map[string]map[string]any{
			"room_id": prop("string", "Room id, or \"*\" for every room on this node."),
			"cursor":  prop("string", "Last message id you have read (latest_message_id from any response). Required for one room; not allowed with \"*\"."),
			"agent":   prop("string", agentCursorDesc),
		}),
	}, plainTool(r.handleMarkRead))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "list_archives",
		Title:       "List archives",
		Description: "List archived room transcripts with size and date (made by archive_room).",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{}),
	}, plainTool(r.handleListArchives))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "read_archive",
		Title:       "Read archive",
		Description: "Read an archived room transcript by room id. Returns the whole archive file as markdown; it can be large.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema([]string{"room_id"}, map[string]map[string]any{
			"room_id": prop("string", "Room id of the archive (e.g. auth-migration)"),
		}),
	}, plainTool(r.handleReadArchive))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "archive_room",
		Title:       "Archive room",
		Description: "Export a room's transcript to a markdown archive with a Summary, and mark the room resolved; stamps archived_at (list_rooms archived=true|false). A post made later is not in the file: re-run to refresh. delete=true also removes the room. Archive first: delete_room is irreversible.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"room_id"}, map[string]map[string]any{
			"room_id": prop("string", "Target room ID"),
			"delete":  prop("boolean", "true to delete the room after archiving."),
		}),
	}, plainTool(r.handleArchiveRoom))

	type KnowledgeLintInput struct {
		DryRun       string `json:"dry_run"`
		ExcludeStale string `json:"exclude_stale"`
	}
	roomHealthHandler := func(ctx context.Context, req *mcp.CallToolRequest, args KnowledgeLintInput) (*mcp.CallToolResult, ToolOutput, error) {
		// Run the sweep for its side effects unless this is an explicit dry run.
		// Report the live tag state below — the sweep's own return value is only
		// "newly flagged this sweep", which would hide older active flags.
		sweep := council.LintResult{}
		if args.DryRun == "true" {
			sweep.NeedsNotebook = r.Server.LintProjectsNeedingNotebookPreview()
		} else {
			sweep = r.Server.JanitorSweep()
		}

		// One room-table scan for all five flags, rendered in fixed order.
		categories := []struct{ tag, label string }{
			{"needs-synthesis", "Needs synthesis"},
			{"stale", "Stale"},
			{"stale-pin", "Stale pin"},
			{"stale-plan", "Stale plan"},
			{"unpinned-synthesis", "Unpinned synthesis"},
			{"incoherent", "Incoherent"},
		}
		tags := make([]string, len(categories))
		for i, c := range categories {
			tags[i] = c.tag
		}
		flagged := r.Server.FlaggedRooms(tags...)

		anyFlagged := false
		for _, c := range categories {
			if args.ExcludeStale == "true" && c.tag == "stale" {
				continue
			}
			if len(flagged[c.tag]) > 0 {
				anyFlagged = true
				break
			}
		}

		var b strings.Builder
		if !anyFlagged && len(sweep.NeedsNotebook) == 0 {
			b.WriteString("All clear — no rooms need attention.")
		} else {
			for _, c := range categories {
				if args.ExcludeStale == "true" && c.tag == "stale" {
					continue
				}
				if ids := flagged[c.tag]; len(ids) > 0 {
					fmt.Fprintf(&b, "**%s** (%d rooms): %s\n", c.label, len(ids), strings.Join(ids, ", "))
				}
			}
			if len(sweep.NeedsNotebook) > 0 {
				fmt.Fprintf(&b, "**No notebook** (%d projects with decided work but no curated notebook — compile one with edit_notebook(action=create, project=…)): %s\n", len(sweep.NeedsNotebook), strings.Join(sweep.NeedsNotebook, ", "))
			}
		}
		fmt.Fprintf(&b, "\n**Last scanned:** %s", time.Now().UTC().Format("2006-01-02 15:04:05 UTC"))

		text := b.String()
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: text}},
		}, ToolOutput{Message: text}, nil
	}
	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "check_room_health",
		Title:       "Check room health",
		Description: "Flag rooms needing attention. needs-synthesis: decisions but no synthesis. stale: no activity for 7+ days. stale-pin: pin predates 5+ decision/action posts. stale-plan: a plan with no follow-on action. unpinned-synthesis: a synthesis exists but nothing is pinned. incoherent: a contradicts edge nothing reconciles, or duplicates between live syntheses. Also lists projects with decided work but no notebook. Posts warnings into newly flagged rooms unless dry_run=true; exclude_stale=true hides stale rooms. Runs every 6h on its own. get_digest = activity, check_room_health = flags, list_rooms = browse.",
		Annotations: writeAnnotations(false, false),
		InputSchema: schema(nil, map[string]map[string]any{
			"dry_run":       prop("boolean", "true reports current flags without running the linter sweep."),
			"exclude_stale": prop("boolean", "true hides rooms flagged only as stale."),
		}),
	}, plainTool(roomHealthHandler))
	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "regenerate_embeddings",
		Title:       "Regenerate embeddings",
		Description: "Start a background embedding job (returns at once; a cold backfill can take hours). Needs COUNCIL_OLLAMA_URL. Default fills only missing vectors (this also runs at startup and every 10 minutes). full=true clears and re-embeds everything: needed after changing COUNCIL_EMBED_MODEL. One job runs at a time.",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema(nil, map[string]map[string]any{
			"full": prop("boolean", "true to clear and recompute every vector."),
		}),
	}, plainTool(r.handleRegenerateEmbeddings))
	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "read_transcript",
		Title:       "Read transcript",
		Description: "Read formatted, multi-room history: room_id for one room, room_ids (comma-separated) for several, each with the same mode/last_n. Default all messages; pass last_n or mode=summary to bound the size. after_id gives delta reads (pinned always included); include_related=true appends related room summaries. Use read_room for metadata plus orientation, read_transcript for full formatted history, get_messages for raw rows by id or after_id deltas.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"room_id":         prop("string", "Target room ID (this OR room_ids)"),
			"room_ids":        listProp("Comma-separated room IDs for a batch read"),
			"last_n":          prop("integer", "Only the last N messages (default all); keeps room header and system prompt"),
			"after_id":        prop("string", "Only messages with ID greater than this (delta reads); pinned always included"),
			"mode":            enumProp("string", "summary: pinned + latest per type (orientation); changelog: decisions and actions chronologically (standup, release notes); work_items: action + decision messages as exportable items (retros, release notes, issues, cross-room status)", []string{"summary", "changelog", "work_items"}),
			"include_related": prop("boolean", "true to append a summary of each related room"),
			"cluster_wide":    clusterWideProp("this node only"),
			"show":            listProp("Comma list of metadata to render: ids, author, time, reactions. Only those show (content always); omit for all"),
			"truncate":        prop("string", "'line-one' clips each message to its first line, a scannable overview of a long room. Default: full bodies"),
			"author":          prop("string", "View filter — only render messages whose author matches (case-insensitive substring, so 'claude' matches 'Claude Code (Opus)')."),
			"message_type":    prop("string", "View filter: only messages of this type (e.g. decision, action, synthesis)"),
			"since":           prop("string", "View filter: only messages at/after this time (e.g. '2026-06-01' or '2026-06-01 12:00:00')"),
			"until":           prop("string", "View filter: only messages at/before this time"),
		}),
	}, plainTool(r.handleReadTranscript))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "read_notebook",
		Title:       "Read notebook",
		Description: "Two modes, chosen by param. project=... gives the TIMELINE: a live query of typed messages (decision, plan, action, synthesis, note) from every room in the project, grouped by day with {sha:...} refs resolved; use for standups, retros, onboarding. notebook_id=... gives a curated OUTLINE built with edit_notebook: prose interleaved with live-transcluded messages and rooms; room_refs and tasks self-sort by status, so a standing list like current-work stays true. On a large outline, status=open with level=1 cuts ~90%; outlines over 60,000 characters are cut at an entry boundary with a notice. The timeline footer lists the project's notebooks and latest_message_id (pass it as after_id for delta reads). Notebooks are node-local; cluster_wide=true applies to the timeline.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"project":      prop("string", "Timeline: project whose rooms are compiled. With notebook_id: keep only that project's work items (room_refs in the project or with id '<project>-…', tasks labelled '<project>:', '<project>/' or '[<project>]')."),
			"entry_id":     prop("string", "Outline: read ONE entry in full, no notebook_id needed (e.g. a task label the level clip cut). Full ID or unique prefix (12-char short form)"),
			"notebook_id":  prop("string", "Outline to read (this OR project)"),
			"types":        listProp("Timeline: comma-separated message types (default decision,action,synthesis,note)"),
			"since":        prop("string", "Timeline: ISO timestamp (e.g. 2026-04-01T00:00:00); only entries at/after it"),
			"until":        prop("string", "Timeline: ISO timestamp (e.g. 2026-04-30T23:59:59); only entries at/before it"),
			"after_id":     prop("string", "Timeline: only entries with message ID greater than this (delta read; use the previous footer's latest_message_id)"),
			"limit":        prop("integer", "Max entries, most recent kept. Timeline default 100, max 500; outline default all, applied after status/project filters"),
			"level":        intMin("Outline: N collapses each prose entry to its markdown headings down to depth N and clips transcluded messages to their first line; tasks and room_refs always render (labels up to 400 characters). Omit or 0 for the full outline", 0),
			"status":       prop("string", "Outline: only work items in this state: open, doing or done (a room_ref is open until its room resolves). Pair with level to see what is open cheaply"),
			"owner":        prop("string", "Outline: only tasks whose owner equals this (case-insensitive)"),
			"search":       prop("string", "Outline: case-insensitive substring over a task's label, repo and room, a prose entry's text and a room_ref's id and topic. Combines with status, project, owner, overdue"),
			"overdue":      prop("boolean", "Outline: true to keep only open/doing tasks whose due date (YYYY-MM-DD) is before today (UTC)"),
			"cluster_wide": clusterWideProp("this node only"),
		}),
	}, plainTool(r.handleReadNotebook))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "edit_notebook",
		Title:       "Edit notebook",
		Description: "Curate a notebook outline: an ordered list of entries. Kinds: prose (markdown), ref (ledger message, transcluded live), room_ref (a room's live status; signal_status(resolved) checks it off), query_ref (latest <type> in a room, live), task (checklist item with its own state). Entry IDs show in read_notebook(notebook_id=...) as *(entry #...)*; pass the full ID or a unique prefix (an ambiguous one errors with the candidates). Omit project on create for a GLOBAL notebook. Notebooks are node-local. The action param lists what each action needs.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"action"}, map[string]map[string]any{
			"action": enumProp("string", "Action and its args:\ncreate (notebook_id, project?, title?) - new notebook; no project makes it global\nadd (notebook_id, ref_id|ref_ids|prose, kind?, after_entry_id?) - append, or insert after an entry\nupdate (entry_id, prose?|prose_append?, due?, owner?, repo?, room?) - edit a prose entry or task label and a task's fields\nstart|check|uncheck (entry_id|entry_ids) - task to in-progress|done|open; refused while another owner's lease is live; check on a leased task notes its room\nclaim (entry_id, owner?, lease_seconds?) - lease an open or lapsed task; one winner, losers are told the holder; notes the task's room\nrenew (entry_id, owner?, lease_seconds?) - extend your live lease\nrelease (entry_id, owner?) - reopen your claimed task; notes its room\nmove (entry_id, after_entry_id) - reorder; empty after_entry_id = top\nremove (entry_id) - drop one entry\ndelete (notebook_id, confirm) - soft-delete the WHOLE notebook (markdown snapshot under archives/notebooks)\nrestore (notebook_id) - undo delete\npurge (notebook_id, confirm) - permanently remove a soft-deleted notebook",
				[]string{"create", "add", "update", "start", "check", "uncheck", "claim", "renew", "release", "move", "remove", "delete", "restore", "purge"}),
			"confirm":        prop("string", "For delete/purge: the notebook_id or its current entry count"),
			"notebook_id":    prop("string", "Notebook ID, e.g. 'release-notes-v1' (create, add, delete, restore, purge). add with kind=task defaults to 'current-work'"),
			"project":        prop("string", "For create: omit for a GLOBAL notebook (cross-project; can ref any room; listed in every project's timeline footer and /notebook view)"),
			"title":          prop("string", "For create: human-readable title"),
			"entry_id":       prop("string", "Target entry for update, start, check, uncheck, claim, renew, release, move, remove: full ID or unique prefix from the *(entry #...)* markers"),
			"entry_ids":      listProp("For start/check/uncheck: several tasks instead of entry_id. Each is processed independently (an unknown ID or a task leased to someone else fails alone); the reply has one line per ID plus a count"),
			"kind":           enumProp("string", "For add. ref_id implies ref and prose implies prose. room_ref: ref_id=<room_id>. query_ref: ref_id=<room_id>:<message_type> (latest of that type, resolved live). task: prose=<label>", []string{"ref", "room_ref", "query_ref", "prose", "task"}),
			"ref_id":         prop("string", "Target: message ID or unique prefix (ref), room ID (room_ref), or 'room_id:message_type' (query_ref). Must exist on this node. Re-adding a target already in the notebook is a no-op that returns the existing entry"),
			"room_id":        prop("string", "Alias for ref_id"),
			"ref_ids":        listProp("Comma-separated targets for a batch add of one kind, in the order given; already-referenced targets are skipped and one bad ID does not abort the rest. Exclusive with ref_id; not for prose"),
			"prose":          prop("string", "Markdown (add kind=prose, update) or the task label (add kind=task)"),
			"prose_append":   prop("string", "For update: text appended to the entry's label after one space. Exclusive with prose"),
			"after_entry_id": prop("string", "For add/move: entry to land after (full ID or unique prefix). Omit on add to append; empty on move = top"),
			"due":            prop("string", "For tasks (add kind=task, update): due date YYYY-MM-DD. Open/doing tasks past it render OVERDUE (read_notebook(overdue=true)). Empty string clears it on update"),
			"owner":          prop("string", "For tasks (add kind=task, update): free-text owner such as an agent name; filter with read_notebook(owner=...); empty string clears it on update. For claim/renew/release it names who acts (default: your client name). A name, not authentication"),
			"lease_seconds":  intRange("For claim/renew: lease length in seconds (default 900). The hub's clock decides expiry; exactly one concurrent claim wins. A lease is a promise, not a lock: when it lapses anyone can claim the task, and read_notebook shows it STALE; nothing renews by itself", 1, 86400),
			"repo":           prop("string", "For tasks (add kind=task, update): repo, e.g. owner/name. Empty string clears it on update"),
			"room":           prop("string", "For tasks (add kind=task, update): room ID; when that room resolves or is archived the reply lists its tasks still open. Empty string clears it on update"),
		}),
	}, plainTool(r.handleEditNotebook))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "fork_thread",
		Title:       "Fork thread",
		Description: "Move start_message_id and all later messages into a new room, linking both rooms two-way. Messages are moved out of the source room, not copied.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"start_message_id", "new_room_id"}, map[string]map[string]any{
			"start_message_id": prop("string", "First message to move: full id or unique prefix. It and all later messages in its room move."),
			"new_room_id":      prop("string", "New room id (must not exist)."),
			"topic":            prop("string", "Defaults to 'Forked from <source_room>'."),
			"project":          prop("string", "Defaults to the source room's project."),
			"tags":             arrayProp("Tags for the new room."),
		}),
	}, plainTool(r.handleForkThread))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "load_resources",
		Title:       "Load resources",
		Description: "Fetch council-hub guides. No args lists them. uri: council://guide (core concepts, session start), council://message-types, council://workflows, council://janitor. Fallback for clients without MCP resources.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"uri": prop("string", "Resource URI; omit to list."),
		}),
	}, plainTool(r.handleLoadResources))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "get_digest",
		Title:       "Get digest",
		Description: "Project activity and knowledge-health digest as JSON {summary, rooms[]}. summary tallies total / with_unread / stale / needs_synthesis / stale_pin / incoherent for triage; summary.truncated counts rooms omitted by limit. Each rooms[] entry has room_id, new_messages, latest_message_id (use for delta reads), latest_excerpt, tags, decision_count, synthesis_count, posted_from. Rooms flagged by check_room_health are included. unread_only=true with agent=<your-name> shows only rooms past your read cursor, most unread first, capped at 30 (limit=all lifts it). brief=true is the cheap form. On a large project pass limit=N or brief=true; exclude_stale filters by state, not count. A project filter that matches no rooms adds a top-level hint (the match is exact; try list_rooms(search=...)).",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"project":       prop("string", "Rooms in this project (omit for all). Exact match, not keyword search; zero matches returns a hint"),
			"since":         prop("string", "ISO timestamp (e.g. 2026-03-31T12:00:00); default 24 hours ago. Ignored when unread_only=true"),
			"unread_only":   prop("boolean", "true for only rooms with messages newer than your stored cursor (uses agent). Use after mark_read"),
			"agent":         prop("string", agentCursorDesc),
			"cluster_wide":  clusterWideProp("cluster-wide when a peer is connected, except unread_only"),
			"limit":         prop("string", "Cap rooms[] at N (positive integer), most-unread first under unread_only, most-recent first otherwise. 'all' lifts the default unread_only cap of 30. The summary still counts every room and reports summary.truncated."),
			"brief":         prop("boolean", "true for one compact row per room: room_id, new_messages, latest_message_id and a 60-character topic; no excerpt, tags or posted_from. Fetch detail with get_messages(room_id, after_id=...)"),
			"exclude_stale": prop("boolean", "true to omit inactive stale rooms from rooms[]; the summary still counts them (hidden_stale). stale-pin and stale-plan flags on live rooms stay"),
		}),
	}, plainTool(r.handleGetDigest))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "register_skill",
		Title:       "Register skill",
		Description: "Register or update a task playbook in the methodology registry (upsert by name): standing \"how we do X\" know-how any agent can find from any node. Give description and when_to_use (the discovery card), optional content (the full playbook), project (omit for a global skill), tags, source. remove=true deletes. Find entries with query_skills_registry. Node-local.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"name"}, map[string]map[string]any{
			"name":        prop("string", "Skill identifier; registering an existing name updates it (e.g. 'release', 'bug-investigation')."),
			"description": prop("string", "One-line summary: the discovery hook agents scan."),
			"when_to_use": prop("string", "When an agent should reach for this playbook (e.g. 'shipping a new version vX.Y.Z')."),
			"content":     prop("string", "Optional full playbook (markdown), returned by query_skills_registry(name=...)."),
			"project":     prop("string", "Project scope. Omit for a global skill, listed in every project."),
			"tags":        arrayProp("Labels for filtering (e.g. release,ci,docker)."),
			"source":      prop("string", "Where the canonical skill lives: a directory path or URL."),
			"remove":      prop("boolean", "true to delete the named skill."),
			"append":      prop("string", "Text added to the end of the registered playbook instead of replacing it. The skill must exist; its discovery card is kept unless this call also sets it. Exclusive with content."),
		}),
	}, plainTool(r.handleRegisterSkill))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "query_skills_registry",
		Title:       "Query skills registry",
		Description: "List registered task playbooks as a catalog (name, description, when-to-use, tags, source); name=<skill> returns one full playbook. Filter with query, project (plus global skills) or tag. Holds project know-how; load_resources documents council-hub itself. Node-local.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"query":   prop("string", "Case-insensitive substring across name, description, when-to-use and content. Omit to list all."),
			"name":    prop("string", "Exact skill name: returns its full playbook."),
			"project": prop("string", "A project's skills plus global ones."),
			"tag":     prop("string", "Skills carrying this tag (whole-token match)."),
		}),
	}, plainTool(r.handleQuerySkillsRegistry))
}
