package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/alexandrmotologa/bubble-ai-kit/internal/metering"
	"github.com/alexandrmotologa/bubble-ai-kit/internal/repair"
)

// SupabaseStore persists Bubble schemas, tenant usage, logs, and rate limits in Supabase Postgres via PostgREST.
type SupabaseStore struct {
	baseURL  string
	apiKey   string
	dbSecret string
	client   *http.Client
}

// NewSupabaseStore configures a PostgREST client authenticated with x-bubblekit-server-secret.
func NewSupabaseStore(baseURL, apiKey, dbSecret string) *SupabaseStore {
	return &SupabaseStore{
		baseURL:  strings.TrimRight(baseURL, "/"),
		apiKey:   apiKey,
		dbSecret: dbSecret,
		client:   &http.Client{Timeout: 8 * time.Second},
	}
}

func (s *SupabaseStore) BackendName() string {
	return "supabase"
}

type supaSchemaRow struct {
	ID           string             `json:"id,omitempty"`
	SessionKey   string             `json:"session_key"`
	Slug         string             `json:"slug"`
	Name         string             `json:"name"`
	Description  string             `json:"description"`
	Version      int                `json:"version"`
	Status       string             `json:"status"`
	SystemPrompt string             `json:"system_prompt"`
	FieldsJSON   []repair.FieldSpec `json:"fields_json"`
	UpdatedAt    string             `json:"updated_at,omitempty"`
}

type supaUsageRow struct {
	SessionKey   string `json:"session_key"`
	AppID        string `json:"app_id"`
	UserID       string `json:"user_id"`
	Plan         string `json:"plan"`
	UsageDate    string `json:"usage_date"`
	RequestsUsed int    `json:"requests_used"`
	TokensUsed   int    `json:"tokens_used"`
}

type supaLogRow struct {
	ID             string   `json:"id,omitempty"`
	SessionKey     string   `json:"session_key"`
	AppID          string   `json:"app_id"`
	UserID         string   `json:"user_id"`
	Plan           string   `json:"plan"`
	SchemaSlug     string   `json:"schema_slug"`
	Provider       string   `json:"provider"`
	Model          string   `json:"model"`
	Status         string   `json:"status"`
	PIIMaskedCount int      `json:"pii_masked_count"`
	RepairsApplied []string `json:"repairs_applied"`
	LatencyMs      int      `json:"latency_ms"`
	InputTokens    int      `json:"input_tokens"`
	OutputTokens   int      `json:"output_tokens"`
	ErrorCode      string   `json:"error_code"`
	CreatedAt      string   `json:"created_at,omitempty"`
}

func (s *SupabaseStore) doJSON(ctx context.Context, method, path string, body any, prefer string, out any) error {
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("apikey", s.apiKey)
	req.Header.Set("Authorization", "Bearer "+s.apiKey)
	req.Header.Set("x-bubblekit-server-secret", s.dbSecret)
	req.Header.Set("Content-Type", "application/json")
	if prefer != "" {
		req.Header.Set("Prefer", prefer)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("supabase postgrest error (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (s *SupabaseStore) ListSchemas(ctx context.Context, sessionKey string) ([]repair.SchemaSpec, error) {
	q := fmt.Sprintf("/rest/v1/bubblekit_schemas?session_key=eq.%s&order=slug.asc", url.QueryEscape(sessionKey))
	var rows []supaSchemaRow
	if err := s.doJSON(ctx, http.MethodGet, q, nil, "", &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		// Bootstrap fresh session with realistic Bubble schemas.
		seeds := DefaultSeedSchemas()
		insertRows := make([]supaSchemaRow, 0, len(seeds))
		for _, item := range seeds {
			insertRows = append(insertRows, supaSchemaRow{
				SessionKey:   sessionKey,
				Slug:         item.Slug,
				Name:         item.Name,
				Description:  item.Description,
				Version:      item.Version,
				Status:       item.Status,
				SystemPrompt: item.SystemPrompt,
				FieldsJSON:   item.Fields,
			})
		}
		if err := s.doJSON(ctx, http.MethodPost, "/rest/v1/bubblekit_schemas?on_conflict=session_key,slug", insertRows, "resolution=merge-duplicates,return=representation", &rows); err != nil {
			return nil, err
		}
	}

	out := make([]repair.SchemaSpec, 0, len(rows))
	for _, r := range rows {
		out = append(out, toSchemaSpec(r))
	}
	return out, nil
}

func (s *SupabaseStore) GetSchema(ctx context.Context, sessionKey, slug string) (repair.SchemaSpec, error) {
	q := fmt.Sprintf("/rest/v1/bubblekit_schemas?session_key=eq.%s&slug=eq.%s&limit=1", url.QueryEscape(sessionKey), url.QueryEscape(slug))
	var rows []supaSchemaRow
	if err := s.doJSON(ctx, http.MethodGet, q, nil, "", &rows); err != nil {
		return repair.SchemaSpec{}, err
	}
	if len(rows) == 0 {
		// Try seeding session once if completely uninitialized.
		all, err := s.ListSchemas(ctx, sessionKey)
		if err != nil {
			return repair.SchemaSpec{}, err
		}
		for _, item := range all {
			if item.Slug == slug {
				return item, nil
			}
		}
		return repair.SchemaSpec{}, ErrNotFound
	}
	return toSchemaSpec(rows[0]), nil
}

func (s *SupabaseStore) UpsertSchema(ctx context.Context, sessionKey string, spec repair.SchemaSpec) (repair.SchemaSpec, error) {
	row := supaSchemaRow{
		SessionKey:   sessionKey,
		Slug:         spec.Slug,
		Name:         spec.Name,
		Description:  spec.Description,
		Version:      spec.Version,
		Status:       spec.Status,
		SystemPrompt: spec.SystemPrompt,
		FieldsJSON:   spec.Fields,
		UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	var rows []supaSchemaRow
	if err := s.doJSON(ctx, http.MethodPost, "/rest/v1/bubblekit_schemas?on_conflict=session_key,slug", []supaSchemaRow{row}, "resolution=merge-duplicates,return=representation", &rows); err != nil {
		return repair.SchemaSpec{}, err
	}
	if len(rows) == 0 {
		return spec, nil
	}
	return toSchemaSpec(rows[0]), nil
}

func (s *SupabaseStore) PublishSchema(ctx context.Context, sessionKey, slug string) (repair.SchemaSpec, error) {
	existing, err := s.GetSchema(ctx, sessionKey, slug)
	if err != nil {
		return repair.SchemaSpec{}, err
	}
	existing.Status = "PUBLISHED"
	existing.Version++
	return s.UpsertSchema(ctx, sessionKey, existing)
}

func (s *SupabaseStore) ConsumeQuota(ctx context.Context, sessionKey, appID, userID string, plan metering.Plan, tokens int) (metering.UsageSnapshot, bool, error) {
	today := time.Now().UTC().Format("2006-01-02")
	q := fmt.Sprintf("/rest/v1/bubblekit_tenant_usage?session_key=eq.%s&app_id=eq.%s&user_id=eq.%s&usage_date=eq.%s&limit=1",
		url.QueryEscape(sessionKey), url.QueryEscape(appID), url.QueryEscape(userID), url.QueryEscape(today))

	var rows []supaUsageRow
	if err := s.doJSON(ctx, http.MethodGet, q, nil, "", &rows); err != nil {
		return metering.UsageSnapshot{}, false, err
	}

	rec := &usageRecord{
		AppID:     appID,
		UserID:    userID,
		Plan:      plan,
		UsageDate: today,
	}
	if len(rows) > 0 {
		rec.RequestsUsed = rows[0].RequestsUsed
		rec.TokensUsed = rows[0].TokensUsed
	}

	spec := metering.SpecForPlan(plan)
	if rec.RequestsUsed >= spec.DailyRequests {
		return buildSnapshot(rec, spec), false, nil
	}

	rec.RequestsUsed++
	rec.TokensUsed += tokens

	upsert := supaUsageRow{
		SessionKey:   sessionKey,
		AppID:        appID,
		UserID:       userID,
		Plan:         string(plan),
		UsageDate:    today,
		RequestsUsed: rec.RequestsUsed,
		TokensUsed:   rec.TokensUsed,
	}
	if err := s.doJSON(ctx, http.MethodPost, "/rest/v1/bubblekit_tenant_usage?on_conflict=session_key,app_id,user_id,usage_date", []supaUsageRow{upsert}, "resolution=merge-duplicates", nil); err != nil {
		return metering.UsageSnapshot{}, false, err
	}
	return buildSnapshot(rec, spec), true, nil
}

func (s *SupabaseStore) ListUsage(ctx context.Context, sessionKey string) ([]metering.UsageSnapshot, error) {
	today := time.Now().UTC().Format("2006-01-02")
	q := fmt.Sprintf("/rest/v1/bubblekit_tenant_usage?session_key=eq.%s&usage_date=eq.%s&order=user_id.asc", url.QueryEscape(sessionKey), url.QueryEscape(today))
	var rows []supaUsageRow
	if err := s.doJSON(ctx, http.MethodGet, q, nil, "", &rows); err != nil {
		return nil, err
	}
	out := make([]metering.UsageSnapshot, 0, len(rows))
	for _, r := range rows {
		plan := metering.NormalizePlan(r.Plan)
		out = append(out, buildSnapshot(&usageRecord{
			AppID:        r.AppID,
			UserID:       r.UserID,
			Plan:         plan,
			UsageDate:    r.UsageDate,
			RequestsUsed: r.RequestsUsed,
			TokensUsed:   r.TokensUsed,
		}, metering.SpecForPlan(plan)))
	}
	return out, nil
}

func (s *SupabaseStore) AppendLog(ctx context.Context, sessionKey string, entry ExecutionLog) error {
	repairs := entry.RepairsApplied
	if repairs == nil {
		repairs = []string{}
	}
	row := supaLogRow{
		SessionKey:     sessionKey,
		AppID:          entry.AppID,
		UserID:         entry.UserID,
		Plan:           entry.Plan,
		SchemaSlug:     entry.SchemaSlug,
		Provider:       entry.Provider,
		Model:          entry.Model,
		Status:         entry.Status,
		PIIMaskedCount: entry.PIIMaskedCount,
		RepairsApplied: repairs,
		LatencyMs:      entry.LatencyMs,
		InputTokens:    entry.InputTokens,
		OutputTokens:   entry.OutputTokens,
		ErrorCode:      entry.ErrorCode,
	}
	return s.doJSON(ctx, http.MethodPost, "/rest/v1/bubblekit_logs", []supaLogRow{row}, "return=minimal", nil)
}

func (s *SupabaseStore) ListLogs(ctx context.Context, sessionKey string, limit int) ([]ExecutionLog, error) {
	if limit <= 0 {
		limit = 20
	}
	q := fmt.Sprintf("/rest/v1/bubblekit_logs?session_key=eq.%s&order=created_at.desc&limit=%d", url.QueryEscape(sessionKey), limit)
	var rows []supaLogRow
	if err := s.doJSON(ctx, http.MethodGet, q, nil, "", &rows); err != nil {
		return nil, err
	}
	out := make([]ExecutionLog, 0, len(rows))
	for _, r := range rows {
		out = append(out, ExecutionLog{
			ID:             r.ID,
			AppID:          r.AppID,
			UserID:         r.UserID,
			Plan:           r.Plan,
			SchemaSlug:     r.SchemaSlug,
			Provider:       r.Provider,
			Model:          r.Model,
			Status:         r.Status,
			PIIMaskedCount: r.PIIMaskedCount,
			RepairsApplied: r.RepairsApplied,
			LatencyMs:      r.LatencyMs,
			InputTokens:    r.InputTokens,
			OutputTokens:   r.OutputTokens,
			ErrorCode:      r.ErrorCode,
			CreatedAt:      r.CreatedAt,
		})
	}
	return out, nil
}

func (s *SupabaseStore) CheckRateLimit(ctx context.Context, scopeKey string, maxPerMinute int) (bool, error) {
	if maxPerMinute <= 0 {
		return true, nil
	}
	bucket := time.Now().UTC().Format("200601021504")
	q := fmt.Sprintf("/rest/v1/bubblekit_rate_limits?scope_key=eq.%s&window_bucket=eq.%s&limit=1", url.QueryEscape(scopeKey), url.QueryEscape(bucket))
	var rows []struct {
		HitCount int `json:"hit_count"`
	}
	if err := s.doJSON(ctx, http.MethodGet, q, nil, "", &rows); err != nil {
		// Fail open on transient DB telemetry outage so Bubble runtime does not break.
		return true, nil
	}
	count := 1
	if len(rows) > 0 {
		count = rows[0].HitCount + 1
	}
	_ = s.doJSON(ctx, http.MethodPost, "/rest/v1/bubblekit_rate_limits?on_conflict=scope_key,window_bucket", []map[string]any{
		{"scope_key": scopeKey, "window_bucket": bucket, "hit_count": count},
	}, "resolution=merge-duplicates", nil)
	return count <= maxPerMinute, nil
}

func toSchemaSpec(r supaSchemaRow) repair.SchemaSpec {
	return repair.SchemaSpec{
		ID:           r.ID,
		Slug:         r.Slug,
		Name:         r.Name,
		Description:  r.Description,
		Version:      r.Version,
		Status:       r.Status,
		SystemPrompt: r.SystemPrompt,
		Fields:       r.FieldsJSON,
		UpdatedAt:    r.UpdatedAt,
	}
}
