package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// peerRoomServer fakes the Phoenix fan-out: list_rooms answers with a room row,
// read_transcript with transcript (or a 500 when transcriptStatus != 200).
func peerRoomServer(t *testing.T, transcript map[string]any, transcriptStatus int, paths *[]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if paths != nil {
			*paths = append(*paths, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/read_transcript") {
			if transcriptStatus != http.StatusOK {
				w.WriteHeader(transcriptStatus)
				_, _ = w.Write([]byte("boom"))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": transcript, "warnings": []string{}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{
			{"id": "peer-room", "description": "peer topic", "status": "active", "updated_at": "2026-04-01T12:00:00", "source_node": "peer@10.0.0.2", "message_count": 4},
		}, "warnings": []string{}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func peerTranscript() map[string]any {
	pin := map[string]any{"id": "m1", "room_id": "peer-room", "author": "alice", "content": "PINNED-BODY", "message_type": "decision", "pinned": true, "timestamp": "2026-04-01T12:00:01"}
	return map[string]any{
		"room": map[string]any{"id": "peer-room", "description": "peer topic", "status": "active", "updated_at": "2026-04-01T12:00:00", "source_node": "peer@10.0.0.2"},
		"messages": []map[string]any{
			pin,
			{"id": "m2", "room_id": "peer-room", "author": "bob", "content": "THOUGHT-OLDEST", "message_type": "thought", "timestamp": "2026-04-01T12:00:02"},
			{"id": "m3", "room_id": "peer-room", "author": "bob", "content": "THOUGHT-MIDDLE", "message_type": "thought", "timestamp": "2026-04-01T12:00:03"},
			{"id": "m4", "room_id": "peer-room", "author": "bob", "content": "THOUGHT-NEWEST", "message_type": "thought", "timestamp": "2026-04-01T12:00:04"},
			{"id": "m5", "room_id": "peer-room", "author": "bob", "content": "RETRACTED-PLAN", "message_type": "plan", "retracted_at": "2026-04-01T12:00:06", "timestamp": "2026-04-01T12:00:05"},
			{"id": "m6", "room_id": "peer-room", "author": "bob", "content": "SUMMARY-ROW", "message_type": "synthesis", "is_summary": true, "timestamp": "2026-04-01T12:00:07"},
		},
		"pinned": pin,
	}
}

func TestReadRoomPeerOwnedShowsPinAndLatestPerType(t *testing.T) {
	var paths []string
	srv := peerRoomServer(t, peerTranscript(), http.StatusOK, &paths)
	reg := &Registry{HTTPClient: &http.Client{Timeout: 2 * time.Second}, PhoenixURL: srv.URL}

	res, _, err := reg.handleReadRoomCluster(ReadRoomInput{RoomID: "peer-room", ClusterWide: "true"})
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(res)
	for _, want := range []string{"peer topic", "Pinned", "PINNED-BODY", "Latest per type", "THOUGHT-NEWEST", "THOUGHT-MIDDLE"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	// Same bound as the local path: two per type; pinned shown once; retracted
	// and summary rows excluded.
	for _, bad := range []string{"THOUGHT-OLDEST", "RETRACTED-PLAN", "SUMMARY-ROW", "Room metadata only"} {
		if strings.Contains(text, bad) {
			t.Errorf("unexpected %q in:\n%s", bad, text)
		}
	}
	if strings.Count(text, "PINNED-BODY") != 1 {
		t.Errorf("pinned message should appear once:\n%s", text)
	}
}

func TestReadRoomPeerOwnedFallsBackWhenTranscriptUnavailable(t *testing.T) {
	srv := peerRoomServer(t, nil, http.StatusInternalServerError, nil)
	reg := &Registry{HTTPClient: &http.Client{Timeout: 2 * time.Second}, PhoenixURL: srv.URL}

	res, _, err := reg.handleReadRoomCluster(ReadRoomInput{RoomID: "peer-room", ClusterWide: "true"})
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(res)
	if !strings.Contains(text, "peer topic") {
		t.Errorf("header should still render:\n%s", text)
	}
	if !strings.Contains(text, "Room metadata only") || !strings.Contains(text, "owner transcript unavailable") {
		t.Errorf("expected metadata-only fallback with a reason:\n%s", text)
	}
}

func TestReadRoomPeerOwnedEmptyTranscriptSaysNoMessages(t *testing.T) {
	tr := peerTranscript()
	tr["messages"] = []map[string]any{}
	tr["pinned"] = nil
	srv := peerRoomServer(t, tr, http.StatusOK, nil)
	reg := &Registry{HTTPClient: &http.Client{Timeout: 2 * time.Second}, PhoenixURL: srv.URL}

	res, _, _ := reg.handleReadRoomCluster(ReadRoomInput{RoomID: "peer-room", ClusterWide: "true"})
	if !strings.Contains(resultText(res), "No messages yet") {
		t.Errorf("expected empty-room line:\n%s", resultText(res))
	}
}
