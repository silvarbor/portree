package controls_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/fairy-pitta/portree/internal/process"
	"github.com/fairy-pitta/portree/internal/state"
)

// The helper processes of these tests are this test binary, started again with
// testProcessEnv. Each leads a process group of its own, as a service does, so a
// signal to it or to its group can reach no other process.
const testProcessEnv = "PORTREE_TEST_PROCESS"

// lsofOutputEnv makes this test binary print the text and end, as an lsof that
// ignores its arguments.
const lsofOutputEnv = "PORTREE_TEST_LSOF_OUTPUT"

func init() {
	if output, ok := os.LookupEnv(lsofOutputEnv); ok {
		fmt.Print(output)
		os.Exit(0)
	}
	role, ok := os.LookupEnv(testProcessEnv)
	if !ok {
		return
	}
	kind, addr, _ := strings.Cut(role, "=")
	switch kind {
	case "idle":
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

// A user reaches these records as follows.
//   - verified: `portree up` of this version started the service.
//   - by port: an older version started it, or saved the state file afterwards.
//     Such records hold no start time.
//   - unverified: the same, and the service does not listen on its port, or it
//     ended and another process received its PID.
//   - stale: the service ended without `portree down`, for example in a restart of
//     the computer, and another process received its PID.
var serviceRecords = map[string]struct {
	role, start string
}{
	"verified":   {"idle", "true"},
	"by port":    {"parent=127.0.0.1:19950", ""},
	"unverified": {"idle", ""},
	"stale":      {"listen=127.0.0.1:19950", "not the start time of any process"},
	// The same, with a listener on all addresses, as many development servers have.
	"stale, all IPv4": {"listen=0.0.0.0:19950", "not the start time of any process"},
	"stale, all":      {"listen=:19950", "not the start time of any process"},
}

const servicePort = 19950

// setupServiceRecord creates a repository whose state file holds one record of the
// named kind for the service `web` of the branch.
func setupServiceRecord(t *testing.T, kind, branch string) (dir string, pid int, running func() bool) {
	t.Helper()
	dir = setupTestRepo(t)
	if branch == "" {
		branch = currentBranch(t, dir)
	}
	pid, running = startProcess(t, serviceRecords[kind].role)
	record := state.RunningServiceState(servicePort, pid)
	record.ProcessStart = serviceRecords[kind].start
	if record.ProcessStart == "true" {
		start, err := process.StartTime(pid)
		if err != nil {
			t.Fatal(err)
		}
		record.ProcessStart = start
	}
	store, err := state.NewFileStore(filepath.Join(dir, ".portree"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(&state.State{
		Services:        map[string]map[string]*state.ServiceState{branch: {"web": record}},
		PortAssignments: map[string]int{state.PortKey(branch, "web"): servicePort},
	}); err != nil {
		t.Fatal(err)
	}
	return dir, pid, running
}

func currentBranch(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "branch", "--show-current")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// recordedPID returns the PID of the service that the state file shows as running,
// or 0.
func recordedPID(t *testing.T, dir, branch string) int {
	t.Helper()
	if branch == "" {
		branch = currentBranch(t, dir)
	}
	store, err := state.NewFileStore(filepath.Join(dir, ".portree"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if ss := state.GetServiceState(st, branch, "web"); ss != nil && ss.Status == state.StatusRunning {
		return ss.PID
	}
	return 0
}

func wantOutput(t *testing.T, output string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(output, part) {
			t.Errorf("output %q does not contain %q", output, part)
		}
	}
}

func TestDownComparesServiceRecord(t *testing.T) {
	for _, tc := range []struct {
		kind       string
		ends, kept bool
		code       int
		says       string
	}{
		{"verified", true, false, 0, "1 service stopped"},
		{"by port", true, false, 0, "1 service stopped"},
		{"unverified", false, true, 1, "cannot tell whether process"},
		{"stale", false, false, 0, "stale record"},
	} {
		for _, args := range [][]string{{"down"}, {"down", "--all"}, {"down", "--quiet"}} {
			t.Run(tc.kind+"/"+strings.Join(args, " "), func(t *testing.T) {
				dir, pid, running := setupServiceRecord(t, tc.kind, "")
				_, stderr, code := runPortree(t, dir, args...)
				if code != tc.code {
					t.Errorf("exit %d, want %d; stderr: %s", code, tc.code, stderr)
				}
				if got := running(); got == tc.ends {
					t.Errorf("process runs: %v, want %v", got, !tc.ends)
				}
				if kept := recordedPID(t, dir, "") == pid; kept != tc.kept {
					t.Errorf("record kept: %v, want %v", kept, tc.kept)
				}
				if args[len(args)-1] != "--quiet" || tc.code != 0 {
					wantOutput(t, stderr, tc.says)
				}
				if !tc.ends && strings.Contains(stderr, "service stopped") {
					t.Errorf("stderr %q counts a service that was not stopped", stderr)
				}
			})
		}
	}
}

// Both ways out that the message names must work.
func TestDownNamesWaysOutForUnverifiedService(t *testing.T) {
	t.Run("it is the service", func(t *testing.T) {
		dir, pid, running := setupServiceRecord(t, "unverified", "")
		_, stderr, _ := runPortree(t, dir, "down")
		wantOutput(t, stderr, fmt.Sprintf("`kill -- -%d`", pid))
		if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		if running() {
			t.Fatal("the process still runs")
		}
		if _, stderr, code := runPortree(t, dir, "down"); code != 0 {
			t.Errorf("down afterwards: exit %d, stderr: %s", code, stderr)
		}
	})
	t.Run("it is not the service", func(t *testing.T) {
		dir, _, running := setupServiceRecord(t, "unverified", "")
		_, stderr, _ := runPortree(t, dir, "down")
		wantOutput(t, stderr, "`portree reset`")
		if _, stderr, code := runPortree(t, dir, "reset"); code != 0 {
			t.Fatalf("reset: exit %d, stderr: %s", code, stderr)
		}
		if !running() {
			t.Error("reset ended the unrelated process")
		}
		if pid := recordedPID(t, dir, ""); pid != 0 {
			t.Errorf("the record still names process %d", pid)
		}
	})
}

// `portree reset` acts on every service of the worktree, so the message has to say
// what happens to the healthy ones.
func TestAdviceForUnverifiedServiceNextToHealthyOne(t *testing.T) {
	dir := setupTestRepo(t)
	config := "[services.api]\ncommand = \"sleep 100\"\nport_range = { min = 19950, max = 19950 }\nproxy_port = 19000\n\n" +
		"[services.worker]\ncommand = \"sleep 100\"\nport_range = { min = 19951, max = 19951 }\nproxy_port = 19001\n"
	if err := os.WriteFile(filepath.Join(dir, ".portree.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	api, apiRuns := startProcess(t, "listen=127.0.0.1:19950")
	worker, workerRuns := startProcess(t, "idle")
	start, err := process.StartTime(api)
	if err != nil {
		t.Fatal(err)
	}
	healthy := state.RunningServiceState(19950, api)
	healthy.ProcessStart = start
	branch := currentBranch(t, dir)
	store, err := state.NewFileStore(filepath.Join(dir, ".portree"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(&state.State{
		Services: map[string]map[string]*state.ServiceState{branch: {
			"api": healthy, "worker": state.RunningServiceState(19951, worker),
		}},
		PortAssignments: map[string]int{state.PortKey(branch, "api"): 19950, state.PortKey(branch, "worker"): 19951},
	}); err != nil {
		t.Fatal(err)
	}

	_, stderr, code := runPortree(t, dir, "down", "--service", "worker")
	if code == 0 {
		t.Error("down --service worker: exit 0, want an error")
	}
	wantOutput(t, stderr, fmt.Sprintf("`kill -- -%d`", worker), "`portree reset`", "all services of the worktree",
		"ends every process that listens on one of their ports", "clears all their records", "runs on without a record")
	if !apiRuns() || !workerRuns() {
		t.Fatal("down --service worker ended a process")
	}
	stdout, stderr, _ := runPortree(t, dir, "doctor")
	wantOutput(t, stdout+stderr, "portree down --service <name>")

	if _, stderr, code := runPortree(t, dir, "reset"); code != 0 {
		t.Fatalf("reset: exit %d, stderr: %s", code, stderr)
	}
	if apiRuns() {
		t.Error("the message says that reset ends the listener of the other service, but it runs")
	}
	if !workerRuns() {
		t.Error("the message says that a service that does not listen runs on, but it ended")
	}
	st, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for name, record := range st.Services[branch] {
		if record.Status != state.StatusStopped {
			t.Errorf("the record of %s was not cleared: %+v", name, record)
		}
	}
}

// The message must not say that no listener was found when nothing could look.
func TestDownNamesMissingLsof(t *testing.T) {
	dir, pid, running := setupServiceRecord(t, "by port", "")
	tools := t.TempDir()
	for _, name := range []string{"git", "sh"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(tools, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", tools)

	_, stderr, code := runPortree(t, dir, "down")
	if code == 0 {
		t.Error("exit 0, want an error")
	}
	wantOutput(t, stderr, "`lsof`", "did not run", "Install `lsof`")
	if strings.Contains(stderr, "was found listening") {
		t.Errorf("stderr %q says that something looked for a listener", stderr)
	}
	if !running() || recordedPID(t, dir, "") != pid {
		t.Error("the process or its record was not left alone")
	}
}

func TestTwoDownAtTheSameTime(t *testing.T) {
	dir, _, running := setupServiceRecord(t, "verified", "")
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if _, stderr, code := runPortree(t, dir, "down"); code != 0 {
				t.Errorf("exit %d, stderr: %s", code, stderr)
			}
		})
	}
	wg.Wait()
	if running() {
		t.Error("the service still runs")
	}
}

func TestDownWithoutRunningService(t *testing.T) {
	dir := setupTestRepo(t)
	_, stderr, code := runPortree(t, dir, "down")
	if code != 0 {
		t.Errorf("exit %d, want 0", code)
	}
	wantOutput(t, stderr, "No services were running.")
	if strings.Contains(stderr, "service stopped") {
		t.Errorf("stderr %q counts a service as stopped", stderr)
	}
}

func TestUpComparesServiceRecord(t *testing.T) {
	for _, tc := range []struct {
		kind string
		code int
		says string
	}{
		{"verified", 0, "already running"},
		{"by port", 0, "already running"},
		{"unverified", 1, "cannot tell whether process"},
		// The process with the PID of the service holds its port.
		{"stale", 1, "port 19950 is already in use"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			dir, pid, running := setupServiceRecord(t, tc.kind, "")
			_, stderr, code := runPortree(t, dir, "up")
			if code != tc.code {
				t.Errorf("exit %d, want %d", code, tc.code)
			}
			wantOutput(t, stderr, tc.says)
			if !running() {
				t.Error("up ended the recorded process")
			}
			if kept := recordedPID(t, dir, "") == pid; kept != (tc.kind != "stale") {
				t.Errorf("record kept: %v", kept)
			}
		})
	}
}

// Each round gives the two commands a new chance to start the service twice.
func TestTwoUpAtTheSameTime(t *testing.T) {
	for range 5 {
		dir := setupTestRepo(t)
		started := filepath.Join(dir, "started")
		config := fmt.Sprintf("[services.web]\ncommand = \"echo $$ >> '%s'; exec sleep 100\"\n"+
			"port_range = { min = 19900, max = 19999 }\nproxy_port = 19000\n", started)
		if err := os.WriteFile(filepath.Join(dir, ".portree.toml"), []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { runPortree(t, dir, "down") })

		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() {
				if _, stderr, code := runPortree(t, dir, "up"); code != 0 {
					t.Errorf("exit %d, stderr: %s", code, stderr)
				}
			})
		}
		wg.Wait()
		time.Sleep(100 * time.Millisecond)
		pids, err := os.ReadFile(started)
		if err != nil {
			t.Fatal(err)
		}
		if count := len(strings.Fields(string(pids))); count != 1 {
			t.Fatalf("the service started %d times, want once", count)
		}
	}
}

func TestUpReplacesStaleServiceRecord(t *testing.T) {
	dir, pid, running := setupServiceRecord(t, "verified", "")
	store, err := state.NewFileStore(filepath.Join(dir, ".portree"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	branch := currentBranch(t, dir)
	st.Services[branch]["web"].ProcessStart = "earlier"
	if err := store.Save(st); err != nil {
		t.Fatal(err)
	}

	_, stderr, code := runPortree(t, dir, "up")
	t.Cleanup(func() { runPortree(t, dir, "down") })
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if !running() {
		t.Error("up ended an unrelated process")
	}
	if now := recordedPID(t, dir, ""); now == 0 || now == pid {
		t.Errorf("the record names process %d, want a new one", now)
	}
}

func TestStatusAndLsCompareServiceRecord(t *testing.T) {
	for kind, want := range map[string]string{
		"verified": "running", "by port": "running", "unverified": "unverified", "stale": "stopped",
	} {
		t.Run(kind, func(t *testing.T) {
			dir, pid, _ := setupServiceRecord(t, kind, "")
			wantPID := pid
			if want == "stopped" {
				wantPID = 0
			}

			stdout, _, _ := runPortree(t, dir, "status", "--json")
			var reports []struct {
				Services []struct {
					Status string `json:"status"`
					PID    int    `json:"pid"`
				} `json:"services"`
			}
			if err := json.Unmarshal([]byte(stdout), &reports); err != nil || len(reports) != 1 || len(reports[0].Services) != 1 {
				t.Fatalf("status --json returned %q (%v)", stdout, err)
			}
			if got := reports[0].Services[0]; got.Status != want || got.PID != wantPID {
				t.Errorf("status --json: %+v, want %s, %d", got, want, wantPID)
			}
			human, _, _ := runPortree(t, dir, "status")
			wantOutput(t, human, want)

			stdout, _, _ = runPortree(t, dir, "ls", "--json")
			var entries []struct {
				Status string `json:"status"`
				PID    int    `json:"pid"`
			}
			if err := json.Unmarshal([]byte(stdout), &entries); err != nil || len(entries) != 1 {
				t.Fatalf("ls --json returned %q (%v)", stdout, err)
			}
			if got := entries[0]; got.Status != want || got.PID != wantPID {
				t.Errorf("ls --json: %+v, want %s, %d", got, want, wantPID)
			}
		})
	}
}

func TestPruneAndDoctorCompareServiceRecord(t *testing.T) {
	for _, tc := range []struct {
		kind           string
		kept           bool
		doctor, pruned string
	}{
		{"verified", true, "state file healthy", "No orphaned or stale"},
		{"by port", true, "state file healthy", "No orphaned or stale"},
		{"unverified", true, "1 unverified", "kept 1 entry"},
		{"stale", false, "1 stale", "Reaped 1 stale"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			dir, pid, running := setupServiceRecord(t, tc.kind, "")
			stdout, stderr, _ := runPortree(t, dir, "doctor")
			wantOutput(t, stdout+stderr, tc.doctor)

			_, stderr, code := runPortree(t, dir, "down", "--prune")
			if code != 0 {
				t.Errorf("down --prune: exit %d", code)
			}
			wantOutput(t, stderr, tc.pruned)
			if !running() {
				t.Error("down --prune ended the process")
			}
			if kept := recordedPID(t, dir, "") == pid; kept != tc.kept {
				t.Errorf("record kept: %v, want %v", kept, tc.kept)
			}
		})
	}
}

func TestDoctorNamesUnverifiedNextToStaleRecord(t *testing.T) {
	dir, _, _ := setupServiceRecord(t, "stale", "")
	other, _ := startProcess(t, "idle")
	store, err := state.NewFileStore(filepath.Join(dir, ".portree"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	state.SetServiceState(st, "feature", "web", state.RunningServiceState(19951, other))
	if err := store.Save(st); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, _ := runPortree(t, dir, "doctor")
	wantOutput(t, stdout+stderr, "1 stale", "1 unverified", fmt.Sprintf("feature/web (PID %d)", other))
}

// A service of another worktree decides whether the proxy is still used.
func TestReleaseProxyComparesServiceRecord(t *testing.T) {
	for kind, inUse := range map[string]bool{
		"verified": true, "by port": true, "unverified": true, "stale": false,
	} {
		t.Run(kind, func(t *testing.T) {
			dir, _, running := setupServiceRecord(t, kind, "feature")
			_, stderr, code := runPortree(t, dir, "down", "--release-proxy")
			if code != 0 {
				t.Errorf("exit %d, stderr: %s", code, stderr)
			}
			if got := strings.Contains(stderr, "still in use by: feature/web"); got != inUse {
				t.Errorf("proxy in use: %v, want %v; stderr: %s", got, inUse, stderr)
			}
			if !running() {
				t.Error("the process of another worktree was ended")
			}
		})
	}
}

func standInLsof(t *testing.T, output string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	if err := os.Symlink(self, filepath.Join(tools, "lsof")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(lsofOutputEnv, output)
	// The race detector lets each process sleep for a second at its end.
	t.Setenv("GORACE", "atexit_sleep_ms=0")
}

func TestLsofThatShowsNoListener(t *testing.T) {
	for name, output := range map[string]string{
		"PIDs alone":     "%[1]d\n",
		"another format": "%[1]d\t/bin/service\tsocket:[19950]\n",
		"nothing":        "",
	} {
		for _, args := range [][]string{{"down"}, {"reset"}, {"reset", "--proxy-port"}} {
			t.Run(name+"/"+strings.Join(args, " "), func(t *testing.T) {
				// The service listens on its port, and another process on the proxy port.
				dir, pid, running := setupServiceRecord(t, "by port", "")
				other, otherRuns := startProcess(t, "listen=127.0.0.1:19000")
				text := output
				if text != "" {
					text = fmt.Sprintf(output, pid) + fmt.Sprintf(output, other)
				}
				standInLsof(t, text)

				_, stderr, code := runPortree(t, dir, args...)
				if code == 0 {
					t.Errorf("exit 0, want an error; stderr: %s", stderr)
				}
				if args[0] == "reset" {
					wantOutput(t, stderr, "`lsof`", "no process was signaled")
				} else if text != "" {
					wantOutput(t, stderr, "the output of `lsof` does not show")
				}
				if len(args) == 2 {
					wantOutput(t, stderr, "resetting proxy port 19000")
				}
				if !running() || !otherRuns() {
					t.Error("a process was ended")
				}
				if recordedPID(t, dir, "") != pid {
					t.Error("the record was not kept")
				}
			})
		}
	}
}

func TestPortInUseOnAllAddresses(t *testing.T) {
	for _, kind := range []string{"stale, all IPv4", "stale, all"} {
		t.Run("up/"+kind, func(t *testing.T) {
			dir, _, running := setupServiceRecord(t, kind, "")
			_, stderr, code := runPortree(t, dir, "up")
			if code == 0 {
				t.Error("exit 0, want an error")
			}
			wantOutput(t, stderr, "port 19950 is already in use")
			if !running() {
				t.Error("up ended the process that listens")
			}
			if pid := recordedPID(t, dir, ""); pid != 0 {
				t.Errorf("the record names process %d, want none", pid)
			}
		})
		t.Run("reset/"+kind, func(t *testing.T) {
			dir, pid, running := setupServiceRecord(t, kind, "")
			standInLsof(t, "")
			_, stderr, code := runPortree(t, dir, "reset")
			if code == 0 {
				t.Error("exit 0, want an error")
			}
			wantOutput(t, stderr, "the port is in use", "no process was signaled")
			if !running() || recordedPID(t, dir, "") != pid {
				t.Error("the process or its record was not left alone")
			}
		})
	}
}

func TestResetOfFreePort(t *testing.T) {
	for output, cleared := range map[string]bool{"": true, "1\n": false} {
		t.Run(fmt.Sprintf("lsof prints %q", output), func(t *testing.T) {
			dir, _, running := setupServiceRecord(t, "unverified", "")
			standInLsof(t, output)
			_, stderr, code := runPortree(t, dir, "reset")
			if (code == 0) != cleared {
				t.Errorf("exit %d, stderr: %s", code, stderr)
			}
			if got := recordedPID(t, dir, "") == 0; got != cleared {
				t.Errorf("record cleared: %v, want %v", got, cleared)
			}
			if !running() {
				t.Error("the process was ended")
			}
		})
	}
}

func TestResetEndsListenerAndClearsRecord(t *testing.T) {
	for kind, ends := range map[string]bool{"by port": true, "unverified": false} {
		t.Run(kind, func(t *testing.T) {
			dir, _, running := setupServiceRecord(t, kind, "")
			if _, stderr, code := runPortree(t, dir, "reset"); code != 0 {
				t.Errorf("exit %d, stderr: %s", code, stderr)
			}
			if running() == ends {
				t.Errorf("the process was ended: %v, want %v", !ends, ends)
			}
			if pid := recordedPID(t, dir, ""); pid != 0 {
				t.Errorf("the record still names process %d", pid)
			}
		})
	}
}
