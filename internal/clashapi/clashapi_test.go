package clashapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/config"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
	"github.com/gorilla/websocket"
)

func newTestBackend(t *testing.T, token string) (*httptest.Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	cfg := config.Default()
	mgr, err := daemon.Open(dir, st, cfg)
	if err != nil {
		t.Fatalf("daemon.Open: %v", err)
	}
	if err := st.Upsert(store.SubEntry{
		Name: "one", URL: "https://example.com/a",
		Links: []string{
			"vless://11111111-1111-1111-1111-111111111111@example.net:443?sni=example.net#server%20one",
			"ss://YWVzLTI1Ni1nY206cGFzc3dvcmQ@example.org:8388#server%20two",
		},
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	mux := http.NewServeMux()
	New(mgr, st, cfg, dir, token).Register(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, st
}

func TestClashAuth(t *testing.T) {
	ts, _ := newTestBackend(t, "s3cret")
	base := ts.URL + "/version"

	res, err := http.Get(base)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("missing token: status = %d, want 401", res.StatusCode)
	}

	req, _ := http.NewRequest("GET", base, nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("header token: status = %d, want 200", res.StatusCode)
	}

	for _, q := range []string{"?token=s3cret", "?secret=s3cret"} {
		res, err := http.Get(base + q)
		if err != nil {
			t.Fatalf("get %s: %v", q, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", q, res.StatusCode)
		}
	}
}

func TestAuthDisabled(t *testing.T) {
	ts, _ := newTestBackend(t, "")
	res, err := http.Get(ts.URL + "/version")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("empty token should disable auth: status = %d", res.StatusCode)
	}
}

func TestVersion(t *testing.T) {
	ts, _ := newTestBackend(t, "")
	res, err := http.Get(ts.URL + "/version")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	var body map[string]string
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["version"] == "" {
		t.Errorf("version missing: %v", body)
	}
}

func TestProxies(t *testing.T) {
	ts, _ := newTestBackend(t, "")
	res, err := http.Get(ts.URL + "/proxies")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	var body struct {
		Proxies map[string]struct {
			Type string   `json:"type"`
			All  []string `json:"all"`
			Now  string   `json:"now"`
		} `json:"proxies"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := body.Proxies["server one"]; !ok {
		t.Errorf("missing server one: %+v", body.Proxies)
	}
	if _, ok := body.Proxies["server two"]; !ok {
		t.Errorf("missing server two: %+v", body.Proxies)
	}
	g, ok := body.Proxies[groupName]
	if !ok {
		t.Fatalf("missing selector group %q", groupName)
	}
	if g.Type != "Selector" {
		t.Errorf("group type = %q", g.Type)
	}
	if g.Now != "server one" {
		t.Errorf("group now = %q, want first server", g.Now)
	}
	var hasDirect, hasReject bool
	for _, a := range g.All {
		if a == "DIRECT" {
			hasDirect = true
		}
		if a == "REJECT" {
			hasReject = true
		}
	}
	if !hasDirect || !hasReject {
		t.Errorf("group all missing DIRECT/REJECT: %v", g.All)
	}
}

func TestProxySwitchStored(t *testing.T) {
	ts, _ := newTestBackend(t, "")
	body := strings.NewReader(`{"name":"server two"}`)
	req, _ := http.NewRequest("PUT", ts.URL+"/proxies/"+groupName, body)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT status = %d, want 204", res.StatusCode)
	}

	res, err = http.Get(ts.URL + "/proxies/" + groupName)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer res.Body.Close()
	var g struct {
		Now string `json:"now"`
	}
	if err := json.NewDecoder(res.Body).Decode(&g); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if g.Now != "server two" {
		t.Errorf("now = %q, want server two", g.Now)
	}
}

func TestConnectionsShape(t *testing.T) {
	ts, _ := newTestBackend(t, "")
	res, err := http.Get(ts.URL + "/connections")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	var body struct {
		DownloadTotal int64 `json:"downloadTotal"`
		UploadTotal   int64 `json:"uploadTotal"`
		Connections   []struct {
			ID       string `json:"id"`
			Metadata struct {
				Network string `json:"network"`
			} `json:"metadata"`
			Upload   int64  `json:"upload"`
			Download int64  `json:"download"`
			Start    string `json:"start"`
		} `json:"connections"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Connections == nil {
		t.Errorf("connections should decode to an empty list, not null")
	}
}

func TestConnectionsDeleteNoop(t *testing.T) {
	ts, _ := newTestBackend(t, "")
	for _, p := range []string{"/connections", "/connections/42"} {
		req, _ := http.NewRequest("DELETE", ts.URL+p, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("delete %s: %v", p, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			t.Errorf("DELETE %s: status = %d, want 204", p, res.StatusCode)
		}
	}
}

func TestTrafficWebSocket(t *testing.T) {
	ts, _ := newTestBackend(t, "")
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/traffic"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var f trafficFrame
	if err := json.Unmarshal(msg, &f); err != nil {
		t.Fatalf("decode frame %q: %v", msg, err)
	}
}

func TestConfigsAndRules(t *testing.T) {
	ts, _ := newTestBackend(t, "")
	res, err := http.Get(ts.URL + "/configs")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("configs status = %d", res.StatusCode)
	}
	var cfg map[string]any
	if err := json.NewDecoder(res.Body).Decode(&cfg); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, k := range []string{"mixed-port", "allow-lan", "mode", "log-level"} {
		if _, ok := cfg[k]; !ok {
			t.Errorf("configs missing %q", k)
		}
	}

	req, _ := http.NewRequest("PATCH", ts.URL+"/configs?force=true", strings.NewReader(`{"mode":"rule"}`))
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Errorf("PATCH configs: status = %d, want 204", res.StatusCode)
	}

	res, err = http.Get(ts.URL + "/rules")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer res.Body.Close()
	var rules struct {
		Rules []string `json:"rules"`
	}
	if err := json.NewDecoder(res.Body).Decode(&rules); err != nil {
		t.Fatalf("decode rules: %v", err)
	}
}
