package cli

import (
	"context"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/tui"
)

// runTUI opens the interactive TUI against the given config dir.
func runTUI(ctx context.Context) error {
	dir, err := storeDir()
	if err != nil {
		return err
	}
	if _, err := store.Open(dir); err != nil {
		return err
	}
	return tui.Run(ctx, dir)
}
