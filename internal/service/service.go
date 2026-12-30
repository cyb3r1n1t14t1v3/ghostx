// Package service installs and manages the ghostx systemd system service.
package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// UnitName is the systemd unit file name.
const UnitName = "ghostx.service"

// UnitTemplate renders the systemd unit. exePath is the absolute path to the
// ghx binary; the service runs the headless daemon.
func UnitTemplate(exePath string) string {
	return fmt.Sprintf(`[Unit]
Description=GhostX VPN daemon (VLESS/VMess via embedded xray)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s serve
Restart=on-failure
RestartSec=3
Environment=GHOSTX_SERVICE=1

[Install]
WantedBy=multi-user.target
`, exePath)
}

// UnitPath returns the system unit file path.
func UnitPath() string {
	return filepath.Join("/etc/systemd/system", UnitName)
}

// Installed reports whether the unit file exists.
func Installed() bool {
	_, err := os.Stat(UnitPath())
	return err == nil
}

// Install writes the unit file, reloads systemd, and enables the service.
// Requires root.
func Install() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("service: locate executable: %w", err)
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return fmt.Errorf("service: resolve executable: %w", err)
	}
	if err := os.WriteFile(UnitPath(), []byte(UnitTemplate(exe)), 0o644); err != nil {
		return fmt.Errorf("service: write unit: %w", err)
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := run("systemctl", "enable", UnitName); err != nil {
		return err
	}
	return run("systemctl", "start", UnitName)
}

// Uninstall stops, disables, and removes the unit file. Requires root.
func Uninstall() error {
	_ = run("systemctl", "stop", UnitName)
	_ = run("systemctl", "disable", UnitName)
	if err := os.Remove(UnitPath()); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("service: remove unit: %w", err)
	}
	return run("systemctl", "daemon-reload")
}

// Status returns the systemctl status output for the unit.
func Status() (string, error) {
	out, err := exec.Command("systemctl", "status", UnitName, "--no-pager", "--full").CombinedOutput()
	return string(out), err
}

// Start starts the unit. Requires root (or polkit).
func Start() error { return run("systemctl", "start", UnitName) }

// Stop stops the unit. Requires root (or polkit).
func Stop() error { return run("systemctl", "stop", UnitName) }

// Restart restarts the unit.
func Restart() error { return run("systemctl", "restart", UnitName) }

// Logs returns the journal for the unit (best effort, bounded).
func Logs(lines int) (string, error) {
	if lines <= 0 {
		lines = 100
	}
	out, err := exec.Command("journalctl", "-u", UnitName, "--no-pager", "-n", fmt.Sprint(lines)).CombinedOutput()
	return string(out), err
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
