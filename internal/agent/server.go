// Package agent exposes read-only MCP tools from a running desktop instance.
package agent

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/wlyzqm/SuSearch/internal/catalog"
)

const address = "127.0.0.1:17326"
const URL = "http://" + address + "/mcp"

type Server struct {
	http   *http.Server
	active atomic.Bool
	calls  atomic.Uint64
}

// Listen before reporting success to the settings screen. Never switch ports
// behind a client's back or fall back to listening on all interfaces.
func Start(s *catalog.Service, token string) (*Server, error) {
	return listen(s, token, address)
}

func listen(s *catalog.Service, token, addr string) (*Server, error) {
	if len(token) < 32 {
		return nil, errors.New("MCP 访问令牌无效")
	}
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		return nil, errors.New("MCP 启动失败，请检查本机端口 17326 是否被占用")
	}
	server := &Server{}
	host := ln.Addr().String()
	server.http = &http.Server{
		Addr:              host,
		Handler:           server.handler(host, token, tools(s)),
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 15 * time.Second,
		IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
		BaseContext: func(net.Listener) context.Context { return s.Context() },
	}
	server.active.Store(true)
	go func() {
		defer server.active.Store(false)
		server.http.Serve(ln)
	}()
	return server, nil
}

func (s *Server) handler(host, token string, next http.Handler) http.Handler {
	// Reserve database connections for the desktop and the indexing writer.
	slots := make(chan struct{}, 2)
	bearer := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path != "/mcp" || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		origins := r.Header.Values("Origin")
		if r.Host != host || len(origins) > 1 || len(origins) == 1 && origins[0] != "http://"+host {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 || subtle.ConstantTimeCompare([]byte(auth[0]), bearer) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="SuSearch"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		s.calls.Add(1)
		next.ServeHTTP(privateResponse{w}, r.WithContext(ctx))
	})
}

// The streamable transport sets its own cache policy before writing JSON.
// Don't allow clients or intermediaries to cache document contents.
type privateResponse struct{ http.ResponseWriter }

func (w privateResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w privateResponse) WriteHeader(code int) {
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.ResponseWriter.WriteHeader(code)
}
func (w privateResponse) Write(p []byte) (int, error) {
	w.Header().Set("Cache-Control", "no-store, no-transform")
	return w.ResponseWriter.Write(p)
}

func (s *Server) Active() bool { return s != nil && s.active.Load() }
func (s *Server) Requests() uint64 {
	if s == nil {
		return 0
	}
	return s.calls.Load()
}
func (s *Server) Close() {
	if s != nil {
		s.active.Store(false)
		_ = s.http.Close()
	}
}
