package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

// updatePeerPair wires a caller to a fake owner node answering locate_room and,
// unless oldPeer, the owner's internal update_room endpoint.
func updatePeerPair(t *testing.T, oldPeer bool) (caller, owner *Registry, hits *atomic.Int32) {
	t.Helper()
	owner = setupHandlerTest(t)
	owner.ClusterSecret = "s3"
	caller = setupHandlerTest(t)
	caller.ClusterSecret = "s3"
	hits = &atomic.Int32{}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/internal/cluster/locate_room", func(w http.ResponseWriter, req *http.Request) {
		// Only rooms the owner really has are located, like Phoenix does.
		var body struct {
			RoomID string `json:"room_id"`
		}
		_ = json.NewDecoder(req.Body).Decode(&body)
		if _, err := owner.Server.GetRoom(body.RoomID); err != nil {
			_, _ = w.Write([]byte(`{"nodes":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"nodes":["council_hub@127.0.0.1"]}`))
	})
	if !oldPeer {
		h := owner.InternalUpdateRoomHandler()
		mux.HandleFunc(internalUpdatePath, func(w http.ResponseWriter, req *http.Request) {
			hits.Add(1)
			h(w, req)
		})
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	caller.PhoenixURL = srv.URL
	caller.HTTPClient = srv.Client()
	caller.PeerMCPPort = u.Port()
	return caller, owner, hits
}

func TestUpdateRoomForwardsAllFieldsToOwner(t *testing.T) {
	caller, owner, _ := updatePeerPair(t, false)
	mustCreateRoom(t, owner.Server, "far")
	mustCreateRoom(t, owner.Server, "sibling")

	res, _, _ := caller.handleUpdateRoom(context.Background(), nil, UpdateRoomInput{
		RoomID: "far", Topic: "new topic", Project: "proj", TechStack: "go",
		AddTags: "meta-feedback", SystemPrompt: "be brief", Repo: "owner/widget",
		WorkItems: "https://tracker.example/{id}", AddRelatedRooms: "sibling",
	})
	text := resultText(res)
	if !strings.Contains(text, "council_hub@127.0.0.1") || strings.Contains(text, "not found") {
		t.Fatalf("expected forwarded report naming the node, got: %s", text)
	}
	room, err := owner.Server.GetRoom("far")
	if err != nil {
		t.Fatal(err)
	}
	if room.Description != "new topic" || room.Project != "proj" || room.TechStack != "go" ||
		room.SystemPrompt != "be brief" || room.Repo != "owner/widget" || room.WorkItems != "https://tracker.example/{id}" ||
		!strings.Contains(room.Tags, "meta-feedback") || !strings.Contains(room.RelatedRooms, "sibling") {
		t.Errorf("patch should land on the owner: %+v", room)
	}
	if _, err := caller.Server.GetRoom("far"); err == nil {
		t.Errorf("no local shadow room may be created")
	}
	if !strings.Contains(text, "Current state") {
		t.Errorf("single-room reply should carry the owner's state: %s", text)
	}
}

func TestUpdateRoomForwardedRemoveTagsAndManagedTagsOwnerSide(t *testing.T) {
	caller, owner, _ := updatePeerPair(t, false)
	mustCreateRoom(t, owner.Server, "far")
	_ = owner.Server.UpdateRoom("far", "", "", "", "keep,drop", "", "", "", "")

	res, _, _ := caller.handleUpdateRoom(context.Background(), nil, UpdateRoomInput{RoomID: "far", AddTags: "stale,fresh", RemoveTags: "drop"})
	text := resultText(res)
	room, _ := owner.Server.GetRoom("far")
	if strings.Contains(room.Tags, "stale") || strings.Contains(room.Tags, "drop") || !strings.Contains(room.Tags, "fresh") || !strings.Contains(room.Tags, "keep") {
		t.Errorf("owner must apply its own tag rules, got tags %q", room.Tags)
	}
	if strings.Count(text, "ignored hub-managed tag") != 1 {
		t.Errorf("managed-tag note should appear exactly once: %s", text)
	}
}

func TestUpdateRoomOwnerFailureIsRelayedWithNode(t *testing.T) {
	caller, owner, _ := updatePeerPair(t, true)
	mustCreateRoom(t, owner.Server, "far")
	// Replace the peer with one whose update endpoint reports a failed step.
	mux := http.NewServeMux()
	mux.HandleFunc("/api/internal/cluster/locate_room", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"nodes":["council_hub@127.0.0.1"]}`))
	})
	mux.HandleFunc(internalUpdatePath, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":false,"result":"Error setting repo on 'far': boom"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	caller.PhoenixURL, caller.HTTPClient, caller.PeerMCPPort = srv.URL, srv.Client(), u.Port()

	res, _, _ := caller.handleUpdateRoom(context.Background(), nil, UpdateRoomInput{RoomID: "far", Repo: "x/y"})
	text := resultText(res)
	for _, want := range []string{"council_hub@127.0.0.1", "may have applied part", "boom"} {
		if !strings.Contains(text, want) {
			t.Errorf("want %q in: %s", want, text)
		}
	}
}

func TestInternalUpdateRoomHandlerValidatesWithOwnerRules(t *testing.T) {
	_, owner, _ := updatePeerPair(t, false)
	mustCreateRoom(t, owner.Server, "far")
	for body, want := range map[string]string{
		`{"room_id":"far"}`:                                             "at least one field",
		`{"room_id":"far","work_items":"nope"}`:                         "work_items must start with",
		`{"room_id":"far","related_rooms":"a","add_related_rooms":"b"}`: "not both",
	} {
		req := httptest.NewRequest(http.MethodPost, internalUpdatePath, strings.NewReader(body))
		req.Header.Set(clusterSecretHeader, "s3")
		rec := httptest.NewRecorder()
		owner.InternalUpdateRoomHandler().ServeHTTP(rec, req)
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: want %q, got %s", body, want, rec.Body.String())
		}
	}
}

func TestUpdateRoomOldPeerSaysNothingChanged(t *testing.T) {
	caller, owner, _ := updatePeerPair(t, true)
	mustCreateRoom(t, owner.Server, "far")

	res, _, _ := caller.handleUpdateRoom(context.Background(), nil, UpdateRoomInput{RoomID: "far", AddTags: "meta-feedback"})
	text := resultText(res)
	if !strings.Contains(text, "older version") || !strings.Contains(text, "Nothing was changed") || !strings.Contains(text, "council_hub@127.0.0.1") {
		t.Errorf("old peer should be named, nothing changed: %s", text)
	}
	if room, _ := owner.Server.GetRoom("far"); strings.Contains(room.Tags, "meta-feedback") {
		t.Errorf("room must be unchanged")
	}
}

func TestUpdateRoomOfflineOwnerFailsFast(t *testing.T) {
	const owner = "council_hub@10.0.0.9"
	caller, proxied := offlineOwnerCaller(t, owner)
	res, _, _ := caller.handleUpdateRoom(context.Background(), nil, UpdateRoomInput{RoomID: "far", AddTags: "x"})
	assertFailsFast(t, resultText(res), proxied, owner)
}

func TestUpdateRoomUnknownRoomStillNotFound(t *testing.T) {
	caller, _, hits := updatePeerPair(t, false)
	res, _, _ := caller.handleUpdateRoom(context.Background(), nil, UpdateRoomInput{RoomID: "nowhere", AddTags: "x"})
	if text := resultText(res); !strings.Contains(text, "not found") {
		t.Errorf("want the canonical not-found error, got: %s", text)
	}
	if hits.Load() != 0 {
		t.Errorf("nothing to forward to")
	}
}

func TestUpdateRoomBatchReportsEachRoom(t *testing.T) {
	caller, owner, _ := updatePeerPair(t, false)
	mustCreateRoom(t, caller.Server, "here")
	mustCreateRoom(t, owner.Server, "far")

	res, _, _ := caller.handleUpdateRoom(context.Background(), nil, UpdateRoomInput{RoomIDs: "here,far,ghost", AddTags: "meta-feedback"})
	text := resultText(res)
	if r, _ := caller.Server.GetRoom("here"); !strings.Contains(r.Tags, "meta-feedback") {
		t.Errorf("local room should be patched locally")
	}
	if r, _ := owner.Server.GetRoom("far"); !strings.Contains(r.Tags, "meta-feedback") {
		t.Errorf("peer room should be patched on the owner")
	}
	for _, want := range []string{"Summary", "patched here: here", "far (on council_hub@127.0.0.1)", "failed (nothing changed on these): ghost"} {
		if !strings.Contains(text, want) {
			t.Errorf("want %q in:\n%s", want, text)
		}
	}
}

func TestUpdateRoomBatchWithOldPeerReportsFailureAndPatchesRest(t *testing.T) {
	caller, owner, _ := updatePeerPair(t, true)
	mustCreateRoom(t, caller.Server, "here")
	mustCreateRoom(t, owner.Server, "far")

	res, _, _ := caller.handleUpdateRoom(context.Background(), nil, UpdateRoomInput{RoomIDs: "here,far", AddTags: "t1"})
	text := resultText(res)
	if r, _ := caller.Server.GetRoom("here"); !strings.Contains(r.Tags, "t1") {
		t.Errorf("local room should still be patched")
	}
	if !strings.Contains(text, "older version") || !strings.Contains(text, "failed (nothing changed on these): far (on council_hub@127.0.0.1)") {
		t.Errorf("partial result must be reported: %s", text)
	}
}

// Private is node-local. Forwarding visibility=private to the owner is allowed
// because the owner applies it on its own node; the reply says what that means.
func TestUpdateRoomForwardsPrivateAndExplainsIt(t *testing.T) {
	caller, owner, _ := updatePeerPair(t, false)
	mustCreateRoom(t, owner.Server, "far")

	res, _, _ := caller.handleUpdateRoom(context.Background(), nil, UpdateRoomInput{RoomID: "far", Visibility: "private"})
	text := resultText(res)
	if room, _ := owner.Server.GetRoom("far"); room.Visibility != "private" {
		t.Errorf("owner should now hold the room as private, got %q", room.Visibility)
	}
	if _, err := caller.Server.GetRoom("far"); err == nil {
		t.Errorf("visibility must not be set on a local shadow")
	}
	if !strings.Contains(text, "now private on node council_hub@127.0.0.1") || !strings.Contains(text, "session on that node") {
		t.Errorf("reply should explain private is node-local: %s", text)
	}
}

func TestInternalUpdateRoomHandlerRejectsBadSecretAndMissingRoom(t *testing.T) {
	_, owner, _ := updatePeerPair(t, false)
	req := httptest.NewRequest(http.MethodPost, internalUpdatePath, strings.NewReader(`{"room_id":"x","topic":"t"}`))
	req.Header.Set(clusterSecretHeader, "wrong")
	rec := httptest.NewRecorder()
	owner.InternalUpdateRoomHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("want 403, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, internalUpdatePath, strings.NewReader(`{"room_id":"nope","topic":"t"}`))
	req.Header.Set(clusterSecretHeader, "s3")
	rec = httptest.NewRecorder()
	owner.InternalUpdateRoomHandler().ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "not found on owner node") {
		t.Errorf("want not-found error, got %s", rec.Body.String())
	}
}
