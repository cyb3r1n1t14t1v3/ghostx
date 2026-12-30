// Package clashapi implements a mihomo/Clash-compatible REST+WebSocket API
// shim on top of the ghostx daemon so MetaCubeXD (and other Clash dashboards)
// can drive ghostx sessions. It reuses the same daemon.Manager and
// store.Store the webui uses; no business logic is duplicated.
//
// Endpoints (all guarded by the daemon token via "Authorization: Bearer",
// ?token= or ?secret=):
//
//	GET    /version
//	GET    /configs            PATCH /configs   PUT /configs
//	GET    /proxies            GET /proxies/{name}   PUT /proxies/{name}
//	GET    /connections        DELETE /connections   DELETE /connections/{id}
//	GET    /traffic            (WebSocket, {"up":N,"down":N} every second)
//	GET    /logs               (WebSocket, JSON log frames)
//	GET    /rules
package clashapi

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/config"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/proxyacct"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
	"github.com/gorilla/websocket"
)

// Version is the mihomo version string reported by /version.
const Version = "v1.18.0-ghostx"

// groupName is the name of the single selector group exposed to dashboards.
const groupName = "ghostx"

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

// Backend serves the Clash API from live daemon state.
type Backend struct {
	mgr   *daemon.Manager
	st    *store.Store
	cfg   *config.File
	dir   string
	token string

	mu       sync.Mutex
	selected map[string]string // profile -> server name chosen via PUT
}

// New creates a Clash API backend. An empty token disables auth (matching
// webui behavior).
func New(mgr *daemon.Manager, st *store.Store, cfg *config.File, dir, token string) *Backend {
	return &Backend{mgr: mgr, st: st, cfg: cfg, dir: dir, token: token, selected: map[string]string{}}
}

// Register mounts the Clash routes on mux. Patterns are method-qualified so
// they never collide with the webui's /api/* routes or its "/" static
// catch-all (Go 1.22 ServeMux precedence rules).
func (b *Backend) Register(mux *http.ServeMux) {
	wrap := func(h http.HandlerFunc) http.Handler { return b.authorize(h) }
	mux.Handle("GET /version", wrap(b.version))
	mux.Handle("GET /configs", wrap(b.getConfigs))
	mux.Handle("PATCH /configs", wrap(b.patchConfigs))
	mux.Handle("PUT /configs", wrap(b.patchConfigs))
	mux.Handle("GET /proxies", wrap(b.getProxies))
	mux.Handle("GET /proxies/{name}", wrap(b.getProxy))
	mux.Handle("PUT /proxies/{name}", wrap(b.putProxy))
	mux.Handle("GET /connections", wrap(b.connections))
	mux.Handle("DELETE /connections", wrap(b.noop))
	mux.Handle("DELETE /connections/{id}", wrap(b.noop))
	mux.Handle("GET /traffic", wrap(b.traffic))
	mux.Handle("GET /logs", wrap(b.logs))
	mux.Handle("GET /rules", wrap(b.rules))
}

func (b *Backend) authorize(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b.token == "" {
			next(w, r)
			return
		}
		got := ""
		if h := r.Header.Get("Authorization"); h != "" {
			const prefix = "Bearer "
			if len(h) > len(prefix) && h[:len(prefix)] == prefix {
				got = h[len(prefix):]
			}
		}
		if got == "" {
			got = r.URL.Query().Get("token")
		}
		if got == "" {
			got = r.URL.Query().Get("secret")
		}
		if got != b.token {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Unauthorized"})
			return
		}
		next(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (b *Backend) version(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"version": Version})
}

func (b *Backend) getConfigs(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"mixed-port": b.cfg.Connect.SocksPort,
		"allow-lan":  false,
		"mode":       "global",
		"log-level":  "info",
		"secret":     b.token,
	})
}

// patchConfigs accepts config pushes and no-ops (ghostx mode is chosen at
// session start, not live); it never errors so dashboards stay happy.
func (b *Backend) patchConfigs(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *Backend) noop(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

// proxyEntry is one proxy as reported to Clash clients.
type proxyEntry struct {
	Type    string        `json:"type"`
	All     []string      `json:"all,omitempty"`
	Now     string        `json:"now,omitempty"`
	History []historyItem `json:"history"`
}

type historyItem struct {
	Time  string `json:"time"`
	Delay int    `json:"delay"`
}

type proxiesResp struct {
	Proxies map[string]proxyEntry `json:"proxies"`
}

// clashType maps a ghostx link protocol to the type name Clash expects.
func clashType(proto string) string {
	switch proto {
	case "vless":
		return "Vless"
	case "vmess":
		return "Vmess"
	case "trojan":
		return "Trojan"
	case "shadowsocks":
		return "Shadowsocks"
	case "hysteria2":
		return "Hysteria2"
	default:
		if proto == "" {
			return "Unknown"
		}
		return strings.ToUpper(proto[:1]) + proto[1:]
	}
}

// clashServer is one profile server renamed for Clash display.
type clashServer struct {
	name     string
	protocol string
}

// serverList returns the active profile's servers with de-duplicated display
// names (duplicates get a "#2" style suffix).
func (b *Backend) serverList(profile string) []clashServer {
	sub, ok := b.st.Find(profile)
	if !ok {
		return nil
	}
	var out []clashServer
	seen := map[string]int{}
	for _, s := range sub.Servers() {
		if s.Tag == "" {
			continue
		}
		name := s.Tag
		if n, dup := seen[name]; dup {
			seen[name] = n + 1
			name += "#" + strconv.Itoa(n+1)
		} else {
			seen[name] = 1
		}
		out = append(out, clashServer{name: name, protocol: s.Protocol})
	}
	return out
}

func (b *Backend) selectedServer(profile string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.selected[profile]
}

// buildProxies assembles the proxy map from the active profile's servers plus
// a single "ghostx" selector group with DIRECT/REJECT options.
func (b *Backend) buildProxies() proxiesResp {
	profile := b.st.Active()
	servers := b.serverList(profile)

	out := proxiesResp{Proxies: map[string]proxyEntry{}}
	names := make([]string, 0, len(servers))
	for _, s := range servers {
		out.Proxies[s.name] = proxyEntry{Type: clashType(s.protocol), History: []historyItem{}}
		names = append(names, s.name)
	}

	now := b.selectedServer(profile)
	if st := b.mgr.Status(); st.State == daemon.StateRunning && st.Server != "" {
		now = st.Server
	}
	if now == "" && len(names) > 0 {
		now = names[0]
	}
	all := append(append([]string{}, names...), "DIRECT", "REJECT")
	out.Proxies[groupName] = proxyEntry{Type: "Selector", All: all, Now: now, History: []historyItem{}}
	return out
}

func (b *Backend) getProxies(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, b.buildProxies())
}

func (b *Backend) getProxy(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	resp := b.buildProxies()
	if p, ok := resp.Proxies[name]; ok {
		writeJSON(w, http.StatusOK, p)
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"message": "Proxy not found"})
}

// putProxy switches the selector. If a session is running it is restarted on
// the chosen server (ghostx has no in-session server switch); otherwise the
// choice is stored for the next start. DIRECT/REJECT are accepted as no-ops.
func (b *Backend) putProxy(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var body struct {
		Name string `json:"name"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = r.Body.Close()
	}
	if body.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "missing name"})
		return
	}

	resp := b.buildProxies()
	if name != groupName {
		if _, ok := resp.Proxies[name]; !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "Proxy not found"})
			return
		}
	}
	if body.Name == "DIRECT" || body.Name == "REJECT" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if _, ok := resp.Proxies[body.Name]; !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Proxy not found"})
		return
	}

	profile := b.st.Active()
	b.mu.Lock()
	b.selected[profile] = body.Name
	b.mu.Unlock()

	if st := b.mgr.Status(); st.State == daemon.StateRunning {
		mode := st.Mode
		_ = b.mgr.Stop()
		if err := b.mgr.Start(r.Context(), daemon.StartOpts{Profile: profile, Server: body.Name, Mode: mode}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

type clashConn struct {
	ID       string        `json:"id"`
	Metadata clashMetadata `json:"metadata"`
	Upload   int64         `json:"upload"`
	Download int64         `json:"download"`
	Start    time.Time     `json:"start"`
	Chains   []string      `json:"chains"`
}

type clashMetadata struct {
	Network string `json:"network"`
	Type    string `json:"type"`
	Process string `json:"process,omitempty"`
	Host    string `json:"host,omitempty"`
	Domain  string `json:"domain,omitempty"`
}

type connectionsResp struct {
	DownloadTotal int64       `json:"downloadTotal"`
	UploadTotal   int64       `json:"uploadTotal"`
	Connections   []clashConn `json:"connections"`
}

func clashConnOf(c proxyacct.ConnInfo) clashConn {
	host := c.Target
	if h, _, err := net.SplitHostPort(c.Target); err == nil {
		host = h
	}
	return clashConn{
		ID: strconv.FormatUint(c.ID, 10),
		Metadata: clashMetadata{
			Network: "tcp",
			Type:    "HTTP",
			Process: c.Process,
			Host:    host,
			Domain:  host,
		},
		Upload:   c.Upload,
		Download: c.Download,
		Start:    c.Start,
		Chains:   []string{groupName},
	}
}

func (b *Backend) connections(w http.ResponseWriter, _ *http.Request) {
	tr := b.mgr.Tracker()
	up, down := tr.Totals()
	resp := connectionsResp{DownloadTotal: down, UploadTotal: up, Connections: []clashConn{}}
	live, recent := tr.Live(), tr.Recent()
	for _, c := range live {
		resp.Connections = append(resp.Connections, clashConnOf(c))
	}
	for _, c := range recent {
		resp.Connections = append(resp.Connections, clashConnOf(c))
	}
	writeJSON(w, http.StatusOK, resp)
}

type trafficFrame struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// traffic streams {"up":N,"down":N} once per second over WebSocket, computed
// as per-second deltas of the tracker's cumulative totals.
func (b *Backend) traffic(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	tr := b.mgr.Tracker()
	prevUp, prevDown := tr.Totals()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		up, down := tr.Totals()
		f := trafficFrame{Up: up - prevUp, Down: down - prevDown}
		prevUp, prevDown = up, down
		if err := conn.WriteJSON(f); err != nil {
			return
		}
		select {
		case <-done:
			return
		case <-ticker.C:
		}
	}
}

type logFrame struct {
	Type    string `json:"type"`
	Payload string `json:"payload"`
}

// logs streams daemon log lines over WebSocket: the tail of ghostx.log on
// connect, then new lines as they appear, with periodic keepalive pings.
func (b *Backend) logs(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	_ = conn.WriteJSON(logFrame{Type: "info", Payload: "ghostx daemon log (Clash API shim " + Version + ")"})

	var offset int64
	f, err := os.Open(filepath.Join(b.dir, "ghostx.log"))
	if err == nil {
		defer f.Close()
		if info, err := f.Stat(); err == nil {
			start := info.Size() - 4096
			if start < 0 {
				start = 0
			}
			if _, err := f.Seek(start, io.SeekStart); err == nil {
				offset = start
				for _, line := range drainLines(f) {
					_ = conn.WriteJSON(logFrame{Type: "info", Payload: line})
				}
				offset, _ = f.Seek(0, io.SeekCurrent)
			}
		}
	}

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-done:
			return
		case <-ping.C:
			_ = conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
		case <-ticker.C:
			if f == nil {
				continue
			}
			info, err := f.Stat()
			if err != nil {
				continue
			}
			if info.Size() < offset {
				// File truncated/rotated; re-read from the start.
				if _, err := f.Seek(0, io.SeekStart); err == nil {
					offset = 0
				}
			}
			if _, err := f.Seek(offset, io.SeekStart); err != nil {
				continue
			}
			for _, line := range drainLines(f) {
				if err := conn.WriteJSON(logFrame{Type: "info", Payload: line}); err != nil {
					return
				}
			}
			offset, _ = f.Seek(0, io.SeekCurrent)
		}
	}
}

// drainLines reads all complete lines from the current file offset.
func drainLines(f *os.File) []string {
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out
}

func (b *Backend) rules(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"rules": []string{}})
}
