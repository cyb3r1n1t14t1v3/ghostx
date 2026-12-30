//go:build linux

package routing

import (
	"fmt"
	"os/exec"
	"strings"
)

// Applier installs and removes the kernel rules that steer per-app traffic
// into (or out of) the tunnel routing table installed by the tunnel package.
type Applier struct {
	table    string // tunnel routing table (e.g. "100")
	rulePref string // priority of the tunnel "from all" rule (e.g. "32760")
	serverIP string // VPN server IP, always allowed (kill switch exemption)
	applied  bool
	ksOn     bool
	marked   []string // uids currently marked
}

// NewApplier creates an applier for the tunnel table. table and rulePref must
// match the tunnel package's values.
func NewApplier(table, rulePref, serverIP string) *Applier {
	return &Applier{table: table, rulePref: rulePref, serverIP: serverIP}
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func try(name string, args ...string) error { return run(name, args...) }

// Apply installs the rules for the given rule set. mode all is a no-op beyond
// ensuring stale rules are removed.
func (a *Applier) Apply(r *Rules) error {
	a.Cleanup()

	// Ensure the mark chain exists and is flushed.
	if err := run("iptables", "-t", "mangle", "-N", Chain); err != nil {
		// Chain may already exist.
		if !strings.Contains(err.Error(), "already exists") {
			return err
		}
	}
	_ = run("iptables", "-t", "mangle", "-F", Chain)
	_ = run("iptables", "-t", "mangle", "-D", "OUTPUT", "-j", Chain)
	if err := run("iptables", "-t", "mangle", "-I", "OUTPUT", "1", "-j", Chain); err != nil {
		return err
	}

	switch r.Mode {
	case ModeAll:
		// Everything already goes through the tunnel via the "from all" rule.
	case ModeOnly:
		// Replace the blanket tunnel rule with a mark-based one.
		if err := run("ip", "rule", "del", "pref", a.rulePref); err != nil {
			return fmt.Errorf("remove blanket tunnel rule: %w", err)
		}
		if err := run("ip", "rule", "add", "pref", a.rulePref, "fwmark", fmt.Sprintf("0x%x", TunnelMark), "lookup", a.table); err != nil {
			return fmt.Errorf("add mark tunnel rule: %w", err)
		}
		if err := a.markApps(r.Apps); err != nil {
			return err
		}
	case ModeExclude:
		// Keep the blanket rule, but send marked (excluded) apps to main first.
		if err := run("ip", "rule", "add", "pref", "32750", "fwmark", fmt.Sprintf("0x%x", TunnelMark), "lookup", "main"); err != nil {
			return fmt.Errorf("add bypass rule: %w", err)
		}
		if err := a.markApps(r.Apps); err != nil {
			return err
		}
	}

	if r.KillSwitch {
		if err := a.applyKillSwitch(); err != nil {
			return err
		}
	}
	a.applied = true
	return nil
}

// markApps adds owner-match MARK rules for each app's UIDs.
func (a *Applier) markApps(apps []AppRule) error {
	for _, app := range apps {
		if app.UID <= 0 {
			continue
		}
		mark := fmt.Sprintf("--set-mark=0x%x", TunnelMark)
		if err := run("iptables", "-t", "mangle", "-A", Chain, "-m", "owner", "--uid-owner", fmt.Sprint(app.UID), "-j", "MARK", mark); err != nil {
			return err
		}
		a.marked = append(a.marked, fmt.Sprint(app.UID))
	}
	return nil
}

// applyKillSwitch installs a default-deny OUTPUT chain that exempts loopback,
// the VPN server, and established traffic. It is removed by Cleanup.
func (a *Applier) applyKillSwitch() error {
	if err := run("iptables", "-N", KSChain); err != nil && !strings.Contains(err.Error(), "already exists") {
		return err
	}
	_ = run("iptables", "-F", KSChain)
	rules := [][]string{
		{"-o", "lo", "-j", "ACCEPT"},
		{"-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT"},
	}
	if a.serverIP != "" {
		rules = append(rules, []string{"-d", a.serverIP, "-j", "ACCEPT"})
	}
	for _, uid := range a.marked {
		rules = append(rules, []string{"-m", "owner", "--uid-owner", uid, "-j", "ACCEPT"})
	}
	rules = append(rules, []string{"-j", "DROP"})
	for _, r := range rules {
		args := append([]string{"-A", KSChain}, r...)
		if err := run("iptables", args...); err != nil {
			return err
		}
	}
	if err := run("iptables", "-D", "OUTPUT", "-j", KSChain); err != nil {
		// not present yet; fine
	}
	if err := run("iptables", "-I", "OUTPUT", "1", "-j", KSChain); err != nil {
		return err
	}
	a.ksOn = true
	return nil
}

// Cleanup removes every rule the applier installed.
func (a *Applier) Cleanup() {
	if a.ksOn {
		_ = run("iptables", "-D", "OUTPUT", "-j", KSChain)
		_ = run("iptables", "-F", KSChain)
		_ = run("iptables", "-X", KSChain)
		a.ksOn = false
	}
	_ = run("iptables", "-t", "mangle", "-D", "OUTPUT", "-j", Chain)
	_ = run("iptables", "-t", "mangle", "-F", Chain)
	_ = run("iptables", "-t", "mangle", "-X", Chain)
	if a.applied {
		// Remove mark-based rules we may have added; ignore missing ones.
		_ = try("ip", "rule", "del", "pref", "32750")
		_ = try("ip", "rule", "del", "pref", a.rulePref, "fwmark", fmt.Sprintf("0x%x", TunnelMark))
		a.applied = false
	}
	a.marked = nil
}
