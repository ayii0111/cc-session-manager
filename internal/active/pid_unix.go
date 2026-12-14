//go:build !windows

package active

import (
	"errors"
	"syscall"
)

// pidAlive sends signal 0, which only checks the process. EPERM means it is alive
// but owned by another user.
func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
