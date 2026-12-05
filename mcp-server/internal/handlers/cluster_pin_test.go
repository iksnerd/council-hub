package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// peerPair wires a caller registry to a fake owner node: one httptest server that
// answers Phoenix's locate_room and (unless oldPeer) the owner's internal pin
// endpoint. The returned owner registry holds the room.
func peerPair(t *testing.T, oldPeer bool) (caller, owner *Registry) {
	t.Helper()
	owner = setupHandlerTest(t)
	owner.ClusterSecret = "s3"
	caller = setupHandlerTest(t)
	caller.ClusterSecret = "s3"

	mux := http.NewServeMux()
	mux.HandleFunc("/api/internal/cluster/locate_room", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"nodes":["council_hub@127.0.0.1"]}`))
	})
	if !oldPeer {
		mux.HandleFunc(internalPinPath, owner.InternalPinHandler())
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	u, _ := url.Parse(srv.URL)
	caller.PhoenixURL = srv.URL
	caller.HTTPClient = srv.Client()
	caller.PeerMCPPort = u.Port()
	return caller, owner
}

func TestPinMessageForwardsToOwner(t *testing.T) {
	caller, owner := peerPair(t, false)
	mustCreateRoom(t, owner.Server, "far")
	id := mustPost(t, owner.Server, "far", "peer", "pin me")

	res, _, _ := caller.handlePinMessage(context.Background(), nil, PinMessageInput{RoomID: "far", MessageID: id[:8]})
	text := resultText(res)
	if !strings.Contains(text, "forwarded to cluster node council_hub@127.0.0.1") || !strings.Contains(text, "pinned") {
		t.Fatalf("expected forwarded-pin report, got: %s", text)
	}
	msgs, _ := owner.Server.GetRecentMessages("far", 5)
	if len(msgs) != 1 || !msgs[0].Pinned {
		t.Errorf("pin should have landed on the owner: %+v", msgs)
	}
}

func TestPinMessageForwardedKeepsFreshPeerPin(t *testing.T) {
	caller, owner := peerPair(t, false)
	mustCreateRoom(t, owner.Server, "far2")
	first := mustPost(t, owner.Server, "far2", "peer", "peer pin")
	_, _ = owner.Server.PinMessage("far2", first)
	mine := mustPost(t, owner.Server, "far2", "me", "mine")

	res, _, _ := caller.handlePinMessage(context.Background(), nil, PinMessageInput{RoomID: "far2", MessageID: mine})
	text := resultText(res)
	if !strings.Contains(text, "NOT pinned") || !strings.Contains(text, "force=true") {
		t.Fatalf("owner should refuse and say how to force, got: %s", text)
	}
	if m, _ := owner.Server.GetPinnedMessage("far2"); m == nil || m.ID != first {
		t.Errorf("peer pin must survive on the owner: %+v", m)
	}

	res, _, _ = caller.handlePinMessage(context.Background(), nil, PinMessageInput{RoomID: "far2", MessageID: mine, Force: "true"})
	if text := resultText(res); strings.Contains(text, "NOT pinned") {
		t.Fatalf("force must be forwarded: %s", text)
	}
	if m, _ := owner.Server.GetPinnedMessage("far2"); m == nil || m.ID != mine {
		t.Errorf("forced pin should land on the owner: %+v", m)
	}
}

func TestPinMessageOldPeerSaysNothingChanged(t *testing.T) {
	caller, owner := peerPair(t, true)
	mustCreateRoom(t, owner.Server, "far")
	id := mustPost(t, owner.Server, "far", "peer", "pin me")

	res, _, _ := caller.handlePinMessage(context.Background(), nil, PinMessageInput{RoomID: "far", MessageID: id})
	text := resultText(res)
	if !strings.Contains(text, "older version") || !strings.Contains(text, "Nothing was changed") || !strings.Contains(text, "post_to_room(pin=true)") {
		t.Errorf("old peer should be named with remedy, got: %s", text)
	}
}

func TestInternalPinHandlerRejectsBadSecret(t *testing.T) {
	_, owner := peerPair(t, false)
	req := httptest.NewRequest(http.MethodPost, internalPinPath, strings.NewReader(`{"room_id":"x","message_id":"y"}`))
	req.Header.Set(clusterSecretHeader, "wrong")
	rec := httptest.NewRecorder()
	owner.InternalPinHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("want 403, got %d", rec.Code)
	}
}

func TestArchiveRoomPeerOwnedWritesNothing(t *testing.T) {
	caller, owner := peerPair(t, false)
	mustCreateRoom(t, owner.Server, "far")

	res, _, _ := caller.handleArchiveRoom(context.Background(), nil, ArchiveRoomInput{RoomID: "far", Delete: "true"})
	text := resultText(res)
	if !strings.Contains(text, "council_hub@127.0.0.1") || !strings.Contains(text, "Nothing was archived") {
		t.Errorf("expected owner + remedy up front, got: %s", text)
	}
	if archives, _ := caller.Server.ListArchives(); len(archives) != 0 {
		t.Errorf("no archive may be written locally: %v", archives)
	}
}

func TestPinMessageOldPeerRawDatabaseErrorIsReadable(t *testing.T) {
	caller, _ := peerPair(t, true)
	// An old peer answers a pin for an id it does not store with the raw error.
	mux := http.NewServeMux()
	mux.HandleFunc("/api/internal/cluster/locate_room", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"nodes":["council_hub@127.0.0.1"]}`))
	})
	mux.HandleFunc(internalPinPath, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"error":"sql: no rows in result set"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	caller.PhoenixURL = srv.URL
	caller.HTTPClient = srv.Client()
	caller.PeerMCPPort = u.Port()

	res, _, _ := caller.handlePinMessage(context.Background(), nil, PinMessageInput{RoomID: "far", MessageID: "deadbeef"})
	text := resultText(res)
	if strings.Contains(text, "sql:") || strings.Contains(text, "no rows") {
		t.Errorf("raw database error leaked: %s", text)
	}
	for _, want := range []string{"the pin could not be forwarded (nothing was changed)", "council_hub@127.0.0.1", "message id was not found on the owning node"} {
		if !strings.Contains(text, want) {
			t.Errorf("want %q in %s", want, text)
		}
	}
}

func TestPinMessageOtherPeerErrorsKeepTheirText(t *testing.T) {
	caller, _ := peerPair(t, true)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/internal/cluster/locate_room", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"nodes":["council_hub@127.0.0.1"]}`))
	})
	mux.HandleFunc(internalPinPath, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"error":"disk is full"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	caller.PhoenixURL = srv.URL
	caller.HTTPClient = srv.Client()
	caller.PeerMCPPort = u.Port()

	res, _, _ := caller.handlePinMessage(context.Background(), nil, PinMessageInput{RoomID: "far", MessageID: "deadbeef"})
	if text := resultText(res); !strings.Contains(text, "disk is full") {
		t.Errorf("other peer errors keep their text: %s", text)
	}
}
