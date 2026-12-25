package council

import (
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// GetMessageByID returns a single message by its ID.
func (s *Server) GetMessageByID(id string) (Message, error) {
	return scanMessage(s.DB.QueryRow(
		fmt.Sprintf(`SELECT %s FROM messages WHERE id = ?`, messageColumns), id,
	))
}

// maxPrefixCandidates bounds how many rows ResolveMessageID displays for an
// ambiguous prefix — enough to show the ambiguity is real without rendering an
// unbounded candidate list.
const maxPrefixCandidates = 6

// minResolvePrefixLen is the shortest prefix ResolveMessageID will attempt to
// match. Every display surface prints 8-char prefixes (#%.8s), so anything
// shorter never came from our own output — and short prefixes both match too
// promiscuously to be safe addresses and force wide index scans.
const minResolvePrefixLen = 8

// PrefixCandidate is one match for an ambiguous ID prefix, with enough context
// (room, author, type) to tell candidates apart at a glance.
type PrefixCandidate struct {
	ID          string
	RoomID      string
	Author      string
	MessageType string
}

// ErrAmbiguousMessageID is returned by ResolveMessageID when a prefix matches
// more than one message. Candidates is capped at maxPrefixCandidates; Truncated
// is true if more matches exist beyond what's listed.
type ErrAmbiguousMessageID struct {
	Prefix     string
	Candidates []PrefixCandidate
	Truncated  bool
}

func (e *ErrAmbiguousMessageID) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "'%s' is an ambiguous prefix — multiple messages match:", e.Prefix)
	for _, c := range e.Candidates {
		fmt.Fprintf(&b, "\n  #%s in %s by %s (%s)", c.ID, c.RoomID, c.Author, c.MessageType)
	}
	if e.Truncated {
		b.WriteString("\n  ...and more")
	}
	b.WriteString("\n\nUse a longer prefix, or the full message ID (from search_messages or get_links), to disambiguate.")
	return b.String()
}

// ResolveMessageID resolves a possibly-truncated message ID to its full UUIDv7.
// Every display surface (transcripts, notebook entries, get_links, re:/supersedes
// annotations) prints an 8-char prefix (#%.8s) for readability, but UUIDv7's
// first 8 hex chars are only the top bits of a millisecond timestamp — messages
// posted within the same ~65s window collide on it. Every ID-taking tool used to
// require an exact full ID, so a prefix copied from a transcript silently
// resolved to "not found" with no hint why. This makes those prefixes into real
// addresses: an exact match wins immediately (so already-full IDs are untouched
// and incur no extra query cost beyond the initial lookup); otherwise a prefix
// of at least minResolvePrefixLen chars resolves if unique, or fails loudly
// naming the candidates if ambiguous. Shorter non-exact input is rejected as
// not-found rather than matched — it never came from our own display output.
func (s *Server) ResolveMessageID(id string) (string, error) {
	if id == "" {
		return "", fmt.Errorf("message id is required")
	}

	var exact string
	err := s.DB.QueryRow(`SELECT id FROM messages WHERE id = ?`, id).Scan(&exact)
	if err == nil {
		return exact, nil
	}
	if err != sql.ErrNoRows {
		return "", err
	}

	if len(id) < minResolvePrefixLen {
		return "", fmt.Errorf("message '%s' not found (prefixes must be at least %d characters; use the 8-char #prefix printed in transcripts, or the full ID)", id, minResolvePrefixLen)
	}

	// Range scan instead of LIKE: `id LIKE ? || '%'` can't use the primary-key
	// index under the default BINARY collation, so it full-scans messages. UUIDv7
	// IDs are lowercase hex plus '-', all of which sort below 'g', so prefix+"g"
	// is a strict upper bound for every id sharing the prefix — the pair of
	// comparisons becomes an index range seek. Fetch one row past the display cap
	// so Truncated ("...and more") is exact, not a guess.
	rows, qerr := s.DB.Query(
		`SELECT id, room_id, author, message_type FROM messages WHERE id >= ? AND id < ? ORDER BY id LIMIT ?`,
		id, id+"g", maxPrefixCandidates+1,
	)
	if qerr != nil {
		return "", qerr
	}
	defer func() { _ = rows.Close() }()

	var candidates []PrefixCandidate
	for rows.Next() {
		var c PrefixCandidate
		if serr := rows.Scan(&c.ID, &c.RoomID, &c.Author, &c.MessageType); serr != nil {
			continue
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}

	switch len(candidates) {
	case 0:
		return "", fmt.Errorf("message '%s' not found (checked as both a full ID and a prefix)", id)
	case 1:
		return candidates[0].ID, nil
	default:
		truncated := len(candidates) > maxPrefixCandidates
		if truncated {
			candidates = candidates[:maxPrefixCandidates]
		}
		return "", &ErrAmbiguousMessageID{Prefix: id, Candidates: candidates, Truncated: truncated}
	}
}

// ResolveMessageIDInRoom is ResolveMessageID with the lookup scoped to roomID
// first. UUIDv7 prefixes collide across rooms (8 hex chars is a ~65s window), so
// a reference written while posting to a room almost always means a message in
// that room; a same-prefix message elsewhere is not ambiguity. Resolution order:
// exact full ID (any room), then a prefix unique within roomID, ambiguity if
// several in roomID share it, and only when roomID has no match does it fall
// back to the global lookup (an intentional cross-room reference).
func (s *Server) ResolveMessageIDInRoom(id, roomID string) (string, error) {
	if roomID == "" || id == "" || len(id) < minResolvePrefixLen {
		return s.ResolveMessageID(id)
	}
	var exact string
	if err := s.DB.QueryRow(`SELECT id FROM messages WHERE id = ?`, id).Scan(&exact); err == nil {
		return exact, nil
	}
	rows, err := s.DB.Query(
		`SELECT id, room_id, author, message_type FROM messages WHERE room_id = ? AND id >= ? AND id < ? ORDER BY id LIMIT ?`,
		roomID, id, id+"g", maxPrefixCandidates+1,
	)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	var candidates []PrefixCandidate
	for rows.Next() {
		var c PrefixCandidate
		if serr := rows.Scan(&c.ID, &c.RoomID, &c.Author, &c.MessageType); serr == nil {
			candidates = append(candidates, c)
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	switch len(candidates) {
	case 0:
		return s.ResolveMessageID(id)
	case 1:
		return candidates[0].ID, nil
	default:
		truncated := len(candidates) > maxPrefixCandidates
		if truncated {
			candidates = candidates[:maxPrefixCandidates]
		}
		return "", &ErrAmbiguousMessageID{Prefix: id, Candidates: candidates, Truncated: truncated}
	}
}

// GetRevisionHistory returns every version of a message in chronological order
// (oldest → newest), walking the append-only revises chain. messageID may name any
// node in the chain — the walk finds the head, then follows revises back to the
// root. A message that's never been edited returns a single-element slice.
//
// The backward walk to the root is one recursive query instead of one round trip
// per version: a long edit history (a ledger correction re-typed many times, say)
// previously cost a query per hop.
func (s *Server) GetRevisionHistory(messageID string) ([]Message, error) {
	if _, err := s.GetMessageByID(messageID); err != nil {
		return nil, err
	}
	headID := s.headOfRevisionChain(messageID)

	rows, err := s.DB.Query(fmt.Sprintf(`
		WITH RECURSIVE chain(id, revises, depth) AS (
			SELECT id, revises, 0 FROM messages WHERE id = ?
			UNION ALL
			SELECT m.id, m.revises, c.depth + 1
			FROM messages m
			JOIN chain c ON m.id = c.revises
			WHERE c.depth < 1000 -- bound against any accidental cycle
		)
		SELECT %s FROM messages WHERE id IN (SELECT id FROM chain) ORDER BY id ASC`, messageColumns), headID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	chain, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	// The head read can race a concurrent purge and leave the chain empty even
	// though the message existed at the top of this call; never hand back an empty
	// slice with a nil error — callers index chain[len-1].
	if len(chain) == 0 {
		return nil, fmt.Errorf("message #%.8s not found", messageID)
	}
	return chain, nil
}

// GetMessagesFromIDInclusive returns all messages in roomID with id >= fromID, in chronological order.
// UUID v7 IDs are time-ordered, so this correctly captures the starting message and everything after it.
func (s *Server) GetMessagesFromIDInclusive(roomID, fromID string) ([]Message, error) {
	rows, err := s.DB.Query(fmt.Sprintf(`
		SELECT %s FROM messages WHERE room_id = ? AND id >= ? ORDER BY id ASC`, messageColumns),
		roomID, fromID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return scanMessages(rows)
}

func (s *Server) GetPinnedMessage(roomID string) (*Message, error) {
	m, err := scanMessage(s.DB.QueryRow(
		fmt.Sprintf(`SELECT %s FROM messages WHERE room_id = ? AND pinned = 1 AND `+headClause("")+` LIMIT 1`, messageColumns),
		roomID,
	))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Server) GetMessagesByIDs(ids []string) ([]Message, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	placeholders, args := inClause(ids)

	query := fmt.Sprintf(`SELECT %s FROM messages WHERE id IN (%s) ORDER BY id ASC`, messageColumns, placeholders)
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return scanMessages(rows)
}

func (s *Server) GetRecentMessages(roomID string, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}

	// Verify room exists
	_, err := s.GetRoom(roomID)
	if err != nil {
		return nil, fmt.Errorf("room '%s' not found", roomID)
	}

	// Get last N messages in reverse, then flip to chronological. Collapse to head
	// revisions; retracted nodes stay (they render as tombstones).
	rows, err := s.DB.Query(fmt.Sprintf(`SELECT %s FROM messages WHERE room_id = ? AND `+headClause("")+` ORDER BY id DESC LIMIT ?`, messageColumns), roomID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	msgs, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}

	// Reverse to chronological order
	slices.Reverse(msgs)
	return msgs, nil
}

// GetMessagesPage returns up to limit head messages of a room in chronological
// order. With afterID it pages forward from that cursor (oldest first); with
// beforeID it returns the newest limit messages older than the cursor. hasMore
// reports whether more messages exist in the direction of travel.
func (s *Server) GetMessagesPage(roomID, afterID, beforeID string, limit int) (msgs []Message, hasMore bool, err error) {
	if limit <= 0 {
		limit = 50
	}
	where := `room_id = ? AND ` + headClause("")
	args := []any{roomID}
	order := "ASC"
	if afterID != "" {
		where += ` AND id > ?`
		args = append(args, afterID)
	}
	if beforeID != "" {
		where += ` AND id < ?`
		args = append(args, beforeID)
		if afterID == "" {
			order = "DESC"
		}
	}
	args = append(args, limit+1)
	rows, err := s.DB.Query(fmt.Sprintf(`SELECT %s FROM messages WHERE %s ORDER BY id %s LIMIT ?`, messageColumns, where, order), args...)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()
	msgs, err = scanMessages(rows)
	if err != nil {
		return nil, false, err
	}
	if len(msgs) > limit {
		hasMore = true
		msgs = msgs[:limit]
	}
	if order == "DESC" {
		slices.Reverse(msgs)
	}
	return msgs, hasMore, nil
}

// GetMessagesAfterID returns messages with ID > afterID for a room, in chronological order.
func (s *Server) GetMessagesAfterID(roomID string, afterID string) ([]Message, error) {
	rows, err := s.DB.Query(fmt.Sprintf(`
		SELECT %s
		FROM messages
		WHERE room_id = ? AND id > ? AND `+headClause("")+`
		ORDER BY timestamp ASC`, messageColumns),
		roomID, afterID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return scanMessages(rows)
}

// RoomHasLiveSynthesis reports whether the room has a synthesis that is a head
// revision and not retracted, the same notion of live that reads use.
func (s *Server) RoomHasLiveSynthesis(roomID string) (bool, error) {
	var found bool
	err := s.DB.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM messages
		WHERE room_id = ? AND message_type = 'synthesis' AND `+liveClause("")+`)`, roomID).Scan(&found)
	return found, err
}

// GetLatestPerType returns the most recent message for each message_type in a room.
func (s *Server) GetLatestPerType(roomID string) ([]Message, error) {
	// Return up to 2 most recent messages per type so agents see both the latest
	// and its predecessor (useful when the latest superseded an earlier key message).
	rows, err := s.DB.Query(fmt.Sprintf(`
		SELECT %s
		FROM (
			SELECT *, ROW_NUMBER() OVER (PARTITION BY message_type ORDER BY id DESC) as rn
			FROM messages
			WHERE room_id = ? AND is_summary = 0 AND `+liveClause("")+`
		) ranked
		WHERE rn <= 2
		ORDER BY message_type, id DESC`, messageColumns),
		roomID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return scanMessages(rows)
}

func (s *Server) SearchMessages(query, author, messageType, roomID, project, since, until string, limit int) ([]Message, error) {
	return s.SearchMessagesByWorkItem("", query, author, messageType, "", roomID, project, since, until, limit)
}

// ValidWorkItemID reports whether id is usable as a work_item filter: the same
// shape {wi:ID} tokens are recognised with (workItemRefRe).
func ValidWorkItemID(id string) bool {
	return workItemIDRe.MatchString(id)
}

var workItemIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// tagsClause builds the filter for message-level tags: a message matches when it
// carries every tag in the CSV. msg_tags is stored as a normalized CSV
// ("a,b", see NormalizeMessageTags), so the column is wrapped in commas and each
// tag is looked up as ",tag," with instr: whole tags only ("meta-feedback" does
// not match "meta-feedback-old"), and no LIKE wildcards. An empty or all-blank
// CSV adds no filter.
func tagsClause(alias, tagsCSV string) (string, []any) {
	var clause string
	var args []any
	for _, t := range strings.Split(NormalizeMessageTags(tagsCSV), ",") {
		if t == "" {
			continue
		}
		clause += ` AND instr(',' || COALESCE(` + alias + `.msg_tags, '') || ',', ?) > 0`
		args = append(args, ","+t+",")
	}
	return clause, args
}

// inClause returns the "?,?,..." list for an IN (...) over ids, and the ids as
// query args in the same order. No ids gives an empty list and no args.
func inClause(ids []string) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(ids)), ","), args
}

// roomFilterClause narrows to one room id or a comma-separated list of them.
func roomFilterClause(roomID string) (string, []any) {
	if roomID == "" {
		return "", nil
	}
	parts := strings.Split(roomID, ",")
	if len(parts) == 1 {
		return ` AND m.room_id = ?`, []any{strings.TrimSpace(parts[0])}
	}
	var roomIDs []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			roomIDs = append(roomIDs, p)
		}
	}
	if len(roomIDs) == 0 {
		return "", nil
	}
	placeholders, args := inClause(roomIDs)
	return ` AND m.room_id IN (` + placeholders + `)`, args
}

// authorTypeTagsClause builds the author, message type and tags search filters.
func authorTypeTagsClause(author, messageType, tags string) (string, []any) {
	var clause string
	var args []any
	if author != "" {
		clause += ` AND m.author = ?`
		args = append(args, author)
	}
	if messageType != "" {
		clause += ` AND m.message_type = ?`
		args = append(args, messageType)
	}
	tagSQL, tagArgs := tagsClause("m", tags)
	return clause + tagSQL, append(args, tagArgs...)
}

// timeRangeClause bounds the message timestamp; an empty bound adds no filter.
func timeRangeClause(since, until string) (string, []any) {
	var clause string
	var args []any
	since, until = NormalizeTimestamp(since, false), NormalizeTimestamp(until, true)
	if since != "" {
		clause += ` AND m.timestamp >= ?`
		args = append(args, since)
	}
	if until != "" {
		clause += ` AND m.timestamp <= ?`
		args = append(args, until)
	}
	return clause, args
}

// SearchMessagesByWorkItem is SearchMessages narrowed to messages containing the
// literal token {wi:workItem}. An empty workItem adds no filter. The match is
// exact and case-sensitive (instr, not LIKE, so "_" in an id is not a wildcard);
// spelling variants in free text are deliberately not matched.
func (s *Server) SearchMessagesByWorkItem(workItem, query, author, messageType, tags, roomID, project, since, until string, limit int) ([]Message, error) {
	return s.searchMessages(" AND ", workItem, query, author, messageType, tags, roomID, project, since, until, limit)
}

// SearchMessagesAnyWord matches messages holding at least one word of the query,
// best ranked first.
func (s *Server) SearchMessagesAnyWord(query, author, messageType, tags, roomID, project, since, until string, limit int) ([]Message, error) {
	return s.searchMessages(" OR ", "", query, author, messageType, tags, roomID, project, since, until, limit)
}

func (s *Server) searchMessages(op, workItem, query, author, messageType, tags, roomID, project, since, until string, limit int) ([]Message, error) {
	// Search surfaces only current, live nodes: head revisions, never retracted
	// tombstones. Old revisions linger in the FTS index but are filtered here.
	where := `WHERE 1=1 AND ` + liveClause("m")
	var args []any
	join := ""
	orderBy := `ORDER BY m.timestamp DESC`

	if query != "" {
		join += ` JOIN messages_fts f ON m.rowid = f.rowid`
		var terms []string
		for _, word := range strings.Fields(query) {
			clean := strings.ReplaceAll(word, "\"", "")
			if clean != "" {
				terms = append(terms, "\""+clean+"\"")
			}
		}
		if len(terms) > 0 {
			where += ` AND messages_fts MATCH ?`
			args = append(args, strings.Join(terms, op))
			orderBy = `ORDER BY bm25(messages_fts), m.timestamp DESC`
		}
	}
	if workItem != "" {
		where += ` AND instr(m.content, ?) > 0`
		args = append(args, "{wi:"+workItem+"}")
	}
	fieldSQL, fieldArgs := authorTypeTagsClause(author, messageType, tags)
	where += fieldSQL
	args = append(args, fieldArgs...)
	roomSQL, roomArgs := roomFilterClause(roomID)
	where += roomSQL
	args = append(args, roomArgs...)
	if project != "" {
		join += ` JOIN rooms r ON m.room_id = r.id`
		where += ` AND r.project = ?`
		args = append(args, normalizeProject(project))
	}
	timeSQL, timeArgs := timeRangeClause(since, until)
	where += timeSQL
	args = append(args, timeArgs...)

	if limit <= 0 || limit > 100 {
		limit = 20
	}

	// Prefix each column with "m." for the join-capable query
	prefixed := "m." + strings.ReplaceAll(messageColumns, ", ", ", m.")
	q := fmt.Sprintf(`SELECT %s FROM messages m%s %s %s LIMIT ?`, prefixed, join, where, orderBy)
	args = append(args, limit)

	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return scanMessages(rows)
}
