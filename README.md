# bubble-ai-kit

Production AI runtime gateway, deterministic JSON schema auto-repair proxy, reversible PII vault, per-user credit metering, and Bubble.io API Connector / Server-Side Action generator.

## Why this exists

Bubble's native API Connector and Server-Side Actions break in production when an upstream LLM wraps JSON in markdown fences, emits trailing commas, swaps a number for a string, returns `null` for a `list of texts`, leaks raw customer PII to third-party models, hangs past Bubble's 30-second timeout, or lets free-tier users consume unbounded tokens.

`bubble-ai-kit` sits between Bubble.io and upstream models (`Gemini`, `OpenAI`, `Anthropic`) with a deterministic Go 1.27 proxy and an interactive Schema Designer and Repair Lab.

## Positioning in the `B:\workgit` ecosystem (0% overlap)

`bubble-ai-kit` fills a distinct runtime gap alongside existing Bubble and guardrail repositories in `B:\workgit`:

- `bubble-io-dev-studio`, `bubble-io-cli`, `bubble-io-ai-translator`, `bubble-io-dead-code-detector`, `bubble-io-visual-tester`: Design-time developer tools for inspecting, backing up, translating, scanning, or visually regression-testing `.bubble` editor applications.
- `n8n-nodes-guardrails`: Community node package built strictly for n8n workflows rather than Bubble.io API Connector or Bubble Plugin v4 Server-Side Actions.
- `schemadoctor`, `llmmeter`, `maskforge`: General-purpose infrastructure tools (streaming SLM JSON proxy, multi-provider FinOps cost proxy, and PostgreSQL/MySQL dump anonymizer).
- `bubble-ai-kit`: Targets Bubble.io's production runtime contract specifically: Bubble-typed schema repair (`text`, `number`, `yes/no`, `list of texts`), an `18s` context budget under Bubble's 30-second limit, per-`X-Bubble-User-Id` plan quotas (`free`, `pro`, `enterprise`), reversible PII masking, anti-SSRF Bubble Backend Workflow callbacks, and 1-click export of Bubble API Connector JSON and Plugin v4 Server-Side Action JS.

## Core capabilities

- **Deterministic JSON auto-repair (`internal/repair`)**: Extracts balanced JSON from prose and markdown fences, fixes smart quotes, trailing commas, unescaped newlines, and Python/JS literals (`None`, `True`, `False`, `NaN`), coerces safe Bubble primitives (`"150.00"` to `150`, scalar strings to single-item `list of texts`, `null` optional arrays to `[]`), logs `repairsApplied[]`, and returns `SCHEMA_REQUIRED_FIELD_MISSING` if a required field is absent.
- **Reversible PII vault (`internal/pii`)**: Masks emails, E.164 phone numbers, mod-97 validated IBANs, and Luhn-validated card numbers with session tokens (`__PII_EMAIL_1__`) before inference, then restores them in the final Bubble payload when requested.
- **Per-user plan metering and timeout guard (`internal/metering`)**: Enforces daily UTC limits (`free`: 25 req/day, `pro`: 500 req/day, `enterprise`: 5,000 req/day) per `(app_id, user_id)` and cancels stalled upstream calls at `18,000 ms` with deterministic fallback.
- **Security and anti-SSRF callbacks (`internal/security`, `api/webhooks.go`)**: Enforces a 64 KB request ceiling, up to 25 schema fields, constant-time API key verification (`subtle.ConstantTimeCompare`), per-IP/tenant rate limits in Supabase, DNS/IP anti-SSRF checks on Bubble Backend Workflow callbacks, and optional HMAC-SHA256 signing (`X-BubbleKit-Signature`).
- **1-click Bubble artifacts (`bubble-plugins/`)**: Generates ready-to-paste `server-side-action.js` for Bubble Plugin Editor v4 and `api-connector-export.json` for Bubble API Connector.

## Project structure

```text
bubble-ai-kit/
├── api/                    # Vercel Go Serverless Functions (health, execute, schemas, webhooks)
├── cmd/proxy/              # Standalone self-hosted Go HTTP server + static UI
├── internal/
│   ├── ai/                 # Gemini, OpenAI, Anthropic adapters + deterministic fallback
│   ├── app/                # Shared HTTP router, handlers, and middleware
│   ├── exporter/           # Bubble API Connector JSON & Plugin v4 SSA JS generators
│   ├── metering/           # Plan quotas, credit accounting, and 18s context deadline
│   ├── pii/                # Reversible PII detection, checksum validation, and restoration
│   ├── repair/             # Deterministic JSON extractor, fixer, and Bubble type coercer
│   ├── security/           # Body limits, constant-time auth, anti-SSRF, HMAC, rate limiting
│   └── store/              # Supabase PostgREST client + in-memory fallback store
├── bubble-plugins/         # Static Bubble SSA JS and API Connector export templates
├── public/                 # Live 2-pane Schema Designer, Repair Lab & Export Studio
├── docs/                   # Architecture, Bubble integration guide, and SQL schema
├── go.mod
├── vercel.json
├── Dockerfile
└── .env.example
```

## Local development

```bash
cp .env.example .env
go test ./...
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
