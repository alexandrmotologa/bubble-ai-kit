package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alexandrmotologa/bubble-ai-kit/pkg/store"
)

func newTestMux() http.Handler {
	srv := NewServer(store.NewMemoryStore())
	srv.LookupIP = func(_ context.Context, host string) ([]net.IPAddr, error) {
		if host == "app.bubble.io" {
			return []net.IPAddr{{IP: net.ParseIP("104.18.12.34")}}, nil
		}
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)
	return mux
}

func TestExecutePipelineAndPIIRestore(t *testing.T) {
	h := newTestMux()

	body := map[string]any{
		"schemaSlug": "lead-qualification",
		"prompt":     "Elena Rostova (elena@acme.io, +40 721 555 123) requested 60 seats on enterprise for manual workflow bottlenecks.",
		"provider":   "deterministic",
		"faultMode":  "markdown_and_commas",
		"restorePii": true,
	}
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/execute", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Bubble-App-Id", "crm-test")
	req.Header.Set("X-Bubble-User-Id", "u_1")
	req.Header.Set("X-User-Plan", "pro")
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json response: %v", err)
	}
	if resp["ok"] != true {
		t.Fatalf("expected ok=true, got %+v", resp)
	}
	data := resp["data"].(map[string]any)
	if data["work_email"] != "elena@acme.io" {
		t.Fatalf("expected restored email, got %v", data["work_email"])
	}
	piiObj := resp["pii"].(map[string]any)
	if piiObj["maskedCount"].(float64) < 2 {
		t.Fatalf("expected masked PII count >= 2, got %+v", piiObj)
	}
	repairs := resp["repairsApplied"].([]any)
	if len(repairs) == 0 {
		t.Fatalf("expected repairsApplied to be non-empty under markdown_and_commas faultMode")
	}
}

func TestWebhookSSRFRejection(t *testing.T) {
	h := newTestMux()

	req := httptest.NewRequest(http.MethodPost, "/api/webhooks", bytes.NewBufferString(`{"callbackUrl":"https://127.0.0.1/api/1.1/wf/test","dryRun":true}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 SSRF block, got %d: %s", rec.Code, rec.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/webhooks", bytes.NewBufferString(`{"callbackUrl":"https://app.bubble.io/api/1.1/wf/test","dryRun":true}`))
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid Bubble URL, got %d: %s", rec2.Code, rec2.Body.String())
	}
}

func TestFieldLevelPIIToggleAndPreviewExport(t *testing.T) {
	h := newTestMux()

	// Schema with piiMask: false on every field should bypass PII masking.
	execBody := `{
		"schema": {
			"slug": "no-pii-contract",
			"name": "NoPIIContract",
			"fields": [
				{"name": "contact_name", "bubbleType": "text", "required": true, "piiMask": false},
				{"name": "work_email", "bubbleType": "text", "required": true, "piiMask": false}
			]
		},
		"prompt": "Elena Rostova (elena@acme.io)",
		"provider": "deterministic",
		"faultMode": "none"
	}`
	req := httptest.NewRequest(http.MethodPost, "/api/execute", bytes.NewBufferString(execBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	piiObj := resp["pii"].(map[string]any)
	if piiObj["maskedCount"].(float64) != 0 {
		t.Fatalf("expected maskedCount 0 when all fields have piiMask=false, got %v", piiObj["maskedCount"])
	}

	// Preview export should include custom field without saving to DB.
	prevBody := `{
		"action": "preview",
		"schema": {
			"slug": "unsaved-preview",
			"name": "UnsavedPreview",
			"fields": [
				{"name": "invoice_total", "bubbleType": "number", "required": true, "piiMask": false}
			]
		}
	}`
	reqPrev := httptest.NewRequest(http.MethodPost, "/api/schemas", bytes.NewBufferString(prevBody))
	reqPrev.Header.Set("Content-Type", "application/json")
	recPrev := httptest.NewRecorder()
	h.ServeHTTP(recPrev, reqPrev)
	if recPrev.Code != http.StatusOK {
		t.Fatalf("expected 200 for preview export, got %d: %s", recPrev.Code, recPrev.Body.String())
	}
	var prevResp map[string]any
	_ = json.Unmarshal(recPrev.Body.Bytes(), &prevResp)
	if !bytes.Contains([]byte(prevResp["apiConnectorJson"].(string)), []byte("invoice_total")) {
		t.Fatalf("expected invoice_total in preview apiConnectorJson")
	}
}
