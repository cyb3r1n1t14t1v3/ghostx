package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/config"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/routing"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
)

func newTestServer(t *testing.T, token string) (*httptest.Server, *store.Store, string) {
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
	srv, err := New(mgr, st, cfg, dir, Options{Addr: "127.0.0.1:0", Token: token})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, st, dir
}

func get(t *testing.T, url string) *http.Response {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	return res
}

func TestTokenAuth(t *testing.T) {
	ts, _, _ := newTestServer(t, "s3cret")
	base := ts.URL + "/api/status"

	res := get(t, base)
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("missing token: status = %d, want 401", res.StatusCode)
	}

	req, _ := http.NewRequest("GET", base, nil)
	req.Header.Set("Authorization", "Bearer wrong")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong token: status = %d, want 401", res.StatusCode)
	}

	req, _ = http.NewRequest("GET", base, nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("header token: status = %d, want 200", res.StatusCode)
	}

	res = get(t, base+"?token=s3cret")
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("query token: status = %d, want 200", res.StatusCode)
	}
}

func TestAuthDisabled(t *testing.T) {
	ts, _, _ := newTestServer(t, "")
	res := get(t, ts.URL+"/api/status")
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("empty token should disable auth: status = %d", res.StatusCode)
	}
}

func TestStatusJSON(t *testing.T) {
	ts, _, _ := newTestServer(t, "")
	var body map[string]any
	res := get(t, ts.URL+"/api/status")
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); ct == "" || !bytes.Contains([]byte(ct), []byte("application/json")) {
		t.Errorf("Content-Type = %q", ct)
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["state"] != "stopped" {
		t.Errorf("state = %v, want stopped", body["state"])
	}
	if body["webVersion"] == nil || body["webVersion"] == "" {
		t.Errorf("webVersion missing: %v", body)
	}
}

func TestRulesRoundTrip(t *testing.T) {
	ts, st, dir := newTestServer(t, "")
	if err := st.Upsert(store.SubEntry{Name: "main", URL: "https://example.com/sub"}); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	want := routing.Rules{
		Mode:       routing.ModeExclude,
		Apps:       []routing.AppRule{{Name: "firefox", UID: 1000}, {Name: "firefox", UID: 1000}, {UID: 0}},
		KillSwitch: true,
	}
	body, _ := json.Marshal(want)
	req, _ := http.NewRequest("PUT", ts.URL+"/api/rules?profile=main", bytes.NewReader(body))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("PUT status = %d", res.StatusCode)
	}

	res = get(t, ts.URL+"/api/rules?profile=main")
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET status = %d", res.StatusCode)
	}
	var got routing.Rules
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Mode != routing.ModeExclude || !got.KillSwitch || len(got.Apps) != 1 || got.Apps[0].Name != "firefox" {
		t.Errorf("round-trip mismatch: %+v", got)
	}

	// Persisted on disk for the profile.
	onDisk := daemon.LoadRules(dir, "main")
	if onDisk.Mode != routing.ModeExclude {
		t.Errorf("on-disk mode = %q", onDisk.Mode)
	}
}

func TestProfilesAndServers(t *testing.T) {
	ts, st, _ := newTestServer(t, "")
	if err := st.Upsert(store.SubEntry{
		Name: "one", URL: "https://example.com/a",
		Links: []string{"vless://11111111-1111-1111-1111-111111111111@example.net:443?sni=example.net#server%20one"},
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	var profs []profileInfo
	res := get(t, ts.URL+"/api/profiles")
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(&profs); err != nil {
		t.Fatalf("decode profiles: %v", err)
	}
	if len(profs) != 1 || profs[0].Name != "one" || !profs[0].Active || profs[0].ServersCount != 1 {
		t.Errorf("profiles = %+v", profs)
	}

	var servers []serverInfo
	res = get(t, ts.URL+"/api/servers?profile=one")
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(&servers); err != nil {
		t.Fatalf("decode servers: %v", err)
	}
	if len(servers) != 1 || servers[0].Index != 1 || servers[0].Tag != "server one" {
		t.Errorf("servers = %+v", servers)
	}
}

func TestStaticIndex(t *testing.T) {
	ts, _, _ := newTestServer(t, "")

	// Root serves the embedded MetaCubeXD dashboard.
	res := get(t, ts.URL+"/")
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	data, _ := readAll(res)
	if !bytes.Contains(data, []byte("<title>MetaCubeXD</title>")) {
		t.Errorf("MetaCubeXD index.html not served at /")
	}

	// The classic SPA remains reachable at /classic/.
	res2 := get(t, ts.URL+"/classic/")
	defer res2.Body.Close()
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("classic status = %d", res2.StatusCode)
	}
	data2, _ := readAll(res2)
	if !bytes.Contains(data2, []byte("<title>ghostx</title>")) {
		t.Errorf("classic index.html not served at /classic/")
	}
}

func readAll(res *http.Response) ([]byte, error) {
	var buf bytes.Buffer
	_, err := buf.ReadFrom(res.Body)
	return buf.Bytes(), err
}
