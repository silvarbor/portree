package proxy

import (
	"errors"
	"fmt"

	"github.com/fairy-pitta/portree/internal/process"
	"github.com/fairy-pitta/portree/internal/state"
)

// Identity says what the process named by a proxy record is.
type Identity int

const (
	// NotRunning means that the record names no running process.
	NotRunning Identity = iota
	// Running means that the recorded process is the proxy.
	Running
	// Stale means that another process has received the recorded PID.
	Stale
	// Unverified means that a process has the recorded PID, but its start time
	// cannot be compared: the record holds none, or the system did not return the
	// one of the process. The commands that end the proxy send it no signal.
	Unverified
)

// Identify compares the record with the process that has its PID now.
func Identify(record state.ProxyState) Identity {
	if record.Status != state.StatusRunning || record.PID <= 0 {
		return NotRunning
	}
	start, err := process.StartTime(record.PID)
	switch {
	case errors.Is(err, process.ErrNoProcess):
		return NotRunning
	case err != nil || record.ProcessStart == "":
		return Unverified
	case start != record.ProcessStart:
		return Stale
	default:
		return Running
	}
}

// UnverifiedMessage says why the process with the recorded PID is left alone.
// What the user can do depends on the command, which adds it.
func UnverifiedMessage(pid int) string {
	return fmt.Sprintf("cannot tell whether process %d is the proxy, because its start time is missing from the proxy record "+
		"or could not be read from the system; no signal was sent to it", pid)
}
