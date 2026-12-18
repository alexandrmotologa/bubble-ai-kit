package security

import (
	"context"
	"net"
	"testing"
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
