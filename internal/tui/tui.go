// Package tui implements ghostx's interactive terminal UI on bubbletea: a
// btop-style dashboard, subscription management, live connection tracking,
// per-app routing rules, and settings.
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/apps"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/config"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/link"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/routing"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/stats"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
)

// WebStarter is the optional hook the integrator wires to control the web UI
// from the settings tab. A nil *Model.Web field disables the section.
type WebStarter interface {
	StartWeb(port int) (addr string, err error)
	StopWeb()
}

// tab identifiers.
const (
	tabDashboard   = 1
	tabProfiles    = 2
	tabConnections = 3
	tabApps        = 4
	tabSettings    = 5
)

// Messages internal to the model.
type (
	tickMsg        time.Time
	spinnerMsg     time.Time
	statusMsg      struct{}
	doneMsg        struct{ err error }
	refreshDoneMsg struct {
		profile string
		err     error
	}
)

// Model is the bubbletea model for the whole TUI.
type Model struct {
	mgr *daemon.Manager
	st  *store.Store
	cfg *config.File
	dir string

	// Web is an optional hook; nil-safe.
	Web WebStarter

	settings UISettings
	pal      palette

	width, height int
	tab           int
	help          bool

	status  daemon.Status
	samples []stats.Sample

	toast     string
	toastAt   time.Time
	spinFrame int

	// Profiles tab state.
	subs        []store.SubEntry
	subCursor   int
	subConfirm  int // 0 idle, 1 activate, 2 delete
	refreshing  bool
	refreshName string

	// Start-session submenu: pick profile -> pick server -> confirm.
	starting     bool
	startStep    int // 0 profile, 1 server, 2 confirm
	startBase    int // first visible step (1 when the profile is pre-picked)
	startProfile string
	startSubCur  int // cursor over profiles in step 0
	servers      []*link.Server
	srvCursor    int
	startMode    string // "proxy" | "tun"
	connecting   bool

	// Profiles tab add-by-URL input.
	addInput bool
	addURL   string

	// Connections tab state.
	connCursor   int
	connDetailID uint64 // 0 = popup closed

	// Apps tab state.
	routingProfile string
	rules          routing.Rules
	appList        []apps.Process // filtered view
	appAll         []apps.Process // unique running apps
	appSel         map[string]bool
	appCursor      int
	appFilter      string
	appSearch      bool

	// Settings tab state.
	setCursor int
	webAddr   string
}

// New builds the model from live components (exposed for tests).
func New(mgr *daemon.Manager, st *store.Store, cfg *config.File, dir string) *Model {
	s := LoadUISettings(dir)
	m := &Model{
		mgr:       mgr,
		st:        st,
		cfg:       cfg,
		dir:       dir,
		settings:  s,
		pal:       paletteFor(s.Theme),
		width:     100,
		height:    30,
		tab:       tabDashboard,
		appSel:    map[string]bool{},
		startMode: "proxy",
	}
	m.reloadSubs()
	m.refreshStatus()
	return m
}

// Run opens the store, config and daemon manager rooted at dir and runs the
// TUI until the user quits or ctx is cancelled. On exit it stops the web UI if
// the WebStarter hook enabled it; a running VPN session is left untouched.
func Run(ctx context.Context, dir string) error {
	st, err := store.Open(dir)
	if err != nil {
		return err
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	mgr, err := daemon.Open(dir, st, cfg)
	if err != nil {
		return err
	}
	m := New(mgr, st, cfg, dir)
	m.Web = newWebStarter(mgr, st, cfg, dir)
	p := tea.NewProgram(m, tea.WithContext(ctx))

	// Forward daemon state changes into the program.
	ch := mgr.Subscribe()
	go func() {
		for {
			select {
			case <-ch:
				p.Send(statusMsg{})
			case <-ctx.Done():
				return
			}
		}
	}()

	final, err := p.Run()
	if err != nil {
		return err
	}
	if fm, ok := final.(Model); ok && fm.Web != nil && fm.settings.WebEnabled {
		fm.Web.StopWeb()
	}
	return nil
}

// t resolves an i18n key in the current language.
func (m Model) t(key string) string { return tr(m.settings.Lang, key) }

func (m Model) Init() tea.Cmd { return tickCmd() }

func tickCmd() tea.Cmd {
	return tea.Tick(700*time.Millisecond, func(tm time.Time) tea.Msg { return tickMsg(tm) })
}

func spinnerTickCmd() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(tm time.Time) tea.Msg { return spinnerMsg(tm) })
}

func (m *Model) setToast(key string, args ...any) tea.Cmd {
	msg := m.t(key)
	if len(args) > 0 {
		msg = fmt.Sprintf(msg, args...)
	}
	m.toast = msg
	m.toastAt = time.Now()
	return nil
}

func (m *Model) refreshStatus() {
	m.status = m.mgr.Status()
}

func (m *Model) reloadSubs() {
	m.subs = m.st.Subscriptions()
	if m.subCursor >= len(m.subs) {
		m.subCursor = max(0, len(m.subs)-1)
	}
}

func (m *Model) reloadApps() {
	procs, err := apps.List()
	if err != nil {
		return
	}
	m.appAll = apps.UniqueApps(procs)
	m.applyAppFilter()
}

// activeProfile is the subscription the routing tab edits.
func (m *Model) activeProfile() string {
	if p := m.st.Active(); p != "" {
		return p
	}
	if m.status.Profile != "" {
		return m.status.Profile
	}
	return ""
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tickMsg:
		m.refreshStatus()
		m.samples = m.mgr.History().Window(m.settings.RetentionDuration())
		if m.connDetailID != 0 {
			found := false
			for _, c := range m.mgr.Tracker().Live() {
				if c.ID == m.connDetailID {
					found = true
					break
				}
			}
			if !found {
				m.connDetailID = 0
			}
		}
		var cmds []tea.Cmd
		if m.refreshing {
			cmds = append(cmds, spinnerTickCmd())
		}
		if m.tab == tabApps && int(time.Now().Unix())%5 == 0 {
			m.reloadApps()
		}
		cmds = append(cmds, tickCmd())
		return m, tea.Batch(cmds...)

	case spinnerMsg:
		m.spinFrame++
		if m.refreshing {
			return m, spinnerTickCmd()
		}
		return m, nil

	case statusMsg:
		m.refreshStatus()
		m.reloadSubs()
		return m, nil

	case refreshDoneMsg:
		m.refreshing = false
		m.reloadSubs()
		if msg.err != nil {
			m.setToastErr("subscription %q: %v", msg.profile, msg.err)
			return m, nil
		}
		return m, m.setToast("msg.refreshOK", msg.profile)

	case doneMsg:
		m.connecting = false
		if msg.err != nil {
			m.setToastErr("start: %v", msg.err)
			return m, nil
		}
		m.refreshStatus()
		return m, m.setToast("msg.started")

	case webDoneMsg:
		if msg.err != nil {
			m.settings.WebEnabled = false
			m.setToastErr("web: %v", msg.err)
			return m, nil
		}
		m.webAddr = msg.addr
		m.saveSettings()
		return m, m.setToast("msg.webStarted", msg.addr)
	}
	return m, nil
}

func (m *Model) setToastErr(format string, args ...any) {
	m.toast = fmt.Sprintf(format, args...)
	m.toastAt = time.Now()
}

// toastActive reports whether the toast line should render (~3s lifetime).
func (m Model) toastActive() bool {
	return m.toast != "" && time.Since(m.toastAt) < 3*time.Second
}

// View renders the whole screen.
func (m Model) View() string {
	if m.width <= 0 {
		m.width = 100
	}
	body := m.tabView()
	if m.help {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.helpView())
	}
	if m.connDetailID != 0 {
		for _, c := range m.mgr.Tracker().Live() {
			if c.ID == m.connDetailID {
				return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center,
					m.connDetailView(c))
			}
		}
	}
	lines := []string{m.tabBar(), "", body}
	if m.toastActive() {
		lines = append(lines, styledC(m.pal.Accent, fmt.Sprintf(" %s", m.toast)))
	}
	lines = append(lines, m.statusBar())
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}

// styledC renders s in the given color.
func styledC(c lipgloss.TerminalColor, s string) string {
	return lipgloss.NewStyle().Foreground(c).Render(s)
}

func (m Model) tabBar() string {
	names := []string{
		m.t("tab.dashboard"), m.t("tab.profiles"), m.t("tab.connections"),
		m.t("tab.apps"), m.t("tab.settings"),
	}
	var parts []string
	for i, n := range names {
		label := fmt.Sprintf(" %d:%s ", i+1, n)
		if i+1 == m.tab {
			parts = append(parts, lipgloss.NewStyle().
				Background(m.pal.BarBg).Foreground(m.pal.TitleFg).Bold(true).Render(label))
		} else {
			parts = append(parts, lipgloss.NewStyle().Foreground(m.pal.Dim).Render(label))
		}
	}
	return lipgloss.JoinHorizontal(lipgloss.Left, parts...)
}

func (m Model) statusBar() string {
	state := m.t("state.stopped")
	stateStyle := lipgloss.NewStyle().Foreground(m.pal.Dim)
	if m.connecting {
		state = m.t("state.connecting")
		stateStyle = lipgloss.NewStyle().Foreground(m.pal.Accent)
	} else if m.status.State == daemon.StateRunning {
		state = m.t("state.running")
		stateStyle = lipgloss.NewStyle().Foreground(m.pal.Ok)
	}
	rate := fmt.Sprintf("%s %s   %s %s",
		m.t("dash.up"), humanRate(m.status.UpRate),
		m.t("dash.down"), humanRate(m.status.DownRate))
	prof := m.status.Profile
	if prof == "" {
		prof = m.st.Active()
	}
	left := fmt.Sprintf(" %s  %s  %s", stateStyle.Render(state), prof, m.status.Mode)
	right := m.t("status.hint")
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(rate) - lipgloss.Width(right) - 4
	if gap < 1 {
		gap = 1
	}
	mid := left + strings.Repeat(" ", gap) + rate
	bar := lipgloss.NewStyle().Background(m.pal.BarBg).Foreground(m.pal.BarFg).
		Width(m.width).Render(mid)
	hint := lipgloss.NewStyle().Background(m.pal.BarBg).Foreground(m.pal.Accent).
		Render(" " + right + " ")
	return lipgloss.JoinHorizontal(lipgloss.Left, bar, hint)
}

func (m Model) helpView() string {
	keys := []struct{ key, textKey string }{
		{"1-5", "help.tabs"},
		{"", "help.nav"},
		{"q", "help.quit"},
		{"?/F1", "help.help"},
		{"", "help.dash"},
		{"", "help.profiles"},
		{"", "help.start"},
		{"", "help.connections"},
		{"", "help.apps"},
		{"", "help.settings"},
	}
	var b []string
	b = append(b, lipgloss.NewStyle().Bold(true).Foreground(m.pal.TitleFg).
		Render(" "+m.t("help.title")+" "))
	for _, k := range keys {
		en := i18n["en"][k.textKey]
		ru := i18n["ru"][k.textKey]
		if k.key != "" {
			en = k.key + " — " + en
			ru = k.key + " — " + ru
		}
		b = append(b, fmt.Sprintf("  %s", en))
		b = append(b, lipgloss.NewStyle().Foreground(m.pal.Dim).Render("  "+ru))
	}
	b = append(b, lipgloss.NewStyle().Foreground(m.pal.Dim).Render(" "+m.t("help.close")))
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(m.pal.Accent).
		Padding(1, 2).
		Render(lipgloss.JoinVertical(lipgloss.Left, b...))
}

// tabView dispatches to the per-tab view.
func (m Model) tabView() string {
	switch m.tab {
	case tabProfiles:
		return m.profilesView()
	case tabConnections:
		return m.connectionsView()
	case tabApps:
		return m.appsView()
	case tabSettings:
		return m.settingsView()
	default:
		return m.dashboardView()
	}
}
