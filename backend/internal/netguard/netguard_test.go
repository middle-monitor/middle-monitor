package netguard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// These are the ranges a hosted worker can reach on its own host and network:
// letting a check through to any of them exposes services that have no auth.
func TestIsBlockedCoversInternalRanges(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.1.2.3", "172.18.0.5", "192.168.1.131", "169.254.169.254",
		"100.64.0.1", "0.0.0.0", "0.1.2.3", "224.0.0.1", "::1", "fd00::1", "fe80::1",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1",
	}
	for _, s := range blocked {
		if !IsBlocked(netip.MustParseAddr(s)) {
			t.Errorf("%s must be blocked", s)
		}
	}
	for _, s := range []string{"1.1.1.1", "93.184.216.34", "2606:4700:4700::1111"} {
		if IsBlocked(netip.MustParseAddr(s)) {
			t.Errorf("%s is a public address, a check against it must pass", s)
		}
	}
}

// Self-hosted users monitor their own LAN: the guard must do nothing unless asked.
func TestControlIsOffByDefault(t *testing.T) {
	t.Setenv("BLOCK_PRIVATE_TARGETS", "")
	if err := Control("tcp", "127.0.0.1:80", nil); err != nil {
		t.Fatalf("guard active without the flag: %v", err)
	}
	t.Setenv("BLOCK_PRIVATE_TARGETS", "true")
	if err := Control("tcp", "127.0.0.1:80", nil); !errors.Is(err, ErrPrivateTarget) {
		t.Fatalf("loopback dial allowed with the flag on: %v", err)
	}
}

// A name is only safe once resolved: "localhost" must be refused like 127.0.0.1.
func TestResolveTargetRefusesNamesResolvingInternally(t *testing.T) {
	t.Setenv("BLOCK_PRIVATE_TARGETS", "true")
	if _, err := ResolveTarget(context.Background(), "localhost"); !errors.Is(err, ErrPrivateTarget) {
		t.Fatalf("localhost accepted: %v", err)
	}
	if _, err := ResolveTarget(context.Background(), "169.254.169.254"); !errors.Is(err, ErrPrivateTarget) {
		t.Fatalf("metadata address accepted: %v", err)
	}
	t.Setenv("BLOCK_PRIVATE_TARGETS", "")
	if got, err := ResolveTarget(context.Background(), "localhost"); err != nil || got != "localhost" {
		t.Fatalf("flag off must leave the target untouched, got %q %v", got, err)
	}
}

// A public endpoint answering with a redirect to an internal one is the classic
// bypass of a check that only validates the configured URL.
func TestHTTPClientBlocksRedirectToInternalTarget(t *testing.T) {
	t.Setenv("BLOCK_PRIVATE_TARGETS", "true")
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("internal secret"))
	}))
	defer internal.Close()
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL, http.StatusFound)
	}))
	defer public.Close()

	internalPort := internal.Listener.Addr().(*net.TCPAddr).Port
	original := blockedAddrPort
	blockedAddrPort = func(ap netip.AddrPort) bool { return int(ap.Port()) == internalPort }
	defer func() { blockedAddrPort = original }()

	resp, err := HTTPClient(2 * time.Second).Get(public.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("redirect to the internal server was followed")
	}
	if !errors.Is(err, ErrPrivateTarget) || strings.Contains(err.Error(), "internal secret") {
		t.Fatalf("unexpected error: %v", err)
	}
}
