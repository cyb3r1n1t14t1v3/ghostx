// Package daemon runs ghostx VPN sessions: it starts the embedded xray-core
// behind an accounting SOCKS proxy, optionally raises the TUN tunnel with
// per-application routing, and tracks traffic and connections.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/check"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/config"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/device"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/link"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/profile"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/proxyacct"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/routing"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/stats"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/tunnel"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/xray"
)

// State is the manager's lifecycle state.
type State string

const (
	StateStopped State = "stopped"
	StateRunning State = "running"
)

// StartOpts configures one session.
type StartOpts struct {
	Profile string // subscription name (default: active)
	Server  string // server selector: index, tag substring, or "" = last used
	Mode    string // "proxy" or "tun"
	Rules   *routing.Rules
}

// Status is a snapshot of the running session.
type Status struct {
	State       State        `json:"state"`
	Mode        string       `json:"mode,omitempty"`
	Profile     string       `json:"profile,omitempty"`
	Server      string       `json:"server,omitempty"`
	Protocol    string       `json:"protocol,omitempty"`
	Address     string       `json:"address,omitempty"`
	StartedAt   time.Time    `json:"startedAt,omitempty"`
	SocksPort   int          `json:"socksPort,omitempty"`
	UpRate      float64      `json:"upRate"`
	DownRate    float64      `json:"downRate"`
	SessionUp   int64        `json:"sessionUp"`
	SessionDown int64        `json:"sessionDown"`
	RoutingMode routing.Mode `json:"routingMode,omitempty"`
}

// session is one running connection.
type session struct {
	opts      StartOpts
	srv       *link.Server
	inst      *xray.Instance
	acct      *proxyacct.Server
	tun       *tunnel.Tunnel
	applier   *routing.Applier
	startedAt time.Time
	socksPort int
}

// Manager owns the session lifecycle and the statistics pipeline.
type Manager struct {
	dir     string
	st      *store.Store
	cfg     *config.File
	tracker *proxyacct.Tracker
	hist    *stats.History
	totals  *stats.TotalsStore

	mu     sync.Mutex
	sess   *session
	lastUp int64
	lastDn int64
	stopFn context.CancelFunc
	events []chan struct{}
}

// Open creates a manager rooted at the config directory dir.
func Open(dir string, st *store.Store, cfg *config.File) (*Manager, error) {
	tot, err := stats.OpenTotals(dir)
	if err != nil {
		return nil, err
	}
	m := &Manager{
		dir:     dir,
		st:      st,
		cfg:     cfg,
		tracker: proxyacct.NewTracker(300),
		hist:    stats.NewHistory(24*time.Hour, 86400),
		totals:  tot,
	}
	return m, nil
}

// History returns the traffic history (24h window, queryable subsets).
func (m *Manager) History() *stats.History { return m.hist }

// Totals returns the persistent totals store.
func (m *Manager) Totals() *stats.TotalsStore { return m.totals }

// Tracker returns the connection tracker.
func (m *Manager) Tracker() *proxyacct.Tracker { return m.tracker }

// RulesPath is the file holding per-profile routing rules.
func RulesPath(dir string) string { return filepath.Join(dir, "rules.json") }

// LoadRules reads the routing rules for a profile (defaults to mode all).
func LoadRules(dir, prof string) routing.Rules {
	data, err := os.ReadFile(RulesPath(dir))
	if err != nil {
		return routing.Rules{Mode: routing.ModeAll}
	}
	var all map[string]routing.Rules
	if err := readJSON(data, &all); err != nil {
		return routing.Rules{Mode: routing.ModeAll}
	}
	if r, ok := all[prof]; ok {
		return r
	}
	return routing.Rules{Mode: routing.ModeAll}
}

// SaveRules writes the routing rules for a profile.
func SaveRules(dir, prof string, r routing.Rules) error {
	if err := r.Normalize(); err != nil {
		return err
	}
	var all map[string]routing.Rules
	if data, err := os.ReadFile(RulesPath(dir)); err == nil {
		_ = readJSON(data, &all)
	}
	if all == nil {
		all = map[string]routing.Rules{}
	}
	all[prof] = r
	return writeJSON(RulesPath(dir), all)
}

// Status reports the current session state.
func (m *Manager) Status() Status {
	m.mu.Lock()
	s := m.sess
	m.mu.Unlock()
	if s == nil {
		return Status{State: StateStopped}
	}
	up, dn := m.tracker.Totals()
	rUp, rDn := m.rates(up, dn)
	rm := routing.ModeAll
	if s.opts.Rules != nil {
		rm = s.opts.Rules.Mode
	}
	return Status{
		State:       StateRunning,
		Mode:        s.opts.Mode,
		Profile:     s.opts.Profile,
		Server:      s.srv.Tag,
		Protocol:    s.srv.Protocol,
		Address:     fmt.Sprintf("%s:%d", s.srv.Address, s.srv.Port),
		StartedAt:   s.startedAt,
		SocksPort:   s.socksPort,
		UpRate:      rUp,
		DownRate:    rDn,
		SessionUp:   up,
		SessionDown: dn,
		RoutingMode: rm,
	}
}

// rates converts cumulative counters into per-second rates.
func (m *Manager) rates(up, down int64) (float64, float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rUp := float64(up - m.lastUp)
	rDn := float64(down - m.lastDn)
	m.lastUp, m.lastDn = up, down
	return rUp, rDn
}

// Start brings up a session. Only one session runs at a time.
func (m *Manager) Start(ctx context.Context, opts StartOpts) error {
	m.mu.Lock()
	if m.sess != nil {
		m.mu.Unlock()
		return errors.New("daemon: session already running; stop it first")
	}
	m.mu.Unlock()

	if opts.Mode == "" {
		opts.Mode = m.cfg.Connect.Mode
		if opts.Mode == "" {
			opts.Mode = "proxy"
		}
	}
	prof := opts.Profile
	if prof == "" {
		prof = m.st.Active()
	}
	if prof == "" {
		return errors.New("daemon: no subscription configured; add one first (ghx sub add <url>)")
	}
	sub, ok := m.st.Find(prof)
	if !ok {
		return fmt.Errorf("daemon: subscription %q not found", prof)
	}
	servers := sub.Servers()
	if len(servers) == 0 {
		return fmt.Errorf("daemon: subscription %q has no servers; refresh it", prof)
	}

	var srv *link.Server
	idx, err := selectServer(servers, opts.Server)
	if err != nil {
		return err
	}
	srv = servers[idx]
	if !xray.Supported(srv.Protocol) {
		return fmt.Errorf("server %q uses unsupported protocol %q", srv.Tag, srv.Protocol)
	}

	rules := routing.Rules{Mode: routing.ModeAll}
	if opts.Rules != nil {
		rules = *opts.Rules
	} else {
		rules = LoadRules(m.dir, prof)
	}
	if err := rules.Normalize(); err != nil {
		return err
	}

	socksPort := m.cfg.Connect.SocksPort
	if socksPort == 0 {
		socksPort = 10808
	}

	// xray listens on an internal port; the accounting proxy fronts it so we
	// can count bytes and attribute connections.
	internalPort, err := freePort()
	if err != nil {
		return err
	}

	s := &session{opts: opts, srv: srv, startedAt: time.Now(), socksPort: socksPort}

	cfgOpts := xray.Options{
		SocksPort: internalPort,
		DNSProxy:  m.cfg.Connect.DNSProxy,
	}
	if os.Getenv("GHOSTX_DEBUG") != "" {
		cfgOpts.LogLevel = "debug"
	}
	if dns := m.dnsServers(); len(dns) > 0 {
		cfgOpts.DNSServers = dns
	}
	if opts.Mode == "tun" && runtime.GOOS == "linux" {
		cfgOpts.DirectMark = 255
	}
	xcfg, err := xray.BuildConfig(srv, cfgOpts)
	if err != nil {
		return err
	}
	raw, err := xcfg.JSON()
	if err != nil {
		return err
	}
	inst, err := xray.Start(raw)
	if err != nil {
		return fmt.Errorf("daemon: start xray: %w", err)
	}
	s.inst = inst

	// Accounting SOCKS proxy on the public port.
	acct := proxyacct.NewServer(fmt.Sprintf("127.0.0.1:%d", internalPort), m.tracker)
	if err := acct.Listen(fmt.Sprintf("127.0.0.1:%d", socksPort)); err != nil {
		inst.Close()
		return fmt.Errorf("daemon: listen socks: %w", err)
	}
	go acct.Serve()
	s.acct = acct

	// Wait for the proxy path to work before raising routes.
	if _, err := check.WaitURL(socksPort, m.cfg.Connect.CheckURL, 30*time.Second); err != nil {
		s.shutdown()
		return fmt.Errorf("daemon: connectivity check failed: %w", err)
	}

	if opts.Mode == "tun" {
		if err := m.startTunnel(s, srv); err != nil {
			s.shutdown()
			return err
		}
	}

	m.mu.Lock()
	m.sess = s
	m.lastUp, m.lastDn = 0, 0
	m.mu.Unlock()
	m.fire()

	go m.statsLoop()
	go m.autoUpdate(prof)
	return nil
}

// startTunnel raises the TUN tunnel and applies per-app routing rules.
func (m *Manager) startTunnel(s *session, srv *link.Server) error {
	ips, err := resolveIPv4(srv.Address)
	if err != nil {
		return fmt.Errorf("daemon: resolve server: %w", err)
	}
	pinned := *srv
	if pinned.SNI == "" {
		pinned.SNI = srv.Address
	}
	pinned.Address = ips[0]

	tun, err := tunnel.Start(tunnel.Options{
		SocksAddr:   fmt.Sprintf("127.0.0.1:%d", s.socksPort),
		ServerIPs:   ips,
		DirectMark:  255,
		DirectCIDRs: nil,
	})
	if err != nil {
		return fmt.Errorf("daemon: start tunnel: %w", err)
	}
	s.tun = tun

	if s.opts.Rules != nil && s.opts.Rules.Mode != routing.ModeAll {
		ap := routing.NewApplier("100", "32760", ips[0])
		if err := ap.Apply(s.opts.Rules); err != nil {
			tun.Close()
			s.tun = nil
			return fmt.Errorf("daemon: apply routing rules: %w", err)
		}
		s.applier = ap
	}
	return nil
}

// dnsServers returns configured DNS server overrides (DoH URLs etc.).
func (m *Manager) dnsServers() []string {
	if m.cfg.Connect.DNSServers != nil {
		return m.cfg.Connect.DNSServers
	}
	return nil
}

// Stop tears the session down.
func (m *Manager) Stop() error {
	m.mu.Lock()
	s := m.sess
	m.sess = nil
	m.mu.Unlock()
	if s == nil {
		return errors.New("daemon: no session running")
	}
	s.shutdown()
	if err := m.totals.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "warning: flush totals: %v\n", err)
	}
	m.fire()
	return nil
}

func (s *session) shutdown() {
	if s.applier != nil {
		s.applier.Cleanup()
	}
	if s.tun != nil {
		s.tun.Close()
	}
	if s.acct != nil {
		_ = s.acct.Close()
	}
	if s.inst != nil {
		_ = s.inst.Close()
	}
}

// statsLoop samples traffic once per second into the history and totals.
func (m *Manager) statsLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	flush := time.NewTicker(30 * time.Second)
	defer flush.Stop()
	for {
		select {
		case <-ticker.C:
			m.mu.Lock()
			alive := m.sess != nil
			var prof string
			if alive && m.sess != nil {
				prof = m.sess.opts.Profile
			}
			m.mu.Unlock()
			if !alive {
				return
			}
			up, dn := m.tracker.Totals()
			rUp, rDn := m.rates(up, dn)
			m.hist.Push(stats.Sample{T: time.Now(), UpRate: rUp, DownRate: rDn, UpTotal: up, DownTotal: dn})
			if prof == "" {
				prof = "default"
			}
			m.totals.Add(prof, int64(rUp), int64(rDn))
		case <-flush.C:
			_ = m.totals.Flush()
		}
	}
}

// autoUpdate refreshes the subscription on its configured interval.
func (m *Manager) autoUpdate(prof string) {
	sub, ok := m.st.Find(prof)
	if !ok || sub.UpdateInterval <= 0 {
		return
	}
	interval := time.Duration(sub.UpdateInterval) * time.Hour
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		m.mu.Lock()
		alive := m.sess != nil
		m.mu.Unlock()
		if !alive {
			return
		}
		if err := m.RefreshSubscription(prof); err != nil {
			fmt.Fprintf(os.Stderr, "warning: subscription auto-update: %v\n", err)
		}
	}
}

// RefreshSubscription re-fetches a subscription and stores the result.
func (m *Manager) RefreshSubscription(prof string) error {
	sub, ok := m.st.Find(prof)
	if !ok {
		return fmt.Errorf("subscription %q not found", prof)
	}
	dev, err := device.Load(m.dir)
	if err != nil {
		return fmt.Errorf("load device identity: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	fetched, err := profile.Fetch(ctx, sub.URL, sub.UserAgent, dev.Headers())
	if err != nil {
		return err
	}
	links := make([]string, 0, len(fetched.Servers))
	for _, s := range fetched.Servers {
		links = append(links, s.Raw)
	}
	entry := store.SubEntry{
		Name:           sub.Name,
		URL:            sub.URL,
		UserAgent:      sub.UserAgent,
		Title:          fetched.Title,
		SupportURL:     fetched.SupportURL,
		UpdateInterval: fetched.UpdateInterval,
		UserInfo:       fetched.UserInfo,
		UpdatedAt:      time.Now().Format(time.RFC3339),
		Links:          links,
	}
	return m.st.Upsert(entry)
}

// Subscribe returns a channel that fires on state changes (start/stop).
func (m *Manager) Subscribe() <-chan struct{} {
	ch := make(chan struct{}, 8)
	m.mu.Lock()
	m.events = append(m.events, ch)
	m.mu.Unlock()
	return ch
}

func (m *Manager) fire() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ch := range m.events {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func selectServer(servers []*link.Server, selector string) (int, error) {
	if selector == "" {
		return 0, nil
	}
	// numeric index
	var idx int
	if _, err := fmt.Sscanf(selector, "%d", &idx); err == nil && idx >= 1 && idx <= len(servers) {
		return idx - 1, nil
	}
	for i, s := range servers {
		if containsFold(s.Tag, selector) {
			return i, nil
		}
	}
	return 0, fmt.Errorf("server %q not found", selector)
}

func containsFold(s, sub string) bool {
	return len(sub) > 0 && len(s) >= len(sub) && strings.Index(strings.ToLower(s), strings.ToLower(sub)) >= 0
}

func resolveIPv4(host string) ([]string, error) {
	if ip := net.ParseIP(host); ip != nil {
		if ip.To4() == nil {
			return nil, fmt.Errorf("IPv6 server addresses are not supported yet")
		}
		return []string{host}, nil
	}
	addrs, err := net.LookupIP(host)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range addrs {
		if v4 := a.To4(); v4 != nil {
			out = append(out, v4.String())
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no IPv4 address for %q", host)
	}
	return out, nil
}
