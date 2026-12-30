package process

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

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
