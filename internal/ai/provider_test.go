package ai

import (
	"context"
	"testing"

	"github.com/alexandrmotologa/bubble-ai-kit/internal/metering"
	"github.com/alexandrmotologa/bubble-ai-kit/internal/repair"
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
}
