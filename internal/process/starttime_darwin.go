package process

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// zombieState is SZOMB of <sys/proc.h>.
const zombieState = 5

// StartTime returns when the process started, in a form that is only meant to
// be compared. Together with the PID it identifies one process.
func StartTime(pid int) (string, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if errors.Is(err, unix.EIO) || errors.Is(err, unix.ESRCH) {
		// The kernel returns an empty record for an unknown PID, which
		// SysctlKinfoProc reports as EIO.
		return "", ErrNoProcess
	}
	if err != nil {
		return "", fmt.Errorf("reading start time of process %d: %w", pid, err)
	}
	if info.Proc.P_stat == zombieState {
		return "", ErrNoProcess
	}
	start := info.Proc.P_starttime
	return fmt.Sprintf("%d.%06d", start.Sec, start.Usec), nil
}
