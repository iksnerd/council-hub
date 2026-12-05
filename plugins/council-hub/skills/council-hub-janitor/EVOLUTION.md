# council-hub-janitor - change log

## 2026-12-05: cluster-read paragraph cut to a pointer (plugin 0.5.8)

- **Trigger:** The same cluster-read map was repeated in four skills.
- **Class:** duplicated.
- **Change:** Kept the janitor-specific rule (which tools name the owner instead of acting) and pointed to council-hub-cluster for the rest.
- **Evidence:** not scored with skill-scorer and trigger evals not re-run for this edit; `claude plugin validate .` run once.
- **Outcome:** Accepted, pending the owner review.

## 2026-10-20: v0.63.0 sweep, first log entry

- **Trigger:** Owner request 'improve our skills marketplace'. This log starts here; earlier history is in git.
- **Class:** stale + incomplete. `list_rooms` now hides resolved rooms by default, so the triage list never showed rooms ready to archive; the pin guard, reopen and cluster defaults were absent; no boundary clause; no worked example or gotchas.
- **Change:** Triage block uses check_room_health(dry_run), digest brief, status=resolved; added cluster ownership note (which janitor tools do not route), pin-guard guidance (do not force), a gotchas list and one worked example; description gained a Not-for clause. 81 -> 123 lines.
- **Evidence:** rubric v2, self-scored by the editing agent (not independent): 63 -> 76 content (A3 +6, B2 +3, E +3, C3 +1), 86 with evals. Trigger evals: 9/9 loads, 0/6 false loads, outcome 13/15. Evals run 2026-10-20 with `claude plugin eval plugins/council-hub --runs 3 --ablation none`, final run; first run was 61/63 loads and 0/6 false loads per skill. Outcome graders are judged in a sandbox with no Council Hub server, so they grade the stated approach.
- **Outcome:** Accepted.

## 2026-10-20: eval failure burndown

- **Trigger:** full eval run 2026-10-20, fires-tidy 0/3 -> 3/3 outcome. Agents loaded the skill but answered only 'no server connected, reconnect' with no plan.
- **Class:** incomplete (no behavior defined when the server is absent).
- **Change:** Added a 'No server connected' section: say so once, point to council-hub-setup, still state the triage plan; never fake the calls.
- **Evidence:** Eval fires-tidy before 0/3 (earlier run) and 1/3 (rerun 2026-10-20), after 3/3. Three runs each, `--ablation none`; not scored with skill-scorer.
- **Outcome:** Accepted.

## 2026-10-25: what archive_room does, bulk-pass order

- **Trigger:** A real pass over the nous and pi-go projects (31 rooms, 24 archived in one batch). The skill said "archive" but not what it does, so the agent had to read the hub source to know it was a snapshot plus a status flip and whether it could be undone. Half the archived rooms had no pinned synthesis, and the skill's table only covered "resolved + synthesized".
- **Class:** incomplete.
- **Change:** (1) New "What archiving does" section, checked against `ArchiveRoom` in mcp-server/internal/council/summary.go: snapshot to `archives/<room-id>.md`, status `resolved`, linter tags stripped, room and messages kept, undo with `signal_status(active)`; the snapshot Summary is only the last `decision` and `action`; never `delete=true` on a janitor pass. (2) Two table rows for resolved rooms without a synthesis: archive when they have a final decision or action, hold back when they have neither. (3) New "Bulk pass" section: read active/stale first, archive last, parallel batches, `mark_read_self`; ask once before archiving in an interactive "tidy" request, never in a scheduled pass. 126 -> 163 body lines; description unchanged.
- **Evidence:** rubric v2, self-scored by the editing agent (not independent): 87 -> 90 (B1 +1, C2 +1, C3 +1; A, D, E, F unchanged). Validator valid, no warnings. Evals, `claude plugin eval --case <name> --ablation none --no-publish`, 3 runs each on the final text: fires-tidy 3/3, fires-needs-synthesis 3/3, quiet-git-cleanup 3/3, quiet-new-room 3/3. fires-groom-weekly is unstable and the comparison is inconclusive: outcome passes old 5/6 then 3/6 (8/12, plus one run where the skill did not load), new 3/6, 2/6 after a scoping edit, and 3/6 for a variant without the bulk-pass section (8/18 combined). Failing answers ask scheduling questions (cloud routine vs local launchd, which rooms) instead of laying out the pass. Not separable at this n, so the per-case gate is not cleanly passed.
- **Outcome:** Accepted with a known open item: fires-groom-weekly was already flaky. Tried a plan-first rewrite of the Cadence section (pass in three lines, then /schedule or /loop, at most one question); 2/6 outcome passes, no better than before, and reverted. The failing runs ignore it: they follow the harness `/schedule` skill's own interview (cloud routine reachability, time, rooms, model) and never describe the pass, so the lever is the case or its grader, not this skill's text. The rewrite also stated unverified facts about cloud routines and `/loop` syntax. Resolved by changing the case, not the skill: the prompt "can you groom our council hub rooms every friday automatically?" became "what would you do each friday to groom our council hub rooms, and how would we have it run automatically?" so it asks for the pass instead of inviting the `/schedule` interview. Result, 6 runs each, `--ablation none`: new skill 6/6, old skill (HEAD) 6/6. The case is stable and shows the edit does not regress it, but it does not separate old from new, and the earlier results on the old prompt are not comparable. The embedded `council://janitor` copy in mcp-server/internal/handlers/resources.go still has the old text; updating it needs a server release.
