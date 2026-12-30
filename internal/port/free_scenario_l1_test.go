package port

import (
	"net"
	"syscall"
	"testing"

	"github.com/fairy-pitta/portree/internal/config"
)

// listenOn listens on a port that the system chooses and returns it. The test is
// skipped where the system has no such address.
func listenOn(t *testing.T, network, host string) int {
	t.Helper()
	listener, err := net.Listen(network, net.JoinHostPort(host, "0"))
	if err != nil {
		t.Skipf("cannot listen on %s: %v", host, err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("address %v is not one of TCP", listener.Addr())
	}
	return addr.Port
}

var listenAddresses = []struct{ name, network, host string }{
	{"127.0.0.1", "tcp4", "127.0.0.1"},
	{"0.0.0.0", "tcp4", "0.0.0.0"},
	{"::1", "tcp6", "::1"},
	{":: for IPv6 alone", "tcp6", "::"},
	{":: for both", "tcp", ""},
}

func TestIsFreeNoticesListenerOnEachAddress(t *testing.T) {
	for _, tc := range listenAddresses {
		t.Run(tc.name, func(t *testing.T) {
			if port := listenOn(t, tc.network, tc.host); IsFree(port) {
				t.Errorf("IsFree(%d) = true while a process listens on %s", port, tc.name)
			}
		})
	}
}

func TestIsFreeAfterListenerHasClosed(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("address %v is not one of TCP", listener.Addr())
	}
	// A connection that has just ended stays on the port for a while.
	client, err := net.Dial("tcp4", addr.String())
	if err != nil {
		t.Fatal(err)
	}
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	_ = server.Close()
	_ = client.Close()
	_ = listener.Close()
	if !IsFree(addr.Port) {
		t.Errorf("IsFree(%d) = false after the listener has closed", addr.Port)
	}
}

func TestIsFreeWithoutIPv6(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("address %v is not one of TCP", listener.Addr())
	}
	_ = listener.Close()

	// A family that no system knows stands for a system that does not know IPv6.
	saved := probes
	t.Cleanup(func() { probes = saved })
	probes = append(probes[:2:2], saved[2], saved[3])
	for i := range probes[2:] {
		probes[2+i].family = 250
	}
	if err := bind(250, &syscall.SockaddrInet6{Port: addr.Port}); err == nil {
		t.Fatal("the system knows address family 250")
	}
	if !IsFree(addr.Port) {
		t.Errorf("IsFree(%d) = false for a free port on a system without IPv6", addr.Port)
	}
}

func TestAllocateSkipsPortInUseOnEachAddress(t *testing.T) {
	for _, tc := range listenAddresses {
		t.Run(tc.name, func(t *testing.T) {
			taken := listenOn(t, tc.network, tc.host)
			svc := config.ServiceConfig{PortRange: config.PortRange{Min: taken, Max: taken}}
			if got, err := Allocate("main", "web", svc, 0, map[int]bool{}); err == nil {
				t.Errorf("Allocate() = %d, want an error, because the only port is in use", got)
			}
		})
	}
}
