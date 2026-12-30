package process

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"github.com/fairy-pitta/portree/internal/state"
)

// ServiceIdentity says what the process named by a service record is.
type ServiceIdentity int

const (
	// ServiceNotRunning means that the record names no running process.
	ServiceNotRunning ServiceIdentity = iota
	// ServiceRunning means that the recorded process is the service.
	ServiceRunning
	// ServiceStale means that another process has received the recorded PID.
	ServiceStale
	// ServiceUnverified means that a process has the recorded PID, but nothing
	// shows whether it is the service.
	ServiceUnverified
)

// IdentifyService compares the record with the process that has its PID now.
//
// A start time in the record decides alone. Records of older versions hold none.
// For those the port decides: the process is the service when a process of its
// group listens on the recorded port.
func IdentifyService(record *state.ServiceState) ServiceIdentity {
	if record == nil || record.Status != state.StatusRunning || record.PID <= 0 {
		return ServiceNotRunning
	}
	start, err := StartTime(record.PID)
	switch {
	case errors.Is(err, ErrNoProcess):
		return ServiceNotRunning
	case record.ProcessStart == "":
		if groupListensOn(record.PID, record.Port) {
			return ServiceRunning
		}
		return ServiceUnverified
	case err != nil:
		return ServiceUnverified
	case start != record.ProcessStart:
		return ServiceStale
	default:
		return ServiceRunning
	}
}

// groupListensOn reports whether a process of the group that pid leads listens on
// the port. portree starts each service as the leader of its own group, and the
// listener is often a child of that leader. A process that leads no group is no
// service. Without lsof nothing can be shown, so the answer is no.
func groupListensOn(pid, port int) bool {
	pgid, err := syscall.Getpgid(pid)
	if err != nil || pgid != pid || port <= 0 {
		return false
	}
	out, err := exec.Command("lsof", "-nP", "-a", "-g", strconv.Itoa(pgid),
		"-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-t").Output()
	// lsof exits non-zero when nothing matches.
	return err == nil && strings.TrimSpace(string(out)) != ""
}

// unverifiedServiceError says why the process of the record is left alone, and
// what the user can do in either case.
func unverifiedServiceError(record *state.ServiceState) error {
	reason := "the system did not return its start time"
	if record.ProcessStart == "" {
		reason = fmt.Sprintf("its record holds no start time, and no process of its group was found listening on port %d", record.Port)
	}
	return fmt.Errorf("cannot tell whether process %d is this service, because %s; the process and its record were left alone. "+
		"If it is the service, end it with `kill -- -%d`. If it is not, run `portree reset` in that worktree, which clears "+
		"the record and ends any process that listens on port %d", record.PID, reason, record.PID, record.Port)
}
