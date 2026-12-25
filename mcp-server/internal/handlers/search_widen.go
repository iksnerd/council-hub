package handlers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"council-hub/internal/council"
)

// widenBelow is the keyword hit count under which a search also looks further,
// and the most rows that widening adds up to.
const widenBelow = 5

// widenTimeout keeps a cold or hung embedding model from stalling a keyword
// search that already has its answer.
var widenTimeout = 5 * time.Second

// widenSearch returns a labelled section of extra matches for a keyword search
// that found little: by meaning when an embedder is configured, else by any
// word when nothing matched at all. semantic=false or true turns it off (true is
// already a search by meaning). shown holds the ids the caller printed.
func (r *Registry) widenSearch(args SearchMessagesInput, roomIDs string, shown map[string]bool) string {
	if r.Server == nil || args.Semantic != "" || args.WorkItem != "" || args.Query == "" || len(shown) >= widenBelow {
		return ""
	}
	want := widenBelow - len(shown)
	var extra []council.Message
	label := "Also close in meaning (keyword search found few; semantic=false turns this off):"
	if r.Server.Embedder != nil {
		ctx, cancel := context.WithTimeout(context.Background(), widenTimeout)
		defer cancel()
		found, err := r.Server.SearchMessagesSemanticContext(ctx, args.Query, roomIDs, args.Project, args.Author, args.MessageType, args.Tags, args.Since, args.Until, widenBelow)
		if err != nil {
			r.Server.Logger.Warn("semantic widening failed", "error", err)
		}
		extra = unshown(found, shown, want)
	}
	if len(extra) == 0 && len(shown) == 0 && len(strings.Fields(args.Query)) > 1 {
		found, err := r.Server.SearchMessagesAnyWord(args.Query, args.Author, args.MessageType, args.Tags, roomIDs, args.Project, args.Since, args.Until, widenBelow)
		if err != nil {
			r.Server.Logger.Warn("any-word widening failed", "error", err)
		}
		label = "No message has every word. These have some of the words:"
		extra = unshown(found, shown, want)
	}
	if len(extra) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n%s\n\n", label)
	writeSearchRows(&b, args, extra)
	return b.String()
}

func unshown(found []council.Message, shown map[string]bool, max int) []council.Message {
	var out []council.Message
	for _, m := range found {
		if !shown[m.ID] && len(out) < max {
			out = append(out, m)
		}
	}
	return out
}

// writeSearchRows renders search hits: one line each with summary_only, else a
// snippet (the whole body with full_content).
func writeSearchRows(b *strings.Builder, args SearchMessagesInput, messages []council.Message) {
	for _, m := range messages {
		if args.SummaryOnly == "true" {
			excerpt := council.TruncateRunes(council.DisplayContent(m), excerptLimit(args.ExcerptChars), " ", 80)
			// Full ID: this is the designated lookup surface for get_messages.
			fmt.Fprintf(b, "- #%s | %s | %s | %s | %s | %s\n", m.ID, m.Timestamp.Format("2006-01-02 15:04"), m.Author, m.RoomID, m.MessageType, strings.ReplaceAll(excerpt, "\n", " "))
			continue
		}
		snippet := council.DisplayContent(m)
		if args.FullContent != "true" {
			snippet = council.TruncateRunes(snippet, 300, "", 0)
		}
		fmt.Fprintf(b, "- **#%s** [%s] %s in **%s** (%s):\n  %s\n\n", m.ID, m.Timestamp.Format("2006-01-02 15:04:05"), m.Author, m.RoomID, m.MessageType, snippet)
	}
}
