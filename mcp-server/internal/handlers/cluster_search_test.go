package handlers

import (
	"context"
	"council-hub/internal/council"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHandleSearchMessagesCluster(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{
					"id":           "abc12345",
					"room_id":      "test-room",
					"author":       "Claude",
					"content":      "Hello cluster",
					"message_type": "message",
					"timestamp":    "2026-04-01T12:00:00",
					"source_node":  "council_hub@10.0.0.5",
				},
			},
			"warnings": []string{},
		})
	}))
	defer server.Close()

	reg := &Registry{
		HTTPClient: &http.Client{Timeout: 5 * time.Second},
		PhoenixURL: server.URL,
	}

	args := SearchMessagesInput{
		Query:       "hello",
		ClusterWide: "true",
	}

	result, output, err := reg.handleSearchMessagesCluster(args)
	if err != nil {
		t.Fatalf("handleSearchMessagesCluster failed: %v", err)
	}

	text := resultText(result)
	if !strings.Contains(text, "1 message(s) across cluster") {
		t.Errorf("expected cluster header, got: %s", text)
	}
	if !strings.Contains(text, "council_hub@10.0.0.5") {
		t.Errorf("expected node tag in output, got: %s", text)
	}
	if output.Message == "" {
		t.Error("expected non-empty output message")
	}
}

func TestHandleSearchMessagesClusterFullContent(t *testing.T) {
	longContent := strings.Repeat("word ", 100) // 500 chars
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{
					"id":           "full-content-id",
					"room_id":      "test-room",
					"author":       "Claude",
					"content":      longContent,
					"message_type": "message",
					"timestamp":    "2026-04-01T12:00:00",
					"source_node":  "node@host",
				},
			},
			"warnings": []string{},
		})
	}))
	defer server.Close()

	reg := &Registry{
		HTTPClient: &http.Client{Timeout: 5 * time.Second},
		PhoenixURL: server.URL,
	}

	// 1. Test without full_content (should truncate)
	resultTruncated, _, _ := reg.handleSearchMessagesCluster(SearchMessagesInput{
		Query:       "word",
		ClusterWide: "true",
	})
	textTrunc := resultText(resultTruncated)
	if !strings.Contains(textTrunc, "...") {
		t.Errorf("expected truncated excerpt when full_content is not true")
	}

	// 2. Test with full_content (should NOT truncate)
	resultFull, _, _ := reg.handleSearchMessagesCluster(SearchMessagesInput{
		Query:       "word",
		FullContent: "true",
		ClusterWide: "true",
	})
	textFull := resultText(resultFull)
	if strings.Contains(textFull, "...") {
		t.Errorf("expected full excerpt, got truncation indicator '...': %s", textFull)
	}
	if len(textFull) < len(longContent) {
		t.Errorf("expected full length text")
	}
}

func TestHandleSearchMessagesBranching(t *testing.T) {
	// Verify that cluster_wide=true routes to cluster handler
	// and default routes to local handler
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "branch-room")
	mustPost(t, reg.Server, "branch-room", "Claude", "Hello local")

	// Local path (default)
	args := SearchMessagesInput{RoomID: "branch-room"}
	result, _, err := reg.handleSearchMessages(nil, nil, args)
	if err != nil {
		t.Fatalf("local search failed: %v", err)
	}
	text := resultText(result)
	if !strings.Contains(text, "Hello local") {
		t.Errorf("expected local result, got: %s", text)
	}

	// Cluster path includes local results even when Phoenix fan-out is unavailable.
	args.ClusterWide = "true"
	result, _, err = reg.handleSearchMessages(nil, nil, args)
	if err != nil {
		t.Fatalf("cluster search should not return error: %v", err)
	}
	text = resultText(result)
	if !strings.Contains(text, "Hello local") || !strings.Contains(text, "peer fan-out unavailable") {
		t.Errorf("expected local result plus peer warning, got: %s", text)
	}
}

func TestHandleSearchMessagesClusterSummaryOnly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{
					"id":           "abc12345-1234-5678-9012-123456789abc",
					"room_id":      "test-room",
					"author":       "Claude",
					"content":      "A short message for summary",
					"message_type": "thought",
					"timestamp":    "2026-04-01T12:00:00",
					"source_node":  "council_hub@10.0.0.5",
				},
			},
			"warnings": []string{},
		})
	}))
	defer server.Close()

	reg := &Registry{
		HTTPClient: &http.Client{Timeout: 5 * time.Second},
		PhoenixURL: server.URL,
	}

	args := SearchMessagesInput{
		Query:       "test",
		SummaryOnly: "true",
		ClusterWide: "true",
	}

	result, _, err := reg.handleSearchMessagesCluster(args)
	if err != nil {
		t.Fatalf("handleSearchMessagesCluster failed: %v", err)
	}

	text := resultText(result)
	// Summary mode uses compact pipe-delimited format
	if !strings.Contains(text, "council_hub@10.0.0.5") {
		t.Errorf("expected node tag in summary, got: %s", text)
	}
	if !strings.Contains(text, "thought") {
		t.Errorf("expected message type in summary, got: %s", text)
	}
}

func TestHandleSearchMessagesClusterSummaryExcerptTruncation(t *testing.T) {
	longContent := strings.Repeat("word ", 50) // 250 chars
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{
					"id":           "trunc-msg-id-1234-5678-9012-123456789abc",
					"room_id":      "test-room",
					"author":       "Claude",
					"content":      longContent,
					"message_type": "message",
					"timestamp":    "2026-04-01T12:00:00",
					"source_node":  "node@host",
				},
			},
			"warnings": []string{},
		})
	}))
	defer server.Close()

	reg := &Registry{
		HTTPClient: &http.Client{Timeout: 5 * time.Second},
		PhoenixURL: server.URL,
	}

	result, _, _ := reg.handleSearchMessagesCluster(SearchMessagesInput{
		Query:       "word",
		SummaryOnly: "true",
	})

	text := resultText(result)
	// Excerpt should be truncated to ~120 chars + "..."
	if !strings.Contains(text, "...") {
		t.Errorf("expected truncated excerpt, got: %s", text)
	}
}

func TestHandleSearchMessagesClusterEmpty(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"results":  []map[string]any{},
			"warnings": []string{"node@dead unreachable"},
		})
	}))
	defer server.Close()

	reg := &Registry{
		HTTPClient: &http.Client{Timeout: 5 * time.Second},
		PhoenixURL: server.URL,
	}

	result, _, err := reg.handleSearchMessagesCluster(SearchMessagesInput{Query: "test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := resultText(result)
	if !strings.Contains(text, "No messages found") {
		t.Errorf("expected no-results message, got: %s", text)
	}
	if !strings.Contains(text, "node@dead unreachable") {
		t.Errorf("expected warning in empty results, got: %s", text)
	}
}

func TestHandleGetMessagesCluster(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{
					"id":           "msg-123",
					"room_id":      "test-room",
					"author":       "Claude",
					"content":      "Test get_messages cluster",
					"message_type": "message",
					"timestamp":    "2026-04-01T12:00:00",
					"source_node":  "node@10.0.0.1",
				},
			},
			"warnings": []string{},
		})
	}))
	defer server.Close()

	reg := &Registry{
		HTTPClient: &http.Client{Timeout: 5 * time.Second},
		PhoenixURL: server.URL,
	}

	result, _, err := reg.handleGetMessagesCluster(GetMessagesInput{MessageIDs: "msg-123", ClusterWide: "true"})
	if err != nil {
		t.Fatalf("handleGetMessagesCluster failed: %v", err)
	}

	text := resultText(result)
	if !strings.Contains(text, "1 message(s) across cluster") {
		t.Errorf("expected cluster header, got: %s", text)
	}
	if !strings.Contains(text, "node@10.0.0.1") {
		t.Errorf("expected node tag, got: %s", text)
	}
	if !strings.Contains(text, "Test get_messages cluster") {
		t.Errorf("expected message content, got: %s", text)
	}
}

func TestHandleGetMessagesClusterEmpty(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"results":  []map[string]any{},
			"warnings": []string{},
		})
	}))
	defer server.Close()

	reg := &Registry{
		HTTPClient: &http.Client{Timeout: 5 * time.Second},
		PhoenixURL: server.URL,
	}

	result, _, err := reg.handleGetMessagesCluster(GetMessagesInput{MessageIDs: "nonexistent", ClusterWide: "true"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := resultText(result)
	if !strings.Contains(text, "No messages found on any cluster node") {
		t.Errorf("expected no-results message, got: %s", text)
	}
}

// Z2: delta reads cluster-wide must forward after_id to the Phoenix API.
func TestHandleGetMessagesClusterForwardsAfterID(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"results":  []map[string]any{},
			"warnings": []string{},
		})
	}))
	defer server.Close()

	reg := &Registry{
		HTTPClient: &http.Client{Timeout: 5 * time.Second},
		PhoenixURL: server.URL,
	}

	_, _, err := reg.handleGetMessagesCluster(GetMessagesInput{RoomID: "r1", AfterID: "msg-cursor", ClusterWide: "true"})
	if err != nil {
		t.Fatalf("handleGetMessagesCluster failed: %v", err)
	}

	if gotBody["after_id"] != "msg-cursor" {
		t.Errorf("expected after_id forwarded to Phoenix, got body: %v", gotBody)
	}
}

// Z3: empty cluster search must explain that message bodies are node-local.
func TestHandleSearchMessagesClusterEmptyNodeLocalNote(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"results":  []map[string]any{},
			"warnings": []string{"node@dead unreachable"},
		})
	}))
	defer server.Close()

	reg := &Registry{
		HTTPClient: &http.Client{Timeout: 5 * time.Second},
		PhoenixURL: server.URL,
	}

	result, _, err := reg.handleSearchMessagesCluster(SearchMessagesInput{Query: "nope", ClusterWide: "true"})
	if err != nil {
		t.Fatalf("handleSearchMessagesCluster failed: %v", err)
	}

	text := resultText(result)
	if !strings.Contains(text, "node-local") {
		t.Errorf("expected node-local explanation in empty result, got: %s", text)
	}
	if !strings.Contains(text, "**Cluster Warning:** node@dead unreachable") {
		t.Errorf("expected standardized Cluster Warning format, got: %s", text)
	}
}

func TestHandleGetMessagesClusterNamesMissingIDs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"id": "msg-123-full", "room_id": "r", "author": "a", "content": "hi", "message_type": "message",
					"timestamp": "2026-04-01T12:00:00", "source_node": "n@1"},
			},
			"warnings": []string{},
		})
	}))
	defer server.Close()
	reg := &Registry{HTTPClient: &http.Client{Timeout: 5 * time.Second}, PhoenixURL: server.URL}

	// msg-123 is a prefix of a returned id, so it counts as found.
	result, _, _ := reg.handleGetMessagesCluster(GetMessagesInput{MessageIDs: "msg-123, ghost-1,ghost-2", ClusterWide: "true"})
	text := resultText(result)
	if !strings.Contains(text, "Not found: ghost-1, ghost-2.") {
		t.Errorf("missing ids not named: %s", text)
	}
	if strings.Contains(text, "Not found: msg-123") || strings.Contains(text, ", msg-123") {
		t.Errorf("found prefix reported missing: %s", text)
	}

	// Nothing found at all keeps the cluster phrase and still names the ids.
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{}, "warnings": []string{}})
	}))
	defer empty.Close()
	reg.PhoenixURL = empty.URL
	result, _, _ = reg.handleGetMessagesCluster(GetMessagesInput{MessageIDs: "ghost-1", ClusterWide: "true"})
	text = resultText(result)
	if !strings.Contains(text, "No messages found on any cluster node") || !strings.Contains(text, "Not found: ghost-1.") {
		t.Errorf("empty case: %s", text)
	}
}

func TestSearchMessagesWorkItemLocalAndCluster(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "wi-h")
	mustPost(t, reg.Server, "wi-h", "alice", "shipped {wi:PROJ-7}")
	mustPost(t, reg.Server, "wi-h", "alice", "unrelated PROJ-7")

	res, _, err := reg.handleSearchMessages(context.Background(), nil, SearchMessagesInput{WorkItem: "PROJ-7", ClusterWide: "false"})
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(res)
	if !strings.Contains(text, "shipped") || strings.Contains(text, "unrelated") {
		t.Errorf("work_item filter wrong: %s", text)
	}

	res, _, _ = reg.handleSearchMessages(context.Background(), nil, SearchMessagesInput{WorkItem: "bad id}", ClusterWide: "false"})
	if !strings.Contains(resultText(res), "Error: work_item") {
		t.Errorf("invalid id not rejected: %s", resultText(res))
	}

	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{}, "warnings": []string{}})
	}))
	defer srv.Close()
	reg.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	reg.PhoenixURL = srv.URL
	_, _, _ = reg.handleSearchMessages(context.Background(), nil, SearchMessagesInput{WorkItem: "PROJ-7", ClusterWide: "true"})
	if body["work_item"] != "PROJ-7" {
		t.Errorf("work_item not forwarded to the fan-out: %v", body)
	}
}

// Local rows are BM25-ranked and peer rows are LIKE matches, so their order is
// not comparable: peer rows follow the local ones and say what they are.
func TestClusterSearchListsPeerRowsAfterLocalLabelledAsKeywordMatch(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "rank-room")
	mustPost(t, reg.Server, "rank-room", "alice", "zebrafish local hit")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{{
				"id": "zzzzzzzz", "room_id": "peer-room", "author": "bob",
				"content": "zebrafish peer hit", "message_type": "message",
				"timestamp": "2026-04-01T12:00:00", "source_node": "council_hub@10.0.0.9",
			}},
			"warnings": []string{},
		})
	}))
	defer srv.Close()
	reg.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	reg.PhoenixURL = srv.URL

	res, _, err := reg.handleSearchMessagesCluster(SearchMessagesInput{Query: "zebrafish", ClusterWide: "true"})
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(res)

	local := strings.Index(text, "zebrafish local hit")
	peer := strings.Index(text, "zebrafish peer hit")
	if local < 0 || peer < 0 || local > peer {
		t.Fatalf("want the local row before the peer row, got:\n%s", text)
	}
	if !strings.Contains(text, "[keyword match, council_hub@10.0.0.9]") {
		t.Errorf("peer row not labelled as a keyword match from its node:\n%s", text)
	}
	if !strings.Contains(text, "- [local] ") {
		t.Errorf("local row must not carry the keyword-match label:\n%s", text)
	}
}

func TestClusterSearchSaysHowManyPeerRowsTheLimitDropped(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "cut-room")
	mustPost(t, reg.Server, "cut-room", "alice", "quokka local one")
	mustPost(t, reg.Server, "cut-room", "alice", "quokka local two")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rows := []map[string]any{}
		for _, id := range []string{"p1", "p2", "p3"} {
			rows = append(rows, map[string]any{
				"id": id, "room_id": "peer-room", "author": "bob",
				"content": "quokka peer " + id, "message_type": "message",
				"timestamp": "2026-04-01T12:00:00", "source_node": "council_hub@10.0.0.9",
			})
		}
		json.NewEncoder(w).Encode(map[string]any{"results": rows, "warnings": []string{}})
	}))
	defer srv.Close()
	reg.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	reg.PhoenixURL = srv.URL

	res, _, err := reg.handleSearchMessagesCluster(SearchMessagesInput{Query: "quokka", Limit: "2", ClusterWide: "true"})
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(res)
	if strings.Contains(text, "quokka peer") {
		t.Errorf("peer rows should be cut by the limit:\n%s", text)
	}
	if !strings.Contains(text, "quokka local one") || !strings.Contains(text, "quokka local two") {
		t.Errorf("both local rows should be shown:\n%s", text)
	}
	if !strings.Contains(text, "3 more keyword match(es) from peers not shown (limit 2); raise limit or narrow the query.") {
		t.Errorf("missing truncation line:\n%s", text)
	}
}

func TestSearchMessagesTagsLocalSemanticAndCluster(t *testing.T) {
	reg := setupHandlerTest(t)
	ctx := context.Background()
	mustCreateRoom(t, reg.Server, "tag-h")
	if _, _, err := reg.Server.PostMessageOpts("tag-h", "alice", "tagged-hit", "note", "", "", "", council.PostOptions{Tags: "meta-feedback"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := reg.Server.PostMessageOpts("tag-h", "alice", "lookalike", "note", "", "", "", council.PostOptions{Tags: "meta-feedback-old"}); err != nil {
		t.Fatal(err)
	}
	mustPost(t, reg.Server, "tag-h", "alice", "untagged")

	// tags alone counts as a filter and matches whole tags only.
	res, _, err := reg.handleSearchMessages(ctx, nil, SearchMessagesInput{Tags: "meta-feedback", ClusterWide: "false"})
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(res)
	if !strings.Contains(text, "tagged-hit") || strings.Contains(text, "lookalike") || strings.Contains(text, "untagged") {
		t.Errorf("tags filter wrong: %s", text)
	}

	// Semantic search is node-local; it applies the tags filter rather than ignoring it.
	vec := make([]float32, 768)
	for i := range vec {
		vec[i] = 0.1
	}
	reg.Server.Embedder = &stubEmbedder{vec: vec}
	hits, err := reg.Server.SearchMessagesByWorkItem("", "tagged-hit", "", "", "", "tag-h", "", "", "", 5)
	if err != nil || len(hits) != 1 {
		t.Fatalf("setup: %v %d", err, len(hits))
	}
	all, _ := reg.Server.SearchMessagesByWorkItem("", "", "", "", "", "tag-h", "", "", "", 10)
	for _, m := range all {
		_ = reg.Server.StoreVector("message_vectors", m.ID, vec)
	}
	res, _, _ = reg.handleSearchMessages(ctx, nil, SearchMessagesInput{Tags: "meta-feedback", Query: "anything", Semantic: "true", ClusterWide: "false"})
	text = resultText(res)
	if !strings.Contains(text, "tagged-hit") || strings.Contains(text, "lookalike") || strings.Contains(text, "untagged") {
		t.Errorf("semantic path must apply tags: %s", text)
	}

	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{}, "warnings": []string{}})
	}))
	defer srv.Close()
	reg.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	reg.PhoenixURL = srv.URL
	_, _, _ = reg.handleSearchMessages(ctx, nil, SearchMessagesInput{Tags: "meta-feedback,tool-bug", ClusterWide: "true"})
	if body["tags"] != "meta-feedback,tool-bug" {
		t.Errorf("tags not forwarded to the fan-out: %v", body)
	}
}
