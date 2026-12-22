package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"council-hub/internal/council"
)

// internalPinRequest is the body forwarded to a peer node's internal pin endpoint.
// MessageID may be a short prefix: the owner resolves it against its own room.
type internalPinRequest struct {
	RoomID    string `json:"room_id"`
	MessageID string `json:"message_id"`
	Force     string `json:"force,omitempty"`
	// Author is the caller; a peer on a release that predates it ignores the field
	// and judges by the pinned message's author instead.
	Author string `json:"author,omitempty"`
}

// internalPinResponse is the owner's reply. Pinned is false when the call
// toggled an existing pin off.
type internalPinResponse struct {
	RoomID      string `json:"room_id"`
	MessageID   string `json:"message_id"`
	Pinned      bool   `json:"pinned"`
	ReplacedPin string `json:"replaced_pin,omitempty"`
	// Refusal is set when the owner withheld the pin (another author's fresh pin);
	// a previous-release owner never sets it and just replaces the pin.
	Refusal string `json:"refusal,omitempty"`
	Error   string `json:"error"`
}

// errPeerLacksEndpoint marks a 404 from a peer running a release that predates
// an internal endpoint (mixed-version cluster), so callers can say so instead of
// dumping an HTTP error.
var errPeerLacksEndpoint = errors.New("peer runs an older version without this endpoint")

// proxyPinMessage forwards a pin_message toggle to the node that owns the room.
func (r *Registry) proxyPinMessage(owner, roomID, messageID, force, author string) (internalPinResponse, error) {
	resp, err := r.doPeer(owner, internalPinPath, internalPinRequest{RoomID: roomID, MessageID: messageID, Force: force, Author: author})
	if err != nil {
		return internalPinResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return internalPinResponse{}, errPeerLacksEndpoint
	}
	var out internalPinResponse
	if err := decodeOwner(resp, owner, &out); err != nil {
		return internalPinResponse{}, err
	}
	if strings.Contains(out.Error, sql.ErrNoRows.Error()) {
		// A peer on the previous release returns the raw lookup error.
		return internalPinResponse{}, fmt.Errorf("owner node %s: that message id was not found on the owning node", owner)
	}
	if out.Error != "" {
		return internalPinResponse{}, fmt.Errorf("owner node %s: %s", owner, out.Error)
	}
	return out, nil
}

// InternalPinHandler receives a cross-node pin toggle proxied from a peer and
// applies it locally. Authenticated by the shared cluster secret. Mounted at
// POST /api/internal/pin_message.
func (r *Registry) InternalPinHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		var in internalPinRequest
		if !r.decodeInternal(w, req, &in) {
			return
		}
		if in.RoomID == "" || in.MessageID == "" {
			writeJSON(w, internalPinResponse{Error: "room_id and message_id are required"})
			return
		}
		if _, err := r.Server.GetRoom(in.RoomID); err != nil {
			writeJSON(w, internalPinResponse{Error: fmt.Sprintf("room '%s' not found on owner node", in.RoomID)})
			return
		}
		id := in.MessageID
		if resolved, rerr := r.resolveRef(id, in.RoomID); rerr != nil {
			var amb *council.ErrAmbiguousMessageID
			if errors.As(rerr, &amb) {
				writeJSON(w, internalPinResponse{Error: rerr.Error()})
				return
			}
		} else {
			id = resolved
		}
		if kept := r.pinGuard(in.RoomID, id, in.Force, in.Author); kept != nil {
			writeJSON(w, internalPinResponse{RoomID: in.RoomID, MessageID: id, Refusal: pinRefusalText(kept, in.RoomID, id)})
			return
		}
		pinned, replaced, err := r.Server.PinMessageReplacing(in.RoomID, id)
		if err != nil {
			writeJSON(w, internalPinResponse{Error: err.Error()})
			return
		}
		r.Server.Logger.Info("Cross-node pin applied", "room_id", in.RoomID, "msg_id", id, "pinned", pinned)
		writeJSON(w, internalPinResponse{RoomID: in.RoomID, MessageID: id, Pinned: pinned, ReplacedPin: replaced})
	}
}
