package handlers

import (
	"context"
	"strings"
	"testing"
	"time"
)

// ========== post_to_room ==========

func TestHandlePostToRoom(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-post")

	res, _, err := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-post", Author: "Claude", Message: "Hello", MessageType: "thought",
	})
	if err != nil {
		t.Fatalf("handlePostToRoom error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "posted") {
		t.Errorf("unexpected result: %s", text)
	}
}

func TestHandlePostToRoomMissingFields(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, _ := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{})
	text := resultText(res)
	if !strings.Contains(text, "Error") {
		t.Errorf("expected error for missing fields, got: %s", text)
	}
}

func TestHandlePostToRoomInvalidType(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-post-bad")

	res, _, _ := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-post-bad", Author: "Claude", Message: "Hello", MessageType: "invalid",
	})
	text := resultText(res)
	if !strings.Contains(text, "Invalid message_type") {
		t.Errorf("expected invalid type error, got: %s", text)
	}
}

func TestHandlePostToRoomNotFound(t *testing.T) {
	reg := setupHandlerTest(t)

	res, _, _ := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "nonexistent", Author: "Claude", Message: "Hello",
	})
	text := resultText(res)
	if !strings.Contains(text, "not found") {
		t.Errorf("expected not found error, got: %s", text)
	}
}

func TestHandlePostToRoomDefaultType(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-post-default")

	res, _, _ := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-post-default", Author: "Claude", Message: "Hello",
	})
	text := resultText(res)
	if !strings.Contains(text, "posted") {
		t.Errorf("expected success, got: %s", text)
	}
}

func TestHandlePostToRoomWithReplyTo(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-reply")
	id := mustPost(t, reg.Server, "h-reply", "Claude", "Original")

	res, _, _ := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-reply", Author: "Gemini", Message: "Reply",
		ReplyTo: id,
	})
	text := resultText(res)
	if !strings.Contains(text, "posted") {
		t.Errorf("expected success, got: %s", text)
	}

	msgs, _ := reg.Server.GetRecentMessages("h-reply", 2)
	// The reply should be the second message
	found := false
	for _, m := range msgs {
		if m.Author == "Gemini" && m.ReplyTo == id {
			found = true
		}
	}
	if !found {
		t.Error("reply_to not preserved through handler")
	}
}

func TestHandlePostToRoomSupersedes(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-sup")
	oldID := mustPost(t, reg.Server, "h-sup", "Claude", "v1")

	reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-sup", Author: "Claude", Message: "v2", MessageType: "synthesis",
		Supersedes: oldID,
	})

	msgs, _ := reg.Server.GetRecentMessages("h-sup", 2)
	found := false
	for _, m := range msgs {
		if m.Content == "v2" && m.Supersedes == oldID {
			found = true
		}
	}
	if !found {
		t.Error("supersedes not preserved through handler")
	}
}

func TestHandlePostToRoomMarkReadSelf(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-mrs")

	// Without mark_read_self: cursor stays empty.
	reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-mrs", Author: "Claude", Message: "first", MessageType: "thought",
	})
	if cur, _ := reg.Server.GetCursor("Claude", "h-mrs"); cur != "" {
		t.Errorf("expected empty cursor without mark_read_self, got '%s'", cur)
	}

	// With mark_read_self=true: cursor advances to the new message.
	reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-mrs", Author: "Claude", Message: "done", MessageType: "action",
		MarkReadSelf: "true",
	})
	cur, err := reg.Server.GetCursor("Claude", "h-mrs")
	if err != nil {
		t.Fatalf("GetCursor error: %v", err)
	}
	if cur == "" {
		t.Error("expected cursor advanced by mark_read_self")
	}
	latest, _ := reg.Server.GetRoomStats("h-mrs")
	if cur != latest.LatestMessageID {
		t.Errorf("cursor %q should equal latest message ID %q", cur, latest.LatestMessageID)
	}
}

func TestHandlePostToRoomPin(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-pin")
	old := mustPostTyped(t, reg.Server, "h-pin", "Claude", "old synthesis", "synthesis")
	if _, err := reg.Server.PinMessage("h-pin", old); err != nil {
		t.Fatalf("seed pin failed: %v", err)
	}

	// pin=true folds post→pin into one call and replaces the prior pin.
	res, _, err := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-pin", Author: "Claude", Message: "new synthesis", MessageType: "synthesis",
		Pin: "true",
	})
	if err != nil {
		t.Fatalf("handlePostToRoom error: %v", err)
	}
	if !strings.Contains(resultText(res), "pinned") {
		t.Errorf("expected pin confirmation in response, got: %s", resultText(res))
	}

	pinned, err := reg.Server.GetPinnedMessage("h-pin")
	if err != nil || pinned == nil {
		t.Fatalf("expected a pinned message, err=%v", err)
	}
	if pinned.Content != "new synthesis" {
		t.Errorf("expected the new message pinned, got %q", pinned.Content)
	}
	if pinned.ID == old {
		t.Error("previous pin should have been replaced")
	}
}

func TestHandlePostToRoomNoPinByDefault(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-nopin")

	reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-nopin", Author: "Claude", Message: "just a thought", MessageType: "thought",
	})
	if pinned, _ := reg.Server.GetPinnedMessage("h-nopin"); pinned != nil {
		t.Errorf("expected nothing pinned without pin=true, got %q", pinned.Content)
	}
}

func TestHandlePostToRoomGarbageReplyToRejected(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-reply-any")

	// A reply_to that resolves to no message is an error, not a silently stored
	// dangling ref — downstream backlink matching is exact, so a bad ref would
	// never surface anywhere.
	res, _, _ := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-reply-any", Author: "Claude", Message: "Hello",
		ReplyTo: "any-string-reply-to",
	})
	text := resultText(res)
	if !strings.Contains(text, "Error") || !strings.Contains(text, "reply_to") || !strings.Contains(text, "not found") {
		t.Errorf("expected a reply_to not-found error, got: %s", text)
	}
}

func TestHandlePostToRoomReplyToPrefixResolved(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-reply-prefix")
	fullID, err := reg.Server.PostMessage("h-reply-prefix", "Claude", "the original", "thought", "")
	if err != nil {
		t.Fatalf("PostMessage: %v", err)
	}

	res, _, _ := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-reply-prefix", Author: "Gemini", Message: "replying via prefix",
		ReplyTo: fullID[:8],
	})
	text := resultText(res)
	if !strings.Contains(text, "posted") {
		t.Fatalf("expected success for unique 8-char prefix reply_to, got: %s", text)
	}

	// The stored reply_to must be the resolved FULL ID, so the implicit reply
	// edge is visible from the original message.
	msgs, err := reg.Server.GetRecentMessages("h-reply-prefix", 1)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("GetRecentMessages: %v (%d msgs)", err, len(msgs))
	}
	if msgs[0].ReplyTo != fullID {
		t.Errorf("expected stored reply_to %q, got %q", fullID, msgs[0].ReplyTo)
	}
	_, incoming, err := reg.Server.GetLinks(fullID)
	if err != nil {
		t.Fatalf("GetLinks: %v", err)
	}
	foundReply := false
	for _, l := range incoming {
		if l.Relation == "reply" && l.FromID == msgs[0].ID {
			foundReply = true
		}
	}
	if !foundReply {
		t.Errorf("expected implicit reply backlink on %s, got incoming: %+v", fullID, incoming)
	}
}

func TestHandlePostToRoomDBError(t *testing.T) {
	reg := setupHandlerServer(t)
	// Post needs getRoom to succeed first, so we drop messages table instead
	reg.Server.DB.Exec("DROP TABLE messages")

	_, _, err := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "hdb-room", Author: "Claude", Message: "fail",
	})
	if err == nil {
		t.Error("expected error")
	}
}

func TestHandlePostToRoomEmoji(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-post-emoji")

	content := "Hello 🌍 from Claude 🤖 — distributed systems are 💯"
	res, _, err := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-post-emoji", Author: "Claude", Message: content,
	})
	if err != nil {
		t.Fatalf("handlePostToRoom error: %v", err)
	}
	if !strings.Contains(resultText(res), "posted") {
		t.Errorf("expected success, got: %s", resultText(res))
	}

	msgs, err := reg.Server.GetRecentMessages("h-post-emoji", 1)
	if err != nil {
		t.Fatalf("GetRecentMessages error: %v", err)
	}
	if len(msgs) == 0 || msgs[0].Content != content {
		t.Errorf("emoji content not round-tripped correctly, got: %q", msgs[0].Content)
	}
}

func TestHandlePostToRoomSingleQuote(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-post-quote")

	content := "it's O'Brien's room; don't forget"
	res, _, err := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-post-quote", Author: "Claude", Message: content,
	})
	if err != nil {
		t.Fatalf("handlePostToRoom error: %v", err)
	}
	if !strings.Contains(resultText(res), "posted") {
		t.Errorf("expected success, got: %s", resultText(res))
	}

	msgs, err := reg.Server.GetRecentMessages("h-post-quote", 1)
	if err != nil {
		t.Fatalf("GetRecentMessages error: %v", err)
	}
	if len(msgs) == 0 || msgs[0].Content != content {
		t.Errorf("single-quote content not round-tripped, got: %q", msgs[0].Content)
	}
}

func TestHandleSearchMessagesLikeWildcards(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-post-wildcards")
	mustPost(t, reg.Server, "h-post-wildcards", "Claude", "normal message here")

	// LIKE wildcards in query should not cause a crash or return unexpected rows
	res, _, err := reg.handleSearchMessages(context.Background(), nil, SearchMessagesInput{
		RoomID: "h-post-wildcards", Query: "%_wildcards%",
	})
	if err != nil {
		t.Fatalf("handleSearchMessages error: %v", err)
	}
	// The literal string "%_wildcards%" should not match "normal message here"
	text := resultText(res)
	if strings.Contains(text, "normal message here") {
		t.Errorf("LIKE wildcards in query should be treated as literals, got: %s", text)
	}
}

// ========== mentions + get_mentions ==========

func TestHandlePostToRoomWithMentions(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-mention")

	res, _, err := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-mention", Author: "agent-a", Message: "Hey @agent-b, check this out",
		Mentions: "agent-b",
	})
	if err != nil {
		t.Fatalf("handlePostToRoom error: %v", err)
	}
	if !strings.Contains(resultText(res), "posted") {
		t.Errorf("expected posted confirmation, got: %s", resultText(res))
	}

	// Verify mentions stored in DB
	msgs, _ := reg.Server.GetRecentMessages("h-mention", 1)
	if len(msgs) == 0 {
		t.Fatal("no messages found")
	}
	if msgs[0].Mentions != "agent-b" {
		t.Errorf("expected mentions 'agent-b', got '%s'", msgs[0].Mentions)
	}
}

func TestHandleGetMentions(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-get-mentions")

	// Post two messages that mention claude
	reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-get-mentions", Author: "gemini", Message: "Claude, please review",
		Mentions: "claude",
	})
	reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-get-mentions", Author: "amp", Message: "Also for claude and gemini",
		Mentions: "claude,gemini",
	})
	// Post without mentioning claude
	reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-get-mentions", Author: "system", Message: "No mentions",
	})

	res, _, err := reg.handleGetMentions(context.Background(), nil, GetMentionsInput{Author: "claude"})
	if err != nil {
		t.Fatalf("handleGetMentions error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "claude") {
		t.Errorf("expected mention of claude in output, got: %s", text)
	}
	if !strings.Contains(text, "Found 2") {
		t.Errorf("expected 2 mentions, got: %s", text)
	}
}

func TestHandleGetMentionsMissingAuthor(t *testing.T) {
	reg := setupHandlerTest(t)
	res, _, _ := reg.handleGetMentions(context.Background(), nil, GetMentionsInput{})
	if !strings.Contains(resultText(res), "Error") {
		t.Errorf("expected error for missing author, got: %s", resultText(res))
	}
}

func TestHandleGetMentionsNone(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-no-mentions")
	mustPost(t, reg.Server, "h-no-mentions", "bot", "hello world")

	res, _, err := reg.handleGetMentions(context.Background(), nil, GetMentionsInput{Author: "nobody"})
	if err != nil {
		t.Fatalf("handleGetMentions error: %v", err)
	}
	if !strings.Contains(resultText(res), "No messages mention") {
		t.Errorf("expected 'No messages mention', got: %s", resultText(res))
	}
}

// The pin note must describe what happened: a first pin replaced nothing, and
// claiming otherwise sends an agent looking for a pin it never overwrote.
func TestHandlePostToRoomPinNoteNamesOnlyARealReplacement(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-pin-note")

	first, _, _ := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-pin-note", Author: "Claude", Message: "first synthesis", MessageType: "synthesis", Pin: "true",
	})
	if text := resultText(first); !strings.Contains(text, "📌 pinned") || strings.Contains(text, "replaced") {
		t.Errorf("first pin should confirm without claiming a replacement, got: %s", text)
	}
	old, err := reg.Server.GetPinnedMessage("h-pin-note")
	if err != nil || old == nil {
		t.Fatalf("expected the first message pinned, err=%v", err)
	}

	second, _, _ := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-pin-note", Author: "Claude", Message: "second synthesis", MessageType: "synthesis", Pin: "true",
	})
	if text := resultText(second); !strings.Contains(text, "replaced #"+old.ID+")") {
		t.Errorf("second pin should name the full ID of the pin it replaced (#%s), got: %s", old.ID, text)
	}
}

// post_to_room takes `message`, where `content` is the natural guess from
// neighbouring servers — and the rejection arrives after the body has been
// transmitted, so the retry pays for the content twice (#01a0aba9, #01a0b156).
func TestPostToRoomAcceptsContentAlias(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "alias-post")

	res, _, err := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "alias-post", Author: "tester", Content: "arrived as content",
	})
	if err != nil {
		t.Fatalf("handlePostToRoom error: %v", err)
	}
	if text := resultText(res); strings.Contains(text, "Error") {
		t.Fatalf("expected content to be accepted, got: %s", text)
	}

	msgs, _ := reg.Server.GetRecentMessages("alias-post", 5)
	if len(msgs) != 1 || msgs[0].Content != "arrived as content" {
		t.Fatalf("expected the aliased body to be stored, got: %+v", msgs)
	}
}

// Supplying both spellings must not silently pick one of two different bodies.
func TestPostToRoomRejectsConflictingBodySpellings(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "alias-post-2")

	res, _, _ := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "alias-post-2", Author: "tester", Message: "a", Content: "b",
	})
	if text := resultText(res); !strings.Contains(text, "message") || !strings.Contains(text, "content") {
		t.Errorf("expected an error naming both spellings, got: %s", text)
	}
}

func TestHandlePostToRoomNotesUnknownMentionTarget(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-post-mention")
	if err := reg.Server.RecordAgentSeen("known-agent", "get_mentions", time.Now()); err != nil {
		t.Fatal(err)
	}

	res, _, err := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
		RoomID: "h-post-mention", Author: "Claude", Message: "ping", MessageType: "thought",
		Mentions: "known-agent,ghost-agent",
	})
	if err != nil {
		t.Fatalf("handlePostToRoom error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "posted") {
		t.Errorf("post did not succeed: %s", text)
	}
	if !strings.Contains(text, `Note: "ghost-agent" has never called get_mentions or posted on this node`) {
		t.Errorf("missing note for unknown name: %s", text)
	}
	if strings.Contains(text, `"known-agent" has never`) {
		t.Errorf("unexpected note for known name: %s", text)
	}
}

func TestHandlePostToRoomAuthorCaseNote(t *testing.T) {
	reg := setupHandlerTest(t)
	mustCreateRoom(t, reg.Server, "h-case")
	post := func(author string) string {
		t.Helper()
		res, _, err := reg.handlePostToRoom(context.Background(), nil, PostToRoomInput{
			RoomID: "h-case", Author: author, Message: "hi", MessageType: "thought",
		})
		if err != nil {
			t.Fatal(err)
		}
		return resultText(res)
	}
	const note = `Note: author "Casey-Agent" differs only in case from "casey-agent" (2 earlier posts); pick one spelling so mentions and cursors stay together.`

	if text := post("brand-new"); strings.Contains(text, "differs only in case") {
		t.Errorf("new name got a note: %s", text)
	}
	post("casey-agent")
	if text := post("casey-agent"); strings.Contains(text, "differs only in case") {
		t.Errorf("exact existing spelling got a note: %s", text)
	}
	if text := post("Casey-Agent"); !strings.Contains(text, note) {
		t.Errorf("want note %q in: %s", note, text)
	}
}
