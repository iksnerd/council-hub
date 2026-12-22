package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestInternalStatusHandlerResponses(t *testing.T) {
	owner := setupHandlerTest(t)
	owner.ClusterSecret = "s3"
	mustCreateRoom(t, owner.Server, "far")

	const jsonType = "application/json"
	const textType = "text/plain; charset=utf-8"
	for _, tc := range []struct {
		name, method, secret, body string
		wantCode                   int
		wantType, wantBody         string
	}{
		{"not a POST", http.MethodGet, "s3", "", http.StatusMethodNotAllowed, textType, "method not allowed\n"},
		{"wrong secret", http.MethodPost, "nope", `{}`, http.StatusForbidden, textType, "forbidden\n"},
		{"bad JSON", http.MethodPost, "s3", `{`, http.StatusBadRequest, textType, "bad request\n"},
		{"missing fields", http.MethodPost, "s3", `{"room_id":"far"}`, http.StatusOK, jsonType,
			`{"room_id":"","status":"","error":"room_id and status are required"}` + "\n"},
		{"invalid status", http.MethodPost, "s3", `{"room_id":"far","status":"gone"}`, http.StatusOK, jsonType,
			`{"room_id":"","status":"","error":"invalid status 'gone'"}` + "\n"},
		{"applied", http.MethodPost, "s3", `{"room_id":"far","status":"resolved"}`, http.StatusOK, jsonType,
			`{"room_id":"far","status":"resolved","error":""}` + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, internalStatusPath, strings.NewReader(tc.body))
			req.Header.Set(clusterSecretHeader, tc.secret)
			rec := httptest.NewRecorder()
			owner.InternalStatusHandler().ServeHTTP(rec, req)
			if rec.Code != tc.wantCode || rec.Header().Get("Content-Type") != tc.wantType || rec.Body.String() != tc.wantBody {
				t.Errorf("got %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
			}
		})
	}

	room, err := owner.Server.GetRoom("far")
	if err != nil || room.Status != "resolved" {
		t.Errorf("status should have landed: %+v, %v", room, err)
	}
}

func TestProxyStatusUpdate(t *testing.T) {
	const node = "council_hub@127.0.0.1"
	for _, tc := range []struct {
		name     string
		code     int
		reply    string
		wantErr  string
		isPrefix bool
	}{
		{name: "applied", code: http.StatusOK, reply: `{"room_id":"far","status":"resolved","error":""}`},
		{name: "owner error", code: http.StatusOK, reply: `{"error":"disk is full"}`,
			wantErr: "owner node " + node + ": disk is full"},
		{name: "old peer", code: http.StatusNotFound, reply: "404 page not found\n",
			wantErr: "owner node " + node + " returned 404: 404 page not found"},
		{name: "not JSON", code: http.StatusOK, reply: "<html>", wantErr: "decode owner response: ", isPrefix: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				body, _ := io.ReadAll(req.Body)
				if req.Method != http.MethodPost || req.URL.Path != "/api/internal/signal_status" ||
					req.Header.Get("Content-Type") != "application/json" ||
					req.Header.Get("X-Council-Cluster-Secret") != "s3" ||
					string(body) != `{"room_id":"far","status":"resolved"}` {
					t.Errorf("unexpected request: %s %s %v %s", req.Method, req.URL.Path, req.Header, body)
				}
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(tc.reply))
			}))
			defer srv.Close()
			u, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			caller := &Registry{HTTPClient: srv.Client(), ClusterSecret: "s3", PeerMCPPort: u.Port()}

			err = caller.proxyStatusUpdate(node, "far", "resolved")
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tc.wantErr && !(tc.isPrefix && strings.HasPrefix(got, tc.wantErr)) {
				t.Errorf("error = %q, want %q", got, tc.wantErr)
			}
		})
	}

	t.Run("unreachable", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		u, err := url.Parse(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		srv.Close()
		caller := &Registry{HTTPClient: &http.Client{}, ClusterSecret: "s3", PeerMCPPort: u.Port()}
		err = caller.proxyStatusUpdate(node, "far", "resolved")
		if err == nil || !strings.HasPrefix(err.Error(), "proxy to "+node+": ") {
			t.Errorf("error = %v", err)
		}
	})
}
