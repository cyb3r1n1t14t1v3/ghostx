package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/proxyacct"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/routing"
)

// viewportHeight is how many list rows fit between header and status bar.
func (m Model) viewportHeight() int {
	h := m.height - 10
	if h < 4 {
		h = 4
	}
	return h
}

// windowRows picks a slice of n rows around the cursor for scrolling.
func windowRows(n, cursor, size int) (start, end int) {
	if n <= size {
		return 0, n
	}
	start = cursor - size + 1
	if start < 0 {
		start = 0
	}
	if cursor < start {
		start = cursor
	}
	end = start + size
	if end > n {
		end = n
	}
	return start, end
}

func (m Model) title(text string) string {
	return lipgloss.NewStyle().Bold(true).Foreground(m.pal.TitleFg).Render(" " + text)
}

// panel wraps content in a rounded border for framed sections.
func (m Model) panel(content string, border lipgloss.TerminalColor) string {
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(border).
		Render(content)
}

func (m Model) dashboardView() string {
	w := m.width
	if w < 24 {
		w = 24
	}
	st := m.status

	// State banner: symbol + word (never color-only) + mode/profile/server.
	sym, stateText, stateCol := "○", m.t("state.stopped"), m.pal.Dim
	switch {
	case m.connecting:
		sym, stateText, stateCol = "◐", m.t("state.connecting"), m.pal.Accent
	case st.State == daemon.StateRunning:
		sym, stateText, stateCol = "●", m.t("state.running"), m.pal.Ok
	}

	prof := st.Profile
	if prof == "" {
		prof = m.st.Active()
	}
	if prof == "" {
		prof = "—"
	}
	srv := st.Server
	if srv == "" {
		srv = "—"
	}
	mode := st.Mode
	if mode == "" {
		mode = "—"
	}
	live := len(m.mgr.Tracker().Live())

	bw := w - 6
	if bw > 60 {
		bw = 60
	}
	if bw < 8 {
		bw = 8
	}
	bannerLines := []string{
		styledC(stateCol, sym+" "+strings.ToUpper(stateText)) +
			"   " + m.t("start.mode") + ": " + styledC(m.pal.Accent, mode),
		m.t("dash.profile") + ": " + prof + "   " + m.t("dash.server") + ": " + srv,
		m.t("dash.conns") + ": " + strconv.Itoa(live) + "   " +
			m.t("dash.window") + ": " + m.settings.Retention,
	}
	for i := range bannerLines {
		bannerLines[i] = truncate(bannerLines[i], bw)
	}
	banner := m.panel(strings.Join(bannerLines, "\n"), stateCol)

	// Rate lines: arrow + label + rate + sparkline + peak. Up and down get
	// their own color and their own peak scale.
	gw := graphWidth(w)
	ups, downs := graphSeries(m.samples, gw)
	maxU, maxD := seriesMax(ups), seriesMax(downs)
	const rateW = 11
	rateLine := func(arrow string, col lipgloss.TerminalColor, label string,
		rate float64, vals []float64, max float64) string {
		head := fmt.Sprintf(" %s %s %*s", arrow, styledC(col, label), rateW, humanRate(rate))
		tail := styledC(m.pal.Dim, " "+m.t("dash.peak")+" "+humanRate(max))
		line := head + " " + sparkline(vals, max, func(s string) string {
			return styledC(col, s)
		}) + tail
		return truncate(line, w)
	}
	b := []string{
		banner,
		"",
		rateLine("▲", m.pal.Up, m.t("dash.up"), st.UpRate, ups, maxU),
		rateLine("▼", m.pal.Down, m.t("dash.down"), st.DownRate, downs, maxD),
		"",
	}

	tot := m.mgr.Totals().Snapshot()
	b = append(b, fmt.Sprintf(" %s: ↑%s  ↓%s    %s: ↑%s  ↓%s (%s)",
		m.t("dash.session"), humanBytes(st.SessionUp), humanBytes(st.SessionDown),
		m.t("dash.month"), humanBytes(tot.MonthUp), humanBytes(tot.MonthDown), tot.MonthKey))
	b = append(b, fmt.Sprintf(" %s: %d    %s: %s",
		m.t("dash.conns"), live, m.t("dash.window"), m.settings.Retention))

	if len(m.samples) == 0 && st.State != daemon.StateRunning {
		b = append(b, "")
		b = append(b, styledC(m.pal.Dim, m.t("dash.empty")))
	}
	b = append(b, "")
	b = append(b, styledC(m.pal.Dim, " "+m.t("dash.hint")))
	return lipgloss.JoinVertical(lipgloss.Left, b...)
}

func (m Model) profilesView() string {
	if m.starting {
		return m.startView()
	}
	var b []string
	b = append(b, m.title(m.t("tab.profiles")))
	if m.addInput {
		b = append(b, fmt.Sprintf(" %s %s", m.t("prof.addURL"), m.addURL+"_"))
		b = append(b, styledC(m.pal.Dim, " "+m.t("prof.addHint")))
	}
	if len(m.subs) == 0 && !m.addInput {
		return lipgloss.JoinVertical(lipgloss.Left, b...) + "\n " + styledC(m.pal.Dim, m.t("prof.none"))
	}
	active := m.st.Active()
	size := m.viewportHeight()
	start, end := windowRows(len(m.subs), m.subCursor, size)
	for i := start; i < end; i++ {
		s := m.subs[i]
		marker := " "
		if s.Name == active {
			marker = "●"
		}
		line := fmt.Sprintf("%s %s", marker, s.Name)
		if s.Title != "" {
			line += "  " + s.Title
		}
		line += fmt.Sprintf("  [%d %s]", len(s.Servers()), m.t("prof.servers"))
		if s.UserInfo != nil && s.UserInfo.Total > 0 {
			rem := s.UserInfo.Remaining()
			line += fmt.Sprintf("  %s: %s", m.t("prof.remaining"), humanBytes(rem))
			if !s.UserInfo.Expire.IsZero() {
				line += fmt.Sprintf("  %s: %s", m.t("prof.expires"),
					s.UserInfo.Expire.Format("2006-01-02"))
			}
		}
		text := truncate(line, m.width-2)
		if i == m.subCursor {
			b = append(b, m.row(text, true))
		} else {
			b = append(b, " "+text)
		}
	}
	if m.subConfirm == 1 && m.subCursor < len(m.subs) {
		b = append(b, styledC(m.pal.Accent, fmt.Sprintf(m.t("prof.confirmActive"), m.subs[m.subCursor].Name)))
		b = append(b, styledC(m.pal.Dim, m.t("msg.confirm")))
	}
	if m.subConfirm == 2 && m.subCursor < len(m.subs) {
		b = append(b, styledC(m.pal.Err, fmt.Sprintf(m.t("prof.confirmDelete"), m.subs[m.subCursor].Name)))
		b = append(b, styledC(m.pal.Dim, m.t("msg.confirm")))
	}
	if m.subConfirm == 3 {
		b = append(b, styledC(m.pal.Err, m.t("msg.confirmStop")))
	}
	if m.refreshing {
		b = append(b, styledC(m.pal.Accent, fmt.Sprintf(m.t("prof.refreshing"), m.refreshName)+spinnerFrame(m.spinFrame)))
	}
	b = append(b, "")
	b = append(b, styledC(m.pal.Dim, " "+m.t("prof.hint")))
	return lipgloss.JoinVertical(lipgloss.Left, b...)
}

// spinnerFrames are the manual spinner glyphs (no external dependency needed).
var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func spinnerFrame(n int) string { return " " + spinnerFrames[n%len(spinnerFrames)] }

func (m Model) startView() string {
	title := m.t("start.title")
	switch m.startStep {
	case startStepProfiles:
		title = m.t("start.title.profiles")
	case startStepConfirm:
		title = m.t("start.title.confirm")
	}
	var b []string
	b = append(b, m.title(title))
	switch m.startStep {
	case startStepProfiles:
		active := m.st.Active()
		size := m.viewportHeight()
		start, end := windowRows(len(m.subs), m.startSubCur, size)
		for i := start; i < end; i++ {
			s := m.subs[i]
			marker := " "
			if s.Name == active {
				marker = "●"
			}
			line := fmt.Sprintf("%s %s  [%d %s]", marker, s.Name, len(s.Servers()), m.t("prof.servers"))
			if i == m.startSubCur {
				b = append(b, m.row(truncate(line, m.width-2), true))
			} else {
				b = append(b, " "+truncate(line, m.width-2))
			}
		}
		if len(m.subs) == 0 {
			b = append(b, styledC(m.pal.Dim, " "+m.t("prof.none")))
		}
	case startStepServers:
		size := m.viewportHeight()
		start, end := windowRows(len(m.servers), m.srvCursor, size)
		for i := start; i < end; i++ {
			s := m.servers[i]
			line := fmt.Sprintf("%2d. [%s] %s", i+1, s.Protocol, truncate(s.Tag, m.width-14))
			if i == m.srvCursor {
				b = append(b, m.row(line, true))
			} else {
				b = append(b, " "+line)
			}
		}
	case startStepConfirm:
		sel := "—"
		if m.srvCursor < len(m.servers) {
			sel = m.servers[m.srvCursor].Tag
		}
		b = append(b, fmt.Sprintf("  %s: %s", m.t("dash.profile"), m.startProfile))
		b = append(b, fmt.Sprintf("  %s: %s", m.t("dash.server"), truncate(sel, max(8, m.width-14))))
		b = append(b, fmt.Sprintf("  %s: %s", m.t("start.mode"),
			styledC(m.pal.Accent, m.t("start.mode."+m.startMode))))
		if m.status.State == daemon.StateRunning {
			b = append(b, "")
			b = append(b, styledC(m.pal.Err, "  ! "+m.t("start.restartWarn")))
		}
	}
	b = append(b, "")
	if m.startStep != startStepConfirm {
		b = append(b, fmt.Sprintf("  %s: %s", m.t("start.mode"),
			styledC(m.pal.Accent, m.t("start.mode."+m.startMode))))
	}
	b = append(b, styledC(m.pal.Dim, "  "+m.t("start.hint")))
	return lipgloss.JoinVertical(lipgloss.Left, b...)
}

func (m Model) connectionsView() string {
	var b []string
	b = append(b, m.title(m.t("tab.connections")))
	live := m.mgr.Tracker().Live()
	b = append(b, styledC(m.pal.Dim, fmt.Sprintf(" %s (%d)", m.t("conn.live"), len(live))))
	b = append(b, m.connHeader())
	if len(live) == 0 {
		b = append(b, styledC(m.pal.Dim, " "+m.t("conn.none")))
	} else {
		size := m.viewportHeight() / 2
		start, end := windowRows(len(live), m.connCursor, size)
		for i := start; i < end; i++ {
			line := m.connRow(live[i])
			if i == m.connCursor {
				b = append(b, m.row(line, true))
			} else {
				b = append(b, " "+line)
			}
		}
	}
	b = append(b, "")
	recent := m.mgr.Tracker().Recent()
	b = append(b, styledC(m.pal.Dim, fmt.Sprintf(" %s (%d)", m.t("conn.recent"), len(recent))))
	b = append(b, m.connHeader())
	for i, c := range recent {
		if i >= 5 {
			break
		}
		b = append(b, " "+m.connRow(c))
	}
	b = append(b, "")
	b = append(b, styledC(m.pal.Dim, " "+m.t("conn.hint")))
	return lipgloss.JoinVertical(lipgloss.Left, b...)
}

// connDetailView renders the centered connection detail popup.
func (m Model) connDetailView(c proxyacct.ConnInfo) string {
	proc := c.Process
	if proc == "" {
		proc = "?"
	}
	if c.PID > 0 {
		proc = fmt.Sprintf("%s (pid %d)", proc, c.PID)
	}
	started := "—"
	if !c.Start.IsZero() {
		started = c.Start.Format("2006-01-02 15:04:05")
	}
	labelW := 12
	rows := []struct{ label, value string }{
		{m.t("conn.process"), proc},
		{m.t("conn.uid"), strconv.Itoa(c.UID)},
		{m.t("conn.target"), c.Target},
		{m.t("conn.up"), "↑ " + humanBytes(c.Upload)},
		{m.t("conn.down"), "↓ " + humanBytes(c.Download)},
		{m.t("conn.started"), started},
	}
	var b []string
	b = append(b, lipgloss.NewStyle().Bold(true).Foreground(m.pal.TitleFg).
		Render(" "+m.t("conn.detail")))
	for _, r := range rows {
		b = append(b, fmt.Sprintf("  %-*s %s", labelW, r.label+":", r.value))
	}
	b = append(b, "")
	b = append(b, styledC(m.pal.Dim, " "+m.t("conn.detailHint")))
	return m.panel(lipgloss.JoinVertical(lipgloss.Left, b...), m.pal.Accent)
}

func (m Model) connHeader() string {
	w := m.width - 2
	procW := w * 20 / 100
	tgtW := w * 45 / 100
	numW := (w - procW - tgtW) / 4
	header := fmt.Sprintf("%-*s %*s %-*s %*s %*s %8s",
		procW, m.t("conn.process"), numW+2, m.t("conn.uid"),
		tgtW, m.t("conn.target"), numW, m.t("conn.up"), numW, m.t("conn.down"),
		m.t("conn.started"))
	return styledC(m.pal.Dim, " "+header)
}

func (m Model) connRow(c proxyacct.ConnInfo) string {
	w := m.width - 2
	procW := w * 20 / 100
	tgtW := w * 45 / 100
	numW := (w - procW - tgtW) / 4
	proc := c.Process
	if proc == "" {
		proc = "?"
	}
	if c.PID > 0 {
		proc = fmt.Sprintf("%s(%d)", proc, c.PID)
	}
	started := ""
	if !c.Start.IsZero() {
		started = c.Start.Format("15:04:05")
	}
	return truncate(fmt.Sprintf("%-*s %*d %-*s %*s %*s %8s",
		procW, proc, numW+2, c.UID,
		tgtW, c.Target, numW, humanBytes(c.Upload), numW, humanBytes(c.Download),
		started), w)
}

func (m Model) appsView() string {
	var b []string
	prof := m.activeProfile()
	if prof == "" {
		return lipgloss.JoinVertical(lipgloss.Left,
			m.title(m.t("tab.apps")), " "+styledC(m.pal.Err, m.t("apps.noProfile")))
	}
	modeKey := "apps.mode.all"
	switch m.rules.Mode {
	case routing.ModeOnly:
		modeKey = "apps.mode.only"
	case routing.ModeExclude:
		modeKey = "apps.mode.exclude"
	}
	ks := m.t("apps.off")
	ksColor := m.pal.Dim
	if m.rules.KillSwitch {
		ks, ksColor = m.t("apps.on"), m.pal.Err
	}
	selCount := 0
	for _, v := range m.appSel {
		if v {
			selCount++
		}
	}
	b = append(b, m.title(fmt.Sprintf(m.t("apps.title"), prof)))
	b = append(b, fmt.Sprintf("  %s: %s   %s: %s   %s: %d",
		m.t("apps.mode"), m.t(modeKey),
		m.t("apps.kill"), styledC(ksColor, ks),
		m.t("apps.selected"), selCount))
	b = append(b, styledC(m.pal.Err, m.t("apps.warning")))
	b = append(b, "")
	if m.appSearch {
		b = append(b, fmt.Sprintf(" %s %s", m.t("apps.search"), m.appFilter+"_"))
	}
	if len(m.appList) == 0 {
		b = append(b, styledC(m.pal.Dim, " "+m.t("apps.empty")))
	} else {
		size := m.viewportHeight()
		start, end := windowRows(len(m.appList), m.appCursor, size)
		for i := start; i < end; i++ {
			p := m.appList[i]
			mark := "[ ]"
			if m.appSel[appRuleFor(p).Key()] {
				mark = "[x]"
			}
			line := fmt.Sprintf("%s %-24s uid:%-6d %s", mark, truncate(p.Name, 24), p.UID, p.User)
			if i == m.appCursor {
				b = append(b, m.row(line, true))
			} else {
				b = append(b, " "+line)
			}
		}
	}
	b = append(b, "")
	b = append(b, styledC(m.pal.Dim, " "+m.t("apps.hint")))
	return lipgloss.JoinVertical(lipgloss.Left, b...)
}

func (m Model) settingsView() string {
	var b []string
	b = append(b, m.title(m.t("tab.settings")))
	webState := m.t("apps.off")
	if m.settings.WebEnabled {
		webState = m.t("apps.on")
	}
	rows := []struct{ label, value string }{
		{m.t("settings.language"), m.settings.Lang},
		{m.t("settings.theme"), m.settings.Theme},
		{m.t("settings.web"), webState},
		{m.t("settings.port"), fmt.Sprintf("%d", m.settings.WebPort)},
		{m.t("settings.retention"), m.settings.Retention},
	}
	for i, r := range rows {
		line := fmt.Sprintf("%-16s %s", r.label, styledC(m.pal.Accent, r.value))
		if i == m.setCursor {
			b = append(b, m.row(line, true))
		} else {
			b = append(b, " "+line)
		}
	}
	if m.webAddr != "" {
		b = append(b, fmt.Sprintf("  %s: %s", m.t("settings.webAddr"), m.webAddr))
	}
	if m.Web == nil {
		b = append(b, "")
		b = append(b, styledC(m.pal.Dim, " "+m.t("msg.webNoHook")))
	}
	b = append(b, "")
	b = append(b, styledC(m.pal.Dim, " "+m.t("settings.hint")))
	return lipgloss.JoinVertical(lipgloss.Left, b...)
}
