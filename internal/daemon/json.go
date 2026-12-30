package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

func readJSON(data []byte, v any) error { return json.Unmarshal(data, v) }

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// stringsIndex is a tiny helper kept local to avoid pulling in strings for
// one call site pattern; it mirrors strings.Contains but case-insensitive use
// is handled by the caller.
func stringsIndex(s, sub string) int { return strings.Index(s, sub) }
