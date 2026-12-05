package handlers

import (
	"context"
	"strings"
	"testing"
)

const resolvedWithoutSynthesisNote = "Note: this room is resolved without a synthesis. Post one (and pin it) so the next session can pick up the thread."

func TestSignalStatusResolvedWithoutSynthesisNotes(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "syn-none")

	res, _, _ := reg.handleSignalStatus(context.Background(), nil, SignalStatusInput{RoomID: "syn-none", Status: "resolved"})
	text := resultText(res)
	if !strings.Contains(text, "**resolved**") {
		t.Errorf("status change must still succeed, got: %s", text)
	}
	if !strings.Contains(text, resolvedWithoutSynthesisNote) {
		t.Errorf("expected the no-synthesis note, got: %s", text)
	}
}

func TestSignalStatusResolvedWithSynthesisNoNote(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "syn-has")
	if _, err := reg.Server.PostMessage("syn-has", "Claude", "TL;DR", "synthesis", ""); err != nil {
		t.Fatalf("PostMessage: %v", err)
	}

	res, _, _ := reg.handleSignalStatus(context.Background(), nil, SignalStatusInput{RoomID: "syn-has", Status: "resolved"})
	if text := resultText(res); strings.Contains(text, "without a synthesis") {
		t.Errorf("unexpected note when a synthesis exists: %s", text)
	}
}

func TestSignalStatusPausedWithoutSynthesisNoNote(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "syn-paused")

	res, _, _ := reg.handleSignalStatus(context.Background(), nil, SignalStatusInput{RoomID: "syn-paused", Status: "paused"})
	if text := resultText(res); strings.Contains(text, "without a synthesis") {
		t.Errorf("unexpected note for paused: %s", text)
	}
}
