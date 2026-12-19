<p align="center">
  <img src="docs/images/logo.png?raw=true" alt="bubble-ai-kit Logo" width="130" style="border-radius: 24px;" />
</p>

<h1 align="center">bubble-ai-kit</h1>

<p align="center">
  <strong>Production AI runtime gateway, deterministic JSON schema auto-repair proxy, reversible PII vault, per-user credit metering, and Bubble.io API Connector / Server-Side Action generator.</strong>
</p>

<p align="center">
  <a href="https://bubble-ai-kit.vercel.app"><img src="https://img.shields.io/badge/Live%20Studio-bubble--ai--kit.vercel.app-0D47FF?style=for-the-badge" alt="Live Studio on Vercel" /></a>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.25%2B-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.25+" />
  <img src="https://img.shields.io/badge/Bubble.io-Plugin%20v4%20%26%20API%20Connector-0D47FF?style=flat-square" alt="Bubble.io" />
  <img src="https://img.shields.io/badge/Supabase-Postgres%20RLS-3ECF8E?style=flat-square&logo=supabase&logoColor=white" alt="Supabase Postgres" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-yellow?style=flat-square" alt="MIT License" /></a>
</p>

## Live Demo

<p align="center">
  <img src="docs/images/bubble-ai-kit_demo.gif?raw=true" alt="bubble-ai-kit live workflow demo" width="880" />
</p>

## Why this exists

Bubble's native API Connector and Server-Side Actions fail in production when an upstream LLM wraps JSON in markdown fences, emits trailing commas or comments, formats a number as a string (`"$2,480.00"` or `"2.480,50"`), returns `null` for a `list of texts`, sends unmasked customer PII to third-party models, hangs past Bubble's 30-second execution limit, or lets free-tier users consume unbounded tokens.

`bubble-ai-kit` sits between Bubble.io and upstream models (`Gemini`, `OpenAI`, `Anthropic`) with a deterministic Go proxy and a live Schema Designer and Repair Lab.

## Ecosystem positioning (0% overlap)

`bubble-ai-kit` fills a distinct runtime gap alongside companion Bubble and guardrail repositories:

- [bubble-io-dev-studio](https://github.com/alexandrmotologa/bubble-io-dev-studio), [bubble-io-cli](https://github.com/alexandrmotologa/bubble-io-cli), [bubble-io-ai-translator](https://github.com/alexandrmotologa/bubble-io-ai-translator), [bubble-io-dead-code-detector](https://github.com/alexandrmotologa/bubble-io-dead-code-detector), [bubble-io-visual-tester](https://github.com/alexandrmotologa/bubble-io-visual-tester): Design-time developer tools for inspecting, backing up, translating, dead-code-scanning, or visually regression-testing `.bubble` editor applications.
- [n8n-nodes-guardrails](https://github.com/alexandrmotologa/n8n-nodes-guardrails): Community node package built strictly for n8n workflows rather than Bubble.io API Connector or Bubble Plugin v4 Server-Side Actions.
- [schemadoctor](https://github.com/alexandrmotologa/schemadoctor), [llmmeter](https://github.com/alexandrmotologa/llmmeter), [maskforge](https://github.com/alexandrmotologa/maskforge): General-purpose infrastructure tools (streaming SLM JSON proxy, multi-provider FinOps cost proxy, and PostgreSQL/MySQL dump anonymizer).
- `bubble-ai-kit`: Targets Bubble.io's production runtime contract specifically: Bubble-typed schema repair (`text`, `number`, `yes/no`, `list of texts`, `enum`), an `18s` context deadline under Bubble's 30-second limit, atomic per-`X-Bubble-User-Id` plan quotas (`free`, `pro`, `enterprise`), field-controlled reversible PII masking, anti-SSRF Bubble Backend Workflow callbacks, and 1-click export of Bubble API Connector JSON and Plugin v4 Server-Side Action JS.

## Core capabilities

- **Deterministic JSON auto-repair (`pkg/repair`)**: Extracts balanced JSON from prose and markdown fences, skips invalid earlier `{...}` prose fragments, strips `//` and `/* */` comments, normalizes smart quotes, trailing commas, unescaped newlines, and Python/JS literals (`None`, `True`, `False`, `NaN`), parses European and Anglo-Saxon numbers (`"2.480,50"` to `2480.5`, `"$45"` to `45`), coerces safe Bubble primitives, logs `repairsApplied[]`, and returns `SCHEMA_REQUIRED_FIELD_MISSING` if a required field is absent.
- **Field-controlled reversible PII vault (`pkg/pii`)**: Activates when at least one schema field enables `piiMask`, replacing emails, E.164 phone numbers, mod-97 validated IBANs, and Luhn-validated card numbers with session tokens (`__PII_EMAIL_1__`, `__PII_IBAN_1__`) before inference, then restoring them in the Bubble payload when `restorePii` is true.
- **Atomic plan metering and timeout guard (`pkg/metering`, `pkg/store`)**: Enforces daily UTC limits (`free`: 25 req/day and 2,000 input tokens, `pro`: 500 req/day and 8,000 input tokens, `enterprise`: 5,000 req/day and 32,000 input tokens) atomically via Supabase Postgres RPCs (`bubblekit_consume_quota`, `bubblekit_check_rate_limit`) and cancels stalled upstream calls at `18,000 ms` with deterministic fallback.
- **Security and anti-SSRF callbacks (`pkg/security`, `api/webhooks.go`)**: Enforces a 64 KB request ceiling, up to 25 schema fields, constant-time API key verification (`subtle.ConstantTimeCompare`), dial-time IP validation and redirect blocking (`SafeHTTPClient`) against loopback, private, and cloud metadata IPs, and optional HMAC-SHA256 signing (`X-BubbleKit-Signature`).
- **1-click Bubble artifacts (`pkg/exporter`, `bubble-plugins/`)**: Generates ready-to-paste `server-side-action.js` for Bubble Plugin Editor v4 and `api-connector-export.json` for Bubble API Connector, including live preview export from unsaved editor drafts.

## Screenshots

<table>
  <tr>
    <td><img src="docs/images/bubble-ai-kit_studio.png?raw=true" alt="LeadQualification PII Vault and JSON Auto-Repair" /></td>
    <td><img src="docs/images/bubble-ai-kit_repair_lab.png?raw=true" alt="InvoiceExtract IBAN Redaction and Type Coercion" /></td>
  </tr>
  <tr>
    <td><img src="docs/images/bubble-ai-kit_export_modal.png?raw=true" alt="1-Click Bubble API Connector and SSA Export Modal" /></td>
    <td><img src="docs/images/bubble-ai-kit_mobile.png?raw=true" alt="Responsive Mobile Schema Designer View" /></td>
  </tr>
</table>

## Project structure

```text
bubble-ai-kit/
├── api/                    # Vercel Go Serverless Functions (health, execute, schemas, webhooks)
├── cmd/proxy/              # Standalone self-hosted Go HTTP server + static UI
├── pkg/
│   ├── ai/                 # Gemini, OpenAI, Anthropic adapters + deterministic fallback
│   ├── app/                # Shared HTTP router, handlers, and middleware
│   ├── exporter/           # Bubble API Connector JSON & Plugin v4 SSA JS generators
│   ├── metering/           # Plan quotas, token estimates, and 18s context deadline
│   ├── pii/                # Reversible PII detection, checksum validation, and restoration
│   ├── repair/             # Deterministic JSON extractor, fixer, and Bubble type coercer
│   ├── security/           # Body limits, constant-time auth, SafeHTTPClient anti-SSRF, HMAC
│   └── store/              # Supabase PostgREST + atomic RPC client and memory fallback
├── bubble-plugins/         # Static Bubble SSA JS and API Connector export templates
├── public/                 # Live 2-pane Schema Designer, Repair Lab & Export Studio
├── docs/                   # Architecture, Bubble integration guide, SQL schema, and images
├── go.mod
├── vercel.json
├── Dockerfile
└── .env.example
```

## Local development

```bash
cp .env.example .env
go test -count=1 ./...
go vet ./...
go run ./cmd/proxy
```

The standalone server listens on `http://localhost:8080` by default (configurable via `PORT`).

## Documentation

- [Architecture](docs/ARCHITECTURE.md)
- [Bubble.io Integration Guide](docs/BUBBLE_INTEGRATION.md)
- [Supabase Postgres Schema](docs/supabase_schema.sql)
- [Master Plan](MASTER_PLAN.md)

## License

[MIT](LICENSE)
