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

	"github.com/alexandrmotologa/bubble-ai-kit/pkg/metering"
	"github.com/alexandrmotologa/bubble-ai-kit/pkg/repair"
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
	spec := metering.SpecForPlan(plan)

	rpcReq := map[string]any{
		"p_session_key": sessionKey,
		"p_app_id":      appID,
		"p_user_id":     userID,
		"p_plan":        string(plan),
		"p_daily_limit": spec.DailyRequests,
		"p_tokens":      tokens,
	}
	var rows []struct {
		RequestsUsed int  `json:"requests_used"`
		TokensUsed   int  `json:"tokens_used"`
		Allowed      bool `json:"allowed"`
	}
	if err := s.doJSON(ctx, http.MethodPost, "/rest/v1/rpc/bubblekit_consume_quota", rpcReq, "", &rows); err != nil {
		return metering.UsageSnapshot{}, false, err
	}
	if len(rows) == 0 {
		return metering.UsageSnapshot{}, false, fmt.Errorf("empty rpc response from bubblekit_consume_quota")
	}

	rec := &usageRecord{
		AppID:        appID,
		UserID:       userID,
		Plan:         plan,
		UsageDate:    today,
		RequestsUsed: rows[0].RequestsUsed,
		TokensUsed:   rows[0].TokensUsed,
	}
	return buildSnapshot(rec, spec), rows[0].Allowed, nil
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
	var allowed bool
	if err := s.doJSON(ctx, http.MethodPost, "/rest/v1/rpc/bubblekit_check_rate_limit", map[string]any{
		"p_scope_key":      scopeKey,
		"p_window_bucket":  bucket,
		"p_max_per_minute": maxPerMinute,
	}, "", &allowed); err != nil {
		// Fail open on transient DB telemetry outage so Bubble runtime does not break.
		return true, nil
	}
	return allowed, nil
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
