// Package stats tracks VPN traffic: live rates, history windows for graphs,
// and persistent totals (session, month, per profile).
package stats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// Sample is one point in the traffic history.
type Sample struct {
	T         time.Time `json:"t"`
	UpRate    float64   `json:"up"`   // bytes per second
	DownRate  float64   `json:"down"` // bytes per second
	UpTotal   int64     `json:"ut"`   // cumulative up bytes at sample time
	DownTotal int64     `json:"dt"`
}

// Tracker holds atomic byte counters. Rates are derived by diffing counters
// between ticks.
type Tracker struct {
	up   atomic.Int64
	down atomic.Int64
}

// Add records a byte delta.
func (t *Tracker) Add(up, down int64) {
	t.up.Add(up)
	t.down.Add(down)
}

// Totals returns the current cumulative counters.
func (t *Tracker) Totals() (up, down int64) {
	return t.up.Load(), t.down.Load()
}

// Reset zeroes the counters.
func (t *Tracker) Reset() {
	t.up.Store(0)
	t.down.Store(0)
}

// History is a bounded ring of samples. Retention windows drop old samples;
// the underlying slice is trimmed lazily on Push.
type History struct {
	mu       sync.Mutex
	samples  []Sample
	maxAge   time.Duration
	maxCount int
}

// NewHistory creates a history keeping at most maxAge of samples, capped at
// maxCount points (rate samples are pushed once per second).
func NewHistory(maxAge time.Duration, maxCount int) *History {
	if maxCount <= 0 {
		maxCount = 86400
	}
	return &History{maxAge: maxAge, maxCount: maxCount}
}

// Push appends a sample and trims anything older than the retention window.
func (h *History) Push(s Sample) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.samples = append(h.samples, s)
	cutoff := time.Now().Add(-h.maxAge)
	i := 0
	for i < len(h.samples) && h.samples[i].T.Before(cutoff) {
		i++
	}
	if i > 0 || len(h.samples) > h.maxCount {
		trimmed := h.samples[i:]
		if len(trimmed) > h.maxCount {
			trimmed = trimmed[len(trimmed)-h.maxCount:]
		}
		h.samples = trimmed
	}
}

// Window returns samples from the last d duration.
func (h *History) Window(d time.Duration) []Sample {
	h.mu.Lock()
	defer h.mu.Unlock()
	cutoff := time.Now().Add(-d)
	out := make([]Sample, 0, len(h.samples))
	for _, s := range h.samples {
		if !s.T.Before(cutoff) {
			out = append(out, s)
		}
	}
	return out
}

// Len returns the number of stored samples.
func (h *History) Len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.samples)
}

// ProfileTotals are the persistent per-profile counters.
type ProfileTotals struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// Totals is the persisted stats document (stats.json in the config dir).
type Totals struct {
	MonthKey  string                   `json:"monthKey"` // "2006-01" format; month counters reset on change
	MonthUp   int64                    `json:"monthUp"`
	MonthDown int64                    `json:"monthDown"`
	Profiles  map[string]ProfileTotals `json:"profiles,omitempty"`
	UpdatedAt time.Time                `json:"updatedAt,omitempty"`
}

// TotalsStore persists Totals to disk.
type TotalsStore struct {
	mu    sync.Mutex
	path  string
	data  Totals
	dirty bool
}

// OpenTotals loads totals from dir/stats.json, resetting month counters when
// the month changed.
func OpenTotals(dir string) (*TotalsStore, error) {
	path := filepath.Join(dir, "stats.json")
	ts := &TotalsStore{path: path, data: Totals{Profiles: map[string]ProfileTotals{}}}
	data, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(data, &ts.data)
	}
	if ts.data.Profiles == nil {
		ts.data.Profiles = map[string]ProfileTotals{}
	}
	key := time.Now().Format("2006-01")
	if ts.data.MonthKey != key {
		ts.data.MonthKey = key
		ts.data.MonthUp = 0
		ts.data.MonthDown = 0
	}
	return ts, nil
}

// Add records deltas into the month and profile counters.
func (s *TotalsStore) Add(profile string, up, down int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := time.Now().Format("2006-01")
	if s.data.MonthKey != key {
		s.data.MonthKey = key
		s.data.MonthUp = 0
		s.data.MonthDown = 0
	}
	s.data.MonthUp += up
	s.data.MonthDown += down
	p := s.data.Profiles[profile]
	p.Up += up
	p.Down += down
	s.data.Profiles[profile] = p
	s.dirty = true
}

// Snapshot returns a copy of the totals document.
func (s *TotalsStore) Snapshot() Totals {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.data
	out.Profiles = make(map[string]ProfileTotals, len(s.data.Profiles))
	for k, v := range s.data.Profiles {
		out.Profiles[k] = v
	}
	return out
}

// Flush writes the totals to disk when dirty.
func (s *TotalsStore) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil
	}
	s.data.UpdatedAt = time.Now()
	data, err := json.MarshalIndent(&s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
