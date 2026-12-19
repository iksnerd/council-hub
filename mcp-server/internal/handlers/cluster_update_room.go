package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// internalUpdateRoomRequest is the body forwarded to a peer's internal
// update_room endpoint: the caller's patch exactly as given. The owner applies
// its own validation (hub-managed tags, linter-tag carry-over, related-room
// merge), so the sender does not pre-filter it.
type internalUpdateRoomRequest = UpdateRoomInput

// internalUpdateRoomResponse is the owner's reply. Result is the per-room text
// the owner would have shown a local caller; OK is false when a step failed
// (the owner may have applied part of the patch, as a local update can).
type internalUpdateRoomResponse struct {
	RoomID string `json:"room_id"`
	OK     bool   `json:"ok"`
	Result string `json:"result"`
	// Note is the owner's managed-tags note, if it dropped any.
	Note string `json:"note,omitempty"`
	// State is the room's metadata after the patch (single-room replies).
	State string `json:"state,omitempty"`
	Error string `json:"error"`
}

// proxyUpdateRoom forwards one room's patch to the node that owns it.
func (r *Registry) proxyUpdateRoom(owner, roomID string, patch UpdateRoomInput) (internalUpdateRoomResponse, error) {
	url, err := r.peerMCPURL(owner, internalUpdatePath)
	if err != nil {
		return internalUpdateRoomResponse{}, err
	}
	patch.RoomID, patch.RoomIDs, patch.WhereProject = roomID, "", ""
	reqBody, err := json.Marshal(patch)
	if err != nil {
		return internalUpdateRoomResponse{}, err
	}
	httpReq, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return internalUpdateRoomResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(clusterSecretHeader, r.ClusterSecret)

	resp, err := r.HTTPClient.Do(httpReq)
	if err != nil {
		return internalUpdateRoomResponse{}, fmt.Errorf("proxy to %s: %w", owner, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return internalUpdateRoomResponse{}, errPeerLacksEndpoint
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		return internalUpdateRoomResponse{}, fmt.Errorf("owner node %s returned %d: %s", owner, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var out internalUpdateRoomResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return internalUpdateRoomResponse{}, fmt.Errorf("decode owner response: %w", err)
	}
	if out.Error != "" {
		return internalUpdateRoomResponse{}, fmt.Errorf("owner node %s: %s", owner, out.Error)
	}
	return out, nil
}

// forwardRoomPatch sends one peer-owned room's patch to its owner and renders
// the outcome in the wording pin_message uses: which node it went to, and when
// it did not go, that nothing was changed on the room and why. ownerNote is the
// owner's managed-tags note, for the caller to append once.
func (r *Registry) forwardRoomPatch(owner, roomID string, patch UpdateRoomInput, single bool) (text string, ok bool, ownerNote string) {
	if offline := r.ownerOfflineError(roomID, owner); offline != "" {
		return offline, false, ""
	}
	out, err := r.proxyUpdateRoom(owner, roomID, patch)
	if errors.Is(err, errPeerLacksEndpoint) {
		return fmt.Sprintf("Error: room '%s' lives on cluster node '%s', which runs an older version that cannot take a forwarded update_room. Nothing was changed on that room. Run update_room from a session on that node.", roomID, owner), false, ""
	}
	if err != nil {
		return fmt.Sprintf("Error: room '%s' is owned by cluster node '%s' but the update could not be forwarded (nothing was changed): %s", roomID, owner, err.Error()), false, ""
	}
	if !out.OK {
		return fmt.Sprintf("Error: room '%s' is owned by cluster node '%s', which refused or failed the patch (it may have applied part of it): %s", roomID, owner, strings.TrimSpace(out.Result)), false, out.Note
	}
	r.Server.Logger.Info("Room update proxied to owner", "room_id", roomID, "owner", owner)
	var b strings.Builder
	fmt.Fprintf(&b, "Room '%s' is on cluster node %s; the patch was applied there.\n%s", roomID, owner, out.Result)
	if single && out.State != "" {
		b.WriteString(out.State)
	}
	if strings.EqualFold(strings.TrimSpace(patch.Visibility), "private") {
		fmt.Fprintf(&b, "\nNote: '%s' is now private on node %s (node-local). Peers can no longer find it, so later changes must be made from a session on that node.", roomID, owner)
	}
	return b.String(), true, out.Note
}

// InternalUpdateRoomHandler receives a cross-node update_room patch proxied from
// a peer and applies it to a room this node owns, through the same code path as a
// local update_room. Authenticated by the shared cluster secret. Mounted at
// POST /api/internal/update_room.
func (r *Registry) InternalUpdateRoomHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !r.clusterSecretOK(req) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var in internalUpdateRoomRequest
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		writeJSON := func(v internalUpdateRoomResponse) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		if in.RoomID == "" {
			writeJSON(internalUpdateRoomResponse{Error: "room_id is required"})
			return
		}
		if _, err := r.Server.GetRoom(in.RoomID); err != nil {
			writeJSON(internalUpdateRoomResponse{Error: fmt.Sprintf("room '%s' not found on owner node", in.RoomID)})
			return
		}
		if msg := validateRoomPatch(in); msg != "" {
			writeJSON(internalUpdateRoomResponse{Error: msg})
			return
		}
		args, overwrite, note := normalizeRoomPatch(in)
		text, ok := r.applyRoomPatch(in.RoomID, args, overwrite, roomPatchFieldsLabel(args))
		r.Server.Logger.Info("Cross-node room update applied", "room_id", in.RoomID, "ok", ok)
		writeJSON(internalUpdateRoomResponse{RoomID: in.RoomID, OK: ok, Result: text, Note: strings.TrimSpace(note), State: r.roomStateBlock(in.RoomID)})
	}
}
