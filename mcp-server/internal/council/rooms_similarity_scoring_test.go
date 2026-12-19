package council

import (
	"fmt"
	"testing"
)

// seedUnrelatedRooms fills the table with rooms that share nothing with the
// scenarios below except the tags in generic.
func seedUnrelatedRooms(t *testing.T, s *Server, n int, project, generic string) {
	t.Helper()
	topics := []string{"billing", "kafka", "dashboard", "latency", "onboarding", "search", "mobile", "storage", "retries", "pricing"}
	for i := 0; i < n; i++ {
		mustCreateRoom(t, s, fmt.Sprintf("unrelated-%02d", i),
			withProject(project),
			withDescription(topics[i%len(topics)]+" notes batch "+fmt.Sprint(i)),
			withTags(generic))
	}
}

// Two generic tags (carried by most rooms) must not trip the hint on their own.
func TestFindSimilarRoomsGenericTagsDoNotFire(t *testing.T) {
	s := setupTestServer(t)
	seedUnrelatedRooms(t, s, 14, "mobile", "ios,feedback")
	mustCreateRoom(t, s, "keyboard-crash", withProject("mobile"),
		withDescription("Keyboard crash on rotation"), withTags("ios,feedback"))

	similar, err := s.FindSimilarRooms("new-room", "Push notification badge counts", "mobile", "ios,feedback", 5)
	if err != nil {
		t.Fatalf("FindSimilarRooms error: %v", err)
	}
	if len(similar) != 0 {
		t.Fatalf("generic tags alone must not fire, got %d: first %s (%s)", len(similar), similar[0].ID, similar[0].MatchReason)
	}
}

// A shared project, with nothing else in common, never reaches the threshold.
func TestFindSimilarRoomsSharedProjectAloneNeverFires(t *testing.T) {
	s := setupTestServer(t)
	mustCreateRoom(t, s, "keyboard-crash", withProject("mobile"), withDescription("Keyboard crash on rotation"))

	similar, err := s.FindSimilarRooms("new-room", "Push notification badge counts", "mobile", "ios", 5)
	if err != nil {
		t.Fatalf("FindSimilarRooms error: %v", err)
	}
	if len(similar) != 0 {
		t.Fatalf("shared project alone must not fire, got %s", similar[0].ID)
	}
}

// A real duplicate filed under a differently spelled project still fires.
func TestFindSimilarRoomsNearDuplicateAcrossProjects(t *testing.T) {
	s := setupTestServer(t)
	seedUnrelatedRooms(t, s, 8, "mobile", "ios,feedback")
	mustCreateRoom(t, s, "webhook-retry-policy", withProject("platform-api"),
		withDescription("Webhook retry backoff policy for failed deliveries"), withTags("webhooks,reliability"))

	similar, err := s.FindSimilarRooms("webhook-retry-backoff", "Webhook retry backoff for failed deliveries", "payments", "webhooks,ios", 5)
	if err != nil {
		t.Fatalf("FindSimilarRooms error: %v", err)
	}
	if len(similar) == 0 || similar[0].ID != "webhook-retry-policy" {
		t.Fatalf("expected webhook-retry-policy across projects, got %+v", similar)
	}
}

// Across projects the bar is higher: a single rare tag plus one word is not enough.
func TestFindSimilarRoomsCrossProjectNeedsHigherScore(t *testing.T) {
	s := setupTestServer(t)
	mustCreateRoom(t, s, "other-auth", withProject("platform-api"),
		withDescription("Session handling"), withTags("auth"))

	same, _ := s.FindSimilarRooms("n", "Auth tokens", "platform-api", "auth", 5)
	diff, _ := s.FindSimilarRooms("n", "Auth tokens", "payments", "auth", 5)
	if len(same) == 0 {
		t.Fatal("same-project rare tag plus id word should fire")
	}
	if len(diff) != 0 {
		t.Fatalf("same evidence under another project must not fire, got %s", diff[0].ID)
	}
}

// Project spelling that differs only in case or punctuation counts as the same project.
func TestFindSimilarRoomsProjectSpellingNormalized(t *testing.T) {
	if !sameProject("Pago-Mobile", "pago_mobile") {
		t.Error("case and punctuation should not make projects different")
	}
	if sameProject("pago-mobile", "mobile") {
		t.Error("different names are different projects")
	}
}

// Deterministic: same input, same order, ties broken by id.
func TestFindSimilarRoomsDeterministic(t *testing.T) {
	s := setupTestServer(t)
	seedUnrelatedRooms(t, s, 12, "", "")
	for _, id := range []string{"b-cache-design", "a-cache-design", "c-cache-design"} {
		mustCreateRoom(t, s, id, withDescription("Cache design"), withTags("redis,caching"))
	}
	var first []string
	for i := 0; i < 3; i++ {
		got, _ := s.FindSimilarRooms("x", "Cache design", "", "redis,caching", 5)
		var ids []string
		for _, r := range got {
			ids = append(ids, r.ID)
		}
		if i == 0 {
			first = ids
			if len(ids) != 3 || ids[0] != "a-cache-design" {
				t.Fatalf("expected id tie-break order, got %v", ids)
			}
		} else if fmt.Sprint(ids) != fmt.Sprint(first) {
			t.Fatalf("order changed: %v vs %v", ids, first)
		}
	}
}
