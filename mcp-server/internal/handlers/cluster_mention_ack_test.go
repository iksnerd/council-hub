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
