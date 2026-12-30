package controls_test

import (
	"bufio"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fairy-pitta/portree/internal/proxy"
)

// TestProxyStopReportsProcessThatIgnoresSIGTERM checks that a process which
// outlives the time limit is reported and left running.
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

	err = proxy.StopAndWait(syscall.Kill, pid, 200*time.Millisecond)
	if err == nil {
		t.Fatal("StopAndWait returned no error for a process that ignores SIGTERM")
	}
	if !strings.Contains(err.Error(), strconv.Itoa(pid)) {
		t.Errorf("error %q does not name process %d", err, pid)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Errorf("process %d was not left running: %v", pid, err)
	}
}
