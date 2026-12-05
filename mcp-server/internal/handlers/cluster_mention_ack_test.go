package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

const mentionPeerNode = "council_hub@127.0.0.1"

// mentionPeerPair wires a caller to a fake peer. The fake Phoenix answers the
// unseen read the way the real cluster API does: the peer's own mentions after
// the peer's own cursor, oldest first. The ack receiver is the peer's real one.
func mentionPeerPair(t *testing.T) (caller, peer *Registry) {
	t.Helper()
	peer = setupHandlerTest(t)
	peer.ClusterSecret = "s3"
	caller = setupHandlerTest(t)
	caller.ClusterSecret = "s3"
	mustCreateRoom(t, peer.Server, "peer-room")
	mustCreateRoom(t, caller.Server, "local-room")

	mux := http.NewServeMux()
	mux.HandleFunc("/api/internal/cluster/get_mentions", func(w http.ResponseWriter, req *http.Request) {
		var in struct {
			Author string `json:"author"`
			Limit  int    `json:"limit"`
			Unseen bool   `json:"unseen"`
		}
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil || !in.Unseen {
			http.Error(w, "unseen read expected", http.StatusBadRequest)
			return
		}
		cursor, _ := peer.Server.GetMentionCursor(in.Author)
		msgs, _, err := peer.Server.GetMentionsAfter(in.Author, "", cursor, in.Limit)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		results := []ClusterMentionResult{}
		for _, m := range msgs {
			results = append(results, ClusterMentionResult{
				ID: m.ID, RoomID: m.RoomID, Author: m.Author, Content: m.Content,
				Timestamp: m.Timestamp.Format("2006-01-02 15:04:05"), SourceNode: mentionPeerNode,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results, "warnings": []string{}})
	})
	mux.HandleFunc(internalAckMentionsPath, peer.InternalAckMentionsHandler())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	u, _ := url.Parse(srv.URL)
	caller.PhoenixURL = srv.URL
	caller.HTTPClient = srv.Client()
	caller.PeerMCPPort = u.Port()
	return caller, peer
}

func clusterAck(t *testing.T, reg *Registry, limit int) string {
	t.Helper()
	res, _, err := reg.handleGetMentions(context.Background(), nil,
		GetMentionsInput{Author: "claude", Ack: "true", ClusterWide: "true", Limit: strconv.Itoa(limit)})
	if err != nil {
		t.Fatal(err)
	}
	return resultText(res)
}

func shownIDs(text string) []string {
	var ids []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "- **#") {
			ids = append(ids, strings.TrimPrefix(strings.SplitN(line, "**", 3)[1], "#"))
		}
	}
	return ids
}

func TestClusterAckDeliversEveryPeerMentionOnce(t *testing.T) {
	caller, peer := mentionPeerPair(t)
	var want []string
	for i := 0; i < 250; i++ {
		id, err := peer.Server.PostMessageWithMentions("peer-room", "alice", fmt.Sprintf("ping %d", i), "message", "", "claude")
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, id)
	}

	var got []string
	for call := 0; call < 3; call++ {
		ids := shownIDs(clusterAck(t, caller, 100))
		// Output is newest-first; delivery order is oldest-first across calls.
		for i := len(ids) - 1; i >= 0; i-- {
			got = append(got, ids[i])
		}
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("delivered %d ids, want all %d once and oldest first", len(got), len(want))
	}
	if text := clusterAck(t, caller, 100); len(shownIDs(text)) != 0 {
		t.Errorf("a fourth call must find nothing: %s", text)
	}
}

func TestClusterAckPeerWithLargerIDsDoesNotHideLaterLocalMentions(t *testing.T) {
	caller, peer := mentionPeerPair(t)
	peerID, err := peer.Server.PostMessageWithMentions("peer-room", "alice", "fast clock", "message", "", "claude")
	if err != nil {
		t.Fatal(err)
	}
	skewed := "ffffffff-ffff-7fff-bfff-ffffffffffff"
	if _, err := peer.Server.DB.Exec(`UPDATE messages SET id = ? WHERE id = ?`, skewed, peerID); err != nil {
		t.Fatal(err)
	}
	postPing(t, caller, "local-room", "local one", "claude")
	if text := clusterAck(t, caller, 100); !strings.Contains(text, "local one") || !strings.Contains(text, "fast clock") {
		t.Fatalf("first call: %s", text)
	}

	postPing(t, caller, "local-room", "local two", "claude")
	if text := clusterAck(t, caller, 100); !strings.Contains(text, "local two") {
		t.Fatalf("a later local mention was hidden by the peer's larger id: %s", text)
	}
}

func TestClusterAckReadWithoutAckRedelivers(t *testing.T) {
	caller, peer := mentionPeerPair(t)
	if _, err := peer.Server.PostMessageWithMentions("peer-room", "alice", "unacked", "message", "", "claude"); err != nil {
		t.Fatal(err)
	}
	// No ack mount on this peer: the read happens, the ack fails.
	peer.ClusterSecret = "other"
	first := clusterAck(t, caller, 100)
	if !strings.Contains(first, "unacked") || !strings.Contains(first, "will be delivered again") {
		t.Fatalf("first call: %s", first)
	}
	if second := clusterAck(t, caller, 100); !strings.Contains(second, "unacked") {
		t.Fatalf("a mention whose ack failed must be delivered again: %s", second)
	}
}

func TestClusterAckReachesOnlyTheOwningNode(t *testing.T) {
	caller, peer := mentionPeerPair(t)
	localID := postPing(t, caller, "local-room", "local ping", "claude")
	peerID, err := peer.Server.PostMessageWithMentions("peer-room", "alice", "peer ping", "message", "", "claude")
	if err != nil {
		t.Fatal(err)
	}
	clusterAck(t, caller, 100)

	if got, _ := caller.Server.GetMentionCursor("claude"); got != localID {
		t.Errorf("caller cursor = %q, want its own id %q", got, localID)
	}
	if got, _ := peer.Server.GetMentionCursor("claude"); got != peerID {
		t.Errorf("peer cursor = %q, want its own id %q", got, peerID)
	}
}

// oldMentionPeer is a peer on the previous release: its get_mentions has no
// unseen mode and ignores the flag, and it has no ack_mentions route. acks counts
// requests that reach the ack route.
func oldMentionPeer(t *testing.T, caller *Registry) (acks *atomic.Int32) {
	t.Helper()
	acks = &atomic.Int32{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/internal/cluster/get_mentions", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{{
				"id": "0190aaaa-0000-7000-8000-000000000001", "room_id": "old-room", "author": "alice",
				"content": "from the old peer", "timestamp": "2026-01-01 00:00:00",
				"source_node": mentionPeerNode, "untracked": true,
			}},
			"warnings": []string{mentionPeerNode + " runs an older version without get_unseen_mentions; its mentions are not tracked by a per-node cursor"},
		})
	})
	mux.HandleFunc(internalAckMentionsPath, func(w http.ResponseWriter, _ *http.Request) {
		acks.Add(1)
		http.NotFound(w, nil)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	caller.PhoenixURL = srv.URL
	caller.HTTPClient = srv.Client()
	caller.PeerMCPPort = u.Port()
	return acks
}

func TestClusterAckNeverAcksUntrackedMentionsFromAnOldPeer(t *testing.T) {
	caller := setupHandlerTest(t)
	caller.ClusterSecret = "s3"
	mustCreateRoom(t, caller.Server, "local-room")
	acks := oldMentionPeer(t, caller)
	postPing(t, caller, "local-room", "local one", "claude")

	first := clusterAck(t, caller, 100)
	second := clusterAck(t, caller, 100)

	if acks.Load() != 0 {
		t.Errorf("mentions from a peer without a per-node cursor must not be acked to it, got %d ack request(s)", acks.Load())
	}
	if !strings.Contains(first, "from the old peer") || !strings.Contains(second, "from the old peer") {
		t.Errorf("old peer mentions must be shown on every call:\nfirst: %s\nsecond: %s", first, second)
	}
	if strings.Contains(second, "local one") {
		t.Errorf("the local mention was acked on the first call and must not repeat: %s", second)
	}
	if got := strings.Count(first, "older version"); got != 1 {
		t.Errorf("want one readable warning, got %d in %s", got, first)
	}
}

func TestClusterAckPeerWithoutAckRouteIsReportedNotFatal(t *testing.T) {
	caller := setupHandlerTest(t)
	caller.ClusterSecret = "s3"
	mustCreateRoom(t, caller.Server, "local-room")
	acks := &atomic.Int32{}
	// A peer whose Phoenix is current but whose Go server predates the ack route:
	// the rows are tracked, so an ack is attempted and 404s.
	mux := http.NewServeMux()
	mux.HandleFunc("/api/internal/cluster/get_mentions", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{{
				"id": "0190aaaa-0000-7000-8000-000000000001", "room_id": "old-room", "author": "alice",
				"content": "tracked row", "timestamp": "2026-01-01 00:00:00", "source_node": mentionPeerNode,
			}},
			"warnings": []string{},
		})
	})
	mux.HandleFunc(internalAckMentionsPath, func(w http.ResponseWriter, _ *http.Request) {
		acks.Add(1)
		http.NotFound(w, nil)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	caller.PhoenixURL = srv.URL
	caller.HTTPClient = srv.Client()
	caller.PeerMCPPort = u.Port()

	text := clusterAck(t, caller, 100)

	if acks.Load() != 1 {
		t.Errorf("want one ack attempt, got %d", acks.Load())
	}
	for _, want := range []string{"tracked row", "older version that cannot record mention acks", "nothing was changed on it"} {
		if !strings.Contains(text, want) {
			t.Errorf("want %q in %s", want, text)
		}
	}
}

func postAck(t *testing.T, reg *Registry, secret, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, internalAckMentionsPath, strings.NewReader(body))
	if secret != "" {
		req.Header.Set(clusterSecretHeader, secret)
	}
	rec := httptest.NewRecorder()
	reg.InternalAckMentionsHandler().ServeHTTP(rec, req)
	return rec
}

func TestInternalAckMentionsRejectsWrongOrEmptySecret(t *testing.T) {
	_, peer := mentionPeerPair(t)
	id := postPing(t, peer, "peer-room", "ping", "claude")
	body := fmt.Sprintf(`{"author":"claude","ids":[%q]}`, id)

	for _, secret := range []string{"wrong", ""} {
		if rec := postAck(t, peer, secret, body); rec.Code != http.StatusForbidden {
			t.Errorf("secret %q: want 403, got %d", secret, rec.Code)
		}
	}
	if got, _ := peer.Server.GetMentionCursor("claude"); got != "" {
		t.Errorf("a rejected ack must not move the cursor, got %q", got)
	}
}

func TestInternalAckMentionsUnknownIDsChangeNothing(t *testing.T) {
	_, peer := mentionPeerPair(t)
	rec := postAck(t, peer, "s3", `{"author":"claude","ids":["0190aaaa-0000-7000-8000-00000000dead"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	var out internalAckMentionsResponse
	if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Error != "" {
		t.Errorf("ids this node does not store are not an error, got %q", out.Error)
	}
	if got, _ := peer.Server.GetMentionCursor("claude"); got != "" {
		t.Errorf("unknown ids must not move the cursor, got %q", got)
	}
}

func TestInternalAckMentionsAcksOnlyKnownIDs(t *testing.T) {
	_, peer := mentionPeerPair(t)
	first := postPing(t, peer, "peer-room", "first", "claude")
	postPing(t, peer, "peer-room", "second", "claude")
	unknown := "ffffffff-ffff-7fff-bfff-ffffffffffff"

	rec := postAck(t, peer, "s3", fmt.Sprintf(`{"author":"claude","ids":[%q,%q]}`, first, unknown))
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	if got, _ := peer.Server.GetMentionCursor("claude"); got != first {
		t.Errorf("cursor = %q, want the known id %q and not the larger unknown one", got, first)
	}
	cursor, _ := peer.Server.GetMentionCursor("claude")
	msgs, _, err := peer.Server.GetMentionsAfter("claude", "", cursor, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Content != "second" {
		t.Errorf("only the un-acked mention should remain, got %+v", msgs)
	}
}
