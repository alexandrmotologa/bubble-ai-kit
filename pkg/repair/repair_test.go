package repair

import (
	"slices"
	"testing"
)

func leadSchema() SchemaSpec {
	return SchemaSpec{
		Slug: "lead-qualification",
		Name: "LeadQualification",
		Fields: []FieldSpec{
			{Name: "contact_name", BubbleType: "text", Required: true},
			{Name: "estimated_seats", BubbleType: "number", Required: true},
			{Name: "qualified", BubbleType: "yes/no", Required: true},
			{Name: "fit_tier", BubbleType: "enum", Required: true, EnumValues: []string{"starter", "growth", "enterprise"}},
			{Name: "pain_points", BubbleType: "list of texts", Required: false},
		},
	}
}

func TestRepairMalformedLLMOutput(t *testing.T) {
	raw := "Sure! Here is your qualification JSON:\n```json\n{\n  'contact_name': “Elena Rostova”,\n  'estimated_seats': \"1,250.00\",\n  'qualified': 'yes',\n  'fit_tier': 'ENTERPRISE',\n  'pain_points': 'rate limits, manual triage',\n  'extra_hallucinated_key': None,\n}\n```\nLet me know if you need anything else."

	res := RepairAndValidate(raw, leadSchema())
	if !res.OK {
		t.Fatalf("expected repair success, got errorCode=%s msg=%s", res.ErrorCode, res.ErrorMessage)
	}
	if res.Data["contact_name"] != "Elena Rostova" {
		t.Fatalf("unexpected contact_name: %v", res.Data["contact_name"])
	}
	if res.Data["estimated_seats"] != float64(1250) {
		t.Fatalf("expected 1250, got %v", res.Data["estimated_seats"])
	}
	if res.Data["qualified"] != true {
		t.Fatalf("expected true, got %v", res.Data["qualified"])
	}
	if res.Data["fit_tier"] != "enterprise" {
		t.Fatalf("expected enterprise, got %v", res.Data["fit_tier"])
	}
	pts, ok := res.Data["pain_points"].([]string)
	if !ok || len(pts) != 2 || pts[0] != "rate limits" || pts[1] != "manual triage" {
		t.Fatalf("unexpected pain_points: %#v", res.Data["pain_points"])
	}
	if _, hasExtra := res.Data["extra_hallucinated_key"]; hasExtra {
		t.Fatalf("expected undeclared key to be pruned")
	}
	for _, expectedRepair := range []string{
		"stripped_markdown_fences",
		"normalized_smart_quotes",
		"converted_single_quoted_tokens",
		"removed_trailing_commas",
		"coerced_string_to_number:estimated_seats",
		"coerced_string_to_boolean:qualified",
		"normalized_enum_casing:fit_tier",
		"coerced_scalar_to_list:pain_points",
		"pruned_undeclared_keys",
	} {
		if !slices.Contains(res.RepairsApplied, expectedRepair) {
			t.Fatalf("expected repair tag %q in %v", expectedRepair, res.RepairsApplied)
		}
	}
}

func TestRepairMissingRequiredFieldDoesNotFabricate(t *testing.T) {
	raw := `{"estimated_seats": 12, "qualified": true, "fit_tier": "growth"}`
	res := RepairAndValidate(raw, leadSchema())
	if res.OK {
		t.Fatalf("expected failure when required field contact_name is missing")
	}
	if res.ErrorCode != "SCHEMA_REQUIRED_FIELD_MISSING" || res.ErrorField != "contact_name" {
		t.Fatalf("unexpected error: code=%s field=%s", res.ErrorCode, res.ErrorField)
	}
}

func TestValidateSchemaLimits(t *testing.T) {
	s := leadSchema()
	if err := ValidateSchema(&s); err != nil {
		t.Fatalf("valid schema failed: %v", err)
	}
	s.Fields = make([]FieldSpec, MaxSchemaFields+1)
	if err := ValidateSchema(&s); err == nil {
		t.Fatalf("expected error for >25 schema fields")
	}
}

func TestRepairEuropeanNumbersCommentsAndEarlierBraces(t *testing.T) {
	raw := `Note: {draft preview}
// Extracted below
{"contact_name": "Nordik GmbH", /* seats */ "estimated_seats": "2.480,50", "qualified": true, "fit_tier": "pro" /* fallback */}`
	s := SchemaSpec{
		Slug: "euro-test",
		Name: "EuroTest",
		Fields: []FieldSpec{
			{Name: "contact_name", BubbleType: "text", Required: true},
			{Name: "estimated_seats", BubbleType: "number", Required: true},
			{Name: "qualified", BubbleType: "yes/no", Required: true},
			{Name: "fit_tier", BubbleType: "enum", Required: true, EnumValues: []string{"starter", "pro"}},
		},
	}

	res := RepairAndValidate(raw, s)
	if !res.OK {
		t.Fatalf("expected repair success, got %s: %s", res.ErrorCode, res.ErrorMessage)
	}
	if res.Data["estimated_seats"] != float64(2480.5) {
		t.Fatalf("expected European number 2480.5, got %v", res.Data["estimated_seats"])
	}
	if !slices.Contains(res.RepairsApplied, "stripped_json_comments") {
		t.Fatalf("expected stripped_json_comments tag in %v", res.RepairsApplied)
	}
}
