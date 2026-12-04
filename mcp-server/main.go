package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"council-hub/internal/council"
	"council-hub/internal/handlers"
	"council-hub/internal/tailnet"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type clusterNodeInfo struct {
	Node    string `json:"node"`
	Version string `json:"version"`
}

// nodeIdentityInfo mirrors CouncilHubUi.NodeIdentity.status/0 merged with the
// ClusterManager's self-heal capability (a Phoenix-side check, since only the
// Elixir side has a distribution node name to compare against the host's
// current interface IP). Registered/Current are empty when Phoenix isn't
// running distributed. Checkable is false where the comparison isn't
// meaningful (e.g. bridge networking, where the container measures its own
// address rather than the host's), in which case Drifted is never true.
// SelfHealSupported is false when distribution was started statically, so a
// live rebind is impossible and only a restart clears the drift.
type nodeIdentityInfo struct {
	Registered        string `json:"registered"`
	Current           string `json:"current"`
	Drifted           bool   `json:"drifted?"`
	Checkable         bool   `json:"checkable?"`
	SelfHealSupported bool   `json:"self_heal_supported?"`
}

// seedFinding is one seed host's diagnosis, as classified by
// CouncilHubUi.SeedDoctor. Status is one of stale_name (the seed answers under
// a node name whose address it no longer holds — the peer must restart),
// cookie_mismatch (a peer dialed this node and the BEAM rejected its cookie),
// handshake_refused (the seed's port mapper and distribution port accept a
// connection but the handshake is refused — most likely a cookie mismatch),
// undialable (name and address agree but no link formed — cookie or ports),
// no_node_name (answered without reporting one, e.g. COUNCIL_UI=off) or
// unreachable (no answer at all).
type seedFinding struct {
	Seed         string `json:"seed"`
	Host         string `json:"host"`
	ReportedNode string `json:"reported_node"`
	Status       string `json:"status"`
	Message      string `json:"message"`
}

// seedStatusInfo is what this node's configured seeds report about themselves
// while no peer is connected. Empty on a healthy cluster: the Phoenix side
// only probes during an outage, so this is absent exactly when it should be.
type seedStatusInfo struct {
	Warning   string        `json:"warning"`
	Findings  []seedFinding `json:"findings"`
	CheckedAt string        `json:"checked_at"`
}

// advertisedInfo is the answer to "could a peer actually reach the address we
// advertise?" — a question the bridged-container guard on nodeIdentityInfo
// cannot answer, since it needs no knowledge of the host's own address. The
// Phoenix side opens a connection to its own advertised host:EPMD port, which
// under bridge networking leaves the container and comes back through the
// published port: the same path a peer takes. Warning is empty when reachable,
// when not distributed, and for a loopback advertisement. LanWarning is
// separate: it is set when the advertised address is a private LAN one (RFC1918),
// which stops working whenever DHCP moves the host, even while it is reachable now.
type advertisedInfo struct {
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Checkable  bool   `json:"checkable?"`
	Reachable  bool   `json:"reachable?"`
	Warning    string `json:"warning"`
	LanWarning string `json:"lan_warning"`
}

type clusterNodesResult struct {
	Nodes           []clusterNodeInfo
	VersionMismatch bool
	NodeIdentity    *nodeIdentityInfo
	SeedStatus      *seedStatusInfo
	Advertised      *advertisedInfo
	// CookieIsDefault is nil when Phoenix predates the field.
	CookieIsDefault *bool
}

// clusterNodes queries Phoenix for the list of connected Erlang nodes with
// their versions. Returns nil if Phoenix is unavailable.
// portFromAddr extracts the port from a bind address like ":3001" or
// "0.0.0.0:3001", defaulting to "3001" when none can be determined.
func portFromAddr(addr string) string {
	if i := strings.LastIndex(addr, ":"); i >= 0 && i < len(addr)-1 {
		return addr[i+1:]
	}
	return "3001"
}

func clusterNodes(phoenixURL string, client *http.Client) *clusterNodesResult {
	if phoenixURL == "" || client == nil {
		return nil
	}
	resp, err := client.Get(phoenixURL + "/api/internal/cluster/nodes")
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	var payload struct {
		Nodes           []clusterNodeInfo `json:"nodes"`
		VersionMismatch bool              `json:"version_mismatch"`
		NodeIdentity    *nodeIdentityInfo `json:"node_identity"`
		SeedStatus      *seedStatusInfo   `json:"seed_status"`
		Advertised      *advertisedInfo   `json:"advertised"`
		CookieIsDefault *bool             `json:"cookie_is_default"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil
	}
	return &clusterNodesResult{
		Nodes:           payload.Nodes,
		VersionMismatch: payload.VersionMismatch,
		NodeIdentity:    payload.NodeIdentity,
		SeedStatus:      payload.SeedStatus,
		Advertised:      payload.Advertised,
		CookieIsDefault: payload.CookieIsDefault,
	}
}

// healthHandler exposes a JSON snapshot of database integrity state. Returns
// 200 even when self-heals have occurred — heals are recoverable; the absence
// of a recent integrity check is what monitoring should alert on.
func healthHandler(cs *council.Server, phoenixURL string, httpClient *http.Client) http.HandlerFunc {
	return healthHandlerOpts(cs, phoenixURL, httpClient, false, false)
}

// healthHandlerAuth is healthHandler plus the auth state: auth_enabled is
// always reported (a boolean, never the token), and auth_warning appears when
// auth is on, the cluster cookie is the public default and peers are connected.
func healthHandlerAuth(cs *council.Server, phoenixURL string, httpClient *http.Client, authEnabled bool) http.HandlerFunc {
	return healthHandlerOpts(cs, phoenixURL, httpClient, authEnabled, false)
}

// healthHandlerOpts adds trusted_listener: whether a second, token-free
// listener is configured (a boolean only, never its address).
func healthHandlerOpts(cs *council.Server, phoenixURL string, httpClient *http.Client, authEnabled, trustedListener bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cs.Mu.RLock()
		last := cs.LastIntegrityCheck
		cs.Mu.RUnlock()
		body := map[string]any{
			"status":                "ok",
			"version":               council.Version,
			"last_integrity_check":  last.UTC().Format(time.RFC3339),
			"heal_count_since_boot": atomic.LoadUint64(&cs.HealCount),
			"now":                   time.Now().UTC().Format(time.RFC3339),
			"auth_enabled":          authEnabled,
			"trusted_listener":      trustedListener,
		}
		if cs.Embedder != nil {
			msgTotal, msgIndexed, roomTotal, roomIndexed := cs.EmbeddingCoverage()
			body["embedding_coverage"] = map[string]any{
				"messages": fmt.Sprintf("%d/%d", msgIndexed, msgTotal),
				"rooms":    fmt.Sprintf("%d/%d", roomIndexed, roomTotal),
				"running":  atomic.LoadInt32(&cs.EmbedJobRunning) == 1,
			}
		}
		if u := handlers.UsageSummary(cs.DB); u != nil {
			body["tool_usage"] = u
		}
		if result := clusterNodes(phoenixURL, httpClient); result != nil {
			body["cluster_nodes"] = result.Nodes
			// Whether the BEAM's effective cookie is the published default. The
			// boolean only: the cookie itself never leaves Phoenix.
			if result.CookieIsDefault != nil {
				body["cookie_is_default"] = *result.CookieIsDefault
				if authEnabled && *result.CookieIsDefault && len(result.Nodes) > 1 {
					body["auth_warning"] = authWarningDefaultCookie
				}
			}
			if result.VersionMismatch {
				body["cluster_warning"] = "version mismatch detected across cluster nodes — upgrade all nodes to the same version"
			}
			if result.NodeIdentity != nil && result.NodeIdentity.Drifted {
				remedy := "a self-heal rebind retries automatically (~60s cooldown)"
				if !result.NodeIdentity.SelfHealSupported {
					remedy = "self-heal is unavailable on this boot (distribution was started statically) — restart the container to re-detect the address"
				}
				body["node_identity"] = result.NodeIdentity
				body["node_identity_warning"] = fmt.Sprintf(
					"node identity stale: registered as %s, host is now %s — %s",
					result.NodeIdentity.Registered, result.NodeIdentity.Current, remedy,
				)
			}
			// Nothing answering on our own advertised address means no peer can
			// dial this node, however healthy everything else looks from here.
			if result.Advertised != nil && result.Advertised.Warning != "" {
				body["advertised"] = result.Advertised
				body["advertised_warning"] = result.Advertised.Warning
			}
			if result.Advertised != nil && result.Advertised.LanWarning != "" {
				body["advertised_lan_warning"] = result.Advertised.LanWarning
			}
			// A cluster that is down while its seed hosts are up is the failure
			// that otherwise looks identical to a healthy single node: status ok,
			// cluster_nodes non-empty (this node lists itself), nothing else said.
			if result.SeedStatus != nil && result.SeedStatus.Warning != "" {
				body["seed_status"] = result.SeedStatus
				body["seed_warning"] = result.SeedStatus.Warning
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
}

// loggingMiddleware logs every incoming MCP request with method name, duration,
// and (for tools/call) the tool name. Errors are logged at WARN; everything else
// at DEBUG so that COUNCIL_DEBUG=1 surfaces request traffic without spamming
// production logs.
func loggingMiddleware(logger *slog.Logger) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			start := time.Now()
			toolName := ""
			if method == "tools/call" {
				if p, ok := req.GetParams().(*mcp.CallToolParams); ok && p != nil {
					toolName = p.Name
				}
			}
			res, err := next(ctx, method, req)
			dur := time.Since(start)
			if err != nil {
				logger.Warn("mcp request failed", "method", method, "tool", toolName, "duration_ms", dur.Milliseconds(), "error", err)
			} else if toolName != "" {
				logger.Debug("mcp tool call", "tool", toolName, "duration_ms", dur.Milliseconds())
			} else {
				logger.Debug("mcp request", "method", method, "duration_ms", dur.Milliseconds())
			}
			return res, err
		}
	}
}

func main() {
	backfillEmbeddings := flag.Bool("backfill-embeddings", false,
		"Run a one-shot embedding backfill for any messages/rooms missing a vector, then exit. Requires COUNCIL_OLLAMA_URL. Safe to run against a live server's DB (WAL mode).")
	backupTo := flag.String("backup", "",
		"Write a consistent snapshot of the database to this new file (SQLite VACUUM INTO), then exit. Safe against a running server; in Docker run it inside the container: docker exec council-hub council-hub -backup /data/council-backup.db")
	flag.Parse()

	logLevel := slog.LevelInfo
	if os.Getenv("COUNCIL_DEBUG") == "1" {
		logLevel = slog.LevelDebug
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: logLevel,
	}))

	dbPath := os.Getenv("COUNCIL_DB")
	if dbPath == "" {
		dbPath = "council.db"
	}

	cs, err := council.NewServer(dbPath, logger)
	if err != nil {
		log.Fatalf("Failed to create server: %v", err)
	}
	defer func() { _ = cs.DB.Close() }()

	if *backupTo != "" {
		if err := cs.BackupTo(*backupTo); err != nil {
			log.Fatalf("backup failed: %v", err)
		}
		logger.Info("Backup written", "from", dbPath, "to", *backupTo)
		return
	}

	if warn := council.SharedFSWarning(dbPath); warn != "" {
		logger.Warn(warn)
	}

	// Initialize embedder via Ollama
	if ollamaURL := os.Getenv("COUNCIL_OLLAMA_URL"); ollamaURL != "" {
		embedder := council.NewOllamaEmbedder(ollamaURL, os.Getenv("COUNCIL_EMBED_MODEL"), logger)
		cs.Embedder = embedder
		logger.Info("Semantic search enabled", "provider", "ollama", "url", ollamaURL, "model", embedder.Model)
	} else {
		logger.Info("Semantic search disabled (set COUNCIL_OLLAMA_URL to enable)")
	}

	if *backfillEmbeddings {
		if cs.Embedder == nil {
			log.Fatal("-backfill-embeddings requires COUNCIL_OLLAMA_URL to be set")
		}
		ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer cancel()
		logger.Info("Embedding backfill: coverage before", "db", dbPath)
		cs.LogEmbeddingStatus()
		cs.BackfillEmbeddings(ctx)
		logger.Info("Embedding backfill: coverage after")
		cs.LogEmbeddingStatus()
		return
	}

	phoenixURL := os.Getenv("COUNCIL_PHOENIX_URL")
	if phoenixURL == "" {
		phoenixURL = "http://127.0.0.1:4000"
	}

	// Peer MCP port for cross-node write proxying. Defaults to the port this node
	// serves MCP on (COUNCIL_HTTP_ADDR), or 3001; override with COUNCIL_PEER_MCP_PORT.
	peerMCPPort := os.Getenv("COUNCIL_PEER_MCP_PORT")
	if peerMCPPort == "" {
		peerMCPPort = portFromAddr(os.Getenv("COUNCIL_HTTP_ADDR"))
	}

	reg := &handlers.Registry{
		Server:        cs,
		HTTPClient:    &http.Client{Timeout: 10 * time.Second},
		PhoenixURL:    phoenixURL,
		PeerMCPPort:   peerMCPPort,
		ClusterSecret: os.Getenv("RELEASE_COOKIE"),
	}
	reg.RegisterTools()
	defer reg.StopUsage()
	reg.RegisterResources()

	cs.MCP.AddReceivingMiddleware(loggingMiddleware(logger))

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// Start the Knowledge Linter
	go cs.RunJanitor(ctx)

	// Backfill embeddings on startup + every 10 min (retries if Ollama was down)
	go cs.RunEmbedBackfill(ctx)

	transport := os.Getenv("COUNCIL_TRANSPORT")
	if transport == "" {
		transport = "stdio"
	}

	switch transport {
	case "http", "sse":
		addr := os.Getenv("COUNCIL_HTTP_ADDR")
		if addr == "" {
			addr = ":3001"
		}

		mcpHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
			return cs.MCP
		}, &mcp.StreamableHTTPOptions{
			Logger: logger,
		})

		// Fail closed: a set but too-short token must never mean "run open".
		authToken, err := authTokenFromEnv(os.Getenv("COUNCIL_AUTH_TOKEN"))
		if err != nil {
			log.Fatalf("%v", err)
		}
		var mcpEntry http.Handler = mcpHandler
		if authToken != "" {
			mcpEntry = requireBearer(authToken, newFailureLog(logger), mcpHandler)
		}

		trustedAddr := strings.TrimSpace(os.Getenv("COUNCIL_TRUSTED_ADDR"))
		if err := validateListenAddrs(addr, trustedAddr); err != nil {
			log.Fatalf("%v", err)
		}
		hasTrusted := trustedAddr != ""
		if hasTrusted && authToken == "" {
			logger.Warn("COUNCIL_TRUSTED_ADDR is set while COUNCIL_AUTH_TOKEN is empty: the trusted listener adds nothing while auth is off")
		}

		health := healthHandlerOpts(cs, phoenixURL, reg.HTTPClient, authToken != "", hasTrusted)
		// Same registry and same MCP handler on both listeners: one process, one
		// database. Only the /mcp entry differs.

		// Built-in Tailscale (off until the operator turns it on in the UI). The
		// tailnet gets its own mux with only /mcp and /health: the localhost-only
		// /api/ui/* and cluster routes must never be reachable from it. Callers on
		// the tailnet are checked per request against their Tailscale identity
		// (internal/tailnet/policy.go), not the bearer token.
		tailnetMux := http.NewServeMux()
		tailnetMux.Handle("/mcp", mcpHandler)
		tailnetMux.Handle("/mcp/", mcpHandler)
		tailnetMux.HandleFunc("/health", health)
		tsDir := filepath.Join(filepath.Dir(dbPath), "tailscale")
		tsManager := tailnet.NewManager(
			tailnet.Store{Path: filepath.Join(tsDir, "config.json")},
			tailnet.NewTSNetFactory(filepath.Join(tsDir, "state"), logger),
			tailnetMux, logger)
		tsManager.Start()
		defer tsManager.Stop()
		tailscaleUI := reg.UITailscaleHandler(tsManager)

		mainMux := buildMux(mcpEntry, health, reg)
		mainMux.HandleFunc("/api/ui/tailscale", tailscaleUI)
		servers := []*http.Server{newHTTPServer(addr, mainMux)}
		if hasTrusted {
			trustedMux := buildMux(mcpHandler, health, reg)
			trustedMux.HandleFunc("/api/ui/tailscale", tailscaleUI)
			servers = append(servers, newHTTPServer(trustedAddr, trustedMux))
		}

		// Fail closed: bind everything before serving anything.
		lns, err := bindAll(servers)
		if err != nil {
			log.Fatalf("HTTP listener error: %v", err)
		}
		if authToken != "" {
			logger.Info("MCP token enforced on listener", "addr", addr)
		}
		if hasTrusted {
			logger.Info("trusted listener, no token required: publish this port on loopback only", "addr", trustedAddr)
		}
		logger.Info("Council Hub starting (HTTP)", "db", dbPath, "addr", addr)
		if err := serveAll(ctx, logger, servers, lns); err != nil {
			log.Fatalf("HTTP server error: %v", err)
		}

	default:
		logger.Info("Council Hub starting (stdio)", "db", dbPath)
		if err := cs.MCP.Run(ctx, &mcp.StdioTransport{}); err != nil {
			if err.Error() != "EOF" {
				log.Fatalf("Server error: %v", err)
			}
		}
	}

	fmt.Println()
	logger.Info("Council Hub shutdown")
}
