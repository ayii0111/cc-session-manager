//go:build windows

package main

import "golang.org/x/sys/windows"

// enableVT turns on ANSI escape handling for the messages printed outside the TUI,
// which older consoles leave off.
func enableVT() {
	h := windows.Handle(windows.Stdout)
	var mode uint32
	if windows.GetConsoleMode(h, &mode) == nil {
		_ = windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
	}
}
