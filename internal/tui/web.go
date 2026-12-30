package tui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/config"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/webui"
)

// webStarter implements WebStarter by serving the embedded webui package over
// an http.Server owned here. webui.Server itself has no Shutdown method, but
// it exposes Handler() for embedding, so this wrapper binds the listener
// itself: that yields the real bound address, graceful port-in-use errors and
// a clean stop. Token handling mirrors internal/cli/serve.go: cfg.Web.Token
// when set, otherwise a random token generated and saved to config.yaml.
type webStarter struct {
	mgr *daemon.Manager
	st  *store.Store
	cfg *config.File
	dir string

	mu      sync.Mutex
	srv     *http.Server
	ln      net.Listener
	addr    string
	running bool
}

// newWebStarter wires a web starter to the components the TUI already holds.
func newWebStarter(mgr *daemon.Manager, st *store.Store, cfg *config.File, dir string) *webStarter {
	return &webStarter{mgr: mgr, st: st, cfg: cfg, dir: dir}
}

// listenAddr resolves the listen address from the config and the requested
// port. cfg.Web.Addr (host only, may be empty) wins over the default host;
// the port comes from the argument, then cfg.Web.Port, then 8080.
func listenAddr(cfg *config.File, port int) string {
	host := cfg.Web.Addr
	if host == "" {
		host = "127.0.0.1"
	}
	if port <= 0 {
		port = cfg.Web.Port
	}
	if port <= 0 {
		port = 8080
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// webToken returns the API token, generating and persisting one when empty.
func (w *webStarter) webToken() string {
	if w.cfg.Web.Token != "" {
		return w.cfg.Web.Token
	}
	tok := randomToken()
	w.cfg.Web.Token = tok
	_ = w.cfg.Save(w.dir)
	return tok
}

func randomToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// StartWeb lazily starts the web UI and returns the bound address. Calling it
// while already running is a no-op that returns the current address.
func (w *webStarter) StartWeb(port int) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running {
		return w.addr, nil
	}
	addr := listenAddr(w.cfg, port)
	ws, err := webui.New(w.mgr, w.st, w.cfg, w.dir, webui.Options{
		Addr:  addr,
		Token: w.webToken(),
	})
	if err != nil {
		return "", fmt.Errorf("web ui: %w", err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err // includes "address already in use"
	}
	srv := &http.Server{Handler: ws.Handler()}
	// Serve errors after Shutdown (http.ErrServerClosed) are expected.
	go func() { _ = srv.Serve(ln) }()
	w.srv, w.ln, w.addr, w.running = srv, ln, ln.Addr().String(), true
	return w.addr, nil
}

// StopWeb shuts the web server down. It is safe to call when not running.
func (w *webStarter) StopWeb() {
	w.mu.Lock()
	srv := w.srv
	w.srv, w.ln, w.addr, w.running = nil, nil, "", false
	w.mu.Unlock()
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

// Addr returns the current bound address, or "" when stopped.
func (w *webStarter) Addr() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.addr
}
