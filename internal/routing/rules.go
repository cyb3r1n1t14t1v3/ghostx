// Package routing implements per-application tunnel routing: which processes
// (by UID, resolved from process names) go through the tunnel, based on a
// per-profile mode: all, only (selected), or exclude (selected).
package routing

import (
	"fmt"
	"sort"
	"strings"
)

// Mode is the per-profile routing mode.
type Mode string

const (
	// ModeAll tunnels every application.
	ModeAll Mode = "all"
	// ModeOnly tunnels only the selected applications.
	ModeOnly Mode = "only"
	// ModeExclude tunnels everything except the selected applications.
	ModeExclude Mode = "exclude"
)

// Valid reports whether m is a known mode.
func (m Mode) Valid() bool {
	switch m {
	case ModeAll, ModeOnly, ModeExclude:
		return true
	}
	return false
}

// AppRule selects applications by UID or process name.
type AppRule struct {
	// Name is the process name (as in /proc/<pid>/comm), optional.
	Name string `json:"name,omitempty"`
	// UID is the numeric user id, optional.
	UID int `json:"uid,omitempty"`
	// Note is a free-form label for the UI.
	Note string `json:"note,omitempty"`
}

// Key returns a stable identity for deduplication.
func (r AppRule) Key() string {
	name := strings.ToLower(strings.TrimSpace(r.Name))
	if name != "" {
		return "name:" + name
	}
	if r.UID > 0 {
		return fmt.Sprintf("uid:%d", r.UID)
	}
	return ""
}

// Rules is the per-profile routing configuration.
type Rules struct {
	Mode       Mode      `json:"mode"`
	Apps       []AppRule `json:"apps,omitempty"`
	KillSwitch bool      `json:"killSwitch,omitempty"`
}

// Normalize validates and deduplicates the rule set.
func (r *Rules) Normalize() error {
	if r.Mode == "" {
		r.Mode = ModeAll
	}
	if !r.Mode.Valid() {
		return fmt.Errorf("routing: unknown mode %q", r.Mode)
	}
	seen := map[string]bool{}
	out := r.Apps[:0]
	for _, a := range r.Apps {
		k := a.Key()
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, a)
	}
	r.Apps = out
	if r.Mode != ModeAll && len(r.Apps) == 0 && r.Mode == ModeOnly {
		return fmt.Errorf("routing: mode %q requires at least one app", r.Mode)
	}
	sort.Slice(r.Apps, func(i, j int) bool { return r.Apps[i].Key() < r.Apps[j].Key() })
	return nil
}

// TunnelMark is the netfilter mark used for app-based tunnel steering.
const TunnelMark = 0x666

// Chain is the iptables chain name for app marks.
const Chain = "GHOSTX_APPS"

// KSChain is the iptables chain for the kill switch.
const KSChain = "GHOSTX_KS"
