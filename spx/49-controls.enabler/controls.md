# Controls

PROVIDES CLI commands (`up`, `down`, `ls`, `status`, `open`, `proxy`, `doctor`, `init`, `reset`, `dash`) and TUI dashboard
SO THAT developers
CAN manage portree services from the terminal and discover service endpoints programmatically

"Running service", "record of another process" and "unverified service" mean what [Service records](../35-service-management.enabler/service-management.md#service-records) defines. A port is "in use" or "free" as [Free ports](../28-service-registry.enabler/service-registry.md#free-ports) defines.

## Assertions

### Scenarios

- Given running services, when `portree ls --json` is run, then output is valid JSON where each entry contains `worktree`, `service`, `port`, `status`, `pid`, `url`, and `direct_url` fields ([test](tests/controls_scenario_l2_test.go))
- Given running services, when `portree ls` is run without `--json`, then output is a human-readable table with the same fields ([test](tests/controls_scenario_l2_test.go))
- Given a `.portree.toml` with a validation error, when `portree doctor` is run, then each configuration error is reported with the field name and reason ([test](tests/controls_scenario_l2_test.go))
- Given a valid `.portree.toml` and all services reachable, when `portree doctor` is run, then the command exits with status 0 ([test](tests/controls_compliance_l2_test.go))
- Given no `.portree.toml` in the repo, when any command requiring config is run, then the error message instructs the user to run `portree init` ([test](tests/controls_scenario_l2_test.go))
- Given multiple worktrees exist, when `portree up` runs (without `--all`) from any worktree, then only that worktree's services start; services in other worktrees are untouched ([test](tests/controls_multiworktree_l2_test.go))
- Given multiple worktrees exist, when `portree up --all` runs from any worktree, then services start for every non-bare worktree ([test](tests/controls_flags_l2_test.go))
- Given services are already running for a worktree, when `portree up` runs again from any worktree, then those services are not respawned, the original PIDs remain in state, and the existing processes are untouched ([test](tests/controls_multiworktree_l2_test.go))
- Given a configured service name, when `portree up --service <name>` runs, then only that service starts ([test](tests/controls_flags_l2_test.go))
- Given orphaned state entries for removed worktrees, when `portree down --prune` runs, then those entries are removed and the command exits 0 ([test](tests/controls_flags_l2_test.go))
- Given stale state entries (status running, recorded PID no longer alive), when `portree down --prune` runs, then those entries are marked stopped without disturbing any actually-running services ([test](tests/controls_multiworktree_l2_test.go))
- Given stale state entries detected by `portree doctor`, when the diagnostic output is rendered, then the stale-state row names `portree down --prune` as the command that clears the entries ([test](tests/controls_multiworktree_l2_test.go))
- Given running services across all worktrees and orphaned state entries, when `portree down --all --prune` runs from any worktree, then every worktree's services stop and orphaned entries are removed in a single invocation ([test](tests/controls_multiworktree_l2_test.go))
- Given the proxy is running and reachable, when `portree ls` is run, then each entry surfaces its proxy URL (`http://{slug}.localhost:{proxy_port}`) before the port column with a reachability indicator ([test](tests/controls_multiworktree_l2_test.go))
- Given a process holds a port allocated to one of the current worktree's services, when `portree reset` runs, then that process is terminated and the port is freed ([test](tests/controls_multiworktree_l2_test.go))
- Given a process holds the configured proxy port and no legitimate proxy is recorded in state, when `portree reset --proxy-port` runs, then that process is terminated and the port is freed ([test](tests/controls_multiworktree_l2_test.go))
- Given the proxy is running and recorded in state, when `portree reset --proxy-port` runs, then the legitimate proxy PID is preserved and only unrelated listeners are killed ([test](tests/controls_multiworktree_l2_test.go))
- Given a free service port for which `lsof` prints nothing, when `portree reset` runs, then no process is signaled, the record is cleared, and the command exits 0 ([test](tests/servicerecord_scenario_l2_test.go))
- Given a port for which `lsof` prints something that shows no listener, whether the port is free or in use, or prints nothing although the port is in use, when `portree reset` runs, with or without `--proxy-port`, then no process is signaled for that port, the service keeps its record, and the command says why and exits non-zero ([test](tests/servicerecord_scenario_l2_test.go))
- Given an unverified service next to a running one, when the user follows the advice of `portree down` to run `portree reset`, then the listener of the running service ends, the unverified service that does not listen runs on, both records are cleared, and the advice has said so ([test](tests/servicerecord_scenario_l2_test.go))
- Given the proxy is not running, when `portree up --ensure-proxy` runs, then the proxy starts in the background, registers in state, and accepts connections on its configured port ([test](tests/controls_multiworktree_l2_test.go))
- Given a linked worktree whose common git directory is a bare repository, when `portree up --ensure-proxy` runs from it, then the proxy starts in the background, registers in the shared state, and keeps serving after that worktree is removed ([test](tests/controls_multiworktree_l2_test.go))
- Given the proxy is already running, when `portree up --ensure-proxy` runs, then the existing proxy is left alone (same PID in state) ([test](tests/controls_multiworktree_l2_test.go))
- Given no unverified service in any worktree and no running service in another worktree, when `portree down --release-proxy` runs, then the proxy is stopped and its port is freed ([test](tests/controls_multiworktree_l2_test.go))
- Given at least one other worktree has running services, when `portree down --release-proxy` runs, then the proxy is left alone and its PID is unchanged ([test](tests/controls_multiworktree_l2_test.go))
- Given the proxy is running with a request in flight, when `portree proxy stop` runs, then the command returns only after the proxy process has ended ([test](tests/proxystop_scenario_l2_test.go))
- Given a proxy process that ignores SIGTERM, when stopping it exceeds the time limit, then the stop fails with an error that names the process, and the process is left running ([test](tests/proxystop_scenario_l1_test.go))
- Given the recorded proxy PID belongs to a process of another user, when `portree proxy stop` runs, then the command clears the record, warns that it was stale, and exits 0 ([test](../../cmd/proxy_test.go))
- Given a running service, when `portree down` runs, with or without `--all`, then the service stops and the command exits 0 ([test](tests/servicerecord_scenario_l2_test.go))
- Given the record of another process, when `portree down` runs, then that process is not signaled, and the command clears the record, warns that it was stale, and exits 0 ([test](tests/servicerecord_scenario_l2_test.go))
- Given an unverified service, when `portree down` runs, then its process is not signaled, its record is kept, and the command says why and what to do, and exits non-zero ([test](tests/servicerecord_scenario_l2_test.go))
- Given a service record without a start time whose process leads a process group, and no `lsof`, when `portree down` runs, then the command names `lsof` as what is missing ([test](tests/servicerecord_scenario_l2_test.go))
- Given a running service, when two `portree down` run at the same time, then both exit 0 and the service stops ([test](tests/servicerecord_scenario_l2_test.go))
- Given no service record, when `portree down` runs, then the command says that no service was running and exits 0 ([test](tests/servicerecord_scenario_l2_test.go))
- Given the record of another process and a free service port, when `portree up` runs, then the service starts and replaces the record ([test](tests/servicerecord_scenario_l2_test.go))
- Given the record of another process and a service port in use, when `portree up` runs, then no service starts, the record is cleared, and the command names the port and exits non-zero ([test](tests/servicerecord_scenario_l2_test.go))
- Given a stopped service whose process does not end by itself, a free service port, and a system that returns the start time of a process, when two `portree up` run at the same time, then both exit 0 and the service starts once ([test](tests/servicerecord_scenario_l2_test.go))
- Given an unverified service, when `portree up` runs, then no second process starts, its record is kept, and the command exits non-zero ([test](tests/servicerecord_scenario_l2_test.go))
- Given an unverified service, when `portree status` or `portree ls` runs, then its status is `unverified` ([test](tests/servicerecord_scenario_l2_test.go))
- Given the record of another process, when `portree status` or `portree ls` runs, then the service is stopped and no PID is shown ([test](tests/servicerecord_scenario_l2_test.go))
- Given the record of another process, when `portree doctor` runs, then it reports the record as stale ([test](tests/servicerecord_scenario_l2_test.go))
- Given an unverified service, when `portree doctor` runs, then it names the service as unverified and `portree down --service <name>` as the command that says what to do, also when it reports another record as stale ([test](tests/servicerecord_scenario_l2_test.go))
- Given the record of another process, when `portree down --prune` runs, then the record is cleared and the process is not signaled ([test](tests/servicerecord_scenario_l2_test.go))
- Given an unverified service of an existing worktree, when `portree down --prune` runs, then the record is kept and the command names the service ([test](tests/servicerecord_scenario_l2_test.go))
- Given the record of another process in another worktree, when `portree down --release-proxy` runs, then that service does not count as a user of the proxy ([test](tests/servicerecord_scenario_l2_test.go))
- Given an unverified service in another worktree, when `portree down --release-proxy` runs, then that service counts as a user of the proxy ([test](tests/servicerecord_scenario_l2_test.go))
- Given an unverified service that another portree process started, when the user starts, stops, restarts or opens it in the TUI, then its process is not signaled, no second process starts, and the dashboard says that it cannot tell whether the service runs ([test](../../internal/tui/servicekey_scenario_l1_test.go))
- Given the record of another process, when the user starts, stops or restarts the service in the TUI, then that process is not signaled ([test](../../internal/tui/servicekey_scenario_l1_test.go))
- Given the TUI runs, when portree logs a message, then the message goes to `.portree/logs/dashboard.log` ([test](../../internal/tui/servicekey_scenario_l1_test.go))
- Given a message that is wider than the terminal, when the TUI shows it, then it is wrapped between words and shown whole ([test](../../internal/tui/servicekey_scenario_l1_test.go))
- Given a `.portree.toml` exists in a linked worktree's checkout, when any portree command runs from that worktree, then the file is ignored and the main worktree's config is used ([test](tests/controls_multiworktree_l2_test.go))
- Given services running in the calling worktree, when `portree status` runs, then output reports the worktree's name and slug, plus each configured service with port, PID, status, direct URL, and proxy URL with independent reachability indicators ([test](tests/controls_status_l2_test.go))
- Given the proxy is running, when `portree status` runs, then a `Proxy` block reports running, PID, listening ports, and healthy; given the proxy is not running, the block reports `not running` ([test](tests/controls_status_l2_test.go))
- Given a service whose direct port is reachable but the proxy returns 5xx for that service's URL, when `portree status` runs, then the service's `direct_reachable` is `true` and its `proxy_reachable` is `false` ([test](tests/controls_status_l2_test.go))
- Given `portree status --json` runs, then output is valid JSON with top-level `worktree`, `slug`, `services` (array), and `proxy` (object); each service entry contains `name`, `port`, `status`, `pid`, `direct_url`, `direct_reachable`, `proxy_url`, `proxy_reachable`; the `proxy` object contains `running`, `pid`, `ports`, `https`, `healthy` ([test](tests/controls_status_l2_test.go))
- Given multiple worktrees exist, when `portree status --all` runs, then output covers every non-bare worktree using the per-worktree shape ([test](tests/controls_status_l2_test.go))
- Given the proxy is running, when the TUI dashboard renders its service table, then each row includes the proxy URL (`http://{slug}.localhost:{proxy_port}`) and a reachability indicator alongside port and status ([test](../../internal/tui/app_test.go))
- Given the proxy is stopped, when the user presses `p` in the TUI, then the proxy starts via the same helper used by `up --ensure-proxy`; given it is running, pressing `p` stops it via the same helper used by `down --release-proxy` ([test](../../internal/tui/app_test.go))
- Given a service is already running, when the user starts it from the TUI, then the action result surfaces "already running (PID N)" rather than "Started X" — mirroring `portree up`'s idempotency ([test](../../internal/tui/app_test.go))

### Compliance

- ALWAYS: every command exits with status 0 on success and non-zero on error — required for agent and script compatibility ([test](tests/controls_compliance_l2_test.go))
- ALWAYS: every command resolves the state directory as `filepath.Join(git.MainWorktreeRoot(cwd), ".portree")` so all worktrees read and write a single shared state file ([test](tests/controls_multiworktree_l2_test.go))
- ALWAYS: `portree down --all --prune` runs the stop loop for every non-bare worktree before pruning orphaned state — `--prune` does not short-circuit the stop loop ([test](tests/controls_multiworktree_l2_test.go))
