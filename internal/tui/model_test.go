package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/charmbracelet/bubbletea"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/config"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
)

func newTestModel(t *testing.T) *Model {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Upsert(store.SubEntry{Name: "sub1", URL: "https://example.com/1", Title: "One"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Upsert(store.SubEntry{
		Name:  "sub2",
		URL:   "https://example.com/2",
		Title: "Two",
		Links: []string{"vless://b831381d-6324-4d53-ad4f-8cda48b30811@example.com:443?security=tls#test-server"},
	}); err != nil {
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
	m := New(mgr, st, cfg, dir)
	m.width, m.height = 100, 30
	return m
}

func keyRunes(runes ...rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: runes}
}

func keyType(ty tea.KeyType) tea.KeyMsg {
	return tea.KeyMsg{Type: ty}
}

// send feeds one message through Update and renders the result; it fails the
// test on panic.
func send(t *testing.T, m *Model, msg tea.Msg) {
	t.Helper()
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panic handling %T: %v", msg, r)
			}
		}()
		nm, _ := m.Update(msg)
		switch v := nm.(type) {
		case Model:
			*m = v
		case *Model:
			*m = *v
		}
		_ = m.View()
	}()
}

func TestUpdateSmoke(t *testing.T) {
	m := newTestModel(t)
	msgs := []tea.Msg{
		tea.WindowSizeMsg{Width: 100, Height: 30},
		tickMsg(time.Now()),
		spinnerMsg(time.Now()),
		statusMsg{},
		refreshDoneMsg{profile: "sub1"},
		refreshDoneMsg{profile: "sub1", err: os.ErrNotExist},
		doneMsg{},
		doneMsg{err: os.ErrNotExist},
		webDoneMsg{addr: "127.0.0.1:8080"},
		keyRunes('?'), // help on
		keyRunes('x'), // help off
	}
	for _, msg := range msgs {
		send(t, m, msg)
	}
	// Visit every tab and exercise its keys.
	for _, k := range []rune{'1', '2', '3', '4', '5'} {
		send(t, m, keyRunes(k))
	}
	send(t, m, keyRunes('j'))
	send(t, m, keyRunes('k'))
	send(t, m, keyRunes('g'))
	send(t, m, keyRunes('G'))
	send(t, m, keyType(tea.KeyTab))
	send(t, m, keyType(tea.KeyShiftTab))
	send(t, m, keyType(tea.KeyLeft))
	send(t, m, keyType(tea.KeyRight))
	send(t, m, keyRunes('1'))

	// Profiles: refresh (r) then completion, confirm prompts, start submenu.
	send(t, m, keyRunes('2'))
	send(t, m, keyRunes('r'))
	send(t, m, refreshDoneMsg{profile: "sub1"})
	send(t, m, keyRunes('d'))
	send(t, m, keyRunes('n'))
	send(t, m, keyRunes('j')) // move to sub2
	send(t, m, keyType(tea.KeyEnter))
	send(t, m, keyRunes('y'))
	if m.st.Active() != "sub2" {
		t.Fatalf("expected sub2 active, got %q", m.st.Active())
	}
	send(t, m, keyRunes('s'))
	if !m.starting {
		t.Fatal("expected start submenu open")
	}
	send(t, m, keyRunes('m')) // toggle mode
	if m.startMode != "tun" {
		t.Fatalf("expected tun mode, got %q", m.startMode)
	}
	send(t, m, keyType(tea.KeyEsc))
	if m.starting {
		t.Fatal("expected start submenu closed")
	}

	// Apps: search, toggle, mode cycle, kill switch.
	send(t, m, keyRunes('4'))
	send(t, m, keyRunes('/'))
	send(t, m, keyRunes('f', 'i'))
	send(t, m, keyType(tea.KeyBackspace))
	send(t, m, keyType(tea.KeyEsc))
	send(t, m, keyRunes(' '))
	send(t, m, keyRunes('m'))
	send(t, m, keyRunes('m'))
	send(t, m, keyRunes('m'))
	send(t, m, keyRunes('K'))
	send(t, m, keyRunes('s'))

	// Settings: adjust every row.
	send(t, m, keyRunes('5'))
	for i := 0; i < 5; i++ {
		send(t, m, keyType(tea.KeyRight))
		send(t, m, keyType(tea.KeyLeft))
		send(t, m, keyRunes(' '))
		send(t, m, keyRunes('j'))
		send(t, m, keyRunes('k'))
	}
	if m.settings.Lang != "en" || m.settings.Theme != "dark" {
		t.Logf("settings changed: %+v", m.settings)
	}

	// Quit must produce a command (tea.Quit) without rendering issues.
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panic on quit: %v", r)
			}
		}()
		nm, cmd := m.Update(keyRunes('q'))
		if cmd == nil {
			t.Fatal("expected quit command")
		}
		*m = *(nm.(*Model))
	}()
}

func TestTabSwitching(t *testing.T) {
	m := newTestModel(t)
	want := []int{2, 3, 4, 5, 1}
	for i, w := range want {
		k := rune('2' + i)
		if i == len(want)-1 {
			k = '1'
		}
		send(t, m, keyRunes(k))
		if m.tab != w {
			t.Fatalf("after key %c: tab=%d want %d", k, m.tab, w)
		}
	}
	send(t, m, keyType(tea.KeyTab))
	if m.tab != 2 {
		t.Fatalf("after Tab: tab=%d want 2", m.tab)
	}
	send(t, m, keyType(tea.KeyShiftTab))
	if m.tab != 1 {
		t.Fatalf("after Shift-Tab: tab=%d want 1", m.tab)
	}
	// Left/Right switch tabs on the dashboard (no list context).
	send(t, m, keyType(tea.KeyRight))
	if m.tab != 2 {
		t.Fatalf("after Right: tab=%d want 2", m.tab)
	}
	send(t, m, keyType(tea.KeyLeft))
	if m.tab != 1 {
		t.Fatalf("after Left: tab=%d want 1", m.tab)
	}
	// Quit.
	_, cmd := m.Update(keyType(tea.KeyCtrlC))
	if cmd == nil {
		t.Fatal("expected quit command on Ctrl+C")
	}
}

func TestUISettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	in := UISettings{Lang: "ru", Theme: "light", WebPort: 9090, WebEnabled: true, Retention: "1h"}
	if err := in.Save(dir); err != nil {
		t.Fatal(err)
	}
	out := LoadUISettings(dir)
	if out != in {
		t.Fatalf("round trip mismatch: %+v vs %+v", in, out)
	}
	// The file must be the simple documented JSON shape.
	data, err := os.ReadFile(filepath.Join(dir, "ui.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("empty ui.json")
	}
	// Corrupt values fall back to defaults.
	if err := os.WriteFile(filepath.Join(dir, "ui.json"), []byte(`{"lang":"de","theme":"neon","webPort":0,"retention":"9d"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fixed := LoadUISettings(dir)
	if fixed.Lang != "en" || fixed.Theme != "dark" || fixed.WebPort != 8080 || fixed.Retention != "5m" {
		t.Fatalf("sanitize failed: %+v", fixed)
	}
}

func TestI18nCoverage(t *testing.T) {
	// en and ru must define exactly the same key sets.
	for k := range i18n["en"] {
		if _, ok := i18n["ru"][k]; !ok {
			t.Errorf("key %q missing in ru", k)
		}
	}
	for k := range i18n["ru"] {
		if _, ok := i18n["en"][k]; !ok {
			t.Errorf("key %q missing in en", k)
		}
	}
	// Every literal m.t call site must resolve in en.
	re := regexp.MustCompile(`m\.t\("([a-zA-Z0-9._]+)"\)`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range re.FindAllStringSubmatch(string(data), -1) {
			key := match[1]
			if _, ok := i18n["en"][key]; !ok {
				t.Errorf("%s: key %q used but not defined", f, key)
			}
		}
	}
}

func TestGraphAndFormats(t *testing.T) {
	if got := humanRate(0); got != "0.0B/s" {
		t.Fatalf("humanRate(0)=%q", got)
	}
	if got := humanBytes(2048); got != "2.0KB" {
		t.Fatalf("humanBytes(2048)=%q", got)
	}
	ups, downs := graphSeries(nil, 10)
	if len(ups) != 10 || len(downs) != 10 {
		t.Fatalf("graphSeries width mismatch")
	}
	s := sparkline(ups, 0, func(x string) string { return x })
	if len([]rune(s)) != 10 {
		t.Fatalf("sparkline width mismatch: %q", s)
	}
}
