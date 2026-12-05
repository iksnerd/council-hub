# council-hub-cluster - change log

## 2026-12-05: offline owner, shadow warning, mixed versions, LAN warning (plugin 0.5.8)

- **Trigger:** CHANGELOG 0.70.0 to 0.70.2; docs/mcp-tools.md.
- **Class:** wrong + incomplete. The 'old server, upgrade both nodes' row was stale; the always-local list did not match the docs; no row for a write to a disconnected owner or for `advertised_lan_warning`.
- **Change:** Reworded the always-local row; added the fail-at-once write behaviour and a not-found-names-disconnected-peers warning; replaced the stale row with a same-release rule and the 0.70+ ack note; added an `advertised_lan_warning` row; shortened the adeloc story.
- **Evidence:** not scored with skill-scorer and trigger evals not re-run for this edit; `claude plugin validate .` run once.
- **Outcome:** Accepted, pending the owner review.

## 2026-12-04: prefer Tailscale or a stable hostname over a LAN IP (plugin 0.5.7)

- **Trigger:** A two-machine cluster on a LAN IP breaks when DHCP changes the address (see CHANGELOG, commit df4b0be).
- **Class:** incomplete. The symptom table named a stale `RELEASE_NODE` after a DHCP move but the skill never said how to avoid it.
- **Change:** Added a sentence after the drift paragraph: for two machines prefer Tailscale (`docs/clustering-tailscale.md`) or a stable hostname over a private LAN IP in `RELEASE_NODE`.
- **Evidence:** rubric v2, self-scored by the editing agent (not independent): 85 -> 86 (B1 +1; within the 2-point noise band, gate passes). Validator clean before and after. Trigger evals not re-run for this edit; the 2026-10-20 run (9/9 loads, 0/6 false loads) still stands.
- **Outcome:** Accepted.

## 2026-10-20: 1.0.0 created

- **Trigger:** Owner asked for a cluster skill if evidence justified it. Room council-hub-mcp-feedback: shadow rooms (#01a0b10c), link_messages cannot cross nodes (#01a0b10b), signal_status proxy (#01a01658), identity drift incident (#019fd0f2), cluster_wide reads (#019fd0e4, corrected by #019fd0ee), split cluster via cookie rotation.
- **Class:** missing. Cluster facts lived in a workflow section that had drifted (see council-hub-workflow entry).
- **Change:** New skill: cross-node map per tool, shadow-room trap, 'clean result is not proof', symptom table from /health fields (cluster_nodes, node_identity_warning, advertised_warning, seed_warning). Facts checked against CHANGELOG [0.63.0], tools_register.go, cluster_writes.go and CLAUDE.md's cluster section.
- **Evidence:** rubric v2, self-scored by the editing agent (not independent): Self-scored ~80 content, 90 with evals. Trigger evals: 9/9 loads, 0/6 false loads, outcome 12/15. Evals run 2026-10-20 with `claude plugin eval plugins/council-hub --runs 3 --ablation none`, final run; first run was 61/63 loads and 0/6 false loads per skill. Outcome graders are judged in a sandbox with no Council Hub server, so they grade the stated approach.
- **Outcome:** Accepted.
