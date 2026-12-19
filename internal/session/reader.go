package session

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
)

const smallFileLimit = 65536

// ProjectsDir is where Claude Code keeps one directory per project.
func ProjectsDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "projects")
}

// EncodeSlug mirrors how Claude Code names a project dir: every character that
// isn't an ASCII letter or digit becomes `-`. CC does this per UTF-16 code unit,
// so characters outside the BMP become two dashes.
func EncodeSlug(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r > 0xFFFF:
			b.WriteString("--")
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

var driveSlug = regexp.MustCompile(`^([A-Za-z])--(.*)$`)

// slugToPath is a lossy reverse of CC's project-dir slug. Used only as a last
// resort so a session never silently disappears; dashes in real directory names
// can't be distinguished from separators.
func slugToPath(slug string) string {
	if runtime.GOOS == "windows" {
		// `C:\Users\me` is stored as `C--Users-me`.
		if m := driveSlug.FindStringSubmatch(slug); m != nil {
			return m[1] + `:\` + strings.ReplaceAll(m[2], "-", `\`)
		}
	}
	return "/" + strings.ReplaceAll(strings.TrimPrefix(slug, "-"), "-", "/")
}

var (
	ansiSeq  = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	ctrlChar = regexp.MustCompile(`[\x00-\x1f\x7f]`)
)

// sanitizeName strips ANSI escapes and control characters so an odd title can't
// corrupt the TUI layout.
func sanitizeName(name string) string {
	cleaned := strings.TrimSpace(ctrlChar.ReplaceAllString(ansiSeq.ReplaceAllString(name, ""), ""))
	if cleaned == "" {
		return "(untitled)"
	}
	return cleaned
}

type logLine struct {
	Type        string `json:"type"`
	CustomTitle string `json:"customTitle"`
	AITitle     string `json:"aiTitle"`
	Cwd         any    `json:"cwd"`
	Timestamp   any    `json:"timestamp"`
}

func (l logLine) cwd() string {
	s, _ := l.Cwd.(string)
	return s
}

func (l logLine) timestamp() string {
	s, _ := l.Timestamp.(string)
	return s
}

// parseReversed parses JSON lines, newest (last) first. Unparsable lines are skipped.
func parseReversed(content string) []logLine {
	raw := strings.Split(content, "\n")
	out := make([]logLine, 0, len(raw))
	for i := len(raw) - 1; i >= 0; i-- {
		if raw[i] == "" {
			continue
		}
		var l logLine
		if json.Unmarshal([]byte(raw[i]), &l) == nil {
			out = append(out, l)
		}
	}
	return out
}

func readHead(path string, n int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, n)
	read, _ := io.ReadFull(f, buf)
	content := string(buf[:read])
	if i := strings.LastIndexByte(content, '\n'); i != -1 {
		return content[:i]
	}
	return content
}

func readTail(path string, n int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	offset := max(0, st.Size()-n)
	buf := make([]byte, st.Size()-offset)
	read, _ := f.ReadAt(buf, offset)
	content := string(buf[:read])
	if offset == 0 {
		return content
	}
	i := strings.IndexByte(content, '\n')
	if i == -1 {
		return ""
	}
	return content[i+1:]
}

// findProjectCwd finds a cwd that belongs to this project dir, i.e. encodes to its
// slug. A session's cwd can change midway and its file can move between project
// dirs, while `claude -r` only finds a session when launched from the directory
// matching the file's project dir.
func findProjectCwd(lines []logLine, slug string) string {
	for _, l := range lines {
		if c := l.cwd(); c != "" && EncodeSlug(c) == slug {
			return c
		}
	}
	return ""
}

func findAnyCwd(lines []logLine) string {
	for _, l := range lines {
		if c := l.cwd(); c != "" {
			return c
		}
	}
	return ""
}

// findTitle prefers the latest custom title (user rename), then the latest aiTitle.
func findTitle(lines []logLine) string {
	for _, l := range lines {
		if l.Type == "custom-title" && l.CustomTitle != "" {
			return l.CustomTitle
		}
	}
	return findAITitle(lines)
}

func findAITitle(lines []logLine) string {
	for _, l := range lines {
		if l.Type == "ai-title" && l.AITitle != "" {
			return l.AITitle
		}
	}
	return ""
}

func findTimestamp(lines []logLine) string {
	for _, l := range lines {
		if t := l.timestamp(); t != "" {
			return t
		}
	}
	return ""
}

// startedByProgram reports whether a session was started by a script (`claude -p`,
// the SDK) or from inside another session, such as Claude testing something. CC's
// own /resume hides these too. The first entry carrying an entrypoint decides, so a
// session the user started stays listed even if a script continues it later.
func startedByProgram(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	// The entrypoint sits within the first few KB; old sessions have none, so give
	// up after 1MB instead of reading them whole.
	r := bufio.NewReader(io.LimitReader(f, 1<<20))
	for {
		line, err := r.ReadBytes('\n')
		var l struct {
			Entrypoint    string `json:"entrypoint"`
			NestedSession bool   `json:"nestedSession"`
		}
		if json.Unmarshal(line, &l) == nil && l.Entrypoint != "" {
			return l.NestedSession || strings.HasPrefix(l.Entrypoint, "sdk-")
		}
		if err != nil {
			return false
		}
	}
}

func parseSessionFile(path, ccProjectDir string) *SessionInfo {
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	slug := filepath.Base(ccProjectDir)
	s := &SessionInfo{
		CCProjectDir: ccProjectDir,
		ID:           strings.TrimSuffix(filepath.Base(path), ".jsonl"),
		FileSize:     st.Size(),
	}
	mtime := st.ModTime().UTC().Format("2006-01-02T15:04:05.000Z")

	var matchedCwd, latestCwd, title, lastTime string
	if st.Size() <= smallFileLimit {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		lines := parseReversed(string(data))
		matchedCwd = findProjectCwd(lines, slug)
		latestCwd = findAnyCwd(lines)
		title = findTitle(lines)
		lastTime = findTimestamp(lines)
	} else {
		tail := parseReversed(readTail(path, 16384))

		// Look for a cwd belonging to this project, widening the search since recent
		// CC versions write very large lines. Otherwise keep the latest cwd seen.
		matchedCwd = findProjectCwd(tail, slug)
		latestCwd = findAnyCwd(tail)
		wider := []func() string{
			func() string { return readTail(path, 65536) },
			func() string { return readTail(path, 262144) },
			func() string { return readHead(path, 2048) },
			func() string { return readHead(path, 8192) },
			func() string { return readHead(path, 32768) },
		}
		for _, read := range wider {
			if matchedCwd != "" {
				break
			}
			lines := parseReversed(read())
			matchedCwd = findProjectCwd(lines, slug)
			if latestCwd == "" {
				latestCwd = findAnyCwd(lines)
			}
		}

		// CC re-appends title entries throughout the session, so the tail usually
		// has one; widen the tail window since large lines can sit between them.
		title = findTitle(tail)
		for _, size := range []int64{65536, 262144} {
			if title != "" || size >= st.Size() {
				break
			}
			title = findTitle(parseReversed(readTail(path, size)))
		}
		// Last resort: the first aiTitle may sit far past the head of the file.
		for _, size := range []int64{16384, 262144} {
			if title != "" {
				break
			}
			head := parseReversed(readHead(path, size))
			for i := len(head) - 1; i >= 0; i-- { // oldest first
				if head[i].Type == "ai-title" && head[i].AITitle != "" {
					title = head[i].AITitle
					break
				}
			}
		}
		lastTime = findTimestamp(tail)
	}

	realCwd := matchedCwd
	if realCwd == "" {
		realCwd = latestCwd
	}
	s.CwdMatched = matchedCwd != ""
	s.CwdInferred = realCwd == ""
	if realCwd != "" {
		s.OriginalProjectDir = realCwd
	} else {
		s.OriginalProjectDir = slugToPath(slug)
	}
	if title == "" {
		title = "(untitled)"
	}
	s.Name = sanitizeName(title)
	if lastTime == "" {
		lastTime = mtime
	}
	s.LastTime = lastTime
	return s
}

func getSessions(ccProjectDir string) []*SessionInfo {
	entries, err := os.ReadDir(ccProjectDir)
	if err != nil {
		return nil
	}
	var sessions []*SessionInfo
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".jsonl") {
			path := filepath.Join(ccProjectDir, e.Name())
			if startedByProgram(path) {
				continue
			}
			if s := parseSessionFile(path, ccProjectDir); s != nil {
				sessions = append(sessions, s)
			}
		}
	}
	sort.SliceStable(sessions, func(i, j int) bool { return sessions[i].LastTime > sessions[j].LastTime })
	return sessions
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// LoadProjects reads every project dir that has at least one listed session, most
// recently used first.
func LoadProjects() ([]ProjectWithSessions, error) {
	root := ProjectsDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		results []ProjectWithSessions
		sem     = make(chan struct{}, 8)
	)
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		ccDir := filepath.Join(root, e.Name())
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			sessions := getSessions(ccDir)
			if len(sessions) == 0 {
				return
			}
			p := buildProject(ccDir, sessions)
			mu.Lock()
			results = append(results, ProjectWithSessions{Project: p, Sessions: sessions})
			mu.Unlock()
		})
	}
	wg.Wait()

	sort.SliceStable(results, func(i, j int) bool {
		return results[i].Sessions[0].LastTime > results[j].Sessions[0].LastTime
	})
	return results, nil
}

// buildProject picks the project's directory: a cwd matching this project dir,
// then any real cwd; only falls back to the slug if no session has one.
func buildProject(ccDir string, sessions []*SessionInfo) *ProjectInfo {
	var realCwd, matched *SessionInfo
	for _, s := range sessions {
		if realCwd == nil && !s.CwdInferred {
			realCwd = s
		}
		if matched == nil && s.CwdMatched {
			matched = s
		}
	}
	source := sessions[0]
	if matched != nil {
		source = matched
	} else if realCwd != nil {
		source = realCwd
	}
	dir := source.OriginalProjectDir
	for _, s := range sessions {
		if s.CwdInferred || (source.CwdMatched && !s.CwdMatched) {
			s.OriginalProjectDir = dir
		}
	}
	return &ProjectInfo{
		CCProjectDir:       ccDir,
		OriginalProjectDir: dir,
		PathInferred:       realCwd == nil,
		PathMissing:        !isDir(dir),
	}
}
