package cli

import (
	"fmt"
	"os/exec"

	"github.com/spf13/cobra"
)

func newCleanupTunCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "cleanup-tun",
		Short: "Remove stale TUN device and routes left by a crash (Linux, requires root)",
		Long: "If ghx was killed with SIGKILL during TUN mode, the tghx device,\n" +
			"routes, and iptables rules may remain. This command cleans them up.\n\n" +
			"  sudo ghx cleanup-tun",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Flush ghx's dedicated routing table.
			_ = runCmd("ip", "route", "flush", "table", "100")
			_ = runCmd("ip", "rule", "del", "from", "all", "table", "100")

			// Remove iptables FORWARD rules.
			_ = runCmd("iptables", "-D", "FORWARD", "-i", "tghx", "-j", "ACCEPT")
			_ = runCmd("iptables", "-D", "FORWARD", "-o", "tghx", "-j", "ACCEPT")

			// Delete the TUN device.
			if err := runCmd("ip", "link", "del", "tghx"); err != nil {
				// Device may already be gone — not an error.
				fmt.Println("TUN device tghx not found (already cleaned up).")
			} else {
				fmt.Println("TUN device tghx removed.")
			}

			fmt.Println("All ghx TUN routes cleared.")
			return nil
		},
	}
}

// runCmd executes a command; errors are printed but not returned (best-effort cleanup).
func runCmd(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Printf("warning: %s %v: %v\n", name, args, err)
		if len(out) > 0 {
			fmt.Printf("  %s\n", string(out))
		}
		return err
	}
	return nil
}
