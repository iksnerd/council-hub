package handlers

import (
	"fmt"
	"net/http"
)

// internalAckMentionsPath is the owner-side receiver of a mention ack. The node
// that stores a mention owns the agent's cursor over it, so the caller sends
// each peer the ids that came from that peer and never compares ids across
// nodes.
const internalAckMentionsPath = "/api/internal/ack_mentions"

// internalAckMentionsRequest is the body sent to the node that owns the ids.
type internalAckMentionsRequest struct {
	Author string   `json:"author"`
	IDs    []string `json:"ids"`
}

// internalAckMentionsResponse is the owner's reply.
type internalAckMentionsResponse struct {
	Error string `json:"error"`
}

// proxyAckMentions sends ids to the node they came from, which records the
// receipts and advances its own cursor.
func (r *Registry) proxyAckMentions(owner, author string, ids []string) error {
	resp, err := r.doPeer(owner, internalAckMentionsPath, internalAckMentionsRequest{Author: author, IDs: ids})
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return errPeerLacksEndpoint
	}
	var out internalAckMentionsResponse
	if err := decodeOwner(resp, owner, &out); err != nil {
		return err
	}
	if out.Error != "" {
		return fmt.Errorf("owner node %s: %s", owner, out.Error)
	}
	return nil
}

// InternalAckMentionsHandler receives a mention ack proxied from a peer and
// applies it to this node's own cursor. Authenticated by the shared cluster
// secret. Mounted at POST /api/internal/ack_mentions.
func (r *Registry) InternalAckMentionsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		var in internalAckMentionsRequest
		if !r.decodeInternal(w, req, &in) {
			return
		}
		out := internalAckMentionsResponse{}
		if in.Author == "" || len(in.IDs) == 0 {
			out.Error = "author and ids are required"
		} else if err := r.Server.AckMentions(in.Author, in.IDs); err != nil {
			out.Error = err.Error()
		}
		writeJSON(w, out)
	}
}
