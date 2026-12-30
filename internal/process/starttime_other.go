//go:build !darwin && !linux

package process

import (
	"errors"
	"syscall"
)

// StartTime cannot return a start time on this platform. It only tells a
// process that runs from one that does not.
func StartTime(pid int) (string, error) {
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return "", ErrNoProcess
	}
	return "", errors.ErrUnsupported
}
