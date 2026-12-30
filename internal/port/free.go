package port

import (
	"errors"
	"syscall"
)

// probes are the addresses on which a development server usually listens. macOS lets a
// socket bind one of them while another process listens on the same port at a different
// one, so each address needs a probe of its own.
var probes = []struct {
	family  int
	address func(port int) syscall.Sockaddr
}{
	{syscall.AF_INET, func(p int) syscall.Sockaddr { return &syscall.SockaddrInet4{Port: p, Addr: [4]byte{127, 0, 0, 1}} }},
	{syscall.AF_INET, func(p int) syscall.Sockaddr { return &syscall.SockaddrInet4{Port: p} }},
	{syscall.AF_INET6, func(p int) syscall.Sockaddr { return &syscall.SockaddrInet6{Port: p, Addr: [16]byte{15: 1}} }},
	{syscall.AF_INET6, func(p int) syscall.Sockaddr { return &syscall.SockaddrInet6{Port: p} }},
}

// IsFree reports whether no process listens on the TCP port at 127.0.0.1, 0.0.0.0, ::1
// or ::. The answer can be outdated when a service binds the port. The lock on the
// state file keeps other portree commands from taking it in between, and a service that
// cannot bind its port says so in its log.
func IsFree(port int) bool {
	for _, probe := range probes {
		err := bind(probe.family, probe.address(port))
		// A system without IPv6 refuses those addresses, which says nothing about the
		// port. On IPv4 every error counts, such as that of a privileged port.
		if errors.Is(err, syscall.EADDRINUSE) || (err != nil && probe.family == syscall.AF_INET) {
			return false
		}
	}
	return true
}

// bind binds a socket to the address and closes it again. It does not listen, so no
// firewall asks the user about it.
func bind(family int, address syscall.Sockaddr) error {
	syscall.ForkLock.RLock()
	fd, err := syscall.Socket(family, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return err
	}
	defer func() { _ = syscall.Close(fd) }()
	// Connections that have just ended do not hold the port.
	if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		return err
	}
	if family == syscall.AF_INET6 {
		if err := syscall.SetsockoptInt(fd, syscall.IPPROTO_IPV6, syscall.IPV6_V6ONLY, 1); err != nil {
			return err
		}
	}
	return syscall.Bind(fd, address)
}
