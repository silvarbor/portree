//go:build !darwin && !linux

package process

import (
	"errors"
	"syscall"
)

// groupRuns reports whether the group holds a process.
func groupRuns(pgid int) bool {
	return !errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH)
}
