package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/alexandrmotologa/bubble-ai-kit/pkg/metering"
	"github.com/alexandrmotologa/bubble-ai-kit/pkg/repair"
)

// ExecuteInput describes a single runtime inference call against a Bubble schema.
type ExecuteInput struct {
	MaskedPrompt  string
	Schema        repair.SchemaSpec
	Plan          metering.Plan
	ProviderHint  string // auto, gemini, openai, anthropic, deterministic
	FaultMode     string // none, markdown_and_commas, type_mismatch, missing_required, timeout_failover
	BYOKKey       string
	HTTPClient    *http.Client
	GeminiBaseURL string
	OpenAIBaseURL string
	AnthropicURL  string
}

// ExecutionOutput carries the raw upstream output before deterministic JSON repair.
type ExecutionOutput struct {
	RawOutput      string
	Provider       string
	Model          string
	FailoverUsed   bool
	FallbackReason string
	InputTokens    int
	OutputTokens   int
	LatencyMs      int
}

var (
	numberTokenRe  = regexp.MustCompile(`(?i)(?:[$€£]?\s*)(\d[\d,]*(?:\.\d+)?)`)
	emailTokenRe   = regexp.MustCompile(`__PII_EMAIL_\d+__`)
	phoneTokenRe   = regexp.MustCompile(`__PII_PHONE_\d+__`)
	ibanTokenRe    = regexp.MustCompile(`__PII_IBAN_\d+__`)
	cardTokenRe    = regexp.MustCompile(`__PII_CARD_\d+__`)
	invoiceNumRe   = regexp.MustCompile(`(?i)\b(?:INV|REC|ORD)[-_#]?[A-Z0-9\-]*\d[A-Z0-9\-]{1,19}\b`)
	properNameRe   = regexp.MustCompile(`\b([A-Z][a-z]{1,20}(?:\s+[A-Z][a-z]+[A-Za-z]{0,18}){1,2})\b`)
	quotedListItem = regexp.MustCompile(`(?:^|\n)\s*(?:[-*]|\d+\.)\s+([^\n]+)`)
	parenGroupRe   = regexp.MustCompile(`\([^)]*\)`)
	clauseSplitRe  = regexp.MustCompile(`(?i)\b(?:items:|because of|to eliminate|pain points:|issues:)\s*(.+)$`)
)

// RunWithFailover executes upstream LLM inference within the context deadline and falls back deterministically.
func RunWithFailover(ctx context.Context, in ExecuteInput) ExecutionOutput {
	start := time.Now()
	client := in.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 18 * time.Second}
	}

	if in.FaultMode == "timeout_failover" {
		raw := ExtractDeterministicJSON(in.MaskedPrompt, in.Schema)
		wrapped := "Primary provider stalled past 18s budget; failing over cleanly.\n```json\n" + raw + "\n```"
		return ExecutionOutput{
			RawOutput:      wrapped,
			Provider:       "deterministic-failover",
			Model:          "bubblekit-local-parser-v1",
			FailoverUsed:   true,
			FallbackReason: "simulated upstream deadline exceeded before Bubble 30s limit",
			InputTokens:    metering.EstimateTokens(in.MaskedPrompt),
			OutputTokens:   metering.EstimateTokens(wrapped),
			LatencyMs:      int(time.Since(start).Milliseconds()) + 12,
		}
	}

	systemPrompt := buildSchemaInstruction(in.Schema)
	spec := metering.SpecForPlan(in.Plan)

	// Try configured upstream LLM providers unless deterministic mode or fault simulation is requested.
	if in.FaultMode == "" || in.FaultMode == "none" {
		chain := resolveProviderChain(in.ProviderHint, spec, in.BYOKKey)
		var lastErr error
		for idx, candidate := range chain {
			if ctx.Err() != nil {
				lastErr = ctx.Err()
				break
			}
			raw, model, err := callUpstream(ctx, client, candidate, systemPrompt, in.MaskedPrompt, in)
			if err == nil && strings.TrimSpace(raw) != "" {
				return ExecutionOutput{
					RawOutput:      raw,
					Provider:       candidate.name,
					Model:          model,
					FailoverUsed:   idx > 0,
					FallbackReason: errString(lastErr),
					InputTokens:    metering.EstimateTokens(systemPrompt + "\n" + in.MaskedPrompt),
					OutputTokens:   metering.EstimateTokens(raw),
					LatencyMs:      int(time.Since(start).Milliseconds()),
				}
			}
			lastErr = err
		}
		if lastErr != nil {
			raw := ExtractDeterministicJSON(in.MaskedPrompt, in.Schema)
			return ExecutionOutput{
				RawOutput:      raw,
				Provider:       "deterministic-fallback",
				Model:          "bubblekit-local-parser-v1",
				FailoverUsed:   true,
				FallbackReason: lastErr.Error(),
				InputTokens:    metering.EstimateTokens(in.MaskedPrompt),
				OutputTokens:   metering.EstimateTokens(raw),
				LatencyMs:      int(time.Since(start).Milliseconds()),
			}
		}
	}

	raw := ExtractDeterministicJSON(in.MaskedPrompt, in.Schema)
	if in.FaultMode != "" && in.FaultMode != "none" {
		raw = injectFault(raw, in.Schema, in.FaultMode)
	}
	return ExecutionOutput{
		RawOutput:    raw,
		Provider:     "deterministic-local",
		Model:        "bubblekit-local-parser-v1",
		InputTokens:  metering.EstimateTokens(in.MaskedPrompt),
		OutputTokens: metering.EstimateTokens(raw),
		LatencyMs:    int(time.Since(start).Milliseconds()),
	}
}

type providerCandidate struct {
	name string
	key  string
}

func resolveProviderChain(hint string, spec metering.PlanSpec, byok string) []providerCandidate {
	geminiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	openaiKey := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	anthropicKey := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))

	if spec.BYOKAllowed && strings.TrimSpace(byok) != "" {
		switch strings.ToLower(strings.TrimSpace(hint)) {
		case "openai":
			openaiKey = strings.TrimSpace(byok)
		case "anthropic":
			anthropicKey = strings.TrimSpace(byok)
		default:
			geminiKey = strings.TrimSpace(byok)
		}
	}

	all := make([]providerCandidate, 0, 3)
	pushIfSet := func(name, key string) {
		if key != "" {
			all = append(all, providerCandidate{name: name, key: key})
		}
	}

	switch strings.ToLower(strings.TrimSpace(hint)) {
	case "deterministic":
		return nil
	case "gemini":
		pushIfSet("gemini", geminiKey)
		if spec.FailoverEnabled {
			pushIfSet("openai", openaiKey)
			pushIfSet("anthropic", anthropicKey)
		}
	case "openai":
		pushIfSet("openai", openaiKey)
		if spec.FailoverEnabled {
			pushIfSet("gemini", geminiKey)
			pushIfSet("anthropic", anthropicKey)
		}
	case "anthropic":
		pushIfSet("anthropic", anthropicKey)
		if spec.FailoverEnabled {
			pushIfSet("gemini", geminiKey)
			pushIfSet("openai", openaiKey)
		}
	default:
		pushIfSet("gemini", geminiKey)
		if spec.FailoverEnabled || len(all) == 0 {
			pushIfSet("openai", openaiKey)
			pushIfSet("anthropic", anthropicKey)
		}
	}
	return all
}

func callUpstream(ctx context.Context, client *http.Client, cand providerCandidate, systemPrompt, userPrompt string, in ExecuteInput) (string, string, error) {
	switch cand.name {
	case "gemini":
		return callGemini(ctx, client, cand.key, systemPrompt, userPrompt, in.GeminiBaseURL)
	case "openai":
		return callOpenAI(ctx, client, cand.key, systemPrompt, userPrompt, in.OpenAIBaseURL)
	case "anthropic":
		return callAnthropic(ctx, client, cand.key, systemPrompt, userPrompt, in.AnthropicURL)
	default:
		return "", "", errors.New("unknown provider")
	}
}

func callGemini(ctx context.Context, client *http.Client, apiKey, systemPrompt, userPrompt, baseURL string) (string, string, error) {
	model := "gemini-2.5-flash"
	endpoint := strings.TrimRight(baseURL, "/")
	if endpoint == "" {
		endpoint = "https://generativelanguage.googleapis.com/v1beta/models/" + model + ":generateContent"
	}
	payload := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": []map[string]any{
			{"role": "user", "parts": []map[string]string{{"text": userPrompt}}},
		},
		"generationConfig": map[string]any{
			"responseMimeType": "application/json",
			"temperature":      0.1,
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"?key="+apiKey, bytes.NewReader(body))
	if err != nil {
		return "", model, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", model, err
	}
	defer resp.Body.Close()
	rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if resp.StatusCode >= 300 {
		return "", model, fmt.Errorf("gemini status %d", resp.StatusCode)
	}
	var decoded struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(rawResp, &decoded); err != nil {
		return "", model, err
	}
	if len(decoded.Candidates) == 0 || len(decoded.Candidates[0].Content.Parts) == 0 {
		return "", model, errors.New("gemini returned empty candidates")
	}
	return decoded.Candidates[0].Content.Parts[0].Text, model, nil
}

func callOpenAI(ctx context.Context, client *http.Client, apiKey, systemPrompt, userPrompt, baseURL string) (string, string, error) {
	model := "gpt-4o-mini"
	endpoint := strings.TrimRight(baseURL, "/")
	if endpoint == "" {
		endpoint = "https://api.openai.com/v1/chat/completions"
	}
	payload := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"response_format": map[string]string{"type": "json_object"},
		"temperature":     0.1,
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", model, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := client.Do(req)
	if err != nil {
		return "", model, err
	}
	defer resp.Body.Close()
	rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if resp.StatusCode >= 300 {
		return "", model, fmt.Errorf("openai status %d", resp.StatusCode)
	}
	var decoded struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rawResp, &decoded); err != nil {
		return "", model, err
	}
	if len(decoded.Choices) == 0 {
		return "", model, errors.New("openai returned no choices")
	}
	return decoded.Choices[0].Message.Content, model, nil
}

func callAnthropic(ctx context.Context, client *http.Client, apiKey, systemPrompt, userPrompt, baseURL string) (string, string, error) {
	model := "claude-3-5-haiku-latest"
	endpoint := strings.TrimRight(baseURL, "/")
	if endpoint == "" {
		endpoint = "https://api.anthropic.com/v1/messages"
	}
	payload := map[string]any{
		"model":      model,
		"max_tokens": 1024,
		"system":     systemPrompt,
		"messages": []map[string]string{
			{"role": "user", "content": userPrompt},
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", model, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := client.Do(req)
	if err != nil {
		return "", model, err
	}
	defer resp.Body.Close()
	rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if resp.StatusCode >= 300 {
		return "", model, fmt.Errorf("anthropic status %d", resp.StatusCode)
	}
	var decoded struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(rawResp, &decoded); err != nil {
		return "", model, err
	}
	if len(decoded.Content) == 0 {
		return "", model, errors.New("anthropic returned empty content")
	}
	return decoded.Content[0].Text, model, nil
}

func buildSchemaInstruction(schema repair.SchemaSpec) string {
	var b strings.Builder
	b.WriteString("Return strictly valid JSON with only these keys:\n")
	for _, f := range schema.Fields {
		b.WriteString("- ")
		b.WriteString(f.Name)
		b.WriteString(" (")
		b.WriteString(f.BubbleType)
		if len(f.EnumValues) > 0 {
			b.WriteString(": ")
			b.WriteString(strings.Join(f.EnumValues, "|"))
		}
		b.WriteString(")")
		if f.Required {
			b.WriteString(" [required]")
		}
		b.WriteByte('\n')
	}
	if strings.TrimSpace(schema.SystemPrompt) != "" {
		b.WriteString("\nTask: ")
		b.WriteString(schema.SystemPrompt)
	}
	return b.String()
}

// ExtractDeterministicJSON parses real entities, PII tokens, numbers, enums, and lists from prompt text.
func ExtractDeterministicJSON(prompt string, schema repair.SchemaSpec) string {
	result := make(map[string]any, len(schema.Fields))
	lower := strings.ToLower(prompt)

	emails := emailTokenRe.FindAllString(prompt, -1)
	phones := phoneTokenRe.FindAllString(prompt, -1)
	ibans := ibanTokenRe.FindAllString(prompt, -1)
	cards := cardTokenRe.FindAllString(prompt, -1)
	names := properNameRe.FindAllString(prompt, -1)
	invoices := invoiceNumRe.FindAllString(prompt, -1)
	nums := extractNumbers(prompt)

	for _, f := range schema.Fields {
		fname := strings.ToLower(f.Name)
		switch f.BubbleType {
		case "text":
			result[f.Name] = inferTextField(fname, prompt, emails, phones, ibans, cards, names, invoices)
		case "number":
			result[f.Name] = inferNumberField(fname, prompt, nums)
		case "yes/no":
			result[f.Name] = inferBoolField(fname, lower)
		case "enum":
			result[f.Name] = inferEnumField(lower, f.EnumValues)
		case "list of texts":
			result[f.Name] = inferListField(prompt)
		}
	}

	b, _ := json.MarshalIndent(result, "", "  ")
	return string(b)
}

func inferTextField(fname, prompt string, emails, phones, ibans, cards, names, invoices []string) string {
	if strings.Contains(fname, "email") && len(emails) > 0 {
		return emails[0]
	}
	if strings.Contains(fname, "phone") && len(phones) > 0 {
		return phones[0]
	}
	if strings.Contains(fname, "iban") && len(ibans) > 0 {
		return ibans[0]
	}
	if strings.Contains(fname, "card") && len(cards) > 0 {
		return cards[0]
	}
	if (strings.Contains(fname, "invoice") || strings.Contains(fname, "order")) && len(invoices) > 0 {
		return invoices[0]
	}
	if (strings.Contains(fname, "name") || strings.Contains(fname, "contact") || strings.Contains(fname, "vendor")) && len(names) > 0 {
		return names[0]
	}
	if len(emails) > 0 && strings.Contains(fname, "contact") {
		return emails[0]
	}
	trimmed := strings.TrimSpace(prompt)
	if len(trimmed) > 96 {
		trimmed = strings.TrimSpace(trimmed[:96])
	}
	return trimmed
}

func inferNumberField(fname, prompt string, nums []float64) float64 {
	// Prefer a number explicitly near seat/total/amount/score keywords when multiple numbers exist.
	for _, kw := range []string{"seats", "seat", "users", "total", "amount", "eur", "usd", "priority", "score"} {
		if strings.Contains(fname, kw) || kw == "total" {
			re := regexp.MustCompile(`(?i)\b` + kw + `[^0-9]{0,24}(\d[\d,]*(?:\.\d+)?)`)
			if m := re.FindStringSubmatch(prompt); len(m) == 2 {
				cleaned := strings.ReplaceAll(m[1], ",", "")
				if val, err := strconv.ParseFloat(cleaned, 64); err == nil {
					return val
				}
			}
		}
	}
	if len(nums) > 0 {
		return nums[0]
	}
	return 0
}

func inferBoolField(fname, lower string) bool {
	if strings.Contains(fname, "vat") {
		return strings.Contains(lower, "vat") || strings.Contains(lower, "tax included")
	}
	if strings.Contains(fname, "escalat") || strings.Contains(fname, "urgent") {
		return strings.Contains(lower, "urgent") || strings.Contains(lower, "outage") || strings.Contains(lower, "down") || strings.Contains(lower, "escalate")
	}
	if strings.Contains(lower, "not qualified") || strings.Contains(lower, "personal gmail") || strings.Contains(lower, "no budget") {
		return false
	}
	return strings.Contains(lower, "seats") || strings.Contains(lower, "enterprise") || strings.Contains(lower, "budget") || strings.Contains(lower, "yes") || strings.Contains(lower, "true") || strings.Contains(lower, "approved")
}

func inferEnumField(lower string, allowed []string) string {
	for _, opt := range allowed {
		if strings.Contains(lower, strings.ToLower(opt)) {
			return opt
		}
	}
	if len(allowed) > 0 {
		return allowed[0]
	}
	return ""
}

func inferListField(prompt string) []string {
	matches := quotedListItem.FindAllStringSubmatch(prompt, -1)
	if len(matches) > 0 {
		out := make([]string, 0, len(matches))
		for _, m := range matches {
			item := strings.TrimSpace(m[1])
			if item != "" {
				out = append(out, item)
			}
		}
		if len(out) > 0 {
			return out
		}
	}

	// Scrub PII tokens and parenthetical contact details before splitting clauses.
	scrubbed := parenGroupRe.ReplaceAllString(prompt, " ")
	scrubbed = emailTokenRe.ReplaceAllString(scrubbed, " ")
	scrubbed = phoneTokenRe.ReplaceAllString(scrubbed, " ")
	scrubbed = ibanTokenRe.ReplaceAllString(scrubbed, " ")
	scrubbed = cardTokenRe.ReplaceAllString(scrubbed, " ")

	if m := clauseSplitRe.FindStringSubmatch(scrubbed); len(m) == 2 {
		scrubbed = m[1]
	}

	rawParts := strings.FieldsFunc(scrubbed, func(r rune) bool {
		return r == ',' || r == ';'
	})
	out := make([]string, 0, 4)
	for _, seg := range rawParts {
		for _, sub := range strings.Split(seg, " and ") {
			s := strings.TrimSpace(strings.TrimRight(sub, "."))
			if s != "" && len(s) <= 72 {
				out = append(out, s)
			}
			if len(out) >= 4 {
				return out
			}
		}
	}
	return out
}

func extractNumbers(prompt string) []float64 {
	// Mask out PII tokens and invoice IDs first so __PII_EMAIL_1__ or INV-2026-8841 do not pollute numeric amounts.
	scrubbed := emailTokenRe.ReplaceAllString(prompt, " ")
	scrubbed = phoneTokenRe.ReplaceAllString(scrubbed, " ")
	scrubbed = ibanTokenRe.ReplaceAllString(scrubbed, " ")
	scrubbed = cardTokenRe.ReplaceAllString(scrubbed, " ")
	scrubbed = invoiceNumRe.ReplaceAllString(scrubbed, " ")

	matches := numberTokenRe.FindAllStringSubmatch(scrubbed, -1)
	out := make([]float64, 0, len(matches))
	for _, m := range matches {
		cleaned := strings.ReplaceAll(m[1], ",", "")
		if v, err := strconv.ParseFloat(cleaned, 64); err == nil {
			out = append(out, v)
		}
	}
	return out
}

func injectFault(validJSON string, schema repair.SchemaSpec, mode string) string {
	var obj map[string]any
	if err := json.Unmarshal([]byte(validJSON), &obj); err != nil {
		return validJSON
	}

	switch mode {
	case "markdown_and_commas":
		// Wrap in prose + markdown fence, smart quotes, trailing comma, and extra undeclared key.
		var b strings.Builder
		b.WriteString("Here is the extracted Bubble payload:\n```json\n{\n")
		for _, f := range schema.Fields {
			valBytes, _ := json.Marshal(obj[f.Name])
			b.WriteString(fmt.Sprintf("  '%s': %s,\n", f.Name, string(valBytes)))
		}
		b.WriteString("  \"_model_confidence_note\": \"unrequested\",\n")
		b.WriteString("}\n```")
		return b.String()

	case "type_mismatch":
		// Coerce number to formatted string, boolean to "yes", enum to UPPERCASE, list to comma string.
		mutated := make(map[string]any, len(obj))
		for _, f := range schema.Fields {
			v := obj[f.Name]
			switch f.BubbleType {
			case "number":
				mutated[f.Name] = fmt.Sprintf("$%v", v)
			case "yes/no":
				if b, ok := v.(bool); ok && b {
					mutated[f.Name] = "yes"
				} else {
					mutated[f.Name] = "no"
				}
			case "enum":
				mutated[f.Name] = strings.ToUpper(fmt.Sprintf("%v", v))
			case "list of texts":
				if arr, ok := v.([]any); ok && len(arr) > 0 {
					parts := make([]string, 0, len(arr))
					for _, item := range arr {
						parts = append(parts, fmt.Sprintf("%v", item))
					}
					mutated[f.Name] = strings.Join(parts, ", ")
				} else {
					mutated[f.Name] = nil
				}
			default:
				mutated[f.Name] = v
			}
		}
		b, _ := json.MarshalIndent(mutated, "", "  ")
		return "```json\n" + string(b) + "\n```"

	case "missing_required":
		for _, f := range schema.Fields {
			if f.Required {
				delete(obj, f.Name)
				break
			}
		}
		b, _ := json.MarshalIndent(obj, "", "  ")
		return string(b)

	default:
		return validJSON
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
