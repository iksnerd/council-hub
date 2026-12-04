package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// offlineOwnerCaller wires a caller to a Phoenix that still reports owner as the
// room's location but lists it under missing_peers. proxied counts requests that
// reach the owner's internal endpoints.
func offlineOwnerCaller(t *testing.T, owner string) (caller *Registry, proxied *atomic.Int32) {
	t.Helper()
	caller = setupHandlerTest(t)
	caller.ClusterSecret = "s3"
	proxied = &atomic.Int32{}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/internal/cluster/locate_room", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"nodes":["` + owner + `"]}`))
	})
	mux.HandleFunc("/api/internal/cluster/nodes", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"nodes":["n"],"missing_peers":["` + owner + `"]}`))
	})
	mux.HandleFunc("/api/internal/", func(w http.ResponseWriter, _ *http.Request) {
		proxied.Add(1)
		http.Error(w, "unreachable", http.StatusBadGateway)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	u, _ := url.Parse(srv.URL)
	caller.PhoenixURL = srv.URL
	caller.HTTPClient = srv.Client()
	caller.PeerMCPPort = u.Port()
	return caller, proxied
}

func assertFailsFast(t *testing.T, text string, proxied *atomic.Int32, owner string) {
	t.Helper()
	if proxied.Load() != 0 {
		t.Errorf("the write must not be forwarded to a node that is not connected")
	}
	for _, want := range []string{"owned by node " + owner, "not connected", "reads of this node still work"} {
		if !strings.Contains(text, want) {
			t.Errorf("want %q in %q", want, text)
		}
	}
}

func TestWritesToDisconnectedOwnerFailFast(t *testing.T) {
	const owner = "council_hub@10.0.0.9"
	caller, proxied := offlineOwnerCaller(t, owner)

	res, _, _ := caller.handlePostToRoom(context.Background(), nil, PostToRoomInput{RoomID: "far", Author: "a", Message: "hi", MessageType: "message"})
	assertFailsFast(t, resultText(res), proxied, owner)

	res, _, _ = caller.handleSignalStatus(context.Background(), nil, SignalStatusInput{RoomID: "far", Status: "resolved"})
	assertFailsFast(t, resultText(res), proxied, owner)

	res, _, _ = caller.handlePinMessage(context.Background(), nil, PinMessageInput{RoomID: "far", MessageID: "abcd1234"})
	assertFailsFast(t, resultText(res), proxied, owner)
}

// The room lookup is a substring search, so a short id can match more rooms than
// a default page holds. The exact room must still be reachable.
func TestPeerRoomLookupWindowReachesBeyondDefaultPage(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "dev")
	local, err := reg.Server.GetRoom("dev")
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var params map[string]any
		_ = json.NewDecoder(req.Body).Decode(&params)
		rooms := []map[string]any{}
		for i := 0; i < 60; i++ {
			rooms = append(rooms, map[string]any{"id": "dev-decoy-" + strconv.Itoa(i), "status": "active"})
		}
		// The exact room sorts past the default 50-row page.
		if limit, _ := params["limit"].(string); limit != "" && limit != "50" {
			rooms = append(rooms, map[string]any{"id": "dev", "status": "active", "updated_at": "2099-01-01T00:00:00", "source_node": "peer@10.0.0.2"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": rooms, "warnings": []string{}})
	}))
	t.Cleanup(srv.Close)
	reg.PhoenixURL = srv.URL
	reg.HTTPClient = srv.Client()

	if !reg.peerRoomBeatsLocal(local) {
		t.Error("a peer copy of the room beyond the first page was missed")
	}
}

// peersDownCaller wires a caller to a Phoenix that finds the room on no connected
// node while /cluster/nodes lists missing peers.
func peersDownCaller(t *testing.T, missingPeers string) *Registry {
	t.Helper()
	caller := setupHandlerTest(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/internal/cluster/locate_room", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"nodes":[]}`))
	})
	mux.HandleFunc("/api/internal/cluster/nodes", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"nodes":["n"],"missing_peers":[` + missingPeers + `]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	caller.PhoenixURL = srv.URL
	caller.HTTPClient = srv.Client()
	return caller
}

func TestNotFoundNamesDisconnectedPeersInsteadOfInvitingCreate(t *testing.T) {
	caller := peersDownCaller(t, `"alpha@host-a","beta@host-b"`)

	res, _, _ := caller.handlePostToRoom(context.Background(), nil, PostToRoomInput{RoomID: "far", Author: "a", Message: "hi", MessageType: "message"})
	text := resultText(res)

	for _, want := range []string{"Room 'far' not found", "2 known cluster peer(s) are not connected (alpha@host-a, beta@host-b)", "Do not create it until they are back."} {
		if !strings.Contains(text, want) {
			t.Errorf("want %q in %q", want, text)
		}
	}
	if strings.Contains(text, "get_or_create_room") {
		t.Errorf("must not invite creating a shadow room while peers are away: %q", text)
	}
}

func TestNotFoundWithNoMissingPeersKeepsCreateInvitation(t *testing.T) {
	caller := peersDownCaller(t, ``)

	res, _, _ := caller.handlePostToRoom(context.Background(), nil, PostToRoomInput{RoomID: "far", Author: "a", Message: "hi", MessageType: "message"})

	const want = "Error: Room 'far' not found. Use get_or_create_room(id=far, project=..., repo=...) to create it, or list_rooms(search=far) to look for it."
	if got := resultText(res); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRoomScopedReadNotFoundNamesDisconnectedPeers(t *testing.T) {
	caller := peersDownCaller(t, `"alpha@host-a"`)

	res, _, _ := caller.handleReadTranscript(context.Background(), nil, ReadTranscriptInput{RoomID: "far"})
	text := resultText(res)

	if !strings.Contains(text, "1 known cluster peer(s) are not connected (alpha@host-a)") {
		t.Errorf("read tool should carry the same hint: %q", text)
	}
}
