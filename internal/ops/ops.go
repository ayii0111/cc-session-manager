// Package ops changes sessions on disk and starts claude.
package ops

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ayii0111/cc-session-manager/internal/relocate"
)

// cwdFile is where cr leaves the directory for the shell wrapper to cd into after it exits.
func cwdFile() string {
	if f := os.Getenv("CR_CWD_FILE"); f != "" {
		return f
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(os.TempDir(), "cr-cwd")
	}
	return "/tmp/cr-cwd"
}

func ClearCwd() { _ = os.Remove(cwdFile()) }

func writeCwd(dir string) { _ = os.WriteFile(cwdFile(), []byte(dir), 0o644) }

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// startClaude runs claude in the foreground and waits for it. Ctrl+C belongs to
// claude while it runs, so cr ignores it instead of exiting underneath it.
func startClaude(args []string, dir string) error {
	cmd := exec.Command("claude", args...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	signal.Ignore(os.Interrupt)
	defer signal.Reset(os.Interrupt)
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		fmt.Fprintln(os.Stderr, "Failed to start claude:", err)
		return err
	}
	return nil
}

func spawnAndHint(args []string, dir string) {
	writeCwd(dir)
	if startClaude(args, dir) == nil {
		fmt.Printf("\n\x1b[2m💡 cd %s\x1b[0m\n", dir)
	}
}

func NewSession(projectDir string) {
	if !isDir(projectDir) {
		fmt.Fprintf(os.Stderr, "無法啟動 claude，目錄已不存在：%s\n", projectDir)
		return
	}
	spawnAndHint(nil, projectDir)
}

// ChangeDirectory doesn't start claude; it only lets the shell wrapper cd to the
// project dir once cr exits.
func ChangeDirectory(projectDir string) {
	if !isDir(projectDir) {
		fmt.Fprintf(os.Stderr, "無法切換，目錄已不存在：%s\n", projectDir)
		return
	}
	writeCwd(projectDir)
}

func ResumeSession(sessionID, projectDir, ccProjectDir string, knownProjectDirs []string) {
	if isDir(projectDir) {
		spawnAndHint([]string{"-r", sessionID}, projectDir)
		return
	}

	fmt.Printf("\x1b[33m! 舊的專案目錄已不存在：%s\n"+
		"  請儘快將此 session 搬移到正確的目錄：在 claude 內執行 /cd <正確路徑>\x1b[0m\n"+
		"\x1b[2m  搜尋專案的新位置中…\x1b[0m", projectDir)
	listPaths := func(paths []string) string {
		var b strings.Builder
		for _, p := range paths {
			fmt.Fprintf(&b, "    \x1b[36m%s\x1b[0m\n", p)
		}
		return b.String()
	}
	oneOf := func(paths []string) string {
		if len(paths) > 1 {
			return "以下其中之一"
		}
		return ""
	}
	moved := relocate.FindSameNameDirs(projectDir)
	var renamed []string
	if len(moved) == 0 {
		renamed = relocate.FindRenamedDirs(ccProjectDir, projectDir, knownProjectDirs)
	}
	fmt.Print("\r\x1b[K")
	switch {
	case len(moved) > 0:
		fmt.Printf("  找到同名目錄，專案可能已搬移到%s：\n%s", oneOf(moved), listPaths(moved))
	case len(renamed) > 0:
		fmt.Printf("  找不到同名目錄，但依此專案 session 用過的檔案比對，專案可能已重新命名為%s：\n%s",
			oneOf(renamed), listPaths(renamed))
	default:
		fmt.Print("\x1b[2m  找不到同名目錄，也找不到檔案結構相符的目錄\x1b[0m\n")
	}
	fmt.Print("\n按 Enter 繼續進入此 session，Ctrl+C 取消：")
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		fmt.Println()
		return
	}
	// `claude -r <id>` finds the session from any directory, so stay in the current one.
	_ = startClaude([]string{"-r", sessionID}, "")
}

func RenameSession(ccProjectDir, sessionID, newName string) error {
	record, err := json.Marshal(map[string]string{
		"type": "custom-title", "customTitle": newName, "sessionId": sessionID,
	})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(ccProjectDir, sessionID+".jsonl"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(record, '\n'))
	return err
}

func DeleteSession(ccProjectDir, sessionID string) error {
	if err := os.Remove(filepath.Join(ccProjectDir, sessionID+".jsonl")); err != nil && !os.IsNotExist(err) {
		return err
	}
	_ = os.RemoveAll(filepath.Join(ccProjectDir, sessionID))
	return nil
}

func DeleteAllSessions(ccProjectDir string) error {
	entries, err := os.ReadDir(ccProjectDir)
	if err != nil {
		return nil
	}
	var errs []error
	for _, e := range entries {
		if name := e.Name(); strings.HasSuffix(name, ".jsonl") {
			errs = append(errs, DeleteSession(ccProjectDir, strings.TrimSuffix(name, ".jsonl")))
		}
	}
	return errors.Join(errs...)
}

// DeleteMemory removes only the project's memory dir and reports whether it existed.
func DeleteMemory(ccProjectDir string) (bool, error) {
	dir := filepath.Join(ccProjectDir, "memory")
	if !isDir(dir) {
		return false, nil
	}
	return true, os.RemoveAll(dir)
}

func DeleteDirectory(ccProjectDir string) error { return os.RemoveAll(ccProjectDir) }
