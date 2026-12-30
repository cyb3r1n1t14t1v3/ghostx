package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/routing"
)

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func newRulesCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rules",
		Short: "Show or set per-profile application routing rules",
	}
	cmd.AddCommand(rulesShowCmd(deps), rulesSetCmd(deps))
	return cmd
}

func resolveProfileName(deps *Deps, args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	if deps != nil && deps.Store != nil {
		if a := deps.Store.Active(); a != "" {
			return a
		}
	}
	return "default"
}

func rulesShowCmd(deps *Deps) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "show [profile]",
		Short: "Show routing rules for a profile (default: active)",
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := storeDir()
			if err != nil {
				return err
			}
			prof := resolveProfileName(deps, args)
			r := daemon.LoadRules(dir, prof)
			if jsonOut {
				return printJSON(os.Stdout, r)
			}
			fmt.Printf("Profile: %s\nMode: %s\nKill switch: %v\nApps:\n", prof, r.Mode, r.KillSwitch)
			if len(r.Apps) == 0 {
				fmt.Println("  (none)")
			}
			for _, a := range r.Apps {
				name := a.Name
				if name == "" {
					name = fmt.Sprintf("uid:%d", a.UID)
				}
				fmt.Fprintf(os.Stdout, "  %s\tuid=%d\t%s\n", name, a.UID, a.Note)
			}
			_ = tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output JSON")
	return cmd
}

func rulesSetCmd(deps *Deps) *cobra.Command {
	var (
		mode       string
		appNames   []string
		appUIDs    []int
		killSwitch bool
		replace    bool
	)
	cmd := &cobra.Command{
		Use:   "set <profile>",
		Short: "Set routing rules for a profile",
		Long: "Modes:\n" +
			"  all      tunnel everything (default)\n" +
			"  only     tunnel only the listed apps\n" +
			"  exclude  tunnel everything except the listed apps\n\n" +
			"Apps are identified by process name (--app, repeatable) or UID (--uid, repeatable).\n" +
			"Takes effect on the next session start (or immediately via the TUI/web UI).",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := storeDir()
			if err != nil {
				return err
			}
			r := daemon.LoadRules(dir, args[0])
			if replace || len(appNames) > 0 || len(appUIDs) > 0 {
				r.Apps = nil
			}
			if mode != "" {
				if !routing.Mode(mode).Valid() {
					return fmt.Errorf("unknown mode %q (all|only|exclude)", mode)
				}
				r.Mode = routing.Mode(mode)
			}
			for _, n := range appNames {
				r.Apps = append(r.Apps, routing.AppRule{Name: n})
			}
			for _, u := range appUIDs {
				r.Apps = append(r.Apps, routing.AppRule{UID: u})
			}
			if cmd.Flags().Changed("kill-switch") {
				r.KillSwitch = killSwitch
			}
			if err := daemon.SaveRules(dir, args[0], r); err != nil {
				return err
			}
			fmt.Printf("Rules for %q saved: mode=%s apps=%d killSwitch=%v\n", args[0], r.Mode, len(r.Apps), r.KillSwitch)
			return nil
		},
	}
	cmd.Flags().StringVar(&mode, "mode", "", "routing mode: all|only|exclude")
	cmd.Flags().StringArrayVar(&appNames, "app", nil, "process name to include (repeatable)")
	cmd.Flags().IntSliceVar(&appUIDs, "uid", nil, "UID to include (repeatable)")
	cmd.Flags().BoolVar(&killSwitch, "kill-switch", false, "block all traffic when the tunnel is down")
	cmd.Flags().BoolVar(&replace, "replace", false, "replace the app list instead of keeping it")
	return cmd
}
