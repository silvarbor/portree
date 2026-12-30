package process

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/fairy-pitta/portree/internal/logging"
)

const (
	// stopTimeout is how long a service that this process started may take to end
	// after SIGTERM, and stopPIDTimeout the same for one from the state file.
	stopTimeout    = 10 * time.Second
	stopPIDTimeout = 3 * time.Second
	// killTimeout is how long the system may take to end a process after SIGKILL.
	killTimeout = time.Second
)

// RunnerConfig contains all parameters needed to start a process.
type RunnerConfig struct {
	ServiceName string
	Branch      string
	BranchSlug  string
	Command     string
	Dir         string // absolute working directory
	Port        int
	Env         map[string]string // merged environment variables
	LogDir      string            // directory for log files
	// AllServicePorts maps service name -> assigned port for cross-service env vars.
	AllServicePorts map[string]int
	// AllServiceProxyPorts maps service name -> proxy port for URL env vars.
	AllServiceProxyPorts map[string]int
	// ProxyScheme is "http" or "https" for PT_*_URL env vars.
	ProxyScheme string
}

// Runner manages a single child process.
type Runner struct {
	config  RunnerConfig
	cmd     *exec.Cmd
	logFile *os.File
	done    chan struct{} // closed when the process exits
}

// NewRunner creates a new Runner.
func NewRunner(cfg RunnerConfig) *Runner {
	return &Runner{config: cfg}
}

// Start launches the process.
// Child processes are intentionally detached and survive CLI exit so that
// development servers keep running after the portree command returns.
// Use `portree down` to stop them.
func (r *Runner) Start() (int, error) {
	if r.cmd != nil && r.cmd.Process != nil {
		if r.IsRunning() {
			return 0, fmt.Errorf("service %s is already running (pid %d)", r.config.ServiceName, r.cmd.Process.Pid)
		}
	}

	// Ensure log directory exists.
	if err := os.MkdirAll(r.config.LogDir, 0700); err != nil {
		return 0, fmt.Errorf("creating log dir: %w", err)
	}

	logPath := filepath.Join(r.config.LogDir, fmt.Sprintf("%s.%s.log", r.config.BranchSlug, r.config.ServiceName))
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return 0, fmt.Errorf("opening log file: %w", err)
	}
	r.logFile = f

	r.cmd = exec.Command("sh", "-c", r.config.Command)
	r.cmd.Dir = r.config.Dir
	r.cmd.Stdout = f
	r.cmd.Stderr = f
	r.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	r.cmd.Env = r.buildEnv()

	// Initialize the done channel before Start so that Stop can never
	// encounter a nil channel, even if a panic occurs between Start and
	// the goroutine launch.
	r.done = make(chan struct{})

	if err := r.cmd.Start(); err != nil {
		close(r.done)
		_ = f.Close()
		return 0, fmt.Errorf("starting %s: %w", r.config.ServiceName, err)
	}

	// Track process exit via a single Wait call to avoid the race of calling
	// Wait() twice on the same exec.Cmd.
	go func() {
		_ = r.cmd.Wait()
		close(r.done)
	}()

	return r.cmd.Process.Pid, nil
}

// Stop ends the process group of the service: SIGTERM first, and SIGKILL when a
// process of the group still runs after the timeout.
func (r *Runner) Stop() error {
	if r.logFile != nil {
		defer func() { _ = r.logFile.Close() }()
	}
	if !r.IsRunning() {
		return nil
	}
	if err := stopGroup(r.PID(), stopTimeout); err != nil {
		return err
	}
	select {
	case <-r.done:
		return nil
	case <-time.After(killTimeout):
		return fmt.Errorf("process %d still runs after its group was stopped", r.PID())
	}
}

// Done returns a channel that is closed when the process exits.
// Returns nil if Start has not been called yet.
func (r *Runner) Done() <-chan struct{} {
	return r.done
}

// StopPID ends the process group of a service from the state file, as Stop does. The
// caller must have shown that the process is the service.
func StopPID(pid int) error {
	if err := stopGroup(pid, stopPIDTimeout); err != nil {
		return err
	}
	if _, err := StartTime(pid); !errors.Is(err, ErrNoProcess) {
		return fmt.Errorf("process %d still runs after its group was stopped", pid)
	}
	return nil
}

// sendSignal is syscall.Kill. Tests replace it to see which signals are sent.
var sendSignal = syscall.Kill

// stopGroup ends every process of the group that a service leads. portree starts
// each service as the leader of its own group, so the ID of the group is the PID of
// the service. A child can outlive the leader, so the whole group is waited for. A
// group in which nothing runs gets no signal.
func stopGroup(pgid int, timeout time.Duration) error {
	if pgid <= 1 {
		// A signal to -1 reaches every process, and one to 0 the group of portree.
		return fmt.Errorf("refusing to signal process group %d", pgid)
	}
	for _, step := range []struct {
		signal syscall.Signal
		wait   time.Duration
	}{{syscall.SIGTERM, timeout}, {syscall.SIGKILL, killTimeout}} {
		if !groupRuns(pgid) {
			return nil
		}
		if err := sendSignal(-pgid, step.signal); err != nil {
			logging.Warn("failed to send %v to process group %d: %v", step.signal, pgid, err)
		}
		for deadline := time.Now().Add(step.wait); time.Now().Before(deadline); {
			if !groupRuns(pgid) {
				return nil
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !groupRuns(pgid) {
		return nil
	}
	return fmt.Errorf("a process of group %d still runs after SIGKILL", pgid)
}

// IsRunning reports whether the process that Start launched still runs. It does not
// ask for the PID, because another process can receive the PID of one that ended.
func (r *Runner) IsRunning() bool {
	if r.cmd == nil || r.cmd.Process == nil {
		return false
	}
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

// PID returns the process ID, or 0 if not started.
func (r *Runner) PID() int {
	if r.cmd != nil && r.cmd.Process != nil {
		return r.cmd.Process.Pid
	}
	return 0
}

// IsProcessRunning checks if a process with the given PID is alive.
func IsProcessRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = process.Signal(syscall.Signal(0))
	return err == nil
}

// IsPortAvailable checks if a TCP port is available for binding.
func IsPortAvailable(port int) bool {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// buildEnv constructs the full environment for the child process.
func (r *Runner) buildEnv() []string {
	env := os.Environ()

	// Add global and worktree-override env vars.
	for k, v := range r.config.Env {
		if strings.ContainsRune(k, 0) || strings.ContainsRune(v, 0) {
			logging.Warn("skipping env var %q: contains null byte", k)
			continue
		}
		env = append(env, k+"="+v)
	}

	// Add portree auto-injected vars.
	env = append(env,
		fmt.Sprintf("PORT=%d", r.config.Port),
		fmt.Sprintf("PT_BRANCH=%s", r.config.Branch),
		fmt.Sprintf("PT_BRANCH_SLUG=%s", r.config.BranchSlug),
		fmt.Sprintf("PT_SERVICE=%s", r.config.ServiceName),
	)

	// Add cross-service port and URL vars.
	for svcName, svcPort := range r.config.AllServicePorts {
		upper := strings.ToUpper(svcName)
		env = append(env, fmt.Sprintf("PT_%s_PORT=%d", upper, svcPort))
	}
	scheme := r.config.ProxyScheme
	if scheme == "" {
		scheme = "http"
	}
	for svcName, proxyPort := range r.config.AllServiceProxyPorts {
		upper := strings.ToUpper(svcName)
		env = append(env, fmt.Sprintf("PT_%s_URL=%s://%s.localhost:%d", upper, scheme, r.config.BranchSlug, proxyPort))
	}

	return env
}
