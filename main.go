// cr browses Claude Code sessions: resume, rename or delete one, start a new one in a
// project, or cd to a project (through the shell wrapper the installer adds).
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"github.com/ayii0111/cc-session-manager/internal/active"
	"github.com/ayii0111/cc-session-manager/internal/ops"
	"github.com/ayii0111/cc-session-manager/internal/session"
	"github.com/ayii0111/cc-session-manager/internal/tui"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "-v" || os.Args[1] == "--version") {
		fmt.Println("cr", version)
		return
	}
	enableVT()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cr:", err)
		os.Exit(1)
	}
}

func run() error {
	// A stale cwd file from a previous run would make Esc-exit cd somewhere.
	ops.ClearCwd()

	projects, err := session.LoadProjects()
	if err != nil {
		return err
	}
	if len(projects) == 0 {
		fmt.Println("沒有找到任何 CC session。")
		return nil
	}

	// The current directory's project goes first and starts expanded; the rest keep
	// their recency order.
	cwd, _ := os.Getwd()
	var current, rest []*tui.Dir
	for _, p := range projects {
		d := &tui.Dir{Project: p.Project, Sessions: p.Sessions}
		if p.Project.OriginalProjectDir == cwd {
			d.Open = true
			current = append(current, d)
		} else {
			rest = append(rest, d)
		}
	}

	final, err := tea.NewProgram(tui.New(append(current, rest...), active.Scan())).Run()
	if err != nil {
		return err
	}
	res := final.(*tui.Model).Result()
	if res == nil {
		return nil
	}
	fmt.Println(tui.Summary(res))

	switch {
	case res.Session == nil && res.Action == "切換目錄":
		ops.ChangeDirectory(res.Dir.Project.OriginalProjectDir)
	case res.Session == nil:
		ops.NewSession(res.Dir.Project.OriginalProjectDir)
	default:
		var known []string
		for _, p := range projects {
			if !p.Project.PathMissing {
				known = append(known, p.Project.OriginalProjectDir)
			}
		}
		s := res.Session
		ops.ResumeSession(s.ID, s.OriginalProjectDir, s.CCProjectDir, known)
	}
	return nil
}
