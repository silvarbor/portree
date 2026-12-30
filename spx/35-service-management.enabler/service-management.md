# Service Management

PROVIDES per-worktree service lifecycle control (start, stop, state persistence, and environment injection)
SO THAT url-routing and controls
CAN route to running services and present accurate service health

## Service records

The record of a started service holds the PID of its process. It also holds the start time of that process, unless the system did not return it or an older version of portree wrote the record. When a process has the recorded PID, the record and that process are one of these:

- **Running service**: the process counts as the service. This holds in two cases:
  - The record holds a start time, and the system returns the same one for the process.
  - The record holds no start time, the process leads a process group, and the output of `lsof` itself shows a process of that group that listens on the recorded port.
- **Record of another process**: the record holds a start time, and the system returns a different one for the process.
- **Unverified service**: every other case, because nothing shows whether the process is the service.

A start time in the record decides alone, whatever port the process listens on. When `lsof` is missing or its output shows no such listener, a service whose record holds no start time is unverified.

## Assertions

### Scenarios

- Given a configured project, when `StartServices` is called for a worktree, then each service process starts with `$PORT` set to its registry-assigned port ([test](tests/lifecycle_scenario_l1_test.go))
- Given a service with a per-worktree command override, when started in that worktree, then the override command is used instead of the default ([test](tests/lifecycle_scenario_l1_test.go))
- Given a service with global and worktree-specific env vars, when started, then the merged env exposes both, with worktree values overriding global values for the same key ([test](tests/lifecycle_scenario_l1_test.go))
- Given running services, when `StopServices` is called, then all service processes stop and state records are cleared ([test](tests/lifecycle_scenario_l1_test.go), [test](tests/identity_scenario_l1_test.go))
- Given a system that returns the start time of a process, when a service starts and its process still runs when the record is written, then the record holds that start time ([test](tests/identity_scenario_l1_test.go))
- Given a system that does not return the start time of a process, when a service starts, then its record holds none ([test](../../internal/process/service_identity_scenario_l1_test.go))
- Given the record of another process, when `StopServices` is called, then that process is not signaled, and the record is cleared ([test](tests/identity_scenario_l1_test.go))
- Given an unverified service that another portree process started, when `StopServices` is called, then its process is not signaled, its record is kept, and the result is an error ([test](tests/identity_scenario_l1_test.go))
- Given an unverified service, when `StartServices` is called, then no second process starts, the record is kept, and the result is an error ([test](tests/identity_scenario_l1_test.go))
- Given a running service that one portree process started and another one restarted, when the first calls `StopServices`, then the restarted service stops ([test](tests/identity_scenario_l1_test.go))
- Given a service that this portree process started and that has ended, and the record of another process with its PID, when `StopServices` is called, then that process is not signaled, the record is cleared, and the service is not reported as stopped ([test](../../internal/process/service_identity_scenario_l1_test.go))

### Compliance

- ALWAYS: a service record is read as [Service records](#service-records) defines ([test](tests/identity_scenario_l1_test.go), [test](../../internal/process/lsof_scenario_l1_test.go), [test](../../internal/process/service_identity_scenario_l1_test.go), [test](../49-controls.enabler/tests/servicerecord_scenario_l2_test.go))
- ALWAYS: service processes receive `$PORT`, `$PT_BRANCH`, and `$PT_{SERVICE_NAME}_URL` for each configured service — required for cross-service URL construction ([test](tests/lifecycle_compliance_l1_test.go))
- ALWAYS: shutdown sends SIGTERM before SIGKILL, allowing services to flush state before forced termination ([test](tests/lifecycle_compliance_l2_test.go))
- ALWAYS: a stopped service leaves no process of its group running. A child that outlives the service and still runs after the timeout gets SIGKILL ([test](tests/lifecycle_compliance_l2_test.go), [test](../../internal/process/stop_scenario_l1_test.go))
- NEVER: a signal goes to a group in which no process runs, or to group 1 or 0, which `kill` takes for every process and for the caller ([test](../../internal/process/stop_scenario_l1_test.go))
