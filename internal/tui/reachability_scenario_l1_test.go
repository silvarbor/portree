package tui

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/fairy-pitta/portree/internal/config"
	"github.com/fairy-pitta/portree/internal/git"
	"github.com/fairy-pitta/portree/internal/proxy"
	"github.com/fairy-pitta/portree/internal/state"
)

func portOf(t *testing.T, listener net.Listener) int {
	t.Helper()
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("address %v is not one of TCP", listener.Addr())
	}
	return addr.Port
}

// unusedPort returns a port on which nothing listens.
func unusedPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	return portOf(t, listener)
}

// The dashboard asks a real proxy. One service answers 404, and the other never
// started, so the proxy itself answers 404 for it.
func TestDashboardShowsServiceReachableOnlyWhenItAnswers(t *testing.T) {
	service := httptest.NewServer(http.NotFoundHandler())
	defer service.Close()

	store, err := state.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ports := map[string]int{"answers": unusedPort(t), "never": unusedPort(t)}
	cfg := &config.Config{Services: map[string]config.ServiceConfig{
		"answers": {ProxyPort: ports["answers"]}, "never": {ProxyPort: ports["never"]},
	}}
	if err := store.Save(&state.State{
		Services:        map[string]map[string]*state.ServiceState{},
		PortAssignments: map[string]int{state.PortKey("main", "answers"): portOf(t, service.Listener)},
		Proxy:           state.ProxyState{PID: os.Getpid(), Status: state.StatusRunning},
	}); err != nil {
		t.Fatal(err)
	}
	server := proxy.NewProxyServer(proxy.NewResolver(cfg, store), nil)
	if err := server.Start(ports); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Stop() }()

	m := testModel(t, nil)
	m.cfg, m.store, m.trees, m.width = cfg, store, []git.Worktree{{Path: t.TempDir(), Branch: "main"}}, 160
	message, ok := m.refreshStatus().(StatusUpdateMsg)
	if !ok || len(message.Rows) != 2 {
		t.Fatalf("refreshStatus() = %+v, want two rows", message)
	}
	m.Update(message)
	view := m.View()
	for _, row := range message.Rows {
		want := row.Service == "answers"
		if row.Reachable != want {
			t.Errorf("%s: reachable = %v, want %v", row.Service, row.Reachable, want)
		}
		marker := "✗ "
		if want {
			marker = "✓ "
		}
		if !strings.Contains(view, marker+row.URL) {
			t.Errorf("the dashboard does not show %q:\n%s", marker+row.URL, view)
		}
	}
}

// The recorded proxy has ended, and another program answers on its port as a proxy does
// for a service.
func TestDashboardShowsNoProxyURLForStaleProxyRecord(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(proxy.ForwardedHeader, "1")
	}))
	defer other.Close()
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	m := testModel(t, nil)
	m.cfg = &config.Config{Services: map[string]config.ServiceConfig{"web": {ProxyPort: portOf(t, other.Listener)}}}
	m.trees = []git.Worktree{{Path: t.TempDir(), Branch: "main"}}
	if err := m.store.Save(&state.State{
		Services:        map[string]map[string]*state.ServiceState{},
		PortAssignments: map[string]int{},
		Proxy:           state.ProxyState{PID: ended.Process.Pid, Status: state.StatusRunning},
	}); err != nil {
		t.Fatal(err)
	}
	m.proxyRunning = true
	m.Update(m.refreshStatus())
	if m.proxyRunning {
		t.Error("the dashboard shows a proxy that has ended as running")
	}
	if len(m.rows) != 1 || m.rows[0].URL != "" || m.rows[0].Reachable {
		t.Errorf("rows = %+v, want one without a proxy URL and not reachable", m.rows)
	}
}
