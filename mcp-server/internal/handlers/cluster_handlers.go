package handlers

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"council-hub/internal/council"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (r *Registry) handleGetMessagesCluster(args GetMessagesInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	var results []ClusterSearchResult
	if r.Server != nil {
		var local []council.Message
		var err error
		switch {
		case args.MessageIDs != "":
			ids := splitIDList(args.MessageIDs)
			ids, err = r.resolveIDList(ids)
			if err == nil {
				local, err = r.Server.GetMessagesByIDs(ids)
			}
		case args.RoomID != "" && args.AfterID != "":
			local, err = r.Server.GetMessagesAfterID(args.RoomID, args.AfterID)
		case args.RoomID != "":
			limit := 10
			if args.LastN != "" {
				if _, scanErr := fmt.Sscanf(args.LastN, "%d", &limit); scanErr != nil {
					limit = 10
				}
			}
			local, err = r.Server.GetRecentMessages(args.RoomID, limit)
		}
		if err == nil {
			for _, m := range local {
				results = append(results, clusterMessageFromLocal(m))
			}
		}
	}

	params := map[string]any{
		"message_ids": args.MessageIDs,
		"room_id":     args.RoomID,
		"last_n":      args.LastN,
		"after_id":    args.AfterID,
	}

	raw, warnings, err := r.clusterCall("get_messages", params)
	if err != nil {
		if len(results) > 0 {
			warnings = append(warnings, fmt.Sprintf("peer fan-out unavailable: %s", err.Error()))
			var missing []string
			if args.MessageIDs != "" {
				missing = missingClusterIDs(splitIDList(args.MessageIDs), results)
			}
			return r.renderClusterMessages(results, warnings, missing, r.peersUnreachableAfterFanoutFailure())
		}
		return nil, ToolOutput{}, clusterErr("get_messages", err)
	}

	var remote []ClusterSearchResult
	if err := json.Unmarshal(raw, &remote); err != nil {
		return nil, ToolOutput{}, fmt.Errorf("decode cluster message results: %w", err)
	}
	results = append(results, remote...)
	results = dedupeClusterMessages(results)

	var missing []string
	if args.MessageIDs != "" {
		missing = missingClusterIDs(splitIDList(args.MessageIDs), results)
	}

	// Each warning is a peer that errored or did not answer; peers the cluster
	// manager knows but has not connected cannot have answered either.
	unreachable := len(warnings) + len(r.clusterNodeCount().missing)

	if len(results) == 0 {
		var b strings.Builder
		b.WriteString("No messages found on any cluster node.")
		if len(missing) > 0 {
			b.WriteString(" " + notFoundText(missing, unreachable))
		}
		formatClusterWarnings(&b, warnings)
		return msg(b.String())
	}

	return r.renderClusterMessages(results, warnings, missing, unreachable)
}

// missingClusterIDs returns the requested ids no node returned. A requested id
// may be a prefix (or room#prefix), so it counts as found when a result's id
// starts with it.
func missingClusterIDs(requested []string, results []ClusterSearchResult) []string {
	var missing []string
	for _, id := range requested {
		want := id
		if i := strings.LastIndex(want, "#"); i >= 0 {
			want = want[i+1:]
		}
		found := false
		for _, m := range results {
			if want != "" && strings.HasPrefix(m.ID, want) {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, id)
		}
	}
	return missing
}

func (r *Registry) renderClusterMessages(results []ClusterSearchResult, warnings []string, missing []string, unreachable int) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult
	var b strings.Builder
	fmt.Fprintf(&b, "Found %d message(s) across cluster:\n\n", len(results))
	for _, m := range results {
		ts := m.Timestamp
		if len(ts) > 19 {
			ts = ts[:19]
		}
		fmt.Fprintf(&b, "---\n**#%s** [%s] [%s] %s in **%s** (%s):\n\n%s\n\n", m.ID, m.SourceNode, ts, m.Author, m.RoomID, m.MessageType, council.DisplayContent(mapClusterMessage(m)))
	}

	if len(missing) > 0 {
		b.WriteString(notFoundText(missing, unreachable) + "\n")
	}
	formatClusterWarnings(&b, warnings)
	return msg(b.String())
}

// notFoundText names the requested ids no node returned. When peers did not
// answer it says so: an id is only absent if every node was asked.
func notFoundText(missing []string, unreachable int) string {
	s := "Not found: " + strings.Join(missing, ", ")
	if unreachable > 0 {
		s += fmt.Sprintf(" (not on this node; %d peer(s) unreachable, so it may live there)", unreachable)
	}
	return s + "."
}

// peersUnreachableAfterFanoutFailure counts the peers a failed fan-out could
// not have asked: every connected peer plus every known-but-not-connected one,
// and at least one (the call failed, or the node count is unknown).
func (r *Registry) peersUnreachableAfterFanoutFailure() int {
	c := r.clusterNodeCount()
	n := len(c.missing)
	if c.Peers() {
		n += c.n - 1
	}
	if n < 1 {
		n = 1
	}
	return n
}

func (r *Registry) handleGetDigestCluster(args DigestInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	if args.Since == "" {
		return msg("Error: since is required (ISO timestamp, e.g. 2026-03-31T12:00:00).")
	}

	// Local rows come from the full local query and are authoritative for rooms
	// this node owns; peers' rows (Phoenix also echoes this node's own rooms
	// back, tagged with its Erlang name) only fill in rooms not seen locally.
	var rooms []council.DigestEntry
	seen := map[string]int{} // room id -> index in rooms
	if r.Server != nil {
		local, err := r.Server.GetDigest(args.Project, args.Since)
		if err == nil {
			for _, d := range local {
				d.LatestExcerpt = digestExcerpt(d.LatestExcerpt)
				d.SourceNode = localSourceNode()
				seen[d.RoomID] = len(rooms)
				rooms = append(rooms, d)
			}
		}
	}

	params := map[string]any{
		"project": args.Project,
		"since":   args.Since,
	}

	raw, warnings, err := r.clusterCall("get_digest", params)
	if err != nil {
		if len(rooms) == 0 {
			return nil, ToolOutput{}, clusterErr("get_digest", err)
		}
		warnings = append(warnings, fmt.Sprintf("peer fan-out unavailable: %s", err.Error()))
	} else {
		var remote []ClusterDigestResult
		if err := json.Unmarshal(raw, &remote); err != nil {
			return nil, ToolOutput{}, fmt.Errorf("decode cluster digest results: %w", err)
		}
		legacy := 0
		noCounts := 0
		for _, d := range remote {
			entry := council.DigestEntry{
				RoomID:          d.RoomID,
				NewMessages:     d.NewMessageCount,
				LatestAuthor:    d.LatestAuthor,
				LatestExcerpt:   d.LatestMessageExcerpt,
				Tags:            d.Tags,
				LatestMessageID: d.LatestMessageID,
				PostedFrom:      d.PostedFrom,
				SourceNode:      d.SourceNode,
			}
			if d.DecisionCount != nil {
				entry.DecisionCount = *d.DecisionCount
			}
			if d.SynthesisCount != nil {
				entry.SynthesisCount = *d.SynthesisCount
			}
			// One rule for a room seen twice (digestCopyWins), so an empty local
			// stub cannot hide the real room on a peer.
			if idx, dup := seen[d.RoomID]; dup {
				if !digestCopyWins(entry, rooms[idx]) {
					continue
				}
				rooms[idx] = entry
			} else {
				seen[d.RoomID] = len(rooms)
				rooms = append(rooms, entry)
			}
			if d.DecisionCount == nil || d.SynthesisCount == nil {
				noCounts++
			}
			if d.LatestMessageID == "" {
				legacy++
			}
		}
		if legacy > 0 {
			warnings = append(warnings, fmt.Sprintf("%d peer room(s) come from a node that does not report latest_message_id/latest_author/tags (older version); those fields are empty", legacy))
		}
		if noCounts > 0 {
			warnings = append(warnings, fmt.Sprintf("%d peer room(s) come from a node that does not report decision_count or synthesis_count (older version); those fields are empty", noCounts))
		}
	}

	// Same ordering as the local digest, which is newest activity first. Rows
	// without a latest_message_id (legacy peers) sort last, by unread count.
	sort.SliceStable(rooms, func(i, j int) bool {
		a, b := rooms[i], rooms[j]
		if a.LatestMessageID != b.LatestMessageID {
			return a.LatestMessageID > b.LatestMessageID
		}
		return a.NewMessages > b.NewMessages
	})

	if warnings == nil {
		warnings = []string{}
	}
	out, err := renderDigest(rooms, args, "", warnings)
	if err != nil {
		return msg(fmt.Sprintf("Error formatting JSON: %s", err.Error()))
	}

	return msg(string(out))
}

func (r *Registry) handleReadNotebookCluster(args ReadNotebookInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	types, _ := parseNotebookTypes(args.Types)
	limit := 100
	if args.Limit != "" {
		if _, err := fmt.Sscanf(args.Limit, "%d", &limit); err != nil {
			limit = 100
		}
	}

	var results []ClusterNotebookResult
	if r.Server != nil {
		local, err := r.Server.GetNotebookEntries(args.Project, types, args.Since, args.Until, args.AfterID, limit)
		if err == nil {
			for _, e := range local {
				results = append(results, clusterNotebookFromLocal(e))
			}
		}
	}

	params := map[string]any{
		"project":  args.Project,
		"types":    args.Types,
		"since":    args.Since,
		"until":    args.Until,
		"after_id": args.AfterID,
		"limit":    args.Limit,
	}

	raw, warnings, err := r.clusterCall("read_notebook", params)
	if err != nil {
		if len(results) == 0 {
			return msg(fmt.Sprintf("Error: cluster read_notebook failed: %s", err.Error()))
		}
		warnings = append(warnings, fmt.Sprintf("peer fan-out unavailable: %s", err.Error()))
	} else {
		var remote []ClusterNotebookResult
		if err := json.Unmarshal(raw, &remote); err != nil {
			return nil, ToolOutput{}, fmt.Errorf("decode cluster notebook results: %w", err)
		}
		results = append(results, remote...)
	}

	byID := map[string]ClusterNotebookResult{}
	for _, e := range results {
		if existing, ok := byID[e.ID]; !ok || existing.SourceNode != localSourceNode() {
			byID[e.ID] = e
		}
	}
	results = results[:0]
	for _, e := range byID {
		results = append(results, e)
	}

	if len(results) == 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "No notebook entries for project '%s' on any cluster node.", args.Project)
		formatClusterWarnings(&b, warnings)
		return msg(b.String())
	}

	// Phoenix merges and sorts by UUIDv7 ID (lexicographic == chronological,
	// valid across nodes); re-sort defensively in case of mixed peer versions.
	sort.Slice(results, func(i, j int) bool { return results[i].ID < results[j].ID })
	if limit > 0 && len(results) > limit {
		results = results[len(results)-limit:]
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Notebook — %s (cluster-wide)\n", args.Project)
	fmt.Fprintf(&b, "**Types:** %s | **Entries:** %d\n---\n", describeNotebookTypes(types), len(results))

	day := ""
	for _, res := range results {
		e := council.NotebookEntry{Message: mapClusterMessage(res.ClusterSearchResult), Repo: res.Repo, WorkItems: res.WorkItems}
		d := e.Timestamp.Format("2006-01-02")
		if d != day {
			day = d
			fmt.Fprintf(&b, "\n## %s\n", day)
		}
		writeNotebookEntry(&b, nil, e, res.SourceNode, nil)
	}

	latest := results[len(results)-1].ID
	fmt.Fprintf(&b, "\n```json\n{\"latest_message_id\":\"%s\",\"entry_count\":%d}\n```\n", latest, len(results))

	formatClusterWarnings(&b, warnings)
	return msg(b.String())
}

func (r *Registry) handleReadRoomCluster(args ReadRoomInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	// When include_last_n is requested, the list_rooms endpoint can't satisfy it
	// (it carries no messages). Route through read_transcript, which returns the
	// room plus its messages from the authoritative node, and append the tail.
	if args.IncludeLastN != "" {
		return r.handleReadRoomClusterWithMessages(args)
	}

	// We use the list_rooms cluster call with a search for the specific ID
	params := map[string]any{
		"search": args.RoomID,
	}

	var results []ClusterRoomResult
	if r.Server != nil {
		if room, err := r.Server.GetRoom(args.RoomID); err == nil {
			results = append(results, r.localRoomCopy(room))
		}
	}

	raw, warnings, err := r.clusterCall("list_rooms", params)
	if err != nil {
		if len(results) == 0 {
			return nil, ToolOutput{}, clusterErr("read room", err)
		}
		warnings = append(warnings, fmt.Sprintf("peer fan-out unavailable: %s", err.Error()))
	} else {
		var remote []ClusterRoomResult
		if err := json.Unmarshal(raw, &remote); err != nil {
			return nil, ToolOutput{}, fmt.Errorf("decode cluster room results: %w", err)
		}
		results = append(results, remote...)
	}

	// Pick the authoritative copy (see roomCopyWins): the local node may hold a
	// stub with no topic/messages while the real room lives on a peer.
	var room *ClusterRoomResult
	for i, res := range results {
		if res.ID == args.RoomID && (room == nil || roomCopyWins(res, *room)) {
			room = &results[i]
		}
	}

	if room == nil {
		var b strings.Builder
		fmt.Fprintf(&b, "Error: room '%s' not found on any cluster node.", args.RoomID)
		formatClusterWarnings(&b, warnings)
		return msg(b.String())
	}

	var b strings.Builder
	writeClusterRoomHeader(&b, *room)
	// The local read_room folds in the pinned message and latest-per-type. Fetch
	// the same from the owner through read_transcript; when that fails (owner
	// unreachable, or an older peer whose reply does not decode) keep the header
	// and say why.
	if tr, _, terr := r.fetchRoomTranscript(args.RoomID); terr != nil || tr == nil {
		reason := "owner transcript unavailable"
		if terr != nil {
			reason += ": " + terr.Error()
		}
		fmt.Fprintf(&b, "\n(Room metadata only, %s. Pass include_last_n=N for recent messages, or read_transcript(room_id, cluster_wide=true) for the summary view.)\n", reason)
	} else {
		appendClusterRoomSummary(&b, *tr, room.Repo, room.WorkItems)
	}

	formatClusterWarnings(&b, warnings)
	return msg(b.String())
}

// fetchRoomTranscript reads a room's transcript across the cluster and returns
// the fuller of this node's copy and the peers' copy (more messages, then later
// updated_at). A nil result with a nil error means no node has the room.
func (r *Registry) fetchRoomTranscript(roomID string) (*ClusterReadTranscriptResult, []string, error) {
	best := r.localTranscriptClusterResult(roomID)
	raw, warnings, err := r.clusterCall("read_transcript", map[string]any{"room_id": roomID})
	if err != nil {
		if best == nil {
			return nil, nil, err
		}
		return best, append(warnings, fmt.Sprintf("peer fan-out unavailable: %s", err.Error())), nil
	}
	var remote *ClusterReadTranscriptResult
	if err := json.Unmarshal(raw, &remote); err != nil {
		return nil, warnings, fmt.Errorf("decode cluster room results: %w", err)
	}
	if remote != nil && (best == nil || len(remote.Messages) > len(best.Messages) ||
		(len(remote.Messages) == len(best.Messages) && parseClusterTime(remote.Room.UpdatedAt).After(parseClusterTime(best.Room.UpdatedAt)))) {
		best = remote
	}
	return best, warnings, nil
}

// appendClusterRoomSummary renders the pinned message and the latest two live
// messages per type from a peer transcript, with the same bound and layout as
// the local appendRoomSummary (GetLatestPerType: two per type, summaries and
// retracted rows excluded, the pin shown once).
func appendClusterRoomSummary(b *strings.Builder, tr ClusterReadTranscriptResult, repo, workItems string) {
	pinned := tr.Pinned
	perType := map[string][]ClusterSearchResult{}
	var types []string
	for i := len(tr.Messages) - 1; i >= 0; i-- {
		m := tr.Messages[i]
		if m.IsSummary || m.RetractedAt != "" || len(perType[m.MessageType]) >= 2 {
			continue
		}
		if _, ok := perType[m.MessageType]; !ok {
			types = append(types, m.MessageType)
		}
		perType[m.MessageType] = append(perType[m.MessageType], m)
	}
	sort.Strings(types)

	if pinned == nil && len(types) == 0 {
		b.WriteString("\n---\nNo messages yet. Post the first with post_to_room.\n")
		return
	}

	ids := make([]string, 0, len(tr.Messages))
	for _, m := range tr.Messages {
		ids = append(ids, m.ID)
	}
	short := council.NewShortIDs(ids)
	block := func(m ClusterSearchResult) {
		ts := m.Timestamp
		if len(ts) > 19 {
			ts = ts[:19]
		}
		appendMessageBlock(b, short, m.ID, ts, m.Author, m.MessageType, council.DisplayContent(mapClusterMessage(m)), repo, workItems, false)
	}

	b.WriteString("\n---\n")
	if pinned != nil {
		b.WriteString("**📌 Pinned:**\n")
		block(*pinned)
	}
	var latest []ClusterSearchResult
	for _, t := range types {
		for _, m := range perType[t] {
			if pinned != nil && m.ID == pinned.ID {
				continue
			}
			latest = append(latest, m)
		}
	}
	if len(latest) > 0 {
		fmt.Fprintf(b, "**Latest per type (%d):**\n", len(latest))
		for _, m := range latest {
			block(m)
		}
	}
	b.WriteString("\n*Full sequential history: read_transcript. Raw recent feed: read_room(include_last_n=N).*\n")
}

// localRoomCopy is this node's copy of a room as a cluster row, with its message count.
func (r *Registry) localRoomCopy(room council.Room) ClusterRoomResult {
	cr := clusterRoomFromLocal(room)
	n := r.Server.GetMessageCounts()[room.ID]
	cr.MessageCount = &n
	return cr
}

// roomCopyWins is the one rule for choosing between two copies of a room: the
// one with more messages, and on a tie the later updated_at. A copy from a peer
// that predates message_count (nil) is not counted as empty; the rule falls back
// to updated_at when either count is unknown.
func roomCopyWins(cand, cur ClusterRoomResult) bool {
	if cand.MessageCount != nil && cur.MessageCount != nil && *cand.MessageCount != *cur.MessageCount {
		return *cand.MessageCount > *cur.MessageCount
	}
	return parseClusterTime(cand.UpdatedAt).After(parseClusterTime(cur.UpdatedAt))
}

// peerRoomBeatsLocal asks the cluster for the room and reports whether some
// other node holds a copy that beats the local one (roomCopyWins).
func (r *Registry) peerRoomBeatsLocal(room council.Room) bool {
	raw, _, err := r.clusterCall("list_rooms", map[string]any{
		"search": room.ID,
		// The search matches substrings, so the exact room may sit past a
		// default page of 50.
		"limit": strconv.Itoa(peerListClamp),
	})
	if err != nil {
		return false
	}
	var remote []ClusterRoomResult
	if json.Unmarshal(raw, &remote) != nil {
		return false
	}
	local := r.localRoomCopy(room)
	for _, rm := range remote {
		if rm.ID == room.ID && roomCopyWins(rm, local) {
			return true
		}
	}
	return false
}

// digestCopyWins is roomCopyWins for digest rows: more new messages. A digest
// row has no updated_at, so a tie keeps the row already held (the local one,
// which Phoenix's echo of this node's own rooms must not displace).
func digestCopyWins(cand, cur council.DigestEntry) bool {
	return cand.NewMessages > cur.NewMessages
}

// writeClusterRoomHeader renders a cluster room's metadata block — shared by
// handleReadRoomCluster and handleReadRoomClusterWithMessages, which otherwise
// render the identical header byte-for-byte.
func writeClusterRoomHeader(b *strings.Builder, room ClusterRoomResult) {
	fmt.Fprintf(b, "[%s] **%s** [%s]\n", room.SourceNode, room.ID, room.Status)
	fmt.Fprintf(b, "**Topic:** %s\n", room.Description)
	if room.Project != "" {
		fmt.Fprintf(b, "**Project:** %s\n", room.Project)
	}
	if room.TechStack != "" {
		fmt.Fprintf(b, "**Tech Stack:** %s\n", room.TechStack)
	}
	if room.Tags != "" {
		fmt.Fprintf(b, "**Tags:** %s\n", room.Tags)
	}
	if room.SystemPrompt != "" {
		fmt.Fprintf(b, "**System Prompt:** %s\n", room.SystemPrompt)
	}
	if room.RelatedRooms != "" {
		fmt.Fprintf(b, "**Related Rooms:** %s\n", room.RelatedRooms)
	}
	if room.Repo != "" {
		fmt.Fprintf(b, "**Repo:** %s\n", room.Repo)
	}
	if room.WorkItems != "" {
		fmt.Fprintf(b, "**Work items:** %s\n", room.WorkItems)
	}
	fmt.Fprintf(b, "**Created:** %s\n", room.CreatedAt)
	fmt.Fprintf(b, "**Updated:** %s\n", room.UpdatedAt)
}

// handleReadRoomClusterWithMessages serves read_room(cluster_wide, include_last_n)
// by fetching the room transcript from the owning node and appending the last N
// messages, mirroring the local read_room rendering.
func (r *Registry) handleReadRoomClusterWithMessages(args ReadRoomInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	localResult, warnings, err := r.fetchRoomTranscript(args.RoomID)
	if err != nil {
		return nil, ToolOutput{}, clusterErr("read room", err)
	}

	if localResult == nil {
		var b strings.Builder
		fmt.Fprintf(&b, "Error: room '%s' not found on any cluster node.", args.RoomID)
		formatClusterWarnings(&b, warnings)
		return msg(b.String())
	}

	room := localResult.Room
	var b strings.Builder
	writeClusterRoomHeader(&b, room)

	// Append the last N messages (cap 50, matching the local read_room handler).
	lastN := 0
	_, _ = fmt.Sscanf(args.IncludeLastN, "%d", &lastN)
	if lastN > 50 {
		lastN = 50
	}
	if lastN > 0 {
		messages := localResult.Messages
		if len(messages) > lastN {
			messages = messages[len(messages)-lastN:]
		}
		if len(messages) > 0 {
			fmt.Fprintf(&b, "\n---\n**Recent messages (%d):**\n", len(messages))
			remoteIDList := make([]string, 0, len(messages))
			for _, m := range messages {
				remoteIDList = append(remoteIDList, m.ID)
			}
			remoteIDs := council.NewShortIDs(remoteIDList)
			for _, m := range messages {
				ts := m.Timestamp
				if len(ts) > 19 {
					ts = ts[:19]
				}
				appendMessageBlock(&b, remoteIDs, m.ID, ts, m.Author, m.MessageType, council.DisplayContent(mapClusterMessage(m)), room.Repo, room.WorkItems, m.Pinned)
			}
		}
	}

	formatClusterWarnings(&b, warnings)
	return msg(b.String())
}

func (r *Registry) handleReadTranscriptCluster(args ReadTranscriptInput, roomID string) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	params := map[string]any{
		"room_id": roomID,
	}

	result := r.localTranscriptClusterResult(roomID)
	raw, warnings, err := r.clusterCall("read_transcript", params)
	if err != nil {
		if result == nil {
			return msg(fmt.Sprintf("Error: cluster read_transcript failed: %s", err.Error()))
		}
		warnings = append(warnings, fmt.Sprintf("peer fan-out unavailable: %s", err.Error()))
	} else {
		var remote *ClusterReadTranscriptResult
		if err := json.Unmarshal(raw, &remote); err != nil {
			return nil, ToolOutput{}, fmt.Errorf("decode cluster read_transcript: %w", err)
		}
		if remote != nil && (result == nil || len(remote.Messages) > len(result.Messages)) {
			result = remote
		}
	}

	if result == nil {
		var b strings.Builder
		fmt.Fprintf(&b, "Error: room '%s' not found on any cluster node.", roomID)
		formatClusterWarnings(&b, warnings)
		return msg(b.String())
	}

	room := mapClusterRoom(result.Room)
	var messages []council.Message

	// Filter down the cluster messages just like Go does
	limit := 0
	if args.LastN != "" {
		_, _ = fmt.Sscanf(args.LastN, "%d", &limit)
	}
	afterID := ""
	if args.AfterID != "" {
		afterID = args.AfterID
	}

	var filtered []council.Message
	for _, m := range result.Messages {
		if afterID != "" && m.ID <= afterID {
			continue
		}

		if args.Mode == "changelog" {
			if m.MessageType != "decision" && m.MessageType != "action" && m.MessageType != "summary" {
				continue
			}
		}

		filtered = append(filtered, mapClusterMessage(m))
	}

	if args.Mode == "summary" {
		var summary []council.Message
		seen := make(map[string]bool)
		// Go backwards to get latest per type
		for i := len(filtered) - 1; i >= 0; i-- {
			m := filtered[i]
			if !seen[m.MessageType] {
				seen[m.MessageType] = true
				summary = append([]council.Message{m}, summary...) // prepend
			}
		}
		messages = summary
	} else if limit > 0 && len(filtered) > limit {
		messages = filtered[len(filtered)-limit:]
	} else {
		messages = filtered
	}

	if result.Pinned != nil && afterID != "" {
		// Include pinned for context if doing afterID delta read
		pinnedMsg := mapClusterMessage(*result.Pinned)
		messages = append([]council.Message{pinnedMsg}, messages...)
	}

	transcript := council.FormatTranscript(room, messages)

	var b strings.Builder
	b.WriteString(transcript)
	if len(warnings) > 0 {
		b.WriteString("\n\n---\n")
		for _, w := range warnings {
			fmt.Fprintf(&b, "**Cluster Warning:** %s\n", w)
		}
	}

	return msg(b.String())
}

func (r *Registry) localTranscriptClusterResult(roomID string) *ClusterReadTranscriptResult {
	if r.Server == nil {
		return nil
	}
	room, err := r.Server.GetRoom(roomID)
	if err != nil {
		return nil
	}
	messages, err := r.Server.GetTranscript(roomID)
	if err != nil {
		return nil
	}
	result := &ClusterReadTranscriptResult{
		Room:     clusterRoomFromLocal(room),
		Messages: make([]ClusterSearchResult, 0, len(messages)),
	}
	for _, m := range messages {
		cm := clusterMessageFromLocal(m)
		result.Messages = append(result.Messages, cm)
		if m.Pinned {
			pinned := cm
			result.Pinned = &pinned
		}
	}
	return result
}

func (r *Registry) handleSearchMessagesCluster(args SearchMessagesInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	var results []ClusterSearchResult
	if r.Server != nil {
		effectiveRoomIDs := args.RoomIDs
		if args.RoomID != "" && args.RoomIDs == "" {
			effectiveRoomIDs = args.RoomID
		}
		limit := 20
		if args.Limit != "" {
			if _, err := fmt.Sscanf(args.Limit, "%d", &limit); err != nil {
				limit = 20
			}
		}
		local, err := r.Server.SearchMessagesByWorkItem(args.WorkItem, args.Query, args.Author, args.MessageType, args.Tags, effectiveRoomIDs, args.Project, args.Since, args.Until, limit)
		if err == nil {
			for _, m := range local {
				results = append(results, clusterMessageFromLocal(m))
			}
		}
	}

	params := map[string]any{
		"query":        args.Query,
		"author":       args.Author,
		"message_type": args.MessageType,
		"tags":         args.Tags,
		"room_id":      args.RoomID,
		"room_ids":     args.RoomIDs,
		"project":      args.Project,
		"since":        args.Since,
		"until":        args.Until,
		"limit":        args.Limit,
		"semantic":     args.Semantic,
		"work_item":    args.WorkItem,
	}

	raw, warnings, err := r.clusterCall("search_messages", params)
	if err != nil {
		if len(results) > 0 {
			warnings = append(warnings, fmt.Sprintf("peer fan-out unavailable: %s", err.Error()))
			return r.renderClusterSearch(args, results, warnings, "")
		}
		return nil, ToolOutput{}, clusterErr("search", err)
	}

	var remote []ClusterSearchResult
	if err := json.Unmarshal(raw, &remote); err != nil {
		return nil, ToolOutput{}, fmt.Errorf("decode cluster search results: %w", err)
	}
	results = localThenPeerRows(results, remote)
	// Every node returned up to limit rows; keep the first limit overall.
	searchLimit := 20
	if args.Limit != "" {
		if _, err := fmt.Sscanf(args.Limit, "%d", &searchLimit); err != nil {
			searchLimit = 20
		}
	}
	droppedPeerRows := 0
	if searchLimit > 0 && len(results) > searchLimit {
		for _, m := range results[searchLimit:] {
			if m.SourceNode != localSourceNode() {
				droppedPeerRows++
			}
		}
		results = results[:searchLimit]
	}

	if len(results) == 0 {
		var b strings.Builder
		b.WriteString("No messages found matching the given filters (cluster-wide).")
		b.WriteString("\n\nNote: message bodies are node-local — each node only matches against its own messages, and remote nodes fall back to keyword (not semantic) matching. An empty cluster result is not proof that nothing matches; try a node-local search or different terms.")
		formatClusterWarnings(&b, warnings)
		return msg(b.String())
	}

	truncationNote := ""
	if droppedPeerRows > 0 {
		truncationNote = fmt.Sprintf("%d more keyword match(es) from peers not shown (limit %d); raise limit or narrow the query.\n", droppedPeerRows, searchLimit)
	}
	return r.renderClusterSearch(args, results, warnings, truncationNote)
}

// localThenPeerRows puts every peer row after the local ones, each side in the
// order it arrived. Local rows are BM25-ranked and peer rows are LIKE matches,
// so no single order over both would mean anything. A message the local node
// already returned is not repeated from a peer.
func localThenPeerRows(local, peer []ClusterSearchResult) []ClusterSearchResult {
	seen := make(map[string]bool, len(local)+len(peer))
	out := make([]ClusterSearchResult, 0, len(local)+len(peer))
	for _, m := range local {
		seen[m.ID] = true
		out = append(out, m)
	}
	for _, m := range peer {
		if !seen[m.ID] {
			seen[m.ID] = true
			out = append(out, m)
		}
	}
	return out
}

// clusterRowLabel names a search row's origin. A peer row is a LIKE match, not
// a ranked one, and the label says so.
func clusterRowLabel(m ClusterSearchResult, hasQuery bool) string {
	if hasQuery && m.SourceNode != localSourceNode() {
		return "keyword match, " + m.SourceNode
	}
	return m.SourceNode
}

func dedupeClusterMessages(results []ClusterSearchResult) []ClusterSearchResult {
	byID := map[string]ClusterSearchResult{}
	for _, m := range results {
		if existing, ok := byID[m.ID]; !ok || existing.SourceNode != localSourceNode() {
			byID[m.ID] = m
		}
	}
	out := make([]ClusterSearchResult, 0, len(byID))
	for _, m := range byID {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (r *Registry) renderClusterSearch(args SearchMessagesInput, results []ClusterSearchResult, warnings []string, truncationNote string) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult
	var b strings.Builder
	fmt.Fprintf(&b, "Found %d message(s) across cluster:\n\n", len(results))

	if args.SummaryOnly == "true" {
		for _, m := range results {
			ts := m.Timestamp
			if len(ts) > 16 {
				ts = ts[:16]
			}
			excerpt := council.TruncateRunes(council.DisplayContent(mapClusterMessage(m)), excerptLimit(args.ExcerptChars), " ", 80)
			excerpt = strings.ReplaceAll(excerpt, "\n", " ")
			fmt.Fprintf(&b, "- [%s] #%s | %s | %s | %s | %s | %s\n", clusterRowLabel(m, args.Query != ""), m.ID, ts, m.Author, m.RoomID, m.MessageType, excerpt)
		}
	} else {
		for _, m := range results {
			snippet := council.DisplayContent(mapClusterMessage(m))
			if args.FullContent != "true" {
				snippet = council.TruncateRunes(snippet, 300, "", 0)
			}
			fmt.Fprintf(&b, "- [%s] **#%s** [%s] %s in **%s** (%s):\n  %s\n\n", clusterRowLabel(m, args.Query != ""), m.ID, m.Timestamp, m.Author, m.RoomID, m.MessageType, snippet)
		}
	}

	b.WriteString(truncationNote)
	formatClusterWarnings(&b, warnings)
	return msg(b.String())
}

// peerListClamp is the most rooms Phoenix returns per peer for one list_rooms
// call (the clamp in cluster_controller.ex and list_rooms_filtered).
const peerListClamp = 100

func (r *Registry) handleListRoomsCluster(args ListRoomsInput) (*mcp.CallToolResult, ListRoomsOutput, error) {
	// Same defaults as the local list_rooms: limit 50, and resolved rooms hidden
	// unless a status, search or related_to is given (status=all lifts it).
	limit := 50
	if args.Limit != "" {
		if _, err := fmt.Sscanf(args.Limit, "%d", &limit); err != nil {
			limit = 50
		}
	}
	offset := 0
	if args.Offset != "" {
		if _, err := fmt.Sscanf(args.Offset, "%d", &offset); err != nil {
			offset = 0
		}
	}
	status := args.Status
	hideResolved := false
	switch {
	case status == "all":
		status = ""
	case status == "" && args.Search == "" && args.RelatedTo == "":
		hideResolved = true
	}
	switch args.Archived {
	case "", "true", "false":
	default:
		return listRoomsResult(fmt.Sprintf("Error: archived must be 'true' or 'false', got '%s'.", args.Archived), newListRoomsOutput(nil, nil))
	}
	// Each node returns its first limit+offset rooms; the page is cut after the
	// merge, since a per-node offset would skip the wrong rows.
	window := limit + offset
	peerWindow := window
	if peerWindow > peerListClamp {
		peerWindow = peerListClamp
	}

	var results []ClusterRoomResult
	var localResolvedOpts council.ListRoomsOptions
	if r.Server != nil {
		var projectNotIn []string
		if args.ProjectNotIn != "" {
			for _, p := range strings.Split(args.ProjectNotIn, ",") {
				if p = strings.TrimSpace(p); p != "" {
					projectNotIn = append(projectNotIn, p)
				}
			}
		}
		opts := council.ListRoomsOptions{
			Archived:     args.Archived,
			Project:      args.Project,
			ProjectNotIn: projectNotIn,
			Tag:          args.Tag,
			Status:       status,
			Search:       args.Search,
			RelatedTo:    args.RelatedTo,
			Limit:        window,
		}
		if hideResolved {
			opts.ExcludeStatus = "resolved"
			localResolvedOpts = opts
			localResolvedOpts.ExcludeStatus, localResolvedOpts.Status = "", "resolved"
		}
		localRooms, err := r.Server.ListRoomsFiltered(opts)
		if err == nil {
			ids := make([]string, len(localRooms))
			for i, rm := range localRooms {
				ids[i] = rm.ID
			}
			counts := r.Server.GetMessageCounts()
			pins := r.Server.GetPinnedExcerpts(ids)
			activity := r.Server.GetLastActivity()
			for _, rm := range localRooms {
				cr := clusterRoomFromLocal(rm)
				if la, ok := activity[rm.ID]; ok {
					cr.LastActivity = la.UTC().Format("2006-01-02T15:04:05")
				}
				n := counts[rm.ID]
				cr.MessageCount = &n
				cr.PinnedExcerpt = pins[rm.ID]
				results = append(results, cr)
			}
		}
	}

	params := map[string]any{
		"project":        args.Project,
		"project_not_in": args.ProjectNotIn,
		"tag":            args.Tag,
		"status":         status,
		"search":         args.Search,
		"related_to":     args.RelatedTo,
		"archived":       args.Archived,
		"limit":          strconv.Itoa(peerWindow),
		"offset":         "0",
	}
	if hideResolved {
		// The peer drops resolved rooms before cutting to the window. A peer
		// on the previous release ignores this, so the rows are also filtered below.
		params["exclude_status"] = "resolved"
	}
	var windowWarnings []string
	if window > peerListClamp {
		windowWarnings = append(windowWarnings, fmt.Sprintf("limit+offset is %d but Phoenix returns at most the first %d rooms per peer; peer rooms past that are not shown", window, peerListClamp))
	}

	raw, warnings, err := r.clusterCall("list_rooms", params)
	warnings = append(warnings, windowWarnings...)
	if err != nil {
		if len(results) > 0 {
			warnings = append(warnings, fmt.Sprintf("peer fan-out unavailable: %s", err.Error()))
			omitted := 0
			if hideResolved && r.Server != nil {
				if n, cerr := r.Server.CountRooms(localResolvedOpts); cerr == nil {
					omitted = n
				}
			}
			return r.renderClusterRooms(args, results, warnings, omitted)
		}
		return nil, ListRoomsOutput{}, clusterErr("list rooms", err)
	}

	var remote []ClusterRoomResult
	if err := json.Unmarshal(raw, &remote); err != nil {
		return nil, ListRoomsOutput{}, fmt.Errorf("decode cluster room results: %w", err)
	}
	for _, rm := range remote {
		if hideResolved && rm.Status == "resolved" {
			continue
		}
		results = append(results, rm)
	}

	byID := map[string]ClusterRoomResult{}
	for _, rm := range results {
		if existing, ok := byID[rm.ID]; !ok || parseClusterTime(rm.UpdatedAt).After(parseClusterTime(existing.UpdatedAt)) {
			byID[rm.ID] = rm
		}
	}
	results = results[:0]
	for _, rm := range byID {
		results = append(results, rm)
	}
	sort.Slice(results, func(i, j int) bool {
		return parseClusterTime(results[i].UpdatedAt).After(parseClusterTime(results[j].UpdatedAt))
	})

	if offset > len(results) {
		offset = len(results)
	}
	results = results[offset:]
	if len(results) > limit {
		results = results[:limit]
	}

	omitted := 0
	if hideResolved {
		var counted bool
		var refWarnings []string
		omitted, refWarnings, counted = r.countClusterResolved(params)
		// A peer on the previous release may answer with a partial count; its
		// warning says so. Keep it, dropping any duplicate of a list warning.
		for _, w := range refWarnings {
			if !containsString(warnings, w) {
				warnings = append(warnings, w)
			}
		}
		if !counted {
			warnings = append(warnings, "resolved-room count covers this node only (peer count unavailable)")
			if r.Server != nil {
				if n, cerr := r.Server.CountRooms(localResolvedOpts); cerr == nil {
					omitted = n
				}
			}
		}
	}
	return r.renderClusterRooms(args, results, warnings, omitted)
}

// countClusterResolved asks the cluster for the ids of resolved rooms matching
// the same filters as the listing, and counts the distinct ids (Phoenix fans
// out to its own node too, so a room seen twice counts once). The bool is false
// when the call failed. The warnings are Phoenix's per-node notes (an older
// peer's count may be low) and must reach the caller.
func (r *Registry) countClusterResolved(listParams map[string]any) (int, []string, bool) {
	params := map[string]any{}
	for k, v := range listParams {
		params[k] = v
	}
	params["status"] = "resolved"
	delete(params, "limit")
	delete(params, "offset")
	delete(params, "exclude_status")
	raw, warnings, err := r.clusterCall("room_refs", params)
	if err != nil {
		return 0, nil, false
	}
	var refs []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(raw, &refs); err != nil {
		return 0, nil, false
	}
	ids := map[string]bool{}
	for _, ref := range refs {
		if ref.Status == "resolved" {
			ids[ref.ID] = true
		}
	}
	return len(ids), warnings, true
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (r *Registry) renderClusterRooms(args ListRoomsInput, results []ClusterRoomResult, warnings []string, omittedResolved int) (*mcp.CallToolResult, ListRoomsOutput, error) {
	hiddenNote := ""
	if omittedResolved > 0 {
		hiddenNote = fmt.Sprintf("\n(%d resolved room(s) not shown — pass status=resolved or status=all to include them.)\n", omittedResolved)
	}
	if len(results) == 0 {
		var b strings.Builder
		b.WriteString("No rooms found matching the given filters (cluster-wide).")
		b.WriteString(hiddenNote)
		formatClusterWarnings(&b, warnings)
		out := newListRoomsOutput(nil, warnings)
		out.OmittedResolved = omittedResolved
		return listRoomsResult(b.String(), out)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Found %d room(s) across cluster:\n\n", len(results))

	useVerbose := args.Verbose == "true" || args.Compact == "false"
	if !useVerbose {
		for _, rm := range results {
			topic := council.TruncateRunes(rm.Description, 60, "", 0)
			project := rm.Project
			if project == "" {
				project = "-"
			}
			updatedAt := rm.UpdatedAt
			if len(updatedAt) > 16 {
				updatedAt = updatedAt[:16]
			}
			// Message count and pinned excerpt come from the owning node; the read
			// cursor is node-local, so it is not shown here.
			counts := ""
			if rm.MessageCount != nil {
				counts = fmt.Sprintf(" | %d msgs", *rm.MessageCount)
			}
			if pin := listedPin(rm); pin != "" {
				counts += " | 📌 " + pin
			}
			status := rm.Status
			if at := parseClusterTime(rm.ArchivedAt); !at.IsZero() {
				status += " (archived " + utcStampMinute(at) + ")"
			}
			lastMsg := ""
			if la := parseClusterTime(rm.LastActivity); !la.IsZero() {
				lastMsg = " | last msg " + utcStampMinute(la)
			}
			fmt.Fprintf(&b, "- [%s] **%s** | %s | %s%s | %s | %s%s\n", rm.SourceNode, rm.ID, project, status, counts, topic, updatedAt, lastMsg)
		}
	} else {
		for _, rm := range results {
			fmt.Fprintf(&b, "- [%s] **%s** [%s]", rm.SourceNode, rm.ID, rm.Status)
			if rm.Project != "" {
				fmt.Fprintf(&b, " | project: %s", rm.Project)
			}
			if rm.Tags != "" {
				fmt.Fprintf(&b, " | tags: %s", rm.Tags)
			}
			fmt.Fprintf(&b, "\n  %s\n", rm.Description)
			if pin := listedPin(rm); pin != "" {
				fmt.Fprintf(&b, "  📌 %s\n", pin)
			}
			if rm.TechStack != "" {
				fmt.Fprintf(&b, "  Tech: %s\n", rm.TechStack)
			}
			if rm.RelatedRooms != "" {
				fmt.Fprintf(&b, "  Related: %s\n", mapClusterRoom(rm).RelatedDisplay())
			}
			fmt.Fprintf(&b, "  Last activity: %s\n", rm.UpdatedAt)
			if la := parseClusterTime(rm.LastActivity); !la.IsZero() {
				fmt.Fprintf(&b, "  Last message: %s\n", utcStamp(la))
			}
			if at := parseClusterTime(rm.ArchivedAt); !at.IsZero() {
				fmt.Fprintf(&b, "  Archived: %s\n", utcStamp(at))
			}
		}
	}

	b.WriteString(hiddenNote)
	formatClusterWarnings(&b, warnings)
	listed := make([]ListedRoom, 0, len(results))
	for _, rm := range results {
		listed = append(listed, listedRoomFromCluster(rm))
	}
	if !useVerbose {
		listed = compactListedRooms(listed)
	}
	out := newListRoomsOutput(listed, warnings)
	out.OmittedResolved = omittedResolved
	return listRoomsResult(b.String(), out)
}

func (r *Registry) handleRoomStatsCluster(args RoomStatsInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	var localStats []ClusterStatsResult
	if r.Server != nil {
		ids := splitRoomIDArgs(args.RoomID, args.RoomIDs)
		for _, id := range ids {
			stats, err := r.Server.GetRoomStats(id)
			if err == nil {
				localStats = append(localStats, clusterStatsFromLocal(stats))
			}
		}
	}

	params := map[string]any{
		"room_id":  args.RoomID,
		"room_ids": args.RoomIDs,
	}

	raw, warnings, err := r.clusterCall("room_stats", params)
	if err != nil {
		if len(localStats) > 0 {
			warnings = append(warnings, fmt.Sprintf("peer fan-out unavailable: %s", err.Error()))
			return r.renderClusterStats(localStats, warnings)
		}
		return msg(fmt.Sprintf("Error: cluster room stats failed: %s", err.Error()))
	}

	var stats *ClusterStatsResult
	if err := json.Unmarshal(raw, &stats); err != nil {
		return nil, ToolOutput{}, fmt.Errorf("decode cluster stats: %w", err)
	}

	results := localStats
	if stats != nil {
		results = append(results, *stats)
	}
	if len(results) == 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "Error: room '%s' not found on any cluster node.", args.RoomID)
		formatClusterWarnings(&b, warnings)
		return msg(b.String())
	}
	return r.renderClusterStats(bestClusterStats(results), warnings)
}

func splitRoomIDArgs(roomID, roomIDs string) []string {
	seen := map[string]bool{}
	var ids []string
	if roomIDs != "" {
		for _, id := range strings.Split(roomIDs, ",") {
			id = strings.TrimSpace(id)
			if id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if roomID != "" && !seen[roomID] {
		ids = append(ids, roomID)
	}
	return ids
}

func bestClusterStats(results []ClusterStatsResult) []ClusterStatsResult {
	byID := map[string]ClusterStatsResult{}
	for _, stats := range results {
		if existing, ok := byID[stats.RoomID]; !ok || stats.MessageCount > existing.MessageCount {
			byID[stats.RoomID] = stats
		}
	}
	out := make([]ClusterStatsResult, 0, len(byID))
	for _, stats := range byID {
		out = append(out, stats)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RoomID < out[j].RoomID })
	return out
}

func (r *Registry) renderClusterStats(results []ClusterStatsResult, warnings []string) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult
	var b strings.Builder
	for i, stats := range results {
		if i > 0 {
			b.WriteString("\n---\n")
		}
		fmt.Fprintf(&b, "[%s] **%s** [%s]\n", stats.SourceNode, stats.RoomID, stats.Status)
		fmt.Fprintf(&b, "**Messages:** %d\n", stats.MessageCount)
		if stats.LatestMessageID != "" {
			fmt.Fprintf(&b, "**Latest message ID:** %.8s\n", stats.LatestMessageID)
		}

		if len(stats.Participants) > 0 {
			var parts []string
			for author, count := range stats.Participants {
				parts = append(parts, fmt.Sprintf("%s (%d)", author, count))
			}
			fmt.Fprintf(&b, "**Participants:** %s\n", strings.Join(parts, ", "))
			if stats.FirstMessage != "" {
				fmt.Fprintf(&b, "**First message:** %s\n", stats.FirstMessage)
			}
			if stats.LastMessage != "" {
				fmt.Fprintf(&b, "**Last message:** %s\n", stats.LastMessage)
			}
		}

		if len(stats.TypeCounts) > 0 {
			var types []string
			for msgType, count := range stats.TypeCounts {
				types = append(types, fmt.Sprintf("%s: %d", msgType, count))
			}
			fmt.Fprintf(&b, "**Types:** %s\n", strings.Join(types, ", "))
		}
	}

	formatClusterWarnings(&b, warnings)
	return msg(b.String())
}

// listedPin is a peer's pinned excerpt flattened to one line and clipped to the
// same width as the local listing.
func listedPin(rm ClusterRoomResult) string {
	return council.TruncateRunes(strings.ReplaceAll(rm.PinnedExcerpt, "\n", " "), 60, " ", 40)
}
