# Architecture

`bubble-ai-kit` sits between a Bubble.io application (calling via the Bubble API Connector or a Plugin Editor v4 Server-Side Action) and upstream LLM providers (Gemini, OpenAI, Anthropic).

## Request Lifecycle

1. **Ingress and Guardrails (`pkg/security`)**
   - Enforces a 64 KB body ceiling via `http.MaxBytesReader`.
   - Applies constant-time verification (`subtle.ConstantTimeCompare`) against `BUBBLEKIT_API_KEY` when configured.
   - Enforces per-IP burst limits atomically via the `public.bubblekit_check_rate_limit` Postgres RPC backed by `bubblekit_rate_limits` (with an in-memory fallback when running without database credentials).
2. **Tenant Plan Metering (`pkg/metering`, `pkg/store`)**
   - Extracts `X-Bubble-App-Id`, `X-Bubble-User-Id`, and `X-User-Plan` (`free`, `pro`, `enterprise`).
   - Atomically checks and increments the user's daily UTC request and token counters via `public.bubblekit_consume_quota` (`free`: 25/day and 2,000 input tokens; `pro`: 500/day and 8,000 input tokens; `enterprise`: 5,000/day and 32,000 input tokens).
   - Attaches an `18,000 ms` context deadline (`BUBBLEKIT_TIMEOUT_MS`) so calls resolve or fail over before Bubble's 30-second execution limit.
3. **Field-Controlled Reversible PII Vault (`pkg/pii`)**
   - Activates when at least one field in the target schema enables `piiMask`.
   - Scans prompt text for emails, international E.164 phone numbers, ISO 7064 mod-97 validated IBANs, and Luhn-validated card sequences, replacing matches with deterministic tokens (`__PII_EMAIL_1__`, `__PII_PHONE_1__`, `__PII_IBAN_1__`, `__PII_CARD_1__`) before dispatch.
   - Restores masked tokens inside string and string-array fields of the repaired JSON output when `restorePii` is enabled.
4. **Provider Execution and Failover (`pkg/ai`)**
   - Routes to Gemini, OpenAI, or Anthropic when API keys are configured (or BYOK headers on `enterprise`).
   - Falls back deterministically to a schema-aware local extractor when upstream keys are absent or a provider fails inside the timeout budget.
   - Supports fault injection (`faultMode`) in the sandbox so developers can verify how broken LLM output is repaired.
5. **Deterministic JSON Auto-Repair (`pkg/repair`)**
   - Extracts balanced JSON objects after stripping markdown fences and skipping non-JSON `{...}` prose snippets.
   - Strips `//` and `/* */` comments outside string literals, normalizes smart quotes, Python/JS literals (`None`, `True`, `False`, `NaN`, `Infinity`), unescaped string newlines, and trailing commas.
   - Parses both European (`"2.480,50"`) and Anglo-Saxon (`"1,250.00"`) numeric strings, coerces Bubble API Connector types (`text`, `number`, `yes/no`, `list of texts`, `enum`), and records every change in `repairsApplied[]`.
   - Returns structured `SCHEMA_REQUIRED_FIELD_MISSING` errors when a required field cannot be recovered, matching Bubble's *"Include errors in response and allow workflow actions to continue"* toggle.
6. **Bubble Backend Workflow Callbacks (`api/webhooks.go`)**
   - Uses `security.SafeHTTPClient` to enforce `https://` on port 443, validate resolved IPs both before and at `DialContext` time (preventing DNS rebinding), and block redirects targeting loopback, RFC1918, or cloud metadata addresses.
   - Signs outbound JSON payloads with HMAC-SHA256 (`X-BubbleKit-Signature`) when `BUBBLEKIT_WEBHOOK_SECRET` is configured.
