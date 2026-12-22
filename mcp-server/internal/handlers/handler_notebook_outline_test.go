package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"council-hub/internal/council"
)

// entryIDRe matches the full entry UUID in edit_notebook responses. Full IDs
// are deliberate: UUIDv7 short prefixes collide within one millisecond.
var entryIDRe = regexp.MustCompile(`Entry ([0-9a-f-]{36})`)

// editNotebook is a test shorthand for one edit_notebook call.
func editNotebook(t *testing.T, reg *Registry, args EditNotebookInput) string {
	t.Helper()
	res, _, err := reg.handleEditNotebook(context.Background(), nil, args)
	if err != nil {
		t.Fatalf("handleEditNotebook(%+v) failed: %v", args, err)
	}
	return resultText(res)
}

// mustAddEntry adds an entry and returns its full ID.
func mustAddEntry(t *testing.T, reg *Registry, args EditNotebookInput) string {
	t.Helper()
	args.Action = "add"
	text := editNotebook(t, reg, args)
	m := entryIDRe.FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no entry ID in response: %s", text)
	}
	return m[1]
}

func setupOutlineHandler(t *testing.T) (*Registry, string) {
	t.Helper()
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "ol-room", withProject("ol-proj"))
	if err := reg.Server.SetRepo("ol-room", "alice/widgets"); err != nil {
		t.Fatalf("SetRepo failed: %v", err)
	}
	msgID := mustPostTyped(t, reg.Server, "ol-room", "claude", "key decision {sha:abc1234}", "decision")
	editNotebook(t, reg, EditNotebookInput{Action: "create", NotebookID: "rel-notes", Project: "ol-proj", Title: "Release Notes"})
	return reg, msgID
}

func TestHandleEditNotebookCreateAndDuplicate(t *testing.T) {
	reg, _ := setupOutlineHandler(t)

	text := editNotebook(t, reg, EditNotebookInput{Action: "create", NotebookID: "rel-notes", Project: "ol-proj"})
	if !strings.Contains(text, "already exists") {
		t.Errorf("expected duplicate error, got: %s", text)
	}
}

func TestHandleEditNotebookAddAndReadOutline(t *testing.T) {
	reg, msgID := setupOutlineHandler(t)

	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Prose: "## Shipped this week"})
	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", RefID: msgID})

	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "rel-notes"})
	text := resultText(res)

	if !strings.Contains(text, "# 📓 Release Notes") {
		t.Errorf("missing outline header, got: %s", text)
	}
	if !strings.Contains(text, "## Shipped this week") {
		t.Error("missing prose entry")
	}
	// Transcluded ref with room/author/type and resolved commit link
	if !strings.Contains(text, "[ol-room] claude (decision)") {
		t.Errorf("missing transcluded ref header, got: %s", text)
	}
	if !strings.Contains(text, "https://github.com/alice/widgets/commit/abc1234") {
		t.Error("commit ref not resolved in transcluded content")
	}
	// Full entry IDs shown for addressability (short prefixes collide
	// within one UUIDv7 millisecond)
	if !regexp.MustCompile(`\*\(entry [0-9a-f-]{36}\)\*`).MatchString(text) {
		t.Error("missing full entry ID markers")
	}
}

func TestHandleEditNotebookKindInference(t *testing.T) {
	reg, msgID := setupOutlineHandler(t)

	text := editNotebook(t, reg, EditNotebookInput{Action: "add", NotebookID: "rel-notes", RefID: msgID})
	if !strings.Contains(text, "kind: ref") {
		t.Errorf("ref_id should infer kind=ref, got: %s", text)
	}
	text = editNotebook(t, reg, EditNotebookInput{Action: "add", NotebookID: "rel-notes", Prose: "some prose"})
	if !strings.Contains(text, "kind: prose") {
		t.Errorf("prose should infer kind=prose, got: %s", text)
	}
}

func TestHandleEditNotebookUpdateMoveRemove(t *testing.T) {
	reg, _ := setupOutlineHandler(t)

	e1 := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Prose: "first"})
	e2 := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Prose: "second"})

	// update
	editNotebook(t, reg, EditNotebookInput{Action: "update", EntryID: e1, Prose: "first (edited)"})
	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "rel-notes"})
	if !strings.Contains(resultText(res), "first (edited)") {
		t.Error("prose update not visible in outline")
	}

	// move e2 to top
	editNotebook(t, reg, EditNotebookInput{Action: "move", EntryID: e2})
	_, entries, _ := reg.Server.GetOutline("rel-notes")
	if entries[0].ID != e2 {
		t.Error("move to top failed")
	}

	// remove e1
	editNotebook(t, reg, EditNotebookInput{Action: "remove", EntryID: e1})
	_, entries, _ = reg.Server.GetOutline("rel-notes")
	if len(entries) != 1 || entries[0].ID != e2 {
		t.Errorf("remove failed: %+v", entries)
	}
}

func TestHandleEditNotebookValidation(t *testing.T) {
	reg, _ := setupOutlineHandler(t)

	for _, tc := range []struct {
		args EditNotebookInput
		want string
	}{
		{EditNotebookInput{Action: "bogus"}, "unknown action"},
		{EditNotebookInput{Action: "create"}, "notebook_id is required"},
		{EditNotebookInput{Action: "add"}, "notebook_id is required"},
		{EditNotebookInput{Action: "add", NotebookID: "rel-notes", RefID: "ghost"}, "not found"},
		{EditNotebookInput{Action: "update"}, "entry_id is required"},
		{EditNotebookInput{Action: "remove", EntryID: "ghost"}, "not found"},
		{EditNotebookInput{Action: "delete", NotebookID: "ghost"}, "does not exist"},
	} {
		text := editNotebook(t, reg, tc.args)
		if !strings.Contains(text, tc.want) {
			t.Errorf("args %+v: expected %q in response, got: %s", tc.args, tc.want, text)
		}
	}
}

func TestHandleReadNotebookOutlineEmptyAndMissing(t *testing.T) {
	reg, _ := setupOutlineHandler(t)

	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "rel-notes"})
	if !strings.Contains(resultText(res), "Empty notebook") {
		t.Errorf("expected empty-notebook hint, got: %s", resultText(res))
	}

	res, _, _ = reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "ghost"})
	want := "notebook 'ghost' does not exist. Create it once: edit_notebook(action=create, notebook_id=ghost, title=<title>), then retry"
	if !strings.Contains(resultText(res), want) {
		t.Errorf("expected create guidance, got: %s", resultText(res))
	}
}

func TestCurrentWorkAutoCreatesOnRead(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "current-work"})
	if strings.Contains(resultText(res), "Error") {
		t.Fatalf("current-work should auto-create, got: %s", resultText(res))
	}
	nb, err := reg.Server.GetNotebook("current-work")
	if err != nil || nb.Title != "Current Work" || nb.Project != "" {
		t.Fatalf("unexpected notebook %+v err=%v", nb, err)
	}
}

func TestCurrentWorkAutoCreatesOnTaskAdd(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	text := editNotebook(t, reg, EditNotebookInput{Action: "add", Kind: "task", Prose: "first task"})
	if strings.Contains(text, "Error") {
		t.Fatalf("task add should auto-create current-work, got: %s", text)
	}
	if _, err := reg.Server.GetNotebook("current-work"); err != nil {
		t.Fatal(err)
	}
}

func TestCurrentWorkNotRecreatedWhenSoftDeleted(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	if err := reg.Server.CreateNotebook("current-work", "", "Mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Server.DeleteNotebook("current-work"); err != nil {
		t.Fatal(err)
	}
	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "current-work"})
	if !strings.Contains(resultText(res), "soft-deleted") || !strings.Contains(resultText(res), "restore") {
		t.Errorf("expected restore guidance, got: %s", resultText(res))
	}
}

func TestOtherNotebookNeverAutoCreates(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	text := editNotebook(t, reg, EditNotebookInput{Action: "add", NotebookID: "other", Prose: "x"})
	if !strings.Contains(text, "does not exist") {
		t.Errorf("got: %s", text)
	}
}

func TestHandleReadNotebookOutlineClusterRejected(t *testing.T) {
	reg, _ := setupOutlineHandler(t)

	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "rel-notes", ClusterWide: "true"})
	if !strings.Contains(resultText(res), "node-local") {
		t.Errorf("expected node-local error, got: %s", resultText(res))
	}
}

func TestHandleReadNotebookOutlineDanglingRef(t *testing.T) {
	reg, msgID := setupOutlineHandler(t)

	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", RefID: msgID})
	if _, err := reg.Server.PurgeMessages([]string{msgID}); err != nil {
		t.Fatalf("PurgeMessages failed: %v", err)
	}

	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "rel-notes"})
	if !strings.Contains(resultText(res), "not found") {
		t.Errorf("expected dangling-ref warning, got: %s", resultText(res))
	}
}

func TestHandleReadNotebookTimelineListsCuratedNotebooks(t *testing.T) {
	reg, msgID := setupOutlineHandler(t)
	_ = msgID

	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{Project: "ol-proj"})
	text := resultText(res)
	if !strings.Contains(text, "Curated notebooks") || !strings.Contains(text, "rel-notes") {
		t.Errorf("timeline should list curated notebooks, got: %s", text)
	}
}

func TestUINotebookEntryHandler(t *testing.T) {
	reg, msgID := setupOutlineHandler(t)
	handler := reg.UINotebookEntryHandler()

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/ui/notebook_entry", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:54321"
		w := httptest.NewRecorder()
		handler(w, req)
		return w
	}

	// Pin a message (ref kind inferred from ref_id)
	w := post(`{"notebook_id":"rel-notes","ref_id":"` + msgID + `"}`)
	var resp struct {
		EntryID string `json:"entry_id"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Error != "" || resp.EntryID == "" {
		t.Fatalf("expected entry_id, got %+v", resp)
	}
	_, entries, _ := reg.Server.GetOutline("rel-notes")
	if len(entries) != 1 || entries[0].Kind != "ref" || entries[0].RefID != msgID {
		t.Errorf("pinned entry wrong: %+v", entries)
	}

	// Validation errors come back as JSON error, not HTTP error
	w = post(`{"ref_id":"x"}`)
	if !strings.Contains(w.Body.String(), "notebook_id is required") {
		t.Errorf("expected notebook_id error, got: %s", w.Body.String())
	}
	w = post(`{"notebook_id":"rel-notes","ref_id":"ghost"}`)
	if !strings.Contains(w.Body.String(), "not found") {
		t.Errorf("expected ref-not-found error, got: %s", w.Body.String())
	}

	// Non-loopback rejected
	req := httptest.NewRequest(http.MethodPost, "/api/ui/notebook_entry", strings.NewReader(`{}`))
	req.RemoteAddr = "10.0.0.9:54321"
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("expected 403 for non-loopback, got %d", rec.Code)
	}

	// GET rejected
	req = httptest.NewRequest(http.MethodGet, "/api/ui/notebook_entry", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405 for GET, got %d", rec.Code)
	}
}

func TestHandleReadNotebookOutlineStatusGrouping(t *testing.T) {
	reg, _ := setupOutlineHandler(t)

	// Two work-list rooms in one global notebook: one live, one resolved.
	mustCreateRoom(t, reg.Server, "wip-room", withProject("ol-proj"))
	mustCreateRoom(t, reg.Server, "shipped-room", withProject("ol-proj"))
	if err := reg.Server.UpdateStatus("shipped-room", "resolved"); err != nil {
		t.Fatalf("UpdateStatus failed: %v", err)
	}
	editNotebook(t, reg, EditNotebookInput{Action: "create", NotebookID: "current-work", Title: "Current Work"})
	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "current-work", Kind: "room_ref", RefID: "wip-room"})
	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "current-work", Kind: "room_ref", RefID: "shipped-room"})

	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "current-work"})
	text := resultText(res)

	inFlight := strings.Index(text, "🔄 In flight")
	doneAt := strings.Index(text, "✅ Done")
	if inFlight < 0 || doneAt < 0 {
		t.Fatalf("expected In flight + Done group headers, got: %s", text)
	}
	if inFlight > doneAt {
		t.Errorf("In flight group should render before Done, got: %s", text)
	}
	// The live room sorts under In flight, the resolved one under Done.
	if strings.Index(text, "wip-room") > doneAt {
		t.Errorf("active room should land in the In flight group, got: %s", text)
	}
	if shipped := strings.Index(text, "shipped-room"); shipped < doneAt {
		t.Errorf("resolved room should land in the Done group, got: %s", text)
	}
}

func TestHandleReadNotebookTaskGrouping(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	editNotebook(t, reg, EditNotebookInput{Action: "create", NotebookID: "current-work", Title: "Current Work"})

	doing := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "current-work", Kind: "task", Prose: "actively shipping this"})
	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "current-work", Kind: "task", Prose: "still in the backlog"})
	finished := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "current-work", Kind: "task", Prose: "already finished"})

	editNotebook(t, reg, EditNotebookInput{Action: "start", EntryID: doing})
	editNotebook(t, reg, EditNotebookInput{Action: "check", EntryID: finished})

	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "current-work"})
	text := resultText(res)

	inProgress := strings.Index(text, "🔄 In progress")
	openAt := strings.Index(text, "☐ Open")
	doneAt := strings.Index(text, "☑ Done")
	if inProgress < 0 || openAt < 0 || doneAt < 0 {
		t.Fatalf("expected In progress + Open + Done task headers, got: %s", text)
	}
	if !(inProgress < openAt && openAt < doneAt) {
		t.Errorf("task groups should render In progress → Open → Done, got: %s", text)
	}
	// The started task renders with a [~] box, the checked one with [x].
	if !strings.Contains(text, "[~] actively shipping this") {
		t.Errorf("started task should render with [~], got: %s", text)
	}
	if !strings.Contains(text, "[x] already finished") {
		t.Errorf("checked task should render with [x], got: %s", text)
	}
	if !strings.Contains(text, "[ ] still in the backlog") {
		t.Errorf("open task should render with [ ], got: %s", text)
	}
}

func TestHandleEditNotebookDelete(t *testing.T) {
	reg, msgID := setupOutlineHandler(t)

	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", RefID: msgID})
	text := editNotebook(t, reg, EditNotebookInput{Action: "delete", NotebookID: "rel-notes", Confirm: "rel-notes"})
	if !strings.Contains(text, "deleted") {
		t.Errorf("expected deletion confirmation, got: %s", text)
	}
	// Referenced message survives
	if _, err := reg.Server.GetMessageByID(msgID); err != nil {
		t.Errorf("referenced message should survive: %v", err)
	}
}

func TestRenderOutlineLevelClip(t *testing.T) {
	reg, msgID := setupOutlineHandler(t)

	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Prose: "# Title\nbody line\n## Sub\nmore body"})
	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", RefID: msgID})

	// level=1: keep only the top heading; drop body + deeper headings.
	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "rel-notes", Level: "1"})
	text := resultText(res)
	if !strings.Contains(text, "# Title") {
		t.Errorf("level=1 should keep the top heading, got: %s", text)
	}
	if strings.Contains(text, "## Sub") || strings.Contains(text, "more body") || strings.Contains(text, "body line") {
		t.Errorf("level=1 should drop body and deeper headings, got: %s", text)
	}
	if !strings.Contains(text, "…") {
		t.Errorf("level=1 should mark elision with an ellipsis, got: %s", text)
	}

	// level=2 keeps the deeper heading too.
	res, _, _ = reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "rel-notes", Level: "2"})
	if text := resultText(res); !strings.Contains(text, "## Sub") {
		t.Errorf("level=2 should keep the level-2 heading, got: %s", text)
	}

	// level=0 (default) renders the full prose body.
	res, _, _ = reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "rel-notes"})
	if text := resultText(res); !strings.Contains(text, "body line") {
		t.Errorf("level=0 should render the full body, got: %s", text)
	}
}

// Batch add: four room_refs used to cost four round trips.
func TestHandleEditNotebookBatchAddRoomRefs(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	for _, id := range []string{"batch-a", "batch-b", "batch-c"} {
		mustCreateRoom(t, reg.Server, id, withProject("ol-proj"))
	}

	text := editNotebook(t, reg, EditNotebookInput{
		Action: "add", NotebookID: "rel-notes", Kind: "room_ref",
		RefIDs: "batch-a, batch-b ,batch-c",
	})
	if !strings.Contains(text, "3 added") {
		t.Fatalf("expected 3 added, got: %s", text)
	}

	// Order given must be the order rendered — each insert anchors after the
	// previous one, otherwise the batch comes out reversed.
	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "rel-notes"})
	out := resultText(res)
	ia, ib, ic := strings.Index(out, "batch-a"), strings.Index(out, "batch-b"), strings.Index(out, "batch-c")
	if ia < 0 || ib < 0 || ic < 0 {
		t.Fatalf("not all refs rendered: %s", out)
	}
	if !(ia < ib && ib < ic) {
		t.Errorf("batch order not preserved (a=%d b=%d c=%d):\n%s", ia, ib, ic, out)
	}
}

func TestHandleEditNotebookBatchAddReportsPerTarget(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	mustCreateRoom(t, reg.Server, "batch-dup", withProject("ol-proj"))

	// Pre-add one target so the batch has something to skip.
	editNotebook(t, reg, EditNotebookInput{
		Action: "add", NotebookID: "rel-notes", Kind: "room_ref", RefID: "batch-dup",
	})

	// One good, one already referenced, one that doesn't exist — a bad ID must
	// not abort the rest.
	mustCreateRoom(t, reg.Server, "batch-new", withProject("ol-proj"))
	text := editNotebook(t, reg, EditNotebookInput{
		Action: "add", NotebookID: "rel-notes", Kind: "room_ref",
		RefIDs: "batch-new,batch-dup,batch-ghost",
	})

	for _, want := range []string{"1 added", "1 already referenced", "1 failed"} {
		if !strings.Contains(text, want) {
			t.Errorf("expected %q in: %s", want, text)
		}
	}
}

func TestHandleEditNotebookBatchAddRejectsBadCombinations(t *testing.T) {
	reg, msgID := setupOutlineHandler(t)

	cases := []struct {
		name, want string
		args       EditNotebookInput
	}{
		{"both ref_id and ref_ids", "not both", EditNotebookInput{
			Action: "add", NotebookID: "rel-notes", RefID: msgID, RefIDs: "a,b"}},
		{"prose with ref_ids", "prose belongs to a single add", EditNotebookInput{
			Action: "add", NotebookID: "rel-notes", RefIDs: "a,b", Prose: "hi"}},
		{"empty ref_ids", "no usable IDs", EditNotebookInput{
			Action: "add", NotebookID: "rel-notes", Kind: "room_ref", RefIDs: " , , "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if text := editNotebook(t, reg, tc.args); !strings.Contains(text, tc.want) {
				t.Errorf("expected %q, got: %s", tc.want, text)
			}
		})
	}
}

// Three sessions (#01a0abce, #01a0b10c, #01a0b11a) lost calls to this: the room
// parameter here is ref_id, and an unrecognised spelling left it "" — so the
// lookup failed on the default and reported `room ” not found`, which reads as
// "that room does not exist" for a room the caller had just created.
func TestEditNotebookNamesTheMissingParameter(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "nb-param-room")
	reg.Server.CreateNotebook("param-nb", "", "Param NB") //nolint:errcheck

	res, _, _ := reg.handleEditNotebook(context.Background(), nil, EditNotebookInput{
		Action: "add", NotebookID: "param-nb", Kind: "room_ref", Prose: "no ref given",
	})

	text := resultText(res)
	if !strings.Contains(text, "ref_id") {
		t.Errorf("expected the error to name ref_id, got: %s", text)
	}
	if strings.Contains(text, "room '' not found") {
		t.Errorf("error still blames the room for a parameter that was never supplied: %s", text)
	}
}

// room_id is the spelling every room-scoped tool uses, and the one agents carry
// over from the call they just made.
func TestEditNotebookAcceptsRoomIDAlias(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "nb-alias-room")
	reg.Server.CreateNotebook("alias-nb", "", "Alias NB") //nolint:errcheck

	res, _, err := reg.handleEditNotebook(context.Background(), nil, EditNotebookInput{
		Action: "add", NotebookID: "alias-nb", Kind: "room_ref", RoomID: "nb-alias-room",
	})
	if err != nil {
		t.Fatalf("handleEditNotebook error: %v", err)
	}
	if text := resultText(res); strings.Contains(text, "Error") {
		t.Fatalf("expected room_id to be accepted as ref_id, got: %s", text)
	}
}

// `level` used to clip prose entries and transcluded bodies while tasks and
// room_refs "always render" in full. On current-work — 186 entries that are
// almost entirely tasks — level=1 cut a 108KB read to 105KB, a 2.7% saving,
// so the documented remedy for an overflowing cockpit did nothing. Filed as
// #01a0c4cd after three sessions hit the overflow in the session-start ritual.
func TestOutlineLevelClipsLongTaskLabels(t *testing.T) {
	reg := setupHandlerTest(t)
	editNotebook(t, reg, EditNotebookInput{Action: "create", NotebookID: "wl"})

	long := "Short opening sentence. " + strings.Repeat("then a great deal more incident detail ", 40)
	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "wl", Kind: "task", Prose: long})

	full, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "wl"})
	clipped, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "wl", Level: "1"})
	f, c := len(resultText(full)), len(resultText(clipped))

	if c >= f {
		t.Errorf("level=1 did not shrink a task-heavy outline: full=%d clipped=%d", f, c)
	}
	if !strings.Contains(resultText(clipped), "Short opening sentence.") {
		t.Error("clipped label lost its first sentence")
	}
	if strings.Contains(resultText(clipped), strings.Repeat("then a great deal more incident detail ", 20)) {
		t.Error("clipped label still carries the body")
	}
}

// status=open answers "what is in flight" without rendering finished work.
// On a standing notebook the done sections are most of the payload, which is
// what makes the cockpit unreadable through its own tool.
func TestOutlineStatusFilter(t *testing.T) {
	reg := setupHandlerTest(t)
	editNotebook(t, reg, EditNotebookInput{Action: "create", NotebookID: "wl"})

	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "wl", Kind: "task", Prose: "OPENITEM still to do"})
	fin := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "wl", Kind: "task", Prose: "DONEITEM finished"})
	editNotebook(t, reg, EditNotebookInput{Action: "check", EntryID: fin})

	open, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "wl", Status: "open"})
	ot := resultText(open)
	if !strings.Contains(ot, "OPENITEM") {
		t.Error("status=open dropped the open task")
	}
	if strings.Contains(ot, "DONEITEM") {
		t.Errorf("status=open rendered a done task:\n%s", ot)
	}

	all, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "wl"})
	if !strings.Contains(resultText(all), "DONEITEM") {
		t.Error("omitting status should keep everything (pre-existing behaviour)")
	}
}

func TestOutlineLevelTaskLabelLimit(t *testing.T) {
	read := func(t *testing.T, prose string) string {
		reg := setupHandlerTest(t)
		editNotebook(t, reg, EditNotebookInput{Action: "create", NotebookID: "wl"})
		mustAddEntry(t, reg, EditNotebookInput{NotebookID: "wl", Kind: "task", Prose: prose})
		res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "wl", Level: "1"})
		return resultText(res)
	}

	t.Run("350 char task survives whole", func(t *testing.T) {
		label := "SHIPPED the fix. " + strings.Repeat("x", 320) + " REMAINS the rollout"
		out := read(t, label)
		if !strings.Contains(out, label) || strings.Contains(out, "clipped;") {
			t.Errorf("task under the limit was clipped:\n%s", out)
		}
	})
	t.Run("900 char task clips at a word boundary with an entry hint", func(t *testing.T) {
		out := read(t, strings.Repeat("alpha beta ", 82))
		if !strings.Contains(out, "alpha …") && !strings.Contains(out, "beta …") {
			t.Errorf("expected a word-boundary cut with an ellipsis:\n%s", out)
		}
		if strings.Contains(out, strings.Repeat("alpha beta ", 40)) {
			t.Errorf("task kept more than the limit:\n%s", out)
		}
		if !strings.Contains(out, "read_notebook entry_id=") {
			t.Errorf("clipped task does not point at the full read:\n%s", out)
		}
	})
	t.Run("prose clipping is unchanged", func(t *testing.T) {
		reg := setupHandlerTest(t)
		editNotebook(t, reg, EditNotebookInput{Action: "create", NotebookID: "wl"})
		mustAddEntry(t, reg, EditNotebookInput{NotebookID: "wl", Prose: "# Title\nBODYTEXT line"})
		res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{NotebookID: "wl", Level: "1"})
		text := resultText(res)
		if !strings.Contains(text, "# Title") || strings.Contains(text, "BODYTEXT") {
			t.Errorf("prose entry not collapsed to its heading:\n%s", text)
		}
	})
}

func TestClipLabel(t *testing.T) {
	long := strings.Repeat("word ", 40) // 200 bytes, no sentence break
	cases := []struct {
		name, in, want string
	}{
		{"short unchanged", "Ship the release", "Ship the release"},
		{"first sentence", "Fix the bug. Then verify it on staging and write it up.", "Fix the bug. …"},
		{"period without space kept", "v1.2.3 is out", "v1.2.3 is out"},
		{"sentence break beyond max falls to word cut", strings.Repeat("a", 150) + ". tail", strings.Repeat("a", 140) + " …"},
		{"long text cut at last space", long, strings.TrimRight(long[:139], " ") + " …"},
		{"no spaces hard cut", strings.Repeat("x", 200), strings.Repeat("x", 140) + " …"},
		{"exactly max unchanged", strings.Repeat("y", 140), strings.Repeat("y", 140)},
	}
	for _, c := range cases {
		if got := clipLabel(c.in); got != c.want {
			t.Errorf("%s: clipLabel = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestRenderRoomRef(t *testing.T) {
	ts := time.Date(2026, 10, 20, 14, 5, 0, 0, time.UTC)
	found := council.OutlineEntry{
		ID: "ent-1", Kind: "room_ref", RefID: "my-room", RefFound: true, RefStatus: "active",
		RefTopic: "Fix the bug. Then verify it on staging.", RefType: "decision", RefAuthor: "Claude",
		RefContent: "line one\nline two", RefTime: ts,
	}

	t.Run("dangling", func(t *testing.T) {
		var b strings.Builder
		renderRoomRef(&b, council.OutlineEntry{ID: "ent-9", RefID: "a-very-long-room-identifier"}, 0)
		want := "\n⚠ **referenced room 'a-very-long-' not found** — deleted, or it lives on another cluster node. *(entry ent-9)*\n"
		if b.String() != want {
			t.Errorf("got %q want %q", b.String(), want)
		}
	})
	t.Run("level 0 full topic and excerpt", func(t *testing.T) {
		var b strings.Builder
		renderRoomRef(&b, found, 0)
		want := "\n**[active] my-room** — Fix the bug. Then verify it on staging.\n" +
			"  latest decision [2026-10-20 14:05 Claude]: line one line two\n" +
			"*(entry ent-1)*\n"
		if b.String() != want {
			t.Errorf("got %q want %q", b.String(), want)
		}
	})
	t.Run("level 1 clips topic and drops excerpt", func(t *testing.T) {
		var b strings.Builder
		renderRoomRef(&b, found, 1)
		want := "\n**[active] my-room** — Fix the bug. …\n*(entry ent-1)*\n"
		if b.String() != want {
			t.Errorf("got %q want %q", b.String(), want)
		}
	})
	t.Run("no latest message", func(t *testing.T) {
		e := found
		e.RefContent = ""
		var b strings.Builder
		renderRoomRef(&b, e, 0)
		if strings.Contains(b.String(), "latest") {
			t.Errorf("no excerpt expected: %q", b.String())
		}
	})
	t.Run("excerpt truncated at 240", func(t *testing.T) {
		e := found
		e.RefContent = strings.Repeat("z", 400)
		var b strings.Builder
		renderRoomRef(&b, e, 0)
		if strings.Contains(b.String(), strings.Repeat("z", 241)) || !strings.Contains(b.String(), strings.Repeat("z", 200)) {
			t.Errorf("excerpt not truncated near 240: %q", b.String())
		}
	})
}

func TestClipLabelKeepsValidUTF8(t *testing.T) {
	for _, in := range []string{
		strings.Repeat("é", 100),                // two-byte runes, no spaces
		strings.Repeat("日本語 ", 40),              // three-byte runes with spaces
		strings.Repeat("a", 139) + "é" + "tail", // rune straddles the 140-byte cut
	} {
		got := clipLabel(in)
		if !utf8.ValidString(got) {
			t.Errorf("clipLabel produced invalid UTF-8 for %q: %q", in[:10], got)
		}
		if !strings.HasSuffix(got, " …") {
			t.Errorf("expected clipped label, got %q", got)
		}
	}
}

func TestReadNotebookSearch(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "task", Prose: "alpha cleanup", Repo: sp("acme/Widgets")})
	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "task", Prose: "beta sweep", Room: sp("ol-room"), Owner: sp("bot")})
	done := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "task", Prose: "gamma ALPHA done"})
	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Prose: "an alpha prose note"})
	editNotebook(t, reg, EditNotebookInput{Action: "check", EntryID: done})

	out := readOutline(t, reg, ReadNotebookInput{NotebookID: "rel-notes", Search: "ALPHA"})
	if !strings.Contains(out, "alpha cleanup") || !strings.Contains(out, "gamma ALPHA done") || !strings.Contains(out, "alpha prose note") || strings.Contains(out, "beta sweep") {
		t.Fatalf("label search wrong:\n%s", out)
	}
	out = readOutline(t, reg, ReadNotebookInput{NotebookID: "rel-notes", Search: "widgets"})
	if !strings.Contains(out, "alpha cleanup") || strings.Contains(out, "beta sweep") {
		t.Fatalf("repo search wrong:\n%s", out)
	}
	out = readOutline(t, reg, ReadNotebookInput{NotebookID: "rel-notes", Search: "ol-room"})
	if !strings.Contains(out, "beta sweep") || strings.Contains(out, "alpha cleanup") {
		t.Fatalf("room search wrong:\n%s", out)
	}
	// Combines with status and owner.
	out = readOutline(t, reg, ReadNotebookInput{NotebookID: "rel-notes", Search: "alpha", Status: "open"})
	if !strings.Contains(out, "alpha cleanup") || strings.Contains(out, "gamma ALPHA done") {
		t.Fatalf("search+status wrong:\n%s", out)
	}
	out = readOutline(t, reg, ReadNotebookInput{NotebookID: "rel-notes", Search: "sweep", Owner: "nobody"})
	if strings.Contains(out, "beta sweep") {
		t.Fatalf("search+owner wrong:\n%s", out)
	}
}

func TestEntryIDPrefix(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	id := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "task", Prose: "prefix target"})
	short := id[:13]

	if out := readOutline(t, reg, ReadNotebookInput{EntryID: short}); !strings.Contains(out, "prefix target") {
		t.Fatalf("read by prefix failed:\n%s", out)
	}
	if out := editNotebook(t, reg, EditNotebookInput{Action: "start", EntryID: short}); !strings.Contains(out, "in progress") {
		t.Fatalf("start by prefix failed: %s", out)
	}
	if out := editNotebook(t, reg, EditNotebookInput{Action: "update", EntryID: short, Prose: "renamed"}); !strings.Contains(out, "updated") {
		t.Fatalf("update by prefix failed: %s", out)
	}
	if out := editNotebook(t, reg, EditNotebookInput{Action: "check", EntryID: short}); !strings.Contains(out, "done") {
		t.Fatalf("check by prefix failed: %s", out)
	}
	if out := editNotebook(t, reg, EditNotebookInput{Action: "uncheck", EntryID: short}); !strings.Contains(out, "open") {
		t.Fatalf("uncheck by prefix failed: %s", out)
	}
	if out := editNotebook(t, reg, EditNotebookInput{Action: "move", EntryID: short}); !strings.Contains(out, "moved") {
		t.Fatalf("move by prefix failed: %s", out)
	}

	other := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "task", Prose: "second"})
	common := commonPrefix(id, other)
	if out := editNotebook(t, reg, EditNotebookInput{Action: "check", EntryID: common}); !strings.Contains(out, "ambiguous") || !strings.Contains(out, id) || !strings.Contains(out, other) {
		t.Fatalf("ambiguous prefix should list candidates: %s", out)
	}
	if out := editNotebook(t, reg, EditNotebookInput{Action: "check", EntryID: "zzzz-nomatch"}); !strings.Contains(out, "not found") {
		t.Fatalf("no match should say not found: %s", out)
	}
	if out := editNotebook(t, reg, EditNotebookInput{Action: "remove", EntryID: id[:len(common)+1]}); !strings.Contains(out, "removed") {
		t.Fatalf("remove by prefix failed: %s", out)
	}
}

func commonPrefix(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	return a[:i]
}

func TestUpdateProseAppend(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	id := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "task", Prose: "first sentence."})
	if out := editNotebook(t, reg, EditNotebookInput{Action: "update", EntryID: id, ProseAppend: "Second sentence."}); !strings.Contains(out, "updated") {
		t.Fatalf("append failed: %s", out)
	}
	if out := readOutline(t, reg, ReadNotebookInput{EntryID: id}); !strings.Contains(out, "first sentence. Second sentence.") {
		t.Fatalf("append not joined by one space:\n%s", out)
	}
	if out := editNotebook(t, reg, EditNotebookInput{Action: "update", EntryID: id, Prose: "x", ProseAppend: "y"}); !strings.Contains(out, "Error") {
		t.Fatalf("prose+prose_append should error: %s", out)
	}
	if out := editNotebook(t, reg, EditNotebookInput{Action: "add", NotebookID: "rel-notes", Kind: "task", Prose: "p", ProseAppend: "y"}); !strings.Contains(out, "Error") {
		t.Fatalf("prose_append on add should error: %s", out)
	}
}

func TestUpdateProseAppendRejectsCombinedOverflow(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	old := notebookOutlineMaxChars
	notebookOutlineMaxChars = 1_000_000
	defer func() { notebookOutlineMaxChars = old }()
	base := strings.Repeat("a", maxContentLen-10)
	id := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "task", Prose: base})
	out := editNotebook(t, reg, EditNotebookInput{Action: "update", EntryID: id, ProseAppend: strings.Repeat("b", 50)})
	if !strings.Contains(out, "Error") || !strings.Contains(out, "exceeds maximum length") {
		t.Fatalf("combined overflow should be rejected: %.200s", out)
	}
	if got := readOutline(t, reg, ReadNotebookInput{EntryID: id}); strings.Contains(got, "bbbb") || !strings.Contains(got, base) {
		t.Fatal("label changed despite rejection")
	}
}

func TestCapOutlineKeepsValidUTF8(t *testing.T) {
	old := notebookOutlineMaxChars
	notebookOutlineMaxChars = 101
	defer func() { notebookOutlineMaxChars = old }()
	text := strings.Repeat("é", 150) // 300 bytes, 150 runes, no entry boundary
	out, _ := capOutline(text)
	if !utf8.ValidString(out) {
		t.Fatalf("capOutline produced invalid UTF-8: %q", out)
	}
	if !strings.Contains(out, "truncated") || !strings.Contains(out, "49 characters omitted") {
		t.Fatalf("unexpected notice or count: %q", out)
	}
}

func TestReadNotebookTruncationMeta(t *testing.T) {
	cs, _ := setupIntegrationTest(t)
	callTool(t, cs, "edit_notebook", map[string]any{"action": "create", "notebook_id": "meta-notes", "title": "Meta"})
	for i := 0; i < 30; i++ {
		callTool(t, cs, "edit_notebook", map[string]any{"action": "add", "notebook_id": "meta-notes", "kind": "task", "prose": strings.Repeat("x", 100)})
	}
	read := map[string]any{"notebook_id": "meta-notes"}
	full := resultText(callTool(t, cs, "read_notebook", read))

	old := notebookOutlineMaxChars
	notebookOutlineMaxChars = 1500
	defer func() { notebookOutlineMaxChars = old }()

	res := callTool(t, cs, "read_notebook", read)
	kept, _, found := strings.Cut(resultText(res), "\n[truncated")
	if !found {
		t.Fatalf("missing truncation notice:\n%s", resultText(res))
	}
	// JSON numbers arrive as float64 on the client side.
	want := map[string]any{
		"truncated":     true,
		"omitted_chars": float64(utf8.RuneCountInString(full) - utf8.RuneCountInString(kept)),
		"cap":           float64(1500),
	}
	for k, v := range want {
		if res.Meta[k] != v {
			t.Errorf("_meta[%q] = %v, want %v", k, res.Meta[k], v)
		}
	}

	notebookOutlineMaxChars = 1_000_000
	res = callTool(t, cs, "read_notebook", read)
	for k := range want {
		if v, ok := res.Meta[k]; ok {
			t.Errorf("under the cap _meta[%q] = %v, want absent", k, v)
		}
	}
}

func TestAddTaskDefaultsToCurrentWork(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	editNotebook(t, reg, EditNotebookInput{Action: "create", NotebookID: "current-work", Title: "Current work"})
	out := editNotebook(t, reg, EditNotebookInput{Action: "add", Kind: "task", Prose: "defaulted"})
	if !strings.Contains(out, "added to notebook 'current-work'") {
		t.Fatalf("task did not default to current-work: %s", out)
	}
	if out := editNotebook(t, reg, EditNotebookInput{Action: "add", Kind: "prose", Prose: "nope"}); !strings.Contains(out, "notebook_id is required") {
		t.Fatalf("non-task must still require notebook_id: %s", out)
	}
}

func TestReadNotebookOutlineCap(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	for i := 0; i < 30; i++ {
		mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "task", Prose: fmt.Sprintf("task number %d %s", i, strings.Repeat("x", 100))})
	}
	old := notebookOutlineMaxChars
	notebookOutlineMaxChars = 1500
	defer func() { notebookOutlineMaxChars = old }()

	out := readOutline(t, reg, ReadNotebookInput{NotebookID: "rel-notes"})
	if !strings.Contains(out, "level=1") || !strings.Contains(out, "status=open") || !strings.Contains(out, "truncated") {
		t.Fatalf("missing truncation notice:\n%s", out)
	}
	if len(out) > 1500+400 {
		t.Fatalf("output not capped: %d", len(out))
	}
	body := out[:strings.Index(out, "\n[truncated")]
	if !strings.HasSuffix(strings.TrimRight(body, "\n"), ")*") {
		t.Fatalf("cut not at an entry boundary: %q", body[len(body)-40:])
	}
	notebookOutlineMaxChars = 1_000_000
	if out := readOutline(t, reg, ReadNotebookInput{NotebookID: "rel-notes"}); strings.Contains(out, "truncated") {
		t.Fatal("truncated under the cap")
	}
}

// after_entry_id is an entry address like entry_id, so it takes a prefix on every
// action that uses it: move, a single add and a ref_ids batch.
func TestAfterEntryIDPrefix(t *testing.T) {
	reg, _ := setupOutlineHandler(t)
	a := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "task", Prose: "alpha"})
	b := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "task", Prose: "bravo"})
	c := mustAddEntry(t, reg, EditNotebookInput{NotebookID: "rel-notes", Kind: "task", Prose: "charlie"})

	// move c after a, naming the anchor by a prefix that no other entry shares.
	anchor := uniquePrefix(a, b, c)
	if out := editNotebook(t, reg, EditNotebookInput{Action: "move", EntryID: c, AfterEntryID: anchor}); !strings.Contains(out, "moved after") {
		t.Fatalf("move with a prefix anchor failed: %s", out)
	}
	// add after a prefix anchor, single entry.
	if out := editNotebook(t, reg, EditNotebookInput{Action: "add", NotebookID: "rel-notes", Kind: "task", Prose: "delta", AfterEntryID: anchor}); strings.Contains(out, "Error") {
		t.Fatalf("add with a prefix anchor failed: %s", out)
	}
	// a bad anchor names the field.
	if out := editNotebook(t, reg, EditNotebookInput{Action: "move", EntryID: c, AfterEntryID: "zzzz-nomatch"}); !strings.Contains(out, "after_entry_id") || !strings.Contains(out, "not found") {
		t.Fatalf("a bad anchor should name after_entry_id: %s", out)
	}
	// an ambiguous anchor lists the candidates and names the field.
	if out := editNotebook(t, reg, EditNotebookInput{Action: "move", EntryID: c, AfterEntryID: commonPrefix(a, b)}); !strings.Contains(out, "after_entry_id") || !strings.Contains(out, "ambiguous") {
		t.Fatalf("an ambiguous anchor should name after_entry_id: %s", out)
	}
	// empty keeps its meaning: move to the top.
	if out := editNotebook(t, reg, EditNotebookInput{Action: "move", EntryID: c}); !strings.Contains(out, "moved to the top") {
		t.Fatalf("an empty anchor should still mean the top: %s", out)
	}
}

// uniquePrefix returns the shortest prefix of first that none of the others shares.
func uniquePrefix(first string, others ...string) string {
	for n := 1; n <= len(first); n++ {
		p := first[:n]
		clash := false
		for _, o := range others {
			if strings.HasPrefix(o, p) {
				clash = true
				break
			}
		}
		if !clash {
			return p
		}
	}
	return first
}

// The empty-result message used to hardcode "(status/project/entry_id)" whatever
// the call passed, so a search or owner miss named filters the caller never set.
func TestOutlineEmptyResultNamesAppliedFilters(t *testing.T) {
	reg := setupHandlerTest(t)
	editNotebook(t, reg, EditNotebookInput{Action: "create", NotebookID: "wl"})
	mustAddEntry(t, reg, EditNotebookInput{NotebookID: "wl", Kind: "task", Prose: "write the docs", Owner: sp("alice")})

	res, _, _ := reg.handleReadNotebook(context.Background(), nil, ReadNotebookInput{
		NotebookID: "wl", Status: "open", Search: "nomatch-xyz", Owner: "bob", Level: "1",
	})
	text := resultText(res)
	if !strings.Contains(text, "No entries match the filter") {
		t.Fatalf("expected the empty-filter message, got: %s", text)
	}
	for _, want := range []string{"status=open", "search=nomatch-xyz", "owner=bob"} {
		if !strings.Contains(text, want) {
			t.Errorf("message should name %q, got: %s", want, text)
		}
	}
	for _, not := range []string{"project=", "entry_id=", "overdue", "(status/project/entry_id)"} {
		if strings.Contains(text, not) {
			t.Errorf("message names a filter that was not applied (%q): %s", not, text)
		}
	}
}
