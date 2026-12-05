package handlers

import (
	"context"
	"strings"
	"testing"
)

// ========== create_room ==========

func TestHandleCreateRoom(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID: "h-room", Topic: "Handler test", Project: "proj",
	})
	if err != nil {
		t.Fatalf("handleCreateRoom error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "h-room") || !strings.Contains(text, "created") {
		t.Errorf("unexpected result: %s", text)
	}

	room, _ := reg.Server.GetRoom("h-room")
	if room.Project != "proj" {
		t.Errorf("expected project 'proj', got '%s'", room.Project)
	}
}

func TestHandleCreateRoomPrivateVisibility(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID: "secret-room", Topic: "node-local", Visibility: "private",
	})
	if err != nil {
		t.Fatalf("handleCreateRoom error: %v", err)
	}
	if text := resultText(res); !strings.Contains(text, "private") {
		t.Errorf("expected visibility note in output, got: %s", text)
	}

	room, _ := reg.Server.GetRoom("secret-room")
	if room.Visibility != "private" {
		t.Errorf("expected visibility 'private', got '%s'", room.Visibility)
	}

	// read_room surfaces the private flag.
	readRes, _, _ := reg.handleReadRoom(context.Background(), nil, ReadRoomInput{RoomID: "secret-room"})
	if text := resultText(readRes); !strings.Contains(text, "private") {
		t.Errorf("expected read_room to show private visibility, got: %s", text)
	}
}

func TestHandleCreateRoomWithRepo(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID: "repo-room", Topic: "commit links", Repo: "iksnerd/council-hub",
	})
	if err != nil {
		t.Fatalf("handleCreateRoom error: %v", err)
	}
	if text := resultText(res); !strings.Contains(text, "iksnerd/council-hub") {
		t.Errorf("expected repo note in output, got: %s", text)
	}

	room, _ := reg.Server.GetRoom("repo-room")
	if room.Repo != "iksnerd/council-hub" {
		t.Errorf("expected repo persisted, got '%s'", room.Repo)
	}

	// read_room surfaces the repo.
	readRes, _, _ := reg.handleReadRoom(context.Background(), nil, ReadRoomInput{RoomID: "repo-room"})
	if text := resultText(readRes); !strings.Contains(text, "iksnerd/council-hub") {
		t.Errorf("expected read_room to show repo, got: %s", text)
	}
}

func TestHandleUpdateRoomRepo(t *testing.T) {
	reg := setupHandlerTest(t)

	if _, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{ID: "repo-update", Topic: "t"}); err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if _, _, err := reg.handleUpdateRoom(context.Background(), nil, UpdateRoomInput{RoomID: "repo-update", Repo: "owner/widget"}); err != nil {
		t.Fatalf("update failed: %v", err)
	}
	room, _ := reg.Server.GetRoom("repo-update")
	if room.Repo != "owner/widget" {
		t.Errorf("expected repo 'owner/widget' after update, got '%s'", room.Repo)
	}
}

func TestHandleUpdateRoomVisibility(t *testing.T) {
	reg := setupHandlerTest(t)

	if _, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{ID: "toggle-room", Topic: "t"}); err != nil {
		t.Fatalf("create failed: %v", err)
	}

	if _, _, err := reg.handleUpdateRoom(context.Background(), nil, UpdateRoomInput{RoomID: "toggle-room", Visibility: "private"}); err != nil {
		t.Fatalf("update failed: %v", err)
	}
	room, _ := reg.Server.GetRoom("toggle-room")
	if room.Visibility != "private" {
		t.Errorf("expected 'private' after update, got '%s'", room.Visibility)
	}

	// Re-expose to the cluster.
	if _, _, err := reg.handleUpdateRoom(context.Background(), nil, UpdateRoomInput{RoomID: "toggle-room", Visibility: "public"}); err != nil {
		t.Fatalf("update failed: %v", err)
	}
	room, _ = reg.Server.GetRoom("toggle-room")
	if room.Visibility != "public" {
		t.Errorf("expected 'public' after update, got '%s'", room.Visibility)
	}
}

func TestHandleCreateRoomMissingID(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, _ := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{})
	text := resultText(res)
	if !strings.Contains(text, "Error") {
		t.Errorf("expected error for missing ID, got: %s", text)
	}
}

func TestHandleCreateRoomWithRelatedRooms(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID: "h-create-related", Topic: "With links", RelatedRooms: "a,b,c",
	})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "created") {
		t.Errorf("expected created, got: %s", text)
	}

	room, _ := reg.Server.GetRoom("h-create-related")
	if room.RelatedRooms != "a,b,c" {
		t.Errorf("expected related_rooms 'a,b,c', got '%s'", room.RelatedRooms)
	}
}

func TestHandleCreateRoomDBError(t *testing.T) {
	reg := setupHandlerServer(t)
	reg.Server.DB.Close()

	_, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{ID: "fail"})
	if err == nil {
		t.Error("expected error")
	}
}

// ========== duplicate room detection ==========

func TestHandleCreateRoomDuplicateWarning(t *testing.T) {
	reg := setupHandlerTest(t)
	// Create an existing room with overlapping tags.
	mustCreateRoom(t, reg.Server, "existing-auth", withProject("myapp"), withTags("go,auth,api"))

	// Create a new room with overlapping tags — should get a warning.
	res, _, _ := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID:      "new-auth-service",
		Topic:   "Authentication service",
		Project: "myapp",
		Tags:    "go,auth,backend",
	})
	text := resultText(res)
	if !strings.Contains(text, "new-auth-service") {
		t.Errorf("expected new room in response, got: %s", text)
	}
	if !strings.Contains(text, "Similar room") {
		t.Errorf("expected duplicate warning, got: %s", text)
	}
	if !strings.Contains(text, "existing-auth") {
		t.Errorf("expected existing room ID in warning, got: %s", text)
	}
}

func TestHandleReadRoomFoldsInSummary(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "rr-summary")
	pinID := mustPostTyped(t, reg.Server, "rr-summary", "Claude", "the living abstract", "synthesis")
	if _, err := reg.Server.PinMessage("rr-summary", pinID); err != nil {
		t.Fatalf("pin failed: %v", err)
	}
	mustPostTyped(t, reg.Server, "rr-summary", "Gemini", "shipped the fix", "action")

	// No include_last_n: read_room should orient with content, not just a header.
	res, _, err := reg.handleReadRoom(context.Background(), nil, ReadRoomInput{RoomID: "rr-summary"})
	if err != nil {
		t.Fatalf("handleReadRoom error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "the living abstract") {
		t.Errorf("expected pinned content folded in, got: %s", text)
	}
	if !strings.Contains(text, "shipped the fix") {
		t.Errorf("expected latest-per-type content folded in, got: %s", text)
	}
	if !strings.Contains(text, "📌 Pinned") {
		t.Errorf("expected pinned marker, got: %s", text)
	}
}

func TestHandleGetOrCreateRoomRepoProjectHint(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "lens-core", withProject("weightless"))
	if err := reg.Server.SetRepo("lens-core", "iksnerd/lens"); err != nil {
		t.Fatalf("SetRepo: %v", err)
	}

	// New room, same repo, no project — should suggest the repo's existing project.
	res, _, _ := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{
		ID: "lens-review", Topic: "Lens review", Repo: "iksnerd/lens",
	})
	text := resultText(res)
	if !strings.Contains(text, "weightless") || !strings.Contains(text, "keep this repo") {
		t.Errorf("expected repo→project hint, got: %s", text)
	}

	// A matching project should NOT trigger the hint.
	res2, _, _ := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{
		ID: "lens-spec", Topic: "Lens spec", Repo: "iksnerd/lens", Project: "weightless",
	})
	if strings.Contains(resultText(res2), "keep this repo") {
		t.Errorf("no hint expected when project already matches, got: %s", resultText(res2))
	}
}

func TestHandleReadRoomShowsHealthTagHint(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "flagged-room")
	if _, err := reg.Server.DB.Exec(`UPDATE rooms SET tags='needs-synthesis' WHERE id='flagged-room'`); err != nil {
		t.Fatalf("flag: %v", err)
	}
	res, _, _ := reg.handleReadRoom(context.Background(), nil, ReadRoomInput{RoomID: "flagged-room"})
	text := resultText(res)
	if !strings.Contains(text, "Health flags") || !strings.Contains(text, "needs-synthesis") {
		t.Errorf("expected actionable health-flag hint, got: %s", text)
	}
}

func TestHandlePostToRoomClearsThenNoStaleHint(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "stale-then-active")
	if _, err := reg.Server.DB.Exec(`UPDATE rooms SET tags='stale' WHERE id='stale-then-active'`); err != nil {
		t.Fatalf("flag: %v", err)
	}
	// A normal post clears `stale`, so the response should NOT nudge about it.
	res, _, _ := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "stale-then-active", Author: "Claude", Message: "back to work", MessageType: "thought",
	})
	if strings.Contains(resultText(res), "Health flags") {
		t.Errorf("stale flag was cleared by the post; should not hint, got: %s", resultText(res))
	}
}

func TestHandleReadRoomEmptyShowsNoMessages(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "rr-empty")
	res, _, _ := reg.handleReadRoom(context.Background(), nil, ReadRoomInput{RoomID: "rr-empty"})
	if !strings.Contains(resultText(res), "No messages yet") {
		t.Errorf("expected empty-room hint, got: %s", resultText(res))
	}
}

func TestHandleSimilarRoomsCarryExcerpt(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "existing-cache", withProject("perf"), withTags("redis,caching,backend"))
	pinID := mustPostTyped(t, reg.Server, "existing-cache", "Claude", "decided on write-through caching", "synthesis")
	if _, err := reg.Server.PinMessage("existing-cache", pinID); err != nil {
		t.Fatalf("pin failed: %v", err)
	}

	res, _, _ := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID: "new-cache", Topic: "Cache design", Project: "perf", Tags: "redis,caching,go",
	})
	text := resultText(res)
	if !strings.Contains(text, "existing-cache") {
		t.Fatalf("expected similar-room note, got: %s", text)
	}
	if !strings.Contains(text, "msgs") {
		t.Errorf("expected message count in similar-room note, got: %s", text)
	}
	if !strings.Contains(text, "decided on write-through caching") {
		t.Errorf("expected pinned excerpt in similar-room note, got: %s", text)
	}
}

func TestHandleCreateRoomNoDuplicateWhenUnrelated(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "infra-room", withProject("ops"), withTags("kubernetes,terraform"))

	res, _, _ := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID:      "auth-room",
		Topic:   "User authentication",
		Project: "myapp",
		Tags:    "oauth,jwt",
	})
	text := resultText(res)
	if strings.Contains(text, "Similar room") {
		t.Errorf("unexpected duplicate warning for unrelated rooms: %s", text)
	}
}

func TestHandleGetOrCreateRoomBackfillsEmptyMetadata(t *testing.T) {
	reg := setupHandlerTest(t)
	// A room created before any project/tag convention — only an id.
	mustCreateRoom(t, reg.Server, "early-room")

	res, _, _ := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{
		ID: "early-room", Project: "diffwire", Tags: "cli,go", Repo: "iksnerd/diffwire",
	})
	text := resultText(res)
	if !strings.Contains(text, "Backfilled") {
		t.Errorf("expected a Backfilled line, got: %s", text)
	}

	room, _ := reg.Server.GetRoom("early-room")
	if room.Project != "diffwire" {
		t.Errorf("expected project backfilled to 'diffwire', got '%s'", room.Project)
	}
	if !strings.Contains(room.Tags, "cli") || !strings.Contains(room.Tags, "go") {
		t.Errorf("expected tags backfilled, got '%s'", room.Tags)
	}
	if room.Repo != "iksnerd/diffwire" {
		t.Errorf("expected repo backfilled, got '%s'", room.Repo)
	}
}

func TestHandleGetOrCreateRoomDoesNotClobberSetMetadata(t *testing.T) {
	reg := setupHandlerTest(t)
	// Room already has a project — get_or_create must NOT overwrite it (gap-fill only).
	mustCreateRoom(t, reg.Server, "owned-room", withProject("original"))

	res, _, _ := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{
		ID: "owned-room", Project: "hijack",
	})
	if strings.Contains(resultText(res), "Backfilled") {
		t.Errorf("did not expect a Backfilled line when the field was already set, got: %s", resultText(res))
	}

	room, _ := reg.Server.GetRoom("owned-room")
	if room.Project != "original" {
		t.Errorf("expected project to stay 'original', got '%s'", room.Project)
	}
}

func TestHandleGetOrCreateRoomDuplicateWarning(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "existing-cache", withProject("perf"), withTags("redis,caching,backend"))

	// get_or_create a new room (different ID) with overlapping tags.
	res, _, _ := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{
		ID:      "new-cache-layer",
		Topic:   "Cache layer design",
		Project: "perf",
		Tags:    "redis,caching,go",
	})
	text := resultText(res)
	if !strings.Contains(text, "Similar room") {
		t.Errorf("expected duplicate warning on get_or_create, got: %s", text)
	}
	if !strings.Contains(text, "existing-cache") {
		t.Errorf("expected existing room in warning, got: %s", text)
	}
}

func TestHandleGetOrCreateRoomNoWarningOnExisting(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "my-room", withProject("proj"), withTags("go,api"))

	// Fetching an existing room should NOT trigger duplicate warning.
	res, _, _ := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{
		ID: "my-room",
	})
	text := resultText(res)
	if strings.Contains(text, "Similar room") {
		t.Errorf("unexpected duplicate warning when fetching existing room: %s", text)
	}
}

// ========== create_room templates ==========

func TestHandleCreateRoomTemplate(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID: "tpl-room", Template: "decision-log",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "decision-log") {
		t.Errorf("expected template name in response, got: %s", text)
	}

	room, _ := reg.Server.GetRoom("tpl-room")
	if !strings.Contains(room.Tags, "decision") {
		t.Errorf("expected decision tag from template, got: %s", room.Tags)
	}
	if room.SystemPrompt == "" {
		t.Errorf("expected system_prompt from template, got empty")
	}
}

func TestHandleCreateRoomTemplateOverride(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID: "tpl-override", Template: "sprint", Tags: "custom-tag",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = resultText(res)

	room, _ := reg.Server.GetRoom("tpl-override")
	if room.Tags != "custom-tag" {
		t.Errorf("explicit tags should override template, got: %s", room.Tags)
	}
	if room.SystemPrompt == "" {
		t.Errorf("template system_prompt should still apply when tags were overridden")
	}
}

func TestHandleCreateRoomTemplateUnknown(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, _ := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID: "tpl-bad", Template: "nonexistent",
	})
	text := resultText(res)
	if !strings.Contains(text, "Error") {
		t.Errorf("expected error for unknown template, got: %s", text)
	}
	// Should list valid template names
	if !strings.Contains(text, "decision-log") {
		t.Errorf("expected available template names in error, got: %s", text)
	}
}

func TestHandleCreateRoomTemplateInitialMsg(t *testing.T) {
	reg := setupHandlerTest(t)

	_, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID: "tpl-msg", Template: "bug",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	msgs, _ := reg.Server.GetRecentMessages("tpl-msg", 10)
	if len(msgs) == 0 {
		t.Fatal("expected initial message to be posted")
	}
	if msgs[0].Author != "system" {
		t.Errorf("expected author 'system', got '%s'", msgs[0].Author)
	}
	if !strings.Contains(msgs[0].Content, "Bug investigation") {
		t.Errorf("unexpected initial message content: %s", msgs[0].Content)
	}
}

func TestHandleCreateRoomTemplateNoInitialMsgIfExists(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "tpl-exists")

	_, _, _ = reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID: "tpl-exists", Template: "bug",
	})

	msgs, _ := reg.Server.GetRecentMessages("tpl-exists", 10)
	if len(msgs) != 0 {
		t.Errorf("expected no initial message for pre-existing room, got %d messages", len(msgs))
	}
}

// Filed six times in two days (#01a0b156 consolidates them): get_or_create_room
// and create_room take `id` while every room-scoped tool takes `room_id`, so the
// most common first call of a session is a coin flip. The alias ends the class.
func TestRoomToolsAcceptRoomIDAlias(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{
		RoomID: "alias-room", Topic: "arrived as room_id",
	})
	if err != nil {
		t.Fatalf("handleGetOrCreateRoom error: %v", err)
	}
	if text := resultText(res); !strings.Contains(text, "alias-room") {
		t.Fatalf("expected the room to be created from room_id, got: %s", text)
	}
	if _, gerr := reg.Server.GetRoom("alias-room"); gerr != nil {
		t.Fatal("expected room_id to create the room")
	}

	res2, _, _ := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		RoomID: "alias-room-2", Topic: "also room_id",
	})
	if text := resultText(res2); !strings.Contains(text, "alias-room-2") {
		t.Fatalf("create_room should accept room_id, got: %s", text)
	}
}

// Both spellings at once must not silently pick one.
func TestRoomToolsRejectConflictingIDSpellings(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, _ := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{
		ID: "one", RoomID: "two", Topic: "x",
	})
	text := resultText(res)
	if !strings.Contains(text, "id") || !strings.Contains(text, "room_id") {
		t.Errorf("expected an error naming both spellings, got: %s", text)
	}
	if _, gerr := reg.Server.GetRoom("one"); gerr == nil {
		t.Error("expected no room to be created from an ambiguous call")
	}
}

// The error a caller gets when neither spelling is supplied must name both.
func TestRoomToolsNameBothSpellingsWhenMissing(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, _ := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{Topic: "x"})
	text := resultText(res)
	if !strings.Contains(text, "room_id") {
		t.Errorf("expected the accepted alias to be named, got: %s", text)
	}
}

// ========== dry_run: preview a create without committing it ==========

func TestHandleCreateRoomDryRunDoesNotCreate(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID: "dry-run-room", Topic: "Dry run test", DryRun: "true",
	})
	if err != nil {
		t.Fatalf("handleCreateRoom error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "Would create") {
		t.Errorf("expected a 'Would create' preview, got: %s", text)
	}
	if _, gerr := reg.Server.GetRoom("dry-run-room"); gerr == nil {
		t.Error("dry_run should not have created the room")
	}
}

func TestHandleCreateRoomDryRunShowsSimilarRooms(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "existing-auth-dry", withProject("myapp"), withTags("go,auth,api"))

	res, _, _ := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{
		ID: "new-auth-dry", Topic: "Authentication service", Project: "myapp", Tags: "go,auth,backend", DryRun: "true",
	})
	text := resultText(res)
	if !strings.Contains(text, "Similar room") || !strings.Contains(text, "existing-auth-dry") {
		t.Errorf("expected the similar-room notice before committing, got: %s", text)
	}
	if _, gerr := reg.Server.GetRoom("new-auth-dry"); gerr == nil {
		t.Error("dry_run should not create even when a similar room is found")
	}
}

func TestHandleCreateRoomDryRunAlreadyExists(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "already-there")

	res, _, _ := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{ID: "already-there", DryRun: "true"})
	if !strings.Contains(resultText(res), "already exists") {
		t.Errorf("expected the existing no-op message, got: %s", resultText(res))
	}
}

func TestHandleGetOrCreateRoomDryRunDoesNotCreate(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{
		ID: "goc-dry-room", Topic: "GOC dry run", DryRun: "true",
	})
	if err != nil {
		t.Fatalf("handleGetOrCreateRoom error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "Would create") {
		t.Errorf("expected a 'Would create' preview, got: %s", text)
	}
	if _, gerr := reg.Server.GetRoom("goc-dry-room"); gerr == nil {
		t.Error("dry_run should not have created the room")
	}
}

func TestHandleGetOrCreateRoomDryRunShowsSimilarRooms(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "existing-cache-dry", withProject("perf"), withTags("redis,caching,backend"))

	res, _, _ := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{
		ID: "new-cache-dry", Topic: "Cache design", Project: "perf", Tags: "redis,caching,go", DryRun: "true",
	})
	text := resultText(res)
	if !strings.Contains(text, "Similar room") || !strings.Contains(text, "existing-cache-dry") {
		t.Errorf("expected the similar-room notice before committing, got: %s", text)
	}
	if _, gerr := reg.Server.GetRoom("new-cache-dry"); gerr == nil {
		t.Error("dry_run should not create even when a similar room is found")
	}
}

func TestHandleGetOrCreateRoomDryRunExistingRoomNoBackfillWrite(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "goc-dry-existing")

	res, _, _ := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{
		ID: "goc-dry-existing", Project: "diffwire", Tags: "cli,go", DryRun: "true",
	})
	text := resultText(res)
	if !strings.Contains(text, "Would backfill") {
		t.Errorf("expected a 'Would backfill' preview, got: %s", text)
	}
	room, _ := reg.Server.GetRoom("goc-dry-existing")
	if room.Project != "" || room.Tags != "" {
		t.Errorf("dry_run should not have written project/tags, got project=%q tags=%q", room.Project, room.Tags)
	}
}

const wiTmpl = "https://tracker.example.com/items/{id}"

func TestValidateWorkItemsTemplate(t *testing.T) {
	good := []string{"", wiTmpl, "http://tracker.example.com/?q={id}"}
	for _, g := range good {
		if err := validateWorkItems(g); err != nil {
			t.Errorf("%q should be valid: %v", g, err)
		}
	}
	bad := []string{"tracker.example.com/{id}", "https://tracker.example.com/items/", "ftp://x.example.com/{id}", "javascript:alert({id})", "https://x.example.com/" + strings.Repeat("a", 600) + "{id}"}
	for _, b := range bad {
		if err := validateWorkItems(b); err == nil {
			t.Errorf("%q should be rejected", b)
		}
	}
}

func TestHandleRoomWorkItemsLifecycle(t *testing.T) {
	reg := setupHandlerTest(t)
	ctx := context.Background()

	res, _, _ := reg.handleCreateRoom(ctx, nil, CreateRoomInput{ID: "wi-bad", WorkItems: "nope"})
	if text := resultText(res); !strings.Contains(text, "Error") {
		t.Errorf("expected validation error, got: %s", text)
	}
	if _, err := reg.Server.GetRoom("wi-bad"); err == nil {
		t.Error("room must not be created when work_items is invalid")
	}

	if _, _, err := reg.handleCreateRoom(ctx, nil, CreateRoomInput{ID: "wi-a", Topic: "t", WorkItems: wiTmpl}); err != nil {
		t.Fatal(err)
	}
	room, _ := reg.Server.GetRoom("wi-a")
	if room.WorkItems != wiTmpl {
		t.Errorf("create: got %q", room.WorkItems)
	}
	readRes, _, _ := reg.handleReadRoom(ctx, nil, ReadRoomInput{RoomID: "wi-a"})
	if text := resultText(readRes); !strings.Contains(text, wiTmpl) {
		t.Errorf("read_room should show work_items, got: %s", text)
	}

	// get_or_create gap-fills, never overwrites.
	_, _, _ = reg.handleCreateRoom(ctx, nil, CreateRoomInput{ID: "wi-b", Topic: "t"})
	_, _, _ = reg.handleGetOrCreateRoom(ctx, nil, GetOrCreateRoomInput{ID: "wi-b", WorkItems: wiTmpl})
	room, _ = reg.Server.GetRoom("wi-b")
	if room.WorkItems != wiTmpl {
		t.Errorf("backfill: got %q", room.WorkItems)
	}
	_, _, _ = reg.handleGetOrCreateRoom(ctx, nil, GetOrCreateRoomInput{ID: "wi-b", WorkItems: "https://other.example.com/{id}"})
	room, _ = reg.Server.GetRoom("wi-b")
	if room.WorkItems != wiTmpl {
		t.Errorf("backfill must not overwrite, got %q", room.WorkItems)
	}

	// update_room, single and batch.
	_, _, _ = reg.handleUpdateRoom(ctx, nil, UpdateRoomInput{RoomIDs: "wi-a,wi-b", WorkItems: "https://other.example.com/t/{id}"})
	for _, id := range []string{"wi-a", "wi-b"} {
		room, _ = reg.Server.GetRoom(id)
		if room.WorkItems != "https://other.example.com/t/{id}" {
			t.Errorf("update %s: got %q", id, room.WorkItems)
		}
	}
	res, _, _ = reg.handleUpdateRoom(ctx, nil, UpdateRoomInput{RoomID: "wi-a", WorkItems: "bad"})
	if text := resultText(res); !strings.Contains(text, "Error") {
		t.Errorf("expected error, got %s", text)
	}

	// Transcript rendering resolves {wi:}.
	_, _ = reg.Server.PostMessage("wi-a", "claude", "fixes {wi:13021}", "action", "")
	readRes, _, _ = reg.handleReadRoom(ctx, nil, ReadRoomInput{RoomID: "wi-a", IncludeLastN: "5"})
	if text := resultText(readRes); !strings.Contains(text, "[13021](https://other.example.com/t/13021)") {
		t.Errorf("expected resolved link in read_room, got: %s", text)
	}
}

// ========== get_or_create_room: repo-less creation note ==========

const noRepoNote = "no repo is set on this room"

func TestGetOrCreateRoomNotesMissingRepoOnCreate(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{ID: "norepo-room", Topic: "t"})
	if err != nil {
		t.Fatalf("handleGetOrCreateRoom error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "Created") || !strings.Contains(text, noRepoNote) || !strings.Contains(text, `update_room(repo="owner/name")`) {
		t.Errorf("expected creation with no-repo note, got: %s", text)
	}
}

func TestGetOrCreateRoomNoRepoNoteWhenRepoSet(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleGetOrCreateRoom(context.Background(), nil, GetOrCreateRoomInput{ID: "repo-room", Topic: "t", Repo: "owner/name"})
	if err != nil {
		t.Fatalf("handleGetOrCreateRoom error: %v", err)
	}
	if text := resultText(res); strings.Contains(text, noRepoNote) {
		t.Errorf("unexpected no-repo note with repo set: %s", text)
	}
}

func TestGetOrCreateRoomNoRepoNoteForExistingRoom(t *testing.T) {
	reg := setupHandlerTest(t)
	args := GetOrCreateRoomInput{ID: "again-room", Topic: "t"}
	if _, _, err := reg.handleGetOrCreateRoom(context.Background(), nil, args); err != nil {
		t.Fatalf("first call error: %v", err)
	}

	res, _, err := reg.handleGetOrCreateRoom(context.Background(), nil, args)
	if err != nil {
		t.Fatalf("second call error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "Found") || strings.Contains(text, noRepoNote) {
		t.Errorf("expected existing room without note, got: %s", text)
	}
}

// ========== create_room: repo-less creation note ==========

func TestCreateRoomNotesMissingRepo(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{ID: "cr-norepo", Topic: "t"})
	if err != nil {
		t.Fatalf("handleCreateRoom error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "created") || !strings.Contains(text, noRepoNote) || !strings.Contains(text, `update_room(repo="owner/name")`) {
		t.Errorf("expected creation with no-repo note, got: %s", text)
	}
}

func TestCreateRoomNoRepoNoteWhenRepoSet(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, err := reg.handleCreateRoom(context.Background(), nil, CreateRoomInput{ID: "cr-repo", Topic: "t", Repo: "owner/name"})
	if err != nil {
		t.Fatalf("handleCreateRoom error: %v", err)
	}
	if text := resultText(res); strings.Contains(text, noRepoNote) {
		t.Errorf("unexpected no-repo note with repo set: %s", text)
	}
}

func TestCreateRoomNoRepoNoteForExistingRoom(t *testing.T) {
	reg := setupHandlerTest(t)
	args := CreateRoomInput{ID: "cr-again", Topic: "t"}
	if _, _, err := reg.handleCreateRoom(context.Background(), nil, args); err != nil {
		t.Fatalf("first call error: %v", err)
	}

	res, _, err := reg.handleCreateRoom(context.Background(), nil, args)
	if err != nil {
		t.Fatalf("second call error: %v", err)
	}
	if text := resultText(res); !strings.Contains(text, "already exists") || strings.Contains(text, noRepoNote) {
		t.Errorf("expected clash message without note, got: %s", text)
	}
}
