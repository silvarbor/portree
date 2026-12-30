package controls_test

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestProxyStopReturnsAfterProxyExit holds a request open through the proxy, so
// that the proxy needs a measurable time to shut down, and checks that
// `portree proxy stop` returns only once the proxy process has ended.
func TestProxyStopReturnsAfterProxyExit(t *testing.T) {
	mainDir := setupTestRepo(t)

	if _, stderr, code := runPortree(t, mainDir, "up", "--ensure-proxy"); code != 0 {
		t.Fatalf("up --ensure-proxy: %d, %s", code, stderr)
	}
	proxyPID, ok := waitForProxyStatus(t, mainDir, "running", 3*time.Second)
	t.Cleanup(func() {
		runPortree(t, mainDir, "proxy", "stop")
		waitForExit(proxyPID, 10*time.Second)
		runPortree(t, mainDir, "down", "--all")
	})
	if !ok {
		t.Fatal("proxy did not start")
	}

	holdRequestThroughProxy(t, mainDir)

	if _, stderr, code := runPortree(t, mainDir, "proxy", "stop"); code != 0 {
		t.Fatalf("proxy stop: %d, %s", code, stderr)
	}
	if err := syscall.Kill(proxyPID, 0); err == nil {
		t.Errorf("proxy process %d still runs after `proxy stop` returned", proxyPID)
	}
	if status, _ := readProxyState(t, mainDir); status != "stopped" {
		t.Errorf("proxy status = %q after `proxy stop`, want %q", status, "stopped")
	}
}

// holdRequestThroughProxy sends one request through the proxy to a backend that
// answers only when the test ends, and returns once the backend has received it.
func holdRequestThroughProxy(t *testing.T, mainDir string) {
	t.Helper()
	stdout, stderr, code := runPortree(t, mainDir, "ls", "--json")
	if code != 0 {
		t.Fatalf("ls --json: %d, %s", code, stderr)
	}
	var entries []struct {
		Worktree string `json:"worktree"`
		Port     int    `json:"port"`
	}
	if err := json.Unmarshal([]byte(stdout), &entries); err != nil || len(entries) != 1 {
		t.Fatalf("ls --json returned %q (%v), want one entry", stdout, err)
	}

	// The configured service only sleeps, so its allocated port is free to bind.
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", entries[0].Port))
	if err != nil {
		t.Fatalf("binding the service port: %v", err)
	}
	received := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	backend := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		once.Do(func() { close(received) })
		<-release
	})}
	go func() { _ = backend.Serve(listener) }()

	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:19000/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = entries[0].Worktree + ".localhost:19000"
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	t.Cleanup(func() {
		close(release)
		_ = backend.Close()
		<-done
	})

	select {
	case <-received:
	case <-time.After(3 * time.Second):
		t.Fatal("the request did not reach the backend through the proxy")
	}
}

// waitForExit polls until the process has ended or the timeout has passed.
func waitForExit(pid int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for pid > 0 && time.Now().Before(deadline) && syscall.Kill(pid, 0) == nil {
		time.Sleep(20 * time.Millisecond)
	}
}
