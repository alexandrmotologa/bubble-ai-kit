package ai

import (
	"context"
	"testing"

	"github.com/alexandrmotologa/bubble-ai-kit/pkg/metering"
	"github.com/alexandrmotologa/bubble-ai-kit/pkg/repair"
)

func TestDeterministicExtractionAndFaultRepair(t *testing.T) {
	schema := repair.SchemaSpec{
		Slug: "lead-qualification",
		Name: "LeadQualification",
		Fields: []repair.FieldSpec{
			{Name: "contact_name", BubbleType: "text", Required: true},
			{Name: "work_email", BubbleType: "text", Required: true, PIIMask: true},
			{Name: "estimated_seats", BubbleType: "number", Required: true},
			{Name: "qualified", BubbleType: "yes/no", Required: true},
			{Name: "fit_tier", BubbleType: "enum", Required: true, EnumValues: []string{"starter", "growth", "enterprise"}},
			{Name: "pain_points", BubbleType: "list of texts", Required: false},
		},
	}

	out := RunWithFailover(context.Background(), ExecuteInput{
		MaskedPrompt: "Elena Rostova (__PII_EMAIL_1__) needs 45 seats on the enterprise plan because of manual invoice triage, slow approvals.",
		Schema:       schema,
		Plan:         metering.PlanPro,
		ProviderHint: "deterministic",
		FaultMode:    "type_mismatch",
	})

	repaired := repair.RepairAndValidate(out.RawOutput, schema)
	if !repaired.OK {
		t.Fatalf("expected repaired result after type_mismatch fault, got %s: %s", repaired.ErrorCode, repaired.ErrorMessage)
	}
	if repaired.Data["work_email"] != "__PII_EMAIL_1__" {
		t.Fatalf("expected PII token preserved before vault restore, got %v", repaired.Data["work_email"])
	}
	if repaired.Data["estimated_seats"] != float64(45) {
		t.Fatalf("expected 45 seats, got %v", repaired.Data["estimated_seats"])
	}
	if repaired.Data["fit_tier"] != "enterprise" {
		t.Fatalf("expected enterprise tier, got %v", repaired.Data["fit_tier"])
	}
	pts, ok := repaired.Data["pain_points"].([]string)
	if !ok || len(pts) != 2 || pts[0] != "manual invoice triage" || pts[1] != "slow approvals" {
		t.Fatalf("expected clean pain_points without PII fragments, got %#v", repaired.Data["pain_points"])
	}
}

func TestInvoiceExtractionAccuracy(t *testing.T) {
	schema := repair.SchemaSpec{
		Slug: "invoice-extract",
		Name: "InvoiceExtract",
		Fields: []repair.FieldSpec{
			{Name: "vendor_name", BubbleType: "text", Required: true},
			{Name: "invoice_number", BubbleType: "text", Required: true},
			{Name: "total_amount", BubbleType: "number", Required: true},
			{Name: "vendor_iban", BubbleType: "text", Required: false, PIIMask: true},
			{Name: "vat_included", BubbleType: "yes/no", Required: true},
			{Name: "line_items", BubbleType: "list of texts", Required: false},
		},
	}
	out := RunWithFailover(context.Background(), ExecuteInput{
		MaskedPrompt: "Invoice INV-2026-8841 from Nordik Cloud GmbH. Total payable EUR 2,480.00 including VAT. Settlement IBAN __PII_IBAN_1__. Items: Annual API proxy cluster, Dedicated PII audit retention.",
		Schema:       schema,
		Plan:         metering.PlanPro,
		ProviderHint: "deterministic",
		FaultMode:    "type_mismatch",
	})
	rep := repair.RepairAndValidate(out.RawOutput, schema)
	if !rep.OK {
		t.Fatalf("expected invoice repair ok, got %s: %s", rep.ErrorCode, rep.ErrorMessage)
	}
	if rep.Data["vendor_name"] != "Nordik Cloud GmbH" {
		t.Fatalf("expected Nordik Cloud GmbH, got %v", rep.Data["vendor_name"])
	}
	if rep.Data["invoice_number"] != "INV-2026-8841" {
		t.Fatalf("expected INV-2026-8841, got %v", rep.Data["invoice_number"])
	}
	if rep.Data["total_amount"] != float64(2480) {
		t.Fatalf("expected 2480, got %v", rep.Data["total_amount"])
	}
}
