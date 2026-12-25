package handlers

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"council-hub/internal/council"
)

func TestSemanticClusterWideHonoursSummaryOnly(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "sem-room")
	id := mustPost(t, reg.Server, "sem-room", "Claude", strings.Repeat("word ", 200)+"TAIL")
	vec := make([]float32, council.EmbedDim)
	vec[0] = 1
	if err := reg.Server.StoreVector("message_vectors", id, vec); err != nil {
		t.Fatal(err)
	}
	reg.Server.Embedder = &stubEmbedder{vec: vec}

	res, _, err := reg.handleSearchMessages(context.Background(), nil, SearchMessagesInput{
		Query: "word", Semantic: "true", ClusterWide: "true", SummaryOnly: "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(res)
	if !strings.Contains(text, "local-only") || !strings.Contains(text, "sem-room") {
		t.Fatalf("want the local-only note and the hit:\n%s", text)
	}
	if strings.Contains(text, "TAIL") {
		t.Errorf("summary_only ignored, full body returned (%d chars)", len(text))
	}
}

// bigOutline fills a notebook with long open tasks and one in-flight room_ref,
// added last.
func bigOutline(t *testing.T, tasks int) *Registry {
	t.Helper()
	reg, _ := setupOutlineHandler(t)
	for i := 0; i < tasks; i++ {
		mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "task", Prose: fmt.Sprintf("task %d %s", i, strings.Repeat("x ", 300))})
	}
	mustCreateRoom(t, reg.Server, "live-thread")
	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "room_ref", RefID: "live-thread"})
	return reg
}

func withOutlineCap(t *testing.T, n int) {
	old := notebookOutlineMaxChars
	notebookOutlineMaxChars = n
	t.Cleanup(func() { notebookOutlineMaxChars = old })
}

func TestOutlineOverCapShortensTaskLabelsToFit(t *testing.T) {
	reg := bigOutline(t, 20)
	withOutlineCap(t, 7000) // 20 tasks at 400 characters each do not fit

	out := readOutline(t, reg, ReadNotebookInput{NotebookID: "rel-notes", Level: "1", Status: "open"})
	if strings.Contains(out, "[truncated") {
		t.Fatalf("still truncated:\n%s", out)
	}
	for _, want := range []string{"task 0 ", "task 19 ", "live-thread", "entry_id="} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestOutlineInFlightRoomsSurviveTheCap(t *testing.T) {
	reg := bigOutline(t, 30)
	withOutlineCap(t, 1500)

	out := readOutline(t, reg, ReadNotebookInput{NotebookID: "rel-notes", Level: "1", Status: "open"})
	if !strings.Contains(out, "live-thread") {
		t.Fatalf("in-flight room cut off:\n%s", out)
	}
	_, notice, found := strings.Cut(out, "[truncated")
	if !found {
		t.Fatalf("expected truncation:\n%s", out)
	}
	if strings.Contains(notice, "level=1") || strings.Contains(notice, "status=open") {
		t.Errorf("notice suggests arguments already in use: %s", notice)
	}
}

// Paused rooms outnumber active ones on a long-lived work list, so an outline
// that must shrink names them and keeps the active ones in full.
func TestOutlineOverCapNamesPausedRooms(t *testing.T) {
	reg := bigOutline(t, 20) // live-thread is active
	mustCreateRoom(t, reg.Server, "parked-thread")
	if err := reg.Server.UpdateStatus("parked-thread", "paused"); err != nil {
		t.Fatal(err)
	}
	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "room_ref", RefID: "parked-thread"})
	read := ReadNotebookInput{NotebookID: "rel-notes", Level: "1", Status: "open"}

	if out := readOutline(t, reg, read); !strings.Contains(out, "**[paused] parked-thread**") {
		t.Fatalf("under the cap a paused room keeps its full line:\n%s", out)
	}
	withOutlineCap(t, 7000)
	out := readOutline(t, reg, read)
	if !strings.Contains(out, "**[active] live-thread**") {
		t.Errorf("active room lost its line:\n%s", out)
	}
	if strings.Contains(out, "**[paused]") || !strings.Contains(out, "Paused (1): parked-thread") {
		t.Errorf("paused room not listed by name:\n%s", out)
	}
}
