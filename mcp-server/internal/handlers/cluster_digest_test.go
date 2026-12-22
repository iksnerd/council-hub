package handlers

import (
	"strings"
	"testing"
	"time"
)

func TestHandleGetDigestCluster(t *testing.T) {
	server := phoenixServing(t, []map[string]any{
		{
			"room_id":                "digest-room",
			"new_message_count":      5,
			"latest_message_excerpt": "A new important update",
			"posted_from":            []string{"tree-a", "tree-b"},
			"source_node":            "node@10.0.0.1",
		},
	})

	reg := clusterRegistry(server.URL, 5*time.Second)

	result, _, err := reg.handleGetDigestCluster(DigestInput{Project: "proj", Since: "2026-04-01T12:00:00", ClusterWide: "true"})
	if err != nil {
		t.Fatalf("handleGetDigestCluster failed: %v", err)
	}

	text := resultText(result)
	if !strings.Contains(text, "digest-room") {
		t.Errorf("expected room ID, got: %s", text)
	}
	if !strings.Contains(text, "node@10.0.0.1") {
		t.Errorf("expected node tag, got: %s", text)
	}
	if !strings.Contains(text, "tree-a") || !strings.Contains(text, "tree-b") {
		t.Errorf("expected peer posted_from to survive the merge, got: %s", text)
	}
}

func TestHandleGetDigestClusterEmpty(t *testing.T) {
	server := phoenixServing(t, []map[string]any{})

	reg := clusterRegistry(server.URL, 5*time.Second)

	result, _, err := reg.handleGetDigestCluster(DigestInput{Since: "2026-04-01T12:00:00", ClusterWide: "true"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := resultText(result)
	if !strings.Contains(text, "\"rooms\": []") {
		t.Errorf("expected empty JSON rooms, got: %s", text)
	}
}
