# Known Issues — service-management

## Grandchild orphans escape `Kill(-pgid, ...)` termination

`internal/process/runner.go` starts each service with `Setpgid: true`, putting the `sh -c "..."` wrapper in a new process group with `pgid == wrapper PID`. `Stop()` sends `Kill(-pgid, SIGTERM)`, which is supposed to signal every process in the group.

In practice, complex command chains can produce descendants that re-set their own process group and escape the kill. The pattern observed during xiperinc integration: `sh -c "pnpm run dev:service"` → `pnpm` → `next dev` → Node.js workers. pnpm and/or Node's child-process management spawns descendants outside the wrapper's pgid, so when `Stop()` kills the wrapper group, `next-server` keeps running, holds its allocated port, and breaks subsequent `portree up` invocations with `EADDRINUSE`.

**Workaround in place:**

- `portree reset` (v0.5.0) hunts processes by *port* via `lsof` and kills them, sidestepping the pgid problem entirely. This is the user-facing escape hatch.
- `portree reset --proxy-port` (v0.5.0) extends that to the proxy port, skipping the legitimate proxy PID recorded in state.

**Proper fix would require:**

1. Tracking descendants explicitly (e.g., walking `/proc/<pid>/task/.../children` on Linux, `pgrep -P` on macOS) before `Stop()` and signalling them individually.
2. Or: invoking the user's command directly via `exec.Command(parsedCmd[0], parsedCmd[1:]...)` instead of `sh -c "<string>"`, so the runner has direct PID handles to all spawned children. Loses shell quoting/expansion features.
3. Or: wrapping `cmd.Cancel` or platform-specific `prctl(PR_SET_PDEATHSIG)` so the kernel sends SIGKILL when the parent dies.

Tradeoffs and platform compatibility need analysis. Defer until `portree reset --proxy-port` proves insufficient in real workflows.

## Detached worktrees are identified by commit

`parsePorcelain` in `internal/git/worktree.go` names a detached worktree by the first eight digits of its commit. Service state, ports and proxy addresses are keyed by that name. Two failures follow, both reproduced on `7da25e9`:

- **Shared name:** two worktrees detached at the same commit share one state entry. `portree ls` shows both as running with one PID and port when only one was started.
- **Changing name:** a commit in a detached worktree changes its name. `portree down` then looks under the new name, and the service started under the old name keeps running and holds its port.

**Fix sketch:** derive the name of a detached worktree from its path. This changes proxy addresses for detached worktrees and breaks tools that look up state entries by commit, so it needs a changelog entry.

## `portree down --prune` loses track of running services

`pruneOrphanedState` in `cmd/down.go` deletes state entries whose name matches no worktree, without checking whether the recorded process is alive. The service keeps running and portree no longer knows its PID. Reproduced on `7da25e9` by committing in a detached worktree with a running service. By reading, removing a worktree with a running service takes the same path.

**Workaround:** run `portree down` before committing in a detached worktree or removing a worktree.

**Fix sketch:** stop the live process before deleting its entry, or keep the entry and warn. Update the prune assertions in `spx/49-controls.enabler/controls.md` to match.

## `portree down` ignores a service that is no longer configured

`StopServices` in `internal/process/manager.go` goes through the services of the current configuration. When a service was taken out of `.portree.toml` or renamed while it ran, `portree down` neither stops it nor clears its record.

**Workaround:** run `portree down` before the change of the configuration.

**Fix sketch:** go through the recorded services of the worktree as well.

## Children of a service that ended by itself keep running

A service is found through the PID of its first process. When that process ends by itself and a child of its group runs on, the record counts as one without a process: `portree down` clears it, sends no signal and exits 0. The child can keep the port, and the next `portree up` then says that the port is in use.

**Workaround:** `portree reset` ends a child that listens on the port.

**Fix sketch:** record the start time of the group members, or look for the members of the group before the record is cleared. The ID of the group alone proves nothing after the leader has ended.
