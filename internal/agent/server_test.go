package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLoopbackMCP(t *testing.T) {
	s, _, _ := toolIndex(t)
	token := strings.Repeat("a", 32)
	srv, err := listen(s, token, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	host := srv.http.Addr
	if !srv.Active() || !strings.HasPrefix(host, "127.0.0.1:") {
		t.Fatal("no loopback listener", host)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	endpoint := "http://" + host + "/mcp"
	const body = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"index_status","arguments":{}}}`
	for _, tc := range []struct {
		name, auth, origin, host string
		status                   int
	}{
		{"missing token", "", "", host, http.StatusUnauthorized},
		{"wrong token", "Bearer " + strings.Repeat("b", 32), "", host, http.StatusUnauthorized},
		{"wrong origin", "Bearer " + token, "https://example.invalid", host, http.StatusForbidden},
		{"wrong host", "Bearer " + token, "", "example.invalid", http.StatusForbidden},
		{"client", "Bearer " + token, "", host, http.StatusOK},
		{"same origin", "Bearer " + token, "http://" + host, host, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			r.Host = tc.host
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			r.Header.Set("MCP-Protocol-Version", "2025-11-25")
			if tc.auth != "" {
				r.Header.Set("Authorization", tc.auth)
			}
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			resp, err := client.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Fatal(resp.Status)
			}
			if !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
				t.Fatal("MCP responses must not be cached")
			}
			if tc.status == http.StatusUnauthorized && !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer ") {
				t.Fatal("missing Bearer challenge")
			}
			if tc.status == http.StatusOK {
				var rpc struct {
					ID     int
					Result struct{ StructuredContent indexStatus }
				}
				if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil || rpc.ID != 1 || rpc.Result.StructuredContent.Ready != 1 {
					t.Fatal("index_status failed", rpc, err)
				}
			}
		})
	}
	srv.Close()
	if srv.Active() || srv.Requests() != 2 {
		t.Fatal("unexpected listener state", srv.Active(), srv.Requests())
	}
	if resp, err := client.Get(endpoint); err == nil {
		resp.Body.Close()
		t.Fatal("listener still accepts connections")
	}
}

func TestMCPConcurrencyLimit(t *testing.T) {
	var srv Server
	entered, release := make(chan struct{}, 2), make(chan struct{})
	handler := srv.handler(address, "test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	call := func() *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, URL, nil)
		r.Header.Set("Authorization", "Bearer test")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	done := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { done <- call() }()
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("expected two in-flight requests")
		}
	}
	third := call()
	close(release)
	if third.Code != http.StatusTooManyRequests || third.Header().Get("Retry-After") == "" {
		t.Fatal("expected back pressure", third.Code)
	}
	for range 2 {
		if (<-done).Code != http.StatusNoContent {
			t.Fatal("in-flight request failed")
		}
	}
	if call().Code != http.StatusNoContent || srv.Requests() != 3 {
		t.Fatal("request slot was not released")
	}
}
