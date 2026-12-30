package tui

import (
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbletea"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/config"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
)

func newWebTestStarter(t *testing.T) *webStarter {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := daemon.Open(dir, st, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return newWebStarter(mgr, st, cfg, dir)
}

func TestListenAddr(t *testing.T) {
	cfg := config.Default()
	if got := listenAddr(cfg, 0); got != "127.0.0.1:8080" {
		t.Fatalf("default listenAddr=%q", got)
	}
	if got := listenAddr(cfg, 9090); got != "127.0.0.1:9090" {
		t.Fatalf("port override listenAddr=%q", got)
	}
	cfg.Web.Port = 7070
	if got := listenAddr(cfg, 0); got != "127.0.0.1:7070" {
		t.Fatalf("cfg port listenAddr=%q", got)
	}
	cfg.Web.Addr = "0.0.0.0"
	if got := listenAddr(cfg, 0); got != "0.0.0.0:7070" {
		t.Fatalf("cfg addr listenAddr=%q", got)
	}
}

func TestWebStarterPortInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	w := newWebTestStarter(t)
	if _, err := w.StartWeb(port); err == nil {
		t.Fatal("expected port-in-use error")
	}
	// StopWeb must be safe when nothing started.
	w.StopWeb()
	if w.Addr() != "" {
		t.Fatalf("Addr()=%q after failed start", w.Addr())
	}
	// A token must have been generated and persisted despite the bind error.
	if w.cfg.Web.Token == "" {
		t.Fatal("expected generated token")
	}
}

func TestWebStarterStartStop(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	w := newWebTestStarter(t)
	addr, err := w.StartWeb(port)
	if err != nil {
		t.Fatal(err)
	}
	if addr == "" {
		t.Fatal("empty addr")
	}
	// Second start is a no-op returning the same address.
	addr2, err := w.StartWeb(port)
	if err != nil || addr2 != addr {
		t.Fatalf("second start: %q %v", addr2, err)
	}
	// The server must actually answer on the bound address.
	resp, err := http.Get("http://" + addr + "/version")
	if err != nil {
		t.Fatalf("GET /version: %v", err)
	}
	resp.Body.Close()

	w.StopWeb()
	if w.Addr() != "" {
		t.Fatalf("Addr()=%q after stop", w.Addr())
	}
	// The port must be free again and restartable.
	if _, err := w.StartWeb(port); err != nil {
		t.Fatalf("restart after stop: %v", err)
	}
	w.StopWeb()
}

func TestWebStarterTokenPersisted(t *testing.T) {
	w := newWebTestStarter(t)
	tok := w.webToken()
	if tok == "" {
		t.Fatal("empty token")
	}
	if w.cfg.Web.Token != tok {
		t.Fatal("token not set on cfg")
	}
	if again := w.webToken(); again != tok {
		t.Fatal("token regenerated")
	}
}

func TestSubNameFromURL(t *testing.T) {
	cases := map[string]string{
		"https://sub.example.com/path": "sub-example-com",
		"http://127.0.0.1:8080/x":      "127-0-0-1",
	}
	for in, want := range cases {
		got, err := subNameFromURL(in)
		if err != nil || got != want {
			t.Fatalf("subNameFromURL(%q)=%q,%v want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "notaurl", "ftp://x.example.com", "https://"} {
		if _, err := subNameFromURL(bad); err == nil {
			t.Fatalf("subNameFromURL(%q) accepted", bad)
		}
	}
}

func TestUniqueSubName(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Upsert(store.SubEntry{Name: "example-com", URL: "https://a"}); err != nil {
		t.Fatal(err)
	}
	if got := uniqueSubName(st, "example-com"); got != "example-com-2" {
		t.Fatalf("uniqueSubName=%q", got)
	}
	if got := uniqueSubName(st, "fresh"); got != "fresh" {
		t.Fatalf("uniqueSubName=%q", got)
	}
}

func TestGraphWidthAndSeriesMax(t *testing.T) {
	if got := graphWidth(10); got != 4 {
		t.Fatalf("graphWidth(10)=%d", got)
	}
	if got := graphWidth(100); got != 66 {
		t.Fatalf("graphWidth(100)=%d", got)
	}
	if got := graphWidth(1000); got != 140 {
		t.Fatalf("graphWidth(1000)=%d", got)
	}
	if got := seriesMax([]float64{1, 5, 3}); got != 5 {
		t.Fatalf("seriesMax=%v", got)
	}
	if got := seriesMax(nil); got != 0 {
		t.Fatalf("seriesMax(nil)=%v", got)
	}
}

func TestDashboardKeys(t *testing.T) {
	m := newTestModel(t)
	// 's' opens the start flow at the profile step.
	send(t, m, keyRunes('s'))
	if !m.starting || m.startStep != startStepProfiles {
		t.Fatalf("after s: starting=%v step=%d", m.starting, m.startStep)
	}
	// j moves the profile cursor, Enter on a serverless sub stays put.
	send(t, m, keyRunes('j'))
	if m.startSubCur != 1 {
		t.Fatalf("startSubCur=%d", m.startSubCur)
	}
	send(t, m, keyType(tea.KeyEnter))
	if m.startStep != startStepServers {
		t.Fatalf("after Enter on sub2: step=%d", m.startStep)
	}
	send(t, m, keyType(tea.KeyEnter))
	if m.startStep != startStepConfirm {
		t.Fatalf("after Enter: step=%d", m.startStep)
	}
	// Esc walks back through the steps, then closes.
	send(t, m, keyType(tea.KeyEsc))
	send(t, m, keyType(tea.KeyEsc))
	if m.startStep != startStepProfiles || !m.starting {
		t.Fatalf("after two Esc: step=%d starting=%v", m.startStep, m.starting)
	}
	send(t, m, keyType(tea.KeyEsc))
	if m.starting {
		t.Fatal("expected start flow closed")
	}
	// 'g' cycles the graph window and persists it.
	send(t, m, keyRunes('g'))
	if m.settings.Retention != "1h" {
		t.Fatalf("retention=%q", m.settings.Retention)
	}
	send(t, m, keyRunes('g'))
	send(t, m, keyRunes('g'))
	if m.settings.Retention != "5m" {
		t.Fatalf("retention wrap=%q", m.settings.Retention)
	}
	// 'r' refreshes without error.
	send(t, m, keyRunes('r'))
	// 'x' while stopped is a no-op.
	send(t, m, keyRunes('x'))
	if m.subConfirm != 0 {
		t.Fatalf("subConfirm=%d", m.subConfirm)
	}
	// 'w' with no Web hook toasts instead of panicking.
	send(t, m, keyRunes('w'))
	if m.settings.WebEnabled {
		t.Fatal("web should stay disabled without hook")
	}
}

func TestDashboardWebToggleWithStarter(t *testing.T) {
	m := newTestModel(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	m.settings.WebPort = port
	m.Web = newWebTestStarter(t)

	cmd := m.toggleWeb()
	if cmd == nil {
		t.Fatal("expected start command")
	}
	msg := cmd()
	done, ok := msg.(webDoneMsg)
	if !ok || done.err != nil {
		t.Fatalf("toggleWeb result: %+v", msg)
	}
	if !strings.HasPrefix(done.addr, "127.0.0.1:") {
		t.Fatalf("addr=%q", done.addr)
	}
	// Feed the result back through Update like the runtime would.
	send(t, m, done)
	if !m.settings.WebEnabled || m.webAddr == "" {
		t.Fatalf("web state: enabled=%v addr=%q", m.settings.WebEnabled, m.webAddr)
	}
	m.Web.StopWeb()
}

func TestAddSubscriptionInput(t *testing.T) {
	m := newTestModel(t)
	send(t, m, keyRunes('2'))
	send(t, m, keyRunes('a'))
	if !m.addInput {
		t.Fatal("expected add input open")
	}
	// Typing, backspace, cancel.
	for _, r := range []rune("https://x") {
		send(t, m, keyRunes(r))
	}
	send(t, m, keyType(tea.KeyBackspace))
	if m.addURL != "https://" {
		t.Fatalf("addURL=%q", m.addURL)
	}
	send(t, m, keyType(tea.KeyEsc))
	if m.addInput || m.addURL != "" {
		t.Fatal("expected input closed and cleared")
	}
	// Invalid URL toasts an error, not a panic.
	send(t, m, keyRunes('a'))
	for _, r := range []rune("nothttp") {
		send(t, m, keyRunes(r))
	}
	send(t, m, keyType(tea.KeyEnter))
	if m.addInput {
		t.Fatal("input should close on Enter")
	}
	if !strings.Contains(m.toast, "URL") {
		t.Fatalf("toast=%q", m.toast)
	}
	// Valid URL adds the subscription (async refresh cmd is not executed).
	send(t, m, keyRunes('a'))
	for _, r := range []rune("http://127.0.0.1:1/sub") {
		send(t, m, keyRunes(r))
	}
	send(t, m, keyType(tea.KeyEnter))
	if _, ok := m.st.Find("127-0-0-1"); !ok {
		t.Fatalf("subscriptions: %+v", m.st.Subscriptions())
	}
	if !strings.Contains(m.toast, "127-0-0-1") {
		t.Fatalf("toast=%q", m.toast)
	}
}

func TestHelpToggleAndConnDetail(t *testing.T) {
	m := newTestModel(t)
	send(t, m, keyType(tea.KeyF1))
	if !m.help {
		t.Fatal("F1 should open help")
	}
	send(t, m, keyRunes('x'))
	if m.help {
		t.Fatal("any key should close help")
	}
	send(t, m, keyRunes('?'))
	send(t, m, keyRunes('?'))
	if m.help {
		t.Fatal("? should toggle help off")
	}
	// Connections: Enter with an empty list is a safe no-op.
	send(t, m, keyRunes('3'))
	send(t, m, keyType(tea.KeyEnter))
	if m.connDetailID != 0 {
		t.Fatalf("connDetailID=%d", m.connDetailID)
	}
}

func TestTinyTerminalRender(t *testing.T) {
	m := newTestModel(t)
	m.width, m.height = 5, 3
	for _, tab := range []int{1, 2, 3, 4, 5} {
		send(t, m, keyRunes(rune('0'+tab)))
		_ = m.View()
	}
	// Open overlays on a tiny terminal too.
	send(t, m, keyRunes('1'))
	m.starting = true
	m.startBase, m.startStep = startStepProfiles, startStepConfirm
	_ = m.View()
	send(t, m, keyType(tea.KeyEsc))
	m.help = true
	_ = m.View()
}

func TestToastExpiry(t *testing.T) {
	m := newTestModel(t)
	m.setToast("msg.refreshed")
	if !m.toastActive() {
		t.Fatal("fresh toast should be active")
	}
	m.toastAt = time.Now().Add(-4 * time.Second)
	if m.toastActive() {
		t.Fatal("stale toast should be inactive")
	}
}
