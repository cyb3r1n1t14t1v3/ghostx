// Package webui serves the ghostx web dashboard: an embedded single-page
// frontend plus a JSON and WebSocket API layered over the daemon manager.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/clashapi"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/config"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
)

//go:embed webdist/*
var webFS embed.FS

//go:embed all:metacubexd
var metaFS embed.FS

// WebVersion is the web UI / API version reported by /api/status.
const WebVersion = "1.0.0"

// Options configures the web server.
type Options struct {
	// Addr is the listen address; empty means 127.0.0.1:8080.
	Addr string
	// Token guards every /api/* route via "Authorization: Bearer <token>" or
	// the ?token= query parameter. An empty Token disables auth entirely.
	Token string
}

// Server serves the dashboard frontend and the JSON/WS API.
type Server struct {
	mgr  *daemon.Manager
	st   *store.Store
	cfg  *config.File
	dir  string
	opts Options
}

// New creates a web server wired to the daemon manager, subscription store,
// config file and config directory. dir is used for routing rules and the log
// file; the caller must keep these alive for the server's lifetime.
func New(mgr *daemon.Manager, st *store.Store, cfg *config.File, dir string, opts Options) (*Server, error) {
	if opts.Addr == "" {
		opts.Addr = "127.0.0.1:8080"
	}
	return &Server{mgr: mgr, st: st, cfg: cfg, dir: dir, opts: opts}, nil
}

// Addr returns the configured listen address.
func (s *Server) Addr() string { return s.opts.Addr }

// Handler returns the fully routed HTTP handler (auth + API + static files).
// Exposed for tests and for embedding in another server.
//
// Route layout:
//   - /api/*            ghostx JSON/WS API (token auth)
//   - /version, /proxies, /connections, ...  mihomo/Clash-compatible API
//     (internal/clashapi; own token auth via Bearer header or ?token=/?secret=)
//   - /                 MetaCubeXD dashboard (embedded dist)
//   - /classic/         the original ghostx SPA
func (s *Server) Handler() http.Handler {
	api := &apiServer{mgr: s.mgr, st: s.st, cfg: s.cfg, dir: s.dir}
	mux := http.NewServeMux()
	api.register(mux)

	clashapi.New(s.mgr, s.st, s.cfg, s.dir, s.opts.Token).Register(mux)

	classic, err := fs.Sub(webFS, "webdist")
	if err != nil {
		// unreachable: webdist is embedded at compile time
		panic(err)
	}
	mux.Handle("/classic/", http.StripPrefix("/classic/", http.FileServerFS(classic)))
	mux.HandleFunc("/classic", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/classic/", http.StatusMovedPermanently)
	})

	meta, err := fs.Sub(metaFS, "metacubexd")
	if err != nil {
		// unreachable: metacubexd is embedded at compile time
		panic(err)
	}
	metaServer := http.FileServerFS(meta)
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.ServeFileFS(w, r, meta, "index.html")
			return
		}
		metaServer.ServeHTTP(w, r)
	}))

	return s.authorize(mux)
}

// ListenAndServe blocks serving on the configured address.
func (s *Server) ListenAndServe() error {
	srv := &http.Server{Addr: s.opts.Addr, Handler: s.Handler()}
	return srv.ListenAndServe()
}

// authorize enforces the bearer token on every /api/* route.
func (s *Server) authorize(next http.Handler) http.Handler {
	token := s.opts.Token
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token == "" || !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		got := r.URL.Query().Get("token")
		if h := r.Header.Get("Authorization"); h != "" {
			const prefix = "Bearer "
			if len(h) > len(prefix) && h[:len(prefix)] == prefix {
				got = h[len(prefix):]
			}
		}
		if got != token {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
}
