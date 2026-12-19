package chatbi

import (
	"context"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The Go handler, session store and Dart HTTP client are real. The model
// and database are deterministic so CI can check the transport offline.
func TestMobileFirstQuestionHTTPS(t *testing.T) {
	dart := os.Getenv("AGENTSQL_TEST_DART")
	if dart == "" {
		t.Skip("run with AGENTSQL_TEST_DART set to the Dart executable")
	}
	svc, _, gateway, _, _ := serviceFixture(t)
	h, err := NewHandler(svc, "v7.20.10")
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewTLSServer(h)
	defer s.Close()
	cert := s.Certificate()
	if err := cert.VerifyHostname("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	trust := filepath.Join(t.TempDir(), "test-ca.pem")
	if err := os.WriteFile(trust, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, dart, filepath.Join("..", "..", "mobile", "tool", "transport_smoke.dart"), s.URL, trust)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mobile transport: %v: %s", err, out)
	}
	if gateway.queries != 2 {
		t.Fatalf("controlled queries = %d, want 2", gateway.queries)
	}
}
