package ops

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ayii0111/claude-resume/internal/session"
)

// claudeJSONPath is Claude Code's global config, which keeps per-project state
// (trust, MCP servers, last-session stats) keyed by the project's absolute path.
func claudeJSONPath() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, ".claude.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude.json")
}

// RemoveClaudeJSONProjects removes the `projects` entries of ~/.claude.json whose
// path belongs to this cc project dir (encodes to its slug) and returns how many
// went. Only those entries are cut out of the file's text, so everything else
// keeps its bytes and order.
func RemoveClaudeJSONProjects(ccProjectDir string) (int, error) {
	path := claudeJSONPath()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	slug := filepath.Base(ccProjectDir)
	out, removed, err := cutProjects(data, func(key string) bool { return session.EncodeSlug(key) == slug })
	if err != nil || removed == 0 {
		return 0, err
	}
	if !json.Valid(out) {
		return 0, errors.New("~/.claude.json 修改後格式異常，未寫入")
	}
	return removed, writeAtomic(path, out)
}

// cutProjects returns data without the members of its top-level `projects` object
// whose key matches drop.
func cutProjects(data []byte, drop func(string) bool) ([]byte, int, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, 0, errors.New("~/.claude.json 不是 JSON 物件")
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, 0, err
		}
		if t != "projects" {
			if err := skipValue(dec); err != nil {
				return nil, 0, err
			}
			continue
		}
		if t, err := dec.Token(); err != nil || t != json.Delim('{') {
			return data, 0, nil // `projects` isn't an object: nothing to remove
		}
		open := dec.InputOffset() // just past `{`

		// Each member's text runs from the end of the previous value (or the `{`) to
		// the end of its own value: whitespace, a comma unless first, key and value.
		// Offsets are taken right after a value, since More() skips whitespace ahead.
		type member struct {
			text []byte
			keep bool
		}
		var members []member
		prev := open
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, 0, err
			}
			key, _ := kt.(string)
			if err := skipValue(dec); err != nil {
				return nil, 0, err
			}
			end := int64(dec.InputOffset())
			members = append(members, member{dropComma(data[prev:end]), !drop(key)})
			prev = end
		}
		tail := prev // whitespace before `}`, then the rest of the file

		var b bytes.Buffer
		b.Write(data[:open])
		removed, first := 0, true
		for _, m := range members {
			if !m.keep {
				removed++
				continue
			}
			if !first {
				b.WriteByte(',')
			}
			b.Write(m.text)
			first = false
		}
		b.Write(data[tail:])
		return b.Bytes(), removed, nil
	}
	return data, 0, nil
}

// dropComma removes the separator comma (if any) that precedes a member's key.
func dropComma(text []byte) []byte {
	i := 0
	for i < len(text) && (text[i] == ' ' || text[i] == '\t' || text[i] == '\n' || text[i] == '\r') {
		i++
	}
	if i < len(text) && text[i] == ',' {
		return append(append([]byte{}, text[:i]...), text[i+1:]...)
	}
	return text
}

func skipValue(dec *json.Decoder) error {
	var raw json.RawMessage
	return dec.Decode(&raw)
}

// writeAtomic replaces path through a temp file in the same dir, keeping its mode,
// so a crash or a concurrent reader never sees a half-written file.
func writeAtomic(path string, data []byte) error {
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".claude.json.cr-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("寫入 ~/.claude.json 失敗：%w", err)
	}
	return nil
}
