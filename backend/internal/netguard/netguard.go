// Package netguard keeps user-defined checks and alert channels away from the
// instance's own network when BLOCK_PRIVATE_TARGETS is set.
package netguard

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync"
	"syscall"
	"time"
)

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
}

// blockedAddrPort is a variable so tests can block one loopback port only.
var blockedAddrPort = func(ap netip.AddrPort) bool {
	return IsBlocked(ap.Addr())
}

// Enabled is read on every call, like BILLING_ENABLED, so tests and restarts pick it up.
func Enabled() bool {
	return os.Getenv("BLOCK_PRIVATE_TARGETS") == "true"
}

// IsBlocked reports whether addr belongs to a loopback, private, link-local,
// CGNAT, multicast or unspecified range, IPv4-mapped forms included.
func IsBlocked(addr netip.Addr) bool {
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsUnspecified() ||
		addr.IsLinkLocalUnicast() || addr.IsMulticast() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// Control runs after DNS resolution, so a name that resolves to an internal
// address is refused at connect time, rebinding included.
func Control(network, address string, c syscall.RawConn) error {
	if !Enabled() {
		return nil
	}
	return strictControl(network, address, c)
}

// strictControl refuses internal addresses whatever BLOCK_PRIVATE_TARGETS says.
func strictControl(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return ErrPrivateTarget
	}
	if blockedAddrPort(ap) {
		return ErrPrivateTarget
	}
	return nil
}

// Dialer returns a dialer guarded by Control.
func Dialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second, Control: Control}
}

var guardedTransport = sync.OnceValue(func() *http.Transport {
	return &http.Transport{
		DialContext:         Dialer(10 * time.Second).DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     90 * time.Second,
		MaxIdleConns:        100,
		ForceAttemptHTTP2:   true,
	}
})

var strictTransport = sync.OnceValue(func() *http.Transport {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: strictControl}
	return &http.Transport{
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     90 * time.Second,
		MaxIdleConns:        100,
		ForceAttemptHTTP2:   true,
	}
})

// StrictHTTPClient always refuses internal addresses: for public, anonymous tools,
// which must not reach a self-hosted instance's network even with the guard off.
func StrictHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: strictTransport()}
}

// HTTPClient returns a client whose connections, redirects included, go
// through Control. Disabled, it keeps the default transport.
func HTTPClient(timeout time.Duration) *http.Client {
	if !Enabled() {
		return &http.Client{Timeout: timeout}
	}
	return &http.Client{Timeout: timeout, Transport: guardedTransport()}
}

// ResolveTarget is for clients without a dial hook (ping, SNMP, SMTP): it
// resolves host and returns an address to use instead of the name, so the
// check cannot be rebound between validation and use. Disabled, it returns host.
func ResolveTarget(ctx context.Context, host string) (string, error) {
	if !Enabled() {
		return host, nil
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if IsBlocked(addr) {
			return "", ErrPrivateTarget
		}
		return host, nil
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addrs) == 0 {
		return "", ErrUnresolvedHost
	}
	chosen := addrs[0]
	for _, a := range addrs {
		if IsBlocked(a) {
			return "", ErrPrivateTarget
		}
		if a.Unmap().Is4() && !chosen.Unmap().Is4() {
			chosen = a
		}
	}
	return chosen.Unmap().String(), nil
}
