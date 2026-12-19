package handlers

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"council-hub/internal/council"
)

// clusterSecretHeader authenticates cross-node write proxies. The value is the
// shared RELEASE_COOKIE, which is already required for Erlang clustering, so no
// new secret needs provisioning.
const clusterSecretHeader = "X-Council-Cluster-Secret"

// Internal cross-node endpoint paths, shared by the proxy helpers here and the
// route table in main.go.
const (
	internalPostPath   = "/api/internal/post_to_room"
	internalStatusPath = "/api/internal/signal_status"
	internalPinPath    = "/api/internal/pin_message"
	internalUpdatePath = "/api/internal/update_room"
)

// internalPostRequest is the body forwarded to a peer node's internal write endpoint.
type internalPostRequest struct {
	RoomID      string `json:"room_id"`
	Author      string `json:"author"`
	Message     string `json:"message"`
	MessageType string `json:"message_type"`
	ReplyTo     string `json:"reply_to"`
	Mentions    string `json:"mentions"`
	Supersedes  string `json:"supersedes"`
	Pin         string `json:"pin"`
	// The fields below are applied by the owner through the same applyPost the
	// local handler uses, so a proxied post behaves exactly like a local one.
	Force          string `json:"force,omitempty"`
	Reopen         string `json:"reopen,omitempty"`
	Tags           string `json:"tags,omitempty"`
	Links          string `json:"links,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	PostedFrom     string `json:"posted_from,omitempty"`
}

// internalStatusRequest is the body forwarded to a peer node's internal status endpoint.
type internalStatusRequest struct {
	RoomID string `json:"room_id"`
	Status string `json:"status"`
}

// internalStatusResponse is the peer node's reply after applying the status change.
type internalStatusResponse struct {
	RoomID string `json:"room_id"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

// internalPostResponse is the peer node's reply after writing the message locally.
type internalPostResponse struct {
	MessageID string `json:"message_id"`
	RoomID    string `json:"room_id"`
	// Pinned reports whether a requested pin actually landed on the owner. A
	// failed pin doesn't fail the write (the message is already stored), so the
	// caller needs this to avoid claiming a pin that didn't happen.
	Pinned bool `json:"pinned"`
	// ReplacedPin is the ID of the pin the new one displaced, empty when the room
	// had none. An older owner never sets it, which reads as "nothing replaced"
	// rather than claiming a replacement that may not have happened.
	ReplacedPin string `json:"replaced_pin,omitempty"`
	// PinRefused: the owner withheld the pin because it would replace another
	// author's fresh one (needs force=true). Distinct from a pin that failed.
	PinRefused  bool     `json:"pin_refused,omitempty"`
	Duplicate   bool     `json:"duplicate,omitempty"`
	Reopened    bool     `json:"reopened,omitempty"`
	WasResolved bool     `json:"was_resolved,omitempty"`
	Notes       []string `json:"notes,omitempty"`
	Error       string   `json:"error"`
}

// locateRoomOwner asks Phoenix which cluster node owns a (public) room. Returns
// the owning node name, or "" if no node owns it / cluster is not configured.
// Private rooms are never reported (the Phoenix fan-out gate excludes them).
func (r *Registry) locateRoomOwner(roomID string) (string, error) {
	if r.HTTPClient == nil || r.PhoenixURL == "" {
		return "", nil
	}

	body, err := json.Marshal(map[string]any{"room_id": roomID})
	if err != nil {
		return "", err
	}

	url := r.PhoenixURL + "/api/internal/cluster/locate_room"
	resp, err := r.HTTPClient.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("locate_room call: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("locate_room returned %d: %s", resp.StatusCode, string(msg))
	}

	var raw struct {
		Nodes    []string `json:"nodes"`
		Warnings []string `json:"warnings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return "", fmt.Errorf("decode locate_room: %w", err)
	}

	// post_to_room only locates when the room is missing locally, so the owner is
	// never this node — the first reported node is the remote owner.
	if len(raw.Nodes) > 0 {
		return raw.Nodes[0], nil
	}
	return "", nil
}

// peerMCPURL turns a node name like "council_hub@10.0.0.5" plus an internal
// endpoint path into that node's URL, e.g.
// "http://10.0.0.5:3001/api/internal/post_to_room".
func (r *Registry) peerMCPURL(node, path string) (string, error) {
	at := strings.LastIndex(node, "@")
	if at < 0 || at == len(node)-1 {
		return "", fmt.Errorf("cannot derive host from node name %q", node)
	}
	host := node[at+1:]
	port := r.PeerMCPPort
	if port == "" {
		port = "3001"
	}
	return fmt.Sprintf("http://%s:%s%s", host, port, path), nil
}

// proxyPostToRoom forwards a post_to_room write to the node that owns the room.
// Returns the new message ID and whether a requested pin landed there.
func (r *Registry) proxyPostToRoom(owner string, in internalPostRequest) (postOutcome, error) {
	url, err := r.peerMCPURL(owner, internalPostPath)
	if err != nil {
		return postOutcome{}, err
	}

	// Workspace is deliberately absent: a shared working tree is a fact about the
	// *poster's* machine, so it is recorded on this node before the proxy and must
	// not be replayed onto the owner's, where that path describes nothing. The
	// derived posted_from label travels instead.
	reqBody, err := json.Marshal(in)
	if err != nil {
		return postOutcome{}, err
	}

	httpReq, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return postOutcome{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(clusterSecretHeader, r.ClusterSecret)

	resp, err := r.HTTPClient.Do(httpReq)
	if err != nil {
		return postOutcome{}, fmt.Errorf("proxy to %s: %w", owner, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		return postOutcome{}, fmt.Errorf("owner node %s returned %d: %s", owner, resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	var out internalPostResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return postOutcome{}, fmt.Errorf("decode owner response: %w", err)
	}
	if out.Error != "" {
		return postOutcome{}, fmt.Errorf("owner node %s: %s", owner, out.Error)
	}
	return postOutcome{
		MessageID: out.MessageID, Duplicate: out.Duplicate, Pinned: out.Pinned, PinRefused: out.PinRefused,
		ReplacedPin: out.ReplacedPin, Reopened: out.Reopened, WasResolved: out.WasResolved, Notes: out.Notes,
	}, nil
}

// ownerOfflineError returns the fail-fast message for a write whose owner is
// known but not connected, or "" when the write can be forwarded. It asks
// Phoenix afresh instead of using the cached node count: a cache that is up to
// nodeCountTTL old would refuse a write to a peer that has just reconnected. A
// failed lookup returns "" so the forward is still attempted and reports its
// own error.
func (r *Registry) ownerOfflineError(roomID, owner string) string {
	_, missing, failed := r.fetchClusterNodeCount()
	if failed || !containsString(missing, owner) {
		return ""
	}
	return fmt.Sprintf("Error: room '%s' is owned by node %s, which is not connected; reads of this node still work. Nothing was written.", roomID, owner)
}

// disconnectedPeersNote is the not-found suffix for a room that no connected
// node has while known peers are away: locate_room only sees connected nodes, so
// the room may be on one of them, and creating it here would shadow it. Returns
// "" when no peer is missing or the lookup failed.
func (r *Registry) disconnectedPeersNote() string {
	_, missing, failed := r.fetchClusterNodeCount()
	if failed || len(missing) == 0 {
		return ""
	}
	return fmt.Sprintf(" %d known cluster peer(s) are not connected (%s); the room may live there. Do not create it until they are back.", len(missing), strings.Join(missing, ", "))
}

// clusterSecretOK reports whether an internal request carries the cluster
// secret. Cross-node writes require it: an unset secret rejects everything, and
// the constant-time compare avoids leaking the secret through response timing.
func (r *Registry) clusterSecretOK(req *http.Request) bool {
	got := req.Header.Get(clusterSecretHeader)
	return r.ClusterSecret != "" && subtle.ConstantTimeCompare([]byte(got), []byte(r.ClusterSecret)) == 1
}

// Remedies for remoteRoomNote, matching what the calling tool can actually offer.
const (
	remedyClusterRead = "retry with cluster_wide=true"
	remedyLocalOnly   = "this tool is local-only — run it from a session on that node"
)

// remoteRoomNote turns "room not found" into the truth when a cluster peer owns
// the room. Left un-annotated, that error is indistinguishable from "this room
// does not exist", so the reasonable next move is to create it — producing
// exactly the local shadow room that create_room's conflict guard exists to
// prevent. Returns "" when no peer owns it (genuinely missing) or the cluster
// isn't configured, so non-clustered deployments see no change.
//
// When no connected peer has it but known peers are away, it says the room may
// live there (disconnectedPeersNote).
//
// Costs one locate_room round trip, so call it only on the error path, and
// never in a loop over many room IDs.
func (r *Registry) remoteRoomNote(roomID, remedy string) string {
	owner, err := r.locateRoomOwner(roomID)
	if err != nil {
		return ""
	}
	if owner == "" {
		return r.disconnectedPeersNote()
	}
	return fmt.Sprintf(" It lives on cluster node '%s' — %s.", owner, remedy)
}

// proxyStatusUpdate forwards a signal_status change to the node that owns the room.
// Status is a room-metadata write, so it must land on the owner the same way a
// message does — otherwise a room can be closed out from any node (post_to_room
// already proxies) while its status flip silently 404s, leaving the Knowledge
// Linter flagging a room whose work is finished and recorded.
func (r *Registry) proxyStatusUpdate(owner, roomID, status string) error {
	url, err := r.peerMCPURL(owner, internalStatusPath)
	if err != nil {
		return err
	}

	reqBody, err := json.Marshal(internalStatusRequest{RoomID: roomID, Status: status})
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

	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("owner node %s returned %d: %s", owner, resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	var out internalStatusResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return fmt.Errorf("decode owner response: %w", err)
	}
	if out.Error != "" {
		return fmt.Errorf("owner node %s: %s", owner, out.Error)
	}
	return nil
}

// InternalStatusHandler receives a cross-node status change proxied from a peer
// Go server and applies it locally. Authenticated by the shared cluster secret,
// exactly like InternalPostHandler. Mounted at POST /api/internal/signal_status.
func (r *Registry) InternalStatusHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		if !r.clusterSecretOK(req) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		var in internalStatusRequest
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		writeJSON := func(v internalStatusResponse) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}

		if in.RoomID == "" || in.Status == "" {
			writeJSON(internalStatusResponse{Error: "room_id and status are required"})
			return
		}
		// Re-validate here rather than trusting the calling node: this endpoint is
		// reachable by any peer holding the cluster secret, not only by our own
		// signal_status handler.
		if !validRoomStatuses[in.Status] {
			writeJSON(internalStatusResponse{Error: fmt.Sprintf("invalid status '%s'", in.Status)})
			return
		}

		if err := r.Server.UpdateStatus(in.RoomID, in.Status); err != nil {
			r.Server.Logger.Error("Cross-node status change failed", "room_id", in.RoomID, "error", err)
			writeJSON(internalStatusResponse{Error: err.Error()})
			return
		}

		r.Server.Logger.Info("Cross-node status change applied", "room_id", in.RoomID, "status", in.Status)
		writeJSON(internalStatusResponse{RoomID: in.RoomID, Status: in.Status})
	}
}

// InternalPostHandler receives a cross-node write proxied from a peer Go server
// and applies it to the local database. Authenticated by the shared cluster
// secret. Mounted at POST /api/internal/post_to_room.
func (r *Registry) InternalPostHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// Cross-node writes require a shared secret. Reject if unset or mismatched.
		// Constant-time compare avoids leaking the secret via response timing.
		if !r.clusterSecretOK(req) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		var in internalPostRequest
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		writeJSON := func(v internalPostResponse) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}

		if in.RoomID == "" || in.Author == "" || in.Message == "" {
			writeJSON(internalPostResponse{Error: "room_id, author, and message are required"})
			return
		}

		// The room must exist locally on this (owner) node.
		if _, err := r.Server.GetRoom(in.RoomID); err != nil {
			writeJSON(internalPostResponse{Error: fmt.Sprintf("room '%s' not found on owner node", in.RoomID)})
			return
		}

		out, err := r.applyPost(in)
		if err != nil {
			r.Server.Logger.Error("Cross-node write failed", "room_id", in.RoomID, "error", err)
			writeJSON(internalPostResponse{Error: err.Error()})
			return
		}

		r.Server.Logger.Info("Cross-node write applied", "room_id", in.RoomID, "author", in.Author, "msg_id", out.MessageID, "pinned", out.Pinned)
		writeJSON(internalPostResponse{
			MessageID: out.MessageID, RoomID: in.RoomID, Pinned: out.Pinned, ReplacedPin: out.ReplacedPin,
			PinRefused: out.PinRefused, Duplicate: out.Duplicate, Reopened: out.Reopened, WasResolved: out.WasResolved, Notes: out.Notes,
		})
	}
}

// requireLocalhostPost gates the /api/ui/* endpoints: POST only, loopback only
// (they exist for the co-located Phoenix UI, which has no MCP session).
// Returns false after writing the error response when the request is rejected.
func requireLocalhostPost(w http.ResponseWriter, req *http.Request) bool {
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	return requireLocalhost(w, req)
}

// requireLocalhost rejects a request that did not come from the loopback
// interface, whatever its method. Returns false after writing the 403.
func requireLocalhost(w http.ResponseWriter, req *http.Request) bool {
	host := req.RemoteAddr
	if i := strings.LastIndex(host, ":"); i >= 0 {
		host = host[:i]
	}
	host = strings.Trim(host, "[]")
	if host != "127.0.0.1" && host != "::1" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	return true
}

// UIPostHandler allows the Phoenix web UI to post messages without going through
// the MCP protocol (which requires a session handshake). Restricted to localhost.
// Mounted at POST /api/ui/post.
func (r *Registry) UIPostHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if !requireLocalhostPost(w, req) {
			return
		}

		var in internalPostRequest
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		writeJSON := func(v internalPostResponse) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}

		if in.RoomID == "" || in.Author == "" || in.Message == "" {
			writeJSON(internalPostResponse{Error: "room_id, author, and message are required"})
			return
		}

		msgType := in.MessageType
		if msgType == "" {
			msgType = "message"
		}

		msgID, err := r.Server.PostMessageWithRefs(in.RoomID, in.Author, in.Message, msgType, in.ReplyTo, in.Mentions, in.Supersedes)
		if err != nil {
			r.Server.Logger.Error("UI post failed", "room_id", in.RoomID, "error", err)
			writeJSON(internalPostResponse{Error: err.Error()})
			return
		}

		r.Server.Logger.Info("UI post applied", "room_id", in.RoomID, "author", in.Author, "msg_id", msgID)
		writeJSON(internalPostResponse{MessageID: msgID, RoomID: in.RoomID})
	}
}

// uiNotebookEntryRequest is the payload for the UI "pin into notebook" path.
type uiNotebookEntryRequest struct {
	NotebookID   string `json:"notebook_id"`
	RefID        string `json:"ref_id"`
	Prose        string `json:"prose"`
	AfterEntryID string `json:"after_entry_id"`
}

type uiNotebookEntryResponse struct {
	EntryID    string `json:"entry_id,omitempty"`
	NotebookID string `json:"notebook_id,omitempty"`
	Error      string `json:"error,omitempty"`
}

// UINotebookEntryHandler lets the Phoenix dashboard add an outline entry —
// the "📌 into notebook" button on timeline entries. Same trust model as
// UIPostHandler: localhost-only, no MCP session. Kind is inferred (ref_id →
// ref, prose → prose), matching edit_notebook(action=add).
// Mounted at POST /api/ui/notebook_entry.
func (r *Registry) UINotebookEntryHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if !requireLocalhostPost(w, req) {
			return
		}

		var in uiNotebookEntryRequest
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		writeJSON := func(v uiNotebookEntryResponse) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}

		if in.NotebookID == "" {
			writeJSON(uiNotebookEntryResponse{Error: "notebook_id is required"})
			return
		}

		kind := "prose"
		if in.RefID != "" {
			kind = "ref"
		}

		entryID, err := r.Server.AddOutlineEntry(in.NotebookID, kind, in.RefID, in.Prose, in.AfterEntryID)
		if err != nil {
			// A duplicate ref is a benign no-op: return the pre-existing entry, not an error.
			var dup *council.ErrAlreadyReferenced
			if errors.As(err, &dup) {
				writeJSON(uiNotebookEntryResponse{EntryID: dup.EntryID, NotebookID: in.NotebookID})
				return
			}
			r.Server.Logger.Error("UI notebook entry failed", "notebook_id", in.NotebookID, "error", err)
			writeJSON(uiNotebookEntryResponse{Error: err.Error()})
			return
		}

		r.Server.Logger.Info("UI notebook entry added", "notebook_id", in.NotebookID, "entry_id", entryID, "kind", kind)
		writeJSON(uiNotebookEntryResponse{EntryID: entryID, NotebookID: in.NotebookID})
	}
}

// uiBackfillEmbeddingsRequest is the payload for the /status "regenerate" button.
type uiBackfillEmbeddingsRequest struct {
	Full bool `json:"full"`
}

type uiBackfillEmbeddingsResponse struct {
	Started     bool   `json:"started"`
	Full        bool   `json:"full"`
	MsgTotal    int    `json:"msg_total"`
	MsgIndexed  int    `json:"msg_indexed"`
	RoomTotal   int    `json:"room_total"`
	RoomIndexed int    `json:"room_indexed"`
	Error       string `json:"error,omitempty"`
}

// UIBackfillEmbeddingsHandler lets the Phoenix dashboard's /status page
// trigger an on-demand embedding backfill (or, with full=true, a full
// clear-and-recompute) without going through an MCP session. Same trust
// model as the other /api/ui/* endpoints: localhost-only. Coverage counts
// in the response are a "before" snapshot — the job itself runs in the
// background and reports completion only via server logs / GET /health.
// Mounted at POST /api/ui/backfill_embeddings.
func (r *Registry) UIBackfillEmbeddingsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if !requireLocalhostPost(w, req) {
			return
		}

		writeJSON := func(v uiBackfillEmbeddingsResponse) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}

		if r.Server.Embedder == nil {
			writeJSON(uiBackfillEmbeddingsResponse{Error: "semantic search is not enabled (COUNCIL_OLLAMA_URL not set)"})
			return
		}

		var in uiBackfillEmbeddingsRequest
		_ = json.NewDecoder(req.Body).Decode(&in) // an empty/absent body just means full=false

		msgTotal, msgIndexed, roomTotal, roomIndexed := r.Server.EmbeddingCoverage()
		// A context tied to this request would be canceled the moment the
		// handler returns; the job runs in the background well past that.
		started := r.Server.TriggerEmbedJob(context.Background(), in.Full)

		r.Server.Logger.Info("UI embedding regeneration triggered", "full", in.Full, "started", started)
		writeJSON(uiBackfillEmbeddingsResponse{
			Started: started, Full: in.Full,
			MsgTotal: msgTotal, MsgIndexed: msgIndexed,
			RoomTotal: roomTotal, RoomIndexed: roomIndexed,
		})
	}
}

// peerProjectRoomsNote asks the cluster which rooms a project already has on
// *other* nodes, and renders them as a note to append to a room-creation result.
//
// The Z1 conflict guard above only catches an exact id match, which is the rare
// case: two agents agreeing on a slug character for character. The common case
// is the one adeloc-c1 hit — a peer owns `adeloc-real-world-fit`, this node
// creates `adeloc-use-case-fit` for the same purpose, and nothing objects
// because from here the room genuinely does not exist. That is the shadow
// duplicate `council://guide` warns about, arriving as the success path.
//
// Creation is not refused: a project may legitimately have many rooms, and
// only the caller can tell a duplicate from a new thread. The fix is to make
// the peer's rooms impossible to miss at the moment of creating another one.
// Returns "" when there is nothing to say, when the project is unset, or when
// the fan-out is unavailable — a create must never fail over this.
func (r *Registry) peerProjectRoomsNote(project, createdID string) string {
	if project == "" || r.HTTPClient == nil || r.PhoenixURL == "" {
		return ""
	}

	raw, _, err := r.clusterCall("list_rooms", map[string]any{
		"project": project,
		"limit":   "10",
	})
	if err != nil {
		return ""
	}

	var peers []ClusterRoomResult
	if err := json.Unmarshal(raw, &peers); err != nil {
		return ""
	}

	var lines []string
	for _, rm := range peers {
		if rm.ID == createdID || rm.SourceNode == "" {
			continue
		}
		// The fan-out reaches every node including this one, so its own rooms
		// come back tagged with its own SourceNode. Reporting those as "on
		// other cluster nodes" is worse than saying nothing: it contradicts
		// the sentence it appears under, and on a single-node deployment
		// every create grows a note listing local rooms. The note's promise
		// is "rooms this node-local tool could not have found", so the test
		// is local existence, not node identity — which this process cannot
		// observe anyway, since the Erlang node name belongs to Phoenix.
		if _, err := r.Server.GetRoom(rm.ID); err == nil {
			continue
		}
		desc := rm.Description
		if desc == "" {
			desc = "(no topic)"
		}
		lines = append(lines, fmt.Sprintf("  - %s [%s] — %s", rm.ID, rm.SourceNode, desc))
	}
	if len(lines) == 0 {
		return ""
	}

	return fmt.Sprintf(
		"\n\n**Note: project '%s' already has %d room(s) on other cluster nodes.** "+
			"This tool is node-local, so it could not have found them:\n%s\n\n"+
			"If one of those is the thread you meant, use it instead of the room just created: "+
			"post_to_room auto-routes to the owning node, and read_room(cluster_wide=true) shows it. "+
			"Otherwise ignore this.",
		project, len(lines), strings.Join(lines, "\n"),
	)
}
