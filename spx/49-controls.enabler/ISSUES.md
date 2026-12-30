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
