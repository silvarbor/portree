# Known Issues — controls

## No command says why a running service is unreachable through the proxy

`portree status`, `portree ls` and the dashboard show a service as unreachable through the proxy without a reason. Two reasons concern the proxy and not the service, and no command names them:

- The proxy is of an older version, which does not set the header `X-Portree-Forwarded`. The URL works all the same.
- Another program listens on the proxy port.

Other reasons look the same, such as a service that accepts connections and gives no HTTP answer, one that answers with a status of 500 or above, or one that needs more than 500 ms for its answer.

The proxy block of `status` does not tell them apart. `running` means that the recorded process lives, and `healthy` that the first proxy port accepts connections. `portree up --ensure-proxy` leaves a running proxy alone, whatever its version is.

**Workaround for an older proxy:** restart it with `portree proxy stop` and `portree up --ensure-proxy`. Add `--https` to the second command when the proxy served HTTPS, because it starts with HTTP otherwise.

**Fix sketch:** store the version of the proxy in its record and name an older one in the output. This does not show another program on the port.
