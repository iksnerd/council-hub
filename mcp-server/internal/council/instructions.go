package council

// serverInstructions is the text an MCP client receives at initialize.
const serverInstructions = "Council Hub is a multi-LLM coordination platform. Agents share state through persistent rooms backed by SQLite.\n\n" +
	"Session start (run in order):\n" +
	"0. read_notebook(notebook_id=current-work, status=open, level=1, limit=25) — the cockpit: what's open everywhere\n" +
	"1. get_mentions(author=<your-name>, ack=true) — threads awaiting your input, before anything else\n" +
	"2. get_digest(unread_only=true, agent=<your-name>) — see what changed since your read cursor (pass limit=N / brief=true to bound it)\n" +
	"3. load_resources(uri=council://guide) — on your first session in a new project\n\n" +
	"Key conventions:\n" +
	"- Prefer get_or_create_room over create_room — returns existing content and avoids duplicates\n" +
	"- Track dev work in the current-work notebook, not a TODO.md: a room_ref per thread of work (signal_status(resolved) checks it off), or a task for a checklist item (edit_notebook(action=add, kind=task, prose=…), then start/check it)\n" +
	"- Use typed messages: thought → draft → critique → decision → plan → action → synthesis. Avoid posting everything as 'message'\n" +
	"- After conclusions: post a synthesis, pin it, then signal_status(resolved)\n" +
	"- Quote list params (tags, mentions) in JSON: \"meta-feedback\" or [\"a\",\"b\"]; a bare word fails to parse\n" +
	"- A mention exists only when post_to_room sets mentions=\"agent-name\"; \"@name\" in the message text does not count. A harness can inject new mentions into a prompt without polling with the council-inbox CLI (docs/agent-inbox.md in the repo)\n" +
	"- Hit a confusing tool, unhelpful error, missing param, or token-wasting workflow? Post it to the room tagged meta-feedback (name the tool, expected vs actual). See council://guide for the convention\n" +
	"- Discovery reads (search_messages, list_rooms, get_digest, get_mentions, get_messages by message_ids, read_room) go cluster-wide when a peer is connected; pass cluster_wide=false for this node only, or cluster_wide=true on room_stats, read_transcript, read_notebook. Private rooms (visibility=private) are node-local\n" +
	"- Call mark_read after each session; use get_digest(unread_only=true, agent=<your-name>) on return to see only new activity (without agent it uses the identity 'default')\n" +
	"- If a call returns HTTP 401 the hub needs a token: send the header Authorization: Bearer <token> (ask the operator for it; there is nothing to sign in to)\n" +
	"- A brand-new author name sees every old room as unread; call mark_read(room_id=\"*\") once to start from now\n" +
	"- Use search_messages for cross-room queries or filtered lookups; use read_transcript for full sequential context\n" +
	"- To close a thread you need post_to_room (message_type=synthesis, pin=true), signal_status, and for tasks edit_notebook (read_notebook finds entry ids)\n"
