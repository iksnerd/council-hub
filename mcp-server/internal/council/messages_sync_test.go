package council

import (
	"testing"
	"time"
)

func countAckReceipts(t *testing.T, s *Server, agent string) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM mention_acks WHERE agent = ?`, agent).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func postMention(t *testing.T, s *Server, room string) string {
	t.Helper()
	id, err := s.PostMessageWithMentions(room, "amp", "ping", "thought", "", "claude")
	if err != nil {
		t.Fatalf("PostMessageWithMentions: %v", err)
	}
	return id
}

const unknownFutureID = "zzzzzzzzzzzzzzzzzzzzzzzzzz"

func TestAckMentionsUnknownIDLeavesReceiptsAndCursorAlone(t *testing.T) {
	s := setupTestServer(t)
	s.CreateRoom("ack-room", "", "", "", "", "", "")
	postMention(t, s, "ack-room")

	if err := s.AckMentions("claude", []string{unknownFutureID}); err != nil {
		t.Fatal(err)
	}
	if n := countAckReceipts(t, s, "claude"); n != 0 {
		t.Errorf("receipts = %d, want 0", n)
	}
	if cur, _ := s.GetMentionCursor("claude"); cur != "" {
		t.Errorf("cursor = %q, want empty", cur)
	}
}

func TestAckMentionsMixedIDsAckKnownAndCursorStopsAtLargestKnown(t *testing.T) {
	s := setupTestServer(t)
	s.CreateRoom("ack-room", "", "", "", "", "", "")
	first := postMention(t, s, "ack-room")
	second := postMention(t, s, "ack-room")

	if err := s.AckMentions("claude", []string{first, unknownFutureID, second}); err != nil {
		t.Fatal(err)
	}
	if n := countAckReceipts(t, s, "claude"); n != 2 {
		t.Errorf("receipts = %d, want 2", n)
	}
	want := first
	if second > want {
		want = second
	}
	if cur, _ := s.GetMentionCursor("claude"); cur != want {
		t.Errorf("cursor = %q, want %q", cur, want)
	}
}

func TestAckMentionsAllUnknownIsNoOpAfterEarlierAck(t *testing.T) {
	s := setupTestServer(t)
	s.CreateRoom("ack-room", "", "", "", "", "", "")
	first := postMention(t, s, "ack-room")
	if err := s.AckMentions("claude", []string{first}); err != nil {
		t.Fatal(err)
	}

	if err := s.AckMentions("claude", []string{unknownFutureID, "zzzzzzzzzzzzzzzzzzzzzzzzzy"}); err != nil {
		t.Fatal(err)
	}
	if n := countAckReceipts(t, s, "claude"); n != 1 {
		t.Errorf("receipts = %d, want 1", n)
	}
	if cur, _ := s.GetMentionCursor("claude"); cur != first {
		t.Errorf("cursor = %q, want %q", cur, first)
	}
}

func TestAckMentionsCursorNeverMovesBackwards(t *testing.T) {
	s := setupTestServer(t)
	s.CreateRoom("ack-room", "", "", "", "", "", "")
	older := postMention(t, s, "ack-room")
	newer := postMention(t, s, "ack-room")

	if err := s.AckMentions("claude", []string{newer}); err != nil {
		t.Fatal(err)
	}
	if err := s.AckMentions("claude", []string{older}); err != nil {
		t.Fatal(err)
	}
	if cur, _ := s.GetMentionCursor("claude"); cur != newer {
		t.Errorf("cursor = %q, want %q: an older ack must not move it back", cur, newer)
	}
}

func TestUnknownMentionTargets(t *testing.T) {
	s := setupTestServer(t)
	s.CreateRoom("unk-room", "", "", "", "", "", "")
	if err := s.RecordAgentSeen("Seen-Agent", "get_mentions", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceMentionCursor("cursor-agent", "01"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PostMessage("unk-room", "Author-Agent", "hi", "thought", ""); err != nil {
		t.Fatal(err)
	}

	got, err := s.UnknownMentionTargets([]string{" SEEN-agent ", "Cursor-Agent", "author-AGENT", "ghost", "Ghost", " ", "other"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ghost", "other"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %v, want %v", got, want)
		}
	}
}

func TestCaseVariantAuthor(t *testing.T) {
	s := setupTestServer(t)
	s.CreateRoom("cv-room", "", "", "", "", "", "")
	post := func(author string, n int) {
		for i := 0; i < n; i++ {
			if _, err := s.PostMessage("cv-room", author, "hi", "thought", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	post("claude", 3)
	post("Claude", 1)
	post("amp", 2)
	post("system", 1)

	tests := []struct {
		name, author, want string
		wantPosts          int
	}{
		{"no match", "ghost", "", 0},
		{"exact spelling exists", "claude", "", 0},
		{"other variant also exists, exact given", "Claude", "", 0},
		{"case variant", "Amp", "amp", 2},
		{"whitespace", "  AMP ", "amp", 2},
		{"most posts wins", "CLAUDE", "claude", 3},
		{"empty", "  ", "", 0},
		{"system", "System", "", 0},
	}
	for _, tc := range tests {
		got, posts, err := s.CaseVariantAuthor(tc.author)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got != tc.want || posts != tc.wantPosts {
			t.Errorf("%s: got (%q, %d), want (%q, %d)", tc.name, got, posts, tc.want, tc.wantPosts)
		}
	}
}
