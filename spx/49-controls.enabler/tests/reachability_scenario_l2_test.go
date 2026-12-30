package controls_test

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fairy-pitta/portree/internal/proxy"
	"github.com/fairy-pitta/portree/internal/state"
)

// answerEnv makes this test binary a service that answers every request with the
// status in its value.
const answerEnv = "PORTREE_TEST_ANSWER"

func init() {
	answer, ok := os.LookupEnv(answerEnv)
	if !ok {
		return
	}
	status, err := strconv.Atoi(answer)
	if err != nil {
		os.Exit(1)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if status == http.StatusFound {
			w.Header().Set("Location", "http://127.0.0.1:1/")
		}
		w.WriteHeader(status)
	})
	server := &http.Server{Addr: "127.0.0.1:" + os.Getenv("PORT"), Handler: handler, ReadHeaderTimeout: time.Second}
	_ = server.ListenAndServe()
	os.Exit(1)
}

// reachableServices returns by "worktree/service" what `status --json` and `ls --json`
// report about the way through the proxy.
func reachableServices(t *testing.T, dir string) (status, ls map[string]bool) {
	t.Helper()
	status, ls = map[string]bool{}, map[string]bool{}

	stdout, stderr, code := runPortree(t, dir, "status", "--all", "--json")
	var reports []struct {
		Worktree string `json:"worktree"`
		Services []struct {
			Name      string `json:"name"`
			ProxyURL  string `json:"proxy_url"`
			Reachable bool   `json:"proxy_reachable"`
		} `json:"services"`
	}
	if err := json.Unmarshal([]byte(stdout), &reports); err != nil || code != 0 {
		t.Fatalf("status: exit %d, %v, %s", code, err, stderr)
	}
	for _, report := range reports {
		for _, service := range report.Services {
			if service.ProxyURL == "" {
				t.Errorf("status shows no proxy URL for %s/%s", report.Worktree, service.Name)
			}
			status[report.Worktree+"/"+service.Name] = service.Reachable
		}
	}

	stdout, stderr, code = runPortree(t, dir, "ls", "--json")
	var entries []struct {
		Worktree  string `json:"worktree"`
		Service   string `json:"service"`
		Reachable bool   `json:"reachable"`
	}
	if err := json.Unmarshal([]byte(stdout), &entries); err != nil || code != 0 {
		t.Fatalf("ls: exit %d, %v, %s", code, err, stderr)
	}
	for _, entry := range entries {
		ls[entry.Worktree+"/"+entry.Service] = entry.Reachable
	}
	return status, ls
}

func TestReachableThroughProxyOnlyWhenServiceAnswers(t *testing.T) {
	dir := setupTestRepo(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	services := []struct{ name, answer string }{
		{"found", "302"}, {"login", "401"}, {"missing", "404"}, {"ended", "200"}, {"never", "200"},
	}
	var toml strings.Builder
	for i, service := range services {
		fmt.Fprintf(&toml, "[services.%s]\ncommand = \"%s=%s exec '%s'\"\nport_range = { min = %d, max = %d }\nproxy_port = %d\n\n",
			service.name, answerEnv, service.answer, self, 19970+i, 19970+i, 19010+i)
	}
	if err := os.WriteFile(filepath.Join(dir, ".portree.toml"), []byte(toml.String()), 0600); err != nil {
		t.Fatal(err)
	}
	commitConfig(t, dir)
	branch := mainBranchName(t, dir)
	addWorktree(t, dir, filepath.Join(t.TempDir(), "feature"), "feature")

	t.Cleanup(func() { runPortree(t, dir, "down", "--all", "--release-proxy") })
	for _, service := range services[:4] {
		if _, stderr, code := runPortree(t, dir, "up", "--service", service.name, "--ensure-proxy"); code != 0 {
			t.Fatalf("up --service %s: exit %d, %s", service.name, code, stderr)
		}
	}

	want := map[string]bool{
		branch + "/found": true, branch + "/login": true, branch + "/missing": true, branch + "/ended": true,
		// This service never started, and the proxy knows no service of this worktree.
		branch + "/never": false,
		"feature/found":   false, "feature/login": false, "feature/missing": false, "feature/ended": false, "feature/never": false,
	}
	check := func(when string) {
		t.Helper()
		var problems []string
		// The services need a moment to listen.
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(200 * time.Millisecond) {
			problems = nil
			status, ls := reachableServices(t, dir)
			for name, reachable := range want {
				if got, ok := status[name]; !ok || got != reachable {
					problems = append(problems, fmt.Sprintf("status --json: %s reachable %v, want %v", name, got, reachable))
				}
				if got, ok := ls[name]; !ok || got != reachable {
					problems = append(problems, fmt.Sprintf("ls --json: %s reachable %v, want %v", name, got, reachable))
				}
			}
			if len(problems) == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %s", when, strings.Join(problems, "; "))
			}
		}
	}
	check("while the services run")

	human, _, _ := runPortree(t, dir, "status")
	table, _, _ := runPortree(t, dir, "ls")
	for port, reachable := range map[int]bool{19010: true, 19011: true, 19012: true, 19013: true, 19014: false} {
		url := fmt.Sprintf("http://%s.localhost:%d", branch, port)
		if line := lineWith(human, url); strings.Contains(line, "unreachable") == reachable || !strings.Contains(line, "reachable") {
			t.Errorf("status shows %q, want reachable %v", line, reachable)
		}
		if line := lineWith(table, url); line == "" || strings.Contains(line, "(unreachable)") == reachable {
			t.Errorf("ls shows %q, want reachable %v", line, reachable)
		}
	}

	if _, stderr, code := runPortree(t, dir, "down", "--service", "ended"); code != 0 {
		t.Fatalf("down --service ended: exit %d, %s", code, stderr)
	}
	want[branch+"/ended"] = false
	check("after a service has ended")
}

// lineWith returns the first line that holds the text.
func lineWith(output, text string) string {
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, text) {
			return line
		}
	}
	return ""
}

// The proxy of this repository has ended without clearing its record, and another
// program answers on its port as a proxy does for a service.
func TestStaleProxyRecordShowsNoProxyURL(t *testing.T) {
	dir := setupTestRepo(t)
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewFileStore(filepath.Join(dir, ".portree"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(&state.State{
		Services:        map[string]map[string]*state.ServiceState{},
		PortAssignments: map[string]int{},
		Proxy:           state.ProxyState{PID: ended.Process.Pid, Status: state.StatusRunning},
	}); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:19000")
	if err != nil {
		t.Fatal(err)
	}
	other := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(proxy.ForwardedHeader, "1")
	})}
	go func() { _ = other.Serve(listener) }()
	t.Cleanup(func() { _ = other.Close() })

	for _, args := range [][]string{{"status", "--json"}, {"status"}, {"ls", "--json"}, {"ls"}} {
		stdout, stderr, code := runPortree(t, dir, args...)
		if code != 0 {
			t.Errorf("%v: exit %d, %s", args, code, stderr)
		}
		if strings.Contains(stdout, ":19000") || strings.Contains(stdout, `"reachable":true`) || strings.Contains(stdout, `"proxy_reachable": true`) {
			t.Errorf("%v shows the way through a proxy that has ended:\n%s", args, stdout)
		}
	}
}

// The port of the service accepts connections and gives no HTTP answer, so the proxy
// answers 502 itself.
func TestProxyAnswers502ForOpenPort(t *testing.T) {
	dir := setupTestRepo(t)
	toml := "[services.web]\ncommand = \"sleep 100\"\nport_range = { min = 19980, max = 19980 }\nproxy_port = 19020\n"
	if err := os.WriteFile(filepath.Join(dir, ".portree.toml"), []byte(toml), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runPortree(t, dir, "down", "--release-proxy") })
	if _, stderr, code := runPortree(t, dir, "up", "--ensure-proxy"); code != 0 {
		t.Fatalf("up: exit %d, %s", code, stderr)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:19980")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	request, err := http.NewRequest(http.MethodHead, "http://127.0.0.1:19020", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = mainBranchName(t, dir) + ".localhost:19020"
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusBadGateway {
		t.Fatalf("the proxy answers %d, want 502", response.StatusCode)
	}

	stdout, stderr, code := runPortree(t, dir, "status", "--json")
	var reports []struct {
		Services []struct {
			ProxyURL string `json:"proxy_url"`
			Direct   bool   `json:"direct_reachable"`
			Proxy    bool   `json:"proxy_reachable"`
		} `json:"services"`
	}
	if err := json.Unmarshal([]byte(stdout), &reports); err != nil || code != 0 || len(reports) != 1 || len(reports[0].Services) != 1 {
		t.Fatalf("status: exit %d, %v, %s%s", code, err, stdout, stderr)
	}
	if got := reports[0].Services[0]; got.ProxyURL == "" || !got.Direct || got.Proxy {
		t.Errorf("status shows %+v, want a proxy URL, direct reachable and proxy not reachable", got)
	}
}
