package controls_test

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fairy-pitta/portree/internal/proxy"
	"github.com/fairy-pitta/portree/internal/status"
)

func TestProbeAcceptsOnlyAnswersOfService(t *testing.T) {
	for _, tc := range []struct {
		name   string
		code   int
		marked bool
		want   bool
	}{
		{"service answers 200", http.StatusOK, true, true},
		{"service answers 302", http.StatusFound, true, true},
		{"service answers 401", http.StatusUnauthorized, true, true},
		{"service answers 404", http.StatusNotFound, true, true},
		{"service answers 500", http.StatusInternalServerError, true, false},
		{"proxy does not know the service", http.StatusNotFound, false, false},
		{"proxy does not reach the service", http.StatusBadGateway, false, false},
		{"proxy of an older version, or another program", http.StatusOK, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.marked {
					w.Header().Set(proxy.ForwardedHeader, "1")
				}
				w.WriteHeader(tc.code)
			}))
			defer server.Close()
			if got := status.ProbeProxyURLs([]string{server.URL}, 5*time.Second); got[0] != tc.want {
				t.Errorf("reachable = %v, want %v", got[0], tc.want)
			}
		})
	}
}

func TestProbeDoesNotFollowRedirect(t *testing.T) {
	var asked atomic.Bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Store(true) }))
	defer elsewhere.Close()
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(proxy.ForwardedHeader, "1")
		http.Redirect(w, r, elsewhere.URL, http.StatusFound)
	}))
	defer service.Close()

	if got := status.ProbeProxyURLs([]string{service.URL}, 5*time.Second); !got[0] {
		t.Error("a service that redirects is not reachable")
	}
	if asked.Load() {
		t.Error("the probe followed the redirect to another host")
	}
}
