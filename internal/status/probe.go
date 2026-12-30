package status

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/fairy-pitta/portree/internal/proxy"
)

// DefaultProbeTimeout is the per-probe deadline used by Probe when the caller
// passes a zero or negative timeout.
const DefaultProbeTimeout = 500 * time.Millisecond

// Probe issues parallel reachability checks against every ServiceStatus.
// Direct URLs are checked via TCP dial to 127.0.0.1:port; proxy URLs are
// checked via HTTP HEAD with a short timeout. The proxy block's Healthy
// field is populated from a TCP probe to the first proxy port.
//
// A direct probe returns true iff a TCP connection succeeds, regardless of
// any HTTP response. A proxy probe returns true iff the service behind the proxy
// answers with a status code below 500. An answer of the proxy itself, such as the
// 404 for a service that never ran or the 502 for one that has ended, leaves the
// service marked unreachable via the proxy.
//
// Probe mutates the supplied slice in place. A timeout of zero or less is
// replaced with DefaultProbeTimeout.
func Probe(statuses []WorktreeStatus, timeout time.Duration) {
	if timeout <= 0 {
		timeout = DefaultProbeTimeout
	}

	httpClient := proxyClient(timeout)

	var wg sync.WaitGroup
	for i := range statuses {
		ws := &statuses[i]
		// Per-worktree probe of proxy health (only once across services).
		if ws.Proxy.Running && len(ws.Proxy.Ports) > 0 {
			i := i
			port := ws.Proxy.Ports[0]
			wg.Add(1)
			go func() {
				defer wg.Done()
				statuses[i].Proxy.Healthy = probeTCP(port, timeout)
			}()
		}
		for j := range ws.Services {
			svc := &ws.Services[j]
			if svc.DirectURL != "" {
				i, j := i, j
				port := svc.Port
				wg.Add(1)
				go func() {
					defer wg.Done()
					statuses[i].Services[j].DirectReachable = probeTCP(port, timeout)
				}()
			}
			if svc.ProxyURL != "" {
				i, j := i, j
				url := svc.ProxyURL
				wg.Add(1)
				go func() {
					defer wg.Done()
					statuses[i].Services[j].ProxyReachable = probeProxy(httpClient, url)
				}()
			}
		}
	}
	wg.Wait()
}

// probeTCP attempts a TCP connect to 127.0.0.1:port. Returns true iff the
// connection succeeded within timeout.
func probeTCP(port int, timeout time.Duration) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// ProbeProxyURLs reports for each proxy URL whether a service answers through the
// proxy. An empty URL is not reachable. The requests run in parallel, each within the
// timeout.
func ProbeProxyURLs(urls []string, timeout time.Duration) []bool {
	client := proxyClient(timeout)
	reachable := make([]bool, len(urls))
	var wg sync.WaitGroup
	for i, url := range urls {
		if url == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			reachable[i] = probeProxy(client, url)
		}()
	}
	wg.Wait()
	return reachable
}

func proxyClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			// Probes target dev servers on `*.localhost` addresses with
			// auto-generated self-signed certs (per ADR-003). The probe is
			// loopback-only and never reaches the network — InsecureSkipVerify
			// is intentional. //nolint:gosec // G402: dev-server probe over loopback
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
		// A redirect is the answer of the service. Its target can be any host.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// probeProxy issues a HEAD request and returns true iff the answer comes from the
// service behind the proxy and its status is below 500. The proxy marks what it
// forwards. Its own answers, such as the 404 for an unknown slug, bear no mark.
func probeProxy(client *http.Client, url string) bool {
	req, err := http.NewRequest(http.MethodHead, url, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.Header.Get(proxy.ForwardedHeader) != "" && resp.StatusCode < 500
}

// formatURL is shared between status.go and probe.go for URL composition.
// Pulled into probe.go to avoid an import cycle when tests import status.
func formatURL(scheme, host string, port int) string {
	return fmt.Sprintf("%s://%s:%d", scheme, host, port)
}
