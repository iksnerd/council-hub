package council

import (
	"strings"
	"testing"
)

func TestServerInstructionsContent(t *testing.T) {
	for _, want := range []string{
		"read_notebook(notebook_id=current-work, status=open, level=1, limit=25)",
		"get_digest(unread_only=true, agent=<your-name>)",
		`mark_read(room_id="*")`,
		"HTTP 401",
		"Authorization: Bearer <token>",
		"council-inbox",
		`A mention exists only when post_to_room sets mentions="agent-name"; "@name" in the message text does not count.`,
		"docs/agent-inbox.md",
		"Private rooms (visibility=private) are node-local",
		"cluster_wide=false",
		"Quote list params (tags, mentions) in JSON",
		"To close a thread you need",
	} {
		if !strings.Contains(serverInstructions, want) {
			t.Errorf("instructions missing %q", want)
		}
	}
}

// A gateway may cap the instructions it passes on. Stile's cap is 2048 bytes
// and it spends about 25 of them on a truncation marker, so the lines an agent
// most needs must end well before byte 2000. Each is checked by its last words,
// so a line that is only half inside the cap fails.
func TestServerInstructionsFrontLoaded(t *testing.T) {
	const cap = 2000
	head := serverInstructions
	if len(head) > cap {
		head = head[:cap]
	}
	for _, want := range []string{
		"get_or_create_room",
		"docs/agent-inbox.md in the repo)",
		"See council://guide for the convention\n",
		"are node-local",
	} {
		if !strings.Contains(head, want) {
			t.Errorf("%q does not end inside the first %d bytes", want, cap)
		}
	}
}

// Every convention is its own line: a missing newline once glued two together.
func TestServerInstructionsOneConventionPerLine(t *testing.T) {
	for _, line := range strings.Split(serverInstructions, "\n") {
		if strings.Contains(line, ". See council://guide for the convention- ") || strings.Contains(line, "convention- ") {
			t.Errorf("two conventions on one line: %.70q", line)
		}
	}
}
