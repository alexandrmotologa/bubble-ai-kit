package exporter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/alexandrmotologa/bubble-ai-kit/pkg/repair"
)

// GenerateAPIConnectorJSON builds an importable Bubble.io API Connector call configuration.
func GenerateAPIConnectorJSON(schema repair.SchemaSpec, baseURL string) string {
	endpoint := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if endpoint == "" {
		endpoint = "https://your-bubble-ai-kit.vercel.app"
	}

	sampleData := make(map[string]any, len(schema.Fields))
	piiFieldCount := 0
	for _, f := range schema.Fields {
		if f.PIIMask {
			piiFieldCount++
		}
		switch f.BubbleType {
		case "number":
			sampleData[f.Name] = 42
		case "yes/no":
			sampleData[f.Name] = true
		case "list of texts":
			sampleData[f.Name] = []string{"sample_item_1", "sample_item_2"}
		case "enum":
			if len(f.EnumValues) > 0 {
				sampleData[f.Name] = f.EnumValues[0]
			} else {
				sampleData[f.Name] = "default"
			}
		default:
			sampleData[f.Name] = "sample_" + f.Name
		}
	}

	doc := map[string]any{
		"name": "Bubble AI Kit - " + schema.Name,
		"calls": []map[string]any{
			{
				"name":                       "Run_" + strings.ReplaceAll(schema.Name, " ", "_"),
				"method":                     "POST",
				"url":                        endpoint + "/api/execute",
				"use_as":                     "action",
				"data_type":                  "json",
				"include_errors_in_response": true,
				"headers": map[string]string{
					"Content-Type":     "application/json",
					"X-Bubble-App-Id":  "<your_bubble_app_id>",
					"X-Bubble-User-Id": "<Current User's unique id>",
					"X-User-Plan":      "<Current User's plan: free|pro|enterprise>",
					"X-Api-Key":        "<optional BUBBLEKIT_API_KEY>",
				},
				"body": map[string]any{
					"schemaSlug": schema.Slug,
					"prompt":     "<dynamic_prompt_text>",
					"restorePii": true,
					"faultMode":  "none",
				},
				"expected_response_sample": map[string]any{
					"ok":             true,
					"schemaSlug":     schema.Slug,
					"schemaVersion":  schema.Version,
					"data":           sampleData,
					"repairsApplied": []string{},
					"pii": map[string]any{
						"maskedCount":   piiFieldCount,
						"restoredCount": piiFieldCount,
					},
					"usage": map[string]any{
						"plan":             "pro",
						"dailyLimit":       500,
						"creditsRemaining": 499,
						"lastInputTokens":  64,
						"maxInputTokens":   8000,
						"timeoutBudgetMs":  18000,
					},
				},
			},
		},
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(doc)
	return strings.TrimRight(buf.String(), "\n")
}

// GenerateSSAJavaScript builds Bubble Plugin Editor v4 Server-Side Action Node.js code.
func GenerateSSAJavaScript(schema repair.SchemaSpec, baseURL string) string {
	endpoint := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if endpoint == "" {
		endpoint = "https://your-bubble-ai-kit.vercel.app"
	}

	return fmt.Sprintf(`async function(properties, context) {
  // Bubble Plugin Editor v4 Server-Side Action for schema: %s (v%d)
  const baseUrl = (properties.endpoint_url || "%s").replace(/\/+$/, "");
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 22000);

  try {
    const headers = {
      "Content-Type": "application/json",
      "X-Bubble-App-Id": properties.bubble_app_id || "bubble-app",
      "X-Bubble-User-Id": properties.bubble_user_id || "anonymous",
      "X-User-Plan": properties.user_plan || "free"
    };
    if (properties.api_key) {
      headers["X-Api-Key"] = properties.api_key;
    }

    const response = await fetch(baseUrl + "/api/execute", {
      method: "POST",
      headers,
      signal: controller.signal,
      body: JSON.stringify({
        schemaSlug: properties.schema_slug || "%s",
        prompt: properties.prompt || "",
        restorePii: properties.restore_pii !== false
      })
    });

    const payload = await response.json();
    return {
      ok: Boolean(payload.ok),
      data_json: payload.data ? JSON.stringify(payload.data) : "{}",
      repairs_count: Array.isArray(payload.repairsApplied) ? payload.repairsApplied.length : 0,
      pii_masked_count: payload.pii ? Number(payload.pii.maskedCount || 0) : 0,
      credits_remaining: payload.usage ? Number(payload.usage.creditsRemaining || 0) : 0,
      error_code: payload.errorCode || "",
      error_message: payload.errorMessage || ""
    };
  } catch (err) {
    return {
      ok: false,
      data_json: "{}",
      repairs_count: 0,
      pii_masked_count: 0,
      credits_remaining: 0,
      error_code: err.name === "AbortError" ? "BUBBLE_BUDGET_ABORT" : "PROXY_NETWORK_ERROR",
      error_message: err.message || "Request failed"
    };
  } finally {
    clearTimeout(timer);
  }
}
`, schema.Slug, schema.Version, endpoint, schema.Slug)
}
