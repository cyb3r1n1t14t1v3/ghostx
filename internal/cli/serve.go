package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/config"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/logs"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/store"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/webui"
)

// newServeCmd runs the headless daemon: web API + optional autostart session.
// This is what the systemd unit executes.
func newServeCmd(deps *Deps) *cobra.Command {
	var (
		webPort   int
		webAddr   string
		webToken  string
		noWeb     bool
		autoStart bool
		prof      string
		mode      string
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the ghostx daemon (web API + session control)",
		Long: "Runs headless: starts the web UI/API on localhost and keeps the VPN\n" +
			"session under its control. Used by the systemd service\n" +
			"(`ghx service install`); also fine to run manually.",
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := storeDir()
			if err != nil {
				return err
			}
			st, err := store.Open(dir)
			if err != nil {
				return err
			}
			deps.Store = st
			cfg, err := config.Load(dir)
			if err != nil {
				return err
			}

			// Logging: file with rotation; mirrored to stdout under systemd.
			if logDir, err := logs.Dir(); err == nil {
				if lg, err := logs.Open(logDir); err == nil {
					fmt.Fprintf(os.Stderr, "logging to %s\n", lg.Path())
					defer func() { _ = lg.Close() }()
				}
			}

			mgr, err := daemon.Open(dir, st, cfg)
			if err != nil {
				return err
			}

			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			// Web server + token.
			token := webToken
			if token == "" {
				token = cfg.Web.Token
			}
			if token == "" && !noWeb {
				token = randomToken()
				cfg.Web.Token = token
				_ = saveConfigQuiet(dir, cfg)
			}
			port := webPort
			if port == 0 {
				port = cfg.Web.Port
			}
			if port == 0 {
				port = 8080
			}
			addr := webAddr
			if addr == "" {
				addr = os.Getenv("GHOSTX_WEB_ADDR")
			}
			if addr == "" {
				addr = cfg.Web.Addr
			}
			if addr == "" {
				addr = "127.0.0.1"
			}
			listenAddr := fmt.Sprintf("%s:%d", addr, port)

			var srv *webui.Server
			if !noWeb && !cfg.Web.NoWeb {
				srv, err = webui.New(mgr, st, cfg, dir, webui.Options{
					Addr:  listenAddr,
					Token: token,
				})
				if err != nil {
					return fmt.Errorf("web ui: %w", err)
				}
				if err := writeDaemonInfo(dir, daemonInfo{Addr: addr, Port: port, Token: token, PID: os.Getpid(), StartedAt: time.Now().Format(time.RFC3339)}); err != nil {
					return err
				}
				defer removeDaemonInfo(dir)

				go func() {
					fmt.Printf("Web UI: http://%s (token: %s)\n", listenAddr, token)
					fmt.Printf("MetaCubeXD UI: http://%s/ (API: same host, token from daemon.json)\n", listenAddr)
					fmt.Printf("Classic UI: http://%s/classic/\n", listenAddr)
					if addr == "0.0.0.0" {
						fmt.Println("warning: the web UI is bound to all interfaces; the token is its only guard")
					}
					if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
						fmt.Fprintf(os.Stderr, "web ui: %v\n", err)
						stop()
					}
				}()
			}

			// Autostart the session if configured or requested.
			if autoStart || cfg.Autostart.Enabled {
				p := prof
				if p == "" {
					p = cfg.Autostart.Profile
				}
				m := mode
				if m == "" {
					m = cfg.Autostart.Mode
				}
				if m == "" {
					m = cfg.Connect.Mode
				}
				if err := mgr.Start(ctx, daemon.StartOpts{Profile: p, Mode: m}); err != nil {
					fmt.Fprintf(os.Stderr, "autostart: %v\n", err)
				} else {
					fmt.Println("Session auto-started.")
				}
			}

			fmt.Println("ghostx daemon running; press Ctrl+C to stop.")
			<-ctx.Done()
			fmt.Println("\nShutting down...")
			if err := mgr.Stop(); err != nil {
				fmt.Fprintf(os.Stderr, "stop: %v\n", err)
			}
			_ = mgr.Totals().Flush()
			return nil
		},
	}
	cmd.Flags().IntVar(&webPort, "port", 0, "web UI port (default 8080)")
	cmd.Flags().StringVar(&webAddr, "addr", "", "web UI listen address (default 127.0.0.1; env GHOSTX_WEB_ADDR; config web.addr)")
	cmd.Flags().StringVar(&webToken, "token", "", "web API token (generated and saved when empty)")
	cmd.Flags().BoolVar(&noWeb, "no-web", false, "disable the web UI")
	cmd.Flags().BoolVar(&autoStart, "autostart", false, "start the VPN session on boot")
	cmd.Flags().StringVar(&prof, "profile", "", "profile to autostart")
	cmd.Flags().StringVar(&mode, "mode", "", "session mode for autostart: proxy|tun")
	return cmd
}

func randomToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func saveConfigQuiet(dir string, cfg *config.File) error {
	return cfg.Save(dir)
}
