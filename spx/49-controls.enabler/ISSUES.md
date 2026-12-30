# Known Issues — controls

## No command says why a running service is unreachable through the proxy

`portree status`, `portree ls` and the dashboard show a service as unreachable through the proxy when the answer to its proxy URL lacks the header `X-Portree-Forwarded`. For a service that runs and answers directly this has two causes:

- The proxy is of an older version, which does not set the header. The URL works all the same.
- Another program listens on the proxy port.

`status` shows the proxy as running and healthy in the first case. Nothing in the output names either cause, and `portree up --ensure-proxy` leaves the running proxy alone.

**Workaround:** restart the proxy with `portree proxy stop` and `portree up --ensure-proxy`.

**Fix sketch:** store the version of the proxy in its record and compare it, which tells the two causes apart.
