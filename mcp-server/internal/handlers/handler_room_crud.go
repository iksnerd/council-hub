package handlers

import (
	"context"
	"fmt"
	"strings"

	"council-hub/internal/council"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// CreateRoomInput represents the parameters for creating a room.
type CreateRoomInput struct {
	ID string `json:"id"`
	// RoomID is an accepted alias for ID. Every room-*scoped* tool spells this
	// room_id, so room_id is what an agent carries over from the neighbouring
	// call it just made — which is how most agents learn a parameter name.
	// Filed six times in two days before the alias existed (#01a0b156).
	RoomID       string `json:"room_id"`
	Template     string `json:"template"`
	Topic        string `json:"topic"`
	Project      string `json:"project"`
	TechStack    string `json:"tech_stack"`
	Tags         string `json:"tags"`
	SystemPrompt string `json:"system_prompt"`
	RelatedRooms string `json:"related_rooms"`
	Visibility   string `json:"visibility"`
	Repo         string `json:"repo"`
	WorkItems    string `json:"work_items"`
	// DryRun previews a create — the same similar-rooms/peer-project checks,
	// with nothing written — instead of committing it. See handleCreateRoom.
	DryRun string `json:"dry_run"`
}

// GetOrCreateRoomInput represents the parameters for upserting a room.
type GetOrCreateRoomInput struct {
	ID string `json:"id"`
	// RoomID is an accepted alias for ID. See CreateRoomInput.RoomID.
	RoomID       string `json:"room_id"`
	Topic        string `json:"topic"`
	Project      string `json:"project"`
	TechStack    string `json:"tech_stack"`
	Tags         string `json:"tags"`
	SystemPrompt string `json:"system_prompt"`
	RelatedRooms string `json:"related_rooms"`
	Visibility   string `json:"visibility"`
	Repo         string `json:"repo"`
	WorkItems    string `json:"work_items"`
	LastN        string `json:"last_n"`
	// DryRun previews a create or backfill — the same similar-rooms checks and
	// backfill-candidate list, with nothing written — instead of committing it.
	// See handleGetOrCreateRoom.
	DryRun string `json:"dry_run"`
}

// UpdateRoomInput represents the parameters for updating a room's metadata.
type UpdateRoomInput struct {
	RoomID       string `json:"room_id"`
	RoomIDs      string `json:"room_ids"`
	WhereProject string `json:"where_project"`
	Topic        string `json:"topic"`
	Project      string `json:"project"`
	TechStack    string `json:"tech_stack"`
	Tags         string `json:"tags"`
	AddTags      string `json:"add_tags"`
	RemoveTags   string `json:"remove_tags"`
	SystemPrompt string `json:"system_prompt"`
	RelatedRooms string `json:"related_rooms"`
	// AddRelatedRooms merges into the existing list instead of replacing it.
	AddRelatedRooms string `json:"add_related_rooms"`
	Visibility      string `json:"visibility"`
	Repo            string `json:"repo"`
	WorkItems       string `json:"work_items"`
}

// ReadRoomInput represents the parameters for reading a room's metadata.
type ReadRoomInput struct {
	RoomID                  string     `json:"room_id"`
	ClusterWide             StringBool `json:"cluster_wide"`
	IncludeRelatedSummaries string     `json:"include_related_summaries"`
	IncludeLastN            string     `json:"include_last_n"`
	Limit                   string     `json:"limit"` // alias for include_last_n
}

// DeleteRoomInput represents the parameters for deleting a room.
type DeleteRoomInput struct {
	RoomID string `json:"room_id"`
}

// managedTagsNote is appended to a room tool's reply when hub-managed tags were
// dropped from the caller's input.
func managedTagsNote(removed []string) string {
	return "\nNote: ignored hub-managed tag(s) " + strings.Join(removed, ", ") +
		". The Knowledge Linter and room status own these; they cannot be set by hand."
}

// appendNote adds note to the text of a room tool's result.
func appendNote(res *mcp.CallToolResult, out ToolOutput, err error, note string) (*mcp.CallToolResult, ToolOutput, error) {
	if err != nil || note == "" || res == nil {
		return res, out, err
	}
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			tc.Text += note
			break
		}
	}
	out.Message += note
	return res, out, err
}

func (r *Registry) handleCreateRoom(ctx context.Context, req *mcp.CallToolRequest, args CreateRoomInput) (*mcp.CallToolResult, ToolOutput, error) {
	note := ""
	if clean, removed := council.StripManagedTags(args.Tags); len(removed) > 0 {
		args.Tags, note = clean, managedTagsNote(removed)
	}
	res, out, err := r.createRoom(ctx, req, args)
	return appendNote(res, out, err, note)
}

func (r *Registry) createRoom(ctx context.Context, req *mcp.CallToolRequest, args CreateRoomInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	roomID, aerr := resolveAlias(args.ID, "id", args.RoomID, "room_id")
	if aerr != nil {
		return msg("Error: " + aerr.Error())
	}
	args.ID = roomID

	if args.ID == "" {
		return msg("Error: id is required (room_id is accepted as an alias).")
	}
	if err := validateSize("id", args.ID, maxIDLen); err != nil {
		return msg("Error: " + err.Error())
	}
	if err := validateRoomMetadata(args.Topic, args.Project, args.TechStack, args.Tags, args.SystemPrompt); err != nil {
		return msg("Error: " + err.Error())
	}
	if err := validateWorkItems(args.WorkItems); err != nil {
		return msg("Error: " + err.Error())
	}

	// Apply template defaults (explicit user args take precedence)
	if args.Template != "" {
		tpl, ok := roomTemplates[args.Template]
		if !ok {
			return msg(fmt.Sprintf("Error: unknown template '%s'. Available: %s",
				args.Template, strings.Join(templateNames(), ", ")))
		}
		if args.Topic == "" {
			args.Topic = tpl.Topic
		}
		if args.Tags == "" {
			args.Tags = tpl.Tags
		}
		if args.TechStack == "" {
			args.TechStack = tpl.TechStack
		}
		if args.SystemPrompt == "" {
			args.SystemPrompt = tpl.SystemPrompt
		}
	}

	// Pre-check existence — create_room does nothing if the room already exists
	// (get_or_create_room is the upsert-with-backfill variant).
	if _, getErr := r.Server.GetRoom(args.ID); getErr == nil {
		return msg(fmt.Sprintf("Room '%s' already exists — create_room does nothing on a name clash. Use get_or_create_room to view/backfill it, update_room to change its metadata, or post_to_room to participate.", args.ID))
	}

	// Z1 conflict guard: the room doesn't exist locally, but if a public peer owns
	// the same ID, refuse to create a local shadow — name the owner instead.
	if owner, lerr := r.locateRoomOwner(args.ID); lerr == nil && owner != "" {
		return msg(fmt.Sprintf("Error: room '%s' already exists on cluster node '%s'. Use post_to_room to participate in it, read_room(cluster_wide=true) to view it, or choose a different id.", args.ID, owner))
	}

	// dry_run: the same similar-rooms/peer-project preview a real create would
	// show, with nothing written — so the caller sees a duplicate before it
	// exists, not after. See #01a09b1e.
	if args.DryRun == "true" {
		var b strings.Builder
		fmt.Fprintf(&b, "**Would create** room '%s'. Nothing written — remove dry_run to actually create it.\n", args.ID)
		writeCreateRoomInfoLines(&b, args)
		r.appendSimilarRooms(&b, args.ID, args.Topic, args.Project, args.Tags)
		b.WriteString(r.peerProjectRoomsNote(args.Project, args.ID))
		return msg(b.String())
	}

	if err := r.Server.CreateRoom(args.ID, args.Topic, args.Project, args.TechStack, args.Tags, args.SystemPrompt, args.RelatedRooms); err != nil {
		r.Server.Logger.Error("Failed to create room", "id", args.ID, "error", err)
		return nil, ToolOutput{}, err
	}

	// Apply visibility (defaults to public at the DB level; only act on private).
	if args.Visibility != "" {
		if err := r.Server.SetVisibility(args.ID, args.Visibility); err != nil {
			r.Server.Logger.Error("Failed to set room visibility", "id", args.ID, "error", err)
		}
	}

	// Apply repo (used for {sha:...} commit-link resolution at render time).
	if args.Repo != "" {
		if err := r.Server.SetRepo(args.ID, args.Repo); err != nil {
			r.Server.Logger.Error("Failed to set room repo", "id", args.ID, "error", err)
		}
	}
	if args.WorkItems != "" {
		if err := r.Server.SetWorkItems(args.ID, args.WorkItems); err != nil {
			r.Server.Logger.Error("Failed to set room work_items", "id", args.ID, "error", err)
		}
	}

	// Post initial message for new rooms created from a template
	if args.Template != "" {
		tpl := roomTemplates[args.Template]
		if tpl.InitialMsg != "" {
			r.Server.PostMessage(args.ID, "system", tpl.InitialMsg, "thought", "") //nolint:errcheck
		}
	}

	r.Server.Logger.Info("Room created", "id", args.ID, "project", args.Project, "topic", args.Topic)

	var b strings.Builder
	fmt.Fprintf(&b, "Room '%s' created.\n", args.ID)
	writeCreateRoomInfoLines(&b, args)
	b.WriteString(r.danglingRelatedWarning(args.RelatedRooms))
	if args.Repo == "" {
		b.WriteString(noRepoNoteText)
	}

	// Advisory duplicate check — never blocks creation.
	r.appendSimilarRooms(&b, args.ID, args.Topic, args.Project, args.Tags)
	// The same check one level out: rooms this project already has on peers,
	// which a node-local create cannot see. See peerProjectRoomsNote.
	b.WriteString(r.peerProjectRoomsNote(args.Project, args.ID))

	return msg(b.String())
}

// noRepoNoteText is appended when a room is created without a repo, so the caller
// learns {sha:...} refs will not link until one is set.
const noRepoNoteText = "\nNote: no repo is set on this room, so {sha:...} refs will not link to commits. Set one with update_room(repo=\"owner/name\").\n"

// roomNotFoundMessage is the post_to_room miss: the closest room ids on this
// node, then how to create the room (get_or_create_room) or look for it. When
// peersNote is set the room may live on a disconnected peer, so that replaces
// the invitation to create it.
func roomNotFoundMessage(srv *council.Server, roomID, peersNote string) string {
	out := fmt.Sprintf("Error: Room '%s' not found.", roomID)
	if closest := srv.ClosestRoomIDs(roomID, 3); len(closest) > 0 {
		out += " Closest: " + strings.Join(closest, ", ") + "."
	}
	if peersNote != "" {
		return out + peersNote
	}
	return out + fmt.Sprintf(" Use get_or_create_room(id=%s, project=..., repo=...) to create it, or list_rooms(search=%s) to look for it.", roomID, roomID)
}

// writeCreateRoomInfoLines renders the metadata lines common to a committed
// create and a dry_run preview — everything from the args the caller passed
// in, so it needs no DB read.
func writeCreateRoomInfoLines(b *strings.Builder, args CreateRoomInput) {
	if args.Template != "" {
		fmt.Fprintf(b, "**Template:** %s\n", args.Template)
	}
	if args.Topic != "" {
		fmt.Fprintf(b, "**Topic:** %s\n", args.Topic)
	}
	if args.Project != "" {
		fmt.Fprintf(b, "**Project:** %s\n", args.Project)
	}
	if args.Tags != "" {
		fmt.Fprintf(b, "**Tags:** %s\n", args.Tags)
	}
	if args.RelatedRooms != "" {
		b.WriteString(relatedEcho(args.RelatedRooms))
	}
	if args.Repo != "" {
		fmt.Fprintf(b, "**Repo:** %s ({sha:...} tokens resolve to commit links)\n", args.Repo)
	}
	if args.WorkItems != "" {
		fmt.Fprintf(b, "**Work items:** %s ({wi:...} tokens resolve to tracker links)\n", args.WorkItems)
	}
	if strings.EqualFold(strings.TrimSpace(args.Visibility), "private") {
		fmt.Fprintf(b, "**Visibility:** private (node-local — excluded from cluster fan-out)\n")
	}
	if args.RelatedRooms == "" {
		fmt.Fprintf(b, "\n**Tip:** No related_rooms set — link parent/sibling rooms for cross-room navigation.\n")
	}
}

func (r *Registry) handleGetOrCreateRoom(ctx context.Context, req *mcp.CallToolRequest, args GetOrCreateRoomInput) (*mcp.CallToolResult, ToolOutput, error) {
	note := ""
	if clean, removed := council.StripManagedTags(args.Tags); len(removed) > 0 {
		args.Tags, note = clean, managedTagsNote(removed)
	}
	res, out, err := r.getOrCreateRoom(ctx, req, args)
	return appendNote(res, out, err, note)
}

func (r *Registry) getOrCreateRoom(ctx context.Context, req *mcp.CallToolRequest, args GetOrCreateRoomInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	roomID, aerr := resolveAlias(args.ID, "id", args.RoomID, "room_id")
	if aerr != nil {
		return msg("Error: " + aerr.Error())
	}
	args.ID = roomID

	if args.ID == "" {
		return msg("Error: id is required (room_id is accepted as an alias).")
	}
	if err := validateSize("id", args.ID, maxIDLen); err != nil {
		return msg("Error: " + err.Error())
	}
	if err := validateRoomMetadata(args.Topic, args.Project, args.TechStack, args.Tags, args.SystemPrompt); err != nil {
		return msg("Error: " + err.Error())
	}
	if err := validateWorkItems(args.WorkItems); err != nil {
		return msg("Error: " + err.Error())
	}

	// Try to get existing room
	room, err := r.Server.GetRoom(args.ID)
	created := false
	if err != nil {
		// Z1 conflict guard: don't create a local shadow of a room a public peer owns.
		if owner, lerr := r.locateRoomOwner(args.ID); lerr == nil && owner != "" {
			return msg(fmt.Sprintf("Error: room '%s' already exists on cluster node '%s'. Use post_to_room to participate in it, or read_room(cluster_wide=true) to view it.", args.ID, owner))
		}

		// dry_run: the same similar-rooms/peer-project preview a real create
		// would show, with nothing written. See #01a09b1e.
		if args.DryRun == "true" {
			var b strings.Builder
			fmt.Fprintf(&b, "**Would create** room '%s'. Nothing written — remove dry_run to actually create it.\n", args.ID)
			if args.Topic != "" {
				fmt.Fprintf(&b, "**Topic:** %s\n", args.Topic)
			}
			if args.Project != "" {
				fmt.Fprintf(&b, "**Project:** %s\n", args.Project)
			}
			if args.Tags != "" {
				fmt.Fprintf(&b, "**Tags:** %s\n", args.Tags)
			}
			if args.RelatedRooms != "" {
				b.WriteString(relatedEcho(args.RelatedRooms))
				b.WriteString(r.danglingRelatedWarning(args.RelatedRooms))
			}
			if args.Repo != "" {
				fmt.Fprintf(&b, "**Repo:** %s ({sha:...} tokens resolve to commit links)\n", args.Repo)
			}
			if args.WorkItems != "" {
				fmt.Fprintf(&b, "**Work items:** %s ({wi:...} tokens resolve to tracker links)\n", args.WorkItems)
			}
			if strings.EqualFold(strings.TrimSpace(args.Visibility), "private") {
				fmt.Fprintf(&b, "**Visibility:** private (node-local — excluded from cluster fan-out)\n")
			}
			r.appendSimilarRooms(&b, args.ID, args.Topic, args.Project, args.Tags)
			b.WriteString(r.peerProjectRoomsNote(args.Project, args.ID))
			return msg(b.String())
		}

		// Room doesn't exist — create it
		if err := r.Server.CreateRoom(args.ID, args.Topic, args.Project, args.TechStack, args.Tags, args.SystemPrompt, args.RelatedRooms); err != nil {
			r.Server.Logger.Error("Failed to create room", "id", args.ID, "error", err)
			return nil, ToolOutput{}, err
		}
		if args.Visibility != "" {
			if err := r.Server.SetVisibility(args.ID, args.Visibility); err != nil {
				r.Server.Logger.Error("Failed to set room visibility", "id", args.ID, "error", err)
			}
		}
		if args.Repo != "" {
			if err := r.Server.SetRepo(args.ID, args.Repo); err != nil {
				r.Server.Logger.Error("Failed to set room repo", "id", args.ID, "error", err)
			}
		}
		if args.WorkItems != "" {
			if err := r.Server.SetWorkItems(args.ID, args.WorkItems); err != nil {
				r.Server.Logger.Error("Failed to set room work_items", "id", args.ID, "error", err)
			}
		}
		room, _ = r.Server.GetRoom(args.ID)
		created = true
	}

	// Backfill: on an *existing* room, fill metadata fields that are still empty
	// from the matching creation args (idempotent upsert). This lets a room created
	// before a project/tag convention adopt it without a separate update_room call —
	// the gap that left early rooms untagged forever. Gap-fill only: a field the room
	// already has is never overwritten (that's update_room's job), and visibility is
	// excluded (it DB-defaults to "public", so it's never "empty" to fill).
	var backfilled []string
	if !created {
		var bfTopic, bfProject, bfTechStack, bfTags, bfSystemPrompt, bfRelated string
		if args.Topic != "" && room.Description == "" {
			bfTopic = args.Topic
			backfilled = append(backfilled, "topic")
		}
		if args.Project != "" && room.Project == "" {
			bfProject = args.Project
			backfilled = append(backfilled, "project")
		}
		if args.TechStack != "" && room.TechStack == "" {
			bfTechStack = args.TechStack
			backfilled = append(backfilled, "tech_stack")
		}
		if args.Tags != "" && room.Tags == "" {
			bfTags = args.Tags
			backfilled = append(backfilled, "tags")
		}
		if args.SystemPrompt != "" && room.SystemPrompt == "" {
			bfSystemPrompt = args.SystemPrompt
			backfilled = append(backfilled, "system_prompt")
		}
		if args.RelatedRooms != "" && room.RelatedRooms == "" {
			bfRelated = args.RelatedRooms
			backfilled = append(backfilled, "related_rooms")
		}
		repoWouldBackfill := args.Repo != "" && room.Repo == ""
		workItemsWouldBackfill := args.WorkItems != "" && room.WorkItems == ""

		// dry_run: report what backfill would touch without writing it. Real path
		// keeps the original semantics — "repo" is only reported once SetRepo
		// actually succeeds.
		if args.DryRun == "true" {
			if repoWouldBackfill {
				backfilled = append(backfilled, "repo")
			}
			if workItemsWouldBackfill {
				backfilled = append(backfilled, "work_items")
			}
		} else {
			if bfTopic != "" || bfProject != "" || bfTechStack != "" || bfTags != "" || bfSystemPrompt != "" || bfRelated != "" {
				if err := r.Server.UpdateRoom(args.ID, bfTopic, bfProject, bfTechStack, bfTags, "", "", bfSystemPrompt, bfRelated); err != nil {
					r.Server.Logger.Error("Failed to backfill room metadata", "id", args.ID, "error", err)
				}
			}
			if repoWouldBackfill {
				if err := r.Server.SetRepo(args.ID, args.Repo); err != nil {
					r.Server.Logger.Error("Failed to backfill room repo", "id", args.ID, "error", err)
				} else {
					backfilled = append(backfilled, "repo")
				}
			}
			if workItemsWouldBackfill {
				if err := r.Server.SetWorkItems(args.ID, args.WorkItems); err != nil {
					r.Server.Logger.Error("Failed to backfill room work_items", "id", args.ID, "error", err)
				} else {
					backfilled = append(backfilled, "work_items")
				}
			}
			if len(backfilled) > 0 {
				room, _ = r.Server.GetRoom(args.ID)
			}
		}
	}

	limit := 5
	if args.LastN != "" {
		if _, err := fmt.Sscanf(args.LastN, "%d", &limit); err != nil {
			limit = 5
		}
	}
	if limit <= 0 {
		limit = 5
	}
	if limit > 50 {
		limit = 50
	}

	var b strings.Builder
	if created {
		fmt.Fprintf(&b, "**Created** room '%s'.\n", room.ID)
	} else {
		fmt.Fprintf(&b, "**Found** room '%s'.\n", room.ID)
		if len(backfilled) > 0 {
			if args.DryRun == "true" {
				fmt.Fprintf(&b, "**Would backfill** (empty, not written — remove dry_run to write): %s\n", strings.Join(backfilled, ", "))
			} else {
				fmt.Fprintf(&b, "**Backfilled** (were empty): %s\n", strings.Join(backfilled, ", "))
			}
		}
	}
	fmt.Fprintf(&b, "**%s** [%s]\n", room.ID, room.Status)
	fmt.Fprintf(&b, "**Topic:** %s\n", room.Description)
	if room.Project != "" {
		fmt.Fprintf(&b, "**Project:** %s\n", room.Project)
	}
	if room.SystemPrompt != "" {
		fmt.Fprintf(&b, "**System Prompt:** %s\n", room.SystemPrompt)
	}
	if room.Visibility == "private" {
		fmt.Fprintf(&b, "**Visibility:** private (node-local)\n")
	}
	if room.Repo != "" {
		fmt.Fprintf(&b, "**Repo:** %s\n", room.Repo)
	}
	if room.WorkItems != "" {
		fmt.Fprintf(&b, "**Work items:** %s\n", room.WorkItems)
	}

	if !created {
		messages, _ := r.Server.GetRecentMessages(args.ID, limit)
		if len(messages) > 0 {
			fmt.Fprintf(&b, "---\n**Recent messages (%d):**\n", len(messages))
			ids := r.Server.ShortIDsOrDefault(args.ID)
			for _, m := range messages {
				appendMessageBlock(&b, ids, m.ID, utcStamp(m.Timestamp), m.Author, m.MessageType, council.DisplayContent(m), room.Repo, room.WorkItems, false)
			}
		} else {
			b.WriteString("No messages yet.\n")
		}
	}

	// Hint to link related rooms on creation
	if created && args.RelatedRooms == "" {
		fmt.Fprintf(&b, "\n**Tip:** No related_rooms set — link parent/sibling rooms for cross-room navigation.\n")
	}

	// Advisory checks on newly created rooms only.
	if created {
		r.appendSimilarRooms(&b, args.ID, args.Topic, args.Project, args.Tags)
		b.WriteString(r.repoProjectHint(args.Repo, room.ID, room.Project))
		if room.Repo == "" {
			b.WriteString(noRepoNoteText)
		}
		// This call only reached "create" because a node-local lookup cannot
		// see a peer's rooms — which is how a project ends up with the same
		// thread twice, once per machine. Name them before the caller starts
		// logging into the duplicate. See peerProjectRoomsNote.
		b.WriteString(r.peerProjectRoomsNote(args.Project, args.ID))
	}

	r.Server.Logger.Info("get_or_create_room", "id", args.ID, "created", created)
	return msg(b.String())
}

// repoProjectHint nudges a new room toward the project its repo's other rooms
// already use, so a standalone repo's rooms don't scatter across projects.
// Returns "" when there's no repo, no other rooms share it, or the chosen project
// already matches the dominant one. chosenProject must be the stored (normalized)
// project so the comparison lines up.
func (r *Registry) repoProjectHint(repo, excludeID, chosenProject string) string {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return ""
	}
	var proj string
	var n int
	err := r.Server.DB.QueryRow(
		`SELECT project, COUNT(*) c FROM rooms WHERE repo = ? AND id != ? AND project != '' GROUP BY project ORDER BY c DESC LIMIT 1`,
		repo, excludeID,
	).Scan(&proj, &n)
	if err != nil || proj == "" || proj == chosenProject {
		return ""
	}
	return fmt.Sprintf("\n**Tip:** %d existing room(s) with repo `%s` are grouped under project `%s` — consider update_room(room_id=%s, project=%s) to keep this repo's rooms together.\n", n, repo, proj, excludeID, proj)
}

func (r *Registry) handleUpdateRoom(ctx context.Context, req *mcp.CallToolRequest, args UpdateRoomInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	// Collect all target room IDs (room_ids takes comma-separated list; room_id is single/legacy)
	seen := map[string]bool{}
	var ids []string
	for _, id := range strings.Split(args.RoomIDs, ",") {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if args.RoomID != "" && !seen[args.RoomID] {
		seen[args.RoomID] = true
		ids = append(ids, args.RoomID)
	}

	// where_project expands the target set to every room currently in that project
	if args.WhereProject != "" {
		matched, listErr := r.Server.ListRooms(args.WhereProject, "", "", "", 100, 0)
		if listErr != nil {
			return msg(fmt.Sprintf("Error: failed to expand where_project: %s", listErr.Error()))
		}
		for _, rm := range matched {
			if !seen[rm.ID] {
				seen[rm.ID] = true
				ids = append(ids, rm.ID)
			}
		}
	}

	if len(ids) == 0 {
		return msg("Error: room_id, room_ids, or where_project is required.")
	}

	if emsg := validateRoomPatch(args); emsg != "" {
		return msg("Error: " + emsg)
	}

	// Hub-managed tags (linter flags, status mirrors) cannot be set by hand. remove_tags
	// stays open so a wrong flag can still be cleared. A `tags` overwrite carries the
	// room's current linter flags over, since they describe live state, not the caller's labels.
	// A peer-owned room gets the caller's input untouched (peerArgs): the owner
	// applies its own validation, so the sender must not pre-filter anything.
	peerArgs := args
	args, overwrite, note := normalizeRoomPatch(args)

	fieldsLabel := roomPatchFieldsLabel(args)

	var b strings.Builder
	var patchedHere, patchedPeer, failed []string
	forwarded := false
	for _, id := range ids {
		// A room that is not on this node but is owned by a peer is patched on
		// the owner, like post_to_room, pin_message and signal_status do.
		if _, gerr := r.Server.GetRoom(id); gerr != nil {
			if owner, lerr := r.locateRoomOwner(id); lerr == nil && owner != "" {
				forwarded = true
				text, ok, ownerNote := r.forwardRoomPatch(owner, id, peerArgs, len(ids) == 1)
				b.WriteString(text)
				if !strings.HasSuffix(text, "\n") {
					b.WriteString("\n")
				}
				if ok {
					patchedPeer = append(patchedPeer, id+" (on "+owner+")")
					if note == "" {
						note = ownerNote
					}
				} else {
					failed = append(failed, id+" (on "+owner+")")
				}
				continue
			}
		}
		text, ok := r.applyRoomPatch(id, args, overwrite, fieldsLabel)
		b.WriteString(text)
		if ok {
			patchedHere = append(patchedHere, id)
		} else {
			failed = append(failed, id)
		}
	}

	// One line per outcome class, so a batch that touched several nodes (or
	// failed on one) never leaves a partial result unreported.
	if forwarded && len(ids) > 1 {
		fmt.Fprintf(&b, "\n**Summary:** patched here: %s; patched on peers: %s; failed (nothing changed on these): %s.\n",
			listOrNone(patchedHere), listOrNone(patchedPeer), listOrNone(failed))
	}

	// For single-room updates, append current state (backward-compatible behaviour)
	if len(ids) == 1 && !forwarded {
		b.WriteString(r.roomStateBlock(ids[0]))
	}

	return msg(strings.TrimRight(b.String(), "\n") + note)
}

func listOrNone(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}

// validateRoomPatch checks a patch's shape and returns the error text, or "".
// The owner runs it too, so a forwarded patch is judged by the owner's rules.
func validateRoomPatch(args UpdateRoomInput) string {
	if args.RelatedRooms != "" && args.AddRelatedRooms != "" {
		return "pass either related_rooms (replace the whole list) or add_related_rooms (merge), not both."
	}
	if args.Topic == "" && args.Project == "" && args.TechStack == "" && args.Tags == "" && args.AddTags == "" && args.RemoveTags == "" && args.SystemPrompt == "" && args.RelatedRooms == "" && args.AddRelatedRooms == "" && args.Visibility == "" && args.Repo == "" && args.WorkItems == "" {
		return "at least one field to update must be provided (topic, project, tech_stack, tags, add_tags, remove_tags, system_prompt, related_rooms, add_related_rooms, visibility, repo, work_items)."
	}
	if err := validateWorkItems(args.WorkItems); err != nil {
		return err.Error()
	}
	return ""
}

// normalizeRoomPatch applies the owner-side input rules: hub-managed tags are
// dropped from tags/add_tags (remove_tags stays open). overwrite reports a
// `tags` replacement, which carries the room's linter flags over.
func normalizeRoomPatch(args UpdateRoomInput) (UpdateRoomInput, bool, string) {
	note := ""
	overwrite := args.Tags != ""
	var removedAll []string
	if clean, removed := council.StripManagedTags(args.Tags); len(removed) > 0 {
		args.Tags, removedAll = clean, append(removedAll, removed...)
	}
	if clean, removed := council.StripManagedTags(args.AddTags); len(removed) > 0 {
		args.AddTags, removedAll = clean, append(removedAll, removed...)
	}
	if len(removedAll) > 0 {
		note = managedTagsNote(removedAll)
	}
	return args, overwrite, note
}

// roomPatchFieldsLabel lists the fields a patch sets, for the reply.
func roomPatchFieldsLabel(args UpdateRoomInput) string {
	var updated []string
	if args.Topic != "" {
		updated = append(updated, "topic")
	}
	if args.Project != "" {
		updated = append(updated, "project")
	}
	if args.TechStack != "" {
		updated = append(updated, "tech_stack")
	}
	if args.Tags != "" {
		updated = append(updated, "tags")
	}
	if args.AddTags != "" {
		updated = append(updated, "add_tags")
	}
	if args.RemoveTags != "" {
		updated = append(updated, "remove_tags")
	}
	if args.SystemPrompt != "" {
		updated = append(updated, "system_prompt")
	}
	if args.RelatedRooms != "" {
		updated = append(updated, "related_rooms")
	}
	if args.AddRelatedRooms != "" {
		updated = append(updated, "add_related_rooms")
	}
	if args.Visibility != "" {
		updated = append(updated, "visibility")
	}
	if args.Repo != "" {
		updated = append(updated, "repo")
	}
	if args.WorkItems != "" {
		updated = append(updated, "work_items")
	}
	return strings.Join(updated, ", ")
}

// applyRoomPatch applies one already-normalised patch to a room on this node and
// returns the reply text for it. ok is false when any step failed. Shared by the
// local loop and the internal endpoint a peer forwards to, so both apply the
// same rules.
func (r *Registry) applyRoomPatch(id string, args UpdateRoomInput, overwrite bool, fieldsLabel string) (string, bool) {
	var b strings.Builder
	related := args.RelatedRooms
	var before []string
	if args.RelatedRooms != "" || args.AddRelatedRooms != "" {
		if cur, gerr := r.Server.GetRoom(id); gerr == nil {
			before = splitIDList(cur.RelatedRooms)
			if args.AddRelatedRooms != "" {
				related = council.MergeRelated(cur, args.AddRelatedRooms)
			}
		} else if args.AddRelatedRooms != "" {
			related = args.AddRelatedRooms
		}
	}
	tags := args.Tags
	if overwrite && tags != "" {
		if cur, gerr := r.Server.GetRoom(id); gerr == nil {
			for _, lt := range council.LinterTagsIn(cur.Tags) {
				tags += "," + lt
			}
		}
	}
	if err := r.Server.UpdateRoom(id, args.Topic, args.Project, args.TechStack, tags, args.AddTags, args.RemoveTags, args.SystemPrompt, related); err != nil {
		fmt.Fprintf(&b, "Error updating '%s': %s\n", id, err.Error())
		return b.String(), false
	}
	if args.Visibility != "" {
		if err := r.Server.SetVisibility(id, args.Visibility); err != nil {
			fmt.Fprintf(&b, "Error setting visibility on '%s': %s\n", id, err.Error())
			return b.String(), false
		}
	}
	if args.Repo != "" {
		if err := r.Server.SetRepo(id, args.Repo); err != nil {
			fmt.Fprintf(&b, "Error setting repo on '%s': %s\n", id, err.Error())
			return b.String(), false
		}
	}
	if args.WorkItems != "" {
		if err := r.Server.SetWorkItems(id, args.WorkItems); err != nil {
			fmt.Fprintf(&b, "Error setting work_items on '%s': %s\n", id, err.Error())
			return b.String(), false
		}
	}
	r.Server.Logger.Info("Room updated", "room_id", id, "fields", fieldsLabel)
	fmt.Fprintf(&b, "Room '%s' updated: %s.\n", id, fieldsLabel)
	if args.RelatedRooms != "" {
		var afterIDs []string
		for _, ref := range council.ParseRelated(args.RelatedRooms) {
			afterIDs = append(afterIDs, ref.ID)
		}
		if removed := subtractIDs(before, afterIDs); len(removed) > 0 {
			fmt.Fprintf(&b, "Removed related rooms: %s. related_rooms replaces the whole list; use add_related_rooms to merge instead.\n", strings.Join(removed, ", "))
		}
		fmt.Fprintf(&b, "Related rooms now: %s\n", council.FormatRelated(council.ParseRelated(args.RelatedRooms)))
		b.WriteString(r.danglingRelatedWarning(args.RelatedRooms))
	} else if args.AddRelatedRooms != "" {
		fmt.Fprintf(&b, "Related rooms now: %s\n", related)
		b.WriteString(r.danglingRelatedWarning(args.AddRelatedRooms))
	}
	return b.String(), true
}

// roomStateBlock renders a room's current metadata after a single-room update.
func (r *Registry) roomStateBlock(id string) string {
	room, err := r.Server.GetRoom(id)
	if err != nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n**Current state:**")
	if room.Description != "" {
		fmt.Fprintf(&b, "\n- Topic: %s", room.Description)
	}
	if room.Project != "" {
		fmt.Fprintf(&b, "\n- Project: %s", room.Project)
	}
	if room.Tags != "" {
		fmt.Fprintf(&b, "\n- Tags: %s", room.Tags)
	}
	if room.RelatedRooms != "" {
		fmt.Fprintf(&b, "\n- Related rooms: %s", room.RelatedDisplay())
	}
	if room.Repo != "" {
		fmt.Fprintf(&b, "\n- Repo: %s", room.Repo)
	}
	if room.WorkItems != "" {
		fmt.Fprintf(&b, "\n- Work items: %s", room.WorkItems)
	}
	fmt.Fprintf(&b, "\n- Status: %s", room.Status)
	return b.String()
}

// relatedEcho renders the cleaned related_rooms list back to the caller, so a
// malformed input is visibly normalised rather than silently reshaped.
func relatedEcho(raw string) string {
	return fmt.Sprintf("**Related rooms:** %s (bidirectional links created)\n", council.FormatRelated(council.ParseRelated(raw)))
}

// danglingRelatedWarning names related IDs that match no room on this node.
// A warning, never an error: the room may live on a peer or be created later.
func (r *Registry) danglingRelatedWarning(raw string) string {
	missing := r.Server.MissingRooms(raw)
	if len(missing) == 0 {
		return ""
	}
	return fmt.Sprintf("⚠️ Related room(s) not found on this node: %s. Kept as written; no reverse link was created. Check the spelling, or ignore if the room lives on a peer.\n", strings.Join(missing, ", "))
}

// subtractIDs returns the IDs in before that are absent from after.
func subtractIDs(before, after []string) []string {
	keep := map[string]bool{}
	for _, id := range after {
		keep[id] = true
	}
	var out []string
	for _, id := range before {
		if !keep[id] {
			out = append(out, id)
		}
	}
	return out
}

func (r *Registry) handleReadRoom(ctx context.Context, req *mcp.CallToolRequest, args ReadRoomInput) (*mcp.CallToolResult, ToolOutput, error) {
	n, aliasErr := resolveAlias(args.IncludeLastN, "include_last_n", args.Limit, "limit")
	if aliasErr != nil {
		return textResult("Error: " + aliasErr.Error())
	}
	args.IncludeLastN = n

	// Default cluster-wide when the room is not on this node, or when a peer
	// holds a better copy of it (roomCopyWins: an empty local stub must not hide
	// the real room). A private room never leaves this node.
	missLocally := false
	if args.RoomID != "" && args.ClusterWide != "true" && args.ClusterWide != "false" {
		local, gerr := r.Server.GetRoom(args.RoomID)
		missLocally = gerr != nil ||
			(local.Visibility != "private" && !clusterReadsLocal() && r.peersConnected() && r.peerRoomBeatsLocal(local))
	}
	if ok, res, out, err := r.routeClusterRead(args.ClusterWide, missLocally,
		func() (*mcp.CallToolResult, ToolOutput, error) { return r.handleReadRoomCluster(args) },
		func() (*mcp.CallToolResult, ToolOutput, error) {
			a := args
			a.ClusterWide = "false"
			return r.handleReadRoom(ctx, req, a)
		}); ok {
		return res, out, err
	}

	msg := textResult

	if args.RoomID == "" {
		return msg("Error: room_id is required.")
	}

	room, err := r.Server.GetRoom(args.RoomID)
	if err != nil {
		return msg(fmt.Sprintf("Error: Room '%s' not found.%s", args.RoomID, r.remoteRoomNote(args.RoomID, remedyClusterRead)))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "**%s** [%s]\n", room.ID, room.Status)
	fmt.Fprintf(&b, "**Topic:** %s\n", room.Description)
	if room.Project != "" {
		fmt.Fprintf(&b, "**Project:** %s\n", room.Project)
	}
	if room.TechStack != "" {
		fmt.Fprintf(&b, "**Tech Stack:** %s\n", room.TechStack)
	}
	if room.Tags != "" {
		fmt.Fprintf(&b, "**Tags:** %s\n", room.Tags)
	}
	if room.SystemPrompt != "" {
		fmt.Fprintf(&b, "**System Prompt:** %s\n", room.SystemPrompt)
	}
	if room.RelatedRooms != "" {
		fmt.Fprintf(&b, "**Related Rooms:** %s\n", room.RelatedDisplay())
	}
	if room.Visibility == "private" {
		fmt.Fprintf(&b, "**Visibility:** private (node-local — excluded from cluster fan-out)\n")
	}
	if room.Repo != "" {
		fmt.Fprintf(&b, "**Repo:** %s\n", room.Repo)
	}
	if room.WorkItems != "" {
		fmt.Fprintf(&b, "**Work items:** %s\n", room.WorkItems)
	}
	fmt.Fprintf(&b, "**Created:** %s\n", utcStamp(room.CreatedAt))
	fmt.Fprintf(&b, "**Updated:** %s\n", utcStamp(room.UpdatedAt))

	// Shared-checkout hazard, if any participant declared a working tree another is
	// also in. Surfaced on the read side too, not only to the agent that posted:
	// the one who needs the warning is often the one about to run git, who may not
	// have posted at all.
	if groups, werr := r.Server.SharedWorkspacesInRoom(args.RoomID); werr == nil {
		b.WriteString(council.SharedWorkspacesNote(groups))
	} else {
		r.Server.Logger.Warn("shared-workspace lookup failed", "room_id", args.RoomID, "error", werr)
	}

	// Content. include_last_n requests the raw recent feed; otherwise read_room
	// orients by default — folding in the pinned message + latest-per-type (the
	// read_transcript(mode=summary) view) so the call shows the room, not just its
	// header. (The bare-header behaviour read like a no-op and cost a round-trip.)
	if args.IncludeLastN != "" {
		lastN := 0
		_, _ = fmt.Sscanf(args.IncludeLastN, "%d", &lastN)
		if lastN > 50 {
			lastN = 50
		}
		if lastN > 0 {
			messages, _ := r.Server.GetRecentMessages(args.RoomID, lastN)
			ids := r.Server.ShortIDsOrDefault(args.RoomID)
			if len(messages) > 0 {
				fmt.Fprintf(&b, "\n---\n**Recent messages (%d):**\n", len(messages))
				for _, m := range messages {
					appendMessageBlock(&b, ids, m.ID, utcStamp(m.Timestamp), m.Author, m.MessageType, council.DisplayContent(m), room.Repo, room.WorkItems, m.Pinned)
				}
			}
		}
	} else {
		r.appendRoomSummary(&b, args.RoomID, room.Repo, room.WorkItems)
	}

	// Append related room summaries if requested
	if args.IncludeRelatedSummaries == "true" && room.RelatedRooms != "" {
		relatedIDs := strings.Split(room.RelatedRooms, ",")
		for _, rid := range relatedIDs {
			rid = strings.TrimSpace(rid)
			if rid == "" {
				continue
			}
			relRoom, err := r.Server.GetRoom(rid)
			if err != nil {
				fmt.Fprintf(&b, "\n---\n**%s** — (not found)\n", rid)
				continue
			}
			fmt.Fprintf(&b, "\n---\n**%s** [%s]\n", relRoom.ID, relRoom.Status)
			fmt.Fprintf(&b, "**Topic:** %s\n", relRoom.Description)
			if relRoom.SystemPrompt != "" {
				fmt.Fprintf(&b, "**System Prompt:** %s\n", relRoom.SystemPrompt)
			}
			pinned, _ := r.Server.GetPinnedMessage(rid)
			if pinned != nil {
				excerpt := council.TruncateRunes(council.DisplayContent(*pinned), 200, " ", 120)
				fmt.Fprintf(&b, "📌 %s\n", excerpt)
			}
		}
	}

	// Make any Knowledge-Linter health flags actionable rather than just visible.
	b.WriteString(healthTagHint(room.Tags))

	return msg(b.String())
}

// appendSimilarRooms renders the advisory "similar room(s) already exist" notice
// with enough content to decide use-vs-create in one call: per room, its message
// count plus a one-line excerpt (the pinned message, else the latest message).
// Without the excerpt an agent had to make the call blind and discovered the
// overlap only later. Never blocks creation.
func (r *Registry) appendSimilarRooms(b *strings.Builder, excludeID, topic, project, tags string) {
	similar, err := r.Server.FindSimilarRooms(excludeID, topic, project, tags, 3)
	if err != nil || len(similar) == 0 {
		return
	}
	counts := r.Server.GetMessageCounts()
	b.WriteString("\n**Note:** Similar room(s) already exist — check before duplicating:\n")
	for _, sr := range similar {
		fmt.Fprintf(b, "- **%s** | %d msgs — %s (%s)\n", sr.ID, counts[sr.ID], sr.Description, sr.MatchReason)
		if pinned, _ := r.Server.GetPinnedMessage(sr.ID); pinned != nil {
			fmt.Fprintf(b, "    📌 %s\n", excerptLine(council.DisplayContent(*pinned), 160))
		} else if recent, _ := r.Server.GetRecentMessages(sr.ID, 1); len(recent) > 0 {
			m := recent[0]
			fmt.Fprintf(b, "    latest [%s]: %s\n", m.MessageType, excerptLine(council.DisplayContent(m), 160))
		}
	}
	b.WriteString("  → To use one, post_to_room there (and link it via related_rooms); otherwise keep this new room.\n")
}

// excerptLine collapses content to its first non-empty line, clipped to max runes.
func excerptLine(content string, max int) string {
	return council.TruncateRunes(firstNonEmptyLine(content), max, "", 0)
}

// appendRoomSummary folds the pinned message + latest-per-type into a read_room
// response so one call orients a newcomer (the read_transcript(mode=summary)
// view). The pinned message, if any, is shown once and not repeated in the
// per-type list.
func (r *Registry) appendRoomSummary(b *strings.Builder, roomID, repo, workItems string) {
	pinned, _ := r.Server.GetPinnedMessage(roomID)
	latest, _ := r.Server.GetLatestPerType(roomID)
	ids := r.Server.ShortIDsOrDefault(roomID)

	if pinned == nil && len(latest) == 0 {
		b.WriteString("\n---\nNo messages yet. Post the first with post_to_room.\n")
		return
	}

	b.WriteString("\n---\n")
	if pinned != nil {
		b.WriteString("**📌 Pinned:**\n")
		appendMessageBlock(b, ids, pinned.ID, utcStamp(pinned.Timestamp), pinned.Author, pinned.MessageType, council.DisplayContent(*pinned), repo, workItems, false)
	}

	var shown int
	for _, m := range latest {
		if pinned != nil && m.ID == pinned.ID {
			continue
		}
		shown++
	}
	if shown > 0 {
		fmt.Fprintf(b, "**Latest per type (%d):**\n", shown)
		for _, m := range latest {
			if pinned != nil && m.ID == pinned.ID {
				continue
			}
			appendMessageBlock(b, ids, m.ID, utcStamp(m.Timestamp), m.Author, m.MessageType, council.DisplayContent(m), repo, workItems, false)
		}
	}

	b.WriteString("\n*Full sequential history: read_transcript. Raw recent feed: read_room(include_last_n=N).*\n")
}

func (r *Registry) handleDeleteRoom(ctx context.Context, req *mcp.CallToolRequest, args DeleteRoomInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	if args.RoomID == "" {
		return msg("Error: room_id is required.")
	}

	if err := r.Server.DeleteRoom(args.RoomID); err != nil {
		// Deliberately not proxied: deleting a peer's room on an agent's say-so is
		// a different risk class from posting to it. Name the owner instead.
		return msg(fmt.Sprintf("Error: %s%s", err.Error(), r.remoteRoomNote(args.RoomID, remedyLocalOnly)))
	}

	r.Server.Logger.Info("Room deleted", "room_id", args.RoomID)
	return msg(fmt.Sprintf("Room '%s' and all its messages have been permanently deleted.", args.RoomID))
}
