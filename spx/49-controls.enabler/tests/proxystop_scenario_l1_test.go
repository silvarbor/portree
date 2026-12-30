package controls_test

import (
	"bufio"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fairy-pitta/portree/internal/process"
	"github.com/fairy-pitta/portree/internal/proxy"
	"github.com/fairy-pitta/portree/internal/state"
)

// saveProxyRecord stores a record that names the process as the running proxy.
func saveProxyRecord(t *testing.T, pid int) (*state.FileStore, state.ProxyState) {
	t.Helper()
	start, err := process.StartTime(pid)
	if err != nil {
		t.Fatal(err)
	}
	record := state.ProxyState{PID: pid, Status: state.StatusRunning, ProcessStart: start}
	store, err := state.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(&state.State{Proxy: record}); err != nil {
		t.Fatal(err)
	}
	return store, record
}

func loadProxyRecord(t *testing.T, store *state.FileStore) state.ProxyState {
	t.Helper()
	st, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	return st.Proxy
}

// TestProxyStopReportsProcessThatIgnoresSIGTERM checks that a proxy which
// outlives the time limit is reported, left running, and kept in the record.
func TestProxyStopReportsProcessThatIgnoresSIGTERM(t *testing.T) {
	cmd := exec.Command("sh", "-c", `trap "" TERM; echo ready; while :; do sleep 0.1; done`)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})
	// The trap is set once the process has written its first line.
	if _, err := bufio.NewReader(stdout).ReadString('\n'); err != nil {
		t.Fatalf("waiting for the process: %v", err)
	}
	store, record := saveProxyRecord(t, pid)

	stopped, err := proxy.Stop(store, syscall.Kill, 200*time.Millisecond)
	if err == nil || stopped {
		t.Fatalf("Stop() = %v, %v for a process that ignores SIGTERM, want an error", stopped, err)
	}
	if !strings.Contains(err.Error(), strconv.Itoa(pid)) {
		t.Errorf("error %q does not name process %d", err, pid)
	}
	if _, err := process.StartTime(pid); err != nil {
		t.Errorf("process %d was not left running: %v", pid, err)
	}
	if got := loadProxyRecord(t, store); got != record {
		t.Errorf("proxy record = %+v, want it kept as %+v", got, record)
	}
}

// TestProxyStopKeepsRecordOfNewerProxy checks that a stop does not clear the
// record of a proxy that started while the old one ended.
func TestProxyStopKeepsRecordOfNewerProxy(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	store, _ := saveProxyRecord(t, cmd.Process.Pid)
	newer := state.ProxyState{PID: os.Getpid(), Status: state.StatusRunning, ProcessStart: "newer"}

	stopped, err := proxy.Stop(store, func(pid int, sig syscall.Signal) error {
		if err := store.Save(&state.State{Proxy: newer}); err != nil {
			t.Error(err)
		}
		return syscall.Kill(pid, sig)
	}, 5*time.Second)
	if err != nil || !stopped {
		t.Fatalf("Stop() = %v, %v, want the old proxy ended", stopped, err)
	}
	if got := loadProxyRecord(t, store); got != newer {
		t.Errorf("proxy record = %+v, want the newer one %+v", got, newer)
	}
}

// TestProxyStopReportsRefusedSignal checks that a proxy which this user may not
// signal, for example one started with sudo, is reported and kept in the record.
func TestProxyStopReportsRefusedSignal(t *testing.T) {
	store, record := saveProxyRecord(t, os.Getpid())

	stopped, err := proxy.Stop(store, func(int, syscall.Signal) error { return syscall.EPERM }, time.Second)
	if err == nil || stopped {
		t.Fatalf("Stop() = %v, %v for a refused signal, want an error", stopped, err)
	}
	if got := loadProxyRecord(t, store); got != record {
		t.Errorf("proxy record = %+v, want it kept as %+v", got, record)
	}
}
