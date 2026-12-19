package council

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// ListRoomsOptions captures every filter ListRoomsFiltered can apply.
// Zero-valued fields are ignored.
type ListRoomsOptions struct {
	Project       string
	ProjectNotIn  []string // exclude rooms whose normalized project matches any of these
	Tag           string
	Status        string
	ExcludeStatus string // drop rooms in this status (list_rooms hides resolved by default)
	Search        string
	RelatedTo     string // filter to rooms whose related_rooms contains this room ID
	Archived      string // "true": only rooms with archived_at set; "false": only rooms without; "": both
	Limit, Offset int
}

// ListRooms is the legacy entry point preserved for callers that only need
// the historical filter set.
func (s *Server) ListRooms(project, tag, status, search string, limit, offset int) ([]Room, error) {
	return s.ListRoomsFiltered(ListRoomsOptions{
		Project: project,
		Tag:     tag,
		Status:  status,
		Search:  search,
		Limit:   limit,
		Offset:  offset,
	})
}

// ListRoomsFiltered returns rooms matching the supplied filters. Multi-word
// search uses strict AND by default; if that returns zero rows and 2+ words
// were given, it retries once with OR semantics so over-specified queries
// (e.g. "council hub feedback suggestions" where "feedback" appears nowhere)
// still surface the room the agent was looking for.
func (s *Server) ListRoomsFiltered(opts ListRoomsOptions) ([]Room, error) {
	words := strings.Fields(opts.Search)

	rooms, err := s.listRoomsMatch(opts, words, "AND")
	if err != nil {
		return nil, err
	}
	if len(rooms) == 0 && len(words) >= 2 {
		return s.listRoomsMatch(opts, words, "OR")
	}
	return rooms, nil
}

// listRoomsMatch runs the underlying list_rooms query. searchJoin is "AND" or
// "OR" and controls how multiple search words are combined across the
// id/description/tags LIKE clauses.
func (s *Server) listRoomsMatch(opts ListRoomsOptions, words []string, searchJoin string) ([]Room, error) {
	where, args := roomFilterSQL(opts, words, searchJoin)
	query := `SELECT id, description, status, project, tech_stack, tags, system_prompt, related_rooms, COALESCE(related_types, ''), created_at, updated_at, archived_at FROM rooms WHERE 1=1` + where

	query += ` ORDER BY updated_at DESC LIMIT ? OFFSET ?`

	limit := opts.Limit
	offset := opts.Offset
	if limit <= 0 {
		limit = 50
	} else if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	args = append(args, limit, offset)

	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var rooms []Room
	for rows.Next() {
		var r Room
		if err := rows.Scan(&r.ID, &r.Description, &r.Status, &r.Project, &r.TechStack, &r.Tags, &r.SystemPrompt, &r.RelatedRooms, &r.RelatedTypes, &r.CreatedAt, &r.UpdatedAt, &r.ArchivedAt); err != nil {
			return nil, err
		}
		rooms = append(rooms, r)
	}
	return rooms, rows.Err()
}

// roomFilterSQL builds the " AND ..." filter fragment shared by the list and
// count queries, so the two can never disagree about which rooms match.
func roomFilterSQL(opts ListRoomsOptions, words []string, searchJoin string) (string, []any) {
	var q string
	var args []any
	if opts.Project != "" {
		q += ` AND project = ?`
		args = append(args, normalizeProject(opts.Project))
	}
	if len(opts.ProjectNotIn) > 0 {
		placeholders := make([]string, 0, len(opts.ProjectNotIn))
		for _, p := range opts.ProjectNotIn {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			placeholders = append(placeholders, "?")
			args = append(args, normalizeProject(p))
		}
		if len(placeholders) > 0 {
			q += ` AND project NOT IN (` + strings.Join(placeholders, ",") + `)`
		}
	}
	if opts.Tag != "" {
		q += ` AND (',' || tags || ',') LIKE '%,' || ? || ',%'`
		args = append(args, opts.Tag)
	}
	if opts.Status != "" {
		q += ` AND status = ?`
		args = append(args, opts.Status)
	}
	if opts.ExcludeStatus != "" {
		q += ` AND status != ?`
		args = append(args, opts.ExcludeStatus)
	}
	switch opts.Archived {
	case "true":
		q += ` AND archived_at IS NOT NULL`
	case "false":
		q += ` AND archived_at IS NULL`
	}
	if opts.RelatedTo != "" {
		q += ` AND (',' || related_rooms || ',') LIKE '%,' || ? || ',%'`
		args = append(args, opts.RelatedTo)
	}
	if len(words) > 0 {
		clauses := make([]string, 0, len(words))
		for _, word := range words {
			clauses = append(clauses, `(id LIKE '%' || ? || '%' OR description LIKE '%' || ? || '%' OR tags LIKE '%' || ? || '%')`)
			args = append(args, word, word, word)
		}
		sep := " AND "
		if searchJoin == "OR" {
			sep = " OR "
		}
		q += ` AND (` + strings.Join(clauses, sep) + `)`
	}

	return q, args
}

// CountRooms returns how many rooms match opts, ignoring Limit and Offset. It
// uses strict AND search semantics (no OR fallback).
func (s *Server) CountRooms(opts ListRoomsOptions) (int, error) {
	where, args := roomFilterSQL(opts, strings.Fields(opts.Search), "AND")
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM rooms WHERE 1=1`+where, args...).Scan(&n)
	return n, err
}

// SimilarRoom represents a room that may overlap with a newly created one.
type SimilarRoom struct {
	ID          string
	Description string
	Tags        string
	Project     string
	MatchReason string
}

// stopWords are short/common words excluded from description keyword matching.
var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "that": true,
	"this": true, "are": true, "was": true, "from": true, "have": true,
	"room": true, "rooms": true,
}

// Similarity scoring. Every signal is weighted by how rare it is across the
// active rooms (a simple IDF), so a tag or word carried by most rooms adds
// almost nothing and a rare one adds up to its maximum.
const (
	simTagMax        = 2.0 // a tag no other room has
	simIDWordMax     = 2.0 // a word in the candidate's id that the new room also uses
	simTopicMax      = 1.5 // a word in the candidate's description that the new room also uses
	simProjectBonus  = 0.5 // same project; added only when some content signal already matched
	simThreshold     = 3.0 // minimum score for a candidate in the same (or an unknown) project
	simOtherProject  = 4.5 // minimum score when both rooms name a different project
	simCorpusLimit   = 1000
	simMinWordLength = 4
)

// normProject lowercases a project name and drops everything but letters and
// digits, so "Pago-Mobile" and "pago_mobile" compare equal.
func normProject(p string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(p) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sameProject reports whether two project names are the same after normalising.
func sameProject(a, b string) bool { return normProject(a) == normProject(b) }

// simWords splits text into lowercase significant words: letters and digits
// only, at least simMinWordLength long, not stop words.
func simWords(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len(w) >= simMinWordLength && !stopWords[w] {
			out[w] = true
		}
	}
	return out
}

func simTags(tags string) map[string]bool {
	out := map[string]bool{}
	for _, t := range strings.Split(tags, ",") {
		if t = strings.TrimSpace(strings.ToLower(t)); t != "" {
			out[t] = true
		}
	}
	return out
}

// idf is ln((N+1)/df) scaled to 0..1: 1 for a term only one room has, near 0
// for a term nearly every room has.
func idf(df, n int) float64 {
	if df < 1 {
		df = 1
	}
	return math.Log(float64(n+1)/float64(df)) / math.Log(float64(n+1))
}

// FindSimilarRooms returns rooms that overlap with the given metadata.
// excludeID is the room to exclude (typically the one just created).
// Returns at most limit results, sorted by similarity score descending, ties
// by id. Errors are non-fatal — callers should silently discard them.
//
// Scoring (one query over the active rooms, no per-room queries):
//   - shared tag: up to 2.0, scaled by the tag's IDF
//   - shared word with the candidate's id: up to 2.0, scaled by IDF
//   - shared word with the candidate's description: up to 1.5, scaled by IDF
//   - same project: +0.5, only when a content signal matched
//
// A candidate needs 3.0 when the projects match or one is unset, and 4.5 when
// both name different projects (compared without case or punctuation).
func (s *Server) FindSimilarRooms(excludeID, description, project, tags string, limit int) ([]SimilarRoom, error) {
	inputTags := simTags(tags)
	// Input words: the description plus the new room's own id.
	inputWords := simWords(description)
	for w := range simWords(excludeID) {
		inputWords[w] = true
	}

	// If no useful signal, skip the query.
	if len(inputTags) == 0 && len(inputWords) == 0 {
		return nil, nil
	}

	rows, err := s.DB.Query(`SELECT id, COALESCE(description, ''), COALESCE(project, ''), COALESCE(tags, '')
		FROM rooms WHERE status = 'active' ORDER BY updated_at DESC, id LIMIT ?`, simCorpusLimit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	type doc struct {
		room    Room
		tags    map[string]bool
		idWords map[string]bool
		dWords  map[string]bool
	}
	var docs []doc
	tagDF := map[string]int{}
	wordDF := map[string]int{}
	for rows.Next() {
		var r Room
		if err := rows.Scan(&r.ID, &r.Description, &r.Project, &r.Tags); err != nil {
			return nil, err
		}
		if r.ID == excludeID {
			continue
		}
		d := doc{room: r, tags: simTags(r.Tags), idWords: simWords(r.ID), dWords: simWords(r.Description)}
		for t := range d.tags {
			tagDF[t]++
		}
		for w := range d.idWords {
			wordDF[w]++
		}
		for w := range d.dWords {
			if !d.idWords[w] {
				wordDF[w]++
			}
		}
		docs = append(docs, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	n := len(docs)

	type scored struct {
		room   Room
		score  float64
		reason []string
	}
	var candidates []scored
	for _, d := range docs {
		sc := scored{room: d.room}
		for _, t := range sortedKeys(d.tags) {
			if inputTags[t] {
				sc.score += simTagMax * idf(tagDF[t], n)
				sc.reason = append(sc.reason, "tag:"+t)
			}
		}
		for _, w := range sortedKeys(d.idWords) {
			if inputWords[w] {
				sc.score += simIDWordMax * idf(wordDF[w], n)
				sc.reason = append(sc.reason, "topic:"+w)
			}
		}
		for _, w := range sortedKeys(d.dWords) {
			if inputWords[w] && !d.idWords[w] {
				sc.score += simTopicMax * idf(wordDF[w], n)
				sc.reason = append(sc.reason, "topic:"+w)
			}
		}

		threshold := simThreshold
		if sc.score > 0 && sameProject(d.room.Project, project) {
			sc.score += simProjectBonus
		} else if normProject(d.room.Project) != "" && normProject(project) != "" {
			threshold = simOtherProject
		}
		if sc.score >= threshold {
			candidates = append(candidates, sc)
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].room.ID < candidates[j].room.ID
	})

	if limit > 0 && len(candidates) > limit {
		candidates = candidates[:limit]
	}

	result := make([]SimilarRoom, len(candidates))
	for i, c := range candidates {
		// Summarise reason: shared tags first, then keywords.
		var tagParts, words []string
		seen := map[string]bool{}
		for _, r := range c.reason {
			if seen[r] {
				continue
			}
			seen[r] = true
			if strings.HasPrefix(r, "tag:") {
				tagParts = append(tagParts, strings.TrimPrefix(r, "tag:"))
			} else {
				words = append(words, strings.TrimPrefix(r, "topic:"))
			}
		}
		var parts []string
		if len(tagParts) > 0 {
			parts = append(parts, "shared tags: "+strings.Join(tagParts, ", "))
		}
		if len(words) > 0 {
			parts = append(parts, "similar topic: "+strings.Join(words, ", "))
		}
		result[i] = SimilarRoom{
			ID:          c.room.ID,
			Description: c.room.Description,
			Tags:        c.room.Tags,
			Project:     c.room.Project,
			MatchReason: strings.Join(parts, "; "),
		}
	}
	return result, nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
