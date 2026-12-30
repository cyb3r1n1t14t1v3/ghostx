package cli

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/apps"
)

func newAppsCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "apps",
		Short: "List running processes (for per-app routing selection)",
		RunE: func(cmd *cobra.Command, args []string) error {
			procs, err := apps.List()
			if err != nil {
				return err
			}
			unique := apps.UniqueApps(procs)
			if jsonOut {
				return printJSON(os.Stdout, unique)
			}
			w := tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0)
			fmt.Fprintln(w, "UID\tUSER\tNAME\tPID\tEXE")
			for _, p := range unique {
				fmt.Fprintf(w, "%d\t%s\t%s\t%d\t%s\n", p.UID, p.User, p.Name, p.PID, p.Exe)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output JSON")
	return cmd
}
