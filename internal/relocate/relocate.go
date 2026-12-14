// Package relocate looks for where a project dir that no longer exists went:
// a same-named directory (moved), or one holding the files its sessions used (renamed).
package relocate

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ayii0111/cc-session-manager/internal/session"
)

// Directories never worth descending into when looking for a moved project.
var skipDirs = []string{"node_modules", "Library", "Applications", "AppData", ".git", "dist", "build", "target", "vendor"}

const (
	maxDepth   = 8
	maxResults = 5
	timeLimit  = 5 * time.Second
)

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Session logs on Windows hold `\` paths; compare everything with `/`.
func toSlash(p string) string { return strings.ReplaceAll(p, `\`, "/") }

func searchWithFd(root, name string) ([]string, bool) {
	args := []string{"--type", "d", "--glob", "--no-ignore", "--absolute-path", "--case-sensitive",
		"--max-depth", strconv.Itoa(maxDepth)}
	for _, d := range skipDirs {
		args = append(args, "--exclude", d)
	}
	args = append(args, name, root)
	for _, bin := range []string{"fd", "fdfind"} {
		if _, err := exec.LookPath(bin); err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
		// A timeout still leaves whatever was found so far in the output.
		out, _ := exec.CommandContext(ctx, bin, args...).Output()
		cancel()
		var found []string
		for _, line := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
			if line = strings.TrimRight(line, `\/`); line != "" {
				found = append(found, line)
			}
		}
		return found, true
	}
	return nil, false
}

// searchWithWalk is the fallback when fd isn't installed: breadth-first, skipping
// hidden and heavy dirs.
func searchWithWalk(root, name string) []string {
	var found []string
	deadline := time.Now().Add(timeLimit)
	level := []string{root}
	for depth := 1; depth <= maxDepth && len(level) > 0 && time.Now().Before(deadline); depth++ {
		var next []string
		for _, dir := range level {
			if !time.Now().Before(deadline) {
				break
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || contains(skipDirs, e.Name()) {
					continue
				}
				full := filepath.Join(dir, e.Name())
				if e.Name() == name {
					found = append(found, full)
				}
				next = append(next, full)
			}
		}
		level = next
	}
	return found
}

// sharedPrefix counts the leading path segments two paths share.
func sharedPrefix(a, b string) int {
	pa := strings.Split(a, string(filepath.Separator))
	pb := strings.Split(b, string(filepath.Separator))
	i := 0
	for i < len(pa) && i < len(pb) && pa[i] == pb[i] {
		i++
	}
	return i
}

// FindSameNameDirs lists directories under home with the same name as a project
// dir that no longer exists — likely where it was moved. Closest to the old location first.
func FindSameNameDirs(missingDir string) []string {
	name := filepath.Base(missingDir)
	home, _ := os.UserHomeDir()
	if name == "" || name == "." || name == string(filepath.Separator) {
		return nil
	}
	results, ok := searchWithFd(home, name)
	if !ok {
		results = searchWithWalk(home, name)
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range results {
		if !seen[p] && p != missingDir && isDir(p) {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := sharedPrefix(out[i], missingDir), sharedPrefix(out[j], missingDir)
		if si != sj {
			return si > sj
		}
		return len(out[i]) < len(out[j])
	})
	if len(out) > maxResults {
		out = out[:maxResults]
	}
	return out
}

// Files nearly every project has; matching them says nothing about which project it is.
var genericFiles = []string{
	"package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "tsconfig.json",
	"README.md", "readme.md", "CLAUDE.md", "AGENTS.md", "LICENSE", ".gitignore", ".env",
	"index.ts", "index.js", "main.ts", "main.js", "main.py", "Makefile", "Cargo.toml", "go.mod",
}
var ignoredSegments = []string{"node_modules", ".git", "dist", "build", ".next", ".cache"}

const (
	maxSamples = 20
	minHits    = 3
	minRatio   = 0.6
)

var filePathRe = regexp.MustCompile(`"(?:file_path|notebook_path)":"((?:[^"\\]|\\.)*)"`)

// collectProjectFiles returns paths (relative to the old project dir) of files the
// project's sessions read or wrote, most distinctive first: deeper paths and
// non-generic names.
func collectProjectFiles(ccProjectDir, missingDir string) []string {
	prefix := strings.TrimSuffix(toSlash(missingDir), "/") + "/"
	counts := map[string]int{}
	entries, err := os.ReadDir(ccProjectDir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(ccProjectDir, e.Name()))
		if err != nil {
			continue
		}
		for _, m := range filePathRe.FindAllSubmatch(data, -1) {
			var p string
			if json.Unmarshal([]byte(`"`+string(m[1])+`"`), &p) != nil {
				continue
			}
			p = toSlash(p)
			if !strings.HasPrefix(p, prefix) {
				continue
			}
			rel := p[len(prefix):]
			if rel == "" {
				continue
			}
			skip := false
			for _, seg := range strings.Split(rel, "/") {
				if contains(ignoredSegments, seg) {
					skip = true
					break
				}
			}
			if !skip {
				counts[rel]++
			}
		}
	}
	depth := func(p string) int { return strings.Count(p, "/") + 1 }
	generic := func(p string) bool { return contains(genericFiles, filepath.Base(p)) && depth(p) <= 2 }
	files := make([]string, 0, len(counts))
	for p := range counts {
		files = append(files, p)
	}
	// Generic files only fill in when there aren't enough distinctive ones.
	sort.Slice(files, func(i, j int) bool {
		a, b := files[i], files[j]
		if ga, gb := generic(a), generic(b); ga != gb {
			return !ga
		}
		if da, db := depth(a), depth(b); da != db {
			return da > db
		}
		if counts[a] != counts[b] {
			return counts[a] > counts[b]
		}
		return a < b
	})
	if len(files) > maxSamples {
		files = files[:maxSamples]
	}
	return files
}

var driveSlug = regexp.MustCompile(`^([A-Za-z])--(.*)$`)

// resolveSlug finds the existing directory a cc project-dir slug encodes by walking
// the filesystem (the slug alone is lossy). When a project is moved, its cc project
// dir is often renamed to match the new location.
func resolveSlug(slug string) string {
	var walk func(dir, rest string) string
	walk = func(dir, rest string) string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return ""
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			enc := session.EncodeSlug(e.Name())
			full := filepath.Join(dir, e.Name())
			if rest == enc {
				return full
			}
			if strings.HasPrefix(rest, enc+"-") {
				if found := walk(full, rest[len(enc)+1:]); found != "" {
					return found
				}
			}
		}
		return ""
	}
	if runtime.GOOS == "windows" {
		// `C--Users-me` starts from the `C:\` drive root.
		if m := driveSlug.FindStringSubmatch(slug); m != nil {
			return walk(m[1]+`:\`, m[2])
		}
	}
	if strings.HasPrefix(slug, "-") {
		return walk("/", slug[1:])
	}
	return ""
}

// renameCandidates lists directories worth checking: siblings of the old dir, the
// dir the cc project dir's name points to, plus known project dirs and their parents.
func renameCandidates(ccProjectDir, missingDir string, knownProjectDirs []string) []string {
	home, _ := os.UserHomeDir()
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p != missingDir && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}

	if d := resolveSlug(filepath.Base(ccProjectDir)); d != "" {
		add(d)
	}

	ancestor := filepath.Dir(missingDir)
	for !isDir(ancestor) && ancestor != filepath.Dir(ancestor) {
		ancestor = filepath.Dir(ancestor)
	}
	if entries, err := os.ReadDir(ancestor); err == nil {
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				add(filepath.Join(ancestor, e.Name()))
			}
		}
	}

	// claude may have been opened in a subdir of the renamed project, so its parents count too.
	homePrefix := home + string(filepath.Separator)
	for _, dir := range knownProjectDirs {
		d := dir
		for i := 0; i < 4 && strings.HasPrefix(d, homePrefix); i++ {
			add(d)
			d = filepath.Dir(d)
		}
	}
	return out
}

// FindRenamedDirs lists where a project dir that no longer exists may have been
// renamed to: directories that contain most of the files its sessions worked on, at
// the same relative paths. Best match first.
func FindRenamedDirs(ccProjectDir, missingDir string, knownProjectDirs []string) []string {
	samples := collectProjectFiles(ccProjectDir, missingDir)
	if len(samples) < minHits {
		return nil
	}
	need := max(minHits, int(math.Ceil(float64(len(samples))*minRatio)))
	type cand struct {
		dir  string
		hits int
	}
	var cands []cand
	for _, dir := range renameCandidates(ccProjectDir, missingDir, knownProjectDirs) {
		hits := 0
		for _, rel := range samples {
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err == nil {
				hits++
			}
		}
		if hits >= need {
			cands = append(cands, cand{dir, hits})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].hits != cands[j].hits {
			return cands[i].hits > cands[j].hits
		}
		return len(cands[i].dir) < len(cands[j].dir)
	})
	var out []string
	for i := 0; i < len(cands) && i < maxResults; i++ {
		out = append(out, cands[i].dir)
	}
	return out
}
