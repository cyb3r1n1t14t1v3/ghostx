// Package config manages ghostx's YAML configuration file.
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v2"
)

// Connect holds default values for connect command flags.
type Connect struct {
	Mode          string `yaml:"mode"`
	SocksPort     int    `yaml:"socks-port"`
	HTTPPort      int    `yaml:"http-port"`
	HealthCheck   bool   `yaml:"health-check"`
	CheckInterval int    `yaml:"check-interval"`
	CheckURL      string `yaml:"check-url"`
	DNSProxy      bool   `yaml:"dns-proxy"`
	NoRouting     bool   `yaml:"no-routing"`
	SkipFirewall  bool   `yaml:"skip-firewall"`
	SystemProxy   bool   `yaml:"system-proxy"`
	// AutoUpdate checks GitHub releases before connecting and installs a newer
	// build in the background (best effort; the current process keeps running).
	AutoUpdate bool `yaml:"auto-update"`
	// Exclude lists domains/IPs that bypass the tunnel; ExcludeFile is a file
	// with one entry per line (default: exclude.txt next to config.yaml).
	Exclude     []string `yaml:"exclude"`
	ExcludeFile string   `yaml:"exclude-file"`
	// DNSServers overrides the in-tunnel DNS resolvers (e.g. DoH URLs).
	DNSServers []string `yaml:"dns-servers,omitempty"`
}

// Web holds web UI server settings.
type Web struct {
	// Port is the localhost port for the web UI (0 = 8080).
	Port int `yaml:"port"`
	// Addr is the listen address; empty means 127.0.0.1. Use 0.0.0.0 to
	// expose the UI outside a container/VM (the token still guards it).
	Addr string `yaml:"addr,omitempty"`
	// Token authenticates web API clients; generated on first serve if empty.
	Token string `yaml:"token,omitempty"`
	// NoWeb disables the web UI entirely.
	NoWeb bool `yaml:"no-web,omitempty"`
}

// UI holds interface preferences shared by TUI and web UI.
type UI struct {
	// Language: "en" or "ru".
	Language string `yaml:"language,omitempty"`
	// Theme: "dark" or "light".
	Theme string `yaml:"theme,omitempty"`
	// Retention: traffic history window, "5m", "1h", or "24h".
	Retention string `yaml:"retention,omitempty"`
}

// Autostart describes a session started automatically by `ghx serve`.
type Autostart struct {
	Enabled bool   `yaml:"enabled,omitempty"`
	Profile string `yaml:"profile,omitempty"`
	Mode    string `yaml:"mode,omitempty"`
}

// File is the root config structure.
type File struct {
	Connect   Connect   `yaml:"connect"`
	Web       Web       `yaml:"web,omitempty"`
	UI        UI        `yaml:"ui,omitempty"`
	Autostart Autostart `yaml:"autostart,omitempty"`
}

// Default returns a File with sensible defaults.
func Default() *File {
	return &File{
		Connect: Connect{
			Mode:          "proxy",
			SocksPort:     10808,
			HTTPPort:      10809,
			CheckInterval: 60,
			CheckURL:      "https://cloudflare.com/cdn-cgi/trace",
			DNSProxy:      true,
			AutoUpdate:    false,
		},
	}
}

// Load reads config from dir/config.yaml. Returns default if the file doesn't exist.
func Load(dir string) (*File, error) {
	path := filepath.Join(dir, "config.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Default(), nil
		}
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	// Start from defaults so keys absent from a partial file stay at their
	// default rather than reverting to zero values.
	c := Default()
	if err := yaml.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	return c, nil
}

// Save writes the config to dir/config.yaml.
func (f *File) Save(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("config: mkdir: %w", err)
	}
	data, err := yaml.Marshal(f)
	if err != nil {
		return fmt.Errorf("config: marshal: %w", err)
	}
	path := filepath.Join(dir, "config.yaml")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("config: write: %w", err)
	}
	return os.Rename(tmp, path)
}
