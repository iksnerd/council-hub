package council

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	sqlite_vec "github.com/asg017/sqlite-vec-go-bindings/cgo"
)

func init() {
	sqlite_vec.Auto()
}

// StoreVector upserts a vector into the given table (message_vectors or room_vectors).
// Acquires its own lock — do not call while holding s.Mu.
func (s *Server) StoreVector(table, id string, vec []float32) error {
	idCol := "message_id"
	parentTable := "messages"
	if table == "room_vectors" {
		idCol = "room_id"
		parentTable = "rooms"
	}

	serialized, err := sqlite_vec.SerializeFloat32(vec)
	if err != nil {
		return fmt.Errorf("serialize vector: %w", err)
	}

	s.Mu.Lock()
	defer s.Mu.Unlock()

	// Delete existing vector if present (upsert)
	_, _ = s.DB.Exec(fmt.Sprintf(`DELETE FROM %s WHERE %s = ?`, table, idCol), id)

	// EmbedAsync runs this in a background goroutine, so the message/room can be
	// deleted or purged before the embedding finishes — insert only if the parent
	// row still exists, or a straggling embed leaves an orphan vector that nothing
	// (delete/purge already ran and is done) ever cleans up.
	_, err = s.DB.Exec(
		fmt.Sprintf(`INSERT INTO %s(%s, embedding) SELECT ?, ? WHERE EXISTS (SELECT 1 FROM %s WHERE id = ?)`, table, idCol, parentTable),
		id, serialized, id,
	)
	return err
}

// deleteVectorsLocked removes multiple vectors. Caller MUST hold s.Mu.
func (s *Server) deleteVectorsLocked(table string, ids []string) {
	if len(ids) == 0 {
		return
	}
	idCol := "message_id"
	if table == "room_vectors" {
		idCol = "room_id"
	}

	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}

	_, _ = s.DB.Exec(
		fmt.Sprintf(`DELETE FROM %s WHERE %s IN (%s)`, table, idCol, strings.Join(placeholders, ",")),
		args...,
	)
}

// SearchMessagesSemantic finds messages similar to the query vector.
func (s *Server) SearchMessagesSemantic(query string, roomID, project, author, messageType, tags, since, until string, limit int) ([]Message, error) {
	if s.Embedder == nil {
		return nil, fmt.Errorf("semantic search unavailable: no embedder configured")
	}

	queryVec, err := s.Embedder.Embed(context.Background(), query)
	if err != nil {
		if strings.Contains(err.Error(), "still be loading") {
			return nil, fmt.Errorf("semantic search temporarily unavailable: embedding model is loading into memory — try again in a few seconds")
		}
		return nil, fmt.Errorf("embed query: %w", err)
	}

	serialized, err := sqlite_vec.SerializeFloat32(queryVec)
	if err != nil {
		return nil, fmt.Errorf("serialize query vector: %w", err)
	}

	if limit <= 0 {
		limit = 20
	}

	// First: get candidate message IDs from vector search (wider net)
	candidateLimit := limit * 3
	vecRows, err := s.DB.Query(
		`SELECT message_id, distance FROM message_vectors WHERE embedding MATCH ? ORDER BY distance LIMIT ?`,
		serialized, candidateLimit,
	)
	if err != nil {
		return nil, fmt.Errorf("vector search: %w", err)
	}
	defer func() { _ = vecRows.Close() }()

	var candidateIDs []string
	distances := make(map[string]float64)
	for vecRows.Next() {
		var id string
		var dist float64
		if err := vecRows.Scan(&id, &dist); err != nil {
			continue
		}
		candidateIDs = append(candidateIDs, id)
		distances[id] = dist
	}

	if len(candidateIDs) == 0 {
		return nil, nil
	}

	// Second: fetch full messages with filters applied
	placeholders := make([]string, len(candidateIDs))
	args := make([]any, len(candidateIDs))
	for i, id := range candidateIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	// Surface only current, live nodes: head revisions, never retracted tombstones.
	where := fmt.Sprintf(`WHERE m.id IN (%s) AND `+liveClause("m"), strings.Join(placeholders, ","))

	if roomID != "" {
		parts := strings.Split(roomID, ",")
		if len(parts) == 1 {
			where += ` AND m.room_id = ?`
			args = append(args, strings.TrimSpace(parts[0]))
		} else {
			rPlaceholders := make([]string, 0, len(parts))
			for _, p := range parts {
				p = strings.TrimSpace(p)
				if p != "" {
					rPlaceholders = append(rPlaceholders, "?")
					args = append(args, p)
				}
			}
			if len(rPlaceholders) > 0 {
				where += ` AND m.room_id IN (` + strings.Join(rPlaceholders, ",") + `)`
			}
		}
	}
	if author != "" {
		where += ` AND m.author = ?`
		args = append(args, author)
	}
	if messageType != "" {
		where += ` AND m.message_type = ?`
		args = append(args, messageType)
	}
	if c, a := tagsClause("m", tags); c != "" {
		where += c
		args = append(args, a...)
	}

	// A subquery rather than a JOIN: messageColumns is unqualified, and rooms also
	// has an `id` column, so joining made every project-filtered search fail with
	// "ambiguous column name: id".
	if project != "" {
		where += ` AND m.room_id IN (SELECT id FROM rooms WHERE project = ?)`
		args = append(args, normalizeProject(project))
	}
	since, until = NormalizeTimestamp(since, false), NormalizeTimestamp(until, true)
	if since != "" {
		where += ` AND m.timestamp >= ?`
		args = append(args, since)
	}
	if until != "" {
		where += ` AND m.timestamp <= ?`
		args = append(args, until)
	}

	q := fmt.Sprintf(`SELECT %s FROM messages m %s`, messageColumns, where)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("fetch messages: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var messages []Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			continue
		}
		messages = append(messages, m)
	}

	// Sort by distance (closest first), then truncate to limit
	sortByDistance(messages, distances)
	if len(messages) > limit {
		messages = messages[:limit]
	}

	return messages, nil
}

// sortByDistance orders messages by their vector distance (ascending).
func sortByDistance(messages []Message, distances map[string]float64) {
	for i := 1; i < len(messages); i++ {
		for j := i; j > 0; j-- {
			di := distances[messages[j].ID]
			dj := distances[messages[j-1].ID]
			if di < dj {
				messages[j], messages[j-1] = messages[j-1], messages[j]
			} else {
				break
			}
		}
	}
}

// EmbedAsync generates and stores a vector embedding in the background.
// Non-fatal: logs warnings on failure, never blocks the caller.
func (s *Server) EmbedAsync(table, id, text string) {
	if s.Embedder == nil {
		return
	}
	go func() {
		vec, err := s.Embedder.Embed(context.Background(), text)
		if err != nil {
			s.Logger.Warn("embedding failed", "table", table, "id", id, "error", err)
			return
		}
		if err := s.StoreVector(table, id, vec); err != nil {
			s.Logger.Warn("store vector failed", "table", table, "id", id, "error", err)
		}
	}()
}

// RunEmbedBackfill periodically backfills missing embeddings. Runs every 10
// minutes so that messages posted while Ollama was unavailable (or while the
// model was evicted from memory) are retried quickly.
func (s *Server) RunEmbedBackfill(ctx context.Context) {
	if s.Embedder == nil {
		return
	}

	// Initial backfill on startup.
	s.BackfillEmbeddings(ctx)

	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.LogEmbeddingStatus()
			s.BackfillEmbeddings(ctx)
		}
	}
}

// EmbeddingCoverage returns total vs. indexed counts for messages and rooms.
// Messages count only live heads (liveClause), on both sides: superseded
// revisions and retractions are never embedded by design, and a vector left
// over from before an edit or retraction isn't searchable, so counting either
// made a fully indexed node report a permanent gap.
func (s *Server) EmbeddingCoverage() (msgTotal, msgIndexed, roomTotal, roomIndexed int) {
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM messages m WHERE ` + liveClause("m")).Scan(&msgTotal)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM message_vectors v JOIN messages m ON m.id = v.message_id WHERE ` + liveClause("m")).Scan(&msgIndexed)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM rooms`).Scan(&roomTotal)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM room_vectors`).Scan(&roomIndexed)
	return
}

// LogEmbeddingStatus logs total vs indexed counts for messages and rooms.
func (s *Server) LogEmbeddingStatus() {
	msgTotal, msgIndexed, roomTotal, roomIndexed := s.EmbeddingCoverage()

	missing := (msgTotal - msgIndexed) + (roomTotal - roomIndexed)
	if missing > 0 {
		s.Logger.Warn("Embedding coverage gap",
			"messages", fmt.Sprintf("%d/%d", msgIndexed, msgTotal),
			"rooms", fmt.Sprintf("%d/%d", roomIndexed, roomTotal),
			"missing", missing)
	} else {
		s.Logger.Info("Embedding status",
			"messages", fmt.Sprintf("%d/%d", msgIndexed, msgTotal),
			"rooms", fmt.Sprintf("%d/%d", roomIndexed, roomTotal))
	}
}

// TriggerEmbedJob starts a backfill (missing vectors only) or a full
// re-embed (clears every vector first — e.g. after switching
// COUNCIL_EMBED_MODEL, where old vectors are the wrong dimension/space and a
// missing-only scan would skip them) in the background. Returns false
// without starting anything if no embedder is configured or a job (this one,
// the startup/10-min ticker, or a concurrent trigger) is already running —
// the guard is shared across all of them, so at most one ever runs at once.
// Non-blocking: intended for on-demand callers (the MCP tool, the UI button)
// that need to report "started" vs "already running" immediately rather than
// wait out a backfill that can take minutes to hours cold.
func (s *Server) TriggerEmbedJob(ctx context.Context, full bool) bool {
	if s.Embedder == nil {
		return false
	}
	if !atomic.CompareAndSwapInt32(&s.EmbedJobRunning, 0, 1) {
		return false
	}
	go func() {
		defer atomic.StoreInt32(&s.EmbedJobRunning, 0)
		if full {
			s.runFullReembed(ctx)
		} else {
			s.runBackfill(ctx)
		}
	}()
	return true
}

// runFullReembed clears every stored vector, then re-embeds everything from
// scratch via runBackfill (now that nothing is indexed, it embeds all of
// it). Caller must hold the EmbedJobRunning guard.
func (s *Server) runFullReembed(ctx context.Context) {
	s.Mu.Lock()
	_, _ = s.DB.Exec(`DELETE FROM message_vectors`)
	_, _ = s.DB.Exec(`DELETE FROM room_vectors`)
	s.Mu.Unlock()
	s.Logger.Info("Cleared all vectors — starting full re-embed")
	s.runBackfill(ctx)
}

// BackfillEmbeddings embeds any messages and rooms that don't have vectors
// yet. No-op when all vectors are present or a job is already running (the
// startup call, the 10-min ticker, and TriggerEmbedJob all share one guard).
// Blocking — used by the startup/ticker loop and the -backfill-embeddings
// CLI flag, both of which want to wait for completion.
func (s *Server) BackfillEmbeddings(ctx context.Context) {
	if s.Embedder == nil {
		return
	}
	if !atomic.CompareAndSwapInt32(&s.EmbedJobRunning, 0, 1) {
		s.Logger.Info("Embedding job already running, skipping")
		return
	}
	defer atomic.StoreInt32(&s.EmbedJobRunning, 0)
	s.runBackfill(ctx)
}

// runBackfill is the actual pending-vector embed loop. Caller must hold the
// EmbedJobRunning guard.
func (s *Server) runBackfill(ctx context.Context) {
	// Backfill messages
	msgCount := 0
	rows, err := s.DB.Query(
		`SELECT m.id, m.content FROM messages m
		 LEFT JOIN message_vectors v ON m.id = v.message_id
		 WHERE v.message_id IS NULL AND ` + liveClause("m"))
	if err != nil {
		s.Logger.Warn("backfill messages query failed", "error", err)
		return
	}

	var pending []struct{ id, content string }
	for rows.Next() {
		var id, content string
		if err := rows.Scan(&id, &content); err != nil {
			// An unreadable row is never embedded and would otherwise vanish from
			// every cycle without a trace (e.g. a message with a NULL id).
			s.Logger.Warn("backfill skipped unreadable message row", "error", err)
			continue
		}
		pending = append(pending, struct{ id, content string }{id, content})
	}
	_ = rows.Close()

	if len(pending) > 0 {
		s.Logger.Info("Embedding backfill starting", "pending_messages", len(pending))
	}

	for _, p := range pending {
		if ctx.Err() != nil {
			s.Logger.Info("Backfill cancelled", "messages_done", msgCount)
			return
		}
		vec, err := s.Embedder.Embed(ctx, p.content)
		if err != nil {
			s.Logger.Warn("backfill embed failed", "id", p.id, "error", err)
			continue
		}
		if err := s.StoreVector("message_vectors", p.id, vec); err != nil {
			s.Logger.Warn("backfill store failed", "id", p.id, "error", err)
			continue
		}
		msgCount++
	}

	// Backfill rooms
	roomCount := 0
	rows, err = s.DB.Query(
		`SELECT r.id, r.description, r.system_prompt FROM rooms r
		 LEFT JOIN room_vectors v ON r.id = v.room_id
		 WHERE v.room_id IS NULL`)
	if err != nil {
		s.Logger.Warn("backfill rooms query failed", "error", err)
		return
	}

	var roomPending []struct{ id, desc, prompt string }
	for rows.Next() {
		var id, desc, prompt string
		if err := rows.Scan(&id, &desc, &prompt); err != nil {
			s.Logger.Warn("backfill skipped unreadable room row", "error", err)
			continue
		}
		roomPending = append(roomPending, struct{ id, desc, prompt string }{id, desc, prompt})
	}
	_ = rows.Close()

	for _, p := range roomPending {
		if ctx.Err() != nil {
			s.Logger.Info("Backfill cancelled", "rooms_done", roomCount)
			return
		}
		vec, err := s.Embedder.Embed(ctx, roomEmbedText(p.id, p.desc, p.prompt))
		if err != nil {
			s.Logger.Warn("backfill room embed failed", "id", p.id, "error", err)
			continue
		}
		if err := s.StoreVector("room_vectors", p.id, vec); err != nil {
			s.Logger.Warn("backfill room store failed", "id", p.id, "error", err)
			continue
		}
		roomCount++
	}

	if msgCount > 0 || roomCount > 0 {
		s.Logger.Info("Embedding backfill complete", "messages", msgCount, "rooms", roomCount)
	}
}
