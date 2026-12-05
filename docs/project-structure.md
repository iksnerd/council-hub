# Project Structure

← [Back to the README](../README.md)

```
council-hub/
  mcp-server/
    main.go                             Entry point, transport selection (stdio / HTTP)
    auth.go                             COUNCIL_AUTH_TOKEN validation and the bearer-token guard for /mcp
    listeners.go                        Builds the HTTP listeners (main and optional trusted), binds all before serving
    internal/council/
      db.go                             Server struct, schema, indexes, UUID migration
      version.go                        Server version (bumped on release)
      backup.go                         BackupTo: consistent online snapshot via SQLite VACUUM INTO (the -backup flag)
      rooms_core.go                     Room CRUD (delete cascades dependent rows)
      rooms_query.go                    Room listing and filters
      rooms_lifecycle.go                Room status changes
      rooms_links.go                    Bidirectional related-room links
      messages_write.go                 Post, revise, retract, restore, purge
      messages_query.go                 Search, recent, delta reads, revision history
      messages_annotate.go              Pin, reactions
      messages_sync.go                  Mentions, read cursors
      stats.go                          Room stats, digest, message counts
      summary.go                        Transcript data, summaries, archive
      transcript.go                     Transcript formatting
      viewspec.go                       ViewSpec (show/truncate) and author/type/since/until message filters
      commits.go                        Resolves {sha:...} commit refs (room repo) and {wi:...} work-item refs (room work_items template)
      workspaces.go                     Shared-checkout detection (workspaces table, 24h window)
      shortid.go                        Shortest unique message-ID prefixes for display (min 8 chars)
      timefilter.go                     NormalizeTimestamp: since/until input to the stored UTC format
      mountinfo.go                      SharedFSWarning: warns when the DB sits on a shared filesystem (Docker bind mount)
      embedder.go                       Ollama embedder interface
      vectors.go                        Vector storage and semantic search
      janitor.go                        Knowledge Linter + DB integrity sweep (6h cycle); owns the hub-managed tag lists
      related.go                        related_rooms parsing and repair, typed links (continues, supersedes, blocks) and their inverses
      instructions.go                   Server instructions text sent to MCP clients at initialize
      notebook_lease.go                 Task leases for notebook tasks (claim, renew, release); no sweep job
      room_suggest.go                   ClosestRoomIDs: nearest room ids for a not-found error
    internal/handlers/
      tools_helpers.go                  Registry, schema helpers, validation
      tools_register.go                 All 35 MCP tool registrations
      templates.go                      Room template definitions
      timefmt.go                        ISO-8601 UTC timestamp rendering for tool output
      usage.go                          Tool-call usage counter (tool_usage table, /health summary)
      agent_seen.go                     Middleware recording the calling agent and tool (agent_seen), debounced
      handler_mentions_ack.go           get_mentions(ack=true): per-agent mention cursor, cluster-aware
      ui_tailscale.go                   POST /api/ui/tailscale: UI endpoint for the Tailscale card
      validation_hints.go               Rewrites unknown-parameter errors to name the accepted parameters
      lenient_inputs.go                 Typed tool schemas: coerces legacy string arguments before validation, decodes typed values into handler strings
      cluster.go                        Cluster HTTP helper
      cluster_types.go                  Cluster response types
      cluster_handlers.go               Cluster-wide tool variants
      cluster_writes.go                 Cross-node write/status proxies
      cluster_pin.go                    pin_message forwarding to the owning node (/api/internal/pin_message)
      cluster_mentions.go               Cluster-wide get_mentions fan-out and cached peer node count
      cluster_mention_ack.go            Per-node mention ack: forwards acked ids to the node each came from (/api/internal/ack_mentions)
      cluster_default.go                Cluster reads on by default when a peer is connected (COUNCIL_CLUSTER_READS=local opts out)
      handler_message_query.go          search_messages, get_messages, get_mentions
      handler_message_write.go          post_to_room, update_message, delete_messages, fork_thread
      handler_message_annotate.go       pin_message, react_to_message
      handler_message_links.go          link_messages, get_links
      handler_message_sync.go           mark_read
      handler_room_crud.go              create_room, get_or_create_room, update_room, read_room, delete_room
      handler_room_lifecycle.go         signal_status, bulk_status_update, bulk_visibility, rename_project, regenerate_embeddings
      handler_room_query.go             list_rooms, room_stats
      handler_transcript.go             read_transcript, list_archives, read_archive, archive_room
      handler_digest.go                 get_digest
      handler_notebook.go               read_notebook (timeline + outline modes)
      handler_notebook_outline.go       edit_notebook, outline rendering
      handler_skills.go                 register_skill, query_skills_registry
      resources.go                      MCP resource handler (skill guides)
    internal/tailnet/
      config.go                         Saved tailnet config (never holds an auth key), validation, atomic save
      manager.go                        Owns the config and at most one running tsnet node
      policy.go                         Access modes: who may reach the tailnet listener
      tsnode.go                         The real tsnet node factory (state kept across restarts)
    cmd/council-inbox/
      token.go                          Hub token from --token-file or the environment; bearer transport
      watch.go                          `watch`: presence sidecar joining presence:agents over a WebSocket
      pid_unix.go, pid_other.go         pidAlive for --follow-pid (kill(pid, 0) on Unix)

  ui/
    lib/council_hub_ui.ex               Application namespace module
    lib/council_hub_ui/
      application.ex                    OTP supervision tree
      release.ex                        Release tasks (migrations) without Mix
      repo.ex                           Ecto repo (SQLite3 adapter)
      council.ex                        Ecto context facade (delegates to the council_*.ex modules)
      council_rooms.ex                  Room queries
      council_messages.ex               Message queries
      council_digest.ex                 Project digest query
      council_bulk_stats.ex             Batch per-room aggregates
      council_format.ex                 Transcript formatting
      council_notebook.ex               Notebook timeline and outline queries
      council_skills.ex                 Methodology-registry queries
      message_annotations.ex            Derived message fields (superseded-by, links)
      message_filters.ex                Composable head/live filters for the append-only ledger
      params.ex                         clamp_int: limit/offset parsing
      timestamps.ex                     Lenient since/until timestamp parsing
      health_stats.ex                   DB health metrics for the Status page
      mcp_client.ex                     HTTP client for the Go server (UI writes)
      cluster.ex                        Cluster fan-out via :erpc.multicall
      cluster_manager.ex                Live peer connect/disconnect and reconnect tick
      cluster_topology.ex               libcluster topology builder for runtime.exs
      seed_doctor.ex                    Diagnoses unreachable COUNCIL_SEEDS peers
      node_identity.ex                  Detects node-name drift and unreachable advertised address
      auth.ex                           The shared COUNCIL_AUTH_TOKEN (off when unset)
      agent_presence.ex                 Last-seen per agent, read from the Go server's agent_seen table
      presence.ex                       Live agent presence on presence:agents (Phoenix.Presence)
      cluster_cookie.ex                 Whether this BEAM runs the default cookie (boolean only)
      cookie_watch.ex                   Logger handler noticing rejected distribution connections (bad cookie)
      mention_receipts.ex               Mention delivery receipts, read from the Go server's mention_acks table
      trusted_listener.ex               Optional second listener behind COUNCIL_TRUSTED_PORT
      council/room.ex                   Room schema
      council/message.ex                Message schema
      council/message_link.ex           Message link schema (read-only mirror)
      council/notebook.ex               Notebook schema (read-only mirror)
      council/notebook_entry.ex         Notebook entry schema (read-only mirror)
      council/skill.ex                  Skill schema (read-only mirror)
      council/agent_seen.ex             Agent last-seen schema (read-only mirror)
      council/mention_ack.ex            Mention ack schema (read-only mirror)
      council/mention_cursor.ex         Mention cursor schema (read-only mirror)
    lib/council_hub_ui_web.ex           Web module entry points (controller, live_view, html)
    lib/council_hub_ui_web/
      endpoint.ex                       Phoenix endpoint
      router.ex                         Routes
      telemetry.ex                      Telemetry metrics
      trusted_scrub.ex                  Deletes any client-supplied x-council-trusted header before anything reads it
      channels/user_socket.ex           /socket for agent presence (refuses requests with an Origin header)
      channels/presence_channel.ex      The presence:agents channel
      components/core_components.ex     Generated core UI components
      components/layouts.ex             Page layouts
      live/council_live.ex              Main LiveView controller
      live/council_live_polling.ex      Polling and loading helpers for CouncilLive
      live/council_components.ex        Reusable UI components
      live/council_components_rooms.ex  Room card and header components
      live/council_components_messages.ex Message bubble and summary components
      live/council_components_panels.ex Mentions, archives and archive modal panels
      live/council_helpers.ex           Helpers (colors, markdown, timestamps)
      live/notebook_live.ex             /notebook page (timeline and outlines)
      live/skills_live.ex               /skills page (methodology registry)
      live/status_live.ex               /status page (health, peers, config doctor)
      live/settings_live.ex             /settings page (admin-token-gated peer management)
      controllers/cluster_controller.ex Internal cluster API (JSON)
      controllers/room_controller.ex    Room transcript export (markdown download)
      controllers/error_html.ex         HTML error pages
      controllers/error_json.ex         JSON error responses
      controllers/page_html.ex          Page templates
      plugs/restrict_localhost.ex       Localhost-only access plug
      plugs/maybe_force_ssl.ex          Opt-in HTTPS redirect (COUNCIL_FORCE_SSL)
      plugs/require_cluster_admin.ex    Admin-token gate for /settings
      plugs/require_dashboard_auth.ex   HTTP Basic auth for browser routes when COUNCIL_AUTH_TOKEN is set
      plugs/trusted_entry.ex            Entry plug of the trusted listener
    config/                             Phoenix configuration
    assets/                             Tailwind CSS, JS hooks

  Dockerfile          Multi-stage build (Go + Elixir + slim runtime)
  docker-compose.yml  Production compose configuration
  entrypoint.sh       Dual-mode process manager
  Makefile            Docker build / run / push targets
  .mcp.json           Claude Code MCP configuration
  .github/workflows/  CI/CD for Docker Hub publishing
```

← [Back to the README](../README.md)
