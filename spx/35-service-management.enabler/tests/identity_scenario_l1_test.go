package servicemanagement_test

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fairy-pitta/portree/internal/git"
	"github.com/fairy-pitta/portree/internal/process"
	"github.com/fairy-pitta/portree/internal/state"
)

// The helper processes of these tests are this test binary, started again with
// testProcessEnv. Each leads a process group of its own, as a service does, so a
// signal to it or to its group can reach no other process.
const testProcessEnv = "PORTREE_TEST_PROCESS"

func init() {
	role, ok := os.LookupEnv(testProcessEnv)
	if !ok {
		return
	}
	kind, addr, _ := strings.Cut(role, "=")
	switch kind {
	case "idle":
	case "ignore-term":
		// Here addr is the file that receives the PID.
		signal.Ignore(syscall.SIGTERM)
		if err := os.WriteFile(addr, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			os.Exit(1)
		}
	case "listen":
		if _, err := net.Listen("tcp", addr); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
	case "parent":
		// The child listens and says that it is ready. It stays in this group.
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), testProcessEnv+"=listen="+addr)
		child.Stdout = os.Stdout
		if err := child.Start(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		time.Sleep(time.Minute)
	}
	fmt.Println("ready")
	time.Sleep(time.Minute)
	os.Exit(0)
}

// startProcess starts a helper process. The returned function reports whether it
// still runs.
func startProcess(t *testing.T, role string) (pid int, running func() bool) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), testProcessEnv+"="+role)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	ended := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(ended)
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-ended
	})
	if err != nil || line != "ready\n" {
		t.Fatalf("helper process %q did not start: %q, %v", role, line, err)
	}
	return cmd.Process.Pid, func() bool {
		select {
		case <-ended:
			return false
		case <-time.After(200 * time.Millisecond):
			return true
		}
	}
}

const (
	recordedPort = 19550
	recordedAddr = "127.0.0.1:19550"
	// otherStart stands for the start time of a service that ended before another
	// process received its PID, for example in a restart of the computer.
	otherStart = "not the start time of any process"
)

func startTime(t *testing.T, pid int) string {
	t.Helper()
	start, err := process.StartTime(pid)
	if err != nil {
		t.Fatal(err)
	}
	return start
}

func TestStartTimeIdentifiesProcess(t *testing.T) {
	first, _ := startProcess(t, "idle")
	time.Sleep(20 * time.Millisecond) // the clock tick of Linux is 10 ms
	second, _ := startProcess(t, "idle")

	if a, b := startTime(t, first), startTime(t, first); a != b {
		t.Errorf("start time changed from %q to %q", a, b)
	}
	if a, b := startTime(t, first), startTime(t, second); a == b {
		t.Errorf("two processes have the start time %q", a)
	}
}

func TestStartTimeOfEndedProcess(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Until Wait collects it, the ended process keeps its PID.
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := process.StartTime(cmd.Process.Pid)
		if errors.Is(err, process.ErrNoProcess) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("err = %v for a process that has ended, want ErrNoProcess", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = cmd.Wait()
	if _, err := process.StartTime(cmd.Process.Pid); !errors.Is(err, process.ErrNoProcess) {
		t.Errorf("err = %v after the process was collected, want ErrNoProcess", err)
	}
}

func TestIdentifyService(t *testing.T) {
	const trueStart = "true"
	for _, tc := range []struct {
		name, role, start string
		want              process.ServiceIdentity
	}{
		{"start time agrees", "idle", trueStart, process.ServiceRunning},
		{"start time differs", "idle", otherStart, process.ServiceStale},
		{"start time differs, but the port agrees", "listen=" + recordedAddr, otherStart, process.ServiceStale},
		{"no start time, process listens", "listen=" + recordedAddr, "", process.ServiceRunning},
		{"no start time, child listens", "parent=" + recordedAddr, "", process.ServiceRunning},
		{"no start time, nothing listens", "idle", "", process.ServiceUnverified},
		{"no start time, listens on another port", "listen=127.0.0.1:19551", "", process.ServiceUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pid, _ := startProcess(t, tc.role)
			record := state.RunningServiceState(recordedPort, pid)
			record.ProcessStart = tc.start
			if tc.start == trueStart {
				record.ProcessStart = startTime(t, pid)
			}
			if got := process.IdentifyService(record); got != tc.want {
				t.Errorf("IdentifyService() = %v, want %v", got, tc.want)
			}
		})
	}
}

// Another program can hold the port of a service that an older version started.
func TestIdentifyServiceIgnoresListenerOutsideGroup(t *testing.T) {
	startProcess(t, "listen="+recordedAddr)
	pid, _ := startProcess(t, "idle")
	if got := process.IdentifyService(state.RunningServiceState(recordedPort, pid)); got != process.ServiceUnverified {
		t.Errorf("IdentifyService() = %v, want ServiceUnverified", got)
	}
}

func TestIdentifyServiceWithoutRunningProcess(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	for name, record := range map[string]*state.ServiceState{
		"no record": nil,
		"stopped":   state.StoppedServiceState(recordedPort),
		"ended":     state.RunningServiceState(recordedPort, cmd.Process.Pid),
	} {
		if got := process.IdentifyService(record); got != process.ServiceNotRunning {
			t.Errorf("%s: IdentifyService() = %v, want ServiceNotRunning", name, got)
		}
	}
}

func TestStartServicesRecordsStartTime(t *testing.T) {
	mgr, store, worktreeDir := newTestStack(t)
	tree := &git.Worktree{Path: worktreeDir, Branch: "main"}
	t.Cleanup(func() { mgr.StopServices(tree, "") })
	for _, r := range mgr.StartServices(tree, "") {
		if r.Err != nil {
			t.Fatal(r.Err)
		}
	}
	record := loadService(t, store)
	if want := startTime(t, record.PID); record.ProcessStart != want {
		t.Errorf("recorded start time = %q, want %q", record.ProcessStart, want)
	}
}

func saveService(t *testing.T, store *state.FileStore, record *state.ServiceState) {
	t.Helper()
	st := &state.State{
		Services:        map[string]map[string]*state.ServiceState{"main": {"web": record}},
		PortAssignments: map[string]int{state.PortKey("main", "web"): record.Port},
	}
	if err := store.Save(st); err != nil {
		t.Fatal(err)
	}
}

func loadService(t *testing.T, store *state.FileStore) *state.ServiceState {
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

func TestStopServicesComparesRecord(t *testing.T) {
	for _, tc := range []struct {
		name, role, start  string
		ends, stale, fails bool
	}{
		{"start time differs", "idle", otherStart, false, true, false},
		{"no start time, child listens", "parent=" + recordedAddr, "", true, false, false},
		{"no start time, nothing listens", "idle", "", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, store, worktreeDir := newTestStack(t)
			pid, running := startProcess(t, tc.role)
			record := state.RunningServiceState(recordedPort, pid)
			record.ProcessStart = tc.start
			saveService(t, store, record)

			results := mgr.StopServices(&git.Worktree{Path: worktreeDir, Branch: "main"}, "")
			if len(results) != 1 {
				t.Fatalf("got %d results, want 1", len(results))
			}
			r := results[0]
			if r.Stopped != tc.ends || r.Stale != tc.stale || (r.Err != nil) != tc.fails {
				t.Errorf("result = %+v, want stopped %v, stale %v, error %v", r, tc.ends, tc.stale, tc.fails)
			}
			if got := running(); got == tc.ends {
				t.Errorf("process runs: %v, want %v", got, !tc.ends)
			}
			got := loadService(t, store)
			if kept := got.Status == state.StatusRunning && got.PID == pid; kept != tc.fails {
				t.Errorf("record = %+v, want it kept only after an error", got)
			}
		})
	}
}

func TestStartServicesDoesNotDuplicateUnverifiedService(t *testing.T) {
	mgr, store, worktreeDir := newTestStack(t)
	pid, running := startProcess(t, "idle")
	saveService(t, store, state.RunningServiceState(recordedPort, pid))

	results := mgr.StartServices(&git.Worktree{Path: worktreeDir, Branch: "main"}, "")
	if len(results) != 1 || results[0].Err == nil {
		t.Fatalf("results = %+v, want one error", results)
	}
	if !running() {
		t.Error("the unverified process was ended")
	}
	if got := loadService(t, store); got.PID != pid {
		t.Errorf("record = %+v, want it kept", got)
	}
}

// A dashboard keeps the services it started. Another terminal can stop one and
// start it again.
func TestStopServicesEndsServiceThatAnotherProcessRestarted(t *testing.T) {
	mgr, store, worktreeDir := newTestStack(t)
	tree := &git.Worktree{Path: worktreeDir, Branch: "main"}
	for _, r := range mgr.StartServices(tree, "") {
		if r.Err != nil {
			t.Fatal(r.Err)
		}
	}
	if err := process.StopPID(loadService(t, store).PID); err != nil {
		t.Fatal(err)
	}
	pid, running := startProcess(t, "idle")
	record := state.RunningServiceState(recordedPort, pid)
	record.ProcessStart = startTime(t, pid)
	saveService(t, store, record)

	for _, r := range mgr.StopServices(tree, "") {
		if r.Err != nil || !r.Stopped {
			t.Errorf("result = %+v, want the service stopped", r)
		}
	}
	if running() {
		t.Error("the restarted service still runs")
	}
}
