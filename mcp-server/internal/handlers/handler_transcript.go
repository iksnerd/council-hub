package handlers

import (
	"context"
	"fmt"
	"strings"

	"council-hub/internal/council"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ReadTranscriptInput represents the parameters for reading a room transcript.
type ReadTranscriptInput struct {
	RoomID         string     `json:"room_id"`
	RoomIDs        string     `json:"room_ids"`
	LastN          string     `json:"last_n"`
	AfterID        string     `json:"after_id"`
	Mode           string     `json:"mode"`
	IncludeRelated string     `json:"include_related"`
	ClusterWide    StringBool `json:"cluster_wide"`
	Show           string     `json:"show"`
	Truncate       string     `json:"truncate"`
	Author         string     `json:"author"`
	MessageType    string     `json:"message_type"`
	Since          string     `json:"since"`
	Until          string     `json:"until"`

	// share is a batch read's per-room slice of the output cap.
	share int
}

// ArchiveRoomInput represents the parameters for archiving a room.
type ArchiveRoomInput struct {
	RoomID string `json:"room_id"`
	Delete string `json:"delete"`
}

func (r *Registry) handleReadTranscript(ctx context.Context, req *mcp.CallToolRequest, args ReadTranscriptInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	// Batch mode: room_ids takes precedence
	if args.RoomIDs != "" {
		ids := strings.Split(args.RoomIDs, ",")
		share := outputMaxChars / len(ids)
		var combined strings.Builder
		for i, id := range ids {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			if i > 0 {
				combined.WriteString("\n---\n\n")
			}
			singleArgs := ReadTranscriptInput{
				RoomID:      id,
				LastN:       args.LastN,
				AfterID:     args.AfterID,
				Mode:        args.Mode,
				ClusterWide: args.ClusterWide,
				share:       share,
			}

			var result *mcp.CallToolResult
			var err error
			if args.ClusterWide == "true" {
				result, _, err = r.handleReadTranscriptCluster(singleArgs, id)
			} else {
				result, _, err = r.readSingleTranscript(singleArgs)
			}

			if err != nil {
				fmt.Fprintf(&combined, "# %s \u2014 Error: %s\n", id, err.Error())
			} else {
				combined.WriteString(toolResultText(result))
			}
		}
		return msg(combined.String())
	}

	if args.RoomID == "" {
		return msg("Error: room_id or room_ids is required.")
	}

	var result *mcp.CallToolResult
	var output ToolOutput
	var err error

	if args.ClusterWide == "true" {
		result, output, err = r.handleReadTranscriptCluster(args, args.RoomID)
	} else {
		result, output, err = r.readSingleTranscript(args)
	}

	if err != nil {
		return nil, output, err
	}

	// Append related room summaries if requested (local only for now, as related traversal is complex across cluster)
	if args.IncludeRelated == "true" && args.ClusterWide != "true" {
		room, roomErr := r.Server.GetRoom(args.RoomID)
		if roomErr == nil && room.RelatedRooms != "" {
			var related strings.Builder
			related.WriteString(toolResultText(result))
			for _, rid := range splitIDList(room.RelatedRooms) {
				related.WriteString("\n---\n\n")
				summaryArgs := ReadTranscriptInput{
					RoomID: rid,
					Mode:   "summary",
				}
				sResult, _, sErr := r.readSingleTranscript(summaryArgs)
				if sErr != nil {
					fmt.Fprintf(&related, "# %s (related) \u2014 Error: %s\n", rid, sErr.Error())
				} else {
					related.WriteString(toolResultText(sResult))
				}
			}
			return msg(related.String())
		}
	}

	return result, output, err
}

// readSingleTranscript handles a single room transcript read (all modes).
func (r *Registry) readSingleTranscript(args ReadTranscriptInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	room, err := r.Server.GetRoom(args.RoomID)
	if err != nil {
		return msg(fmt.Sprintf("Error: Room '%s' not found.%s", args.RoomID, r.remoteRoomNote(args.RoomID, remedyClusterRead)))
	}
	ids := r.Server.ShortIDsOrDefault(args.RoomID)

	// Mode: summary \u2014 return system_prompt + latest message per type
	if args.Mode == "summary" {
		latestMsgs, err := r.Server.GetLatestPerType(args.RoomID)
		if err != nil {
			r.Server.Logger.Error("Failed to get summary", "room_id", args.RoomID, "error", err)
			return nil, ToolOutput{}, err
		}

		var b strings.Builder
		fmt.Fprintf(&b, "# %s [%s] \u2014 summary\n", room.ID, room.Status)
		if room.Description != "" {
			fmt.Fprintf(&b, "**Topic:** %s\n", room.Description)
		}
		if room.SystemPrompt != "" {
			fmt.Fprintf(&b, "**System Prompt:** %s\n", room.SystemPrompt)
		}
		b.WriteString("---\n")

		// Show pinned message prominently in summary
		pinned, _ := r.Server.GetPinnedMessage(args.RoomID)
		if pinned != nil {
			ts := pinned.Timestamp.Format("2006-01-02 15:04:05")
			fmt.Fprintf(&b, "**PINNED [#%s %s] %s:**\n%s\n---\n", ids.Of(pinned.ID), ts, pinned.Author, council.DisplayContent(*pinned))
		}

		if len(latestMsgs) == 0 {
			b.WriteString("No messages yet.\n")
		} else {
			seenType := map[string]int{}
			for _, m := range latestMsgs {
				if pinned != nil && m.ID == pinned.ID {
					continue // already shown above
				}
				ts := m.Timestamp.Format("2006-01-02 15:04:05")
				snippet := council.TruncateRunes(council.DisplayContent(m), 200, "", 0)
				seenType[m.MessageType]++
				label := "Latest"
				if seenType[m.MessageType] > 1 {
					label = "Previous"
				}
				fmt.Fprintf(&b, "**%s %s** [#%s %s] %s:\n  %s\n\n", label, m.MessageType, ids.Of(m.ID), ts, m.Author, snippet)
			}
		}
		return msg(b.String())
	}

	// Mode: work_items — action + decision messages formatted as exportable work items
	if args.Mode == "work_items" {
		messages, err := r.Server.GetTranscript(args.RoomID)
		if err != nil {
			r.Server.Logger.Error("Failed to get transcript", "room_id", args.RoomID, "error", err)
			return nil, ToolOutput{}, err
		}

		header := fmt.Sprintf("# %s — work items\n", room.ID)
		if room.Description != "" {
			header += fmt.Sprintf("**Topic:** %s\n", room.Description)
		}
		header += "---\n\n"
		return msg(newestThatFit(header, "No actions or decisions recorded yet.\n", actionsAndDecisions(messages), args.budget(), func(m council.Message) string {
			label := "Action"
			if m.MessageType == "decision" {
				label = "Decision"
			}
			return fmt.Sprintf("## [%s] %s — %s (#%s)\n\n%s\n\n", m.Timestamp.Format("2006-01-02"), label, m.Author, ids.Of(m.ID), council.DisplayContent(m))
		}))
	}

	// Mode: changelog \u2014 only decision + action messages, chronological
	if args.Mode == "changelog" {
		messages, err := r.Server.GetTranscript(args.RoomID)
		if err != nil {
			r.Server.Logger.Error("Failed to get transcript", "room_id", args.RoomID, "error", err)
			return nil, ToolOutput{}, err
		}

		header := fmt.Sprintf("# %s \u2014 changelog\n", room.ID)
		if room.Description != "" {
			header += fmt.Sprintf("**Topic:** %s\n", room.Description)
		}
		header += "---\n"
		return msg(newestThatFit(header, "\nNo decisions or actions recorded yet.\n", actionsAndDecisions(messages), args.budget(), func(m council.Message) string {
			return fmt.Sprintf("\n**[#%s %s] %s (%s):**\n%s\n", ids.Of(m.ID), m.Timestamp.Format("2006-01-02 15:04:05"), m.Author, m.MessageType, council.DisplayContent(m))
		}))
	}

	// Mode: after_id \u2014 delta read
	if args.AfterID != "" {
		messages, err := r.Server.GetMessagesAfterID(args.RoomID, args.AfterID)
		if err != nil {
			r.Server.Logger.Error("Failed to get messages after ID", "room_id", args.RoomID, "after_id", args.AfterID, "error", err)
			return nil, ToolOutput{}, err
		}

		pinned, _ := r.Server.GetPinnedMessage(args.RoomID)
		total := len(messages)
		render := func(k int) string {
			shown := messages[:k]
			latestID := ""
			for _, m := range shown {
				if m.ID > latestID {
					latestID = m.ID
				}
			}

			var b strings.Builder
			fmt.Fprintf(&b, "# %s \u2014 %d message(s) after #%s", room.ID, k, ids.Of(args.AfterID))
			if latestID != "" {
				fmt.Fprintf(&b, " (latest: #%s)", ids.Of(latestID))
			}
			b.WriteString("\n")
			if room.SystemPrompt != "" {
				fmt.Fprintf(&b, "**System Prompt:** %s\n", room.SystemPrompt)
			}
			b.WriteString("---\n")

			// Include pinned message at top of delta reads for context
			if pinned != nil {
				ts := pinned.Timestamp.Format("2006-01-02 15:04:05")
				fmt.Fprintf(&b, "\n**PINNED [#%s %s] %s:**\n%s\n---\n", ids.Of(pinned.ID), ts, pinned.Author, council.DisplayContent(*pinned))
			}

			for _, m := range shown {
				ts := m.Timestamp.Format("2006-01-02 15:04:05")
				replyTag := ""
				if m.ReplyTo != "" {
					replyTag = fmt.Sprintf(", re: #%s", ids.Of(m.ReplyTo))
				}
				content := council.DisplayContent(m)
				if m.IsSummary {
					fmt.Fprintf(&b, "\n**[%s] SUMMARY:**\n%s\n", ts, content)
				} else if m.MessageType != "" && m.MessageType != "message" {
					fmt.Fprintf(&b, "\n**[#%s %s] %s (%s%s):**\n%s\n", ids.Of(m.ID), ts, m.Author, m.MessageType, replyTag, content)
				} else {
					fmt.Fprintf(&b, "\n**[#%s %s] %s:**\n%s\n", ids.Of(m.ID), ts, m.Author, content)
				}
			}

			if k < total {
				fmt.Fprintf(&b, "\n*%d newer message(s) omitted to fit the output cap; continue with after_id=%s.*\n", total-k, latestID)
			}
			// Structured JSON footer for machine-parseable cursor tracking
			if latestID != "" {
				fmt.Fprintf(&b, "\n```json\n{\"latest_message_id\":\"%s\",\"new_count\":%d}\n```\n", latestID, k)
			}
			return b.String()
		}
		return msg(render(fitCount(total, args.budget(), render)))
	}

	// Default: full transcript (with optional last_n)
	messages, err := r.Server.GetTranscript(args.RoomID)
	if err != nil {
		r.Server.Logger.Error("Failed to get transcript", "room_id", args.RoomID, "error", err)
		return nil, ToolOutput{}, err
	}

	// Apply view filters (author/type/since/until) before last_n, so last_n counts
	// the filtered set — the "which nodes" half of the ViewSpec.
	messages = council.FilterMessages(messages, args.Author, args.MessageType, args.Since, args.Until)

	// Apply last_n: keep only the last N non-summary messages (summaries always included)
	if args.LastN != "" {
		var lastN int
		if _, err := fmt.Sscanf(args.LastN, "%d", &lastN); err == nil && lastN > 0 {
			var summaries, regular []council.Message
			for _, m := range messages {
				if m.IsSummary {
					summaries = append(summaries, m)
				} else {
					regular = append(regular, m)
				}
			}
			if lastN < len(regular) {
				regular = regular[len(regular)-lastN:]
			}
			messages = append(summaries, regular...)
		}
	}

	viewSpec := council.ParseViewSpec(args.Show, args.Truncate)
	viewSpec.IDs = ids
	// The oldest go first when the whole transcript does not fit; summaries and
	// the pin stay.
	droppable := 0
	for _, m := range messages {
		if !m.IsSummary && !m.Pinned {
			droppable++
		}
	}
	render := func(k int) string {
		skip := droppable - k
		kept := make([]council.Message, 0, len(messages))
		for _, m := range messages {
			if skip > 0 && !m.IsSummary && !m.Pinned {
				skip--
				continue
			}
			kept = append(kept, m)
		}
		transcript := council.FormatTranscriptView(room, kept, viewSpec)
		if k < droppable {
			transcript += fmt.Sprintf("\n*%d older message(s) omitted to fit the output cap. Page back with get_messages(room_id=%s, before_id=<oldest id shown>), or use truncate=line-one or mode=summary.*\n", droppable-k, room.ID)
		}
		return transcript
	}
	return msg(render(fitCount(droppable, args.budget(), render)))
}

// budget is this room's share of the output cap (a batch read divides it).
func (a ReadTranscriptInput) budget() int {
	if a.share > 0 {
		return a.share
	}
	return outputMaxChars
}

func actionsAndDecisions(messages []council.Message) []council.Message {
	var out []council.Message
	for _, m := range messages {
		if m.MessageType == "action" || m.MessageType == "decision" {
			out = append(out, m)
		}
	}
	return out
}

// newestThatFit renders header plus the newest rows that fit the budget.
func newestThatFit(header, empty string, messages []council.Message, budget int, row func(council.Message) string) string {
	total := len(messages)
	if total == 0 {
		return header + empty
	}
	render := func(k int) string {
		var b strings.Builder
		b.WriteString(header)
		if k < total {
			fmt.Fprintf(&b, "*%d older message(s) omitted to fit the output cap; use after_id or get_messages for them.*\n", total-k)
		}
		for _, m := range messages[total-k:] {
			b.WriteString(row(m))
		}
		return b.String()
	}
	return render(fitCount(total, budget, render))
}

// ListArchivesInput is the (empty) parameter struct for list_archives.
type ListArchivesInput struct{}

// ReadArchiveInput holds parameters for read_archive.
type ReadArchiveInput struct {
	RoomID string `json:"room_id"`
}

func (r *Registry) handleListArchives(ctx context.Context, req *mcp.CallToolRequest, args ListArchivesInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	archives, err := r.Server.ListArchives()
	if err != nil {
		return msg(fmt.Sprintf("Error: %s", err.Error()))
	}

	if len(archives) == 0 {
		return msg("No archives found.")
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Found %d archive(s):\n\n", len(archives))
	for _, a := range archives {
		sizeKB := float64(a.Size) / 1024.0
		date := a.ArchivedAt.Format("2006-01-02 15:04")
		fmt.Fprintf(&b, "- **%s** | %.1f KB | archived %s\n", a.RoomID, sizeKB, date)
	}
	return msg(b.String())
}

func (r *Registry) handleReadArchive(ctx context.Context, req *mcp.CallToolRequest, args ReadArchiveInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	if args.RoomID == "" {
		return msg("Error: room_id is required.")
	}

	content, err := r.Server.ReadArchive(args.RoomID)
	if err != nil {
		return msg(fmt.Sprintf("Error: %s", err.Error()))
	}
	return msg(content)
}

func (r *Registry) handleArchiveRoom(ctx context.Context, req *mcp.CallToolRequest, args ArchiveRoomInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	if args.RoomID == "" {
		return msg("Error: room_id is required.")
	}

	// The archive file lands next to the DB of the node that runs this, so for a
	// peer-owned room say so up front and write nothing here.
	if _, gerr := r.Server.GetRoom(args.RoomID); gerr != nil {
		if owner, lerr := r.locateRoomOwner(args.RoomID); lerr == nil && owner != "" {
			return msg(fmt.Sprintf("Error: room '%s' lives on cluster node '%s'. Nothing was archived or deleted. archive_room writes the archive file next to the owning node's database, so run archive_room from a session on that node.", args.RoomID, owner))
		}
	}

	archivePath, err := r.Server.ArchiveRoom(args.RoomID)
	if err != nil {
		return msg(fmt.Sprintf("Error: %s%s", err.Error(), r.remoteRoomNote(args.RoomID, remedyLocalOnly)))
	}

	result := fmt.Sprintf("Room '%s' archived to %s.", args.RoomID, archivePath)

	if args.Delete == "true" {
		if err := r.Server.DeleteRoom(args.RoomID); err != nil {
			return msg(fmt.Sprintf("Archived successfully but failed to delete: %s", err.Error()))
		}
		result += " Room and messages deleted."
		r.Server.Logger.Info("Room archived and deleted", "room_id", args.RoomID, "path", archivePath)
	} else {
		r.Server.Logger.Info("Room archived", "room_id", args.RoomID, "path", archivePath)
	}

	result += r.openTasksNote(args.RoomID)
	return msg(result)
}
