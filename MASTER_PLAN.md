# `bubble-ai-kit`: Architecture, Engineering and Vercel Deployment Master Plan

> Production AI runtime gateway, strict JSON-Schema auto-repair proxy, per-user credit metering, and Bubble.io Plugin/API Connector Blueprint Studio.
> Target positioning: Senior Bubble.io & AI Product Architect, Low-Code Automation Systems Engineer, Go & Node.js Developer.
> Deployment model: **Live on Vercel** (Go Serverless Runtime Proxy endpoints + Interactive Plugin & Schema Testing Studio backed by Supabase Postgres) AND standalone **Go 1.27 binary + Bubble.io Server-Side Action JS plugin files** (`bubble-plugins/`).

## 1. Executive Summary and Strategic Positioning

### 1.1 Real-World Business Problem
Bubble's official MCP (`mcp.bubble.io/mcp`) helps developers *build* Bubble pages, workflows, and schemas during development, but does not govern live end-user AI traffic in production. When Bubble SaaS apps call OpenAI, Claude, or Gemini directly through the native API Connector or Server-Side Actions, founders hit four costly production failures:
1. **API Connector schema crashes:** If an LLM wraps JSON in markdown fences, omits a required key, or returns a string instead of a numeric array, Bubble's typed API response parser breaks the workflow silently.
2. **Bubble 30-second timeout & single-vendor lock:** Long prompts or upstream provider 429/502 errors fail user actions instead of falling back cleanly within Bubble's workflow budget (`< 20s`).
3. **Unmetered token bills per Bubble user plan:** Free-tier Bubble users trigger expensive GPT/Claude calls infinitely unless the founder builds custom credit tracking, model-tier routing, and hard daily limits outside Bubble's UI.
4. **Raw PII sent to external models:** Customer names, emails, IBANs, and phone numbers stored in Bubble Data Types leave unfiltered in API Connector bodies.

### 1.2 Ecosystem Positioning (0% Overlap)
Comparison against companion Bubble, guardrail, and proxy repositories confirms zero functional duplication:
- [bubble-io-dev-studio](https://github.com/alexandrmotologa/bubble-io-dev-studio), [bubble-io-cli](https://github.com/alexandrmotologa/bubble-io-cli), [bubble-io-ai-translator](https://github.com/alexandrmotologa/bubble-io-ai-translator), [bubble-io-dead-code-detector](https://github.com/alexandrmotologa/bubble-io-dead-code-detector), [bubble-io-visual-tester](https://github.com/alexandrmotologa/bubble-io-visual-tester): All 5 are **design-time developer utilities** for inspecting, backing up, translating, dead-code-scanning, or visually regression-testing `.bubble` editor apps.
- [n8n-nodes-guardrails](https://github.com/alexandrmotologa/n8n-nodes-guardrails): Custom npm node package built strictly for **n8n** workflows, not Bubble.io API Connector or Bubble Plugin v4 Server-Side Actions.
- [schemadoctor](https://github.com/alexandrmotologa/schemadoctor), [llmmeter](https://github.com/alexandrmotologa/llmmeter), [maskforge](https://github.com/alexandrmotologa/maskforge): Generic infrastructure tools (generic streaming SSE JSON AST proxy for local SLMs, FinOps cost attribution/margin analyzer, and PostgreSQL/MySQL dump anonymizer).
- `bubble-ai-kit` (this project): A **production AI runtime gateway built specifically for Bubble.io and Low-Code SaaS apps**. It sits between Bubble's API Connector / Server-Side Actions and LLM providers (`Gemini`, `OpenAI`, `Claude`) with Bubble-typed JSON Schema validation and deterministic auto-repair (`text`, `number`, `yes/no`, `list of texts`), reversible PII vaulting before inference, plan-aware credit and rate metering (`free`, `pro`, `enterprise`) keyed by `X-Bubble-App-Id` and `X-Bubble-User-Id`, provider failover under Bubble's 30s timeout (`18s` deadline), anti-SSRF Bubble Backend Workflow callbacks, and a 1-click **Bubble API Connector + Server-Side Plugin Code Exporter**.

### 1.3 Portfolio, GitHub and LinkedIn Positioning
- GitHub metadata coupling (12 topics across 4 dimensions):
  - Primary Domain: `bubble-io`, `low-code-ai`, `ai-gateway`, `saas-infrastructure`
  - Protocols / Formats: `json-schema`, `server-sent-events`, `rest-api`, `openapi`
  - Engineering Patterns: `schema-auto-repair`, `pii-redaction`, `rate-limiting`
  - Stack / Category: `go`, `nodejs`, `supabase`
- 90-second demo hook: Define a Bubble Data Output Schema (`LeadQualification` or `InvoiceExtract`), simulate an intentionally broken raw LLM response (markdown-wrapped, trailing comma, unmasked email/phone PII), watch **bubble-ai-kit** mask PII before dispatch, repair the JSON deterministically to pass strict Bubble API Connector types (`0` crashes), debit exact credits for a `Free` vs. `Pro` Bubble `user_id`, and copy the ready-to-import **Bubble API Connector JSON + Server-Side Action JS** directly.

## 2. System Architecture

```
+-----------------------------------------------------------------------+
|         Bubble.io Runtime Caller (API Connector / SSA Plugin)         |
|   Headers: X-Bubble-App-Id, X-Bubble-User-Id, X-User-Plan (free/pro)  |
+-----------------------------------------------------------------------+
                                   |
                                   v
+-----------------------------------------------------------------------+
|             Go 1.27 Runtime AI Proxy (api/*.go / cmd/proxy)           |
|                                                                       |
|  +-----------------------------+     +-----------------------------+  |
|  | Tenant Credit & Tier Gate   |---->| Reversible PII Masker       |  |
|  | - Plan budget (Free/Pro/Ent)|     | - Masks emails, phones,     |  |
|  | - Enforces < 20s deadline   |     |   IBANs -> [EMAIL_1]        |  |
|  |   before Bubble 30s timeout |     | - Unmasks cleanly on return |  |
|  +-----------------------------+     +-----------------------------+  |
|                                                    |                  |
|                                                    v                  |
|  +-----------------------------------------------------------------+  |
|  |   Multi-Provider Failover + Deterministic JSON Auto-Repair      |  |
|  |  - Primary LLM -> Fallback LLM -> Deterministic local parser    |  |
|  |  - Strips code fences, fixes trailing commas/types vs Schema    |  |
|  +-----------------------------------------------------------------+  |
+-------------------------------------|---------------------------------+
                                      |
             +------------------------+------------------------+
             v                                                 v
+-------------------------------+         +-----------------------------+
|  Supabase Postgres (RLS)      |         |  Interactive Studio & Export|
|  - bubblekit_schemas,         |         |  - Live API Connector Test  |
|    tenant_usage, logs,        |         |  - Malformed JSON Repair Lab|
|    rate_limits                |         |  - Export Bubble SSA Plugin |
+-------------------------------+         +-----------------------------+
```

## 3. Domain, Algorithmic and Security Rules

### 3.1 Deterministic JSON Schema Enforcer & Auto-Repair
Bubble's API Connector fails whenever JSON fields change type (`"42"` instead of `42`, `null` where `list` is expected, trailing commas, or ```` ```json ```` markdown wrappers):
- **Repair Pipeline (100% deterministic in Go):**
  1. Extract first balanced `{...}` object / `[...]` array stripping markdown fences, prose preambles, and trailing explanations.
  2. Normalize smart quotes (`“...”`, `‘...’`), replace Python/JS literals (`None` -> `null`, `True`/`False` -> `true`/`false`, `NaN`/`Infinity` -> `null`), escape raw control newlines inside JSON strings, and strip trailing commas before `}` / `]`.
  3. Validate against declared target Bubble schema (`text`, `number`, `yes/no` boolean, `list of texts`, `enum`); coerce safe primitives (`"150.00"` -> `150`, `"yes"`/`"true"` -> `true`, scalar string -> single-element `string[]`, missing optional array -> `[]`) and log every repair delta (`repairsApplied[]`) transparently.
  4. Never silently fabricate missing `required` fields: return structured `{ ok: false, errorCode: "SCHEMA_REQUIRED_FIELD_MISSING", field }` compatible with Bubble's *"Include errors in response and allow workflow actions to continue"* toggle.

### 3.2 Tenant Plan Credit Metering & Timeout Guard
- Plans configured deterministically:
  - `free`: `25` requests/day, max `2,000` input tokens, routed to fast tier (`deterministic` or `gemini-2.5-flash`).
  - `pro`: `500` requests/day, max `8,000` input tokens, failover enabled.
  - `enterprise`: `5,000` requests/day, max `32,000` input tokens, BYOK key routing + audit trail retention.
- Daily UTC window per `(app_id, user_id)` with atomic increment and remaining-credit reporting in response headers and JSON `usage` block.
- **Bubble Timeout Budget (`18,000 ms` default):** Context deadline cancels hung LLM calls cleanly at `18s` (before Bubble's hard `30s` Server-Side Action / API Connector timeout) and triggers deterministic local fallback or structured retry guidance.

### 3.3 Reversible PII Vault & Bubble Plugin Artifacts (`bubble-plugins/`)
- Masks emails, international phones (`E.164`), IBANs (validated via ISO 7064 mod-97 checksum), and payment card numbers (validated via Luhn checksum) deterministically before outbound LLM call using session-scoped tokens (`__PII_EMAIL_1__`, `__PII_PHONE_1__`, `__PII_IBAN_1__`, `__PII_CARD_1__`), then restores values across nested JSON string and string-array fields (when `restorePii` is enabled) in the final Bubble-compatible JSON response.
- Ships real, ready-to-paste **Bubble.io Plugin Element / Server-Side Action JS (`server-side-action.js`)** and **API Connector Initialization JSON (`api-connector-export.json`)** using standard Node.js `fetch` compatible with Bubble's Plugin Editor v4.

### 3.4 Security & Anti-Abuse Guardrails
- Request body capped at `64 KB` (`http.MaxBytesReader`); schema max `25` fields; per-IP and per-tenant burst rate limiting stored in Supabase (`bubblekit_rate_limits`).
- Constant-time API key / tenant token verification (`subtle.ConstantTimeCompare` in Go) when `BUBBLEKIT_API_KEY` is configured.
- Anti-SSRF protection on optional Bubble Backend Workflow callback URLs: enforces `https://`, resolves DNS, rejects loopback (`127.0.0.0/8`, `::1`), RFC1918 private networks, link-local / cloud metadata (`169.254.0.0/16`), and signs outbound callbacks with HMAC-SHA256 (`X-BubbleKit-Signature`) when a signing secret is set.

## 4. Core Workflows, Human Gates and Visual Identity

### 4.1 Differentiated Visual Identity (Anti-Template Rule)
- **Design Genre & Palette:** *No-Code Builder Blueprint & API Inspector* inspired by crisp technical canvas grids: Studio Snow (`#FFFFFF`) over `#F8FAFC` subtle dot-grid background, Bubble Electric Royal (`#0D47FF`), Terminal Emerald (`#059669`), Schema Repair Violet (`#7C3AED`), and Charcoal Ink (`#0F172A`), using `Plus Jakarta Sans` + `JetBrains Mono` (`tabular-nums`).
- **Distinct Home (`/`) Architecture:** Avoids a generic KPI-card-plus-table dashboard. Opens into a **2-Pane Live Bubble Schema & Runtime Simulator**:
  - Left pane: Interactive Bubble Schema Designer (`Field Name`, `Bubble Type`, `Required`, `PII Mask` toggle) + Tenant Plan selector (`Free | Pro | Enterprise`) + Malformed LLM Output Fault-Injection toggle.
  - Right pane: Live 4-stage pipeline inspector (**Plan Quota Check -> PII Mask Diff -> Repaired Bubble-Safe JSON -> Credit Ledger**) + **1-Click Copy `API Connector JSON` & `Server-Side Action JS`** drawer.
- **Human-in-the-Loop Gate:** Any repaired JSON field or PII-redacted run surfaces explicit operator/developer diff review before promoting schema updates to production (`Publish Schema v1.x`).

## 5. UX, Accessibility and Persistence

- **Language:** Clean English-only UI (`EN`).
- **Responsive & WCAG 2.1 AA:** Verified on Vercel live across `320px` to `1920px` (`0` overflow, `white-space: nowrap; flex-shrink: 0` on controls) + `accesslumens` (`0` Critical/Serious issues).
- **Supabase Persistence:** Isolated `bubblekit_*` tables in Supabase Postgres with RLS + per-session workspace state.
- **Deployment & Media:** Deploy live on Vercel (Go serverless endpoints + compact web studio) with real desktop/mobile screenshots and demo GIF (`docs/images/bubble-ai-kit_demo.gif`).

## 6. Directory Structure

```text
bubble-ai-kit/
├── api/                                     # Vercel Go 1.27 Serverless Functions
│   ├── health.go
│   ├── execute.go                           # Main AI proxy + PII mask + schema repair + metering
│   ├── schemas.go                           # CRUD for schemas & API Connector export
│   └── webhooks.go                          # Anti-SSRF Bubble Backend Workflow callback
├── cmd/proxy/main.go                        # Standalone self-hosted Go HTTP proxy + static UI
├── internal/
│   ├── repair/                              # Deterministic JSON extractor, fixer & Bubble type validator
│   ├── pii/                                 # Reversible PII vault (email, phone, IBAN)
│   ├── ai/                                  # Gemini/OpenAI/Anthropic + deterministic mock-free fallback
│   ├── metering/                            # Plan quotas, credit math & < 20s context deadline
│   ├── security/                            # Constant-time auth, anti-SSRF, per-IP rate limits
│   └── store/                               # Supabase PostgREST (`bubblekit_*`) + in-memory fallback
├── bubble-plugins/
│   ├── server-side-action.js                # Ready-to-use Bubble Plugin v4 Node.js SSA code
│   └── api-connector-export.json            # Importable API Connector call definitions
├── public/                                  # Lightweight Schema Designer, Repair Lab & Export UI
├── docs/
│   ├── ARCHITECTURE.md
│   ├── BUBBLE_INTEGRATION.md
│   ├── supabase_schema.sql
│   └── images/
├── go.mod
├── vercel.json
├── Dockerfile
├── .env.example
├── LICENSE
├── README.md
└── MASTER_PLAN.md
```

## 7. Implementation and Verification Roadmap

1. **Phase 1: Go 1.27 Core Engine (`internal/repair/`, `internal/pii/`, `internal/metering/`, `internal/security/`)**
   - Build deterministic JSON repair engine, Bubble type coercion, reversible PII vault, plan credit rules, anti-SSRF validator, and comprehensive `go test ./...` coverage.
2. **Phase 2: Vercel Go Serverless & Standalone Proxy (`api/`, `cmd/proxy/`, `internal/store/`)**
   - Wire Go handlers (`/api/health`, `/api/execute`, `/api/schemas`), Supabase `bubblekit_*` persistence, rate limiting, and real `bubble-plugins/` JS + JSON export generators.
3. **Phase 3: Schema Designer & Repair Lab UI (`public/`)**
   - Build interactive Bubble schema editor, fault-injection repair viewer, PII diff inspector, credit usage telemetry, and 1-click Bubble export modals.
4. **Phase 4: Live Vercel Audit, Branding, Media & Portfolio Sync**
   - Run `go test ./...`, deploy live to Vercel, verify live schema repair + Bubble export E2E, run Playwright 6-viewport responsive check + `accesslumens`, and capture logo/screenshots/demo GIF (`docs/images/bubble-ai-kit_demo.gif`).
