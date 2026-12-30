# Known Issues — url-routing

## Stopping can take longer than the 5 seconds in the spec

The spec says that all listeners stop within the 5-second shutdown timeout. `stopLocked` in `internal/proxy/server.go` shuts the listeners down one after another, and each waits up to 5 seconds for its open requests. A proxy with N listeners that all hold open requests needs about N times 5 seconds.

`StopTimeout` in `internal/proxy/lifecycle.go` allows for this, but it counts the services in the configuration at the time of the stop. When services were removed after the proxy started, the limit of `portree proxy stop` is too short.

**Fix sketch:** shut all listeners down at the same time under one 5-second timeout. The limit then no longer depends on the number of services.
