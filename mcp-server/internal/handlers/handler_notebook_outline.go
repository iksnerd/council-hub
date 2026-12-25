package handlers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"council-hub/internal/council"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// EditNotebookInput represents the parameters for curating a notebook outline.
type EditNotebookInput struct {
	Action     string `json:"action"`
	NotebookID string `json:"notebook_id"`
	Project    string `json:"project"`
	Title      string `json:"title"`
	EntryID    string `json:"entry_id"`
	// EntryIDs (start, check, uncheck) is the batch counterpart to EntryID.
	EntryIDs string `json:"entry_ids"`
	Kind     string `json:"kind"`
	RefID    string `json:"ref_id"`
	// RoomID is an accepted alias for RefID. For kind=room_ref the value *is* a
	// room id, and room_id is what every room-scoped tool calls it — so it is
	// the spelling an agent carries in from the call it just made (#01a0b156).
	RoomID string `json:"room_id"`
	RefIDs string `json:"ref_ids"`
	Prose  string `json:"prose"`
	// ProseAppend (update only) is added to the existing label after one space.
	ProseAppend string `json:"prose_append"`
	// Task-only structured fields (add/update). Pointers so update can tell
	// "not given" from "clear it" (empty string).
	Due   *string `json:"due"`
	Owner *string `json:"owner"`
	Repo  *string `json:"repo"`
	Room  *string `json:"room"`
	// LeaseSeconds (claim, renew) is the lease length; a string like the other
	// numbers, coerced from an integer by the middleware.
	LeaseSeconds string `json:"lease_seconds"`
	AfterEntryID string `json:"after_entry_id"`
	// Confirm guards whole-notebook delete and purge: it must equal the
	// notebook id (or its current entry count).
	Confirm string `json:"confirm"`
}

// completionMarkerRe matches a task label that opens with a "this is finished"
// marker (DONE, done:, COMPLETE, ✅, [x]). Adding such a task does not close
// anything: a new task starts open, and only action=check closes one.
var completionMarkerRe = regexp.MustCompile(`(?i)^\s*(\[x\]|✅|done\b|complete(d)?\b)`)

// foreignArgs rejects arguments that belong to a different action. A silently
// ignored argument is how delete+entry_id wiped a 419-entry notebook (#01a14ee7):
// the caller meant "remove this entry" and got "delete the notebook".
func foreignArgs(args EditNotebookInput) string {
	type field struct{ name, val string }
	whole := []field{{"entry_id", args.EntryID}, {"entry_ids", args.EntryIDs}, {"ref_id", args.RefID}, {"room_id", args.RoomID},
		{"ref_ids", args.RefIDs}, {"prose", args.Prose}, {"kind", args.Kind}, {"after_entry_id", args.AfterEntryID}}
	switch args.Action {
	case "delete", "restore", "purge":
		for _, f := range whole {
			if f.val == "" {
				continue
			}
			if f.name == "entry_id" && args.Action == "delete" {
				return "Error: delete removes the whole notebook; did you mean remove? (action=remove, entry_id=... drops one entry.)"
			}
			return fmt.Sprintf("Error: action=%s takes notebook_id (and confirm), not %s — it acts on the whole notebook.", args.Action, f.name)
		}
	case "create":
		for _, f := range whole {
			if f.val != "" {
				return fmt.Sprintf("Error: action=create takes notebook_id, project and title, not %s.", f.name)
			}
		}
	}
	if args.EntryIDs != "" && args.Action != "start" && args.Action != "check" && args.Action != "uncheck" {
		return fmt.Sprintf("Error: entry_ids applies to action=start, check or uncheck, not %s.", args.Action)
	}
	if args.ProseAppend != "" && args.Action != "update" {
		return fmt.Sprintf("Error: prose_append applies to action=update, not %s.", args.Action)
	}
	if args.LeaseSeconds != "" && args.Action != "claim" && args.Action != "renew" {
		return fmt.Sprintf("Error: lease_seconds applies to action=claim or renew, not %s.", args.Action)
	}
	leaseAction := args.Action == "claim" || args.Action == "renew" || args.Action == "release" || args.Action == "check" || args.Action == "start"
	if !args.taskFields().Empty() && args.Action != "add" && args.Action != "update" && (!leaseAction || !onlyOwner(args.taskFields())) {
		return fmt.Sprintf("Error: due/owner/repo/room apply to action=add (kind=task) or update, not %s.", args.Action)
	}
	if args.Confirm != "" && args.Action != "delete" && args.Action != "purge" {
		return fmt.Sprintf("Error: confirm only applies to action=delete or purge, not %s.", args.Action)
	}
	return ""
}

// onlyOwner reports whether owner is the only task field given.
func onlyOwner(f council.TaskFields) bool {
	return f.Owner != nil && f.Due == nil && f.Repo == nil && f.Room == nil
}

// leaseOwner resolves who acts on a lease: the owner argument, else the
// client's name from initialize. It is a string, not an authenticated identity.
func leaseOwner(req *mcp.CallToolRequest, args EditNotebookInput) string {
	if args.Owner != nil && strings.TrimSpace(*args.Owner) != "" {
		return strings.TrimSpace(*args.Owner)
	}
	return clientIdentity(req)
}

func (a EditNotebookInput) taskFields() council.TaskFields {
	return council.TaskFields{Due: a.Due, Owner: a.Owner, Repo: a.Repo, Room: a.Room}
}

// checkTaskFields rejects a bad due date before anything is written.
func checkTaskFields(f council.TaskFields) string {
	if f.Due != nil {
		d := strings.TrimSpace(*f.Due)
		if d != "" {
			if _, err := time.Parse("2006-01-02", d); err != nil {
				return fmt.Sprintf("Error: invalid due '%s' (must be YYYY-MM-DD).", d)
			}
		}
	}
	return ""
}

// entryCount returns a notebook's current entry count, or -1 if unreadable.
func (r *Registry) entryCount(notebookID string) int {
	if notebookID == "" {
		return -1
	}
	n, err := r.Server.GetNotebook(notebookID)
	if err != nil {
		return -1
	}
	return n.EntryCount
}

// notebookOf resolves the notebook a write targets: the given notebook_id, or
// the owner of entry_id.
func (r *Registry) notebookOf(notebookID, entryID string) string {
	if notebookID != "" {
		return notebookID
	}
	if entryID == "" {
		return ""
	}
	nb, _ := r.Server.EntryNotebookID(entryID)
	return nb
}

// countsNote renders "Entries: before → after." for a write's response.
func countsNote(before, after int) string {
	if before < 0 || after < 0 {
		return ""
	}
	return fmt.Sprintf(" Entries: %d → %d.", before, after)
}

var snapshotNameRe = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// snapshotNotebook writes the notebook as markdown into the archives dir before
// it is deleted, so even a mistaken delete leaves a readable copy on disk.
// Returns the path, or "" with a reason when there is nowhere to write.
func (r *Registry) snapshotNotebook(notebookID string) (string, string) {
	dir := r.Server.NotebookSnapshotDir()
	if dir == "" {
		return "", "no snapshot: in-memory database has no archives directory"
	}
	text, err := r.outlineText(notebookID, 0, council.OutlineFilter{}, taskLabelMax)
	if err != nil {
		return "", "snapshot failed: " + err.Error()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "snapshot failed: " + err.Error()
	}
	name := fmt.Sprintf("%s-%s.md", snapshotNameRe.ReplaceAllString(notebookID, "_"), time.Now().UTC().Format("20060102T150405Z"))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return "", "snapshot failed: " + err.Error()
	}
	return path, ""
}

func (r *Registry) handleEditNotebook(ctx context.Context, req *mcp.CallToolRequest, args EditNotebookInput) (*mcp.CallToolResult, ToolOutput, error) {
	msg := textResult

	if e := foreignArgs(args); e != "" {
		return msg(e)
	}
	if err := r.resolveEntryArgs(&args); err != nil {
		return msg(fmt.Sprintf("Error: %s", err.Error()))
	}

	switch args.Action {
	case "create":
		if args.NotebookID == "" {
			return msg("Error: notebook_id is required.")
		}
		if err := validateSize("title", args.Title, maxMetadataLen); err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		if err := r.Server.CreateNotebook(args.NotebookID, args.Project, args.Title); err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		r.Server.Logger.Info("Notebook created", "notebook_id", args.NotebookID, "project", args.Project)
		return msg(fmt.Sprintf("Notebook '%s' created (0 entries). Add entries with edit_notebook(action=add, notebook_id=%s, ref_id=<message_id>) or prose sections with action=add, prose=<markdown>. Read it with read_notebook(notebook_id=%s).", args.NotebookID, args.NotebookID, args.NotebookID))

	case "delete", "purge":
		if args.NotebookID == "" {
			return msg("Error: notebook_id is required.")
		}
		count := -1
		if args.Action == "delete" {
			count = r.entryCount(args.NotebookID)
			if count < 0 {
				_, err := r.Server.GetNotebook(args.NotebookID)
				return msg(fmt.Sprintf("Error: %s", err.Error()))
			}
		} else if n, err := r.Server.GetNotebookIncludingDeleted(args.NotebookID); err == nil {
			count = n.EntryCount
		}
		if count >= 0 && args.Confirm != args.NotebookID && args.Confirm != strconv.Itoa(count) {
			return msg(fmt.Sprintf("Error: action=%s affects the WHOLE notebook '%s' (%d entries). Pass confirm=%s (the notebook id) or confirm=%d (its entry count) to proceed. To drop a single entry use action=remove, entry_id=...", args.Action, args.NotebookID, count, args.NotebookID, count))
		}
		if args.Action == "purge" {
			removed, err := r.Server.PurgeNotebook(args.NotebookID)
			if err != nil {
				return msg(fmt.Sprintf("Error: %s", err.Error()))
			}
			r.Server.Logger.Warn("Notebook purged", "notebook_id", args.NotebookID, "entries", removed)
			return msg(fmt.Sprintf("Notebook '%s' PURGED: %d entries permanently removed (referenced messages are untouched). This cannot be undone.", args.NotebookID, removed))
		}
		snapPath, snapNote := r.snapshotNotebook(args.NotebookID)
		removed, err := r.Server.DeleteNotebook(args.NotebookID)
		if err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		r.Server.Logger.Info("Notebook soft-deleted", "notebook_id", args.NotebookID, "entries", removed)
		out := fmt.Sprintf("Notebook '%s' deleted: %d entries removed from view (referenced messages are untouched). Soft delete — entries are kept; undo with edit_notebook(action=restore, notebook_id=%s), or hard-delete with action=purge.", args.NotebookID, removed, args.NotebookID)
		if snapPath != "" {
			out += " Markdown snapshot: " + snapPath
		} else if snapNote != "" {
			out += " (" + snapNote + ")"
		}
		return msg(out)

	case "restore":
		if args.NotebookID == "" {
			return msg("Error: notebook_id is required.")
		}
		count, err := r.Server.RestoreNotebook(args.NotebookID)
		if err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		return msg(fmt.Sprintf("Notebook '%s' restored with %d entries.", args.NotebookID, count))

	case "add":
		if args.NotebookID == "" && args.Kind == "task" {
			args.NotebookID = "current-work"
		}
		if args.NotebookID == "" {
			return msg("Error: notebook_id is required.")
		}
		if err := r.Server.EnsureCurrentWorkNotebook(args.NotebookID); err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		if err := validateSize("prose", args.Prose, maxContentLen); err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		refID, aerr := resolveAlias(args.RefID, "ref_id", args.RoomID, "room_id")
		if aerr != nil {
			return msg("Error: " + aerr.Error())
		}
		args.RefID = refID

		if args.RefID != "" && args.RefIDs != "" {
			return msg("Error: pass ref_id or ref_ids, not both.")
		}
		// Say which parameter is missing rather than looking up "" and blaming
		// the room: "room '' not found" reads as "that room does not exist",
		// which is the one thing that was never true.
		if (args.Kind == "room_ref" || args.Kind == "ref" || args.Kind == "query_ref") &&
			args.RefID == "" && args.RefIDs == "" {
			return msg(fmt.Sprintf("Error: kind=%s needs the target in ref_id (alias: room_id), or several in ref_ids. None was supplied.", args.Kind))
		}
		if e := checkTaskFields(args.taskFields()); e != "" {
			return msg(e)
		}
		kind := args.Kind
		if kind == "" {
			// Infer: a ref means a ref, prose means a prose section.
			if args.RefID != "" || args.RefIDs != "" {
				kind = "ref"
			} else {
				kind = "prose"
			}
		}

		// Batch add: one call per target was four round trips to put four
		// room_refs in a notebook. Mirrors update_room's room_ids convention.
		before := r.entryCount(args.NotebookID)
		if !args.taskFields().Empty() && (kind != "task" || args.RefIDs != "") {
			return msg("Error: due/owner/repo/room apply to a single kind=task add.")
		}
		if args.RefIDs != "" {
			if args.Prose != "" {
				return msg("Error: ref_ids adds transcluding entries; prose belongs to a single add.")
			}
			refs := splitIDList(args.RefIDs)
			if len(refs) == 0 {
				return msg("Error: ref_ids contained no usable IDs.")
			}

			var added, skipped, failed []string
			// Each insert anchors after the previous one, so the batch lands in
			// the order given — anchoring them all to the same entry would
			// reverse it.
			anchor := args.AfterEntryID
			for _, ref := range refs {
				if kind == "ref" {
					if err := r.resolveInto(&ref); err != nil {
						failed = append(failed, fmt.Sprintf("%s (%s)", ref, err.Error()))
						continue
					}
				}
				entryID, err := r.Server.AddOutlineEntry(args.NotebookID, kind, ref, "", anchor)
				if err != nil {
					var dup *council.ErrAlreadyReferenced
					if errors.As(err, &dup) {
						skipped = append(skipped, fmt.Sprintf("%s (already entry %s)", ref, dup.EntryID))
						continue
					}
					failed = append(failed, fmt.Sprintf("%s (%s)", ref, err.Error()))
					continue
				}
				added = append(added, entryID)
				anchor = entryID
			}

			var b strings.Builder
			fmt.Fprintf(&b, "Batch add to notebook '%s' (kind: %s): %d added", args.NotebookID, kind, len(added))
			if len(skipped) > 0 {
				fmt.Fprintf(&b, ", %d already referenced", len(skipped))
			}
			if len(failed) > 0 {
				fmt.Fprintf(&b, ", %d failed", len(failed))
			}
			b.WriteString(".")
			b.WriteString(countsNote(before, r.entryCount(args.NotebookID)))
			if len(added) > 0 {
				fmt.Fprintf(&b, "\n**Added:** %s", strings.Join(added, ", "))
			}
			if len(skipped) > 0 {
				fmt.Fprintf(&b, "\n**Skipped:** %s", strings.Join(skipped, ", "))
			}
			if len(failed) > 0 {
				fmt.Fprintf(&b, "\n**Failed:** %s", strings.Join(failed, ", "))
			}
			return msg(b.String())
		}

		// Only kind="ref" points at a message ID (room_ref/query_ref point at a
		// room, task has no ref_id) — resolve a possibly-truncated prefix.
		if kind == "ref" {
			if err := r.resolveInto(&args.RefID); err != nil {
				return msg(fmt.Sprintf("Error: %s", err.Error()))
			}
		}
		entryID, err := r.Server.AddOutlineEntry(args.NotebookID, kind, args.RefID, args.Prose, args.AfterEntryID)
		if err != nil {
			var dup *council.ErrAlreadyReferenced
			if errors.As(err, &dup) {
				return msg(fmt.Sprintf("Already referenced (no-op) — %s '%s' is entry %s in notebook '%s'. Not re-added.", dup.Kind, dup.RefID, dup.EntryID, args.NotebookID))
			}
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		if kind == "task" && !args.taskFields().Empty() {
			if err := r.Server.SetTaskFields(entryID, args.taskFields()); err != nil {
				return msg(fmt.Sprintf("Entry %s added, but its fields were not saved: %s", entryID, err.Error()))
			}
		}
		out := fmt.Sprintf("Entry %s added to notebook '%s' (kind: %s).%s", entryID, args.NotebookID, kind, countsNote(before, r.entryCount(args.NotebookID)))
		if kind == "task" {
			if completionMarkerRe.MatchString(args.Prose) {
				out += " Note: add does not close anything — a new task starts open even though its label reads as finished."
			}
			out += fmt.Sprintf(" Close later with action=check, entry_id=%s.", entryID)
		}
		return msg(out)

	case "update":
		if args.EntryID == "" {
			return msg("Error: entry_id is required.")
		}
		if args.Prose != "" && args.ProseAppend != "" {
			return msg("Error: pass prose (replace) or prose_append (add to the end), not both.")
		}
		if err := validateSize("prose", args.Prose, maxContentLen); err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		if err := validateSize("prose_append", args.ProseAppend, maxContentLen); err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		n := r.entryCount(r.notebookOf(args.NotebookID, args.EntryID))
		tf := args.taskFields()
		if e := checkTaskFields(tf); e != "" {
			return msg(e)
		}
		if args.ProseAppend != "" {
			if err := r.Server.AppendToOutlineEntry(args.EntryID, args.ProseAppend); err != nil {
				return msg(fmt.Sprintf("Error: %s", err.Error()))
			}
		} else if args.Prose == "" && !tf.Empty() {
			// Fields-only update: leave the label alone.
		} else if err := r.Server.UpdateOutlineEntry(args.EntryID, args.Prose); err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		if !tf.Empty() {
			if err := r.Server.SetTaskFields(args.EntryID, tf); err != nil {
				return msg(fmt.Sprintf("Error: %s", err.Error()))
			}
		}
		return msg(fmt.Sprintf("Entry %s updated.%s", args.EntryID, countsNote(n, n)))

	case "start", "check", "uncheck":
		if args.EntryID != "" && args.EntryIDs != "" {
			return msg("Error: pass entry_id or entry_ids, not both.")
		}
		status := map[string]string{"start": "doing", "check": "done", "uncheck": "open"}[args.Action]
		label := map[string]string{"doing": "in progress 🔄", "done": "done ☑", "open": "open ☐"}[status]
		actor := leaseOwner(req, args)
		if args.EntryIDs != "" {
			return msg(r.setTaskStatusBatch(args.EntryIDs, status, label, actor))
		}
		if args.EntryID == "" {
			return msg("Error: entry_id is required.")
		}
		n := r.entryCount(r.notebookOf(args.NotebookID, args.EntryID))
		if err := r.setTaskStatus(args.EntryID, status, actor); err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		return msg(fmt.Sprintf("Task %s marked %s.%s", args.EntryID, label, countsNote(n, n)))

	case "claim", "renew", "release":
		return r.handleLease(req, args, msg)

	case "remove":
		if args.EntryID == "" {
			return msg("Error: entry_id is required.")
		}
		nb := r.notebookOf(args.NotebookID, args.EntryID)
		before := r.entryCount(nb)
		if err := r.Server.RemoveOutlineEntry(args.EntryID); err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		return msg(fmt.Sprintf("Entry %s removed.%s", args.EntryID, countsNote(before, r.entryCount(nb))))

	case "move":
		if args.EntryID == "" {
			return msg("Error: entry_id is required.")
		}
		n := r.entryCount(r.notebookOf(args.NotebookID, args.EntryID))
		if err := r.Server.MoveOutlineEntry(args.EntryID, args.AfterEntryID); err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		if args.AfterEntryID == "" {
			return msg(fmt.Sprintf("Entry %s moved to the top.%s", args.EntryID, countsNote(n, n)))
		}
		return msg(fmt.Sprintf("Entry %s moved after %s.%s", args.EntryID, args.AfterEntryID, countsNote(n, n)))

	default:
		return msg(fmt.Sprintf("Error: unknown action '%s'. Valid actions: create, add, update, start, check, uncheck, claim, renew, release, remove, move, delete, restore, purge.", args.Action))
	}
}

// setTaskStatus moves one task and, when it finishes a leased task, notes the
// room the task belongs to.
func (r *Registry) setTaskStatus(entryID, status, actor string) error {
	before, _ := r.Server.TaskLeaseInfo(entryID)
	if err := r.Server.SetTaskStatusAs(entryID, status, actor); err != nil {
		return err
	}
	if status == "done" && !before.LeaseUntil.IsZero() {
		r.leaseNote(before, actor, fmt.Sprintf("finished task %s: %s", entryID, clipLabel(strings.TrimSpace(before.Label))))
	}
	return nil
}

// setTaskStatusBatch moves each listed task independently, so one unknown ID or
// a lease held by someone else refuses only that entry. It reports one line per
// ID and a count.
func (r *Registry) setTaskStatusBatch(entryIDs, status, label, actor string) string {
	ids := splitIDList(entryIDs)
	if len(ids) == 0 {
		return "Error: entry_ids contained no usable IDs."
	}
	var lines []string
	moved := 0
	for _, id := range ids {
		full, err := r.Server.ResolveEntryID(id)
		if err == nil {
			err = r.setTaskStatus(full, status, actor)
		}
		if err != nil {
			lines = append(lines, fmt.Sprintf("- %s: Error: %s", id, err.Error()))
			continue
		}
		moved++
		lines = append(lines, fmt.Sprintf("- %s: ok", full))
	}
	return fmt.Sprintf("%s\n%d of %d tasks marked %s.", strings.Join(lines, "\n"), moved, len(ids), label)
}

// entryAnchors lists, per action, which inputs address a notebook entry and so
// accept a unique ID prefix. An empty value is never resolved: add with no anchor
// appends, move with none goes to the top.
var entryAnchors = map[string][]string{
	"update":  {"entry_id"},
	"start":   {"entry_id"},
	"check":   {"entry_id"},
	"uncheck": {"entry_id"},
	"claim":   {"entry_id"},
	"renew":   {"entry_id"},
	"release": {"entry_id"},
	"remove":  {"entry_id"},
	"move":    {"entry_id", "after_entry_id"},
	"add":     {"after_entry_id"},
}

// resolveEntryArgs expands every entry-address input of the action to the full
// ID, in one place, so a new action or field cannot miss it. A failure names the
// field it came from.
func (r *Registry) resolveEntryArgs(args *EditNotebookInput) error {
	for _, field := range entryAnchors[args.Action] {
		id := &args.EntryID
		if field == "after_entry_id" {
			id = &args.AfterEntryID
		}
		if *id == "" {
			continue
		}
		full, err := r.Server.ResolveEntryID(*id)
		if err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		*id = full
	}
	return nil
}

// notebookOutlineMaxChars caps a read_notebook outline result. Past it the
// output is cut at an entry boundary and a notice says how to narrow the read.
var notebookOutlineMaxChars = 60000

// capOutline cuts text at the last complete entry (every entry ends with a
// "*(entry ID)*" line) when it exceeds the cap; under the cap it is unchanged.
// omittedChars is zero exactly when nothing was cut.
// inUse names the narrowing arguments the call already passed, so the notice
// does not suggest them again.
func capOutline(text string, inUse ...string) (capped string, omittedChars int) {
	if utf8.RuneCountInString(text) <= notebookOutlineMaxChars {
		return text, 0
	}
	// Cut on a rune boundary: the cap counts characters, not bytes.
	cut := text
	n := 0
	for i := range text {
		if n == notebookOutlineMaxChars {
			cut = text[:i]
			break
		}
		n++
	}
	if i := strings.LastIndex(cut, ")*\n"); i >= 0 {
		cut = cut[:i+3]
	}
	omittedChars = utf8.RuneCountInString(text) - utf8.RuneCountInString(cut)
	var retry []string
	for _, arg := range []string{"level=1", "status=open"} {
		if name, _, _ := strings.Cut(arg, "="); !slices.Contains(inUse, name) {
			retry = append(retry, arg)
		}
	}
	hint := "Narrow with search, project, owner or limit."
	if len(retry) > 0 {
		hint = "Retry with " + strings.Join(retry, " and ") + ", or narrow with search, project, owner or limit."
	}
	return fmt.Sprintf("%s\n[truncated: output passed %d characters; %d characters omitted. %s]\n",
		cut, notebookOutlineMaxChars, omittedChars, hint), omittedChars
}

// renderOutline serves read_notebook(notebook_id=...): the curated outline
// with ref entries transcluded live from the ledger. Entry IDs are shown so
// agents can address them in edit_notebook calls.
//
// level is an NLS-style structural ViewSpec (the counterpart to the transcript
// line-one truncate): level 0 renders everything; level N collapses each prose
// entry to its heading skeleton down to depth N (a table of contents) and clips
// transcluded message bodies to their first line. The self-sorting task and
// room_ref groups are structural leaves and always render.
// statusWanted reports whether a work item in the given state should render
// under the requested status filter. An empty filter keeps everything, which
// is the pre-existing behaviour.
func statusWanted(filter, state string) bool {
	return filter == "" || filter == state
}

// describeOutlineFilter lists the filters a call applied, as name=value pairs,
// so an empty result names what the caller set rather than a fixed list.
func describeOutlineFilter(f council.OutlineFilter) string {
	var parts []string
	add := func(name, v string) {
		if v != "" {
			parts = append(parts, name+"="+v)
		}
	}
	add("status", f.Status)
	add("project", f.Project)
	add("entry_id", f.EntryID)
	add("owner", f.Owner)
	add("search", f.Search)
	if f.Overdue {
		parts = append(parts, "overdue=true")
	}
	if f.Limit > 0 {
		parts = append(parts, fmt.Sprintf("limit=%d", f.Limit))
	}
	return strings.Join(parts, ", ")
}

func (r *Registry) renderOutline(notebookID string, level int, f council.OutlineFilter) (*mcp.CallToolResult, ToolOutput, error) {
	if err := r.Server.EnsureCurrentWorkNotebook(notebookID); err != nil {
		return textResult(fmt.Sprintf("Error: %s", err.Error()))
	}
	text, err := r.outlineText(notebookID, level, f, taskLabelMax)
	// A clipped read that still does not fit gets shorter task labels before
	// anything is cut.
	if err == nil && level > 0 && utf8.RuneCountInString(text) > notebookOutlineMaxChars {
		text, err = r.outlineText(notebookID, level, f, tightTaskLabelMax)
	}
	if err != nil {
		return textResult(fmt.Sprintf("Error: %s", err.Error()))
	}
	var inUse []string
	if level > 0 {
		inUse = append(inUse, "level")
	}
	if f.Status != "" {
		inUse = append(inUse, "status")
	}
	capped, omittedChars := capOutline(text, inUse...)
	result, output, err := textResult(capped)
	if omittedChars > 0 {
		result.Meta = mcp.Meta{"truncated": true, "omitted_chars": omittedChars, "cap": notebookOutlineMaxChars}
	}
	return result, output, err
}

// outlineText renders a notebook outline as markdown (also used for the
// pre-delete snapshot). f narrows the work items shown; see council.OutlineFilter.
func (r *Registry) outlineText(notebookID string, level int, f council.OutlineFilter, labelMax int) (string, error) {
	status := f.Status
	notebook, entries, err := r.Server.GetOutlineFiltered(notebookID, f)
	if err != nil {
		return "", err
	}
	filtered := f.Status != "" || f.Project != "" || f.EntryID != "" || f.Limit > 0 || f.Owner != "" || f.Overdue || f.Search != ""

	now := r.Server.Now().UTC()
	today := f.Today
	if today == "" {
		today = now.Format("2006-01-02")
	}
	outlineIDs := newRoomIDCache(r.Server)
	var b strings.Builder
	title := notebook.Title
	if title == "" {
		title = notebook.ID
	}
	fmt.Fprintf(&b, "# 📓 %s\n", title)
	scope := notebook.Project
	if scope == "" {
		scope = "global (cross-project)"
	}
	fmt.Fprintf(&b, "**Notebook:** %s | **Project:** %s | **Entries:** %d", notebook.ID, scope, notebook.EntryCount)
	if filtered {
		fmt.Fprintf(&b, " | **Showing:** %d", len(entries))
	}
	b.WriteString("\n---\n")

	if len(entries) == 0 {
		if filtered && notebook.EntryCount > 0 {
			fmt.Fprintf(&b, "\nNo entries match the filter (%s). Drop a filter to see the rest.\n", describeOutlineFilter(f))
			return b.String(), nil
		}
		fmt.Fprintf(&b, "\nEmpty notebook. Add entries with edit_notebook(action=add, notebook_id=%s, ref_id=<message_id> or prose=<markdown>).\n", notebook.ID)
		return b.String(), nil
	}

	// Self-sorting entries are pulled out and regrouped so the notebook stays true
	// without hand-editing: tasks by their own done state (☐ Open / ☑ Done), and
	// room_refs by their transcluded live status (🔄 In flight / ✅ Done — the truth
	// lives in the rooms). prose and message refs keep their authored positions and
	// render inline (the document spine); the work-list groups follow.
	var doingTasks, openTasks, doneTasks, inFlight, doneRooms []council.OutlineEntry
	for _, e := range entries {
		switch {
		case e.Kind == "task":
			switch e.Status {
			case "done":
				doneTasks = append(doneTasks, e)
			case "doing":
				doingTasks = append(doingTasks, e)
			default:
				openTasks = append(openTasks, e)
			}
		case e.Kind == "room_ref":
			if roomRefDone(e) {
				doneRooms = append(doneRooms, e)
			} else {
				inFlight = append(inFlight, e)
			}
		case e.Kind == "query_ref":
			// A live query transclusion: "latest <type> in <room>", resolved now —
			// structural addressing, not a frozen message ID. Renders inline.
			roomID, msgType := e.RefID, ""
			if i := strings.LastIndex(e.RefID, ":"); i > 0 {
				roomID, msgType = e.RefID[:i], e.RefID[i+1:]
			}
			if !e.RefFound {
				fmt.Fprintf(&b, "\n> **↪ latest %s in %s** — *none yet* *(entry %s)*\n", msgType, roomID, e.ID)
			} else {
				ts := e.RefTime.Format("2006-01-02 15:04")
				content := council.ResolveRefs(e.RefContent, e.RefRepo, e.RefWorkItems)
				if level > 0 {
					content = firstNonEmptyLine(content)
				}
				fmt.Fprintf(&b, "\n> **↪ latest %s in %s** — [%s] %s:\n> %s\n*(entry %s)*\n",
					msgType, roomID, ts, e.RefAuthor, strings.ReplaceAll(content, "\n", "\n> "), e.ID)
			}
		case e.Kind == "prose":
			prose := e.Prose
			if level > 0 {
				prose = clipProseToLevel(prose, level)
			}
			fmt.Fprintf(&b, "\n%s\n*(entry %s)*\n", prose, e.ID)
		case !e.RefFound:
			fmt.Fprintf(&b, "\n⚠ **referenced %s '%.12s' not found** — deleted, or it lives on another cluster node. *(entry %s)*\n", refNoun(e.Kind), e.RefID, e.ID)
		default:
			ts := e.RefTime.Format("2006-01-02 15:04")
			pin := ""
			if e.RefPinned {
				pin = " 📌"
			}
			content := council.ResolveRefs(e.RefContent, e.RefRepo, e.RefWorkItems)
			if level > 0 {
				content = firstNonEmptyLine(content)
			}
			fmt.Fprintf(&b, "\n> **[#%s %s] [%s] %s (%s)%s:**\n> %s\n*(entry %s)*\n",
				outlineIDs.Of(e.RefRoomID, e.RefID), ts, e.RefRoomID, e.RefAuthor, e.RefType, pin,
				strings.ReplaceAll(content, "\n", "\n> "), e.ID)
		}
	}

	if len(inFlight) > 0 && statusWanted(status, "open") {
		fmt.Fprintf(&b, "\n## 🔄 In flight (%d)\n", len(inFlight))
		// A shortened outline names the paused rooms on one line.
		var paused []string
		for _, e := range inFlight {
			if labelMax < taskLabelMax && e.RefFound && e.RefStatus == "paused" {
				paused = append(paused, e.RefID)
				continue
			}
			renderRoomRef(&b, e, level)
		}
		if len(paused) > 0 {
			fmt.Fprintf(&b, "\nPaused (%d): %s\n*read_notebook search=<room id> gives one in full.*\n", len(paused), strings.Join(paused, ", "))
		}
	}
	if labelMax < taskLabelMax && len(doingTasks)+len(openTasks)+len(doneTasks) > 0 {
		b.WriteString("\n*Task labels shortened to fit; read_notebook entry_id=<entry> gives one in full.*\n")
	}
	if len(doingTasks) > 0 && statusWanted(status, "doing") {
		fmt.Fprintf(&b, "\n## 🔄 In progress (%d)\n", len(doingTasks))
		for _, e := range doingTasks {
			renderTask(&b, e, level, labelMax, today, now)
		}
	}
	if len(openTasks) > 0 && statusWanted(status, "open") {
		fmt.Fprintf(&b, "\n## ☐ Open (%d)\n", len(openTasks))
		for _, e := range openTasks {
			renderTask(&b, e, level, labelMax, today, now)
		}
	}
	if len(doneTasks) > 0 && statusWanted(status, "done") {
		fmt.Fprintf(&b, "\n## ☑ Done (%d)\n", len(doneTasks))
		for _, e := range doneTasks {
			renderTask(&b, e, level, labelMax, today, now)
		}
	}
	if len(doneRooms) > 0 && statusWanted(status, "done") {
		fmt.Fprintf(&b, "\n## ✅ Done (%d)\n", len(doneRooms))
		for _, e := range doneRooms {
			renderRoomRef(&b, e, level)
		}
	}

	return b.String(), nil
}

// roomRefDone reports whether a transcluded room_ref counts as finished work.
// A resolved/archived room is Done; everything else (active, paused, or a
// dangling ref that needs attention) is still In flight.
func roomRefDone(e council.OutlineEntry) bool {
	return e.RefFound && (e.RefStatus == "resolved" || e.RefStatus == "archived")
}

// renderRoomRef writes one work-list item: the room's live status, topic, and
// latest decision/action. A dangling room_ref renders as a warning in place.
func renderRoomRef(b *strings.Builder, e council.OutlineEntry, level int) {
	if !e.RefFound {
		fmt.Fprintf(b, "\n⚠ **referenced room '%.12s' not found** — deleted, or it lives on another cluster node. *(entry %s)*\n", e.RefID, e.ID)
		return
	}
	topic := e.RefTopic
	if level > 0 {
		topic = clipLabel(topic)
	}
	fmt.Fprintf(b, "\n**[%s] %s** — %s\n", e.RefStatus, e.RefID, topic)
	// At any level above 0 the room's status, id and topic are the structure;
	// the latest-message excerpt is the body, so it collapses away like a
	// transcluded message body does.
	if e.RefContent != "" && level == 0 {
		ts := e.RefTime.Format("2006-01-02 15:04")
		excerpt := strings.ReplaceAll(e.RefContent, "\n", " ")
		excerpt = council.TruncateRunes(excerpt, 240, "", 0)
		fmt.Fprintf(b, "  latest %s [%s %s]: %s\n", e.RefType, ts, e.RefAuthor, council.ResolveRefs(excerpt, e.RefRepo, e.RefWorkItems))
	}
	fmt.Fprintf(b, "*(entry %s)*\n", e.ID)
}

// renderTask writes one checklist item — a markdown checkbox carrying the task
// label and its addressable entry ID (so it can be started, checked, or edited).
// The box reflects status: [ ] open, [~] doing, [x] done.
func renderTask(b *strings.Builder, e council.OutlineEntry, level, labelMax int, today string, now time.Time) {
	box := "[ ]"
	switch e.Status {
	case "done":
		box = "[x]"
	case "doing":
		box = "[~]"
	}
	label := strings.ReplaceAll(strings.TrimSpace(e.Prose), "\n", " ")
	if level > 0 {
		if clipped, ok := clipTaskLabel(label, labelMax); ok {
			label = clipped
			// Shortened outlines say this once, above the tasks.
			if labelMax == taskLabelMax {
				label += fmt.Sprintf(" (clipped; read_notebook entry_id=%s for the full text)", e.ID)
			}
		}
	}
	fmt.Fprintf(b, "- %s %s%s *(entry %s)*\n", box, label, taskMeta(e, today, now), e.ID)
}

// taskMeta renders a task's structured fields as a trailing bracket, with an
// OVERDUE marker for open/doing tasks past due. Empty when nothing is set.
func taskMeta(e council.OutlineEntry, today string, now time.Time) string {
	var parts []string
	if e.Due != "" {
		d := "due " + e.Due
		if council.TaskOverdue(e.Status, e.Due, today) {
			d += " OVERDUE"
		}
		parts = append(parts, d)
	}
	if e.Owner != "" {
		parts = append(parts, "owner "+e.Owner)
	}
	if e.LeaseUntil != "" {
		if council.TaskLeaseStale(e.Status, e.LeaseUntil, now) {
			parts = append(parts, "STALE lease expired "+e.LeaseUntil+", former owner "+e.Owner)
		} else if e.Status == "doing" {
			parts = append(parts, "lease until "+e.LeaseUntil)
		}
	}
	if e.Repo != "" {
		parts = append(parts, "repo "+e.Repo)
	}
	if e.Room != "" {
		parts = append(parts, "room "+e.Room)
	}
	if len(parts) == 0 {
		return ""
	}
	return " [" + strings.Join(parts, " \u00b7 ") + "]"
}

// clipLabel shortens a work-item label to its first sentence, or to
// clipLabelMax characters, whichever comes first. A task label is nominally a
// one-liner, but in practice they accumulate into incident write-ups of a
// thousand characters or more — which is why `level` used to save almost
// nothing on a task-heavy notebook: it clipped prose and transclusions while
// tasks and room_refs, the actual bulk, always rendered in full.
func clipLabel(s string) string {
	if i := strings.Index(s, ". "); i > 0 && i+1 < clipLabelMax {
		return s[:i+1] + " …"
	}
	if clipped, ok := clipAtWord(s, clipLabelMax); ok {
		return clipped
	}
	return s
}

const clipLabelMax = 140

// clipTaskLabel clips a task label at a word boundary near max bytes.
// Unlike clipLabel it does not stop at the first sentence: a task is one line
// of state ("SHIPPED ... REMAINS ..."), and the part that matters is often
// after the first full stop. ok reports whether the label was clipped.
func clipTaskLabel(s string, max int) (string, bool) {
	return clipAtWord(s, max)
}

// taskLabelMax is the clipped task label length; tightTaskLabelMax replaces it
// when a clipped outline would still pass notebookOutlineMaxChars.
const (
	taskLabelMax      = 400
	tightTaskLabelMax = 150
)

// clipAtWord cuts s to at most max bytes, at the last space in the back half
// when there is one, and appends an ellipsis. ok is false when s already fits.
func clipAtWord(s string, max int) (string, bool) {
	if len(s) <= max {
		return s, false
	}
	cut := max
	if j := strings.LastIndex(s[:max], " "); j > max/2 {
		cut = j
	}
	// Never cut inside a multi-byte rune.
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], " ,;:") + " …", true
}

func refNoun(kind string) string {
	if kind == "room_ref" {
		return "room"
	}
	return "message"
}

// clipProseToLevel projects a prose entry to its heading skeleton: only
// markdown headings (#, ##, …) of depth <= level survive; body text and deeper
// headings collapse, marked with an ellipsis. A prose block with no heading
// within the level shows its first line as a stub. The structural ViewSpec
// counterpart to the transcript line-one truncate — a table of contents over a
// curated notebook.
func clipProseToLevel(prose string, level int) string {
	var kept []string
	clipped := false
	for _, line := range strings.Split(prose, "\n") {
		trimmed := strings.TrimSpace(line)
		if d := headingDepth(trimmed); d > 0 && d <= level {
			kept = append(kept, trimmed)
			continue
		}
		if trimmed != "" {
			clipped = true
		}
	}
	if len(kept) == 0 {
		if first := firstNonEmptyLine(prose); first != "" {
			return first + " …"
		}
		return ""
	}
	out := strings.Join(kept, "\n")
	if clipped {
		out += "\n…"
	}
	return out
}

// headingDepth returns the markdown heading depth of a line (1 for "# ", 2 for
// "## ", …), or 0 if the line is not a heading. A hash run must be followed by
// a space to count, so "#tag" is not a heading.
func headingDepth(line string) int {
	n := 0
	for n < len(line) && line[n] == '#' {
		n++
	}
	if n > 0 && n < len(line) && line[n] == ' ' {
		return n
	}
	return 0
}

// firstNonEmptyLine returns the first non-blank line of s, trimmed.
func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

// appendNotebookList writes a footer listing a project's curated notebooks
// under the compiled timeline, so the outline layer is discoverable from the
// timeline view.
func (r *Registry) appendNotebookList(b *strings.Builder, project string) {
	notebooks, err := r.Server.ListNotebooks(project)
	if err != nil || len(notebooks) == 0 {
		return
	}
	b.WriteString("\n---\n**Curated notebooks** (read with read_notebook(notebook_id=...)):\n")
	for _, n := range notebooks {
		title := n.Title
		if title == "" {
			title = "(untitled)"
		}
		scope := ""
		if n.Project == "" {
			scope = " [global]"
		}
		fmt.Fprintf(b, "- **%s**%s — %s (%d entries)\n", n.ID, scope, title, n.EntryCount)
	}
}

// openTasksNote lists open and doing notebook tasks that cite roomID (in their
// room field or label) and says how to close or move them. It never closes
// anything. Empty when no task cites the room.
func (r *Registry) openTasksNote(roomID string) string {
	tasks, err := r.Server.OpenTasksForRoom(roomID)
	if err != nil || len(tasks) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n\n**%d open notebook task(s) cite this room:**", len(tasks))
	for i, t := range tasks {
		if i == 5 {
			fmt.Fprintf(&b, "\n- … and %d more", len(tasks)-5)
			break
		}
		fmt.Fprintf(&b, "\n- [%s] %s (notebook %s, entry %s)", t.Status, clipLabel(strings.ReplaceAll(strings.TrimSpace(t.Prose), "\n", " ")), t.RefID, t.ID)
	}
	b.WriteString("\nNothing was closed. Close with edit_notebook(action=check, entry_id=...), or move to another room with action=update, entry_id=..., room=<room_id>.")
	return b.String()
}

// handleLease runs claim, renew and release. Claim and release write one note to
// the task's room when it has one; none without a room.
func (r *Registry) handleLease(req *mcp.CallToolRequest, args EditNotebookInput, msg func(string) (*mcp.CallToolResult, ToolOutput, error)) (*mcp.CallToolResult, ToolOutput, error) {
	if args.EntryID == "" {
		return msg("Error: entry_id is required.")
	}
	owner := leaseOwner(req, args)
	if err := validateSize("owner", owner, maxAuthorLen); err != nil {
		return msg(fmt.Sprintf("Error: %s", err.Error()))
	}
	lease := council.DefaultLease
	if args.LeaseSeconds != "" {
		n, err := strconv.Atoi(strings.TrimSpace(args.LeaseSeconds))
		if err != nil {
			return msg(fmt.Sprintf("Error: lease_seconds must be an integer, got '%s'.", args.LeaseSeconds))
		}
		lease = time.Duration(n) * time.Second
	}
	switch args.Action {
	case "claim":
		l, err := r.Server.ClaimTask(args.EntryID, owner, lease)
		if err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		until := l.LeaseUntil.UTC().Format(time.RFC3339)
		r.leaseNote(l, owner, fmt.Sprintf("claimed task %s until %s: %s", args.EntryID, until, clipLabel(strings.TrimSpace(l.Label))))
		return msg(fmt.Sprintf("Task %s claimed by %s until %s (%d s). Renew with action=renew before then; release or check it when done.", args.EntryID, owner, until, int(lease.Seconds())))
	case "renew":
		l, err := r.Server.RenewTask(args.EntryID, owner, lease)
		if err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		return msg(fmt.Sprintf("Task %s lease renewed for %s until %s.", args.EntryID, owner, l.LeaseUntil.UTC().Format(time.RFC3339)))
	default:
		l, err := r.Server.ReleaseTask(args.EntryID, owner)
		if err != nil {
			return msg(fmt.Sprintf("Error: %s", err.Error()))
		}
		r.leaseNote(l, owner, fmt.Sprintf("released task %s: %s", args.EntryID, clipLabel(strings.TrimSpace(l.Label))))
		return msg(fmt.Sprintf("Task %s released by %s; it is open again.", args.EntryID, owner))
	}
}

// leaseNote posts a note authored by who to the task's room. It does nothing
// when the task has no room, and a failed post never fails the lease change.
func (r *Registry) leaseNote(l council.TaskLease, who, text string) {
	if l.Room == "" || who == "" {
		return
	}
	if _, err := r.Server.PostMessage(l.Room, who, text, "note", ""); err != nil {
		r.Server.Logger.Warn("task lease note not posted", "room", l.Room, "error", err)
	}
}
