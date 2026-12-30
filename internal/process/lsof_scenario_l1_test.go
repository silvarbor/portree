package process

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/fairy-pitta/portree/internal/git"
	"github.com/fairy-pitta/portree/internal/state"
)

const (
	recordedPort = 19150
	// lsofOutputEnv makes this test binary print the text and end.
	lsofOutputEnv = "PORTREE_TEST_LSOF_OUTPUT"
)

func init() {
	if output, ok := os.LookupEnv(lsofOutputEnv); ok {
		fmt.Print(output)
		os.Exit(0)
	}
}

// standInLsof puts an lsof into PATH that ignores its arguments and prints the text.
// It is this test binary.
func standInLsof(t *testing.T, output string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(self, filepath.Join(dir, "lsof")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv(lsofOutputEnv, output)
	// The race detector lets each process sleep for a second at its end.
	t.Setenv("GORACE", "atexit_sleep_ms=0")
}

// Every output here comes from an lsof that does not show a process of the recorded
// group listening on the recorded port.
func TestStopServicesTrustsOnlyListenerThatLsofShows(t *testing.T) {
	const listening = "f3\nPTCP\nn127.0.0.1:19150\nTST=LISTEN\n"
	for _, tc := range []struct {
		name   string
		output func(pid int) string
	}{
		{"nothing", func(int) string { return "" }},
		{"an unrelated PID", func(int) string { return "1\n" }},
		{"the recorded PID alone", func(pid int) string { return fmt.Sprintf("%d\n", pid) }},
		{"another format", func(pid int) string {
			return fmt.Sprintf("%[1]d\t/bin/sleep\t/dev/null\n%[1]d\t/bin/sleep\tsocket:[19150]\n", pid)
		}},
		{"the table format", func(pid int) string {
			return fmt.Sprintf("COMMAND PID USER FD TYPE DEVICE SIZE/OFF NODE NAME\nsleep %d me 3u IPv4 0x1 0t0 TCP 127.0.0.1:19150 (LISTEN)\n", pid)
		}},
		{"no files", func(pid int) string { return fmt.Sprintf("p%[1]d\ng%[1]d\n", pid) }},
		{"another group listens", func(pid int) string {
			return "p1\ng1\n" + listening + fmt.Sprintf("p%[1]d\ng%[1]d\nf4\nPTCP\nn127.0.0.1:80\nTST=LISTEN\n", pid)
		}},
		{"no group", func(pid int) string { return fmt.Sprintf("p%d\n", pid) + listening }},
		{"another port with the same ending", func(pid int) string {
			return fmt.Sprintf("p%[1]d\ng%[1]d\nf3\nPTCP\nn127.0.0.1:29150\nTST=LISTEN\nf4\nPTCP\nn*:119150\nTST=LISTEN\n", pid)
		}},
		{"a connection", func(pid int) string {
			return fmt.Sprintf("p%[1]d\ng%[1]d\nf3\nPTCP\nn127.0.0.1:80->127.0.0.1:19150\nTST=ESTABLISHED\n", pid)
		}},
		{"port and state of different files", func(pid int) string {
			return fmt.Sprintf("p%[1]d\ng%[1]d\nf3\nPTCP\nn127.0.0.1:19150\nTST=CLOSED\nf4\nPTCP\nn127.0.0.1:80\nTST=LISTEN\n", pid)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, store := newTestManager(t)
			pid, running := startOther(t)
			saveRecord(t, store, state.RunningServiceState(recordedPort, pid))
			standInLsof(t, tc.output(pid))

			results := mgr.StopServices(&git.Worktree{Path: t.TempDir(), Branch: "main"}, "web")
			if len(results) != 1 || results[0].Err == nil || results[0].Stopped {
				t.Errorf("results = %+v, want an unverified service", results)
			}
			if !running() {
				t.Error("the process was ended")
			}
			if got := loadRecord(t, store); got.PID != pid {
				t.Errorf("record = %+v, want it kept", got)
			}
		})
	}
}

func TestParseListeners(t *testing.T) {
	// The form that lsof 4.91 prints: a process on another port, and one that listens
	// on both IPv4 and IPv6.
	output := "p100\ng100\nf3\nPTCP\nn127.0.0.1:80\nTST=LISTEN\nTQR=0\nTQS=0\n" +
		"p101\ng100\nf4\nPTCP\nn*:19150\nTST=LISTEN\nTQR=0\nTQS=0\nf5\nPTCP\nn[::1]:19150\nTST=LISTEN\n"
	got := parseListeners(output, recordedPort)
	if want := (Listener{PID: 101, Group: 100}); len(got) != 1 || got[0] != want {
		t.Errorf("parseListeners() = %v, want %v", got, want)
	}
}

func TestListenersOnTellsFreePortFromUnreadableOutput(t *testing.T) {
	used, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = used.Close() }()
	addr, ok := used.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("address %v is not one of TCP", used.Addr())
	}
	usedPort := addr.Port

	found, err := ListenersOn(usedPort)
	if err != nil || len(found) != 1 || found[0].PID != os.Getpid() {
		t.Errorf("used port: ListenersOn() = %v, %v, want this process", found, err)
	}
	if found, err := ListenersOn(recordedPort); err != nil || len(found) != 0 {
		t.Errorf("free port: ListenersOn() = %v, %v, want none", found, err)
	}
	standInLsof(t, "")
	if _, err := ListenersOn(usedPort); !errors.Is(err, ErrHiddenListener) {
		t.Errorf("used port, empty output: err = %v, want ErrHiddenListener", err)
	}
	standInLsof(t, "1\n")
	if _, err := ListenersOn(recordedPort); !errors.Is(err, ErrLsofOutput) {
		t.Errorf("unreadable output: err = %v, want ErrLsofOutput", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := ListenersOn(recordedPort); !errors.Is(err, ErrNoLsof) {
		t.Errorf("no lsof: err = %v, want ErrNoLsof", err)
	}
}
