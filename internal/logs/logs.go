// Package logs writes the daemon log to ~/.local/state/ghostx/ghostx.log with
// size-based rotation, and mirrors to stdout when running as a systemd service
// (journalctl picks it up).
package logs

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// MaxBytes is the size at which the log rotates.
const MaxBytes = 5 << 20 // 5 MiB

// MaxBackups is how many rotated files are kept.
const MaxBackups = 5

// Logger is a rotating file logger.
type Logger struct {
	mu   sync.Mutex
	dir  string
	path string
	file *os.File
	w    io.Writer
	size int64
}

func timeNow() string {
	return time.Now().Format("2006-01-02 15:04:05")
}

// Dir returns the state directory for logs ($XDG_STATE_HOME or ~/.local/state).
func Dir() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "state")
	}
	dir := filepath.Join(base, "ghostx")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// Open opens (creating) the log file in dir, appending.
func Open(dir string) (*Logger, error) {
	path := filepath.Join(dir, "ghostx.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	w := io.Writer(f)
	if os.Getenv("GHOSTX_SERVICE") != "" {
		// Mirror to stdout for journalctl under systemd.
		w = io.MultiWriter(f, os.Stdout)
	}
	return &Logger{dir: dir, path: path, file: f, w: w, size: st.Size()}, nil
}

// Path returns the log file path.
func (l *Logger) Path() string { return l.path }

// Write appends a log line with a timestamp; rotates when too large.
func (l *Logger) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := []byte(fmt.Sprintf("%s %s", timeNow(), p))
	n, err := l.w.Write(line)
	l.size += int64(len(line))
	if l.size > MaxBytes {
		l.rotate()
	}
	return n, err
}

func (l *Logger) rotate() {
	_ = l.file.Close()
	for i := MaxBackups - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", l.path, i), fmt.Sprintf("%s.%d", l.path, i+1))
	}
	_ = os.Rename(l.path, l.path+".1")
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		// Fall back to discarding.
		l.w = io.Discard
		l.size = 0
		return
	}
	w := io.Writer(f)
	if os.Getenv("GHOSTX_SERVICE") != "" {
		w = io.MultiWriter(f, os.Stdout)
	}
	l.file = f
	l.w = w
	l.size = 0
}

// Close closes the underlying file.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		return l.file.Close()
	}
	return nil
}
