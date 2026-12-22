package handlers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"council-hub/internal/council"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ListRoomsInput represents the parameters for listing rooms.
type ListRoomsInput struct {
	Project      string     `json:"project"`
	ProjectNotIn string     `json:"project_not_in"`
	Tag          string     `json:"tag"`
	Status       string     `json:"status"`
	Search       string     `json:"search"`
	RelatedTo    string     `json:"related_to"`
	Archived     string     `json:"archived"`
	Compact      string     `json:"compact"` // deprecated: compact is now default; kept for backwards compat
	Verbose      string     `json:"verbose"`
	ClusterWide  StringBool `json:"cluster_wide"`
	Limit        string     `json:"limit"`
	Offset       string     `json:"offset"`
}

// RoomStatsInput represents the parameters for getting room statistics.
type RoomStatsInput struct {
	RoomID      string     `json:"room_id"`
	RoomIDs     string     `json:"room_ids"`
	ClusterWide StringBool `json:"cluster_wide"`
}

// listStatusFilter is the status rule shared by the local and cluster list_rooms.
// The default view hides resolved rooms (they are most of a long-lived hub and
// rarely what the caller wants). An explicit status, a keyword search or a
// related_to lookup is a targeted ask, so those still see everything.
func listStatusFilter(args ListRoomsInput) (status string, hideResolved bool) {
	switch {
	case args.Status == "all":
		return "", false
	case args.Status == "" && args.Search == "" && args.RelatedTo == "":
		return "", true
	}
	return args.Status, false
}

// archivedFilterProblem is the error reply for a bad archived value, or "".
func archivedFilterProblem(archived string) string {
	switch archived {
	case "", "true", "false":
		return ""
	}
	return fmt.Sprintf("Error: archived must be 'true' or 'false', got '%s'.", archived)
}

// resolvedHiddenNote says how many resolved rooms the default view left out, so
// the omission is visible. It is "" when none were.
func resolvedHiddenNote(omitted int) string {
	if omitted <= 0 {
		return ""
	}
	return fmt.Sprintf("\n(%d resolved room(s) not shown — pass status=resolved or status=all to include them.)\n", omitted)
}

func (r *Registry) handleListRooms(ctx context.Context, req *mcp.CallToolRequest, args ListRoomsInput) (*mcp.CallToolResult, ListRoomsOutput, error) {
	// routeClusterRead is typed to ToolOutput, so the structured rows travel out of
	// the closures through structured and the router's own output is ignored.
	var structured ListRoomsOutput
	if ok, res, _, err := r.routeClusterRead(args.ClusterWide, true,
		func() (*mcp.CallToolResult, ToolOutput, error) {
			res, out, err := r.handleListRoomsCluster(args)
			structured = out
			if err != nil {
				// An explicit cluster read turns err into an Error result; the
				// structured part must still be valid.
				structured = newListRoomsOutput(nil, nil)
			}
			return res, ToolOutput{}, err
		},
		func() (*mcp.CallToolResult, ToolOutput, error) {
			a := args
			a.ClusterWide = "false"
			res, out, err := r.handleListRooms(ctx, req, a)
			structured = out
			return res, ToolOutput{}, err
		}); ok {
		return res, structured, err
	}

	limit := intParam(args.Limit, 50)

	offset := intParam(args.Offset, 0)

	projectNotIn := splitIDList(args.ProjectNotIn)

	status, hideResolved := listStatusFilter(args)
	if problem := archivedFilterProblem(args.Archived); problem != "" {
		return listRoomsResult(problem, newListRoomsOutput(nil, nil))
	}
	listOpts := council.ListRoomsOptions{
		Archived:     args.Archived,
		Project:      args.Project,
		ProjectNotIn: projectNotIn,
		Tag:          args.Tag,
		Status:       status,
		Search:       args.Search,
		RelatedTo:    args.RelatedTo,
		Limit:        limit,
		Offset:       offset,
	}
	if hideResolved {
		listOpts.ExcludeStatus = "resolved"
	}
	rooms, err := r.Server.ListRoomsFiltered(listOpts)
	if err != nil {
		r.Server.Logger.Error("Failed to list rooms", "error", err)
		return nil, ListRoomsOutput{}, err
	}

	// How many resolved rooms the default view left out, so the omission is visible.
	omittedResolved := 0
	if hideResolved {
		resolvedOpts := listOpts
		resolvedOpts.ExcludeStatus, resolvedOpts.Status = "", "resolved"
		if n, cerr := r.Server.CountRooms(resolvedOpts); cerr == nil && n > 0 {
			omittedResolved = n
		}
	}
	hiddenNote := resolvedHiddenNote(omittedResolved)

	if len(rooms) == 0 {
		out := newListRoomsOutput(nil, nil)
		out.OmittedResolved = omittedResolved
		return listRoomsResult("No rooms found matching the given filters."+hiddenNote, out)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Found %d room(s):\n\n", len(rooms))

	// Compact is the default. Verbose mode is opt-in via verbose=true.
	// Legacy compact=false maps to verbose for backwards compat.
	// Collect room IDs for batch queries
	roomIDs := make([]string, len(rooms))
	for i, rm := range rooms {
		roomIDs[i] = rm.ID
	}
	msgCounts := r.Server.GetMessageCounts()
	pinnedExcerpts := r.Server.GetPinnedExcerpts(roomIDs)
	latestIDs := r.Server.GetLatestMessageIDs()
	lastActivity := r.Server.GetLastActivity()

	useVerbose := args.Verbose == "true" || args.Compact == "false"
	if !useVerbose {
		for _, rm := range rooms {
			topic := council.TruncateRunes(rm.Description, 60, "", 0)
			project := rm.Project
			if project == "" {
				project = "-"
			}
			count := msgCounts[rm.ID]
			cursor := ""
			if lid, ok := latestIDs[rm.ID]; ok {
				cursor = fmt.Sprintf(" | cursor:%.8s", lid)
			}
			status := rm.Status
			if rm.ArchivedAt != nil {
				status += " (archived " + utcStampMinute(*rm.ArchivedAt) + ")"
			}
			lastMsg := ""
			if la, ok := lastActivity[rm.ID]; ok {
				lastMsg = " | last msg " + utcStampMinute(la)
			}
			if excerpt, ok := pinnedExcerpts[rm.ID]; ok {
				fmt.Fprintf(&b, "- **%s** | %s | %s | %d msgs%s | 📌 %s | %s | %s%s\n", rm.ID, project, status, count, cursor, excerpt, topic, utcStampMinute(rm.UpdatedAt), lastMsg)
			} else {
				fmt.Fprintf(&b, "- **%s** | %s | %s | %d msgs%s | %s | %s%s\n", rm.ID, project, status, count, cursor, topic, utcStampMinute(rm.UpdatedAt), lastMsg)
			}
		}
	} else {
		for _, rm := range rooms {
			fmt.Fprintf(&b, "- **%s** [%s]", rm.ID, rm.Status)
			if rm.Project != "" {
				fmt.Fprintf(&b, " | project: %s", rm.Project)
			}
			if rm.Tags != "" {
				fmt.Fprintf(&b, " | tags: %s", rm.Tags)
			}
			fmt.Fprintf(&b, "\n  %s\n", rm.Description)
			if excerpt, ok := pinnedExcerpts[rm.ID]; ok {
				fmt.Fprintf(&b, "  📌 %s\n", excerpt)
			}
			if rm.TechStack != "" {
				fmt.Fprintf(&b, "  Tech: %s\n", rm.TechStack)
			}
			if rm.RelatedRooms != "" {
				fmt.Fprintf(&b, "  Related: %s\n", rm.RelatedDisplay())
			}
			if lid, ok := latestIDs[rm.ID]; ok {
				fmt.Fprintf(&b, "  Latest msg: %.8s\n", lid)
			}
			fmt.Fprintf(&b, "  Updated: %s\n", utcStamp(rm.UpdatedAt))
			if la, ok := lastActivity[rm.ID]; ok {
				fmt.Fprintf(&b, "  Last message: %s\n", utcStamp(la))
			}
			if rm.ArchivedAt != nil {
				fmt.Fprintf(&b, "  Archived: %s\n", utcStamp(*rm.ArchivedAt))
			}
		}
	}

	if total, cerr := r.Server.CountRooms(listOpts); cerr == nil && total > offset+len(rooms) {
		fmt.Fprintf(&b, "\n(%d more matching room(s) not shown — raise limit or pass offset=%d.)\n", total-offset-len(rooms), offset+len(rooms))
	}
	b.WriteString(hiddenNote)

	listed := make([]ListedRoom, 0, len(rooms))
	for _, rm := range rooms {
		lr := listedRoomFromCluster(clusterRoomFromLocal(rm))
		lr.PinnedExcerpt = pinnedExcerpts[rm.ID]
		lr.Updated = rm.UpdatedAt.UTC().Format(time.RFC3339)
		if rm.ArchivedAt != nil {
			lr.ArchivedAt = rm.ArchivedAt.UTC().Format(time.RFC3339)
		}
		if la, ok := lastActivity[rm.ID]; ok {
			lr.LastActivity = la.UTC().Format(time.RFC3339)
		}
		listed = append(listed, lr)
	}
	if !useVerbose {
		listed = compactListedRooms(listed)
	}
	out := newListRoomsOutput(listed, nil)
	out.OmittedResolved = omittedResolved
	return listRoomsResult(b.String(), out)
}

func (r *Registry) handleRoomStats(ctx context.Context, req *mcp.CallToolRequest, args RoomStatsInput) (*mcp.CallToolResult, ToolOutput, error) {
	if args.ClusterWide == "true" {
		return r.handleRoomStatsCluster(args)
	}

	msg := textResult

	// Collect target room IDs from room_id and/or room_ids
	ids := splitRoomIDArgs(args.RoomID, args.RoomIDs)
	if len(ids) == 0 {
		return msg("Error: room_id or room_ids is required.")
	}

	var b strings.Builder
	for i, roomID := range ids {
		if i > 0 {
			b.WriteString("\n---\n")
		}
		stats, err := r.Server.GetRoomStats(roomID)
		if err != nil {
			fmt.Fprintf(&b, "Error: %s\n", err.Error())
			continue
		}

		fmt.Fprintf(&b, "**%s** [%s]\n", stats.RoomID, stats.Status)
		fmt.Fprintf(&b, "**Messages:** %d\n", stats.MessageCount)
		if stats.LatestMessageID != "" {
			fmt.Fprintf(&b, "**Latest message ID:** %.8s\n", stats.LatestMessageID)
		}
		if stats.PinnedMessageID != "" {
			fmt.Fprintf(&b, "**Pinned:** #%.8s — %d message(s) since pin%s\n",
				stats.PinnedMessageID, stats.MessagesSincePin,
				map[bool]string{true: " ⚠️ pin may be stale", false: ""}[stats.MessagesSincePin >= 5])
		}

		if len(stats.Participants) > 0 {
			var parts []string
			for author, count := range stats.Participants {
				parts = append(parts, fmt.Sprintf("%s (%d)", author, count))
			}
			fmt.Fprintf(&b, "**Participants:** %s\n", strings.Join(parts, ", "))
			fmt.Fprintf(&b, "**First message:** %s\n", utcStamp(stats.FirstMessage))
			fmt.Fprintf(&b, "**Last message:** %s\n", utcStamp(stats.LastMessage))
		}

		if len(stats.TypeCounts) > 0 {
			var types []string
			for msgType, count := range stats.TypeCounts {
				types = append(types, fmt.Sprintf("%s: %d", msgType, count))
			}
			fmt.Fprintf(&b, "**Types:** %s\n", strings.Join(types, ", "))
		}
	}

	return msg(b.String())
}
