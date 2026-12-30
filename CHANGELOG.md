# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- `portree completion` command for bash, zsh, fish, and powershell
- `--json` flag on `portree ls` and `portree version` for machine-readable output
- `--verbose` / `--quiet` global flags with leveled logging (`internal/logging` package)
- `portree doctor` command for environment diagnostics
- Homebrew tap distribution (`brew install fairy-pitta/tap/portree`)
- Pre-commit hook (`.githooks/pre-commit`) running vet, lint, and short tests
- `make setup-hooks` target to configure git hooks
- Branch slug collision detection with warnings on `portree up`
- Comprehensive tests for Runner lifecycle, Manager integration, and ProxyServer
- CHANGELOG.md

### Fixed

- `portree down` and the dashboard no longer take whatever process has the recorded PID for the service. After a restart of the computer it can be another one. The record of a service now holds the start time of its process, and `up`, `down`, `status`, `ls`, `doctor` and the dashboard compare it. `up` and `down` clear the record of another process, and that process gets no signal. A record of an older version holds no start time. Its process counts as the service when it leads a process group and the output of `lsof` shows a process of that group listening on the recorded port. When nothing shows whether the process is the service, the service is `unverified`: `up`, `down` and the dashboard leave the process and its record alone, and `down --service <name>` says what to do
- The dashboard no longer signals another process that received the PID of a service that the dashboard started and that has ended
- `up` and `down` exit non-zero when a service could not be started or stopped
- `down` counts only the services it stopped
- `down` and the dashboard also end a child that outlives its service. A child that still runs after the timeout gets SIGKILL. The timeout is 3 seconds, and 10 seconds for a service that the same dashboard started
- A port counts as in use when a process listens on it at `127.0.0.1`, `0.0.0.0`, `::1` or `::`. Before, macOS hid every listener that was not on `127.0.0.1` itself
- `portree reset` signals only a process that the output of `lsof` itself shows listening on the port. Before, it took every number in the output for such a process. When the output shows no listener, or `lsof` prints nothing although the port is in use, `reset` signals nothing, keeps the record and exits non-zero
- The dashboard shows long messages whole
- Messages no longer write over the dashboard. They go to `.portree/logs/dashboard.log`
- Process lifecycle race: `done` channel now initialized before `cmd.Start()`
- Double `cmd.Wait()` crash replaced with single-goroutine done channel
- File descriptor leak in proxy server (listeners now tracked and closed)
- `sync.Mutex` upgraded to `sync.RWMutex` in Manager for concurrent reads
- `WithLock` errors in resolver, manager, and TUI no longer silently swallowed
- Windows browser open (`cmd /c start` instead of `rundll32`)
- `os.Getwd()` error handling in TUI start/stop all actions
- Service status check before opening browser in TUI
- All `errcheck` lint violations resolved across 8 files
- golangci-lint CI configuration for Go 1.25 compatibility (action v9, lint v2.8)
- TOCTOU race condition in port allocator documented

### Changed

- Renamed project from `gws` to `portree`
- Go test matrix reduced to Go 1.25 only (matches go.mod requirement)

## [0.1.0] - Initial Release

### Added

- Core process manager: start, stop, restart services per worktree
- Automatic port allocation via FNV32 hash with configurable ranges
- Reverse proxy with subdomain-based routing (`<slug>.localhost:<port>`)
- Interactive TUI dashboard (`portree dash`) with Bubble Tea
- TOML configuration (`.portree.toml`) with validation
- Per-worktree and per-branch service overrides
- Cross-service environment variables (`PT_<SVC>_PORT`, `PT_<SVC>_URL`)
- Service log files in `.portree/logs/`
- File-based state persistence with file locking
- Commands: `init`, `up`, `down`, `ls`, `dash`, `proxy start/stop`, `open`, `version`
- Cross-platform support: Linux, macOS, Windows (amd64, arm64)
- GoReleaser-based release pipeline with GitHub Actions CI
