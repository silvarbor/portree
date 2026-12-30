package process

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fairy-pitta/portree/internal/config"
	"github.com/fairy-pitta/portree/internal/git"
	"github.com/fairy-pitta/portree/internal/port"
	"github.com/fairy-pitta/portree/internal/state"
)

// withoutStartTimes stands for a system that does not return start times.
func withoutStartTimes(t *testing.T) {
	t.Helper()
	readStartTime = func(int) (string, error) { return "", errors.New("refused") }
	t.Cleanup(func() { readStartTime = StartTime })
}

func TestIdentifyServiceWhenSystemReturnsNoStartTime(t *testing.T) {
	record := state.RunningServiceState(19250, os.Getpid())
	record.ProcessStart = "recorded"
	withoutStartTimes(t)

	identity, reason := identifyService(record)
	if identity != ServiceUnverified {
		t.Errorf("identity = %v, want ServiceUnverified", identity)
	}
	if reason == nil || !strings.Contains(reason.Error(), "the system did not return its start time") {
		t.Errorf("reason = %v, want it to name the system", reason)
	}
}

// portree starts each service as the leader of its own group. This process shares
// the group of the test and is only looked at.
func TestIdentifyServiceOutsideGroupOfItsOwn(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	identity, reason := identifyService(state.RunningServiceState(19250, cmd.Process.Pid))
	if identity != ServiceUnverified {
		t.Errorf("identity = %v, want ServiceUnverified", identity)
	}
	if reason == nil || !strings.Contains(reason.Error(), "leads no process group") || strings.Contains(reason.Error(), "kill --") {
		t.Errorf("reason = %v, want it to name the group and no kill of it", reason)
	}
}

func TestStartServicesWhenSystemReturnsNoStartTime(t *testing.T) {
	store, err := state.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Services: map[string]config.ServiceConfig{"web": {
		Command: "sleep 60", PortRange: config.PortRange{Min: 19200, Max: 19299}, ProxyPort: 3000,
	}}}
	mgr := NewManager(cfg, store, port.NewRegistry(store, cfg))
	tree := &git.Worktree{Path: t.TempDir(), Branch: "main"}
	t.Cleanup(func() { mgr.StopServices(tree, "") })
	withoutStartTimes(t)

	for _, r := range mgr.StartServices(tree, "") {
		if r.Err != nil {
			t.Fatal(r.Err)
		}
	}
	st, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	record := state.GetServiceState(st, "main", "web")
	if record == nil || record.Status != state.StatusRunning || record.ProcessStart != "" {
		t.Errorf("record = %+v, want a running service without a start time", record)
	}
}

// startOther starts a process that is no service. It leads a group of its own, so a
// signal to that group reaches no other process. The returned function reports
// whether it still runs.
func startOther(t *testing.T) (pid int, running func() bool) {
	t.Helper()
	other := exec.Command("sleep", "60")
	other.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		_ = other.Wait()
		close(ended)
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(-other.Process.Pid, syscall.SIGKILL)
		<-ended
	})
	return other.Process.Pid, func() bool {
		select {
		case <-ended:
			return false
		case <-time.After(200 * time.Millisecond):
			return true
		}
	}
}

// endedRunner waits for the service of the runner to end and returns another process,
// which the runner then takes for its own.
func endedRunner(t *testing.T, r *Runner) (pid int, running func() bool) {
	t.Helper()
	select {
	case <-r.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the service did not end")
	}
	pid, running = startOther(t)
	r.cmd.Process = &os.Process{Pid: pid}
	return pid, running
}

func saveRecord(t *testing.T, store *state.FileStore, record *state.ServiceState) {
	t.Helper()
	st, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	state.SetServiceState(st, "main", "web", record)
	if err := store.Save(st); err != nil {
		t.Fatal(err)
	}
}

func loadRecord(t *testing.T, store *state.FileStore) *state.ServiceState {
	t.Helper()
	st, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	record := state.GetServiceState(st, "main", "web")
	if record == nil {
		t.Fatal("no service record")
	}
	return record
}

func TestRunnerLeavesProcessWithReusedPIDAlone(t *testing.T) {
	r := newTestRunner(t, "true")
	if _, err := r.Start(); err != nil {
		t.Fatal(err)
	}
	pid, running := endedRunner(t, r)

	if r.IsRunning() {
		t.Error("IsRunning() = true for a service that has ended")
	}
	if err := r.Stop(); err != nil {
		t.Error(err)
	}
	if !running() {
		t.Error("Stop ended another process")
	}
	again, err := r.Start()
	if err != nil {
		t.Fatalf("Start() after the service has ended: %v", err)
	}
	if again == pid {
		t.Errorf("Start() returned PID %d of the other process", pid)
	}
	<-r.Done()
}

func TestStopServicesLeavesProcessWithReusedPIDAlone(t *testing.T) {
	mgr, store := newTestManager(t)
	tree := &git.Worktree{Path: t.TempDir(), Branch: "main"}
	r := newTestRunner(t, "true")
	if _, err := r.Start(); err != nil {
		t.Fatal(err)
	}
	pid, running := endedRunner(t, r)
	mgr.setRunner("main:web", r)
	record := state.RunningServiceState(19100, pid)
	record.ProcessStart = "start time of the service that has ended"
	saveRecord(t, store, record)

	results := mgr.StopServices(tree, "web")
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	if got := results[0]; got.Err != nil || got.Stopped || !got.Stale || got.PID != pid {
		t.Errorf("result = %+v, want a stale record of process %d", got, pid)
	}
	if !running() {
		t.Error("StopServices ended another process")
	}
	if got := loadRecord(t, store); got.Status != state.StatusStopped {
		t.Errorf("record = %+v, want it cleared", got)
	}
}
