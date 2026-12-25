package handlers

import (
	"council-hub/internal/council"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// StringBool accepts the historical string form ("true") and JSON booleans.
// MCP tool schemas still advertise strings for compatibility, but some clients
// naturally send true/false for boolean-looking flags; treating those as false
// made cluster_wide reads look empty instead of visibly mis-typed.
type StringBool string

func (b *StringBool) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*b = StringBool(s)
		return nil
	}
	var v bool
	if err := json.Unmarshal(data, &v); err == nil {
		if v {
			*b = "true"
		} else {
			*b = "false"
		}
		return nil
	}
	return fmt.Errorf("expected string or boolean")
}

// textResult wraps a plain-text response in the standard MCP tool-result tuple
// that every handler returns. Handlers alias it as `msg := textResult` so the
// terse `msg("...")` call sites stay unchanged.
//
// A text that opens with "Error" is flagged isError: drenskicorp RFC 0013 section
// 7 (and MCP's "Tools" page) make an argument or execution problem a tool error,
// so a client can tell failure from success without reading the text.
func textResult(text string) (*mcp.CallToolResult, ToolOutput, error) {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
		IsError: strings.HasPrefix(text, "Error"),
	}, ToolOutput{Message: text}, nil
}

// splitIDList splits a comma-separated ID list into trimmed, non-empty IDs.
func splitIDList(s string) []string {
	var ids []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			ids = append(ids, p)
		}
	}
	return ids
}

// intParam reads an integer tool param, returning def when s has no leading
// integer (including when it is empty). It scans with Sscanf rather than Atoi so
// that inputs tools have always accepted, such as " 10" and "10abc", still work.
// Range clamps differ per tool and stay with the caller.
func intParam(s string, def int) int {
	n := def
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		return def
	}
	return n
}

// resolveIDList resolves each id in ids via ResolveMessageID (exact match, or a
// unique prefix). An id that doesn't resolve is passed through unchanged — this
// covers both "genuinely doesn't exist" (the caller's own not-found reporting,
// e.g. delete_messages listing skipped IDs, already handles that
// fine) and an infra failure resolving it (e.g. the DB going away mid-request —
// don't mask that as "not found"; let the real operation attempt against the
// same DB and surface its own accurate error). An *ambiguous* prefix is the one
// case genuinely different from either of those (several real messages match)
// and must not resolve silently to whichever one happens to sort first, so it's
// returned as an error naming the candidates.
func (r *Registry) resolveIDList(ids []string) ([]string, error) {
	resolved := make([]string, len(ids))
	for i, id := range ids {
		got, err := r.Server.ResolveMessageID(id)
		if err != nil {
			if ambiguous, ok := err.(*council.ErrAmbiguousMessageID); ok {
				return nil, ambiguous
			}
			resolved[i] = id
			continue
		}
		resolved[i] = got
	}
	return resolved, nil
}

// resolveSingleID is resolveIDList for the common single-ID case.
func (r *Registry) resolveSingleID(id string) (string, error) {
	resolved, err := r.resolveIDList([]string{id})
	if err != nil {
		return "", err
	}
	return resolved[0], nil
}

// resolveInto resolves *id in place via resolveSingleID (exact match, or a
// unique prefix — an unresolvable-but-unambiguous id is left unchanged so the
// caller's own not-found handling still applies). Collapses the
// "resolved, err := r.resolveSingleID(id); if err != nil {...}; id = resolved"
// shape repeated at every single-ID call site down to one line.
func (r *Registry) resolveInto(id *string) error {
	resolved, err := r.resolveSingleID(*id)
	if err != nil {
		return err
	}
	*id = resolved
	return nil
}

// appendMessageBlock writes one message in the compact "[#id ts] author (type):"
// form shared by get_or_create_room, read_room (include_last_n), and the cluster
// read_room transcript. ts must already be a formatted "2006-01-02 15:04:05"
// string (callers derive it differently — time.Time vs a string field). A plain
// "message" type (or empty) omits the trailing "(type)" tag. {sha:...} tokens in
// the body resolve to commit links using the room's repo (empty repo → bare code
// spans), matching FormatTranscript.
func appendMessageBlock(b *strings.Builder, ids *council.ShortIDs, id, ts, author, msgType, content, repo, workItems string, pinned bool) {
	content = council.ResolveRefs(content, repo, workItems)
	mark := ""
	if pinned {
		mark = " [pinned]"
	}
	if msgType != "" && msgType != "message" {
		fmt.Fprintf(b, "\n**[#%s %s] %s (%s)%s:**\n%s\n", ids.Of(id), ts, author, msgType, mark, content)
	} else {
		fmt.Fprintf(b, "\n**[#%s %s] %s%s:**\n%s\n", ids.Of(id), ts, author, mark, content)
	}
}

// healthTagActions maps each Knowledge-Linter health flag to the corrective move
// that clears it, in priority order. Surfaced next to a room so the flag is
// actionable, not just visible — agents reported the flags read as dead-ends.
var healthTagActions = []struct{ tag, action string }{
	{"incoherent", "a `contradicts`/`duplicates` edge has no reconciling synthesis — resolve the conflict, then post a `synthesis` (clears on synthesis or a supersedes link)"},
	{"needs-synthesis", "decisions/actions accumulated with no synthesis — distill them into a `synthesis` and pin it (post_to_room with pin=true)"},
	{"stale-pin", "the pinned synthesis is outdated — post a fresh `synthesis` and pin it (post_to_room with pin=true) to replace it"},
	{"stale-plan", "a `plan` was posted but never executed — post an `action` that carries it out, or close the room"},
	{"unpinned-synthesis", "a synthesis exists but is not pinned — pin it so the room has a living TL;DR"},
	{"stale", "inactive — resume it, post a `synthesis` and `signal_status(resolved)`, or archive it"},
}

// healthTagHint returns a one-line "→ what to do" block for any health flags
// present on a room's tags, or "" if there are none. The leading newline lets
// callers append it directly to a response body.
func healthTagHint(tags string) string {
	var lines []string
	for _, ht := range healthTagActions {
		if digestHasTag(tags, ht.tag) {
			lines = append(lines, fmt.Sprintf("  → `%s`: %s", ht.tag, ht.action))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n**Health flags — suggested actions:**\n" + strings.Join(lines, "\n") + "\n"
}

// Input size limits to prevent DoS and unbounded database growth.
const (
	maxIDLen        = 255
	maxAuthorLen    = 255
	maxContentLen   = 100_000 // ~100KB
	maxMetadataLen  = 10_000  // topic, project, tech_stack, tags, system_prompt
	maxWorkspaceLen = 1024    // working-tree path; PATH_MAX on the platforms clients run on
)

// validateSize returns an error if value exceeds max characters.
func validateSize(field, value string, max int) error {
	if len(value) > max {
		return fmt.Errorf("%s exceeds maximum length (%d chars, limit %d)", field, len(value), max)
	}
	return nil
}

// validateRoomMetadata checks size limits on all room metadata fields.
func validateRoomMetadata(topic, project, techStack, tags, systemPrompt string) error {
	for _, check := range []struct{ name, val string }{
		{"topic", topic}, {"project", project}, {"tech_stack", techStack},
		{"tags", tags}, {"system_prompt", systemPrompt},
	} {
		if err := validateSize(check.name, check.val, maxMetadataLen); err != nil {
			return err
		}
	}
	return nil
}

// maxWorkItemsLen caps a work_items URL template.
const maxWorkItemsLen = 500

// validateWorkItems checks a room's work_items URL template: empty is allowed
// (no template), otherwise it must be an http(s) URL containing the {id}
// placeholder. The scheme check keeps javascript:/data: URLs out of the
// markdown links {wi:...} renders.
func validateWorkItems(tmpl string) error {
	tmpl = strings.TrimSpace(tmpl)
	if tmpl == "" {
		return nil
	}
	if err := validateSize("work_items", tmpl, maxWorkItemsLen); err != nil {
		return err
	}
	if !strings.HasPrefix(tmpl, "http://") && !strings.HasPrefix(tmpl, "https://") {
		return fmt.Errorf("work_items must start with http:// or https:// (e.g. https://tracker.example.com/items/{id})")
	}
	if !strings.Contains(tmpl, "{id}") {
		return fmt.Errorf("work_items must contain the {id} placeholder (e.g. https://tracker.example.com/items/{id})")
	}
	return nil
}

// Registry holds the council server and handles MCP tool registration.
type Registry struct {
	Server        *council.Server
	HTTPClient    *http.Client // for cluster-wide queries via Phoenix internal API
	PhoenixURL    string       // e.g. "http://127.0.0.1:4000"
	PeerMCPPort   string       // MCP HTTP port used to reach peer Go servers for cross-node writes (default "3001")
	ClusterSecret string       // shared secret (RELEASE_COOKIE) authenticating cross-node write proxies

	usage *usageCounter // tool-call counter (usage.go)
	seen  *agentSeen    // per-agent last-seen recorder (agent_seen.go)

	nodeMu      sync.Mutex // guards the cached cluster node count (see clusterNodeCount)
	nodeAt      time.Time
	nodeN       int
	nodeMissing []string // known peers not connected, from the last lookup
	nodeFailed  bool     // last lookup failed; cached for nodeCountFailTTL
}

// toolResultText extracts the text content from a CallToolResult.
func toolResultText(r *mcp.CallToolResult) string {
	if r == nil || len(r.Content) == 0 {
		return ""
	}
	if tc, ok := r.Content[0].(*mcp.TextContent); ok && tc != nil {
		return tc.Text
	}
	return ""
}

// ToolOutput is the structured output type for tool results.
type ToolOutput struct {
	Message string `json:"message"`
}

// ListedRoom is one row of list_rooms' structured output, built from the same
// data the markdown renderer prints.
type ListedRoom struct {
	ID            string   `json:"id" jsonschema:"Room id"`
	Topic         string   `json:"topic" jsonschema:"What the room is about"`
	Status        string   `json:"status" jsonschema:"active, paused or resolved"`
	Project       string   `json:"project" jsonschema:"Project grouping"`
	Tags          []string `json:"tags" jsonschema:"Room labels, including linter flags"`
	RelatedRooms  []string `json:"related_rooms" jsonschema:"Linked room ids"`
	PinnedExcerpt string   `json:"pinned_excerpt,omitempty" jsonschema:"Start of the pinned message"`
	SourceNode    string   `json:"source_node,omitempty" jsonschema:"Cluster node that holds the room"`
	Updated       string   `json:"updated,omitempty" jsonschema:"Last change to the room record; verbose only"`
	// ArchivedAt is when archive_room last wrote the transcript file; empty if never.
	ArchivedAt string `json:"archived_at,omitempty" jsonschema:"When the transcript was last archived"`
	// LastActivity is the newest message's time; unlike Updated, archiving and
	// status changes do not move it.
	LastActivity string `json:"last_activity,omitempty" jsonschema:"Time of the newest message"`
}

// compactListedRooms drops the field only verbose=true carries (updated), so
// the structured rows match the compact one-line rendering. archived_at stays:
// the compact line shows it in the status.
func compactListedRooms(rows []ListedRoom) []ListedRoom {
	for i := range rows {
		rows[i].Updated = ""
	}
	return rows
}

// ListRoomsOutput is list_rooms' structured output. OmittedResolved counts the
// resolved rooms the default view hid (on a cluster read, the distinct resolved
// rooms across reachable nodes).
type ListRoomsOutput struct {
	Rooms           []ListedRoom `json:"rooms" jsonschema:"Matching rooms"`
	Warnings        []string     `json:"warnings" jsonschema:"Unreachable nodes and other partial-result notes"`
	OmittedResolved int          `json:"omitted_resolved" jsonschema:"Resolved rooms hidden by the default view"`
}

// newListRoomsOutput guarantees non-nil slices so they serialize as [] and
// satisfy the generated output schema.
func newListRoomsOutput(rooms []ListedRoom, warnings []string) ListRoomsOutput {
	if rooms == nil {
		rooms = []ListedRoom{}
	}
	if warnings == nil {
		warnings = []string{}
	}
	return ListRoomsOutput{Rooms: rooms, Warnings: warnings}
}

func listRoomsResult(text string, out ListRoomsOutput) (*mcp.CallToolResult, ListRoomsOutput, error) {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}, out, nil
}

func splitCSV(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func listedRoomFromCluster(rm ClusterRoomResult) ListedRoom {
	rfc := func(ts string) string {
		if t := parseClusterTime(ts); !t.IsZero() {
			return t.UTC().Format(time.RFC3339)
		}
		return ""
	}
	return ListedRoom{
		ArchivedAt:    rfc(rm.ArchivedAt),
		LastActivity:  rfc(rm.LastActivity),
		ID:            rm.ID,
		Topic:         rm.Description,
		Status:        rm.Status,
		Project:       rm.Project,
		Tags:          splitCSV(rm.Tags),
		RelatedRooms:  splitCSV(rm.RelatedRooms),
		SourceNode:    rm.SourceNode,
		Updated:       rm.UpdatedAt,
		PinnedExcerpt: listedPin(rm),
	}
}

// validRoomStatuses gates every path that writes rooms.status — the signal_status
// tool, bulk_status_update, and the cross-node InternalStatusHandler (which must
// validate independently, since a peer supplies its input).
var validRoomStatuses = map[string]bool{
	"active":   true,
	"paused":   true,
	"resolved": true,
}

var validMessageTypes = map[string]bool{
	"message":   true,
	"thought":   true,
	"draft":     true,
	"decision":  true,
	"review":    true,
	"action":    true,
	"critique":  true,
	"synthesis": true,
	"note":      true,
	"plan":      true,
}

// schema builds a JSON Schema object with additionalProperties: false.
// required lists the field names that are mandatory; all others are optional.
func schema(required []string, props map[string]map[string]any) map[string]any {
	s := map[string]any{
		"type":       "object",
		"properties": props,
		// Unknown properties are rejected rather than dropped. A dropped typo
		// leaves a required field at "", and the failure then surfaces as a
		// downstream symptom — "room '' not found" for a room the caller had
		// just created — which cost three separate sessions several calls each
		// before anyone recognised it as a misspelled parameter (#01a0b156).
		// The validator names the offending property instead.
		"additionalProperties": false,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func prop(typ, desc string) map[string]any {
	return map[string]any{"type": typ, "description": desc}
}

// intProp is an integer property with an advertised range. The handlers clamp an
// out-of-range value, so the coercion middleware clamps it too (see propSpec)
// rather than letting the validator refuse what has always worked.
func intProp(desc string, min, max *int) map[string]any {
	p := prop("integer", desc)
	if min != nil {
		p["minimum"] = *min
	}
	if max != nil {
		p["maximum"] = *max
	}
	return p
}

func intMax(desc string, max int) map[string]any { return intProp(desc, nil, &max) }
func intMin(desc string, min int) map[string]any { return intProp(desc, &min, nil) }
func intRange(desc string, min, max int) map[string]any {
	return intProp(desc, &min, &max)
}

// Shared property texts, so one rule reads the same in every tool that has it.
const (
	authorDefaultsToClientDesc = "Your agent name; defaults to the name the MCP client gave at initialize."
	authorFilterDesc           = "Only messages by this author."
	agentCursorDesc            = "Your agent name (the identity for read cursors); defaults to default."
)

// clusterWideProp is the cluster_wide boolean; defaultText says what a call
// without it does for this tool.
func clusterWideProp(defaultText string) map[string]any {
	return prop("boolean", "Read all cluster nodes (council://guide). Default "+defaultText+".")
}

// arrayProp is a list of strings. A comma-separated string (the old spelling) and
// a JSON-array string are still accepted; see installLegacyCoercion. It spells out
// the quoting rule, so use it for the params agents have failed to quote (tags,
// mentions); listProp is the short form for the rest.
func arrayProp(desc string) map[string]any {
	return listPropWith(desc, "JSON array of strings or ONE comma-separated string; quote either.")
}

func listProp(desc string) map[string]any {
	return listPropWith(desc, "JSON array.")
}

func listPropWith(desc, forms string) map[string]any {
	desc = strings.TrimSuffix(desc, ".") + ". " + forms
	return map[string]any{
		"type":        "array",
		"items":       map[string]any{"type": "string"},
		"description": desc,
	}
}

func enumProp(typ, desc string, enum []string) map[string]any {
	return map[string]any{"type": typ, "description": desc, "enum": enum}
}

// resolveAlias picks between two accepted spellings of one parameter. Supplying
// both is an error rather than a silent preference: the two values can differ,
// and quietly dropping one is the failure mode that made unknown-parameter typos
// so expensive to diagnose in the first place.
func resolveAlias(canonical, canonicalName, alias, aliasName string) (string, error) {
	switch {
	case canonical != "" && alias != "" && canonical != alias:
		return "", fmt.Errorf("%s and %s are two spellings of the same parameter and were given different values (%q vs %q) — pass one", canonicalName, aliasName, canonical, alias)
	case canonical != "":
		return canonical, nil
	default:
		return alias, nil
	}
}

// clientIdentity is the name the connected MCP client gave at initialize, used
// as the default author. It is the only identity the server actually knows, and
// it removes the one rejection in the parameter set that costs a re-sent body.
func clientIdentity(req *mcp.CallToolRequest) string {
	if req == nil || req.Session == nil {
		return ""
	}
	params := req.Session.InitializeParams()
	if params == nil || params.ClientInfo == nil {
		return ""
	}
	return strings.TrimSpace(params.ClientInfo.Name)
}

// roomIDCache hands out per-room ShortIDs for output that spans rooms (the
// notebook timeline, outlines). One query per room, memoized for the render. A
// nil cache, or a room it cannot load, prints the plain 8-char prefix.
type roomIDCache struct {
	server *council.Server
	rooms  map[string]*council.ShortIDs
}

func newRoomIDCache(s *council.Server) *roomIDCache {
	return &roomIDCache{server: s, rooms: map[string]*council.ShortIDs{}}
}

// Of returns the display prefix for message id within roomID.
func (c *roomIDCache) Of(roomID, id string) string {
	if c == nil || c.server == nil {
		return (*council.ShortIDs)(nil).Of(id)
	}
	ids, ok := c.rooms[roomID]
	if !ok {
		ids = c.server.ShortIDsOrDefault(roomID)
		c.rooms[roomID] = ids
	}
	return ids.Of(id)
}

func ptr[T any](v T) *T { return &v }

// The MCP defaults are destructive, non-idempotent and open-world, so a tool
// that leaves a hint unset is treated by clients as the riskiest kind. The hub
// is a closed domain, so every tool sets OpenWorldHint=false.

func readOnlyAnnotations() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)}
}

func writeAnnotations(isDestructive, isIdempotent bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		DestructiveHint: ptr(isDestructive),
		IdempotentHint:  isIdempotent,
		OpenWorldHint:   ptr(false),
	}
}
