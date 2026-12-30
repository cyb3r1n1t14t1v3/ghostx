// Package apps discovers running processes for per-application routing.
// On Linux it scans /proc; on other platforms it returns an empty list.
package apps

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// Process is one running process.
type Process struct {
	PID     int    `json:"pid"`
	Name    string `json:"name"`
	Exe     string `json:"exe,omitempty"`
	Cmdline string `json:"cmdline,omitempty"`
	UID     int    `json:"uid"`
	User    string `json:"user,omitempty"`
}

// List returns the running processes, best effort. Errors reading individual
// /proc entries are skipped; only a failure to open /proc itself is fatal.
func List() ([]Process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	userCache := map[int]string{}
	nameOf := func(uid int) string {
		if n, ok := userCache[uid]; ok {
			return n
		}
		n := ""
		if u, err := user.LookupId(strconv.Itoa(uid)); err == nil {
			n = u.Username
		}
		userCache[uid] = n
		return n
	}
	var out []Process
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		p := Process{PID: pid}
		if data, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm")); err == nil {
			p.Name = strings.TrimSpace(string(data))
		}
		if link, err := os.Readlink(filepath.Join("/proc", e.Name(), "exe")); err == nil {
			p.Exe = link
		}
		if data, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline")); err == nil {
			p.Cmdline = strings.TrimSpace(strings.ReplaceAll(string(data), "\x00", " "))
		}
		if data, err := os.ReadFile(filepath.Join("/proc", e.Name(), "status")); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(line, "Uid:") {
					fields := strings.Fields(line)
					if len(fields) >= 2 {
						p.UID, _ = strconv.Atoi(fields[1])
					}
					break
				}
			}
		}
		if p.Name == "" {
			continue
		}
		p.User = nameOf(p.UID)
		out = append(out, p)
	}
	return out, nil
}

// UniqueApps collapses the process list into distinct (name, uid) apps sorted
// by name, for rule selection in UIs.
func UniqueApps(procs []Process) []Process {
	seen := map[string]bool{}
	var out []Process
	for _, p := range procs {
		key := p.Name + "\x00" + strconv.Itoa(p.UID)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	// simple insertion sort by name
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1].Name > out[j].Name; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}
