package handlers

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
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
	url, err := r.peerMCPURL(owner, internalAckMentionsPath)
	if err != nil {
		return err
	}
	reqBody, err := json.Marshal(internalAckMentionsRequest{Author: author, IDs: ids})
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(clusterSecretHeader, r.ClusterSecret)

	resp, err := r.HTTPClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("proxy to %s: %w", owner, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return errPeerLacksEndpoint
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("owner node %s returned %d: %s", owner, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var out internalAckMentionsResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return fmt.Errorf("decode owner response: %w", err)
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
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		got := req.Header.Get(clusterSecretHeader)
		if r.ClusterSecret == "" || subtle.ConstantTimeCompare([]byte(got), []byte(r.ClusterSecret)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var in internalAckMentionsRequest
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		out := internalAckMentionsResponse{}
		if in.Author == "" || len(in.IDs) == 0 {
			out.Error = "author and ids are required"
		} else if err := r.Server.AckMentions(in.Author, in.IDs); err != nil {
			out.Error = err.Error()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
}
