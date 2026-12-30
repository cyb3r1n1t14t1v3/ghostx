package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// UISettings is the persisted UI state, stored as dir/ui.json.
type UISettings struct {
	Lang       string `json:"lang"`
	Theme      string `json:"theme"`
	WebPort    int    `json:"webPort"`
	WebEnabled bool   `json:"webEnabled,omitempty"`
	Retention  string `json:"retention,omitempty"`
}

// retentions are the selectable dashboard history windows.
var retentions = []string{"5m", "1h", "24h"}

func uiPath(dir string) string { return filepath.Join(dir, "ui.json") }

// LoadUISettings reads dir/ui.json, filling defaults for missing values.
func LoadUISettings(dir string) UISettings {
	s := UISettings{Lang: "en", Theme: "dark", WebPort: 8080, Retention: "5m"}
	data, err := os.ReadFile(uiPath(dir))
	if err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s.sanitize()
}

// sanitize normalizes persisted values so a corrupt ui.json cannot break the UI.
func (s UISettings) sanitize() UISettings {
	if s.Lang != "en" && s.Lang != "ru" {
		s.Lang = "en"
	}
	if s.Theme != "dark" && s.Theme != "light" {
		s.Theme = "dark"
	}
	if s.WebPort < 1 || s.WebPort > 65535 {
		s.WebPort = 8080
	}
	ok := false
	for _, r := range retentions {
		if s.Retention == r {
			ok = true
		}
	}
	if !ok {
		s.Retention = "5m"
	}
	return s
}

// Save writes ui.json atomically.
func (s UISettings) Save(dir string) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := uiPath(dir) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, uiPath(dir))
}

// RetentionDuration converts the retention label to a duration.
func (s UISettings) RetentionDuration() time.Duration {
	switch s.Retention {
	case "1h":
		return time.Hour
	case "24h":
		return 24 * time.Hour
	default:
		return 5 * time.Minute
	}
}
