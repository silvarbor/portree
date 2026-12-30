package controls_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const bystanderEnv = "PORTREE_TEST_BYSTANDER_LISTEN"

// init turns the test binary into the process of startBystander when it is asked
// to. It stands for an unrelated process that received the PID of the proxy.
func init() {
	addr, ok := os.LookupEnv(bystanderEnv)
	if !ok {
		return
	}
	if addr != "" {
		if _, err := net.Listen("tcp", addr); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
	}
	fmt.Println("ready")
	time.Sleep(time.Minute)
	os.Exit(0)
}

// startBystander starts an unrelated process, which listens on addr unless it is
// empty. The process leads its own group, because `portree reset` signals groups.
// The returned function reports whether the process still runs.
func startBystander(t *testing.T, addr string) (pid int, running func() bool) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), bystanderEnv+"="+addr)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "ready\n" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("bystander did not start: %q, %v", line, err)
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

// writeProxyRecord writes a state file whose proxy record names the process. An
// empty start stands for a record of an older version.
func writeProxyRecord(t *testing.T, mainDir string, pid int, start string) {
	t.Helper()
	record := map[string]any{"pid": pid, "status": "running"}
	if start != "" {
		record["process_start"] = start
	}
	raw, err := json.Marshal(map[string]any{"proxy": record})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(mainDir, ".portree")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

const (
	staleStart = "not the start time of any process"
	proxyAddr  = "127.0.0.1:19000"
)

// TestStaleProxyRecordSignalsNoProcess checks the two commands that end the proxy
// against a record whose PID belongs to another process of the same user.
func TestStaleProxyRecordSignalsNoProcess(t *testing.T) {
	for _, args := range [][]string{
		{"proxy", "stop"},
		{"down", "--release-proxy"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			mainDir := setupTestRepo(t)
			pid, running := startBystander(t, "")
			writeProxyRecord(t, mainDir, pid, staleStart)

			_, stderr, code := runPortree(t, mainDir, args...)
			if code != 0 {
				t.Errorf("exit %d, want 0; stderr: %s", code, stderr)
			}
			if !running() {
				t.Error("the command ended an unrelated process")
			}
			if !strings.Contains(stderr, "stale proxy record") {
				t.Errorf("stderr %q does not say that the record was stale", stderr)
			}
			if status, recorded := readProxyState(t, mainDir); status != "stopped" || recorded != 0 {
				t.Errorf("proxy record = %q, %d, want it cleared", status, recorded)
			}
		})
	}
}

// TestUnverifiedProxyRecordSignalsNoProcess checks the same commands against a
// record without a start time.
func TestUnverifiedProxyRecordSignalsNoProcess(t *testing.T) {
	for _, args := range [][]string{
		{"proxy", "stop"},
		{"down", "--release-proxy"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			mainDir := setupTestRepo(t)
			pid, running := startBystander(t, "")
			writeProxyRecord(t, mainDir, pid, "")

			_, stderr, code := runPortree(t, mainDir, args...)
			if code == 0 {
				t.Error("exit 0, want an error, because the proxy may still run")
			}
			if !running() {
				t.Error("the command ended a process it could not verify")
			}
			if !strings.Contains(stderr, "cannot tell whether process "+strconv.Itoa(pid)) {
				t.Errorf("stderr %q does not say that the process is unverified", stderr)
			}
			if !strings.Contains(stderr, "portree up --ensure-proxy") {
				t.Errorf("stderr %q does not name the way out when the process is not the proxy", stderr)
			}
			if status, recorded := readProxyState(t, mainDir); status != "running" || recorded != pid {
				t.Errorf("proxy record = %q, %d, want it kept", status, recorded)
			}
		})
	}
}

// TestUpEnsureProxyReplacesRecordOfOtherProcess checks that a proxy starts when
// the recorded process is not the proxy, or cannot be while the port is free.
func TestUpEnsureProxyReplacesRecordOfOtherProcess(t *testing.T) {
	for name, start := range map[string]string{"stale": staleStart, "unverified": ""} {
		t.Run(name, func(t *testing.T) {
			mainDir := setupTestRepo(t)
			pid, running := startBystander(t, "")
			writeProxyRecord(t, mainDir, pid, start)
			t.Cleanup(func() {
				runPortree(t, mainDir, "proxy", "stop")
				runPortree(t, mainDir, "down", "--all")
			})

			if _, stderr, code := runPortree(t, mainDir, "up", "--ensure-proxy"); code != 0 {
				t.Fatalf("exit %d, stderr: %s", code, stderr)
			}
			if !running() {
				t.Error("the command ended an unrelated process")
			}
			if status, recorded := readProxyState(t, mainDir); status != "running" || recorded == pid {
				t.Errorf("proxy record = %q, %d, want a new running proxy", status, recorded)
			}
		})
	}
}

// TestUpEnsureProxyKeepsUnverifiedProxy checks that a process which may be the
// proxy is left alone and reported while the proxy port is in use.
func TestUpEnsureProxyKeepsUnverifiedProxy(t *testing.T) {
	mainDir := setupTestRepo(t)
	pid, running := startBystander(t, proxyAddr)
	writeProxyRecord(t, mainDir, pid, "")
	t.Cleanup(func() { runPortree(t, mainDir, "down", "--all") })

	_, stderr, code := runPortree(t, mainDir, "up", "--ensure-proxy")
	if code != 0 {
		t.Errorf("exit %d, want 0; stderr: %s", code, stderr)
	}
	if !running() {
		t.Error("the command ended a process it could not verify")
	}
	if !strings.Contains(stderr, "cannot tell whether process "+strconv.Itoa(pid)) {
		t.Errorf("stderr %q does not say that the process is unverified", stderr)
	}
	if !strings.Contains(stderr, "port 19000 is in use") || !strings.Contains(stderr, "free the port") {
		t.Errorf("stderr %q does not name the port to free", stderr)
	}
	if status, recorded := readProxyState(t, mainDir); status != "running" || recorded != pid {
		t.Errorf("proxy record = %q, %d, want it kept", status, recorded)
	}
}

// TestUpEnsureProxyFailsWhilePortInUse checks that a stale record does not hide
// that no proxy can start: the listener on the proxy port is not the proxy.
func TestUpEnsureProxyFailsWhilePortInUse(t *testing.T) {
	mainDir := setupTestRepo(t)
	pid, running := startBystander(t, proxyAddr)
	writeProxyRecord(t, mainDir, pid, staleStart)
	t.Cleanup(func() { runPortree(t, mainDir, "down", "--all") })

	if _, stderr, code := runPortree(t, mainDir, "up", "--ensure-proxy"); code == 0 {
		t.Errorf("exit 0, want an error, because no proxy started; stderr: %s", stderr)
	}
	if !running() {
		t.Error("the command ended an unrelated process")
	}
}

// TestDownReleaseProxyKeepsRecordInUse checks that a running service of another
// worktree keeps the record as it is, whatever process it names.
func TestDownReleaseProxyKeepsRecordInUse(t *testing.T) {
	for name, start := range map[string]string{"stale": staleStart, "unverified": ""} {
		t.Run(name, func(t *testing.T) {
			mainDir := setupTestRepo(t)
			pid, running := startBystander(t, "")
			writeProxyRecord(t, mainDir, pid, start)
			addRunningService(t, mainDir, "feature", os.Getpid())

			_, stderr, code := runPortree(t, mainDir, "down", "--release-proxy")
			if code != 0 || !strings.Contains(stderr, "still in use by: feature/web") {
				t.Errorf("exit %d, stderr %q, want it to name the running service", code, stderr)
			}
			if !running() {
				t.Error("the command ended the recorded process")
			}
			if status, recorded := readProxyState(t, mainDir); status != "running" || recorded != pid {
				t.Errorf("proxy record = %q, %d, want it kept", status, recorded)
			}
		})
	}
}

// addRunningService adds a service of another worktree to the state file.
func addRunningService(t *testing.T, mainDir, branch string, pid int) {
	t.Helper()
	path := filepath.Join(mainDir, ".portree", "state.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	st["services"] = map[string]any{branch: map[string]any{"web": map[string]any{"pid": pid, "status": "running"}}}
	if raw, err = json.Marshal(st); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

// TestStatusComparesProxyRecord checks what status and ls report for each record.
func TestStatusComparesProxyRecord(t *testing.T) {
	for _, tc := range []struct {
		name, start         string
		running, unverified bool
		human               string
	}{
		{"stale", staleStart, false, false, "not running"},
		{"unverified", "", true, true, "unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mainDir := setupTestRepo(t)
			pid, _ := startBystander(t, "")
			writeProxyRecord(t, mainDir, pid, tc.start)

			stdout, stderr, code := runPortree(t, mainDir, "status", "--json")
			if code != 0 {
				t.Fatalf("status --json: exit %d, stderr: %s", code, stderr)
			}
			var reports []struct {
				Proxy struct {
					Running    bool `json:"running"`
					Unverified bool `json:"unverified"`
				} `json:"proxy"`
			}
			if err := json.Unmarshal([]byte(stdout), &reports); err != nil || len(reports) != 1 {
				t.Fatalf("status --json returned %q (%v), want one report", stdout, err)
			}
			if got := reports[0].Proxy; got.Running != tc.running || got.Unverified != tc.unverified {
				t.Errorf("proxy = %+v, want running %v, unverified %v", got, tc.running, tc.unverified)
			}
			if human, _, _ := runPortree(t, mainDir, "status"); !strings.Contains(human, tc.human) {
				t.Errorf("status output %q does not contain %q", human, tc.human)
			}
			list, _, _ := runPortree(t, mainDir, "ls", "--json")
			if hasURL := strings.Contains(list, ".localhost:19000"); hasURL != tc.running {
				t.Errorf("ls lists a proxy URL: %v, want %v; output: %s", hasURL, tc.running, list)
			}
		})
	}
}

// TestResetProxyPortComparesProxyRecord checks that a listener on the proxy port
// is ended when the record is stale, and kept when it may be the proxy.
func TestResetProxyPortComparesProxyRecord(t *testing.T) {
	for _, tc := range []struct {
		name, start string
		kept        bool
	}{
		{"stale", staleStart, false},
		{"unverified", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mainDir := setupTestRepo(t)
			pid, running := startBystander(t, proxyAddr)
			writeProxyRecord(t, mainDir, pid, tc.start)

			_, stderr, code := runPortree(t, mainDir, "reset", "--proxy-port")
			if code != 0 {
				t.Errorf("exit %d, want 0; stderr: %s", code, stderr)
			}
			if got := running(); got != tc.kept {
				t.Errorf("listener still runs: %v, want %v", got, tc.kept)
			}
			if said := strings.Contains(stderr, "cannot tell whether process"); said != tc.kept {
				t.Errorf("stderr says unverified: %v, want %v; stderr: %s", said, tc.kept, stderr)
			}
			if strings.Contains(stderr, "No unrelated processes") {
				t.Errorf("stderr %q says that no process held the port", stderr)
			}
			if tc.kept && !strings.Contains(stderr, "end it with `kill "+strconv.Itoa(pid)+"`") {
				t.Errorf("stderr %q does not say how to free the port", stderr)
			}
		})
	}
}
