package process

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
)

// StartTime returns when the process started, in a form that is only meant to
// be compared. Together with the PID it identifies one process. The kernel
// counts from boot, so the value includes the ID of the boot.
func StartTime(pid int) (string, error) {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return "", ErrNoProcess
	}
	if err != nil {
		return "", fmt.Errorf("reading start time of process %d: %w", pid, err)
	}
	// The second field is the command in parentheses and can itself hold spaces
	// and parentheses. The state is field 3 and the start time is field 22.
	line := string(stat)
	fields := strings.Fields(line[strings.LastIndex(line, ")")+1:])
	if len(fields) < 20 {
		return "", fmt.Errorf("reading start time of process %d: unexpected format", pid)
	}
	if fields[0] == "Z" || fields[0] == "X" {
		return "", ErrNoProcess
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", fmt.Errorf("reading boot ID: %w", err)
	}
	return strings.TrimSpace(string(boot)) + ":" + fields[19], nil
}
