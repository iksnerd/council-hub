package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const unreachableText = "not on this node; 1 peer(s) unreachable, so it may live there"

// A fan-out where a peer did not answer cannot prove an id is absent: the
// not-found text must say the id may live on the peer.
func TestGetMessagesClusterNotFoundNamesUnreachablePeers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results":  []map[string]any{},
			"warnings": []string{"node@dead unreachable"},
		})
	}))
	defer srv.Close()
	reg := &Registry{HTTPClient: &http.Client{Timeout: 5 * time.Second}, PhoenixURL: srv.URL}

	res, _, err := reg.handleGetMessagesCluster(GetMessagesInput{MessageIDs: "ghost-1", ClusterWide: "true"})
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(res)
	if !strings.Contains(text, unreachableText) {
		t.Errorf("empty result with an unreachable peer: %s", text)
	}
}

func TestGetMessagesClusterPartialNotFoundNamesUnreachablePeers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"id": "msg-1", "room_id": "r", "author": "a", "content": "hi", "message_type": "message",
					"timestamp": "2026-04-01T12:00:00", "source_node": "n@1"},
			},
			"warnings": []string{"node@dead unreachable"},
		})
	}))
	defer srv.Close()
	reg := &Registry{HTTPClient: &http.Client{Timeout: 5 * time.Second}, PhoenixURL: srv.URL}

	res, _, _ := reg.handleGetMessagesCluster(GetMessagesInput{MessageIDs: "msg-1,ghost-1", ClusterWide: "true"})
	text := resultText(res)
	if !strings.Contains(text, "Not found: ghost-1 ("+unreachableText+")") {
		t.Errorf("partial result: %s", text)
	}
}

// All peers answered: an absent id keeps the plain text.
func TestGetMessagesClusterNotFoundPlainWhenAllPeersAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{}, "warnings": []string{}})
	}))
	defer srv.Close()
	reg := &Registry{HTTPClient: &http.Client{Timeout: 5 * time.Second}, PhoenixURL: srv.URL}

	res, _, _ := reg.handleGetMessagesCluster(GetMessagesInput{MessageIDs: "ghost-1", ClusterWide: "true"})
	text := resultText(res)
	if !strings.Contains(text, "Not found: ghost-1.") || strings.Contains(text, "unreachable, so it may live there") {
		t.Errorf("plain text expected: %s", text)
	}
}

// With no peer connected but one known, the default read runs locally; its
// not-found text must not imply the id does not exist.
func TestGetMessagesLocalFallbackNotFoundNamesMissingPeers(t *testing.T) {
	reg := setupHandlerTest(t)
	srv := missingServer(t, 1, []string{gonePeer})
	reg.HTTPClient = &http.Client{Timeout: 2 * time.Second}
	reg.PhoenixURL = srv.URL

	res, _, err := reg.handleGetMessages(context.Background(), nil, GetMessagesInput{MessageIDs: "ghost-1"})
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(res)
	if !strings.Contains(text, "Not found: ghost-1 ("+unreachableText+")") {
		t.Errorf("local fallback: %s", text)
	}
}

// A genuine single node keeps the plain text.
func TestGetMessagesLocalNotFoundPlainOnSingleNode(t *testing.T) {
	reg := setupHandlerTest(t)
	res, _, _ := reg.handleGetMessages(context.Background(), nil, GetMessagesInput{MessageIDs: "ghost-1"})
	text := resultText(res)
	if !strings.Contains(text, "Not found: ghost-1.") || strings.Contains(text, "may live there") {
		t.Errorf("plain text expected: %s", text)
	}
}
