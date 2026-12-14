// Package active finds the sessions Claude Code is currently running.
package active

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// sessionsDir holds one [pid].json per running claude process.
func sessionsDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "sessions")
}

// Scan returns the IDs of sessions whose claude process is still alive. PID files
// stay behind after a crash, so each PID is checked.
func Scan() map[string]bool {
	set := map[string]bool{}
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
			set[data.SessionID] = true
		}
	}
	return set
}

// Equal reports whether two active sets hold the same IDs.
func Equal(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for id := range a {
		if !b[id] {
			return false
		}
	}
	return true
}
