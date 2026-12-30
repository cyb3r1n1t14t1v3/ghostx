package cli

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// daemonInfo is the discovery file written by `ghx serve` into the config dir.
type daemonInfo struct {
	Addr      string `json:"addr,omitempty"`
	Port      int    `json:"port"`
	Token     string `json:"token"`
	PID       int    `json:"pid"`
	StartedAt string `json:"startedAt"`
}

func daemonInfoPath(dir string) string { return filepath.Join(dir, "daemon.json") }

func writeDaemonInfo(dir string, info daemonInfo) error {
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(daemonInfoPath(dir), data, 0o600)
}

func readDaemonInfo(dir string) (*daemonInfo, error) {
	data, err := os.ReadFile(daemonInfoPath(dir))
	if err != nil {
		return nil, err
	}
	var info daemonInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

func removeDaemonInfo(dir string) { _ = os.Remove(daemonInfoPath(dir)) }

// daemonAlive probes the daemon's status endpoint.
func daemonAlive(info *daemonInfo) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", info.Port), 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// daemonRequest calls the daemon API and decodes the JSON response into out.
func daemonRequest(info *daemonInfo, method, path string, body any, out any) error {
	return daemonRequestTimeout(info, method, path, body, out, 10*time.Second)
}

// daemonRequestTimeout is daemonRequest with an explicit client timeout; long
// operations like session start (health checks included) need more than the
// default 10s.
func daemonRequestTimeout(info *daemonInfo, method, path string, body any, out any, timeout time.Duration) error {
	client := &http.Client{Timeout: timeout}
	var reader *strings.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = strings.NewReader(string(data))
	} else {
		reader = strings.NewReader("")
	}
	url := fmt.Sprintf("http://127.0.0.1:%d%s", info.Port, path)
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+info.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("daemon not reachable at %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var errBody struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&errBody)
		if errBody.Error != "" {
			return fmt.Errorf("%s", errBody.Error)
		}
		return fmt.Errorf("daemon returned HTTP %d", resp.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func newDaemonCmds(deps *Deps) []*cobra.Command {
	return []*cobra.Command{startCmd(), stopCmd(), statusCmd()}
}

func startCmd() *cobra.Command {
	var mode, server string
	cmd := &cobra.Command{
		Use:   "start [profile]",
		Short: "Start the VPN session (via running daemon, or foreground)",
		Long: "If a ghostx daemon is running (`ghx serve`, typically under systemd),\n" +
			"the session is started through it. Otherwise the command connects in the\n" +
			"foreground until interrupted, like `ghx connect`.",
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := storeDir()
			if err != nil {
				return err
			}
			if info, err := readDaemonInfo(dir); err == nil && daemonAlive(info) {
				prof := ""
				if len(args) > 0 {
					prof = args[0]
				}
				var st map[string]any
				if err := daemonRequest(info, "POST", "/api/start",
					map[string]any{"profile": prof, "server": server, "mode": mode}, &st); err != nil {
					return err
				}
				fmt.Println("Session started.")
				return nil
			}
			return fmt.Errorf("no ghostx daemon running; start one with 'ghx serve' (or 'ghx service install'), or connect in the foreground with 'ghx connect'")
		},
	}
	cmd.Flags().StringVarP(&mode, "mode", "m", "", "connection mode: proxy or tun")
	cmd.Flags().StringVar(&server, "server", "", "server selector (index or tag substring)")
	return cmd
}

func stopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the running VPN session",
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := storeDir()
			if err != nil {
				return err
			}
			info, err := readDaemonInfo(dir)
			if err != nil || !daemonAlive(info) {
				return fmt.Errorf("no ghostx daemon running; start one with 'ghx serve'")
			}
			var st map[string]any
			if err := daemonRequest(info, "POST", "/api/stop", nil, &st); err != nil {
				return err
			}
			fmt.Println("Session stopped.")
			return nil
		},
	}
}

func statusCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show VPN session status",
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := storeDir()
			if err != nil {
				return err
			}
			info, err := readDaemonInfo(dir)
			if err != nil || !daemonAlive(info) {
				if jsonOut {
					return printJSON(os.Stdout, map[string]any{"state": "stopped", "daemon": false})
				}
				fmt.Println("ghostx: stopped (no daemon running)")
				return nil
			}
			var st map[string]any
			if err := daemonRequest(info, "GET", "/api/status", nil, &st); err != nil {
				return err
			}
			if jsonOut {
				return printJSON(os.Stdout, st)
			}
			state, _ := st["state"].(string)
			fmt.Printf("State: %s\n", state)
			if state == "running" {
				for _, k := range []string{"mode", "profile", "server", "protocol", "address", "socksPort", "routingMode", "startedAt"} {
					if v, ok := st[k]; ok && v != nil && fmt.Sprint(v) != "" {
						fmt.Printf("%-12s %v\n", k+":", v)
					}
				}
				fmt.Printf("%-12s %.1f KB/s up, %.1f KB/s down\n", "rates:",
					toFloat(st["upRate"])/1024, toFloat(st["downRate"])/1024)
				fmt.Printf("%-12s %s up, %s down (session)\n", "session:",
					humanBytes(int64(toFloat(st["sessionUp"]))), humanBytes(int64(toFloat(st["sessionDown"]))))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output JSON")
	return cmd
}

func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}

func humanBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}
