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

// readStartTime is StartTime. Tests replace it to stand for a system that does not
// return a start time.
var readStartTime = StartTime

// IdentifyService compares the record with the process that has its PID now.
//
// A start time in the record decides alone. Records of older versions hold none.
// For those the port decides: the process is the service when a process of its
// group listens on the recorded port.
func IdentifyService(record *state.ServiceState) ServiceIdentity {
	identity, _ := identifyService(record)
	return identity
}

// identifyService also returns why a service is unverified.
func identifyService(record *state.ServiceState) (ServiceIdentity, error) {
	if record == nil || record.Status != state.StatusRunning || record.PID <= 0 {
		return ServiceNotRunning, nil
	}
	start, err := readStartTime(record.PID)
	switch {
	case errors.Is(err, ErrNoProcess):
		return ServiceNotRunning, nil
	case record.ProcessStart == "":
		if err := groupListensOn(record.PID, record.Port); err != nil {
			return ServiceUnverified, unverifiedServiceError(record, err)
		}
		return ServiceRunning, nil
	case err != nil:
		return ServiceUnverified, unverifiedServiceError(record, errNoSystemStart)
	case start != record.ProcessStart:
		return ServiceStale, nil
	default:
		return ServiceRunning, nil
	}
}

// Why a service is unverified.
var (
	errNoSystemStart = errors.New("the system did not return its start time")
	errNoGroup       = errors.New("its record holds no start time, and it leads no process group, as a service does")
	errNoListener    = errors.New("its record holds no start time, and no process of its group was found listening on its port")
	errNoLsof        = errors.New("its record holds no start time, and `lsof`, which shows whether it listens on its port, did not run")
)

// groupListensOn returns nil when a process of the group that pid leads listens on
// the port, and otherwise why that is not shown. portree starts each service as the
// leader of its own group, and the listener is often a child of that leader.
func groupListensOn(pid, port int) error {
	if pgid, err := syscall.Getpgid(pid); err != nil || pgid != pid {
		return errNoGroup
	}
	out, err := exec.Command("lsof", "-nP", "-a", "-g", strconv.Itoa(pid),
		"-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-t").Output()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return errNoLsof
	}
	// lsof exits non-zero when nothing matches.
	if strings.TrimSpace(string(out)) == "" {
		return errNoListener
	}
	return nil
}

// unverifiedServiceError says why the process of the record is left alone, and
// what the user can do.
func unverifiedServiceError(record *state.ServiceState, reason error) error {
	reset := fmt.Sprintf("run `portree reset` in that worktree, which clears the record and ends any process that listens on port %d", record.Port)
	hint := fmt.Sprintf("If it is the service, end it with `kill -- -%d`. If it is not, %s", record.PID, reset)
	switch {
	case errors.Is(reason, errNoGroup):
		hint = "To go on, " + reset
	case errors.Is(reason, errNoLsof):
		hint = "Install `lsof` and try again"
	}
	return fmt.Errorf("cannot tell whether process %d is this service, because %w; the process and its record were left alone. %s",
		record.PID, reason, hint)
}
