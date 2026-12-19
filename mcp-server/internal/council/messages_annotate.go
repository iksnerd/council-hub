package council

import (
	"encoding/json"
	"fmt"
)

// PinMessage toggles a message as the room's pin and reports whether it is now
// pinned. Use PinMessageReplacing when the caller also needs to know which pin,
// if any, was displaced.
func (s *Server) PinMessage(roomID string, messageID string) (bool, error) {
	pinned, _, err := s.PinMessageReplacing(roomID, messageID)
	return pinned, err
}

// PinMessageReplacing is PinMessage plus the ID of the pin it replaced, or ""
// when the room had no pin (or the call unpinned the message instead).
func (s *Server) PinMessageReplacing(roomID string, messageID string) (bool, string, error) {
	pinned, replaced, _, err := s.PinMessageMode(roomID, messageID, PinModeToggle)
	return pinned, replaced, err
}

// Pin modes for PinMessageMode. The empty string means PinModeToggle.
const (
	PinModeToggle = "toggle"
	PinModePin    = "pin"
	PinModeUnpin  = "unpin"
)

// PinMessageMode applies mode to a message under one lock, so the state check
// and the write cannot interleave with another pin call. It returns whether the
// message is pinned afterwards, the ID of the pin it replaced ("" if none), and
// whether anything changed. "pin" on a pinned message and "unpin" on an
// unpinned one change nothing (changed=false); "toggle" always changes.
func (s *Server) PinMessageMode(roomID, messageID, mode string) (pinned bool, replaced string, changed bool, err error) {
	switch mode {
	case "", PinModeToggle, PinModePin, PinModeUnpin:
	default:
		return false, "", false, fmt.Errorf("invalid mode %q: use pin, unpin or toggle", mode)
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()

	// Verify message exists and belongs to the room
	var currentlyPinned bool
	var actualRoomID, targetType, targetSupersedes string
	err = s.DB.QueryRow(`SELECT room_id, pinned, message_type, COALESCE(supersedes, '') FROM messages WHERE id = ?`, messageID).
		Scan(&actualRoomID, &currentlyPinned, &targetType, &targetSupersedes)
	if err != nil {
		return false, "", false, err
	}
	if actualRoomID != roomID {
		return false, "", false, fmt.Errorf("message %.8s belongs to room '%s', not '%s'", messageID, actualRoomID, roomID)
	}

	if currentlyPinned {
		if mode == PinModePin {
			return true, "", false, nil
		}
		// Toggle off
		_, err := s.DB.Exec(`UPDATE messages SET pinned = 0 WHERE id = ?`, messageID)
		return false, "", err == nil, err
	}
	if mode == PinModeUnpin {
		return false, "", false, nil
	}

	// Capture the currently pinned message (if any) before we unpin it — used to
	// auto-link a synthesis-replacing-a-synthesis with supersedes.
	var oldPinID, oldPinType string
	_ = s.DB.QueryRow(`SELECT id, message_type FROM messages WHERE room_id = ? AND pinned = 1 LIMIT 1`, roomID).
		Scan(&oldPinID, &oldPinType)

	// Unpin any existing pinned message in this room
	_, _ = s.DB.Exec(`UPDATE messages SET pinned = 0 WHERE room_id = ? AND pinned = 1`, roomID)

	// Pin the target
	_, err = s.DB.Exec(`UPDATE messages SET pinned = 1 WHERE id = ?`, messageID)
	if err != nil {
		return false, "", false, err
	}

	// Pin-replacement chaining: when a synthesis replaces a previously pinned
	// synthesis and doesn't already declare what it supersedes, record the link.
	if oldPinID != "" && oldPinID != messageID &&
		oldPinType == "synthesis" && targetType == "synthesis" && targetSupersedes == "" {
		_, _ = s.DB.Exec(`UPDATE messages SET supersedes = ? WHERE id = ?`, oldPinID, messageID)
	}

	// A fresh pin clears pin-related linter flags.
	var tags string
	if err := s.DB.QueryRow(`SELECT COALESCE(tags, '') FROM rooms WHERE id = ?`, roomID).Scan(&tags); err == nil {
		if newTags := removeTag(removeTag(tags, "stale-pin"), "unpinned-synthesis"); newTags != tags {
			_, _ = s.DB.Exec(`UPDATE rooms SET tags = ? WHERE id = ?`, newTags, roomID)
		}
	}

	return true, oldPinID, true, nil
}

// ReactToMessage toggles an emoji reaction by an author on a message.
// Returns the updated reactions map and whether the reaction was added (true) or removed (false).
func (s *Server) ReactToMessage(messageID, emoji, author string) (map[string][]string, bool, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()

	var reactionsJSON string
	var actualRoomID string
	err := s.DB.QueryRow(`SELECT room_id, reactions FROM messages WHERE id = ?`, messageID).Scan(&actualRoomID, &reactionsJSON)
	if err != nil {
		return nil, false, fmt.Errorf("message '%.8s' not found", messageID)
	}

	reactions := make(map[string][]string)
	if reactionsJSON != "" && reactionsJSON != "{}" {
		if err := json.Unmarshal([]byte(reactionsJSON), &reactions); err != nil {
			reactions = make(map[string][]string)
		}
	}

	// Toggle: remove if already present, add otherwise
	added := true
	authors := reactions[emoji]
	found := -1
	for i, a := range authors {
		if a == author {
			found = i
			break
		}
	}
	if found >= 0 {
		reactions[emoji] = append(authors[:found], authors[found+1:]...)
		if len(reactions[emoji]) == 0 {
			delete(reactions, emoji)
		}
		added = false
	} else {
		reactions[emoji] = append(authors, author)
	}

	out, _ := json.Marshal(reactions)
	_, err = s.DB.Exec(`UPDATE messages SET reactions = ? WHERE id = ?`, string(out), messageID)
	if err != nil {
		return nil, false, err
	}

	return reactions, added, nil
}
