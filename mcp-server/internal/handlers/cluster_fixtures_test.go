package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// clusterRegistry is a registry that only talks to the Phoenix at phoenixURL.
func clusterRegistry(phoenixURL string, timeout time.Duration) *Registry {
	return &Registry{HTTPClient: &http.Client{Timeout: timeout}, PhoenixURL: phoenixURL}
}

// phoenixServing fakes a Phoenix that answers every request with the same
// results and warnings.
func phoenixServing(t *testing.T, results any, warnings ...string) *httptest.Server {
	t.Helper()
	if warnings == nil {
		warnings = []string{}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results, "warnings": warnings})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// wirePeer serves mux as both Phoenix and the peer's internal MCP endpoints and
// points caller at it.
func wirePeer(t *testing.T, caller *Registry, mux *http.ServeMux) {
	t.Helper()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	caller.PhoenixURL = srv.URL
	caller.HTTPClient = srv.Client()
	caller.PeerMCPPort = u.Port()
}
