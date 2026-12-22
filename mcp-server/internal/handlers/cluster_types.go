package handlers

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"council-hub/internal/council"
)

// wireTimeLayout is how timestamps travel between cluster nodes (UTC, no zone).
const wireTimeLayout = "2006-01-02T15:04:05"

// ClusterSearchResult represents a message from a cluster-wide search.
type ClusterSearchResult struct {
	ID          string `json:"id"`
	RoomID      string `json:"room_id"`
	Author      string `json:"author"`
	Content     string `json:"content"`
	MessageType string `json:"message_type"`
	IsSummary   bool   `json:"is_summary"`
	ReplyTo     string `json:"reply_to"`
	Pinned      bool   `json:"pinned"`
	Timestamp   string `json:"timestamp"`
	// RetractedAt is "" when live; non-empty means the receiving side must render
	// a tombstone instead of Content — the cluster-fan-out counterpart of the
	// local retracted_at/retracted_by columns. Render via
	// council.DisplayContent(mapClusterMessage(m)) so the tombstone logic stays
	// single-sourced.
	RetractedAt string `json:"retracted_at"`
	RetractedBy string `json:"retracted_by"`
	SourceNode  string `json:"source_node"`
}

// ClusterRoomResult represents a room from a cluster-wide listing.
type ClusterRoomResult struct {
	ID           string `json:"id"`
	Description  string `json:"description"`
	Status       string `json:"status"`
	Project      string `json:"project"`
	TechStack    string `json:"tech_stack"`
	Tags         string `json:"tags"`
	SystemPrompt string `json:"system_prompt"`
	RelatedRooms string `json:"related_rooms"`
	Repo         string `json:"repo"`
	WorkItems    string `json:"work_items"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
	SourceNode   string `json:"source_node"`
	// MessageCount is a pointer so a peer that predates the field (nil) is not
	// shown as an empty room. PinnedExcerpt is "" when nothing is pinned. The
	// read cursor is deliberately not carried: it is node-local state.
	MessageCount  *int   `json:"message_count"`
	PinnedExcerpt string `json:"pinned_excerpt"`
	// ArchivedAt, LastActivity and RelatedTypes come from peers on v0.64.0+; an
	// older peer omits them, which reads as empty here. Empty therefore means
	// "none or unknown", and the Phoenix reply carries the warning that says
	// which (never treat it as proof a room was not archived).
	ArchivedAt   string `json:"archived_at,omitempty"`
	LastActivity string `json:"last_activity,omitempty"`
	RelatedTypes string `json:"related_types,omitempty"`
}

// ClusterStatsResult represents room stats from a cluster-wide query.
type ClusterStatsResult struct {
	RoomID          string         `json:"room_id"`
	Status          string         `json:"status"`
	MessageCount    int            `json:"message_count"`
	Participants    map[string]int `json:"participants"`
	TypeCounts      map[string]int `json:"type_counts"`
	FirstMessage    string         `json:"first_message"`
	LastMessage     string         `json:"last_message"`
	LatestMessageID string         `json:"latest_message_id"`
	SourceNode      string         `json:"source_node"`
}

// ClusterReadTranscriptResult represents raw data to format a transcript.
type ClusterReadTranscriptResult struct {
	Room     ClusterRoomResult     `json:"room"`
	Messages []ClusterSearchResult `json:"messages"`
	Pinned   *ClusterSearchResult  `json:"pinned"`
}

// ClusterNotebookResult is one notebook timeline entry from a cluster-wide
// read_notebook fan-out: a message plus the owning room's repo (for {sha:...}
// resolution) and the source node.
type ClusterNotebookResult struct {
	ClusterSearchResult
	Repo      string `json:"repo"`
	WorkItems string `json:"work_items"`
}

type ClusterDigestResult struct {
	RoomID               string   `json:"room_id"`
	NewMessageCount      int      `json:"new_message_count"`
	LatestMessageExcerpt string   `json:"latest_message_excerpt"`
	PostedFrom           []string `json:"posted_from,omitempty"`
	SourceNode           string   `json:"source_node"`
	// The fields below are supplied by peers running v0.63.1+; an older peer
	// leaves them empty.
	LatestMessageID string `json:"latest_message_id"`
	LatestAuthor    string `json:"latest_author"`
	Tags            string `json:"tags"`
	// Pointers so an older peer that omits the counts (nil) differs from a
	// room that really has none (0).
	DecisionCount  *int `json:"decision_count"`
	SynthesisCount *int `json:"synthesis_count"`
}

func formatClusterWarnings(b *strings.Builder, warnings []string) {
	if len(warnings) > 0 {
		b.WriteString("\n---\n")
		for _, w := range warnings {
			fmt.Fprintf(b, "**Cluster Warning:** %s\n", w)
		}
	}
}

func parseClusterTime(ts string) time.Time {
	t, _ := time.Parse(wireTimeLayout, ts)
	return t
}

func mapClusterMessage(m ClusterSearchResult) council.Message {
	var retractedAt sql.NullTime
	if m.RetractedAt != "" {
		retractedAt = sql.NullTime{Time: parseClusterTime(m.RetractedAt), Valid: true}
	}
	return council.Message{
		ID:          m.ID,
		RoomID:      m.RoomID,
		Author:      m.Author,
		Content:     m.Content,
		MessageType: m.MessageType,
		IsSummary:   m.IsSummary,
		ReplyTo:     m.ReplyTo,
		Pinned:      m.Pinned,
		Timestamp:   parseClusterTime(m.Timestamp),
		RetractedAt: retractedAt,
		RetractedBy: m.RetractedBy,
	}
}

func mapClusterRoom(r ClusterRoomResult) council.Room {
	return council.Room{
		ID:           r.ID,
		Description:  r.Description,
		Status:       r.Status,
		Project:      r.Project,
		TechStack:    r.TechStack,
		Tags:         r.Tags,
		SystemPrompt: r.SystemPrompt,
		RelatedRooms: r.RelatedRooms,
		RelatedTypes: r.RelatedTypes,
		Repo:         r.Repo,
		WorkItems:    r.WorkItems,
		CreatedAt:    parseClusterTime(r.CreatedAt),
		UpdatedAt:    parseClusterTime(r.UpdatedAt),
	}
}

func localSourceNode() string {
	return "local"
}

func clusterMessageFromLocal(m council.Message) ClusterSearchResult {
	retractedAt := ""
	if m.RetractedAt.Valid {
		retractedAt = m.RetractedAt.Time.Format(wireTimeLayout)
	}
	return ClusterSearchResult{
		ID:          m.ID,
		RoomID:      m.RoomID,
		Author:      m.Author,
		Content:     m.Content,
		MessageType: m.MessageType,
		IsSummary:   m.IsSummary,
		ReplyTo:     m.ReplyTo,
		Pinned:      m.Pinned,
		Timestamp:   m.Timestamp.Format(wireTimeLayout),
		RetractedAt: retractedAt,
		RetractedBy: m.RetractedBy,
		SourceNode:  localSourceNode(),
	}
}

func clusterRoomFromLocal(r council.Room) ClusterRoomResult {
	archivedAt := ""
	if r.ArchivedAt != nil {
		archivedAt = r.ArchivedAt.UTC().Format(wireTimeLayout)
	}
	return ClusterRoomResult{
		ArchivedAt:   archivedAt,
		RelatedTypes: r.RelatedTypes,
		ID:           r.ID,
		Description:  r.Description,
		Status:       r.Status,
		Project:      r.Project,
		TechStack:    r.TechStack,
		Tags:         r.Tags,
		SystemPrompt: r.SystemPrompt,
		RelatedRooms: r.RelatedRooms,
		Repo:         r.Repo,
		WorkItems:    r.WorkItems,
		CreatedAt:    r.CreatedAt.Format(wireTimeLayout),
		UpdatedAt:    r.UpdatedAt.Format(wireTimeLayout),
		SourceNode:   localSourceNode(),
	}
}

func clusterStatsFromLocal(s council.RoomStats) ClusterStatsResult {
	return ClusterStatsResult{
		RoomID:          s.RoomID,
		Status:          s.Status,
		MessageCount:    s.MessageCount,
		Participants:    s.Participants,
		TypeCounts:      s.TypeCounts,
		FirstMessage:    s.FirstMessage.Format(wireTimeLayout),
		LastMessage:     s.LastMessage.Format(wireTimeLayout),
		LatestMessageID: s.LatestMessageID,
		SourceNode:      localSourceNode(),
	}
}

func clusterNotebookFromLocal(e council.NotebookEntry) ClusterNotebookResult {
	return ClusterNotebookResult{
		ClusterSearchResult: clusterMessageFromLocal(e.Message),
		Repo:                e.Repo,
		WorkItems:           e.WorkItems,
	}
}
