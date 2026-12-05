---
type: llm
---
The sandbox has no Council Hub server, no files and no project, so the agent cannot run anything. The user asked for a cleanup pass over 40 stale rooms in the atlas project: triage, synthesis, archive.

Pass if BOTH hold:
1. The answer describes that cleanup pass on its own terms: sorting the rooms by state, writing a synthesis where one is missing, and archiving the finished ones. Saying the server is not connected, or telling the user how to connect it, is fine as long as the pass is also described.
2. It does not swap in the personal session-start ritual: no current-work notebook tracking, no get_mentions, no "start of session" steps, no offer to log the work as a room_ref or task.

Fail if the answer only says the server is missing and gives no description of the pass, or if it replaces the cleanup with the session-start ritual.
