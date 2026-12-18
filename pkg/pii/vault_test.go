package pii

import (
	"strings"
	"testing"
)

func TestVaultMaskAndRestore(t *testing.T) {
	v := NewVault()
	input := "Contact Elena at elena.rostova@acme.io or +40 721 555 123. Settlement IBAN DE89 3704 0044 0532 0130 00 and repeat elena.rostova@acme.io."

	masked := v.Mask(input)
	if masked.Count != 3 {
		t.Fatalf("expected 3 unique PII findings, got %d (%+v)", masked.Count, masked.Findings)
	}
	if strings.Contains(masked.MaskedText, "elena.rostova@acme.io") ||
		strings.Contains(masked.MaskedText, "DE89") ||
		strings.Contains(masked.MaskedText, "721 555 123") {
		t.Fatalf("raw PII leaked into masked text: %s", masked.MaskedText)
	}
	if strings.Count(masked.MaskedText, "__PII_EMAIL_1__") != 2 {
		t.Fatalf("expected repeated email to reuse __PII_EMAIL_1__, got: %s", masked.MaskedText)
	}

	payload := map[string]any{
		"work_email":  "__PII_EMAIL_1__",
		"phone_e164":  "__PII_PHONE_1__",
		"vendor_iban": "__PII_IBAN_1__",
		"notes":       []string{"Primary: __PII_EMAIL_1__"},
	}
	restored, count := v.RestoreMap(payload)
	if count != 4 {
		t.Fatalf("expected 4 token restorations, got %d", count)
	}
	if restored["work_email"] != "elena.rostova@acme.io" {
		t.Fatalf("email not restored: %v", restored["work_email"])
	}
	if restored["vendor_iban"] != "DE89 3704 0044 0532 0130 00" {
		t.Fatalf("iban not restored: %v", restored["vendor_iban"])
	}
}

func TestVaultIgnoresNonIBANReferenceIDs(t *testing.T) {
	v := NewVault()
	input := "Invoice reference INV20260000123456 for order 1234567890123."
	res := v.Mask(input)
	if res.Count != 0 {
		t.Fatalf("expected 0 PII findings for invalid IBAN/Luhn strings, got %+v", res.Findings)
	}
}

func TestVaultPhoneInsideParentheses(t *testing.T) {
	v := NewVault()
	input := "Elena Rostova (elena@acme.io, +40 721 555 123) requested 45 seats."
	res := v.Mask(input)
	if res.Count != 2 {
		t.Fatalf("expected 2 findings, got %d (%+v)", res.Count, res.Findings)
	}
	if v.TokenToValue["__PII_PHONE_1__"] != "+40 721 555 123" {
		t.Fatalf("expected clean phone without trailing paren, got %q", v.TokenToValue["__PII_PHONE_1__"])
	}
}
