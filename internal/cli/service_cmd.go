package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/service"
)

func newServiceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service",
		Short: "Manage the ghostx systemd service",
		Long: "Installs and manages the systemd unit that runs `ghx serve` as a\n" +
			"system service (root required for install/uninstall).",
	}

	install := &cobra.Command{
		Use:   "install",
		Short: "Install, enable, and start the systemd service (requires root)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if os.Geteuid() != 0 {
				return fmt.Errorf("service install requires root; run: sudo ghx service install")
			}
			if err := service.Install(); err != nil {
				return err
			}
			fmt.Printf("Installed and started %s.\n", service.UnitName)
			fmt.Println("Web UI is available on http://127.0.0.1:8080 (token in the config dir / journalctl).")
			return nil
		},
	}

	uninstall := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop, disable, and remove the systemd service (requires root)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if os.Geteuid() != 0 {
				return fmt.Errorf("service uninstall requires root; run: sudo ghx service uninstall")
			}
			if err := service.Uninstall(); err != nil {
				return err
			}
			fmt.Println("Service removed.")
			return nil
		},
	}

	status := &cobra.Command{
		Use:   "status",
		Short: "Show the service status",
		RunE: func(cmd *cobra.Command, args []string) error {
			out, _ := service.Status()
			fmt.Print(out)
			return nil
		},
	}

	logs := &cobra.Command{
		Use:   "logs",
		Short: "Show recent service logs (journalctl)",
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := service.Logs(100)
			fmt.Print(out)
			return err
		},
	}

	cmd.AddCommand(install, uninstall, status, logs)
	return cmd
}
