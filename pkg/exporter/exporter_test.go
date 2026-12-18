package exporter

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alexandrmotologa/bubble-ai-kit/pkg/repair"
)

func TestGenerateBubbleExports(t *testing.T) {
	schema := repair.SchemaSpec{
		Slug:    "lead-qualification",
		Name:    "LeadQualification",
		Version: 2,
		Fields: []repair.FieldSpec{
			{Name: "contact_name", BubbleType: "text", Required: true},
			{Name: "estimated_seats", BubbleType: "number", Required: true},
		},
	}

	rawJSON := GenerateAPIConnectorJSON(schema, "https://bubble-ai-kit.vercel.app")
	var parsed map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		t.Fatalf("expected valid API Connector JSON, got error: %v", err)
	}
	if !strings.Contains(rawJSON, "https://bubble-ai-kit.vercel.app/api/execute") {
		t.Fatalf("expected live endpoint URL inside API Connector export")
	}
	if !strings.Contains(rawJSON, `"maskedCount": 0`) {
		t.Fatalf("expected dynamic maskedCount 0 when no PIIMask fields exist, got: %s", rawJSON)
	}

	ssa := GenerateSSAJavaScript(schema, "https://bubble-ai-kit.vercel.app")
	if !strings.Contains(ssa, "async function(properties, context)") || !strings.Contains(ssa, `"lead-qualification"`) {
		t.Fatalf("unexpected SSA JS output: %s", ssa)
	}
}
