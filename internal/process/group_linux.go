package process

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// groupRuns reports whether a process of the group runs. A process that has ended but
// was not yet collected by its parent counts as ended.
func groupRuns(pgid int) bool {
	if errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) {
		return false
	}
	// The group can hold nothing but ended processes, which only /proc tells.
	stats, err := filepath.Glob("/proc/[0-9]*/stat")
	if err != nil || len(stats) == 0 {
		return true
	}
	for _, path := range stats {
		stat, err := os.ReadFile(path)
		if err != nil {
			continue // ended since
		}
		// The command in parentheses can itself hold spaces and parentheses. After
		// it come the state, the parent and the group.
		line := string(stat)
		fields := strings.Fields(line[strings.LastIndex(line, ")")+1:])
		if len(fields) > 2 && fields[2] == strconv.Itoa(pgid) && fields[0] != "Z" && fields[0] != "X" {
			return true
		}
	}
	return false
}
