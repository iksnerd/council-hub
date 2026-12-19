package handlers

import (
	"context"
	"strings"
	"testing"
)

func TestPinMessageModeHandler(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "pm-room")
	id := mustPost(t, reg.Server, "pm-room", "Claude", "pin me")
	call := func(mode string) string {
		res, _, _ := reg.handlePinMessage(context.Background(), nil, PinMessageInput{RoomID: "pm-room", MessageID: id, Mode: mode})
		return resultText(res)
	}

	if out := call("unpin"); !strings.Contains(out, "not pinned") {
		t.Errorf("unpin on unpinned should report not pinned, got: %s", out)
	}
	if out := call("pin"); !strings.Contains(out, "pinned in room") {
		t.Errorf("pin should pin, got: %s", out)
	}
	if out := call("pin"); !strings.Contains(out, "already pinned") {
		t.Errorf("second pin should report already pinned, got: %s", out)
	}
	if m, _ := reg.Server.GetPinnedMessage("pm-room"); m == nil || m.ID != id {
		t.Error("pin on a pinned message must not unpin it")
	}
	if out := call("unpin"); !strings.Contains(out, "unpinned") {
		t.Errorf("unpin should unpin, got: %s", out)
	}
	if out := call(""); !strings.Contains(out, "pinned in room") {
		t.Errorf("default mode toggles, got: %s", out)
	}
	if out := call("toggle"); !strings.Contains(out, "unpinned") {
		t.Errorf("toggle should unpin, got: %s", out)
	}
	if out := call("sideways"); !strings.Contains(out, "Error") || !strings.Contains(out, "mode") {
		t.Errorf("bad mode should be an error, got: %s", out)
	}
}

func TestPinMessageModeOnPeerRoomChangesNothing(t *testing.T) {
	caller, owner := peerPair(t, false)
	mustCreateRoom(t, owner.Server, "far-mode")
	id := mustPost(t, owner.Server, "far-mode", "peer", "pin me")

	for _, mode := range []string{"pin", "unpin"} {
		res, _, _ := caller.handlePinMessage(context.Background(), nil, PinMessageInput{RoomID: "far-mode", MessageID: id, Mode: mode})
		text := resultText(res)
		if !strings.Contains(text, "Error") || !strings.Contains(text, "Nothing was changed") {
			t.Errorf("mode=%s on a peer room should refuse, got: %s", mode, text)
		}
	}
	if m, _ := owner.Server.GetPinnedMessage("far-mode"); m != nil {
		t.Errorf("nothing should be pinned on the owner: %+v", m)
	}
	// toggle (explicit or default) still forwards.
	res, _, _ := caller.handlePinMessage(context.Background(), nil, PinMessageInput{RoomID: "far-mode", MessageID: id, Mode: "toggle"})
	if !strings.Contains(resultText(res), "forwarded") {
		t.Errorf("toggle should forward, got: %s", resultText(res))
	}
}

func TestReadRoomIncludeLastNMarksPinned(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "mark-room")
	a := mustPost(t, reg.Server, "mark-room", "Claude", "pinned body")
	mustPost(t, reg.Server, "mark-room", "Claude", "plain body")
	if _, err := reg.Server.PinMessage("mark-room", a); err != nil {
		t.Fatal(err)
	}
	res, _, _ := reg.handleReadRoom(context.Background(), nil, ReadRoomInput{RoomID: "mark-room", IncludeLastN: "5"})
	text := resultText(res)
	if strings.Count(text, "[pinned]") != 1 {
		t.Fatalf("exactly one message should carry [pinned], got:\n%s", text)
	}
	idx := strings.Index(text, "[pinned]")
	if !strings.Contains(text[idx:], "pinned body") || strings.Index(text[idx:], "plain body") >= 0 && strings.Index(text[idx:], "plain body") < strings.Index(text[idx:], "pinned body") {
		t.Errorf("marker should sit on the pinned message:\n%s", text)
	}
}

func TestGetMessagesSingularAlias(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "alias-room")
	id := mustPost(t, reg.Server, "alias-room", "Claude", "alias body")
	res, _, _ := reg.handleGetMessages(context.Background(), nil, GetMessagesInput{MessageID: id, ClusterWide: "false"})
	if text := resultText(res); !strings.Contains(text, "alias body") {
		t.Errorf("message_id should work like message_ids, got: %s", text)
	}
	id2 := mustPost(t, reg.Server, "alias-room", "Claude", "second body")
	res, _, _ = reg.handleGetMessages(context.Background(), nil, GetMessagesInput{MessageID: id, MessageIDs: id2, ClusterWide: "false"})
	if text := resultText(res); !strings.Contains(text, "alias body") || !strings.Contains(text, "second body") {
		t.Errorf("both params should merge, got: %s", text)
	}
}
