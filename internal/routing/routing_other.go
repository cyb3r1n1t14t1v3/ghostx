//go:build !linux

package routing

// Applier is a no-op on non-Linux platforms.
type Applier struct{}

// NewApplier creates a no-op applier.
func NewApplier(table, rulePref, serverIP string) *Applier { return &Applier{} }

// Apply is a no-op.
func (a *Applier) Apply(r *Rules) error { return nil }

// Cleanup is a no-op.
func (a *Applier) Cleanup() {}
