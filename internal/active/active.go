// Package active finds the sessions Claude Code is currently running.
package active

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ayii0111/claude-resume/internal/session"
)

// Set is what is running right now.
type Set struct {
	// Sessions holds the IDs of running sessions.
	Sessions map[string]bool
	// Slugs holds the project-dir slugs of the folders running sessions work in,
	// which also covers a session that hasn't written a transcript yet.
	Slugs map[string]bool
}

// sessionsDir holds one [pid].json per running claude process.
func sessionsDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "sessions")
}

// Scan reads the running sessions. PID files stay behind after a crash, so each
// PID is checked.
func Scan() Set {
	set := Set{Sessions: map[string]bool{}, Slugs: map[string]bool{}}
	dir := sessionsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return set
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var data struct {
			PID       *float64 `json:"pid"`
			SessionID string   `json:"sessionId"`
			Cwd       string   `json:"cwd"`
		}
		if json.Unmarshal(raw, &data) != nil || data.SessionID == "" {
			continue
		}
		// PID from the field, falling back to the filename ([pid].json).
		pid := 0
		if data.PID != nil {
			pid = int(*data.PID)
		} else {
			pid, _ = strconv.Atoi(strings.TrimSuffix(e.Name(), ".json"))
		}
		if pid > 0 && pidAlive(pid) {
			set.Sessions[data.SessionID] = true
			if data.Cwd != "" {
				set.Slugs[session.EncodeSlug(data.Cwd)] = true
			}
		}
	}
	return set
}

// Equal reports whether two scans found the same things running.
func Equal(a, b Set) bool {
	return sameKeys(a.Sessions, b.Sessions) && sameKeys(a.Slugs, b.Slugs)
}

func sameKeys(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}
