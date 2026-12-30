package process

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"

	"github.com/fairy-pitta/portree/internal/port"
)

// Listener is a process that listens on a port, and its process group.
type Listener struct{ PID, Group int }

var (
	// ErrNoLsof reports that `lsof` did not run.
	ErrNoLsof = errors.New("`lsof` did not run")
	// ErrLsofOutput reports that the output of `lsof` shows no listener, although
	// `lsof` was asked for nothing else.
	ErrLsofOutput = errors.New("the output of `lsof` does not show which process listens")
	// ErrHiddenListener reports a port that is in use while `lsof` shows nothing, as
	// for a process of another user.
	ErrHiddenListener = errors.New("the port is in use, but `lsof` does not show by which process")
)

// ListenersOn returns the processes that listen on the TCP port. No listener and no
// error means that the port is free.
func ListenersOn(p int) ([]Listener, error) {
	found, err := askLsof(p)
	if err == nil && len(found) == 0 && !port.IsFree(p) {
		return nil, ErrHiddenListener
	}
	return found, err
}

// askLsof returns the listeners on the port that lsof shows. The selection narrows
// the question.
func askLsof(port int, selection ...string) ([]Listener, error) {
	args := append([]string{"-nP", "-FpgPnT", "-iTCP:" + strconv.Itoa(port), "-sTCP:LISTEN"}, selection...)
	out, err := exec.Command("lsof", args...).Output()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return nil, ErrNoLsof
	}
	// lsof exits non-zero when nothing matches, and prints nothing then.
	if strings.TrimSpace(string(out)) == "" {
		return nil, nil
	}
	found := parseListeners(string(out), port)
	if len(found) == 0 {
		return nil, ErrLsofOutput
	}
	return found, nil
}

// parseListeners reads the field output of lsof and returns each process that the
// output itself shows listening on the port. Some versions of lsof ignore their
// arguments and list other processes, so being listed proves nothing.
//
// Each line holds one field, which its first character names. "p" begins a process
// and "g" is its group. "f" begins a file of that process, "P" is its protocol, "n"
// its address and "TST=" its state.
func parseListeners(output string, port int) []Listener {
	var found []Listener
	var current Listener
	var tcp, onPort bool
	for _, line := range strings.Split(output, "\n") {
		if line == "" {
			continue
		}
		switch value := line[1:]; line[0] {
		case 'p':
			pid, _ := strconv.Atoi(value)
			current, tcp, onPort = Listener{PID: pid}, false, false
		case 'g':
			current.Group, _ = strconv.Atoi(value)
		case 'f':
			tcp, onPort = false, false
		case 'P':
			tcp = value == "TCP"
		case 'n':
			onPort = !strings.Contains(value, "->") && strings.HasSuffix(value, ":"+strconv.Itoa(port))
		case 'T':
			listens := value == "ST=LISTEN" && tcp && onPort && current.PID > 0 && current.Group > 0
			// A process can listen on IPv4 and IPv6.
			if listens && (len(found) == 0 || found[len(found)-1] != current) {
				found = append(found, current)
			}
		}
	}
	return found
}
