package webui

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/apps"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/config"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/proxyacct"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/routing"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
)

type apiServer struct {
	mgr *daemon.Manager
	st  *store.Store
	cfg *config.File
	dir string
}

func (a *apiServer) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/status", a.status)
	mux.HandleFunc("POST /api/start", a.start)
	mux.HandleFunc("POST /api/stop", a.stop)
	mux.HandleFunc("GET /api/profiles", a.profiles)
	mux.HandleFunc("POST /api/profiles/active", a.setActive)
	mux.HandleFunc("POST /api/profiles/add", a.addProfile)
	mux.HandleFunc("POST /api/profiles/refresh", a.refreshProfile)
	mux.HandleFunc("GET /api/servers", a.servers)
	mux.HandleFunc("GET /api/connections", a.connections)
	mux.HandleFunc("GET /api/traffic", a.traffic)
	mux.HandleFunc("GET /api/rules", a.getRules)
	mux.HandleFunc("PUT /api/rules", a.putRules)
	mux.HandleFunc("GET /api/apps", a.listApps)
	mux.HandleFunc("GET /api/totals", a.totals)
	mux.HandleFunc("GET /api/logs", a.logs)
	mux.HandleFunc("GET /api/ws", a.ws)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeBody(r *http.Request, v any) error {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(v)
}

type statusResp struct {
	daemon.Status
	WebVersion string `json:"webVersion"`
}

func (a *apiServer) status(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, statusResp{Status: a.mgr.Status(), WebVersion: WebVersion})
}

type startReq struct {
	Profile string `json:"profile"`
	Server  string `json:"server"`
	Mode    string `json:"mode"`
}

func (a *apiServer) start(w http.ResponseWriter, r *http.Request) {
	var req startReq
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeBody(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	} else {
		r.Body.Close()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if err := a.mgr.Start(ctx, daemon.StartOpts{Profile: req.Profile, Server: req.Server, Mode: req.Mode}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, statusResp{Status: a.mgr.Status(), WebVersion: WebVersion})
}

func (a *apiServer) stop(w http.ResponseWriter, _ *http.Request) {
	if err := a.mgr.Stop(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, statusResp{Status: a.mgr.Status(), WebVersion: WebVersion})
}

type profileInfo struct {
	Name         string `json:"name"`
	Title        string `json:"title,omitempty"`
	URL          string `json:"url"`
	Active       bool   `json:"active"`
	ServersCount int    `json:"serversCount"`
	UpdatedAt    string `json:"updatedAt,omitempty"`
	UserInfo     *struct {
		Upload    int64  `json:"upload"`
		Download  int64  `json:"download"`
		Total     int64  `json:"total"`
		Expire    string `json:"expire,omitempty"`
		Remaining int64  `json:"remaining"`
	} `json:"userInfo,omitempty"`
}

func (a *apiServer) profiles(w http.ResponseWriter, _ *http.Request) {
	active := a.st.Active()
	out := make([]profileInfo, 0, len(a.st.Subscriptions()))
	for _, e := range a.st.Subscriptions() {
		p := profileInfo{
			Name:         e.Name,
			Title:        e.Title,
			URL:          e.URL,
			Active:       e.Name == active,
			ServersCount: len(e.Servers()),
			UpdatedAt:    e.UpdatedAt,
		}
		if e.UserInfo != nil {
			p.UserInfo = &struct {
				Upload    int64  `json:"upload"`
				Download  int64  `json:"download"`
				Total     int64  `json:"total"`
				Expire    string `json:"expire,omitempty"`
				Remaining int64  `json:"remaining"`
			}{
				Upload:    e.UserInfo.Upload,
				Download:  e.UserInfo.Download,
				Total:     e.UserInfo.Total,
				Remaining: e.UserInfo.Remaining(),
			}
			if !e.UserInfo.Expire.IsZero() {
				p.UserInfo.Expire = e.UserInfo.Expire.Format(time.RFC3339)
			}
		}
		out = append(out, p)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *apiServer) setActive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeBody(r, &req); err != nil || req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing name"})
		return
	}
	if err := a.st.SetActive(req.Name); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *apiServer) addProfile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL  string `json:"url"`
		Name string `json:"name"`
	}
	if err := decodeBody(r, &req); err != nil || req.URL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing url"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "sub" + strconv.Itoa(len(a.st.Subscriptions())+1)
	}
	if _, ok := a.st.Find(name); ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "subscription " + name + " already exists"})
		return
	}
	if err := a.st.Upsert(store.SubEntry{Name: name, URL: req.URL}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := a.mgr.RefreshSubscription(name); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name})
}

func (a *apiServer) refreshProfile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeBody(r, &req); err != nil || req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing name"})
		return
	}
	if err := a.mgr.RefreshSubscription(req.Name); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type serverInfo struct {
	Index    int    `json:"index"`
	Tag      string `json:"tag"`
	Protocol string `json:"protocol"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
}

func (a *apiServer) servers(w http.ResponseWriter, r *http.Request) {
	prof := r.URL.Query().Get("profile")
	if prof == "" {
		prof = a.st.Active()
	}
	sub, ok := a.st.Find(prof)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription not found"})
		return
	}
	servers := sub.Servers()
	out := make([]serverInfo, 0, len(servers))
	for i, s := range servers {
		out = append(out, serverInfo{Index: i + 1, Tag: s.Tag, Protocol: s.Protocol, Address: s.Address, Port: s.Port})
	}
	writeJSON(w, http.StatusOK, out)
}

type connectionsResp struct {
	Live   []proxyacct.ConnInfo `json:"live"`
	Recent []proxyacct.ConnInfo `json:"recent"`
}

func (a *apiServer) connections(w http.ResponseWriter, _ *http.Request) {
	tr := a.mgr.Tracker()
	live, recent := tr.Live(), tr.Recent()
	if live == nil {
		live = []proxyacct.ConnInfo{}
	}
	if recent == nil {
		recent = []proxyacct.ConnInfo{}
	}
	writeJSON(w, http.StatusOK, connectionsResp{Live: live, Recent: recent})
}

type sampleResp struct {
	T    time.Time `json:"t"`
	Up   float64   `json:"up"`
	Down float64   `json:"down"`
}

func (a *apiServer) traffic(w http.ResponseWriter, r *http.Request) {
	win := 5 * time.Minute
	switch r.URL.Query().Get("window") {
	case "":
	case "5m":
		win = 5 * time.Minute
	case "1h":
		win = time.Hour
	case "24h":
		win = 24 * time.Hour
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "window must be 5m, 1h or 24h"})
		return
	}
	samples := a.mgr.History().Window(win)
	out := make([]sampleResp, 0, len(samples))
	for _, s := range samples {
		out = append(out, sampleResp{T: s.T, Up: s.UpRate, Down: s.DownRate})
	}
	writeJSON(w, http.StatusOK, map[string]any{"samples": out})
}

func (a *apiServer) rulesProfile(r *http.Request) string {
	if p := r.URL.Query().Get("profile"); p != "" {
		return p
	}
	if p := a.st.Active(); p != "" {
		return p
	}
	return "default"
}

func (a *apiServer) getRules(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, daemon.LoadRules(a.dir, a.rulesProfile(r)))
}

func (a *apiServer) putRules(w http.ResponseWriter, r *http.Request) {
	var rules routing.Rules
	if err := decodeBody(r, &rules); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := rules.Normalize(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	prof := a.rulesProfile(r)
	if err := daemon.SaveRules(a.dir, prof, rules); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

func (a *apiServer) listApps(w http.ResponseWriter, _ *http.Request) {
	procs, err := apps.List()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	unique := apps.UniqueApps(procs)
	if unique == nil {
		unique = []apps.Process{}
	}
	writeJSON(w, http.StatusOK, unique)
}

func (a *apiServer) totals(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.mgr.Totals().Snapshot())
}

func (a *apiServer) logs(w http.ResponseWriter, r *http.Request) {
	n := 100
	if v := r.URL.Query().Get("tail"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 {
			n = p
		}
	}
	lines := tailFile(filepath.Join(a.dir, "ghostx.log"), n)
	if lines == nil {
		lines = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
}

func tailFile(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var all []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		all = append(all, sc.Text())
	}
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return all
}
