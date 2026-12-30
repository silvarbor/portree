# Known Issues — controls

## The spec of this Node covers too much

`controls.md` holds more than 40 scenarios. Those on starting, stopping and identifying the proxy form a subject of their own, which could be a separate Node.

**Fix sketch:** split them off when the Product Tree moves to its new form.

## `portree reset` forgets a service that does not listen on its port

`portree reset` ends the processes that listen on the port of each service and then marks the service as stopped, without comparing its record. A service that runs but does not listen on its port, such as a worker, keeps running, and portree no longer knows its PID.

**Fix sketch:** compare the record first, stop the service that it names, and clear the record afterwards.

## `portree reset` ends the whole process group of a listener

`terminatePID` in `cmd/reset.go` signals the process group of each process that listens on the port. The help text speaks of the process alone. When the listener belongs to a larger group, such as the job of a shell script, the other processes of that group end too.

**Fix sketch:** signal the listener alone unless its group is the one of the recorded service, or say so in the help text.

## `portree reset` cannot be limited to one service

`portree reset` acts on all services of the worktree. A user who follows the advice for one unverified service also ends the healthy services that listen on their ports, and the services that do not listen lose their records.

**Workaround:** end the process of the service with the `kill` command that `portree down` prints, when it is the service.

**Fix sketch:** add `--service`, as `up` and `down` have it, and name it in the advice.

## `portree doctor` misses listeners on the proxy port on macOS

`checkPortConflicts` in `cmd/doctor.go` binds the proxy port on all addresses. On macOS that succeeds while another process listens on `127.0.0.1`, so `doctor` calls the port available. On Linux the check fails while the proxy of portree itself runs, and `doctor` then exits non-zero.

**Fix sketch:** use the check that defines a free port, and leave out the port when the recorded proxy holds it.
