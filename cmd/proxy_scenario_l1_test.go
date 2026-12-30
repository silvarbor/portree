package cmd

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/fairy-pitta/portree/internal/state"
)

// stopWithRecord runs `proxy stop` on a record of PID 1, which belongs to another
// user. The signal call is injected to show whether a signal is sent. A user gets
// here when PID 1 stands for any process that received the PID of the proxy.
func stopWithRecord(t *testing.T, record state.ProxyState) (stderr string, after state.ProxyState, stopErr error) {
	t.Helper()
	dir := setupTestRepo(t)
	resetRootCmd()
	store, err := state.NewFileStore(filepath.Join(dir, ".portree"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(&state.State{Proxy: record}); err != nil {
		t.Fatal(err)
	}
	original := signalProxy
	t.Cleanup(func() { signalProxy = original })
	signalProxy = func(pid int, _ syscall.Signal) error {
		t.Errorf("process %d was signaled", pid)
		return syscall.EPERM
	}
	stderr = captureStderr(t, func() {
		// The flag keeps its value between tests, and quiet hides warnings.
		rootCmd.SetArgs([]string{"proxy", "stop", "--quiet=false"})
		stopErr = rootCmd.Execute()
	})
	st, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	return stderr, st.Proxy, stopErr
}

func TestProxyStopClearsRecordOfForeignProcess(t *testing.T) {
	stderr, after, err := stopWithRecord(t, state.ProxyState{PID: 1, Status: state.StatusRunning, ProcessStart: "earlier"})
	if err != nil {
		t.Errorf("proxy stop failed: %v", err)
	}
	if !strings.Contains(stderr, "stale proxy record") {
		t.Errorf("stderr %q does not warn about the stale proxy record", stderr)
	}
	if after != (state.ProxyState{Status: state.StatusStopped}) {
		t.Errorf("proxy record = %+v, want it cleared", after)
	}
}

func TestProxyStopKeepsRecordOfForeignProcessWithoutStartTime(t *testing.T) {
	record := state.ProxyState{PID: 1, Status: state.StatusRunning}
	_, after, err := stopWithRecord(t, record)
	if err == nil || !strings.Contains(err.Error(), "cannot tell whether process 1 is the proxy") {
		t.Errorf("err = %v, want it to say that the process is unverified", err)
	}
	if after != record {
		t.Errorf("proxy record = %+v, want it kept as %+v", after, record)
	}
}

// captureStderr returns what fn writes to standard error. The logger keeps the
// os.Stderr pointer it found at start, so the file behind the pointer is swapped.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	original := *os.Stderr
	*os.Stderr = *file
	defer func() { *os.Stderr = original }()
	fn()
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	return string(out)
}
