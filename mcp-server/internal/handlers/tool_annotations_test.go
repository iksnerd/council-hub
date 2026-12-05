package handlers

import (
	"context"
	"encoding/json"
	"sort"
	"testing"
)

const (
	catReadOnly    = "readonly"
	catDestructive = "destructive"
	catIdempotent  = "additive-idempotent"
	catAdditive    = "additive"
)

// Adding a tool or changing a hint must be a conscious edit of this map.
var toolAnnotationCategories = map[string]string{
	"list_rooms": catReadOnly, "read_room": catReadOnly, "search_messages": catReadOnly,
	"get_messages": catReadOnly, "room_stats": catReadOnly, "get_links": catReadOnly,
	"list_archives": catReadOnly, "read_archive": catReadOnly, "read_transcript": catReadOnly,
	"read_notebook": catReadOnly, "get_digest": catReadOnly, "query_skills_registry": catReadOnly,
	"load_resources": catReadOnly,

	"delete_room": catDestructive, "delete_messages": catDestructive, "archive_room": catDestructive,
	"edit_notebook": catDestructive, "bulk_status_update": catDestructive, "fork_thread": catDestructive,
	"update_room": catDestructive, "rename_project": catDestructive, "register_skill": catDestructive,

	"signal_status": catIdempotent, "mark_read": catIdempotent, "bulk_visibility": catIdempotent,
	"regenerate_embeddings": catIdempotent, "link_messages": catIdempotent, "create_room": catIdempotent,
	"update_message": catIdempotent,

	"post_to_room": catAdditive, "react_to_message": catAdditive, "pin_message": catAdditive,
	"get_or_create_room": catAdditive, "check_room_health": catAdditive, "get_mentions": catAdditive,
}

func TestToolAnnotationsPresentAndClosedWorld(t *testing.T) {
	cs, _ := setupIntegrationTest(t)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		a := tool.Annotations
		if a == nil {
			t.Errorf("%s has no Annotations", tool.Name)
			continue
		}
		if a.OpenWorldHint == nil || *a.OpenWorldHint {
			t.Errorf("%s must set OpenWorldHint=false (the hub is a closed domain)", tool.Name)
		}
		if !a.ReadOnlyHint && a.DestructiveHint == nil {
			t.Errorf("%s is not read-only but leaves DestructiveHint nil (client default is true)", tool.Name)
		}
	}
}

func TestToolAnnotationsMatchCategoryTable(t *testing.T) {
	cs, _ := setupIntegrationTest(t)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var registered []string
	for _, tool := range list.Tools {
		registered = append(registered, tool.Name)
		cat, ok := toolAnnotationCategories[tool.Name]
		if !ok {
			t.Errorf("tool %s is not in toolAnnotationCategories: classify it as readonly, destructive, additive-idempotent or additive", tool.Name)
			continue
		}
		a := tool.Annotations
		if a == nil || a.DestructiveHint == nil && !a.ReadOnlyHint {
			continue // reported by the presence test
		}
		var got string
		switch {
		case a.ReadOnlyHint:
			got = catReadOnly
		case *a.DestructiveHint:
			got = catDestructive
		case a.IdempotentHint:
			got = catIdempotent
		default:
			got = catAdditive
		}
		if got != cat {
			t.Errorf("%s is annotated %s, table says %s", tool.Name, got, cat)
		}
	}
	sort.Strings(registered)
	for name := range toolAnnotationCategories {
		if i := sort.SearchStrings(registered, name); i == len(registered) || registered[i] != name {
			t.Errorf("toolAnnotationCategories lists %s but no such tool is registered: remove or rename it", name)
		}
	}
}

func TestToolsListJSONCarriesAnnotations(t *testing.T) {
	cs, _ := setupIntegrationTest(t)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]any{
		"read_room":   {"readOnlyHint": true, "openWorldHint": false},
		"delete_room": {"readOnlyHint": false, "destructiveHint": true, "openWorldHint": false},
	}
	for _, tool := range list.Tools {
		fields, ok := want[tool.Name]
		if !ok {
			continue
		}
		raw, err := json.Marshal(tool)
		if err != nil {
			t.Fatal(err)
		}
		var wire struct {
			Annotations map[string]any `json:"annotations"`
		}
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		for k, v := range fields {
			if wire.Annotations[k] != v {
				t.Errorf("%s annotations.%s = %v, want %v (wire: %s)", tool.Name, k, wire.Annotations[k], v, raw)
			}
		}
		delete(want, tool.Name)
	}
	for name := range want {
		t.Errorf("tool %s missing from tools/list", name)
	}
}

// toolListingChars counts the characters an agent pays for in tools/list: each
// tool's description plus every property description. The full JSON listing is
// larger (names, schemas), but this is the part that grows when someone adds
// prose.
func toolListingChars(t *testing.T) (total int, perTool map[string]int) {
	t.Helper()
	cs, _ := setupIntegrationTest(t)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	perTool = map[string]int{}
	for _, tool := range list.Tools {
		n := len(tool.Description)
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal schema for %s: %v", tool.Name, err)
		}
		var sch struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(raw, &sch); err != nil {
			t.Fatalf("unmarshal schema for %s: %v", tool.Name, err)
		}
		for _, p := range sch.Properties {
			n += len(p.Description)
		}
		perTool[tool.Name] = n
		total += n
	}
	return total, perTool
}

// A ceiling on the prose in tools/list. Agents pay for it in every session, so a
// description that grows should be a decision, not drift. Raise the ceiling
// deliberately in the same change that adds the text.
func TestToolListingSizeCeiling(t *testing.T) {
	const ceiling = 33000
	const perToolCeiling = 4500
	total, perTool := toolListingChars(t)
	t.Logf("tools/list prose: %d chars across %d tools", total, len(perTool))
	if total > ceiling {
		t.Errorf("tools/list prose is %d chars, over the %d ceiling: trim a description or raise the ceiling on purpose", total, ceiling)
	}
	for name, n := range perTool {
		if n > perToolCeiling {
			t.Errorf("tool %s has %d chars of description and property text, over %d: split it or trim it", name, n, perToolCeiling)
		}
	}
}
