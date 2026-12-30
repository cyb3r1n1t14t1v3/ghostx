package tui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/apps"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/routing"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
)

type webDoneMsg struct {
	addr string
	err  error
}

// handleKey routes key events: global keys first, then context sub-states,
// then the active tab.
func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC || msg.String() == "q" {
		return m, tea.Quit
	}
	if msg.String() == "?" || msg.Type == tea.KeyF1 {
		m.help = !m.help
		return m, nil
	}
	if m.help {
		m.help = false
		return m, nil
	}
	if m.connDetailID != 0 {
		// The detail popup swallows keys; Esc/Enter close it.
		if msg.Type == tea.KeyEsc || msg.Type == tea.KeyEnter {
			m.connDetailID = 0
		}
		return m, nil
	}
	if m.addInput {
		return m.handleAddKey(msg)
	}
	if m.appSearch {
		return m.handleSearchKey(msg)
	}
	if m.subConfirm != 0 {
		return m.handleConfirmKey(msg)
	}
	if m.starting {
		return m.handleStartKey(msg)
	}
	if handled, cmd := m.keyGlobal(msg); handled {
		return m, cmd
	}
	if handled, cmd := m.keyTab(msg); handled {
		return m, cmd
	}
	if handled, cmd := m.keyExtra(msg); handled {
		return m, cmd
	}
	return m, nil
}

// keyGlobal handles keys valid on every tab.
func (m *Model) keyGlobal(msg tea.KeyMsg) (bool, tea.Cmd) {
	switch msg.String() {
	case "1", "2", "3", "4", "5":
		t := int(msg.String()[0] - '0')
		if t != m.tab {
			m.tab = t
			m.leaveTab()
		}
		return true, nil
	case "g":
		if m.tab == tabDashboard {
			return true, m.cycleWindow()
		}
		return true, m.moveList(0, -1<<30)
	case "G":
		return true, m.moveList(0, 1<<30)
	case "h":
		m.nextTab(-1)
		return true, nil
	case "l":
		m.nextTab(1)
		return true, nil
	}
	switch msg.Type {
	case tea.KeyHome:
		return true, m.moveList(0, -1<<30)
	case tea.KeyEnd:
		return true, m.moveList(0, 1<<30)
	case tea.KeyTab:
		m.nextTab(1)
		return true, nil
	case tea.KeyShiftTab:
		m.nextTab(-1)
		return true, nil
	case tea.KeyLeft, tea.KeyRight:
		// Left/Right switch tabs outside list-value contexts (settings
		// handles them in keyTab); documented in the help overlay.
		if m.tab == tabSettings {
			return false, nil
		}
		if msg.Type == tea.KeyLeft {
			m.nextTab(-1)
		} else {
			m.nextTab(1)
		}
		return true, nil
	}
	return false, nil
}

// leaveTab resets transient sub-state when switching tabs.
func (m *Model) leaveTab() {
	m.subConfirm = 0
	m.appSearch = false
	m.addInput = false
	m.addURL = ""
	m.connDetailID = 0
	if m.tab == tabApps {
		prof := m.activeProfile()
		if prof != m.routingProfile {
			m.routingProfile = prof
			m.rules = daemon.LoadRules(m.dir, prof)
			m.rebuildSelection()
			m.reloadApps()
		}
	}
}

func (m *Model) nextTab(d int) {
	m.tab = ((m.tab-1+d)%5 + 5) % 5
	m.tab++
	m.leaveTab()
}

// listLen returns the length of the current tab's scrollable list.
func (m Model) listLen() int {
	switch m.tab {
	case tabProfiles:
		return len(m.subs)
	case tabConnections:
		return len(m.mgr.Tracker().Live())
	case tabApps:
		return len(m.appList)
	case tabSettings:
		return 5
	}
	return 0
}

// moveList moves the current tab's cursor by delta and clamps it.
func (m *Model) moveList(cursor, delta int) tea.Cmd {
	n := m.listLen()
	switch m.tab {
	case tabProfiles:
		m.subCursor = clamp(cursor+delta, 0, max(0, n-1))
	case tabConnections:
		m.connCursor = clamp(cursor+delta, 0, max(0, n-1))
	case tabApps:
		m.appCursor = clamp(cursor+delta, 0, max(0, n-1))
	case tabSettings:
		m.setCursor = clamp(cursor+delta, 0, max(0, n-1))
	}
	return nil
}

func (m Model) cursor() int {
	switch m.tab {
	case tabProfiles:
		return m.subCursor
	case tabConnections:
		return m.connCursor
	case tabApps:
		return m.appCursor
	case tabSettings:
		return m.setCursor
	}
	return 0
}

func (m *Model) setTabCursor(c int) {
	switch m.tab {
	case tabProfiles:
		m.subCursor = c
	case tabConnections:
		m.connCursor = c
	case tabApps:
		m.appCursor = c
	case tabSettings:
		m.setCursor = c
	}
}

// keyTab dispatches movement keys to the active tab's list.
func (m *Model) keyTab(msg tea.KeyMsg) (bool, tea.Cmd) {
	switch msg.Type {
	case tea.KeyUp, tea.KeyRunes:
		if msg.Type == tea.KeyUp {
			return true, m.moveList(m.cursor(), -1)
		}
	case tea.KeyDown:
		return true, m.moveList(m.cursor(), 1)
	case tea.KeyLeft:
		if m.tab == tabSettings {
			return true, m.adjustSetting(-1)
		}
	case tea.KeyRight:
		if m.tab == tabSettings {
			return true, m.adjustSetting(1)
		}
	}
	if msg.Type == tea.KeyRunes {
		switch string(msg.Runes) {
		case "j":
			return true, m.moveList(m.cursor(), 1)
		case "k":
			return true, m.moveList(m.cursor(), -1)
		}
	}
	return false, nil
}

// handleConfirmKey resolves the y/n confirmation prompts.
func (m *Model) handleConfirmKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y":
		if m.subConfirm == 1 {
			name := m.subs[m.subCursor].Name
			if err := m.st.SetActive(name); err != nil {
				m.setToastErr("%v", err)
			} else {
				m.reloadSubs()
				m.setToast("msg.activated", name)
			}
		} else if m.subConfirm == 2 {
			name := m.subs[m.subCursor].Name
			if err := m.st.Remove(name); err != nil {
				m.setToastErr("%v", err)
			} else {
				m.reloadSubs()
				m.setToast("msg.deleted", name)
			}
		} else if m.subConfirm == 3 {
			if err := m.mgr.Stop(); err != nil {
				m.setToastErr("%v", err)
			} else {
				m.refreshStatus()
				m.setToast("msg.stopped")
			}
		}
		m.subConfirm = 0
		return m, nil
	case "n", "N", "esc":
		m.subConfirm = 0
		return m, nil
	}
	return m, nil
}

// start-step identifiers within the start-session flow.
const (
	startStepProfiles = 0
	startStepServers  = 1
	startStepConfirm  = 2
)

// openStart begins the start-session flow. When profile is non-empty the
// profile step is skipped (startBase=1); otherwise the user picks one first.
func (m *Model) openStart(profile string) {
	m.starting = true
	m.startProfile = profile
	m.servers = nil
	m.srvCursor = 0
	m.startMode = "proxy"
	if profile != "" {
		if sub, ok := m.st.Find(profile); ok {
			m.servers = sub.Servers()
		}
		m.startBase = startStepServers
		m.startStep = startStepServers
		m.startSubCur = m.subCursor
		return
	}
	m.startBase = startStepProfiles
	m.startStep = startStepProfiles
	m.startSubCur = clamp(m.cursorOfProfile(m.st.Active()), 0, max(0, len(m.subs)-1))
}

func (m *Model) cursorOfProfile(name string) int {
	for i, s := range m.subs {
		if s.Name == name {
			return i
		}
	}
	return 0
}

// startListLen is the length of the list shown on the current start step.
func (m Model) startListLen() int {
	switch m.startStep {
	case startStepProfiles:
		return len(m.subs)
	case startStepServers:
		return len(m.servers)
	}
	return 0
}

// startMove moves the cursor on the current start step.
func (m *Model) startMove(d int) {
	switch m.startStep {
	case startStepProfiles:
		m.startSubCur = clamp(m.startSubCur+d, 0, max(0, len(m.subs)-1))
	case startStepServers:
		m.srvCursor = clamp(m.srvCursor+d, 0, max(0, len(m.servers)-1))
	}
}

func (m *Model) toggleMode() {
	if m.startMode == "proxy" {
		m.startMode = "tun"
	} else {
		m.startMode = "proxy"
	}
}

// handleStartKey drives the start-session submenu: profile -> server ->
// confirm. A running session is stopped before the new one starts (the daemon
// supports only one session at a time); the confirm step says so.
func (m *Model) handleStartKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter:
		switch m.startStep {
		case startStepProfiles:
			if len(m.subs) == 0 {
				m.starting = false
				return m, nil
			}
			sub := m.subs[m.startSubCur]
			m.servers = sub.Servers()
			if len(m.servers) == 0 {
				m.setToast("start.noServers")
				return m, nil
			}
			m.startProfile = sub.Name
			m.srvCursor = 0
			m.startStep = startStepServers
		case startStepServers:
			if len(m.servers) == 0 {
				m.starting = false
				return m, nil
			}
			m.startStep = startStepConfirm
		case startStepConfirm:
			prof := m.startProfile
			sel := fmt.Sprintf("%d", m.srvCursor+1)
			mode := m.startMode
			restart := m.status.State == daemon.StateRunning
			m.starting = false
			m.connecting = true
			m.setToast("msg.starting")
			mgr := m.mgr
			return m, func() tea.Msg {
				if restart {
					_ = mgr.Stop()
				}
				err := mgr.Start(context.Background(), daemon.StartOpts{
					Profile: prof,
					Server:  sel,
					Mode:    mode,
				})
				return doneMsg{err: err}
			}
		}
		return m, nil
	case tea.KeyEsc:
		if m.startStep > m.startBase {
			m.startStep--
		} else {
			m.starting = false
		}
		return m, nil
	case tea.KeyUp:
		m.startMove(-1)
		return m, nil
	case tea.KeyDown:
		m.startMove(1)
		return m, nil
	case tea.KeyLeft, tea.KeyRight:
		if m.startStep == startStepConfirm {
			m.toggleMode()
		}
		return m, nil
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "m":
			m.toggleMode()
			return m, nil
		case "j":
			m.startMove(1)
			return m, nil
		case "k":
			m.startMove(-1)
			return m, nil
		}
	}
	return m, nil
}

// handleSearchKey drives the apps-tab filter input.
func (m *Model) handleSearchKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc, tea.KeyEnter:
		m.appSearch = false
		return m, nil
	case tea.KeyBackspace:
		if len(m.appFilter) > 0 {
			r := []rune(m.appFilter)
			m.appFilter = string(r[:len(r)-1])
			m.applyAppFilter()
		}
		return m, nil
	case tea.KeyRunes:
		for _, r := range msg.Runes {
			if unicode.IsPrint(r) {
				m.appFilter += string(r)
			}
		}
		m.applyAppFilter()
		return m, nil
	}
	return m, nil
}

func (m *Model) applyAppFilter() {
	f := strings.ToLower(m.appFilter)
	var out []apps.Process
	for _, p := range m.appAll {
		if f == "" || strings.Contains(strings.ToLower(p.Name), f) {
			out = append(out, p)
		}
	}
	m.appList = out
	if m.appCursor >= len(m.appList) {
		m.appCursor = max(0, len(m.appList)-1)
	}
}

// rebuildSelection marks running apps already covered by the loaded rules.
func (m *Model) rebuildSelection() {
	m.appSel = map[string]bool{}
	for _, a := range m.rules.Apps {
		m.appSel[a.Key()] = true
	}
}

func appRuleFor(p apps.Process) routing.AppRule {
	return routing.AppRule{Name: p.Name, UID: p.UID}
}

// adjustSetting changes the value on the settings row by dir (+1/-1).
func (m *Model) adjustSetting(dir int) tea.Cmd {
	switch m.setCursor {
	case 0: // language
		if m.settings.Lang == "en" {
			m.settings.Lang = "ru"
		} else {
			m.settings.Lang = "en"
		}
		m.saveSettings()
	case 1: // theme
		if m.settings.Theme == "dark" {
			m.settings.Theme = "light"
		} else {
			m.settings.Theme = "dark"
		}
		m.pal = paletteFor(m.settings.Theme)
		m.saveSettings()
	case 2: // web UI enabled
		return m.toggleWeb()
	case 3: // web port
		p := m.settings.WebPort + dir*10
		if p < 1 {
			p = 1
		}
		if p > 65535 {
			p = 65535
		}
		m.settings.WebPort = p
		m.saveSettings()
	case 4: // retention
		idx := 0
		for i, r := range retentions {
			if r == m.settings.Retention {
				idx = i
			}
		}
		idx = (idx + dir + len(retentions)) % len(retentions)
		m.settings.Retention = retentions[idx]
		m.saveSettings()
	}
	return nil
}

func (m *Model) saveSettings() {
	if err := m.settings.Save(m.dir); err != nil {
		m.setToastErr("ui.json: %v", err)
	}
}

// cycleWindow rotates the dashboard graph window (5m -> 1h -> 24h) and
// persists the choice.
func (m *Model) cycleWindow() tea.Cmd {
	idx := 0
	for i, r := range retentions {
		if r == m.settings.Retention {
			idx = i
		}
	}
	idx = (idx + 1) % len(retentions)
	m.settings.Retention = retentions[idx]
	m.samples = m.mgr.History().Window(m.settings.RetentionDuration())
	m.saveSettings()
	return m.setToast("msg.window", m.settings.Retention)
}

// toggleWeb starts or stops the web UI via the Web hook.
func (m *Model) toggleWeb() tea.Cmd {
	if m.Web == nil {
		return m.setToast("msg.webNoHook")
	}
	if m.settings.WebEnabled {
		m.settings.WebEnabled = false
		m.webAddr = ""
		m.Web.StopWeb()
		m.saveSettings()
		return m.setToast("msg.webStopped")
	}
	m.settings.WebEnabled = true
	port := m.settings.WebPort
	web := m.Web
	return func() tea.Msg {
		addr, err := web.StartWeb(port)
		return webDoneMsg{addr: addr, err: err}
	}
}

// keyDash handles action keys on the dashboard tab.
func (m *Model) keyDash(msg tea.KeyMsg) (bool, tea.Cmd) {
	switch msg.String() {
	case "s":
		if len(m.subs) == 0 {
			m.setToast("apps.noProfile")
			return true, nil
		}
		m.openStart("")
		return true, nil
	case "x", "S":
		if m.status.State != daemon.StateRunning {
			return true, nil
		}
		m.subConfirm = 3
		return true, nil
	case "r":
		m.refreshStatus()
		m.reloadSubs()
		return true, m.setToast("msg.refreshed")
	case "w":
		return true, m.toggleWeb()
	}
	return false, nil
}

// subNameFromURL derives a subscription name from a URL (its host, cleaned
// up); it rejects anything that is not an http(s) URL with a host.
func subNameFromURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("invalid url")
	}
	host := u.Hostname()
	if host == "" {
		return "", errors.New("invalid url")
	}
	name := strings.NewReplacer(".", "-", ":", "-").Replace(host)
	if name == "" {
		return "", errors.New("invalid url")
	}
	return name, nil
}

// uniqueSubName appends -2, -3... until the name is free in the store.
func uniqueSubName(st *store.Store, name string) string {
	candidate := name
	for i := 2; ; i++ {
		if _, ok := st.Find(candidate); !ok {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", name, i)
	}
}

// handleAddKey drives the profiles-tab one-line URL input.
func (m *Model) handleAddKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.addInput = false
		m.addURL = ""
		return m, nil
	case tea.KeyEnter:
		m.addInput = false
		raw := strings.TrimSpace(m.addURL)
		m.addURL = ""
		if raw == "" {
			return m, nil
		}
		name, err := subNameFromURL(raw)
		if err != nil {
			m.setToast("msg.badURL")
			return m, nil
		}
		name = uniqueSubName(m.st, name)
		if err := m.st.Upsert(store.SubEntry{Name: name, URL: raw}); err != nil {
			m.setToastErr("%v", err)
			return m, nil
		}
		m.reloadSubs()
		m.subCursor = m.cursorOfProfile(name)
		m.setToast("msg.subAdded", name)
		mgr := m.mgr
		return m, func() tea.Msg {
			return refreshDoneMsg{profile: name, err: mgr.RefreshSubscription(name)}
		}
	case tea.KeyBackspace:
		if len(m.addURL) > 0 {
			r := []rune(m.addURL)
			m.addURL = string(r[:len(r)-1])
		}
		return m, nil
	case tea.KeyRunes:
		for _, r := range msg.Runes {
			if unicode.IsPrint(r) && r != ' ' {
				m.addURL += string(r)
			}
		}
		return m, nil
	}
	return m, nil
}

// keyExtra handles action keys per tab.
func (m *Model) keyExtra(msg tea.KeyMsg) (bool, tea.Cmd) {
	if m.tab == tabDashboard {
		return m.keyDash(msg)
	}
	if m.tab == tabProfiles {
		return m.keyProfiles(msg)
	}
	if m.tab == tabConnections {
		if msg.String() == "enter" {
			live := m.mgr.Tracker().Live()
			if m.connCursor < len(live) {
				m.connDetailID = live[m.connCursor].ID
			}
			return true, nil
		}
		return false, nil
	}
	if m.tab == tabApps {
		return m.keyApps(msg)
	}
	if m.tab == tabSettings {
		switch msg.String() {
		case " ", "enter":
			return true, m.adjustSetting(1)
		}
	}
	return false, nil
}

func (m *Model) keyProfiles(msg tea.KeyMsg) (bool, tea.Cmd) {
	if msg.String() == "a" {
		m.addInput = true
		m.addURL = ""
		return true, nil
	}
	if len(m.subs) == 0 {
		return false, nil
	}
	switch msg.String() {
	case "enter":
		m.subConfirm = 1
		return true, nil
	case "d":
		m.subConfirm = 2
		return true, nil
	case "r":
		if m.refreshing {
			return true, nil
		}
		name := m.subs[m.subCursor].Name
		m.refreshing = true
		m.refreshName = name
		mgr := m.mgr
		return true, func() tea.Msg {
			err := mgr.RefreshSubscription(name)
			return refreshDoneMsg{profile: name, err: err}
		}
	case "s":
		sub := m.subs[m.subCursor]
		m.openStart(sub.Name)
		if len(m.servers) == 0 {
			m.starting = false
			m.setToast("start.noServers")
		}
		return true, nil
	case "x":
		if m.status.State != daemon.StateRunning {
			return true, nil
		}
		m.subConfirm = 3
		return true, nil
	}
	return false, nil
}

func (m *Model) keyApps(msg tea.KeyMsg) (bool, tea.Cmd) {
	switch msg.String() {
	case "/":
		m.appSearch = true
		return true, nil
	case " ":
		if m.appCursor < len(m.appList) {
			p := m.appList[m.appCursor]
			k := appRuleFor(p).Key()
			if m.appSel[k] {
				delete(m.appSel, k)
			} else {
				m.appSel[k] = true
			}
		}
		return true, nil
	case "A":
		for _, p := range m.appList {
			m.appSel[appRuleFor(p).Key()] = true
		}
		return true, nil
	case "m":
		switch m.rules.Mode {
		case routing.ModeAll:
			m.rules.Mode = routing.ModeOnly
		case routing.ModeOnly:
			m.rules.Mode = routing.ModeExclude
		default:
			m.rules.Mode = routing.ModeAll
		}
		return true, nil
	case "K":
		m.rules.KillSwitch = !m.rules.KillSwitch
		return true, nil
	case "s":
		prof := m.activeProfile()
		if prof == "" {
			m.setToast("apps.noProfile")
			return true, nil
		}
		r := routing.Rules{Mode: m.rules.Mode, KillSwitch: m.rules.KillSwitch}
		for _, p := range m.appAll {
			if m.appSel[appRuleFor(p).Key()] {
				r.Apps = append(r.Apps, appRuleFor(p))
			}
		}
		if err := daemon.SaveRules(m.dir, prof, r); err != nil {
			m.setToastErr("%v", err)
		} else {
			m.setToast("msg.rulesSaved")
		}
		return true, nil
	}
	return false, nil
}

// row renders one list line with selection highlight.
func (m Model) row(text string, selected bool) string {
	if selected {
		return lipgloss.NewStyle().
			Background(m.pal.SelBg).Foreground(m.pal.SelFg).
			Width(m.width - 2).
			Render(truncate(" "+text, m.width-2))
	}
	return " " + text
}

func truncate(s string, w int) string {
	if w <= 1 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	return string(r[:w-1]) + "…"
}

// clamp bounds v to [lo, hi].
func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
