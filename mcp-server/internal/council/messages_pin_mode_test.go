package council

import "testing"

func TestPinMessageModeIdempotent(t *testing.T) {
	s := setupTestServer(t)
	mustCreateRoom(t, s, "mode-room")
	a := mustPost(t, s, "mode-room", "Claude", "first")
	b := mustPost(t, s, "mode-room", "Claude", "second")

	// unpin on a non-pinned message is a no-op.
	pinned, _, changed, err := s.PinMessageMode("mode-room", a, PinModeUnpin)
	if err != nil || pinned || changed {
		t.Fatalf("unpin on unpinned: pinned=%v changed=%v err=%v", pinned, changed, err)
	}

	// pin pins; a second pin is a no-op and must NOT unpin.
	pinned, _, changed, err = s.PinMessageMode("mode-room", a, PinModePin)
	if err != nil || !pinned || !changed {
		t.Fatalf("first pin: pinned=%v changed=%v err=%v", pinned, changed, err)
	}
	pinned, _, changed, err = s.PinMessageMode("mode-room", a, PinModePin)
	if err != nil || !pinned || changed {
		t.Fatalf("second pin must be a no-op: pinned=%v changed=%v err=%v", pinned, changed, err)
	}
	if m, _ := s.GetPinnedMessage("mode-room"); m == nil || m.ID != a {
		t.Fatalf("message should still be pinned, got %+v", m)
	}

	// unpin on the pinned message unpins; it does not touch another pin.
	if _, _, changed, _ = s.PinMessageMode("mode-room", b, PinModeUnpin); changed {
		t.Fatal("unpin of a non-pinned message must not change anything")
	}
	if m, _ := s.GetPinnedMessage("mode-room"); m == nil || m.ID != a {
		t.Fatalf("other pin must survive, got %+v", m)
	}
	pinned, _, changed, err = s.PinMessageMode("mode-room", a, PinModeUnpin)
	if err != nil || pinned || !changed {
		t.Fatalf("unpin: pinned=%v changed=%v err=%v", pinned, changed, err)
	}

	// toggle and the empty mode keep the old behaviour.
	for _, mode := range []string{PinModeToggle, ""} {
		if pinned, _, _, _ = s.PinMessageMode("mode-room", a, mode); !pinned {
			t.Fatalf("mode %q should pin an unpinned message", mode)
		}
		if pinned, _, _, _ = s.PinMessageMode("mode-room", a, mode); pinned {
			t.Fatalf("mode %q should unpin a pinned message", mode)
		}
	}

	if _, _, _, err = s.PinMessageMode("mode-room", a, "bogus"); err == nil {
		t.Fatal("an unknown mode must be an error")
	}
}
