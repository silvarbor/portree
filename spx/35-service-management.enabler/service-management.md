# Service Management

PROVIDES per-worktree service lifecycle control (start, stop, state persistence, and environment injection)
SO THAT url-routing and controls
CAN route to running services and present accurate service health

## Assertions

### Scenarios

- Given a configured project, when `StartServices` is called for a worktree, then each service process starts with `$PORT` set to its registry-assigned port ([test](tests/lifecycle_scenario_l1_test.go))
- Given a service with a per-worktree command override, when started in that worktree, then the override command is used instead of the default ([test](tests/lifecycle_scenario_l1_test.go))
- Given a service with global and worktree-specific env vars, when started, then the merged env exposes both, with worktree values overriding global values for the same key ([test](tests/lifecycle_scenario_l1_test.go))
- Given running services, when `StopServices` is called, then all service processes stop and state records are cleared ([test](tests/lifecycle_scenario_l1_test.go))
- Given a service starts, when its record is written, then the record holds the start time of the process ([test](tests/identity_scenario_l1_test.go))
- Given a service record with a start time, when it is compared with the process that has its PID, then the start time alone decides whether that process is the service ([test](tests/identity_scenario_l1_test.go))
- Given a service record without a start time, when it is compared with the process that has its PID, then that process is the service if it leads a process group in which a process listens on the recorded port, and is unverified otherwise ([test](tests/identity_scenario_l1_test.go))
- Given a service record whose PID belongs to another process, when `StopServices` is called, then that process is not signaled, and the record is cleared ([test](tests/identity_scenario_l1_test.go))
- Given an unverified service, when `StopServices` is called, then its process is not signaled, its record is kept, and the result is an error ([test](tests/identity_scenario_l1_test.go))
- Given an unverified service, when `StartServices` is called, then no second process starts, the record is kept, and the result is an error ([test](tests/identity_scenario_l1_test.go))
- Given a service that one portree process started and another one restarted, when the first calls `StopServices`, then the restarted service stops ([test](tests/identity_scenario_l1_test.go))

### Compliance

- ALWAYS: service processes receive `$PORT`, `$PT_BRANCH`, and `$PT_{SERVICE_NAME}_URL` for each configured service — required for cross-service URL construction ([test](tests/lifecycle_compliance_l1_test.go))
- ALWAYS: shutdown sends SIGTERM before SIGKILL, allowing services to flush state before forced termination ([test](tests/lifecycle_compliance_l2_test.go))
