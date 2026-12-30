package process

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// childEnv makes this test binary the child of a service. The child writes its PID to
// the named file and runs until it is ended. With ignoreTermEnv it ignores SIGTERM.
const (
	childEnv      = "PORTREE_TEST_CHILD"
	ignoreTermEnv = "PORTREE_TEST_IGNORE_TERM"
)

func init() {
	file, ok := os.LookupEnv(childEnv)
	if !ok {
		return
	}
	if os.Getenv(ignoreTermEnv) != "" {
		signal.Ignore(syscall.SIGTERM)
	}
	if err := os.WriteFile(file+".new", []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		os.Exit(1)
	}
	if err := os.Rename(file+".new", file); err != nil {
		os.Exit(1)
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

// startWithChild starts a service whose child is this test binary. The service itself
// ends on SIGTERM.
func startWithChild(t *testing.T, ignoreTerm string) (r *Runner, child int) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "child")
	r = newTestRunner(t, fmt.Sprintf("'%s' & wait", self))
	r.config.Env = map[string]string{childEnv: file, ignoreTermEnv: ignoreTerm}
	group, err := r.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if groupRuns(group) {
			_ = syscall.Kill(-group, syscall.SIGKILL)
		}
	})
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		content, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if child, err = strconv.Atoi(string(content)); err != nil {
			t.Fatal(err)
		}
		return r, child
	}
	t.Fatal("the child did not start")
	return nil, 0
}

// recordSignals notes the signals that portree sends, and still sends them.
func recordSignals(t *testing.T) *[]syscall.Signal {
	t.Helper()
	var sent []syscall.Signal
	sendSignal = func(pid int, sig syscall.Signal) error {
		sent = append(sent, sig)
		return syscall.Kill(pid, sig)
	}
	t.Cleanup(func() { sendSignal = syscall.Kill })
	return &sent
}

func wantEnded(t *testing.T, pid int) {
	t.Helper()
	if _, err := StartTime(pid); err == nil {
		t.Errorf("process %d still runs", pid)
	}
}

func TestStopEndsChildThatIgnoresSIGTERM(t *testing.T) {
	r, child := startWithChild(t, "yes")
	sent := recordSignals(t)
	if err := stopGroup(r.PID(), 300*time.Millisecond); err != nil {
		t.Error(err)
	}
	wantEnded(t, child)
	if len(*sent) != 2 || (*sent)[0] != syscall.SIGTERM || (*sent)[1] != syscall.SIGKILL {
		t.Errorf("signals = %v, want SIGTERM and SIGKILL", *sent)
	}
}

func TestStopSendsNoSignalToEmptyGroup(t *testing.T) {
	r, child := startWithChild(t, "")
	sent := recordSignals(t)
	if err := r.Stop(); err != nil {
		t.Error(err)
	}
	wantEnded(t, child)
	if len(*sent) != 1 || (*sent)[0] != syscall.SIGTERM {
		t.Errorf("signals = %v, want SIGTERM alone", *sent)
	}

	*sent = nil
	if err := StopPID(r.PID()); err != nil {
		t.Error(err)
	}
	if len(*sent) != 0 {
		t.Errorf("signals = %v to an empty group, want none", *sent)
	}
}

// kill takes -1 for every process and 0 for the group of the caller.
func TestStopRefusesGroupsThatAreNoService(t *testing.T) {
	var sent []int
	sendSignal = func(pid int, _ syscall.Signal) error {
		sent = append(sent, pid)
		return nil
	}
	t.Cleanup(func() { sendSignal = syscall.Kill })
	for _, pid := range []int{1, 0, -1} {
		if err := StopPID(pid); err == nil {
			t.Errorf("StopPID(%d) returned no error", pid)
		}
	}
	if len(sent) != 0 {
		t.Errorf("signals went to %v", sent)
	}
}

// An ended process stays in its group until its parent collects it.
func TestGroupOfEndedProcessDoesNotRun(t *testing.T) {
	cmd := exec.Command("true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	for deadline := time.Now().Add(5 * time.Second); groupRuns(cmd.Process.Pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the group of an ended process still counts as running")
		}
	}
}
