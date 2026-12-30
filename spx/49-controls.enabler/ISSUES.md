# Known Issues — controls

## A stale proxy record can end another process of the same user

The proxy record in `.portree/state.json` holds a PID, a status and the HTTPS flag. Nothing in it tells the proxy from another process that received the same PID later, for example after a restart of the computer. When the record is stale and its PID belongs to another process of the same user, the commands act on that process:

- `portree down --release-proxy`, when no service runs in any worktree, and the key `p` of the dashboard send it SIGTERM. When it still runs after 5 seconds, they send SIGKILL. This ends an unrelated process, even one that ignores SIGTERM, such as an interactive shell. They then clear the record.
- `portree proxy stop` sends it SIGTERM. When the process ignores that, the command times out on every call and keeps the record.
- `portree up --ensure-proxy` takes it for the running proxy and starts none.
- `portree status` and the dashboard report the proxy as running.
- `portree reset --proxy-port` takes it for the running proxy. When it listens on the proxy port, the command leaves it there, so the port stays taken.

**Workaround:** set `proxy` in `state.json` to `{"pid": 0, "status": "stopped"}`. That ends no process.

A process of another user is safe, because the signal is refused. `portree proxy stop` clears such a record. For the same reason it also clears the record of a proxy that was started with `sudo`, and leaves that proxy running.

**Fix sketch:** record the start time of the process with its PID, and treat a record whose start time differs as stale in every command that reads it.

## `portree down --release-proxy` kills the proxy after 5 seconds

`StopDaemon` in `internal/proxy/lifecycle.go` sends SIGKILL when the proxy has not ended 5 seconds after SIGTERM, and returns without waiting for that to take effect. The key `p` of the dashboard does the same. No spec asks for the SIGKILL. A proxy with open requests can need those 5 seconds or more for its own shutdown, so it can be killed before it finishes.

**Fix sketch:** use `StopAndWait` in `StopDaemon`, with a time limit that fits the number of listeners.

## Two behaviors of `portree proxy stop` have no test

- The exit code of the command when the time limit passes. The existing test calls `StopAndWait` directly.
- The guard in `cmd/proxy.go` that keeps the record of a newer proxy.

## The stale-record test does not follow the naming rule

`cmd/proxy_test.go` replaces the unexported `signalProxy`, so it must be in package `cmd`, outside the `tests/` folder of this Node. Its name carries no evidence type or level.

**Fix sketch:** rename it to `cmd/proxy_scenario_l1_test.go` and update the link in `controls.md`.

## `proxy_reachable` is true for a service that never ran

`probeHTTP` in `internal/status/probe.go` counts every status below 500 as reachable. The proxy answers 404 for a name without an assigned port. While the proxy runs, `portree status --json` therefore reports `proxy_reachable: true` for a stopped service with port 0.

**Fix sketch:** report true only when the proxy reaches a running service. A 404 from the service itself still counts as reachable.
