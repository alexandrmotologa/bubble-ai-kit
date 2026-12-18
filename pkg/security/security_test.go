package security

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAntiSSRFValidation(t *testing.T) {
	ctx := context.Background()
	publicLookup := func(_ context.Context, host string) ([]net.IPAddr, error) {
		if host == "app.bubble.io" {
			return []net.IPAddr{{IP: net.ParseIP("104.18.12.34")}}, nil
		}
		return []net.IPAddr{{IP: net.ParseIP("169.254.169.254")}}, nil
	}

	if err := ValidateCallbackURL(ctx, "https://app.bubble.io/api/1.1/wf/lead_hook", publicLookup); err != nil {
		t.Fatalf("expected valid Bubble webhook URL to pass, got: %v", err)
	}
	for _, blocked := range []string{
		"http://app.bubble.io/api/1.1/wf/lead_hook",
		"https://localhost/api/1.1/wf/lead_hook",
		"https://127.0.0.1/api/1.1/wf/lead_hook",
		"https://169.254.169.254/latest/meta-data",
		"https://evil-rebind.example.com/hook",
		"https://app.bubble.io:8443/hook",
	} {
		if err := ValidateCallbackURL(ctx, blocked, publicLookup); err == nil {
			t.Fatalf("expected SSRF URL %q to be rejected", blocked)
		}
	}
}

func TestSafeHTTPClientBlocksDialAndRedirects(t *testing.T) {
	localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer localSrv.Close()

	// Even if a DNS hostname resolves to loopback at dial time, SafeHTTPClient must block it.
	client := SafeHTTPClient(2*time.Second, func(_ context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	})
	if _, err := client.Get(localSrv.URL); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("expected dial-time SSRF block, got err=%v", err)
	}

	// Verify CheckRedirect blocks redirect to private/loopback target.
	req, _ := http.NewRequest(http.MethodPost, "https://127.0.0.1/metadata", nil)
	if err := client.CheckRedirect(req, []*http.Request{{}}); err == nil || !strings.Contains(err.Error(), "redirect blocked") {
		t.Fatalf("expected redirect SSRF block, got err=%v", err)
	}
}

func TestVerifyAPIKeyAndHMAC(t *testing.T) {
	if !VerifyAPIKey("secret-123", "secret-123") {
		t.Fatalf("expected matching API key to verify")
	}
	if VerifyAPIKey("secret-124", "secret-123") {
		t.Fatalf("expected mismatched API key to fail")
	}
	sig := SignHMAC("whsec_test", []byte(`{"ok":true}`))
	if len(sig) < 15 {
		t.Fatalf("expected valid sha256 signature, got %q", sig)
	}
}
