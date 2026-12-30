# Known Issues — controls

## A stale proxy record can name another process of the same user

The proxy record in `.portree/state.json` holds a PID, a status and the HTTPS flag. Nothing in it tells the proxy from another process that received the same PID later, for example after a restart of the computer.

- `portree proxy stop` sends SIGTERM to that process.
- When that process ignores SIGTERM, as an interactive shell does, the command times out on every call and keeps the record. The way out is to end the process or to edit `state.json`.
- `portree up --ensure-proxy` takes that process for the running proxy and starts none, and `portree reset --proxy-port` preserves it.

A process of another user is not affected: `portree proxy stop` clears that record. For the same reason it also clears the record of a proxy that was started with `sudo`, and leaves that proxy running.

**Fix sketch:** record the start time of the process with its PID, and treat a record whose start time differs as stale.

## `portree down --release-proxy` kills the proxy after 5 seconds

`StopDaemon` in `internal/proxy/lifecycle.go` sends SIGKILL when the proxy has not ended 5 seconds after SIGTERM, and returns without waiting for that to take effect. The key `p` of the dashboard does the same. No spec asks for the SIGKILL. A proxy with open requests needs those 5 seconds for its own shutdown, so it can be killed before it finishes.

**Fix sketch:** use `StopAndWait` with `StopTimeout` in `StopDaemon`.

## Two behaviors of `portree proxy stop` have no test

- The exit code of the command when the time limit passes. The existing test calls `StopAndWait` directly.
- The guard in `cmd/proxy.go` that keeps the record of a newer proxy.

## The stale-record test sits outside this Node

`cmd/proxy_test.go` replaces the unexported `signalProxy`, so it must be in package `cmd`. Its name therefore carries no evidence type or level.

## `proxy_reachable` is true for a service that never ran

`probeHTTP` in `internal/status/probe.go` counts every status below 500 as reachable. The proxy answers 404 for a name without an assigned port, so `portree status --json` reports `proxy_reachable: true` for a stopped service with port 0.

**Fix sketch:** report true only when the proxy reaches a running service. A 404 from the service itself still counts as reachable.
