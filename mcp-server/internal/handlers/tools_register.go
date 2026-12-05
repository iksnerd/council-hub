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
		Description: "Create a new council room (virtual workspace) for a topic or task. Prefer get_or_create_room — it returns existing content instead of silently no-opping on a name clash, avoiding duplicate rooms. Does nothing if the room already exists. Related rooms are automatically linked in both directions. Use template to pre-fill system_prompt, tags, and topic for common patterns. Pass dry_run=true to preview the similar-rooms check before a duplicate exists, instead of after.",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema(nil, map[string]map[string]any{
			"id":      prop("string", "Unique room identifier (e.g. auth-migration-v2). Node-local: it cannot see a room owned by a cluster peer, so on a project that spans machines run list_rooms(project=...) first. Creating anyway will name any peer rooms in the same project."),
			"room_id": prop("string", "Alias for id — either spelling is accepted"),
			"dry_run": prop("boolean", "Set to 'true' to preview — same similar-rooms and peer-project checks, nothing written. Check this before a real call whenever a name/topic/tags collision is plausible; otherwise the duplicate already exists by the time the advisory notice shows it."),
			"template": prop("string", "Pre-fill system_prompt, tags, and topic for a common pattern. "+
				"Available templates — brainstorm (open-ended idea exploration; tags: brainstorm,exploration), "+
				"bug (single bug investigation lifecycle; tags: bug,investigation), "+
				"decision-log (architectural decision record / ADR; tags: decision,architecture), "+
				"review (code/design/proposal review workflow; tags: review), "+
				"sprint (sprint coordination and retrospective; tags: sprint,planning). "+
				"Explicit fields override template defaults."),
			"topic":         prop("string", "What this room is about"),
			"project":       prop("string", "Project grouping for filtering"),
			"tech_stack":    prop("string", "Technologies involved"),
			"tags":          arrayProp("Comma-separated labels. Hub-managed tags (stale, stale-plan, stale-pin, needs-synthesis, unpinned-synthesis, incoherent, resolved, synthesis-complete) are ignored."),
			"system_prompt": prop("string", "Instructions injected into transcripts for LLM context"),
			"related_rooms": arrayProp("Comma-separated IDs of related rooms; a JSON array string is also accepted. Optional link type as type:id (continues, supersedes, blocks; default relates), e.g. 'continues:old-room, other-room'. Bidirectional: the linked room gets the inverse (continued-by, superseded-by, blocked-by). IDs matching no room on this node are kept with a warning"),
			"visibility":    prop("string", "'public' (default) or 'private'. Private rooms are node-local — excluded from all cluster fan-out (cluster-wide reads and cross-node writes); they live only on this node."),
			"repo":          prop("string", "Optional git repo for this room (owner/repo, an https clone URL, or git@host:owner/repo). Enables {sha:<hash>} tokens in messages to render as commit links in transcripts and the dashboard. GitHub/Gitea-style commit URLs."),
			"work_items":    prop("string", "Optional issue-tracker URL template containing {id}, e.g. https://tracker.example.com/items/{id} (http:// or https:// only). Enables {wi:<id>} tokens in messages to render as links to that work item."),
		}),
	}, plainTool(r.handleCreateRoom))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "get_or_create_room",
		Title:       "Get or create room",
		Description: "Get an existing room (with recent messages) or create it if it does not exist. Prefer this over create_room in almost all cases — it returns existing content, avoids duplicates, and saves 2-3 round trips. On an existing room it also backfills metadata: any of topic/project/tech_stack/tags/system_prompt/related_rooms/repo you pass that the room is still missing gets filled in (gap-fill only — an already-set field is never overwritten; use update_room to change one). So a room created before a project/tag convention can adopt it just by calling get_or_create_room again with the field set. Pass dry_run=true to preview the create/backfill (including the similar-rooms check) before anything is written.",
		Annotations: writeAnnotations(false, false),
		InputSchema: schema(nil, map[string]map[string]any{
			"id":            prop("string", "Room identifier \u2014 returns existing room if found, creates if not. Node-local: it cannot see a room owned by a cluster peer, so on a project that spans machines run list_rooms(project=...) first. Creating anyway will name any peer rooms in the same project."),
			"room_id":       prop("string", "Alias for id — either spelling is accepted"),
			"dry_run":       prop("boolean", "Set to 'true' to preview — same similar-rooms/peer-project checks and backfill-candidate list, nothing written. Check this before a real call whenever a name/topic/tags collision is plausible; otherwise the duplicate already exists by the time the advisory notice shows it."),
			"topic":         prop("string", "Topic (set on create; backfilled on an existing room only if its topic is empty)"),
			"project":       prop("string", "Project grouping (set on create; backfilled on an existing room only if its project is empty)"),
			"tech_stack":    prop("string", "Technologies (set on create; backfilled on an existing room only if its tech_stack is empty)"),
			"tags":          arrayProp("Comma-separated labels (set on create; backfilled on an existing room only if its tags are empty)"),
			"system_prompt": prop("string", "Instructions (set on create; backfilled on an existing room only if its system_prompt is empty)"),
			"related_rooms": arrayProp("Comma-separated related room IDs, each optionally type:id with type continues|supersedes|blocks (default relates); a JSON array string is also accepted (set on create; backfilled on an existing room only if it has none)"),
			"visibility":    prop("string", "'public' (default) or 'private', used only when creating. Private rooms are node-local — excluded from all cluster fan-out."),
			"repo":          prop("string", "Optional git repo (owner/repo or clone URL). Set on create; backfilled on an existing room only if it has no repo. Enables {sha:<hash>} commit-link resolution in this room's transcripts."),
			"work_items":    prop("string", "Optional issue-tracker URL template containing {id} (http/https). Set on create; backfilled on an existing room only if it has none. Enables {wi:<id>} link resolution in this room's transcripts."),
			"last_n":        intMax("Number of recent messages to return for existing rooms (default 5, max 50)", 50),
		}),
	}, plainTool(r.handleGetOrCreateRoom))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "post_to_room",
		Title:       "Post to room",
		Description: "Post a message to a council room's ledger. Returns JSON with message_id and latest_message_id for cursor tracking via read_transcript(after_id). Workflow guide — use message_type to signal intent: thought (exploring/reasoning) → draft (proposal ready for feedback) → critique (pushback/concerns) → decision (choice made, include rationale) → plan (specified work awaiting execution) → action (work shipped) → synthesis (compiled reference that distills a room's conclusions). Use review for feedback on others' work, plan to hand off ready-to-execute work to another agent (find it later with search_messages(message_type=plan)), and note for journal entries (observations worth keeping that aren't part of a deliberation — notes appear in the project notebook timeline by default).",
		Annotations: writeAnnotations(false, false),
		InputSchema: schema([]string{"room_id"}, map[string]map[string]any{
			"room_id": prop("string", "Target room ID"),
			"author":  prop("string", "Name of the posting agent. Defaults to the name the MCP client gave at initialize."),
			"message": prop("string", "Message content (markdown supported)"),
			"content": prop("string", "Alias for message — either spelling is accepted"),
			"message_type": prop("string", "Lifecycle: thought → draft → critique → decision → plan → action → synthesis. "+
				"Also review (feedback on someone else's work) and note (a journal entry outside the lifecycle). "+
				"Defaults to 'message', the untyped catch-all — avoid it: typed reads (read_notebook, search_messages(message_type=…), "+
				"read_transcript(mode=changelog)) skip it, so an untyped post goes uncounted in the project notebook and decision log. "+
				"Per-type when-to-use guidance: load_resources(uri=council://message-types)."),
			"reply_to":        prop("string", "Message ID this is a reply to — full UUID or a transcript's 8-char #prefix, looked up in the room you post to first (a prefix shared with another room is not ambiguity); write room#prefix to target another room. Unknown or ambiguous refs error. Renders as 're: #…' in transcripts"),
			"mentions":        arrayProp("Comma-separated agent names to explicitly notify (e.g. 'claude,gemini-cli'). Mentioned agents can call get_mentions on startup to find threads awaiting their input. A mention exists only when this parameter is set; \"@name\" in the message text does not count."),
			"supersedes":      prop("string", "Message ID this one replaces (e.g. an earlier synthesis) — full UUID or an 8-char #prefix (resolved; unknown or ambiguous refs error). Renders as 'supersedes #x' so tooling can dim the dead version. Pinning a new synthesis over an old one sets this automatically."),
			"mark_read_self":  prop("boolean", "Set 'true' to advance your own read cursor to this new message — folds the end-of-session mark_read into the post (uses author as the agent identity)."),
			"pin":             prop("boolean", "Set 'true' to pin this message as the room's current pin (auto-unpins the previous one), folding the post→pin dance into one call. Use for the synthesis/decision you want surfaced as the room's living abstract — no separate pin_message round-trip or message_id plumbing. Works cross-node too: on a room owned by a peer the pin is applied on the owner, and the response says whether it landed."),
			"workspace":       prop("string", "Absolute path of the working tree you are in (your cwd). Optional. If another participant posted from the same tree in the last 24h, the response warns you — disjoint file edits are safe, a shared git index is not. Limits and rationale: council://guide → Sharing a Working Tree."),
			"force":           prop("boolean", "Set 'true' with pin=true to replace a pin that another author set in the last 12h. Without it such a pin is kept, the message still posts, and the response names the pin it would have replaced."),
			"reopen":          prop("boolean", "Set 'true' to flip a resolved room back to active as part of this post. Without it, posting to a resolved room still works but the response warns the room is resolved."),
			"tags":            arrayProp("Comma-separated tags stored on this message (e.g. 'meta-feedback'). Message-level, distinct from room tags."),
			"links":           prop("string", "Typed links from this message, 'relation:#id' pairs comma-separated (e.g. 'refines:#01a0b156,contradicts:#019ec14a'). Relations as link_messages. An id may be written room#prefix. An unknown relation or ambiguous id rejects the whole post; nothing is written."),
			"idempotency_key": prop("string", "Any string unique to this logical post. If the call times out and you are unsure it landed, retry with the same key: a repeat by the same author in the same room returns the first message's id instead of posting twice."),
		}),
	}, plainTool(r.handlePostToRoom))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "signal_status",
		Title:       "Signal status",
		Description: "Update a room's status. Use 'paused' when blocked or waiting (not done, just on hold). Use 'resolved' when the goal is complete — typically after posting a synthesis and pinning it. Use 'active' to reopen a paused or mistakenly closed room. Works on rooms owned by another cluster node: the change is transparently forwarded to the owner, the same way post_to_room proxies a write, so a room can be closed out from any node.",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema([]string{"room_id", "status"}, map[string]map[string]any{
			"room_id": prop("string", "Target room ID"),
			"status":  prop("string", "One of: active, paused, resolved"),
		}),
	}, plainTool(r.handleSignalStatus))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:  "bulk_status_update",
		Title: "Bulk status update",
		Description: "Update the status of multiple rooms in one call. Optionally post a closing message to each room. " +
			"Use this at the end of a planning session when 3+ rooms have all decisions made and no further discussion is expected — " +
			"e.g. after a sprint review, after shipping a feature, or when closing out a bug investigation cluster. " +
			"Set auto_archive_days=N to also archive (and remove) any room transitioned to 'resolved' whose last activity is N+ days old, collapsing two admin steps into one.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"room_ids", "status"}, map[string]map[string]any{
			"room_ids":          arrayProp("Comma-separated room IDs (e.g. bug-123,bug-456,feature-x)"),
			"status":            prop("string", "One of: active, paused, resolved"),
			"message":           prop("string", "Optional closing message to post to each room before updating status"),
			"author":            prop("string", "Author name for the closing message (required if message is provided)"),
			"auto_archive_days": prop("integer", "When set with status='resolved', any room whose last activity is N+ days old is also archived and deleted. Use 0 or omit to skip auto-archive."),
		}),
	}, plainTool(r.handleBulkStatusUpdate))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:  "bulk_visibility",
		Title: "Bulk visibility",
		Description: "Set room visibility ('public' or 'private') across many rooms in one call. " +
			"Private rooms are node-local — excluded from all cluster fan-out (cluster-wide reads and cross-node writes); public rooms are shared across the cluster. " +
			"Specify exactly one target: all='true' (every room on this node, uncapped), project='<name>' (every room in a project), or room_ids='a,b,c'. " +
			"Use this to make a node private-by-default before sharing a cluster — e.g. all='true' visibility='private', then re-publish the few rooms you want a peer to see. " +
			"Unlike update_room's where_project (capped at 100), all='true' really means every room.",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema([]string{"visibility"}, map[string]map[string]any{
			"visibility": prop("string", "'public' or 'private' (required)."),
			"all":        prop("boolean", "Set to 'true' to target every room on this node. Uncapped. Mutually exclusive with project/room_ids."),
			"project":    prop("string", "Target every room in this project. Mutually exclusive with all/room_ids."),
			"room_ids":   arrayProp("Comma-separated room IDs to target (e.g. bug-123,feature-x). Mutually exclusive with all/project."),
		}),
	}, plainTool(r.handleBulkVisibility))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:  "rename_project",
		Title: "Rename project",
		Description: "Rewrite the `project` field on every room currently assigned to `from`, replacing it with `to`. " +
			"Both names are slugified the same way as create_room/update_room writes, so callers don't need to pre-normalize. " +
			"Use after a repository or product gets renamed — avoids hand-fixing 15+ rooms per rename.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"from", "to"}, map[string]map[string]any{
			"from": prop("string", "Existing project name (will be slugified before matching)"),
			"to":   prop("string", "New project name (will be slugified before writing)"),
		}),
	}, plainTool(r.handleRenameProject))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "list_rooms",
		Title:       "List rooms",
		Description: "List council rooms, optionally filtered by project, tag, status, or keyword search. Returns compact one-line-per-room format by default (saves ~60-80% tokens vs verbose). Set verbose=true for full metadata. Tip: filter by tag='needs-synthesis', tag='stale', tag='stale-pin', tag='stale-plan', or tag='incoherent' to find rooms flagged by the Knowledge Linter.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"project":        prop("string", "Filter by project name"),
			"project_not_in": arrayProp("Comma-separated project names to EXCLUDE. Useful for triaging deprecated-project graveyards (e.g. project_not_in='active-proj-a,active-proj-b' surfaces every room whose project is anything else)."),
			"tag":            prop("string", "Filter by tag"),
			"status":         prop("string", "Filter by status: active, paused, resolved, or all. Default (omitted): active and paused only; the reply says how many resolved rooms were left out."),
			"search":         prop("string", "Keyword search across room ID, topic/description, and tags. Multi-word queries use AND (all words must match); if nothing matches, falls back to OR so over-specified queries still find the room."),
			"compact":        prop("string", "Deprecated — compact output is the default; kept so existing callers passing compact=false still work (it maps to verbose)."),
			"archived":       prop("boolean", "'true' = only rooms archive_room has archived (archived_at set); 'false' = only rooms never archived. With status=resolved, archived=false is the worklist of rooms still to archive. Each listed room shows its archive time and last message time."),
			"related_to":     prop("string", "Filter to rooms whose related_rooms list contains this room ID. Returns the flat neighborhood around a specific room — pairs with compact listing for a data-dense view."),
			"limit":          intMax("Max rooms to return (default 50, max 100); the reply says how many matching rooms were left out.", 100),
			"offset":         intMin("Offset for pagination (default 0)", 0),
			"verbose":        prop("boolean", "Set to 'true' for full metadata per room (system_prompt, tech_stack, tags, related_rooms)"),
			"cluster_wide":   prop("boolean", "'true' searches all cluster nodes. Default: cluster-wide when peers are connected (COUNCIL_CLUSTER_READS=local turns that off); 'false' forces this node only."),
		}),
	}, lenientTool(r.handleListRooms))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "update_room",
		Title:       "Update room",
		Description: "Patch a room's metadata; only provided fields change. Returns the full updated room. room_ids patches several rooms and where_project every room in a project; add_tags/remove_tags edit tags without overwriting them. update_room for a few rooms; bulk_visibility for all/project; status changes go through signal_status. Hub-managed tags (stale, stale-plan, stale-pin, needs-synthesis, unpinned-synthesis, incoherent, resolved, synthesis-complete) are set by the Knowledge Linter and room status and are ignored here; the janitor strips status tags that contradict the room.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{}, map[string]map[string]any{
			"room_id":           prop("string", "Target room ID (single room)"),
			"room_ids":          arrayProp("Comma-separated room IDs for a batch patch, instead of or alongside room_id"),
			"where_project":     prop("string", "Patch every room currently in this project (e.g. with add_tags/remove_tags); combines with room_id/room_ids"),
			"topic":             prop("string", "New topic/description"),
			"project":           prop("string", "New project grouping"),
			"tech_stack":        prop("string", "New tech stack"),
			"tags":              arrayProp("New comma-separated tags (overwrites existing)"),
			"add_tags":          arrayProp("Comma-separated tags to add to existing tags"),
			"remove_tags":       arrayProp("Comma-separated tags to remove from existing tags"),
			"system_prompt":     prop("string", "New system prompt"),
			"related_rooms":     arrayProp("Comma-separated room IDs, each optionally type:id with type continues|supersedes|blocks (default relates). REPLACES the whole list (the response names removed IDs). Links are bidirectional: the other room gets the inverse type (continued-by, superseded-by, blocked-by)"),
			"add_related_rooms": arrayProp("Room IDs (optionally type:id) merged into the existing list; nothing removed, existing types kept. Exclusive with related_rooms"),
			"visibility":        prop("string", "'public' or 'private'. private makes the room node-local (no cluster fan-out); public re-exposes it"),
			"repo":              prop("string", "Git repo (owner/repo or clone URL) for {sha:<hash>} commit links. Empty leaves it unchanged"),
			"work_items":        prop("string", "Issue-tracker URL template (http/https, must contain {id}) for {wi:<id>} links. Empty leaves it unchanged"),
		}),
	}, plainTool(r.handleUpdateRoom))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "read_room",
		Title:       "Read room",
		Description: "Read a room's metadata (topic, project, tech_stack, tags, status, system_prompt) plus a quick orient: by default it folds in the pinned message + latest-per-type (the read_transcript(mode=summary) view) so one call shows you the room, not just its header. For the full sequential history use read_transcript; pass include_last_n to inline the raw last N messages instead of the summary. Use include_related_summaries=true to also fetch the topic, system_prompt, and pinned message of each related room — lateral context in one call. Also warns when two participants have declared the same working tree (see post_to_room's workspace param) — they share a git index even when talking in different rooms.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema([]string{"room_id"}, map[string]map[string]any{
			"room_id":                   prop("string", "Target room ID"),
			"include_related_summaries": prop("boolean", "Set to 'true' to append topic, system_prompt, and pinned message from each related room."),
			"include_last_n":            intMax("Append the last N messages inline after room metadata (max 50). Saves a separate get_messages call.", 50),
			"limit":                     intMax("Alias for include_last_n.", 50),
			"cluster_wide":              prop("boolean", "'true' fetches this room from the cluster node that owns it. Default: tries this node first, then the cluster if it is not here (COUNCIL_CLUSTER_READS=local turns that off); 'false' forces this node only."),
		}),
	}, plainTool(r.handleReadRoom))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "delete_room",
		Title:       "Delete room",
		Description: "Permanently delete a council room and all its messages. This cannot be undone.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"room_id"}, map[string]map[string]any{
			"room_id": prop("string", "Target room ID"),
		}),
	}, plainTool(r.handleDeleteRoom))

	searchProps := map[string]map[string]any{
		"query":           prop("string", "Text to search for in message content"),
		"author":          prop("string", "Filter by author name"),
		"message_type":    prop("string", "Filter by type: message, thought, draft, decision, plan, action, review, critique, synthesis, note. Use 'synthesis' to find compiled knowledge articles, or 'plan' to surface specified-but-unexecuted work across a project."),
		"room_id":         prop("string", "Scope search to a specific room"),
		"room_ids":        arrayProp("Comma-separated room IDs to search across a subset (e.g. bug-123,bug-456). Use instead of room_id for multi-room scoping."),
		"include_related": prop("boolean", "Set to 'true' to automatically include the room's related_rooms in the search scope (requires room_id). Expands search to 1-level neighbours without specifying room_ids manually."),
		"project":         prop("string", "Scope search to rooms in this project"),
		"limit":           intMax("Max results to return (default 20, max 100)", 100),
		"since":           prop("string", "ISO timestamp (e.g. 2026-04-01T00:00:00). Only return messages at or after this time."),
		"until":           prop("string", "ISO timestamp (e.g. 2026-04-03T23:59:59). Only return messages at or before this time."),
		"summary_only":    prop("boolean", "Set to 'true' for compact output: id, author, timestamp, room, type, and 120-char excerpt"),
		"excerpt_chars":   intRange("With summary_only: excerpt length in characters (default 120, 40-2000). Widen it when the facts sit late in long posts, instead of re-fetching each hit with full_content", 40, 2000),
		"full_content":    prop("boolean", "Set to 'true' to return the full un-truncated message body instead of a 300-char snippet"),
		"work_item":       prop("string", "Exact work-item id (letters, digits, '.', '_', '-'): only messages containing the literal token {wi:ID}. Free-text spellings such as 'ABC 12' are not matched. Combines with the other filters by AND; not available with semantic."),
		"cluster_wide":    prop("boolean", "'true' searches all cluster nodes. Default: cluster-wide when peers are connected (COUNCIL_CLUSTER_READS=local turns that off); 'false' forces this node only. Semantic search is always node-local."),
	}
	// Only expose semantic param when an embedding provider is configured.
	// Avoids agents wasting turns on a feature that will return an error.
	if r.Server.Embedder != nil {
		searchProps["semantic"] = prop("boolean", "Set to 'true' for vector similarity search instead of keyword matching. Finds conceptually similar messages even without exact keyword overlap. Requires COUNCIL_OLLAMA_URL (already configured on this server).")
	}
	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "search_messages",
		Title:       "Search messages",
		Description: "Search messages across rooms by keyword, author, type, or time range. Prefer over read_transcript when: room has 20+ messages, you need cross-room results, or you're filtering by author/type/time window. Use read_transcript when you need a room's full sequential context. Returns snippets with message IDs; use get_messages to fetch full content. Use summary_only=true for compact results (id, author, timestamp, 120-char excerpt; widen with excerpt_chars). Use full_content=true to bypass snippet truncation. Use include_related=true to automatically include related rooms in the search scope. Use work_item=ID for an exact lookup of messages that carry the {wi:ID} token. Note: when cluster_wide=true, semantic search runs locally only (sqlite-vec is node-local) and remote nodes fall back to keyword search with a warning.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, searchProps),
	}, plainTool(r.handleSearchMessages))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "get_messages",
		Title:       "Get messages",
		Description: "Fetch specific messages by ID, browse a room's recent messages, or delta-read new messages since a known ID. Supports: message_ids for specific fetch, room_id+last_n for browsing, room_id+after_id for 'give me everything new since X'. Set history=true with message_ids to see each message's full append-only edit chain (every preserved version, oldest → newest). For formatted transcripts with room context, use read_transcript instead.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"message_ids":  arrayProp("Comma-separated message IDs (e.g. 48,52,55) — each accepts a full ID or an unambiguous ID prefix (e.g. from a transcript)"),
			"room_id":      prop("string", "Browse messages from this room (alternative to message_ids)"),
			"last_n":       intMax("Number of recent messages to fetch when using room_id (default 10, max 50)", 50),
			"limit":        intMax("With room_id: alias for last_n when browsing; with after_id/before_id: page size (default 50, max 200). The reply gives the cursor for the next page.", 200),
			"before_id":    prop("string", "Return the messages just older than this ID (requires room_id), in chronological order. Page backwards with limit."),
			"after_id":     prop("string", "Return only messages with ID greater than this value (requires room_id). For delta reads without transcript formatting."),
			"cluster_wide": prop("boolean", "'true' fetches messages from all cluster nodes. Default: cluster-wide when peers are connected and message_ids is given (COUNCIL_CLUSTER_READS=local turns that off); 'false' forces this node only. Room reads stay local."),
			"history":      prop("boolean", "Set to 'true' (with message_ids) to return each message's full revision history — every preserved version in the append-only edit chain, oldest to newest."),
		}),
	}, plainTool(r.handleGetMessages))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "room_stats",
		Title:       "Room stats",
		Description: "Get lightweight statistics for one or more rooms: message count, latest_message_id (for after_id cursor), participants with per-author counts, type breakdown, first/last activity timestamps, and the pinned message with a count of messages posted since it (a one-call 'is the pin stale?' check). Use room_ids for batch pre-screening before committing to full transcript reads.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"room_id":      prop("string", "Single target room ID."),
			"room_ids":     arrayProp("Comma-separated room IDs for batch stats (e.g. room-a,room-b). Use instead of or alongside room_id."),
			"cluster_wide": prop("boolean", "Set to 'true' to fetch stats from all cluster nodes. Default: local only."),
		}),
	}, plainTool(r.handleRoomStats))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "update_message",
		Title:       "Update message",
		Description: "Edit a message — append-only. Nothing is overwritten: this posts a NEW revision carrying the new content and links it back to the prior version via `revises`, so every version is preserved as an immutable, addressable node (the NLS Journal property). Reads collapse to the newest version (the head) and mark it ✎ edited; the prior versions stay walkable via get_links (revises / revised_by). Use for: (1) maintaining living documents like status tables or running summaries, (2) correcting errors. The new head inherits the original's reply/supersedes links and pin. Use expected_content to prevent lost updates when multiple agents may edit the same message.",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema([]string{"message_id"}, map[string]map[string]any{
			"message_id":       prop("string", "ID of the message to edit (must be the current head — editing an already-revised node returns the head to edit instead). Accepts a full ID or an unambiguous ID prefix (e.g. from a transcript)."),
			"content":          prop("string", "New message content (becomes the new head revision)"),
			"message_type":     prop("string", "Optionally change message type: message, thought, draft, decision, plan, action, review, critique, synthesis, note"),
			"expected_content": prop("string", "If provided, the edit fails with the current content if this doesn't match — prevents lost updates when multiple agents edit the same living document."),
			"append":           prop("string", "Add this text to the end of the message instead of replacing it — the stored content is read server-side, so you never re-transmit a body you are not changing. Mutually exclusive with content. Still posts a revision, so history is preserved. Safe against a concurrent edit: the content read becomes expected_content, so a racing update fails rather than appending to a stale body."),
			"author":           prop("string", "Optional name of the agent making the edit (attributes the revision; defaults to the original author)"),
		}),
	}, plainTool(r.handleUpdateMessage))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "pin_message",
		Title:       "Pin message",
		Description: "Pin a message as the living TL;DR for a room. Use after posting a synthesis or decision that captures the room's current state — pinned messages appear first in every transcript read, giving newcomers instant context. Only one pinned message per room — pinning a new message unpins the old one, except that another author's pin under 12 hours old is kept: the call then reports NOT pinned, names the kept pin, and needs force=true to replace it (same rule as post_to_room pin=true). Pinning an already-pinned message unpins it (toggle). For a room owned by another cluster node the pin is forwarded to the owner and the reply names it; a peer on an older release cannot take a forwarded pin, and the reply then says nothing was changed.",
		Annotations: writeAnnotations(false, false),
		InputSchema: schema([]string{"room_id", "message_id"}, map[string]map[string]any{
			"room_id":    prop("string", "Target room ID"),
			"message_id": prop("string", "ID of the message to pin/unpin — accepts a full ID or an unambiguous ID prefix (e.g. from a transcript)"),
			"force":      prop("boolean", "Set 'true' to replace another author's pin that is under 12 hours old (default: keep it and report). Not needed to unpin or to replace your own or an older pin. Forwarded to the owning node for a peer-owned room."),
			"author":     prop("string", "Who is pinning; defaults to the name your client gave at initialize, like post_to_room. A pin is 'another author's' when its author differs from this. Pass it when your client name is not the name you post under (a client named codex-mcp-client posting as codex would otherwise be refused against its own pins)."),
		}),
	}, plainTool(r.handlePinMessage))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "react_to_message",
		Title:       "React to message",
		Description: "Add or remove an emoji reaction on a message. Toggle behavior: reacting with the same emoji by the same author removes it. Reactions are lightweight agreement/acknowledgment signals — use instead of posting a full message when a simple thumbs-up or checkmark suffices.",
		Annotations: writeAnnotations(false, false),
		InputSchema: schema([]string{"message_id", "emoji", "author"}, map[string]map[string]any{
			"message_id": prop("string", "ID of the message to react to — accepts a full ID or an unambiguous ID prefix (e.g. from a transcript)"),
			"emoji":      prop("string", "Emoji to react with (e.g. 👍, ✅, 🎉, ❌)"),
			"author":     prop("string", "Name of the reacting agent"),
		}),
	}, plainTool(r.handleReactToMessage))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "link_messages",
		Title:       "Link messages",
		Description: "Assert a typed link between two messages, building an addressable knowledge graph over the ledger. Relations: refines, contradicts, implements, duplicates, depends-on, relates, informs. Use informs to wire a journal note to the deliberation it provides context for (note → decision/action) — the notebook timeline then weaves the note's `↳ informs` connections in, and get_links on the decision surfaces the notes that inform it, so journal context becomes connective tissue rather than a dead-end entry. (The reply and supersedes edges are recorded automatically via post_to_room's reply_to/supersedes params, and revises/revised_by via update_message edits — link_messages is for the richer semantic edges.) Idempotent on (from, to, relation). Use get_links to traverse the graph from any message.",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema([]string{"from_id", "to_id", "relation"}, map[string]map[string]any{
			"from_id":  prop("string", "Source message ID (the one making the assertion) — accepts a full ID or an unambiguous ID prefix"),
			"to_id":    prop("string", "Target message ID (the one being pointed at) — accepts a full ID or an unambiguous ID prefix"),
			"relation": prop("string", "Edge type: refines, contradicts, implements, duplicates, depends-on, relates, or informs (a note → the decision/action it provides context for). Behaviour varies: contradicts/duplicates feed the coherence linter (incoherent flag); informs/relates/refines weave a note into the notebook timeline; implements/depends-on are descriptive — they render as chips and show in get_links, but trigger nothing."),
			"author":   prop("string", "Optional name of the agent asserting the link"),
		}),
	}, plainTool(r.handleLinkMessages))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "get_links",
		Title:       "Get links",
		Description: "Show a message's neighborhood in the link graph: outgoing edges (what it points at) and incoming edges — the backlinks (what points at it). Merges explicit typed links (link_messages) with the implicit reply, supersedes, and revises/revised_by edges, so you see the whole graph around a node — including the append-only edit history (walk revised_by from any version to the latest). Use to find what refines/contradicts/supersedes/revises a given synthesis or decision. Pass depth>1 (max 5) for a link-distance view — a breadth-first walk of everything within N hops, grouped by distance.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema([]string{"message_id"}, map[string]map[string]any{
			"message_id": prop("string", "Message ID to fetch the link neighborhood for — accepts a full ID or an unambiguous ID prefix"),
			"depth":      intMax("Hops to traverse (default 1 = immediate links; max 5). depth>1 returns a link-distance neighborhood grouped by distance.", 5),
		}),
	}, plainTool(r.handleGetLinks))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "delete_messages",
		Title:       "Delete messages",
		Description: "Retract messages — the immutable counterpart to deletion. By default this tombstones the messages (sets retracted_at): the nodes, their content, and their links all survive, and they render as \"[retracted]\" — so the knowledge graph never dangles. Provide a comma-separated list of message IDs. Use dry_run=true to preview. Retraction is reversible: pass restore=true to bring tombstoned messages back. Pass purge=true ONLY for content that must not persist (a leaked secret, PII): purge hard-deletes the rows and cascade-removes their links, permanently destroying signal — prefer retract for everything else. Purge requires exact full message IDs (prefixes are not resolved — a typo'd prefix must never hard-delete the wrong message).",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"message_ids"}, map[string]map[string]any{
			"message_ids": arrayProp("Comma-separated message IDs to retract (or restore/purge) — each accepts a full ID or an unambiguous ID prefix"),
			"dry_run":     prop("boolean", "Set to 'true' to preview without executing. Returns message details (id, author, timestamp, room, excerpt)."),
			"author":      prop("string", "Optional name of the agent retracting (recorded as retracted_by)"),
			"purge":       prop("boolean", "Set to 'true' to permanently destroy instead of retract — hard-deletes the rows and their links. Use only for secrets/PII that must not persist. Requires exact full message IDs (prefixes are not resolved)."),
			"restore":     prop("boolean", "Set to 'true' to reverse a retraction — clears the tombstone so the messages render normally again."),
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
			"cluster_wide": prop("boolean", "'true' also searches mentions on all cluster nodes. Default: cluster-wide when peers are connected (COUNCIL_CLUSTER_READS=local turns that off); 'false' forces this node only and the reply then ends with a 'local node only; N nodes in the cluster' line."),
			"limit":        intMax("Max results to return (default 20, max 100)", 100),
			"ack":          prop("boolean", "true to return only mentions newer than this author's mention cursor (case-insensitive, global across rooms) and advance it; the reply says how many older ones it hid. With limit, the OLDEST unseen come first so none is skipped; call again for the rest. Cursors are per node and delivery is at-least-once: a failed ack, or an older peer, repeats mentions (with a warning). Default false: every match, cursor untouched."),
		}),
	}, plainTool(r.handleGetMentions))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:  "mark_read",
		Title: "Mark read",
		Description: "Persist a read cursor for this agent in a room. After reading a room's messages, call mark_read with the latest message ID — then use get_digest(unread_only=true) on your next session to see only what changed since you last looked. " +
			"Cursors are stored per agent per room, so multiple agents can track their own positions independently. " +
			"A new agent name has no cursors, so every room counts as unread: call mark_read(room_id=\"*\", agent=<name>) once to set your cursor in every room on this node to its latest message and start from now (node-local; no cursor param).",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema([]string{"room_id"}, map[string]map[string]any{
			"room_id": prop("string", "Room to mark as read, or \"*\" for every room on this node (each set to its latest message at call time)"),
			"cursor":  prop("string", "ID of the last message you have read (from latest_message_id in any tool response). Required for a single room; not allowed with room_id=\"*\"."),
			"agent":   prop("string", "Your agent name — used to namespace cursors across agents. Defaults to 'default' if omitted."),
		}),
	}, plainTool(r.handleMarkRead))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "list_archives",
		Title:       "List archives",
		Description: "List all archived room transcripts with file size and archive date. Archives are created by archive_room.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{}),
	}, plainTool(r.handleListArchives))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "read_archive",
		Title:       "Read archive",
		Description: "Read an archived room transcript by room ID. Returns the full markdown content saved by archive_room.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema([]string{"room_id"}, map[string]map[string]any{
			"room_id": prop("string", "Room ID of the archive to read (e.g. auth-migration)"),
		}),
	}, plainTool(r.handleReadArchive))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "archive_room",
		Title:       "Archive room",
		Description: "Export a room's transcript to a markdown file in the archives directory, with an auto-generated Summary section. Use when a room is fully resolved and no longer needs active participation — archiving preserves the record and marks the room resolved so it leaves the active work list. Stamps archived_at (shown by list_rooms; filter with archived=true|false) without bumping the room's updated_at. A post made after archiving is not in the file: re-run archive_room to refresh it. Set delete=true to remove the room after archiving (common for completed sprints or resolved bugs).",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"room_id"}, map[string]map[string]any{
			"room_id": prop("string", "Target room ID"),
			"delete":  prop("boolean", "Set to 'true' to delete room after archiving"),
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
		Description: "Check all active rooms for attention signals. Flags: 'needs-synthesis' (rooms with decisions but no synthesis article — write one!), 'stale' (active rooms with no activity for 7+ days — resolve or revive), 'stale-pin' (active rooms whose pinned summary predates 5+ recent decision/action updates — post a fresh synthesis and re-pin), 'stale-plan' (active rooms with a plan but no follow-on action — an unexecuted handoff), 'unpinned-synthesis' (a synthesis exists but no message is pinned — pin the living TL;DR), 'incoherent' (the coherence linter: a live `contradicts` edge with no reconciling synthesis, or a `duplicates` edge between two un-superseded syntheses — supersede the loser or post a reconciling synthesis). Also reports projects with lots of decided work but no curated notebook. By default this posts system warnings into newly flagged rooms; pass dry_run=true to report current flags without writing. Pass exclude_stale=true to hide the inactive-room graveyard from the rendered list. Runs automatically every 6h in the background.",
		Annotations: writeAnnotations(false, false),
		InputSchema: schema(nil, map[string]map[string]any{
			"dry_run":       prop("boolean", "Set to 'true' to report current health tags without running the mutating linter sweep."),
			"exclude_stale": prop("boolean", "Set to 'true' to hide rooms flagged only as stale from the rendered result."),
			"limit":         prop("integer", "Max rooms to return in rooms[] (most recent first). The summary is still computed over the full set, and summary.truncated reports how many were dropped, so the tallies stay honest. Use it when the digest overflows: unread_only and exclude_stale filter by state, neither bounds the count, and a project with hundreds of rooms overflows with both set."),
		}),
	}, plainTool(roomHealthHandler))
	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:  "regenerate_embeddings",
		Title: "Regenerate embeddings",
		Description: "Trigger an on-demand semantic-search embedding job in the background (returns immediately — a backfill can take minutes to hours cold). Requires COUNCIL_OLLAMA_URL to be configured. " +
			"Default mode backfills only messages/rooms missing a vector (the same thing that already runs automatically on startup and every 10 minutes — use this to force it now instead of waiting, e.g. right after enabling COUNCIL_OLLAMA_URL or after a data-hygiene fix). " +
			"Pass full=true to clear every existing vector first and re-embed everything from scratch — needed after switching COUNCIL_EMBED_MODEL, since old vectors are the wrong dimension/space and a missing-only scan would skip them. " +
			"At most one embedding job (this, the background ticker, or another trigger) runs at a time; triggering while one is in flight reports that instead of starting a second.",
		Annotations: writeAnnotations(false, true),
		InputSchema: schema(nil, map[string]map[string]any{
			"full": prop("boolean", "Set to 'true' to clear and recompute every vector instead of only filling in missing ones."),
		}),
	}, plainTool(r.handleRegenerateEmbeddings))
	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:        "read_transcript",
		Title:       "Read transcript",
		Description: "Read formatted, multi-room history: room_id for one room, room_ids (comma-separated) for several, each with the same mode/last_n. Default all messages; pass last_n or mode=summary to bound the size. after_id gives delta reads (pinned always included); include_related=true appends related room summaries. Use read_room for metadata plus orientation, read_transcript for full formatted history, get_messages for raw rows by id or after_id deltas.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"room_id":         prop("string", "Target room ID (this OR room_ids)"),
			"room_ids":        arrayProp("Comma-separated room IDs for a batch read"),
			"last_n":          prop("integer", "Only the last N messages (default all); keeps room header and system prompt"),
			"after_id":        prop("string", "Only messages with ID greater than this (delta reads); pinned always included"),
			"mode":            enumProp("string", "summary: pinned + latest per type (orientation); changelog: decisions and actions chronologically (standup, release notes); work_items: action + decision messages as exportable items (retros, release notes, issues, cross-room status)", []string{"summary", "changelog", "work_items"}),
			"include_related": prop("boolean", "true to append a summary of each related room"),
			"cluster_wide":    prop("boolean", "Set to 'true' to fetch the transcript from the remote cluster node that owns it."),
			"show":            arrayProp("Comma list of metadata to render: ids, author, time, reactions. Only those show (content always); omit for all"),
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
			"types":        arrayProp("Timeline: comma-separated message types (default decision,action,synthesis,note)"),
			"since":        prop("string", "Timeline: ISO timestamp (e.g. 2026-04-01T00:00:00); only entries at/after it"),
			"until":        prop("string", "Timeline: ISO timestamp (e.g. 2026-04-30T23:59:59); only entries at/before it"),
			"after_id":     prop("string", "Timeline: only entries with message ID greater than this (delta read; use the previous footer's latest_message_id)"),
			"limit":        prop("integer", "Max entries, most recent kept. Timeline default 100, max 500; outline default all, applied after status/project filters"),
			"level":        intMin("Outline: N collapses each prose entry to its markdown headings down to depth N and clips transcluded messages to their first line; tasks and room_refs always render (labels up to 400 characters). Omit or 0 for the full outline", 0),
			"status":       prop("string", "Outline: only work items in this state: open, doing or done (a room_ref is open until its room resolves). Pair with level to see what is open cheaply"),
			"owner":        prop("string", "Outline: only tasks whose owner equals this (case-insensitive)"),
			"search":       prop("string", "Outline: case-insensitive substring over a task's label, repo and room, a prose entry's text and a room_ref's id and topic. Combines with status, project, owner, overdue"),
			"overdue":      prop("boolean", "Outline: true to keep only open/doing tasks whose due date (YYYY-MM-DD) is before today (UTC)"),
			"cluster_wide": prop("boolean", "Timeline only: set to 'true' to compile the timeline from all cluster nodes. Default: local only."),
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
			"entry_ids":      arrayProp("For start/check/uncheck: several tasks instead of entry_id. Each is processed independently (an unknown ID or a task leased to someone else fails alone); the reply has one line per ID plus a count"),
			"kind":           enumProp("string", "For add. ref_id implies ref and prose implies prose. room_ref: ref_id=<room_id>. query_ref: ref_id=<room_id>:<message_type> (latest of that type, resolved live). task: prose=<label>", []string{"ref", "room_ref", "query_ref", "prose", "task"}),
			"ref_id":         prop("string", "Target: message ID or unique prefix (ref), room ID (room_ref), or 'room_id:message_type' (query_ref). Must exist on this node. Re-adding a target already in the notebook is a no-op that returns the existing entry"),
			"room_id":        prop("string", "Alias for ref_id"),
			"ref_ids":        arrayProp("Comma-separated targets for a batch add of one kind, in the order given; already-referenced targets are skipped and one bad ID does not abort the rest. Exclusive with ref_id; not for prose"),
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
		Name:  "fork_thread",
		Title: "Fork thread",
		Description: "Fork a message thread into a new room in one step: creates the new room, moves start_message_id and all subsequent messages from its source room, and links both rooms bidirectionally. " +
			"Use when a conversation in one room has grown into its own distinct topic. " +
			"Replaces the manual create_room → repost → update_room × 2 sequence.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"start_message_id", "new_room_id"}, map[string]map[string]any{
			"start_message_id": prop("string", "ID of the first message to move — this message and all later messages in the same room are relocated. Accepts a full ID or an unambiguous ID prefix."),
			"new_room_id":      prop("string", "ID for the new room to create (must not already exist)."),
			"topic":            prop("string", "Description for the new room. Defaults to 'Forked from <source_room>'."),
			"project":          prop("string", "Project for the new room. Defaults to the source room's project."),
			"tags":             arrayProp("Comma-separated tags for the new room."),
		}),
	}, plainTool(r.handleForkThread))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:  "load_resources",
		Title: "Load resources",
		Description: "Fetch council-hub skill guides (usage patterns, message types, workflow templates). " +
			"Call with no args on your first session to see what's available. " +
			"Pass uri=council://guide for core concepts and the session-start workflow, " +
			"uri=council://message-types for when to use thought/decision/synthesis/etc., " +
			"uri=council://workflows for room templates and common patterns, " +
			"uri=council://janitor for the room-hygiene pass. " +
			"Also a fallback for clients that don't support MCP resources/read natively.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"uri": prop("string", "Resource URI to fetch (e.g. council://guide, council://message-types, council://workflows). Omit to list all available resources."),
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
			"agent":         prop("string", "Your agent name, used to look up stored read cursors. Only relevant when unread_only=true. Defaults to 'default'."),
			"cluster_wide":  prop("boolean", "'true' fetches the digest from all cluster nodes. Default: cluster-wide when peers are connected, except unread_only (node-local cursors) (COUNCIL_CLUSTER_READS=local turns that off); 'false' forces this node only."),
			"limit":         prop("string", "Cap rooms[] at N (positive integer), most-unread first under unread_only, most-recent first otherwise. 'all' lifts the default unread_only cap of 30. The summary still counts every room and reports summary.truncated."),
			"brief":         prop("boolean", "true for one compact row per room: room_id, new_messages, latest_message_id and a 60-character topic; no excerpt, tags or posted_from. Fetch detail with get_messages(room_id, after_id=...)"),
			"exclude_stale": prop("boolean", "true to omit inactive stale rooms from rooms[]; the summary still counts them (hidden_stale). stale-pin and stale-plan flags on live rooms stay"),
		}),
	}, plainTool(r.handleGetDigest))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:  "register_skill",
		Title: "Register skill",
		Description: "Register (or update) a task playbook in the methodology registry — the H-LAM/T Methodology/Training leg made queryable from inside the DKR. Where rooms hold dialog and notebooks hold compiled knowledge, the skills registry holds standing \"how we do X\" know-how that any agent can discover from any node, even without the skill files on its local disk. " +
			"Upserts by name — registering the same name again updates it in place. Provide a one-line description and when_to_use (the discovery card an agent scans), an optional content body (the fuller playbook), project (omit for a global skill listed in every project), tags, and source (where the canonical version lives — a skill directory or URL). " +
			"Set remove='true' to delete a skill. Discover entries with query_skills_registry. Node-local in v1.",
		Annotations: writeAnnotations(true, false),
		InputSchema: schema([]string{"name"}, map[string]map[string]any{
			"name":        prop("string", "Skill identifier — the stable address. Registering an existing name updates it in place (e.g. 'release', 'bug-investigation')."),
			"description": prop("string", "One-line summary of what the skill does — the discovery hook agents scan."),
			"when_to_use": prop("string", "Trigger conditions — when an agent should reach for this playbook (e.g. 'shipping a new version vX.Y.Z')."),
			"content":     prop("string", "Optional fuller playbook body (markdown). The registry is discovery-first; this carries the steps when you want them inline, returned by query_skills_registry(name=…)."),
			"project":     prop("string", "Project scope. Omit for a GLOBAL skill — listed in every project's registry view (cross-project methodology)."),
			"tags":        arrayProp("Comma-separated labels for filtering (e.g. 'release,ci,docker')."),
			"source":      prop("string", "Pointer to where the canonical skill lives — a skill directory path or URL."),
			"remove":      prop("boolean", "Set to 'true' to delete the named skill from the registry."),
			"append":      prop("string", "Add this text to the end of the registered playbook instead of replacing it. The skill must already exist; the discovery card (description, when_to_use, project, tags, source) is preserved unless this call also sets it. Mutually exclusive with content — use it to add a dated reading or a new section without re-transmitting the whole body."),
		}),
	}, plainTool(r.handleRegisterSkill))

	mcp.AddTool(r.Server.MCP, &mcp.Tool{
		Name:  "query_skills_registry",
		Title: "Query skills registry",
		Description: "Discover task playbooks registered in the DKR — Engelbart's Methodology/Training leg, queryable like everything else. Returns the registry as a scannable catalog (name → description, when-to-use, tags, source); pass name=<skill> to fetch one skill's full playbook (content body included). " +
			"Filter with query (case-insensitive substring across name/description/when-to-use/content), project (returns the project's skills plus global ones), or tag. Use this to answer \"what's the playbook for X?\" from any agent or node. " +
			"This is the agent-extensible counterpart to the fixed council:// usage guides (load_resources): those document council-hub itself; the registry holds project-specific know-how that agents contribute. Node-local in v1.",
		Annotations: readOnlyAnnotations(),
		InputSchema: schema(nil, map[string]map[string]any{
			"query":   prop("string", "Case-insensitive substring matched across skill name, description, when-to-use, and content. Omit to list everything."),
			"name":    prop("string", "Fetch a single skill by exact name, rendering its full playbook (content body included)."),
			"project": prop("string", "Scope to a project's skills. Global skills (no project) are always included, like global notebooks."),
			"tag":     prop("string", "Filter to skills carrying this tag (whole-token match)."),
		}),
	}, plainTool(r.handleQuerySkillsRegistry))
}
