# Architecture

`bubble-ai-kit` sits between a Bubble.io application (calling via the Bubble API Connector or a Plugin Editor v4 Server-Side Action) and upstream LLM providers (Gemini, OpenAI, Anthropic).

## Request Lifecycle

1. **Ingress and Guardrails (`internal/security`)**
   - Enforces a 64 KB body ceiling via `http.MaxBytesReader`.
   - Applies constant-time verification (`subtle.ConstantTimeCompare`) against `BUBBLEKIT_API_KEY` when configured.
   - Enforces per-IP and per-tenant burst limits backed by `bubblekit_rate_limits` in Supabase Postgres (with an in-memory store fallback when running locally without database credentials).
2. **Tenant Plan Metering (`internal/metering`)**
   - Extracts `X-Bubble-App-Id`, `X-Bubble-User-Id`, and `X-User-Plan` (`free`, `pro`, `enterprise`).
   - Checks the user's daily UTC request cap (`free`: 25/day and 2,000 input tokens; `pro`: 500/day and 8,000 input tokens; `enterprise`: 5,000/day and 32,000 input tokens).
   - Attaches an `18,000 ms` context deadline (`BUBBLEKIT_TIMEOUT_MS`) so calls resolve or fail over before Bubble's 30-second execution limit.
3. **Reversible PII Vault (`internal/pii`)**
   - Scans prompt text and optional context payloads for emails, international E.164 phone numbers, ISO 7064 mod-97 validated IBANs, and Luhn-validated card sequences.
   - Replaces matches with deterministic placeholders (`__PII_EMAIL_1__`, `__PII_PHONE_1__`, `__PII_IBAN_1__`, `__PII_CARD_1__`) before dispatch to the LLM provider.
   - Restores masked tokens inside string and string-array fields of the repaired JSON output when `restorePii` is enabled.
4. **Provider Execution and Failover (`internal/ai`)**
   - Routes to Gemini, OpenAI, or Anthropic when API keys are configured (or BYOK headers on `enterprise`).
   - Falls back deterministically to a schema-aware local extractor when upstream keys are absent or a provider fails inside the timeout budget.
   - Supports fault injection (`faultMode`) in the sandbox so developers can verify how broken LLM output is repaired.
5. **Deterministic JSON Auto-Repair (`internal/repair`)**
   - Extracts the first balanced JSON object or array after stripping markdown fences and prose preambles.
   - Normalizes smart quotes, Python/JS literals (`None`, `True`, `False`, `NaN`, `Infinity`), unescaped string newlines, and trailing commas.
   - Validates and coerces values against Bubble API Connector types (`text`, `number`, `yes/no`, `list of texts`, `enum`) and records every coercion in `repairsApplied[]`.
   - Returns structured `SCHEMA_REQUIRED_FIELD_MISSING` errors when a required field cannot be recovered, matching Bubble's *"Include errors in response and allow workflow actions to continue"* toggle.
6. **Bubble Backend Workflow Callbacks (`api/webhooks.go`)**
   - Validates optional callback URLs against an anti-SSRF resolver (HTTPS required, DNS resolved, loopback/RFC1918/link-local blocked).
   - Signs outbound JSON payloads with HMAC-SHA256 (`X-BubbleKit-Signature`) when `BUBBLEKIT_WEBHOOK_SECRET` is configured.
