package process

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/fairy-pitta/portree/internal/config"
	"github.com/fairy-pitta/portree/internal/git"
	"github.com/fairy-pitta/portree/internal/logging"
	"github.com/fairy-pitta/portree/internal/port"
	"github.com/fairy-pitta/portree/internal/state"
)

// Manager coordinates starting and stopping services across worktrees.
type Manager struct {
	cfg      *config.Config
	store    *state.FileStore
	registry *port.Registry
	mu       sync.RWMutex
	runners  map[string]*Runner // key: "branch:service"
}

// NewManager creates a new process Manager.
func NewManager(cfg *config.Config, store *state.FileStore, registry *port.Registry) *Manager {
	return &Manager{
		cfg:      cfg,
		store:    store,
		registry: registry,
		runners:  map[string]*Runner{},
	}
}

func (m *Manager) setRunner(key string, r *Runner) {
	m.mu.Lock()
	m.runners[key] = r
	m.mu.Unlock()
}

func (m *Manager) getRunner(key string) (*Runner, bool) {
	m.mu.RLock()
	r, ok := m.runners[key]
	m.mu.RUnlock()
	return r, ok
}

func (m *Manager) deleteRunner(key string) {
	m.mu.Lock()
	delete(m.runners, key)
	m.mu.Unlock()
}

// ServiceResult describes the outcome of starting or stopping a service.
type ServiceResult struct {
	Branch         string
	Service        string
	Port           int
	PID            int
	Err            error
	AlreadyRunning bool
	// Stopped is true when StopServices ended the process of the service.
	Stopped bool
	// Stale is true when StopServices cleared a record of another process, whose
	// PID is in PID. That process got no signal.
	Stale bool
}

// StartServices starts services for the given worktree.
// If serviceFilter is non-empty, only that service is started.
func (m *Manager) StartServices(tree *git.Worktree, serviceFilter string) []ServiceResult {
	var results []ServiceResult

	services := m.targetServices(serviceFilter)

	// First allocate all ports so cross-service env vars are available.
	portMap := map[string]int{}
	for _, svcName := range services {
		p, err := m.registry.AssignPort(tree.Branch, svcName)
		if err != nil {
			results = append(results, ServiceResult{
				Branch: tree.Branch, Service: svcName, Err: err,
			})
			continue
		}
		portMap[svcName] = p
	}

	// Build proxy port map for cross-service URLs.
	proxyPorts := map[string]int{}
	for svcName, svc := range m.cfg.Services {
		proxyPorts[svcName] = svc.ProxyPort
	}

	// Determine proxy scheme from state.
	proxyScheme := "http"
	if err := m.store.WithLock(func() error {
		st, e := m.store.Load()
		if e != nil {
			return e
		}
		if st.Proxy.HTTPS {
			proxyScheme = "https"
		}
		return nil
	}); err != nil {
		logging.Warn("failed to load proxy state for scheme: %v", err)
	}

	for _, svcName := range services {
		p, ok := portMap[svcName]
		if !ok {
			continue // port allocation failed, already reported
		}

		result := ServiceResult{Branch: tree.Branch, Service: svcName, Port: p}
		// One lock covers the comparison, the start and the record, so of two
		// callers one starts the service and the other sees it running.
		if err := m.store.WithLock(func() error {
			st, err := m.store.Load()
			if err != nil {
				return fmt.Errorf("loading state: %w", err)
			}
			if ss := state.GetServiceState(st, tree.Branch, svcName); ss != nil {
				// A second `portree up` from another worktree must not respawn a
				// service that's already alive — doing so would overwrite state with
				// a new wrapper PID and leave the original process orphaned.
				switch identity, reason := identifyService(ss); identity {
				case ServiceRunning:
					result.PID = ss.PID
					result.AlreadyRunning = true
					return nil
				case ServiceUnverified:
					// The service may still run, so a second one must not start.
					return reason
				}
				if ss.Status == state.StatusRunning {
					state.SetServiceState(st, tree.Branch, svcName, state.StoppedServiceState(ss.Port))
					if err := m.store.Save(st); err != nil {
						return fmt.Errorf("clearing the stale record: %w", err)
					}
				}
			}

			runner, err := m.startRunner(tree, svcName, p, portMap, proxyPorts, proxyScheme)
			if err != nil {
				return err
			}
			pid := runner.PID()
			result.PID = pid
			m.setRunner(tree.Branch+":"+svcName, runner)

			record := state.RunningServiceState(p, pid)
			start, err := readStartTime(pid)
			if err != nil && !errors.Is(err, ErrNoProcess) {
				logging.Warn("the record of %s/%s holds no start time: %v", tree.Branch, svcName, err)
			}
			record.ProcessStart = start
			state.SetServiceState(st, tree.Branch, svcName, record)
			if err := m.store.Save(st); err != nil {
				logging.Warn("failed to save state after starting %s/%s: %v", tree.Branch, svcName, err)
			}
			return nil
		}); err != nil {
			result.Err = err
		}
		results = append(results, result)
	}

	return results
}

// startRunner starts the process of a service whose record names none.
func (m *Manager) startRunner(tree *git.Worktree, svcName string, p int, portMap, proxyPorts map[string]int, proxyScheme string) (*Runner, error) {
	// If the port is not available, it might be held by an orphan process.
	if !IsPortAvailable(p) {
		return nil, fmt.Errorf("port %d is already in use (orphan process?)", p)
	}

	svc := m.cfg.Services[svcName]
	dir := tree.Path
	if svc.Dir != "" {
		dir = filepath.Join(tree.Path, svc.Dir)
	}

	// Validate the resolved directory stays within the worktree root.
	cleanDir := filepath.Clean(dir)
	cleanRoot := filepath.Clean(tree.Path)
	if cleanDir != cleanRoot && !strings.HasPrefix(cleanDir, cleanRoot+string(filepath.Separator)) {
		return nil, fmt.Errorf("service directory %q resolves outside worktree root", svc.Dir)
	}

	runner := NewRunner(RunnerConfig{
		ServiceName:          svcName,
		Branch:               tree.Branch,
		BranchSlug:           tree.Slug(),
		Command:              m.cfg.CommandForBranch(svcName, tree.Branch),
		Dir:                  dir,
		Port:                 p,
		Env:                  m.cfg.EnvForBranch(svcName, tree.Branch),
		LogDir:               filepath.Join(m.store.Dir(), "logs"),
		AllServicePorts:      portMap,
		AllServiceProxyPorts: proxyPorts,
		ProxyScheme:          proxyScheme,
	})
	if _, err := runner.Start(); err != nil {
		return nil, err
	}
	return runner, nil
}

// StopServices stops services for the given worktree. It signals only a process
// that is known to be the service.
func (m *Manager) StopServices(tree *git.Worktree, serviceFilter string) []ServiceResult {
	var results []ServiceResult
	services := m.targetServices(serviceFilter)

	for _, svcName := range services {
		key := tree.Branch + ":" + svcName
		result := ServiceResult{Branch: tree.Branch, Service: svcName}

		// The runner knows whether the service that this process started still runs.
		var stopErr error
		if runner, ok := m.getRunner(key); ok {
			result.Stopped = runner.IsRunning()
			if stopErr = runner.Stop(); stopErr != nil {
				logging.Warn("stopping %s/%s: %v", tree.Branch, svcName, stopErr)
			}
			m.deleteRunner(key)
		}

		// The record can name a service that another process started since. One lock
		// covers the comparison, the signal and the update, so a second caller sees
		// either the running service or the cleared record.
		if err := m.store.WithLock(func() error {
			st, e := m.store.Load()
			if e != nil {
				return e
			}
			ss := state.GetServiceState(st, tree.Branch, svcName)
			if ss == nil {
				ss = state.StoppedServiceState(0)
			}
			switch identity, reason := identifyService(ss); identity {
			case ServiceNotRunning:
				if stopErr != nil {
					return stopErr // a child of the service still runs
				}
			case ServiceRunning:
				result.PID = ss.PID
				if err := StopPID(ss.PID); err != nil {
					return err
				}
				result.Stopped = true
			case ServiceStale:
				result.PID = ss.PID
				result.Stale = true
			case ServiceUnverified:
				result.PID = ss.PID
				return reason
			}
			state.SetServiceState(st, tree.Branch, svcName, state.StoppedServiceState(ss.Port))
			return m.store.Save(st)
		}); err != nil {
			result.Err = err
		}

		results = append(results, result)
	}

	return results
}

// targetServices returns sorted service names, optionally filtered.
func (m *Manager) targetServices(filter string) []string {
	if filter != "" {
		if _, ok := m.cfg.Services[filter]; ok {
			return []string{filter}
		}
		return nil
	}
	names := make([]string, 0, len(m.cfg.Services))
	for name := range m.cfg.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// StatusAll returns the full state for display.
func (m *Manager) StatusAll() (*state.State, error) {
	var st *state.State
	err := m.store.WithLock(func() error {
		var e error
		st, e = m.store.Load()
		return e
	})
	return st, err
}
