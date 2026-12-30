# Known Issues — controls

## The spec of this Node covers too much

`controls.md` holds more than 40 scenarios. Those on starting, stopping and identifying the proxy form a subject of their own, which could be a separate Node.

**Fix sketch:** split them off when the Product Tree moves to its new form.

## A stale service record can keep the proxy running

`ReleaseIfUnused` in `internal/proxy/lifecycle.go` decides by the PID alone whether a recorded service still runs. After a restart another process can have that PID. `portree down --release-proxy` and the key `p` of the dashboard then keep the proxy, although no service uses it, and name the service of the stale record as its user.

**Fix sketch:** record the start time of each service with its PID and compare it, as the proxy record does.
