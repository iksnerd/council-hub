package council

import "testing"

func TestRoomHasLiveSynthesis(t *testing.T) {
	s := setupTestServer(t)

	cases := []struct {
		name  string
		setup func(room string)
		want  bool
	}{
		{"no messages", func(string) {}, false},
		{"one synthesis", func(room string) {
			_, _ = s.PostMessage(room, "Claude", "TL;DR", "synthesis", "")
		}, true},
		{"only a retracted synthesis", func(room string) {
			id, _ := s.PostMessage(room, "Claude", "TL;DR", "synthesis", "")
			if _, err := s.RetractMessages([]string{id}, "Claude"); err != nil {
				t.Fatalf("RetractMessages: %v", err)
			}
		}, false},
		{"only a revised-away synthesis", func(room string) {
			id, _ := s.PostMessage(room, "Claude", "TL;DR", "synthesis", "")
			if _, err := s.UpdateMessage(id, "not a synthesis any more", "message"); err != nil {
				t.Fatalf("UpdateMessage: %v", err)
			}
		}, false},
		{"revised synthesis head still counts", func(room string) {
			id, _ := s.PostMessage(room, "Claude", "TL;DR", "synthesis", "")
			if _, err := s.UpdateMessage(id, "TL;DR v2", "synthesis"); err != nil {
				t.Fatalf("UpdateMessage: %v", err)
			}
		}, true},
		{"a decision but no synthesis", func(room string) {
			_, _ = s.PostMessage(room, "Claude", "go with A", "decision", "")
		}, false},
	}
	for i, tc := range cases {
		room := "syn-room-" + string(rune('a'+i))
		if err := s.CreateRoom(room, "synthesis check", "", "", "", "", ""); err != nil {
			t.Fatalf("CreateRoom: %v", err)
		}
		tc.setup(room)
		got, err := s.RoomHasLiveSynthesis(room)
		if err != nil {
			t.Fatalf("%s: RoomHasLiveSynthesis error: %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
