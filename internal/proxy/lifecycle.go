package proxy

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/fairy-pitta/portree/internal/logging"
	"github.com/fairy-pitta/portree/internal/process"
	"github.com/fairy-pitta/portree/internal/state"
)

// EnsureRunning starts the proxy as a detached daemon if it isn't already
// running. Idempotent: a second call while the proxy is alive is a no-op.
//
// The daemon is spawned via re-exec of the portree binary with `proxy start`.
// The child detaches into a new session (Setsid) so it survives the calling
// shell. stdout/stderr are redirected to .portree/logs/proxy.log so any
// startup error is recoverable post-mortem.
//
// commonRoot must be the canonical state-and-config root (typically resolved
// via git.MainWorktreeRoot).
//
// When a process has the recorded PID but cannot be verified, the ports decide.
// When all of them are free, that process does not serve them, so a proxy starts.
//
// The returned message says what was done.
func EnsureRunning(commonRoot string, https bool, ports []int) (string, error) {
	stateDir := filepath.Join(commonRoot, ".portree")
	store, err := state.NewFileStore(stateDir)
	if err != nil {
		return "", fmt.Errorf("creating state store: %w", err)
	}

	record, err := loadRecord(store)
	if err != nil {
		return "", err
	}
	switch Identify(record) {
	case Running:
		return fmt.Sprintf("Proxy already running (PID %d)", record.PID), nil
	case Stale:
		logging.Warn("ignoring the stale proxy record: process %d is not the proxy", record.PID)
	case Unverified:
		for _, port := range ports {
			if !process.IsPortAvailable(port) {
				message := fmt.Sprintf("Proxy not started, because port %d is in use: %s. If it is the proxy, it keeps serving. "+
					"If it is not, free the port and try again", port, UnverifiedMessage(record.PID))
				return message, nil
			}
		}
	}

	// Prepare log file before spawning the daemon.
	logsDir := filepath.Join(commonRoot, ".portree", "logs")
	if err := os.MkdirAll(logsDir, 0700); err != nil {
		return "", fmt.Errorf("creating logs dir: %w", err)
	}
	logPath := filepath.Join(logsDir, "proxy.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return "", fmt.Errorf("opening proxy log: %w", err)
	}
	defer func() { _ = logFile.Close() }()

	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("resolving executable path: %w", err)
	}

	args := []string{"proxy", "start"}
	if https {
		args = append(args, "--https")
	}

	// The daemon inherits the caller's working directory, which is inside a git
	// worktree. commonRoot is not when the common git directory is a bare repository.
	daemon := exec.Command(exe, args...)
	daemon.Stdout = logFile
	daemon.Stderr = logFile
	daemon.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := daemon.Start(); err != nil {
		return "", fmt.Errorf("spawning proxy daemon: %w", err)
	}

	// Watch for early daemon exit so a crash (bad flag, port already bound,
	// missing dependency) surfaces immediately instead of waiting out the
	// 3-second registration deadline.
	exited := make(chan error, 1)
	go func() { exited <- daemon.Wait() }()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case waitErr := <-exited:
			return "", fmt.Errorf("proxy daemon exited before registering: %w; check %s", waitErr, logPath)
		default:
		}
		var ready bool
		var pid int
		if err := store.WithLock(func() error {
			st, err := store.Load()
			if err != nil {
				return err
			}
			if st.Proxy.Status == state.StatusRunning && st.Proxy.PID == daemon.Process.Pid {
				ready = true
				pid = st.Proxy.PID
			}
			return nil
		}); err == nil && ready {
			return fmt.Sprintf("Proxy started (PID %d) — log: %s", pid, logPath), nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "", fmt.Errorf("proxy did not start within timeout; check %s", logPath)
}

// ReleaseIfUnused stops the proxy iff no worktree currently has running
// services. The calling site is responsible for stopping its own services
// before invoking this — only services that remain alive after that count
// toward "still in use". listeners is the number of proxy ports, which sets how
// long the proxy may take to end. The returned message says what was done.
func ReleaseIfUnused(commonRoot string, listeners int) (string, error) {
	stateDir := filepath.Join(commonRoot, ".portree")
	store, err := state.NewFileStore(stateDir)
	if err != nil {
		return "", fmt.Errorf("creating state store: %w", err)
	}

	var active []string
	if err := store.WithLock(func() error {
		st, err := store.Load()
		if err != nil {
			return err
		}
		for branch, services := range st.Services {
			for svcName, ss := range services {
				if ss.Status == state.StatusRunning && ss.PID > 0 && process.IsProcessRunning(ss.PID) {
					active = append(active, fmt.Sprintf("%s/%s", branch, svcName))
				}
			}
		}
		return nil
	}); err != nil {
		return "", err
	}

	if len(active) > 0 {
		return "Proxy still in use by: " + strings.Join(active, ", "), nil
	}

	stopped, err := Stop(store, syscall.Kill, StopTimeout(listeners))
	if err != nil {
		return "", err
	}
	if stopped {
		return "Proxy stopped.", nil
	}
	return "Proxy not running.", nil
}

// StopTimeout returns how long a proxy with the given number of listeners may
// take to end after SIGTERM. The listeners shut down one after another, and each
// waits up to shutdownTimeout for its open requests. One more shutdownTimeout
// covers the state update and the exit.
func StopTimeout(listeners int) time.Duration {
	return time.Duration(listeners+1) * shutdownTimeout
}

// SignalFunc sends a signal to a process. It is syscall.Kill outside tests.
type SignalFunc func(pid int, sig syscall.Signal) error

// Stop ends the recorded proxy and clears its record. It reports whether a
// proxy was ended. It sends SIGTERM only to a process that is known to be the
// proxy, and returns once that process has ended. A proxy that still runs after
// the timeout is left running and reported as an error, and so is a process that
// cannot be verified.
func Stop(store *state.FileStore, signal SignalFunc, timeout time.Duration) (bool, error) {
	record, err := loadRecord(store)
	if err != nil {
		return false, err
	}
	switch Identify(record) {
	case NotRunning:
		return false, clearRecord(store, record)
	case Stale:
		logging.Warn("clearing the stale proxy record: process %d is not the proxy", record.PID)
		return false, clearRecord(store, record)
	case Unverified:
		return false, fmt.Errorf("%s. If it is the proxy, end it with `kill %d`. If it is not, "+
			"`portree up --ensure-proxy` replaces the record once the proxy ports are free",
			UnverifiedMessage(record.PID), record.PID)
	}

	if err := signal(record.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return false, fmt.Errorf("sending SIGTERM to proxy process %d: %w", record.PID, err)
	}
	deadline := time.Now().Add(timeout)
	// Unverified means here that the start time could not be read this time, which
	// does not show that the process has ended.
	for identity := Running; identity == Running || identity == Unverified; identity = Identify(record) {
		if time.Now().After(deadline) {
			return false, fmt.Errorf("proxy process %d still runs %s after SIGTERM", record.PID, timeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return true, clearRecord(store, record)
}

func loadRecord(store *state.FileStore) (state.ProxyState, error) {
	var record state.ProxyState
	err := store.WithLock(func() error {
		st, err := store.Load()
		if err != nil {
			return err
		}
		record = st.Proxy
		return nil
	})
	if err != nil {
		return record, fmt.Errorf("loading proxy state: %w", err)
	}
	return record, nil
}

// clearRecord marks the proxy as stopped, unless the record has changed since it
// was read: the proxy records its own stop, and a new proxy may have started.
func clearRecord(store *state.FileStore, record state.ProxyState) error {
	err := store.WithLock(func() error {
		st, err := store.Load()
		if err != nil {
			return err
		}
		if st.Proxy != record || record.Status != state.StatusRunning {
			return nil
		}
		st.Proxy = state.ProxyState{Status: state.StatusStopped}
		return store.Save(st)
	})
	if err != nil {
		return fmt.Errorf("updating proxy state: %w", err)
	}
	return nil
}
