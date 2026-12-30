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

// TestProxyStopClearsRecordOfForeignProcess checks that a recorded PID which
// this user may not signal is treated as a stale record. The signal call is
// injected, so the test needs no process of a second user.
func TestProxyStopClearsRecordOfForeignProcess(t *testing.T) {
	dir := setupTestRepo(t)
	resetRootCmd()

	store, err := state.NewFileStore(filepath.Join(dir, ".portree"))
	if err != nil {
		t.Fatal(err)
	}
	// This process is alive, so only the refused signal marks the record stale.
	recorded := os.Getpid()
	if err := store.Save(&state.State{
		Proxy: state.ProxyState{PID: recorded, Status: state.StatusRunning},
	}); err != nil {
		t.Fatal(err)
	}

	original := signalProxy
	t.Cleanup(func() { signalProxy = original })
	var signaled []int
	signalProxy = func(pid int, _ syscall.Signal) error {
		signaled = append(signaled, pid)
		return syscall.EPERM
	}

	var stopErr error
	stderr := captureStderr(t, func() {
		// The flag keeps its value between tests, and quiet hides warnings.
		rootCmd.SetArgs([]string{"proxy", "stop", "--quiet=false"})
		stopErr = rootCmd.Execute()
	})

	if stopErr != nil {
		t.Errorf("proxy stop failed: %v", stopErr)
	}
	if len(signaled) != 1 || signaled[0] != recorded {
		t.Errorf("signaled %v, want [%d]", signaled, recorded)
	}
	if !strings.Contains(stderr, "stale proxy record") {
		t.Errorf("stderr %q does not warn about the stale proxy record", stderr)
	}
	st, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if st.Proxy.PID != 0 || st.Proxy.Status != state.StatusStopped {
		t.Errorf("proxy record = %+v, want it cleared", st.Proxy)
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
