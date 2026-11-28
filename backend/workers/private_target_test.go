package workers

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"middle-monitor/backend/models"
)

// On the hosted product a check owner must not reach the instance's own
// services (search, databases, admin UIs); the result must say why, without
// revealing the internal address.
func assertBlocked(t *testing.T, result models.ServiceResult) {
	t.Helper()
	if result.Status != "failure" || result.Message == nil {
		t.Fatalf("status %q, a private target must fail the check", result.Status)
	}
	if !strings.Contains(*result.Message, "private network") {
		t.Fatalf("message %q does not explain the block", *result.Message)
	}
	if strings.Contains(*result.Message, "127.0.0.1") || strings.Contains(*result.Message, "10.") {
		t.Fatalf("message %q leaks the internal address", *result.Message)
	}
}

func TestHTTPCheckRefusesPrivateTargetsOnlyWhenAsked(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("ok"))
	}))
	defer server.Close()

	t.Setenv("BLOCK_PRIVATE_TARGETS", "true")
	assertBlocked(t, executeHTTPService(models.Service{ID: 1, Host: server.URL}))
	// A name resolving to loopback is the same target.
	byName := "http://localhost:" + strings.TrimPrefix(server.URL, "http://127.0.0.1:")
	assertBlocked(t, executeHTTPService(models.Service{ID: 1, Host: byName}))

	t.Setenv("BLOCK_PRIVATE_TARGETS", "")
	if r := executeHTTPService(models.Service{ID: 1, Host: server.URL}); r.Status != "success" {
		t.Fatalf("self-hosted LAN monitoring broken: status %q", r.Status)
	}
}

func TestTCPCheckRefusesPrivateTargetsOnlyWhenAsked(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	t.Setenv("BLOCK_PRIVATE_TARGETS", "true")
	assertBlocked(t, executeTCPService(models.Service{ID: 1, Host: ln.Addr().String()}))

	t.Setenv("BLOCK_PRIVATE_TARGETS", "")
	if r := executeTCPService(models.Service{ID: 1, Host: ln.Addr().String()}); r.Status != "success" {
		t.Fatalf("self-hosted LAN monitoring broken: status %q", r.Status)
	}
}

func TestPingCheckRefusesMetadataAddress(t *testing.T) {
	t.Setenv("BLOCK_PRIVATE_TARGETS", "true")
	assertBlocked(t, executePingService(models.Service{ID: 1, Host: "169.254.169.254"}))
}

func TestSQLCheckRefusesPrivateTargets(t *testing.T) {
	t.Setenv("BLOCK_PRIVATE_TARGETS", "true")
	for _, engine := range []string{"postgres", "mysql"} {
		creds := `{"engine":"` + engine + `","host":"10.0.0.1","port":"5432"}`
		assertBlocked(t, executeSQLService(nil, models.Service{ID: 1, Host: "10.0.0.1", Credentials: &creds}))
	}
}

func TestCertificateAndSNMPChecksRefusePrivateTargets(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()

	t.Setenv("BLOCK_PRIVATE_TARGETS", "true")
	assertBlocked(t, executeCertificateService(models.Service{ID: 1, Host: server.Listener.Addr().String()}))
	assertBlocked(t, executeSNMPService(models.Service{ID: 1, Host: "127.0.0.1"}))
}
