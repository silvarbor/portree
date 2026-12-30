package controls_test

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestProxyStopReturnsAfterProxyExit holds a request open through the proxy, so
// that the proxy needs a measurable time to shut down. Both commands must let it
// finish by itself and return only once its process has ended.
func TestProxyStopReturnsAfterProxyExit(t *testing.T) {
	for _, args := range [][]string{
		{"proxy", "stop"},
		{"down", "--release-proxy"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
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

			if _, stderr, code := runPortree(t, mainDir, args...); code != 0 {
				t.Fatalf("exit %d, stderr: %s", code, stderr)
			}
			if err := syscall.Kill(proxyPID, 0); err == nil {
				t.Errorf("proxy process %d still runs after the command returned", proxyPID)
			}
			if status, _ := readProxyState(t, mainDir); status != "stopped" {
				t.Errorf("proxy status = %q, want %q", status, "stopped")
			}
			log, err := os.ReadFile(filepath.Join(mainDir, ".portree", "logs", "proxy.log"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(log), "Proxy stopped.") {
				t.Errorf("the proxy did not finish its shutdown; log: %s", log)
			}
		})
	}
}

// TestEndingProxyKeepsRecordOfNewerProxy checks that a proxy which ends does not
// clear a record that names another proxy.
func TestEndingProxyKeepsRecordOfNewerProxy(t *testing.T) {
	mainDir := setupTestRepo(t)
	if _, stderr, code := runPortree(t, mainDir, "up", "--ensure-proxy"); code != 0 {
		t.Fatalf("up --ensure-proxy: %d, %s", code, stderr)
	}
	_, proxyPID := readProxyState(t, mainDir)
	runPortree(t, mainDir, "down", "--all")

	newer := os.Getpid()
	writeProxyRecord(t, mainDir, newer, "newer")
	if err := syscall.Kill(proxyPID, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitForExit(proxyPID, 10*time.Second)

	if err := syscall.Kill(proxyPID, 0); err == nil {
		t.Fatalf("proxy process %d did not end", proxyPID)
	}
	if status, recorded := readProxyState(t, mainDir); status != "running" || recorded != newer {
		t.Errorf("proxy record = %q, %d, want the newer one of process %d", status, recorded, newer)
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
