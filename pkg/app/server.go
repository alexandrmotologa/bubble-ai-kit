package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alexandrmotologa/bubble-ai-kit/pkg/ai"
	"github.com/alexandrmotologa/bubble-ai-kit/pkg/exporter"
	"github.com/alexandrmotologa/bubble-ai-kit/pkg/metering"
	"github.com/alexandrmotologa/bubble-ai-kit/pkg/pii"
	"github.com/alexandrmotologa/bubble-ai-kit/pkg/repair"
	"github.com/alexandrmotologa/bubble-ai-kit/pkg/security"
	"github.com/alexandrmotologa/bubble-ai-kit/pkg/store"
)

var validSessionRe = regexp.MustCompile(`^[a-zA-Z0-9_\-]{3,64}$`)

// Server coordinates the Bubble AI proxy handlers across Vercel Functions and cmd/proxy.
type Server struct {
	Store             store.Store
	HTTPClient        *http.Client
	WebhookHTTPClient *http.Client
	LookupIP          security.LookupIPFunc
	StartedAt         time.Time
}

var (
	defaultOnce   sync.Once
	defaultServer *Server
)

// DefaultServer returns a singleton Server configured from environment variables.
func DefaultServer() *Server {
	defaultOnce.Do(func() {
		defaultServer = NewServer(store.NewStoreFromEnv())
	})
	return defaultServer
}

// NewServer constructs a Server backed by the provided Store.
func NewServer(st store.Store) *Server {
	return &Server{
		Store:             st,
		HTTPClient:        &http.Client{Timeout: 20 * time.Second},
		WebhookHTTPClient: security.SafeHTTPClient(6*time.Second, nil),
		StartedAt:         time.Now().UTC(),
	}
}

// RegisterRoutes attaches all API endpoints onto a ServeMux.
func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/health", s.HandleHealth)
	mux.HandleFunc("/api/execute", s.HandleExecute)
	mux.HandleFunc("/api/schemas", s.HandleSchemas)
	mux.HandleFunc("/api/webhooks", s.HandleWebhooks)
}

// HandleHealth reports runtime status, store backend, and configured LLM providers.
func (s *Server) HandleHealth(w http.ResponseWriter, r *http.Request) {
	if !s.prepareResponse(w, r, false) {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "errorCode": "METHOD_NOT_ALLOWED"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"service":         "bubble-ai-kit",
		"store":           s.Store.BackendName(),
		"timeoutBudgetMs": int(metering.TimeoutBudget(0).Milliseconds()),
		"uptimeSec":       int(time.Since(s.StartedAt).Seconds()),
		"providers": map[string]bool{
			"gemini":        strings.TrimSpace(os.Getenv("GEMINI_API_KEY")) != "",
			"openai":        strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) != "",
			"anthropic":     strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")) != "",
			"deterministic": true,
		},
	})
}

type executeRequest struct {
	SchemaSlug  string             `json:"schemaSlug"`
	Schema      *repair.SchemaSpec `json:"schema,omitempty"`
	Prompt      string             `json:"prompt"`
	AppID       string             `json:"appId,omitempty"`
	UserID      string             `json:"userId,omitempty"`
	Plan        string             `json:"plan,omitempty"`
	Provider    string             `json:"provider,omitempty"`
	FaultMode   string             `json:"faultMode,omitempty"`
	RestorePii  *bool              `json:"restorePii,omitempty"`
	TimeoutMs   int                `json:"timeoutMs,omitempty"`
	CallbackURL string             `json:"callbackUrl,omitempty"`
}

// HandleExecute runs tenant quota checks, PII vault masking, LLM failover, and JSON schema repair.
func (s *Server) HandleExecute(w http.ResponseWriter, r *http.Request) {
	if !s.prepareResponse(w, r, true) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "errorCode": "METHOD_NOT_ALLOWED"})
		return
	}

	var req executeRequest
	if err := decodeBoundedJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "errorCode": "INVALID_REQUEST_BODY", "errorMessage": err.Error()})
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "errorCode": "PROMPT_REQUIRED", "errorMessage": "prompt is required"})
		return
	}

	sessionKey := resolveSessionKey(r)
	appID := firstNonEmpty(r.Header.Get("X-Bubble-App-Id"), req.AppID, "acme-crm-bubble")
	plan := metering.NormalizePlan(firstNonEmpty(r.Header.Get("X-User-Plan"), req.Plan, "free"))
	defaultUser := "usr_free_1042"
	if plan == metering.PlanPro {
		defaultUser = "usr_pro_2088"
	} else if plan == metering.PlanEnterprise {
		defaultUser = "usr_ent_9001"
	}
	userID := firstNonEmpty(r.Header.Get("X-Bubble-User-Id"), req.UserID, defaultUser)
	spec := metering.SpecForPlan(plan)

	// Resolve schema either from inline designer payload or persisted store.
	var schema repair.SchemaSpec
	if req.Schema != nil {
		schema = *req.Schema
		if err := repair.ValidateSchema(&schema); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "errorCode": "INVALID_SCHEMA", "errorMessage": err.Error()})
			return
		}
	} else {
		slug := strings.TrimSpace(req.SchemaSlug)
		if slug == "" {
			slug = "lead-qualification"
		}
		loaded, err := s.Store.GetSchema(r.Context(), sessionKey, slug)
		if err != nil {
			status := http.StatusInternalServerError
			code := "STORE_ERROR"
			if errors.Is(err, store.ErrNotFound) {
				status = http.StatusNotFound
				code = "SCHEMA_NOT_FOUND"
			}
			writeJSON(w, status, map[string]any{"ok": false, "errorCode": code, "errorMessage": err.Error()})
			return
		}
		schema = loaded
	}

	inputTokens := metering.EstimateTokens(req.Prompt)
	if inputTokens > spec.MaxInputTokens {
		_ = s.Store.AppendLog(r.Context(), sessionKey, store.ExecutionLog{
			AppID:       appID,
			UserID:      userID,
			Plan:        string(plan),
			SchemaSlug:  schema.Slug,
			Provider:    "gateway",
			Model:       "policy-gate",
			Status:      "ERROR",
			InputTokens: inputTokens,
			ErrorCode:   "INPUT_TOKEN_LIMIT_EXCEEDED",
		})
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"ok":           false,
			"errorCode":    "INPUT_TOKEN_LIMIT_EXCEEDED",
			"errorMessage": "prompt exceeds plan maxInputTokens",
			"inputTokens":  inputTokens,
			"maxTokens":    spec.MaxInputTokens,
			"plan":         plan,
		})
		return
	}

	usageSnap, allowed, err := s.Store.ConsumeQuota(r.Context(), sessionKey, appID, userID, plan, inputTokens)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "errorCode": "METERING_ERROR", "errorMessage": err.Error()})
		return
	}
	w.Header().Set("X-BubbleKit-Credits-Remaining", strconv.Itoa(usageSnap.CreditsRemaining))

	if !allowed {
		_ = s.Store.AppendLog(r.Context(), sessionKey, store.ExecutionLog{
			AppID:       appID,
			UserID:      userID,
			Plan:        string(plan),
			SchemaSlug:  schema.Slug,
			Provider:    "gateway",
			Model:       "quota-gate",
			Status:      "QUOTA_EXCEEDED",
			InputTokens: inputTokens,
			ErrorCode:   "PLAN_QUOTA_EXCEEDED",
		})
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"ok":           false,
			"errorCode":    "PLAN_QUOTA_EXCEEDED",
			"errorMessage": "daily request quota exhausted for this Bubble user plan",
			"usage":        usageSnap,
		})
		return
	}

	// Step 1: Reversible PII Vault masking when at least one schema field enables PIIMask.
	protectedFields := make([]string, 0, len(schema.Fields))
	for _, f := range schema.Fields {
		if f.PIIMask {
			protectedFields = append(protectedFields, f.Name)
		}
	}
	vault := pii.NewVault()
	var masked pii.MaskResult
	if len(protectedFields) > 0 {
		masked = vault.Mask(req.Prompt)
	} else {
		masked = pii.MaskResult{
			MaskedText: req.Prompt,
			Findings:   []pii.Finding{},
			Count:      0,
		}
	}

	// Step 2: Execute within Bubble timeout budget (< 30s).
	budget := metering.TimeoutBudget(req.TimeoutMs)
	execCtx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()

	execOut := ai.RunWithFailover(execCtx, ai.ExecuteInput{
		MaskedPrompt: masked.MaskedText,
		Schema:       schema,
		Plan:         plan,
		ProviderHint: req.Provider,
		FaultMode:    req.FaultMode,
		BYOKKey:      r.Header.Get("X-Byok-Key"),
		HTTPClient:   s.HTTPClient,
	})

	// Step 3: Deterministic JSON Auto-Repair & Bubble Type Validation.
	repaired := repair.RepairAndValidate(execOut.RawOutput, schema)
	w.Header().Set("X-BubbleKit-Repairs-Count", strconv.Itoa(len(repaired.RepairsApplied)))
	w.Header().Set("X-BubbleKit-PII-Masked", strconv.Itoa(masked.Count))

	if !repaired.OK {
		_ = s.Store.AppendLog(r.Context(), sessionKey, store.ExecutionLog{
			AppID:          appID,
			UserID:         userID,
			Plan:           string(plan),
			SchemaSlug:     schema.Slug,
			Provider:       execOut.Provider,
			Model:          execOut.Model,
			Status:         "ERROR",
			PIIMaskedCount: masked.Count,
			RepairsApplied: repaired.RepairsApplied,
			LatencyMs:      execOut.LatencyMs,
			InputTokens:    execOut.InputTokens,
			OutputTokens:   execOut.OutputTokens,
			ErrorCode:      repaired.ErrorCode,
		})
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"ok":             false,
			"schemaSlug":     schema.Slug,
			"schemaVersion":  schema.Version,
			"errorCode":      repaired.ErrorCode,
			"errorField":     repaired.ErrorField,
			"errorMessage":   repaired.ErrorMessage,
			"rawModelOutput": execOut.RawOutput,
			"repairedRaw":    repaired.RepairedRaw,
			"repairsApplied": repaired.RepairsApplied,
			"provider":       execOut.Provider,
			"model":          execOut.Model,
			"failoverUsed":   execOut.FailoverUsed,
			"fallbackReason": execOut.FallbackReason,
			"latencyMs":      execOut.LatencyMs,
			"pii": map[string]any{
				"maskedCount":         masked.Count,
				"restoredCount":       0,
				"protectedFields":     protectedFields,
				"maskedPromptPreview": masked.MaskedText,
				"findings":            masked.Findings,
			},
			"inputTokens": inputTokens,
			"usage":       usageSnap,
		})
		return
	}

	restorePii := true
	if req.RestorePii != nil {
		restorePii = *req.RestorePii
	}
	finalData := repaired.Data
	restoredCount := 0
	if restorePii {
		finalData, restoredCount = vault.RestoreMap(repaired.Data)
	}

	statusLabel := "OK"
	if len(repaired.RepairsApplied) > 0 {
		statusLabel = "REPAIRED"
	}
	_ = s.Store.AppendLog(r.Context(), sessionKey, store.ExecutionLog{
		AppID:          appID,
		UserID:         userID,
		Plan:           string(plan),
		SchemaSlug:     schema.Slug,
		Provider:       execOut.Provider,
		Model:          execOut.Model,
		Status:         statusLabel,
		PIIMaskedCount: masked.Count,
		RepairsApplied: repaired.RepairsApplied,
		LatencyMs:      execOut.LatencyMs,
		InputTokens:    execOut.InputTokens,
		OutputTokens:   execOut.OutputTokens,
	})

	respBody := map[string]any{
		"ok":             true,
		"schemaSlug":     schema.Slug,
		"schemaVersion":  schema.Version,
		"data":           finalData,
		"rawModelOutput": execOut.RawOutput,
		"repairedRaw":    repaired.RepairedRaw,
		"repairsApplied": repaired.RepairsApplied,
		"provider":       execOut.Provider,
		"model":          execOut.Model,
		"failoverUsed":   execOut.FailoverUsed,
		"fallbackReason": execOut.FallbackReason,
		"latencyMs":      execOut.LatencyMs,
		"pii": map[string]any{
			"maskedCount":         masked.Count,
			"restoredCount":       restoredCount,
			"protectedFields":     protectedFields,
			"maskedPromptPreview": masked.MaskedText,
			"findings":            masked.Findings,
		},
		"inputTokens": inputTokens,
		"usage":       usageSnap,
	}

	// Optional anti-SSRF Bubble Backend Workflow callback.
	if strings.TrimSpace(req.CallbackURL) != "" {
		cbStatus, cbErr := s.dispatchWebhook(r.Context(), req.CallbackURL, finalData)
		respBody["callback"] = map[string]any{
			"dispatched": cbErr == nil,
			"statusCode": cbStatus,
			"error":      errText(cbErr),
		}
	}

	writeJSON(w, http.StatusOK, respBody)
}

type schemaMutationRequest struct {
	Action string             `json:"action,omitempty"`
	Slug   string             `json:"slug,omitempty"`
	Schema *repair.SchemaSpec `json:"schema,omitempty"`
}

// HandleSchemas serves schema listing, telemetry, Bubble exports, and draft/publish mutations.
func (s *Server) HandleSchemas(w http.ResponseWriter, r *http.Request) {
	if !s.prepareResponse(w, r, true) {
		return
	}
	sessionKey := resolveSessionKey(r)
	baseURL := requestOrigin(r)

	switch r.Method {
	case http.MethodGet:
		schemas, err := s.Store.ListSchemas(r.Context(), sessionKey)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "errorCode": "STORE_ERROR", "errorMessage": err.Error()})
			return
		}
		usage, _ := s.Store.ListUsage(r.Context(), sessionKey)
		logs, _ := s.Store.ListLogs(r.Context(), sessionKey, 15)

		selectedSlug := strings.TrimSpace(r.URL.Query().Get("slug"))
		var selected repair.SchemaSpec
		if len(schemas) > 0 {
			selected = schemas[0]
			for _, item := range schemas {
				if item.Slug == selectedSlug {
					selected = item
					break
				}
			}
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"sessionKey":       sessionKey,
			"store":            s.Store.BackendName(),
			"schemas":          schemas,
			"usage":            usage,
			"logs":             logs,
			"apiConnectorJson": exporter.GenerateAPIConnectorJSON(selected, baseURL),
			"ssaJs":            exporter.GenerateSSAJavaScript(selected, baseURL),
		})

	case http.MethodPost, http.MethodPut:
		var req schemaMutationRequest
		if err := decodeBoundedJSON(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "errorCode": "INVALID_REQUEST_BODY", "errorMessage": err.Error()})
			return
		}

		if strings.EqualFold(req.Action, "publish") {
			slug := strings.TrimSpace(req.Slug)
			if slug == "" && req.Schema != nil {
				slug = req.Schema.Slug
			}
			if slug == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "errorCode": "SLUG_REQUIRED", "errorMessage": "slug is required to publish"})
				return
			}
			pub, err := s.Store.PublishSchema(r.Context(), sessionKey, slug)
			if err != nil {
				status := http.StatusInternalServerError
				if errors.Is(err, store.ErrNotFound) {
					status = http.StatusNotFound
				}
				writeJSON(w, status, map[string]any{"ok": false, "errorCode": "PUBLISH_FAILED", "errorMessage": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":               true,
				"schema":           pub,
				"apiConnectorJson": exporter.GenerateAPIConnectorJSON(pub, baseURL),
				"ssaJs":            exporter.GenerateSSAJavaScript(pub, baseURL),
			})
			return
		}

		if req.Schema == nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "errorCode": "SCHEMA_REQUIRED", "errorMessage": "schema object is required"})
			return
		}
		if err := repair.ValidateSchema(req.Schema); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "errorCode": "INVALID_SCHEMA", "errorMessage": err.Error()})
			return
		}
		if strings.EqualFold(req.Action, "preview") {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":               true,
				"schema":           *req.Schema,
				"apiConnectorJson": exporter.GenerateAPIConnectorJSON(*req.Schema, baseURL),
				"ssaJs":            exporter.GenerateSSAJavaScript(*req.Schema, baseURL),
			})
			return
		}
		saved, err := s.Store.UpsertSchema(r.Context(), sessionKey, *req.Schema)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "errorCode": "SAVE_FAILED", "errorMessage": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"schema":           saved,
			"apiConnectorJson": exporter.GenerateAPIConnectorJSON(saved, baseURL),
			"ssaJs":            exporter.GenerateSSAJavaScript(saved, baseURL),
		})

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "errorCode": "METHOD_NOT_ALLOWED"})
	}
}

type webhookRequest struct {
	CallbackURL string         `json:"callbackUrl"`
	Payload     map[string]any `json:"payload"`
	DryRun      bool           `json:"dryRun"`
}

// HandleWebhooks validates Bubble Backend Workflow callbacks against SSRF and optionally signs/dispatches them.
func (s *Server) HandleWebhooks(w http.ResponseWriter, r *http.Request) {
	if !s.prepareResponse(w, r, true) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "errorCode": "METHOD_NOT_ALLOWED"})
		return
	}

	var req webhookRequest
	if err := decodeBoundedJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "errorCode": "INVALID_REQUEST_BODY", "errorMessage": err.Error()})
		return
	}
	if err := security.ValidateCallbackURL(r.Context(), req.CallbackURL, s.LookupIP); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":           false,
			"errorCode":    "SSRF_CALLBACK_BLOCKED",
			"errorMessage": err.Error(),
		})
		return
	}

	if req.Payload == nil {
		req.Payload = map[string]any{"event": "bubble_ai_kit_test", "ok": true}
	}
	bodyBytes, _ := json.Marshal(req.Payload)
	sig := security.SignHMAC(os.Getenv("BUBBLEKIT_WEBHOOK_SECRET"), bodyBytes)

	if req.DryRun {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"validated":       true,
			"dryRun":          true,
			"callbackUrl":     req.CallbackURL,
			"signatureHeader": sig,
		})
		return
	}

	statusCode, err := s.dispatchWebhook(r.Context(), req.CallbackURL, req.Payload)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":           false,
			"errorCode":    "WEBHOOK_DISPATCH_FAILED",
			"errorMessage": err.Error(),
			"statusCode":   statusCode,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"validated":  true,
		"dispatched": true,
		"statusCode": statusCode,
	})
}

func (s *Server) dispatchWebhook(ctx context.Context, callbackURL string, payload map[string]any) (int, error) {
	if err := security.ValidateCallbackURL(ctx, callbackURL, s.LookupIP); err != nil {
		return 0, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, callbackURL, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if sig := security.SignHMAC(os.Getenv("BUBBLEKIT_WEBHOOK_SECRET"), body); sig != "" {
		req.Header.Set("X-BubbleKit-Signature", sig)
	}
	client := s.WebhookHTTPClient
	if s.LookupIP != nil {
		client = security.SafeHTTPClient(6*time.Second, s.LookupIP)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return resp.StatusCode, errors.New("webhook returned non-2xx status")
	}
	return resp.StatusCode, nil
}

func (s *Server) prepareResponse(w http.ResponseWriter, r *http.Request, enforceAuth bool) bool {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Api-Key, X-Bubble-App-Id, X-Bubble-User-Id, X-User-Plan, X-Workspace-Session, X-Byok-Key")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, OPTIONS")

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return false
	}

	if enforceAuth {
		expectedKey := strings.TrimSpace(os.Getenv("BUBBLEKIT_API_KEY"))
		if expectedKey != "" {
			provided := r.Header.Get("X-Api-Key")
			if provided == "" {
				provided = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			}
			if !security.VerifyAPIKey(provided, expectedKey) {
				writeJSON(w, http.StatusUnauthorized, map[string]any{
					"ok":           false,
					"errorCode":    "UNAUTHORIZED",
					"errorMessage": "invalid or missing X-Api-Key",
				})
				return false
			}
		}

		ip := security.ClientIP(r)
		allowed, err := s.Store.CheckRateLimit(r.Context(), "ip:"+ip, 60)
		if err == nil && !allowed {
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"ok":           false,
				"errorCode":    "RATE_LIMIT_EXCEEDED",
				"errorMessage": "burst rate limit exceeded; retry in 60 seconds",
			})
			return false
		}
	}
	return true
}

func decodeBoundedJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, security.MaxRequestBodyBytes)
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

func resolveSessionKey(r *http.Request) string {
	raw := strings.TrimSpace(r.Header.Get("X-Workspace-Session"))
	if raw == "" {
		raw = strings.TrimSpace(r.URL.Query().Get("session"))
	}
	if validSessionRe.MatchString(raw) {
		return raw
	}
	return "demo-workspace"
}

func requestOrigin(r *http.Request) string {
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return ""
	}
	scheme := "https"
	if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto != "" {
		scheme = proto
	} else if r.TLS == nil && (strings.HasPrefix(host, "localhost") || strings.HasPrefix(host, "127.0.0.1")) {
		scheme = "http"
	}
	return scheme + "://" + host
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
