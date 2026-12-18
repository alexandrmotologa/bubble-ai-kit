package store

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/alexandrmotologa/bubble-ai-kit/internal/metering"
	"github.com/alexandrmotologa/bubble-ai-kit/internal/repair"
)

var ErrNotFound = errors.New("record not found")

// ExecutionLog records one proxied AI call for audit and UI inspection.
type ExecutionLog struct {
	ID             string   `json:"id"`
	AppID          string   `json:"appId"`
	UserID         string   `json:"userId"`
	Plan           string   `json:"plan"`
	SchemaSlug     string   `json:"schemaSlug"`
	Provider       string   `json:"provider"`
	Model          string   `json:"model"`
	Status         string   `json:"status"`
	PIIMaskedCount int      `json:"piiMaskedCount"`
	RepairsApplied []string `json:"repairsApplied"`
	LatencyMs      int      `json:"latencyMs"`
	InputTokens    int      `json:"inputTokens"`
	OutputTokens   int      `json:"outputTokens"`
	ErrorCode      string   `json:"errorCode,omitempty"`
	CreatedAt      string   `json:"createdAt"`
}

// Store abstracts persistence across Supabase PostgREST and local in-memory fallback.
type Store interface {
	BackendName() string
	ListSchemas(ctx context.Context, sessionKey string) ([]repair.SchemaSpec, error)
	GetSchema(ctx context.Context, sessionKey, slug string) (repair.SchemaSpec, error)
	UpsertSchema(ctx context.Context, sessionKey string, s repair.SchemaSpec) (repair.SchemaSpec, error)
	PublishSchema(ctx context.Context, sessionKey, slug string) (repair.SchemaSpec, error)
	ConsumeQuota(ctx context.Context, sessionKey, appID, userID string, plan metering.Plan, tokens int) (metering.UsageSnapshot, bool, error)
	ListUsage(ctx context.Context, sessionKey string) ([]metering.UsageSnapshot, error)
	AppendLog(ctx context.Context, sessionKey string, entry ExecutionLog) error
	ListLogs(ctx context.Context, sessionKey string, limit int) ([]ExecutionLog, error)
	CheckRateLimit(ctx context.Context, scopeKey string, maxPerMinute int) (bool, error)
}

// NewStoreFromEnv initializes SupabaseStore when credentials exist, otherwise MemoryStore.
func NewStoreFromEnv() Store {
	supaURL := strings.TrimRight(strings.TrimSpace(os.Getenv("SUPABASE_URL")), "/")
	supaKey := strings.TrimSpace(os.Getenv("SUPABASE_SERVICE_ROLE_KEY"))
	if supaKey == "" {
		supaKey = strings.TrimSpace(os.Getenv("SUPABASE_PUBLISHABLE_KEY"))
	}
	dbSecret := strings.TrimSpace(os.Getenv("BUBBLEKIT_DB_SECRET"))

	if supaURL != "" && supaKey != "" && dbSecret != "" {
		return NewSupabaseStore(supaURL, supaKey, dbSecret)
	}
	return NewMemoryStore()
}

// DefaultSeedSchemas returns realistic Bubble.io schemas used to bootstrap fresh sessions.
func DefaultSeedSchemas() []repair.SchemaSpec {
	return []repair.SchemaSpec{
		{
			Slug:         "lead-qualification",
			Name:         "LeadQualification",
			Description:  "Qualifies inbound SaaS contact form submissions into Bubble CRM fields with PII masking.",
			Version:      1,
			Status:       "PUBLISHED",
			SystemPrompt: "Extract structured lead qualification fields from inbound prospect messages.",
			Fields: []repair.FieldSpec{
				{Name: "contact_name", BubbleType: "text", Required: true, PIIMask: false, Description: "Full name of the prospect"},
				{Name: "work_email", BubbleType: "text", Required: true, PIIMask: true, Description: "Prospect work email"},
				{Name: "phone_e164", BubbleType: "text", Required: false, PIIMask: true, Description: "Contact phone number"},
				{Name: "estimated_seats", BubbleType: "number", Required: true, PIIMask: false, Description: "Requested license seat count"},
				{Name: "qualified", BubbleType: "yes/no", Required: true, PIIMask: false, Description: "Meets B2B qualification threshold"},
				{Name: "fit_tier", BubbleType: "enum", EnumValues: []string{"starter", "growth", "enterprise"}, Required: true, PIIMask: false, Description: "Recommended commercial tier"},
				{Name: "pain_points", BubbleType: "list of texts", Required: false, PIIMask: false, Description: "List of stated workflow pain points"},
			},
		},
		{
			Slug:         "invoice-extract",
			Name:         "InvoiceExtract",
			Description:  "Parses vendor invoice text into typed Bubble Data fields with IBAN redaction.",
			Version:      1,
			Status:       "PUBLISHED",
			SystemPrompt: "Extract invoice header totals, currency, vendor IBAN, and line items.",
			Fields: []repair.FieldSpec{
				{Name: "vendor_name", BubbleType: "text", Required: true, PIIMask: false, Description: "Legal supplier name"},
				{Name: "invoice_number", BubbleType: "text", Required: true, PIIMask: false, Description: "Supplier invoice identifier"},
				{Name: "total_amount", BubbleType: "number", Required: true, PIIMask: false, Description: "Gross payable amount"},
				{Name: "vendor_iban", BubbleType: "text", Required: false, PIIMask: true, Description: "Settlement IBAN"},
				{Name: "vat_included", BubbleType: "yes/no", Required: true, PIIMask: false, Description: "Whether VAT is included in total"},
				{Name: "line_items", BubbleType: "list of texts", Required: false, PIIMask: false, Description: "Normalized invoice line summaries"},
			},
		},
		{
			Slug:         "support-triage",
			Name:         "SupportTriage",
			Description:  "Routes incoming Bubble app support tickets by urgency, category, and SLA action.",
			Version:      1,
			Status:       "DRAFT",
			SystemPrompt: "Classify customer support tickets into Bubble workflow routing attributes.",
			Fields: []repair.FieldSpec{
				{Name: "summary", BubbleType: "text", Required: true, PIIMask: false, Description: "One-line ticket summary"},
				{Name: "customer_email", BubbleType: "text", Required: false, PIIMask: true, Description: "Reporter email address"},
				{Name: "priority_score", BubbleType: "number", Required: true, PIIMask: false, Description: "Numeric priority from 1 to 100"},
				{Name: "needs_escalation", BubbleType: "yes/no", Required: true, PIIMask: false, Description: "Requires tier-2 engineering escalation"},
				{Name: "category", BubbleType: "enum", EnumValues: []string{"billing", "bug", "integration", "access"}, Required: true, PIIMask: false, Description: "Ticket routing category"},
				{Name: "tags", BubbleType: "list of texts", Required: false, PIIMask: false, Description: "Classification labels"},
			},
		},
	}
}
