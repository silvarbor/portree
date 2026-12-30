package process

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// groupRuns reports whether a process of the group runs. A process that has ended but
// was not yet collected by its parent counts as ended.
func groupRuns(pgid int) bool {
	members, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid)
	if err != nil {
		return !errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH)
	}
	for _, member := range members {
		if member.Proc.P_stat != zombieState {
			return true
		}
	}
	return false
}
