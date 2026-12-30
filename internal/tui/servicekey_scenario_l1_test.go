package tui

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/fairy-pitta/portree/internal/config"
	"github.com/fairy-pitta/portree/internal/git"
	"github.com/fairy-pitta/portree/internal/logging"
	"github.com/fairy-pitta/portree/internal/port"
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

const recordedServicePort = 19850

// serviceDashboard returns a dashboard after its first refresh. Its only service
// has a record that names the process.
func serviceDashboard(t *testing.T, pid int, start string) *Model {
	t.Helper()
	root := t.TempDir()
	store, err := state.NewFileStore(filepath.Join(root, ".portree"))
	if err != nil {
		t.Fatal(err)
	}
	record := state.RunningServiceState(recordedServicePort, pid)
	record.ProcessStart = start
	if err := store.Save(&state.State{
		Services:        map[string]map[string]*state.ServiceState{"main": {"web": record}},
		PortAssignments: map[string]int{state.PortKey("main", "web"): recordedServicePort},
	}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Services: map[string]config.ServiceConfig{"web": {
		Command: "sleep 60", PortRange: config.PortRange{Min: 19800, Max: 19899}, ProxyPort: 19000,
	}}}
	m := &Model{
		cfg: cfg, commonRoot: root, store: store, keys: DefaultKeyMap(), width: 100, height: 40,
		manager: process.NewManager(cfg, store, port.NewRegistry(store, cfg)),
		trees:   []git.Worktree{{Path: root, Branch: "main"}},
	}
	t.Cleanup(func() { m.manager.StopServices(&m.trees[0], "") })
	updated, _ := m.Update(m.refreshStatus())
	return mustModel(t, updated)
}

func pressKey(t *testing.T, m *Model, key rune) ActionResultMsg {
	t.Helper()
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
	if cmd == nil {
		t.Fatalf("key %q returned no command", key)
	}
	result, ok := cmd().(ActionResultMsg)
	if !ok {
		t.Fatalf("key %q returned no ActionResultMsg", key)
	}
	return result
}

// wantWholeMessage checks that each word of the message stands in the dashboard and
// that no line is wider than the terminal, which would cut it off.
func wantWholeMessage(t *testing.T, m *Model, message string) {
	t.Helper()
	view := m.View()
	for _, line := range strings.Split(view, "\n") {
		if width := lipgloss.Width(line); width > m.width {
			t.Errorf("a line is %d columns wide in a terminal of %d: %q", width, m.width, line)
		}
	}
	shown := strings.Join(strings.Fields(strings.ReplaceAll(view, "│", " ")), " ")
	if want := strings.Join(strings.Fields(message), " "); !strings.Contains(shown, want) {
		t.Errorf("the dashboard does not show the whole message %q:\n%s", want, view)
	}
}

func recordedService(t *testing.T, m *Model) *state.ServiceState {
	t.Helper()
	st, err := m.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	return state.GetServiceState(st, "main", "web")
}

// A service that an older version started and that does not listen on its port, or
// another process that received the PID of such a service.
func TestServiceKeysLeaveUnverifiedProcessAlone(t *testing.T) {
	for _, key := range []rune{'x', 'r', 's', 'X', 'a', 'o'} {
		t.Run(string(key), func(t *testing.T) {
			pid, running := startProcess(t, "idle")
			m := serviceDashboard(t, pid, "")
			if view := m.View(); !strings.Contains(view, "? unverified") {
				t.Errorf("view does not show the service as unverified:\n%s", view)
			}
			result := pressKey(t, m, key)
			if !result.IsError || !strings.Contains(result.Message, "cannot tell whether") {
				t.Errorf("result = %+v, want an error that says that the service is unverified", result)
			}
			m.Update(result)
			wantWholeMessage(t, m, result.Message)
			if !running() {
				t.Error("the process was ended")
			}
			if got := recordedService(t, m); got.PID != pid {
				t.Errorf("record = %+v, want it kept", got)
			}
		})
	}
}

// The service ended without portree, for example in a restart of the computer, and
// another process received its PID.
func TestServiceKeysLeaveProcessOfStaleRecordAlone(t *testing.T) {
	for key, want := range map[rune]string{
		'x': "is not running; cleared its record",
		'r': "Restarted web",
		's': "Started web",
		'X': "Stopped 0 services",
		'a': "Started 1 services",
		'o': "is not running",
	} {
		t.Run(string(key), func(t *testing.T) {
			pid, running := startProcess(t, "idle")
			m := serviceDashboard(t, pid, "earlier")
			if view := m.View(); !strings.Contains(view, "○ stopped") {
				t.Errorf("view does not show the service as stopped:\n%s", view)
			}
			if result := pressKey(t, m, key); !strings.Contains(result.Message, want) {
				t.Errorf("message = %q, want it to contain %q", result.Message, want)
			}
			if !running() {
				t.Error("the process was ended")
			}
		})
	}
}

func TestStopKeyEndsRecordedService(t *testing.T) {
	pid, running := startProcess(t, "idle")
	start, err := process.StartTime(pid)
	if err != nil {
		t.Fatal(err)
	}
	m := serviceDashboard(t, pid, start)
	if view := m.View(); !strings.Contains(view, "● running") {
		t.Errorf("view does not show the service as running:\n%s", view)
	}
	if result := pressKey(t, m, 'x'); result.IsError || result.Message != "Stopped web for main" {
		t.Errorf("result = %+v, want the service stopped", result)
	}
	if running() {
		t.Error("the service still runs")
	}
}

// Log messages on the terminal would write over the dashboard.
func TestLogToFile(t *testing.T) {
	dir := t.TempDir()
	restore, err := logToFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	logging.Warn("while the dashboard draws")
	restore()

	content, err := os.ReadFile(filepath.Join(dir, "logs", "dashboard.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "while the dashboard draws") {
		t.Errorf("dashboard.log holds %q", content)
	}
	if previous := logging.SetOutput(os.Stderr); previous != os.Stderr {
		t.Error("restore did not bring back the previous destination")
	}
}

// logThenQuit stands for the keyboard. It logs a message while the dashboard reads
// from it, and then presses q.
type logThenQuit struct{ logged bool }

func (k *logThenQuit) Read(p []byte) (int, error) {
	if k.logged {
		return 0, io.EOF
	}
	k.logged = true
	logging.Warn("logged while the dashboard runs")
	return copy(p, "q"), nil
}

func TestRunSendsMessagesToDashboardLog(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Services: map[string]config.ServiceConfig{"web": {
		Command: "sleep 60", PortRange: config.PortRange{Min: 19800, Max: 19899}, ProxyPort: 19000,
	}}}
	var terminal bytes.Buffer
	previous := logging.SetOutput(&terminal)
	t.Cleanup(func() { logging.SetOutput(previous) })

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := Run(cfg, root, tea.WithContext(ctx), tea.WithInput(&logThenQuit{}), tea.WithOutput(io.Discard)); err != nil {
		t.Fatal(err)
	}

	content, err := os.ReadFile(filepath.Join(root, ".portree", "logs", "dashboard.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "logged while the dashboard runs") {
		t.Errorf("dashboard.log holds %q", content)
	}
	if strings.Contains(terminal.String(), "logged while") {
		t.Errorf("the terminal received %q", terminal.String())
	}
	if now := logging.SetOutput(&terminal); now != &terminal {
		t.Error("messages do not go to the terminal again after the dashboard has ended")
	}
}

func TestWrapWords(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"short", "short"},
		{"end it with kill -- -123", "end it\nwith kill\n-- -123"},
		{"/a/very/long/path", "/a/very/lo\nng/path"},
		{"two\nlines", "two\nlines"},
	} {
		if got := wrapWords(tc.text, 10); got != tc.want {
			t.Errorf("wrapWords(%q, 10) = %q, want %q", tc.text, got, tc.want)
		}
	}
}
