package tui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fairy-pitta/portree/internal/process"
	"github.com/fairy-pitta/portree/internal/state"
)

const standInEnv = "PORTREE_TEST_STAND_IN_ROOT"

// init makes the test binary a stand-in for the proxy. The dashboard starts the
// proxy as `<its own executable> proxy start`, which is this binary in a test.
// The stand-in records itself like the proxy does, and serves nothing.
func init() {
	if len(os.Args) < 3 || os.Args[1] != "proxy" || os.Args[2] != "start" {
		return
	}
	root, ok := os.LookupEnv(standInEnv)
	if !ok {
		os.Exit(2)
	}
	if err := saveRecord(root, os.Getpid(), ""); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

// saveRecord records the process as the running proxy. An empty start stands for
// the true start time of the process.
func saveRecord(root string, pid int, start string) error {
	if start == "" {
		var err error
		if start, err = process.StartTime(pid); err != nil {
			return err
		}
	}
	return saveProxy(root, state.ProxyState{PID: pid, Status: state.StatusRunning, ProcessStart: start})
}

func saveProxy(root string, record state.ProxyState) error {
	store, err := state.NewFileStore(filepath.Join(root, ".portree"))
	if err != nil {
		return err
	}
	return store.WithLock(func() error {
		st, err := store.Load()
		if err != nil {
			return err
		}
		st.Proxy = record
		return store.Save(st)
	})
}

// dashboard is a Model on a state folder of its own, driven as Bubble Tea does.
type dashboard struct {
	t     *testing.T
	model *Model
}

func newDashboard(t *testing.T) *dashboard {
	t.Helper()
	m := testModel(t, nil)
	m.commonRoot = t.TempDir()
	store, err := state.NewFileStore(filepath.Join(m.commonRoot, ".portree"))
	if err != nil {
		t.Fatal(err)
	}
	m.store = store
	t.Setenv(standInEnv, m.commonRoot)
	return &dashboard{t: t, model: m}
}

func (d *dashboard) record() state.ProxyState {
	d.t.Helper()
	st, err := d.model.store.Load()
	if err != nil {
		d.t.Fatal(err)
	}
	return st.Proxy
}

// refresh does what each tick of the dashboard does.
func (d *dashboard) refresh() {
	d.t.Helper()
	updated, _ := d.model.Update(d.model.refreshStatus())
	d.model = mustModel(d.t, updated)
}

// pressP presses the key, runs the command it returns, and hands the result back.
func (d *dashboard) pressP() ActionResultMsg {
	d.t.Helper()
	updated, cmd := d.model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	d.model = mustModel(d.t, updated)
	if cmd == nil {
		d.t.Fatal("the key returned no command")
	}
	result, ok := cmd().(ActionResultMsg)
	if !ok {
		d.t.Fatal("the command returned no ActionResultMsg")
	}
	updated, _ = d.model.Update(result)
	d.model = mustModel(d.t, updated)
	return result
}

func (d *dashboard) wantView(text string) {
	d.t.Helper()
	if view := d.model.View(); !strings.Contains(view, text) {
		d.t.Errorf("view does not contain %q:\n%s", text, view)
	}
}

// startSleeper starts a process that ends on SIGTERM.
func startSleeper(t *testing.T) (pid int, running func() bool) {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(ended)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-ended
	})
	return cmd.Process.Pid, func() bool {
		select {
		case <-ended:
			return false
		case <-time.After(200 * time.Millisecond):
			return true
		}
	}
}

// wantStandIn checks that the key started a proxy that is not the given process.
func (d *dashboard) wantStandIn(result ActionResultMsg, other int) {
	d.t.Helper()
	record := d.record()
	if result.IsError || record.Status != state.StatusRunning || record.PID == other {
		d.t.Fatalf("result = %+v, record = %+v, want a new proxy", result, record)
	}
	d.t.Cleanup(func() { _ = syscall.Kill(record.PID, syscall.SIGKILL) })
	if !strings.Contains(result.Message, "Proxy started") {
		d.t.Errorf("message = %q, want it to say that the proxy started", result.Message)
	}
	d.refresh()
	d.wantView("● running")
}

func TestKeyPStartsProxyWhenNoneRuns(t *testing.T) {
	d := newDashboard(t)
	d.refresh()
	d.wantView("○ stopped")
	d.wantStandIn(d.pressP(), 0)
}

func TestKeyPStopsRunningProxy(t *testing.T) {
	d := newDashboard(t)
	pid, running := startSleeper(t)
	if err := saveRecord(d.model.commonRoot, pid, ""); err != nil {
		t.Fatal(err)
	}
	d.refresh()
	d.wantView("● running")

	result := d.pressP()
	if result.IsError || result.Message != "Proxy stopped." {
		t.Errorf("result = %+v, want the proxy stopped", result)
	}
	if running() {
		t.Error("the proxy still runs")
	}
	if record := d.record(); record != (state.ProxyState{Status: state.StatusStopped}) {
		t.Errorf("record = %+v, want it cleared", record)
	}
	d.refresh()
	d.wantView("○ stopped")
}

// A running service of any worktree keeps the proxy.
func TestKeyPKeepsProxyInUse(t *testing.T) {
	for _, start := range []string{"", "unverified"} {
		t.Run("start="+start, func(t *testing.T) {
			d := newDashboard(t)
			pid, running := startSleeper(t)
			if err := saveRecord(d.model.commonRoot, pid, ""); err != nil {
				t.Fatal(err)
			}
			st, err := d.model.store.Load()
			if err != nil {
				t.Fatal(err)
			}
			if start == "unverified" {
				st.Proxy.ProcessStart = ""
			}
			state.SetServiceState(st, "feature", "web", &state.ServiceState{PID: os.Getpid(), Status: state.StatusRunning})
			if err := d.model.store.Save(st); err != nil {
				t.Fatal(err)
			}
			d.refresh()

			result := d.pressP()
			if result.IsError || !strings.Contains(result.Message, "still in use by: feature/web") {
				t.Errorf("result = %+v, want it to name the running service", result)
			}
			if !running() {
				t.Error("the key ended the process")
			}
			if record := d.record(); record != st.Proxy {
				t.Errorf("record = %+v, want it kept", record)
			}
		})
	}
}

// A record becomes stale when the proxy ended without clearing it, for example in
// a power failure, and another process received its PID after the restart.
func TestKeyPReplacesStaleRecord(t *testing.T) {
	d := newDashboard(t)
	pid, running := startSleeper(t)
	if err := saveRecord(d.model.commonRoot, pid, "earlier"); err != nil {
		t.Fatal(err)
	}
	d.refresh()
	d.wantView("○ stopped")
	d.wantStandIn(d.pressP(), pid)
	if !running() {
		t.Error("the key ended an unrelated process")
	}
}

// Between two refreshes the proxy can end and its PID can go to another process.
func TestKeyPClearsRecordThatBecameStaleAfterRefresh(t *testing.T) {
	d := newDashboard(t)
	pid, running := startSleeper(t)
	if err := saveRecord(d.model.commonRoot, pid, ""); err != nil {
		t.Fatal(err)
	}
	d.refresh()
	d.wantView("● running")
	if err := saveRecord(d.model.commonRoot, pid, "earlier"); err != nil {
		t.Fatal(err)
	}

	result := d.pressP()
	if result.IsError || result.Message != "Proxy not running." {
		t.Errorf("result = %+v, want it to say that no proxy runs", result)
	}
	if !running() {
		t.Error("the key ended an unrelated process")
	}
	if record := d.record(); record != (state.ProxyState{Status: state.StatusStopped}) {
		t.Errorf("record = %+v, want it cleared", record)
	}
}

// A proxy that an older version started has no start time in its record.
func TestKeyPLeavesUnverifiedProcessAlone(t *testing.T) {
	d := newDashboard(t)
	pid, running := startSleeper(t)
	record := state.ProxyState{PID: pid, Status: state.StatusRunning}
	if err := saveProxy(d.model.commonRoot, record); err != nil {
		t.Fatal(err)
	}
	d.refresh()
	d.wantView("? unverified")

	result := d.pressP()
	if !result.IsError || !strings.Contains(result.Message, "cannot tell whether process") {
		t.Errorf("result = %+v, want an error that says that the process is unverified", result)
	}
	if !running() {
		t.Error("the key ended a process that could not be verified")
	}
	if got := d.record(); got != record {
		t.Errorf("record = %+v, want it kept as %+v", got, record)
	}
}
