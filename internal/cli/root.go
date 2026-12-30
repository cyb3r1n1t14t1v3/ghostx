// Package cli implements the ghx command-line interface.
package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
)

var homeDir string

// appVersion is the version of the running binary. cmd/ghx sets it at build
// time via -ldflags "-X main.version=..."; it is reported by `ghx --version`
// and used by the self-updater.
var appVersion = "dev"

// Execute runs the root command with the given context (cancelled on SIGINT).
// version is reported by `ghx --version` / `ghx version`.
func Execute(ctx context.Context, version string) error {
	return ExecuteArgs(ctx, version, nil)
}

// ExecuteArgs runs the root command against explicit args (nil means os.Args).
// The subscription store is opened from PersistentPreRunE, after cobra has
// parsed persistent flags, so the global --home override is honored.
func ExecuteArgs(ctx context.Context, version string, args []string) error {
	if version == "" {
		version = "dev"
	}
	appVersion = version
	deps := DefaultDeps(nil)
	root := newRootCmd(version, deps)
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		st, err := openStore()
		if err != nil {
			return err
		}
		deps.Store = st
		return nil
	}
	root.SetArgs(args)
	return root.ExecuteContext(ctx)
}

func newRootCmd(version string, deps *Deps) *cobra.Command {
	var interactive bool
	root := &cobra.Command{
		Use:   "ghx",
		Short: "ghostx — VLESS/VMess VPN client with TUI and web UI",
		Long: "ghx (ghostx) is a VPN client for HAPP-style subscription profiles.\n" +
			"It fetches subscriptions, parses share links (VLESS/VMess/Trojan/Shadowsocks/\n" +
			"Hysteria2 with XTLS-Reality and TLS), and connects through an embedded\n" +
			"xray-core as a local proxy or a full TUN tunnel with per-application routing.\n\n" +
			"Without arguments ghx opens the interactive TUI.",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: false,
		RunE: func(cmd *cobra.Command, args []string) error {
			if interactive {
				return runInteractive(cmd.Context(), deps)
			}
			if isTerminal() {
				return runTUI(cmd.Context())
			}
			return cmd.Help()
		},
	}
	root.Flags().BoolVarP(&interactive, "interactive", "i", false, "legacy interactive picker (sudo re-exec flow)")
	root.PersistentFlags().StringVar(&homeDir, "home", "", "config directory (default: per-user config dir + /ghostx)")
	root.AddCommand(
		newServeCmd(deps),
		newAddCmd(deps),
		newAppsCmd(),
		newRulesCmd(deps),
		newServiceCmd(),
		newSubCmd(deps),
		newListCmd(deps),
		newConnectCmd(deps),
		newConfigCmd(deps),
		newSysProxyCmd(),
		newUpdateCmd(),
		newCleanupTunCmd(),
		newConfigInitCmd(),
		newConfigShowCmd(),
	)
	for _, c := range newDaemonCmds(deps) {
		root.AddCommand(c)
	}
	return root
}

// isTerminal reports whether stdin+stdout are a TTY (needed to open the TUI).
func isTerminal() bool {
	return isatty.IsTerminal(os.Stdin.Fd()) && isatty.IsTerminal(os.Stdout.Fd())
}

// storeDir resolves the config directory: the --home override, or the default.
func storeDir() (string, error) {
	if homeDir != "" {
		return homeDir, nil
	}
	return store.DefaultDir()
}

func openStore() (*store.Store, error) {
	dir, err := storeDir()
	if err != nil {
		return nil, err
	}
	return store.Open(dir)
}

// resolveSub returns the named subscription, or the active one when name is "".
func resolveSub(st Store, name string) (store.SubEntry, error) {
	if name == "" {
		name = st.Active()
	}
	if name == "" {
		return store.SubEntry{}, fmt.Errorf("no subscription specified and none is active; add one with 'ghx sub add <url>'")
	}
	sub, ok := st.Find(name)
	if !ok {
		return store.SubEntry{}, fmt.Errorf("subscription %q not found", name)
	}
	return sub, nil
}
