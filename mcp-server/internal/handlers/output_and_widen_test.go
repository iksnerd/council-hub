package handlers

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"council-hub/internal/council"
)

func withOutputCap(t *testing.T, n int) {
	old := outputMaxChars
	outputMaxChars = n
	t.Cleanup(func() { outputMaxChars = old })
}

func longRoom(t *testing.T, reg *Registry, id string, n int) []string {
	t.Helper()
	mustCreateRoom(t, reg.Server, id)
	var ids []string
	for i := 0; i < n; i++ {
		m, err := reg.Server.PostMessage(id, "alice", fmt.Sprintf("entry-%02d %s", i, strings.Repeat("y", 300)), "decision", "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m)
	}
	return ids
}

func transcript(t *testing.T, reg *Registry, args ReadTranscriptInput) string {
	t.Helper()
	res, _, err := reg.handleReadTranscript(context.Background(), nil, args)
	if err != nil {
		t.Fatal(err)
	}
	return resultText(res)
}

func TestTranscriptOverCapKeepsNewest(t *testing.T) {
	reg := setupHandlerTest(t)
	longRoom(t, reg, "long", 20)
	withOutputCap(t, 3000)
	for _, mode := range []string{"", "changelog", "work_items"} {
		out := transcript(t, reg, ReadTranscriptInput{RoomID: "long", Mode: mode})
		if len(out) > 3600 || !strings.Contains(out, "entry-19") || strings.Contains(out, "entry-00") {
			t.Errorf("mode %q: want newest only within the cap, got %d chars", mode, len(out))
		}
		if !strings.Contains(out, "older message(s) omitted") {
			t.Errorf("mode %q: no notice:\n%s", mode, out)
		}
	}
}

// A delta read moves forwards, so it keeps the oldest and its cursor must not
// skip what it left out.
func TestTranscriptDeltaOverCapContinuesForward(t *testing.T) {
	reg := setupHandlerTest(t)
	ids := longRoom(t, reg, "long", 20)
	withOutputCap(t, 3000)
	out := transcript(t, reg, ReadTranscriptInput{RoomID: "long", AfterID: ids[0]})
	if !strings.Contains(out, "entry-01") || strings.Contains(out, "entry-19") {
		t.Fatalf("want the oldest of the delta:\n%s", out)
	}
	if strings.Contains(out, `"latest_message_id":"`+ids[19]) || !strings.Contains(out, "after_id") {
		t.Errorf("cursor skips unshown messages:\n%s", out)
	}
}

func TestTimelineOverCapKeepsNewest(t *testing.T) {
	reg := setupHandlerTest(t)
	longRoom(t, reg, "long", 20)
	if _, err := reg.Server.DB.Exec(`UPDATE rooms SET project = 'proj' WHERE id = 'long'`); err != nil {
		t.Fatal(err)
	}
	withOutputCap(t, 3000)
	res, _, err := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{Project: "proj"})
	if err != nil {
		t.Fatal(err)
	}
	out := resultText(res)
	if len(out) > 3600 || !strings.Contains(out, "entry-19") || strings.Contains(out, "entry-00") || !strings.Contains(out, "older entr") {
		t.Errorf("want newest entries within the cap with a notice, got %d chars:\n%.600s", len(out), out)
	}
}

func search(t *testing.T, reg *Registry, args SearchMessagesInput) string {
	t.Helper()
	res, _, err := reg.handleSearchMessages(context.Background(), nil, args)
	if err != nil {
		t.Fatal(err)
	}
	return resultText(res)
}

func TestSearchWidensByMeaningWhenKeywordsFindLittle(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "r")
	id := mustPost(t, reg.Server, "r", "alice", "the login screen rejects valid passwords")
	vec := make([]float32, council.EmbedDim)
	vec[0] = 1
	if err := reg.Server.StoreVector("message_vectors", id, vec); err != nil {
		t.Fatal(err)
	}
	reg.Server.Embedder = &stubEmbedder{vec: vec}

	out := search(t, reg, SearchMessagesInput{Query: "authentication broken"})
	if !strings.Contains(out, "close in meaning") || !strings.Contains(out, "login screen") {
		t.Errorf("want a labelled semantic hit:\n%s", out)
	}
	if out := search(t, reg, SearchMessagesInput{Query: "authentication broken", Semantic: "false"}); strings.Contains(out, "login screen") {
		t.Errorf("semantic=false must stay keyword only:\n%s", out)
	}
	if out := search(t, reg, SearchMessagesInput{Query: "login screen"}); strings.Count(out, "login screen") != 1 {
		t.Errorf("a keyword hit is not repeated:\n%s", out)
	}
}

func TestSearchFallsBackToAnyWordWithoutEmbedder(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "r")
	mustPost(t, reg.Server, "r", "alice", "docker uses a lot of memory")

	out := search(t, reg, SearchMessagesInput{Query: "docker banana"})
	if !strings.Contains(out, "some of the words") || !strings.Contains(out, "docker uses") {
		t.Errorf("want a labelled any-word hit:\n%s", out)
	}
}

func TestMentionsLimitClampsToMaximum(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "r")
	for i := 0; i < 30; i++ {
		if _, err := reg.Server.PostMessageWithMentions("r", "alice", fmt.Sprintf("ping %d", i), "note", "", "bob"); err != nil {
			t.Fatal(err)
		}
	}
	res, _, err := reg.handleGetMentions(context.Background(), nil, GetMentionsInput{Author: "bob", Limit: "500"})
	if err != nil {
		t.Fatal(err)
	}
	if out := resultText(res); !strings.Contains(out, "ping 0") {
		t.Errorf("limit above 100 fell back to 20:\n%.300s", out)
	}
}
