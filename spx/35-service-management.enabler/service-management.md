# Service Management

PROVIDES per-worktree service lifecycle control (start, stop, state persistence, and environment injection)
SO THAT url-routing and controls
CAN route to running services and present accurate service health

## Assertions

### Scenarios

- Given a configured project, when `StartServices` is called for a worktree, then each service process starts with `$PORT` set to its registry-assigned port ([test](tests/lifecycle_scenario_l1_test.go))
- Given a service with a per-worktree command override, when started in that worktree, then the override command is used instead of the default ([test](tests/lifecycle_scenario_l1_test.go))
- Given a service with global and worktree-specific env vars, when started, then the merged env exposes both, with worktree values overriding global values for the same key ([test](tests/lifecycle_scenario_l1_test.go))
- Given running services whose records hold their start times, when `StopServices` is called, then all service processes stop and state records are cleared ([test](tests/lifecycle_scenario_l1_test.go))
- Given a system that returns the start time of a process, when a service starts, then its record holds that start time ([test](tests/identity_scenario_l1_test.go))
- Given a system that does not return the start time of a process, when a service starts, then its record holds none ([test](../../internal/process/service_identity_test.go))
- Given a service record with a start time and a system that returns the one of the process with its PID, when both are compared, then the process is the service if they agree and another process if they differ, whatever port it listens on ([test](tests/identity_scenario_l1_test.go))
- Given a service record with a start time and a system that does not return the one of the process with its PID, when both are compared, then the service is unverified ([test](../../internal/process/service_identity_test.go))
- Given a service record without a start time whose PID leads a process group, and a process of that group that listens on the recorded port, when the record is compared, then the process is the service ([test](tests/identity_scenario_l1_test.go))
- Given a service record without a start time whose PID is in use, and no process of its group that listens on the recorded port, when the record is compared, then the service is unverified ([test](tests/identity_scenario_l1_test.go))
- Given a service record with a start time that differs from the one of the process with its PID, when `StopServices` is called, then that process is not signaled, and the record is cleared ([test](tests/identity_scenario_l1_test.go))
- Given a service record without a start time and a process of its group that listens on the recorded port, when `StopServices` is called, then the process group is signaled and the record is cleared ([test](tests/identity_scenario_l1_test.go))
- Given an unverified service, when `StopServices` is called, then its process is not signaled, its record is kept, and the result is an error ([test](tests/identity_scenario_l1_test.go))
- Given an unverified service, when `StartServices` is called, then no second process starts, the record is kept, and the result is an error ([test](tests/identity_scenario_l1_test.go))
- Given a service that one portree process started and another one restarted, with a start time in its record, when the first calls `StopServices`, then the restarted service stops ([test](tests/identity_scenario_l1_test.go))

### Compliance

- ALWAYS: service processes receive `$PORT`, `$PT_BRANCH`, and `$PT_{SERVICE_NAME}_URL` for each configured service — required for cross-service URL construction ([test](tests/lifecycle_compliance_l1_test.go))
- ALWAYS: shutdown sends SIGTERM before SIGKILL, allowing services to flush state before forced termination ([test](tests/lifecycle_compliance_l2_test.go))
