# Product Requirements Document (PRD): MockForge

**Document Status:** Draft v1.0  
**Product:** MockForge — Local TLS-Terminating MITM Proxy, Deterministic Record-Replay Engine & AI-Synthesized API Virtualizer  
**Target Platform:** macOS & Windows (Single Static Go `1.23+` Binary, Zero CGO)  
**License:** [MIT](../LICENSE)  

---

## Table of Contents

1. [Executive Summary & Product Vision](#1-executive-summary--product-vision)
2. [Problem Statement & Market Gap](#2-problem-statement--market-gap)
3. [Target Personas & Core User Journeys](#3-target-personas--core-user-journeys)
4. [Product Scope: Goals & Non-Goals](#4-product-scope-goals--non-goals)
5. [Functional Requirements (Phases 1–6)](#5-functional-requirements-phases-16)
6. [Non-Functional Requirements](#6-non-functional-requirements)
7. [CLI Specification & Configuration Schema](#7-cli-specification--configuration-schema)
8. [System Architecture & Tech Stack](#8-system-architecture--tech-stack)
9. [Engineering Risks & Mitigations](#9-engineering-risks--mitigations)
10. [Phased Delivery Roadmap & Verification Strategy](#10-phased-delivery-roadmap--verification-strategy)
11. [Success Metrics & Release Acceptance Criteria](#11-success-metrics--release-acceptance-criteria)

---

## 1. Executive Summary & Product Vision

**MockForge** is a network-layer API virtualization tool delivered as a single static Go binary (`1.23+`). Rather than requiring application teams to alter source code, swap SDK base URLs, inject `if (MOCK_MODE)` flags, or maintain brittle hand-written JSON fixtures, MockForge intercepts outbound HTTPS traffic from a scoped dev subprocess (`mockforge wrap -- <cmd>`), records live upstream API interactions once into Git-safe cassettes, replays them offline in under 2 milliseconds at `$0` cost, simulates stateful resources and cryptographically signed async webhooks, injects programmable network/API/webhook chaos, and uses an LLM strictly off the hot path on cache misses to synthesize missing endpoints and compile plain-English edge cases into deterministic local YAML rules.

### Core Design Pillars

| Pillar | Definition |
| :--- | :--- |
| **Zero-Code Network Interception** | Operates transparently at the HTTP/TLS layer via scoped subprocess environment injection (`mockforge wrap`) without modifying application code or polluting the global OS trust store. |
| **Deterministic Offline Replay** | Semantic request fingerprinting, secret scrubbing, and pure-Go SQLite indexing deliver `< 2 ms` offline replay across HTTP/1.1, HTTP/2, and Server-Sent Events (SSE). |
| **Stateful & Asynchronous Fidelity** | Tracks created resource IDs, status transitions (`created` → `authorized` → `captured`), pagination cursors, and fires HMAC-SHA256 signed async webhooks back to the local application. |
| **Programmable Chaos Engineering** | Supports fixed/jittered latency, deterministic `429`/`502`/`503` retry sequences, malformed payloads, mid-stream SSE/TCP drops, and duplicate/out-of-order webhooks. |
| **Off-Hot-Path "Cache-Once" AI** | Infers JSON Schemas from recorded traffic and invokes an LLM only once per cache miss or natural-language rule compilation; every subsequent request runs locally at zero latency and cost. |
| **Git-Friendly & Drift-Aware** | Strips live credentials before persisting readable YAML/JSON cassettes and verifies recorded contracts against live APIs via `mockforge verify`. |

---

## 2. Problem Statement & Market Gap

Modern full-stack and AI applications depend heavily on external paid, rate-limited, and asynchronous APIs (OpenAI/Gemini/Anthropic LLMs, Razorpay/Stripe, Twilio, Maps, OAuth providers). During local development, automated integration testing, and hackathons, teams hit four persistent failure modes:

1. **Direct API Burn & Rate Limits**: Every hot-reload or test loop against an LLM streaming endpoint, SMS/voice API, or search API consumes paid credits and triggers `429 Too Many Requests` quotas.
2. **Flaky or Offline Development**: Campus Wi-Fi drops, corporate VPN restrictions, or third-party sandbox downtime completely block local iteration.
3. **Painful Edge-Case Testing**: Reliably reproducing real failure modes—such as duplicate payment webhooks, out-of-order webhook events, a mid-stream SSE token disconnect, a partial capture failure, or a sudden 5-second upstream timeout—against live provider sandboxes is slow, manual, or impossible.
4. **Hand-Written Mocks Rot Fast**: Manually maintaining mock JSON fixtures takes significant developer time, misses authentic HTTP headers and error envelopes, and silently breaks whenever the upstream API evolves.

### Alternative Comparison

| Capability | Live Third-Party Sandboxes | Hand-Written JSON Mocks | Standard HTTP Recording Proxies | **MockForge** |
| :--- | :---: | :---: | :---: | :---: |
| Zero app code / URL changes | Yes | No (usually requires base URL override) | Partial (often requires global CA trust) | **Yes (`mockforge wrap`)** |
| Works 100% offline (`< 2 ms`) | No | Yes | Yes | **Yes** |
| Semantic matching (ignores timestamps/UUIDs) | N/A | Manual | Often byte-for-byte brittle | **Yes (`matcher/`)** |
| Token-accurate SSE timing & mid-stream drops | No | No | Rarely | **Yes** |
| Stateful IDs & signed async webhooks | Flaky / slow | Manual | No | **Yes (`state/` + `webhook/`)** |
| Automatic secret scrubbing for Git | N/A | Manual | Manual | **Yes (regex + entropy)** |
| AI cache-miss synthesis & NL scenarios | N/A | No | No | **Yes (cache-once, schema-validated)** |
| Live API schema drift detection | N/A | No | No | **Yes (`mockforge verify`)** |

---

## 3. Target Personas & Core User Journeys

### Target Personas

1. **AI & Full-Stack Application Developer**
   * *Needs*: Fast local UI iteration against streaming LLM APIs without burning API tokens or hitting rate limits, plus testing frontend recovery when an SSE stream drops mid-response.
2. **FinTech & SaaS Integrations Engineer**
   * *Needs*: Deterministic simulation of multi-step payment flows (`POST /v1/orders` → `GET /v1/orders/:id` → `capture`), valid HMAC-signed webhooks hitting `localhost:3000/webhooks/...`, duplicate delivery idempotency checks, and `429`/`503` retry testing.
3. **Hackathon / Remote Developer & CI Maintainer**
   * *Needs*: Portable, secret-scrubbed mock suites committed directly to Git so teammates and CI runners work offline with zero live credentials and can detect upstream schema changes before deployment.

### Primary End-to-End User Flow

```mermaid
flowchart LR
    A["1. Run mockforge init"] --> B["2. Run mockforge doctor"]
    B --> C["3. Configure allowlist & webhooks in mockforge.yaml"]
    C --> D["4. Launch app: mockforge wrap -- npm run dev"]
    D --> E["5. First run records & scrubs live traffic (Auto Mode)"]
    E --> F["6. Subsequent runs replay offline in < 2 ms at $0"]
    F --> G["7. Compile edge cases via mockforge scenario or TUI toggles"]
    G --> H["8. Commit scrubbed cassettes & run mockforge verify before release"]
```

---

## 4. Product Scope: Goals & Non-Goals

### In Scope (v1.0 Specification)

* Single static Go (`1.23+`) CLI & TUI binary targeting **macOS** and **Windows**.
* Per-process Root CA generation and scoped subprocess environment injection (`init`, `wrap`, `doctor`).
* TLS MITM proxy for allowlisted domains with raw TCP passthrough for all other domains; HTTP/1.1, HTTP/2, and SSE streaming support.
* Semantic request fingerprinting, deterministic secret scrubbing, Git-friendly YAML/JSON cassettes, and embedded pure-Go SQLite indexing.
* Offline replay (`record`, `replay`, `auto`), lightweight in-memory resource state tracking, and HMAC-SHA256 async webhook delivery.
* Declarative and hot-reloaded chaos injection (network, HTTP API, SSE stream, and webhook faults).
* Automatic structural JSON Schema inference, one-time LLM cache-miss synthesis validated via `jsonschema/v6`, and natural-language-to-YAML scenario compilation (`scenario`).
* Live-vs-cassette structural schema drift verification (`verify`) and an interactive Charmbracelet TUI.

### Non-Goals (Out of Scope for v1.0)

* **System-Wide Keychain / OS Trust Mutation by Default**: MockForge must not require root/admin installation of a global CA into the OS trust store for normal `mockforge wrap` workflows.
* **Live LLM in the Hot Request Path**: MockForge will never invoke an LLM on every replay hit; AI is strictly limited to cache misses and compile-time scenario generation.
* **Application SDK / Framework Plugins**: MockForge must remain language- and framework-agnostic at the network layer without requiring app code imports.
* **Non-HTTP Binary Protocol Virtualization**: Non-HTTPS raw TCP protocols (e.g., PostgreSQL wire protocol, raw gRPC over non-HTTP2-REST custom framing, or certificate-pinned desktop apps outside the allowlist) are passed through untouched rather than virtualized in v1.0.
* **Hosted Multi-Tenant Cloud SaaS**: MockForge v1.0 is a local-first CLI tool with Git-committable file artifacts.

---

## 5. Functional Requirements (Phases 1–6)

### 5.1 Phase 1: Scoped Local Root CA & Zero-Code TLS Interception (`ca/`, `proxy/`)

| ID | Requirement | Acceptance Criteria |
| :--- | :--- | :--- |
| **FR-1.1** | **Local Root CA Initialization (`mockforge init`)** | Generates an ECDSA P-256 Root CA keypair (`ca.crt`, `ca.key`) inside the user config directory (`~/.config/mockforge/` on macOS, equivalent app config dir on Windows). Private key file permissions MUST be restricted (`0600` on POSIX). Running `init` when a CA already exists does not silently overwrite without explicit confirmation/flag. |
| **FR-1.2** | **Scoped Process Wrapping (`mockforge wrap -- <cmd>`)** | Starts the local MITM proxy and spawns `<cmd>` in a subprocess with scoped environment variables injected: `HTTPS_PROXY`, `HTTP_PROXY` (optional/configurable), `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, and `REQUESTS_CA_BUNDLE`. Propagates stdin/stdout/stderr and exit codes cleanly, and shuts down the proxy gracefully on child exit or OS signals (`SIGINT`/`SIGTERM`). |
| **FR-1.3** | **Domain Allowlist & Raw TCP Passthrough** | Reads `proxy.allowlist` from `mockforge.yaml` (supporting exact hostnames and wildcard subdomains where configured). On `CONNECT host:port`, if `host` is **not** allowlisted, MockForge opens a direct TCP connection upstream and performs bidirectional byte copying (`PASSTHROUGH`) with zero TLS interception. |
| **FR-1.4** | **Dynamic SNI Leaf Cert Minting & LRU Cache** | For allowlisted hosts, inspects the TLS `ClientHello` SNI hostname, checks an in-memory LRU cache (`hashicorp/golang-lru/v2`), and on miss mints a short-lived leaf X.509 certificate (with SAN matching the SNI hostname) signed by the local ECDSA P-256 Root CA. Cert minting completes in milliseconds and reuses cached certs across concurrent connections. |
| **FR-1.5** | **Protocol Support (HTTP/1.1, HTTP/2, SSE)** | Terminates TLS with appropriate ALPN negotiation (`h2`, `http/1.1`) and handles HTTP/1.1, HTTP/2 (`golang.org/x/net/http2`), chunked responses, and Server-Sent Events (`text/event-stream`) cleanly without full-body buffering. |

---

### 5.2 Phase 2: Deterministic Recording & Semantic Request Fingerprinting (`matcher/`, `store/`)

| ID | Requirement | Acceptance Criteria |
| :--- | :--- | :--- |
| **FR-2.1** | **Record & Auto Mode Capture** | In `record` mode (or `auto` mode on cache miss), forwards the incoming request to the real upstream server, streams headers and body chunks back to the client immediately, and records the full interaction asynchronously/atomically to a cassette. |
| **FR-2.2** | **Canonical Request Normalization & Fingerprinting** | Before computing the SHA-256 request fingerprint, normalizes: (1) HTTP method and host, (2) matched route template (e.g., `/v1/orders/:id` when configured or inferred by state/path matchers), (3) sorted query parameters excluding ignored volatile keys, (4) headers excluding volatile headers (`Authorization`, `Date`, `X-Request-Id`, `User-Agent`, cookies, etc.), and (5) JSON body with keys recursively sorted and dynamic fields (`timestamp`, `created_at`, `nonce`, UUIDs, idempotency keys) stripped or normalized. |
| **FR-2.3** | **Chunked / SSE Timing Capture** | When capturing `text/event-stream` or chunked streaming responses, records an ordered array of chunks, storing each chunk's payload and relative inter-chunk delay (`delta_ms`) from the previous chunk. |
| **FR-2.4** | **Deterministic Secret Scrubbing** | Before persisting any cassette to disk, a redactor scans request/response headers, query parameters, and bodies using both pattern rules (Bearer tokens, API key prefixes, cookies, webhook secrets) and a **Shannon entropy scanner**, replacing sensitive strings with deterministic placeholders (e.g., `{{REDACTED_BEARER}}`, `{{REDACTED_SECRET_1}}`) so cassettes are safe to commit to Git. |
| **FR-2.5** | **Git-Friendly Cassette Persistence & SQLite Index** | Persists cassettes as readable YAML or JSON files (`gopkg.in/yaml.v3`) organized by host under `.mockforge/cassettes/` and indexes fingerprint metadata, host, method, route, source (`recorded`/`synthetic`), and file location in embedded pure-Go SQLite (`modernc.org/sqlite`) with zero CGO dependencies. |

---

### 5.3 Phase 3: Instant Offline Replay & Stateful Webhook Simulation (`store/`, `state/`, `webhook/`)

| ID | Requirement | Acceptance Criteria |
| :--- | :--- | :--- |
| **FR-3.1** | **Sub-2ms Offline Replay** | In `replay` mode (or `auto` mode on cache hit), resolves the fingerprint via the SQLite index and serves the stored response locally with `< 2 ms` proxy overhead (excluding recorded SSE inter-chunk delays or configured chaos delays) and zero outbound network calls. |
| **FR-3.2** | **SSE Streaming Replay** | Replays captured SSE chunks sequentially while respecting recorded `delta_ms` intervals (with an optional speed multiplier or chaos override) and flushing after every chunk so client UIs render token-by-token streaming identically to live APIs. |
| **FR-3.3** | **Stateful Resource Tracking (`state/`)** | Maintains a lightweight in-memory resource state machine during a session. Creating a resource (e.g., `POST /v1/orders`) registers/binds an entity ID (e.g., `order_9812`) and initial status (`created`); subsequent requests (`GET /v1/orders/order_9812`, `POST /v1/orders/order_9812/capture`) resolve dynamically against the tracked entity, enforce/update state transitions (`created` → `authorized` → `captured`), and maintain consistent pagination cursors. |
| **FR-3.4** | **Signed Async Webhook Firing (`webhook/`)** | When an intercepted endpoint triggers a configured or inferred webhook rule, schedules an asynchronous HTTP `POST` callback to the local application's configured target URL (e.g., `http://localhost:3000/webhooks/...`). Computes and attaches valid cryptographic **HMAC-SHA256** signature headers using the local test webhook secret configured in `mockforge.yaml`, supporting provider formats including `X-Razorpay-Signature`, `Stripe-Signature` (timestamped `t=...,v1=...`), and Twilio signatures. |

---

### 5.4 Phase 4: Programmable Chaos & Fault Injection (`chaos/`)

| ID | Requirement | Acceptance Criteria |
| :--- | :--- | :--- |
| **FR-4.1** | **Declarative & Hot-Reloaded Chaos Rules** | Supports chaos rules defined in `mockforge.yaml` and live chaos profile toggles from the TUI/CLI without restarting either MockForge or the wrapped dev process. |
| **FR-4.2** | **Network & Protocol Faults** | Supports injecting: (1) fixed latency (`latency_ms`) or jittered latency ranges (`min_ms..max_ms`), (2) mid-response raw TCP connection resets (HTTP/1.1 hijack close) or HTTP/2 `RST_STREAM` aborts, and (3) mid-stream SSE drops at a specific chunk/token index (e.g., drop after chunk 40). |
| **FR-4.3** | **API-Level Faults** | Supports injecting: (1) deterministic `429 Too Many Requests` bursts with configurable `Retry-After` headers, (2) stateful retry-sequence failures (e.g., fail first `N` attempts with `502`/`503`/`429`, succeed on attempt `N+1`), and (3) malformed or truncated JSON response bodies. |
| **FR-4.4** | **Webhook Chaos** | Supports webhook fault modifiers: (1) configurable delivery delay (`delay_ms`), (2) duplicate webhook deliveries (firing identical event payloads + signatures `K` times to verify idempotency handlers), and (3) out-of-order event delivery (e.g., delivering `payment.captured` prior to `payment.authorized`). |

---

### 5.5 Phase 5: AI On-Demand "Cache-Once" Synthesis & Scenario Compiler (`synth/`)

| ID | Requirement | Acceptance Criteria |
| :--- | :--- | :--- |
| **FR-5.1** | **Continuous Structural Schema Inference** | As traffic is recorded for a host, `synth/` continuously infers and updates compact JSON Schemas per endpoint plus host conventions (ID prefixes such as `pay_`/`order_`, integer minor currency units such as paise/cents, ISO-8601 date formatting, and error envelope schemas) stored under `.mockforge/schemas/`. |
| **FR-5.2** | **Zero-Manual-Fixture Cache-Miss Synthesis** | When synthesis is enabled and an incoming request misses the cassette store (or is unrecorded), MockForge packages the normalized request + inferred schemas for that host and calls the configured LLM provider (Gemini, Claude, or OpenAI via structured JSON output) **once**. |
| **FR-5.3** | **Schema Validation & Permanent Cassette Caching** | Before serving any AI-synthesized response to the dev app, validates the generated JSON payload against the target/inferred JSON Schema using `github.com/santhosh-tekuri/jsonschema/v6` (retrying/repairing on validation failure). Once valid, delivers the response tagged `AI-SYNTH` and persists it as a permanent synthetic cassette in YAML + SQLite so every future matching request replays locally in `< 2 ms` with zero LLM calls. |
| **FR-5.4** | **Natural-Language Scenario Compiler (`mockforge scenario`)** | Accepts a plain-English scenario prompt (e.g., `"simulate a Razorpay checkout where the first capture returns 429, the retry succeeds, and the webhook fires twice 3 seconds apart"`), supplies recorded endpoint signatures and schemas as context to the LLM once, and emits validated deterministic YAML scenario rules into `mockforge.yaml` (or scenario config) that run purely locally with zero ongoing AI usage. |

---

### 5.6 Phase 6: Schema Drift Detection, Live TUI & Diagnostics (`verify/`, `tui/`, `doctor/`)

| ID | Requirement | Acceptance Criteria |
| :--- | :--- | :--- |
| **FR-6.1** | **Live API Schema Drift Verification (`mockforge verify`)** | Selects a controlled sample of recorded cassettes (filterable by host/route), dispatches live requests using runtime credentials (never the scrubbed placeholders in Git cassettes), extracts the structural JSON schema of each live response, compares against recorded/inferred schemas while ignoring dynamic scalar values (IDs, timestamps), and outputs a report detailing **added**, **removed**, and **type-changed** fields with a non-zero exit code when breaking drift is detected (configurable for CI). |
| **FR-6.2** | **Interactive Terminal Dashboard (`tui/`)** | Built with Charmbracelet (`Bubble Tea` + `Lip Gloss`). Displays: (1) live scrolling request feed color-coded by disposition (`REPLAY`, `RECORD`, `AI-SYNTH`, `CHAOS`, `PASSTHROUGH`) with method, host, path, status, and latency, (2) split-pane request/response & chunk inspector, (3) interactive chaos profile toggles that hot-reload without restarting the wrapped app, and (4) single-keypress re-record action for the selected endpoint. |
| **FR-6.3** | **Environment & Connectivity Diagnostics (`mockforge doctor`)** | Checks and prints clear pass/warn/fail status for: (1) Root CA existence, validity, and private key permissions, (2) scoped env var compatibility notes for detected runtimes (`node`, `python`, `go`, `curl`), (3) configured proxy listen port availability, (4) SQLite index & cassette directory integrity, and (5) configured LLM provider API key / endpoint reachability. |

---

## 6. Non-Functional Requirements

| Category | Requirement | Target / Constraint |
| :--- | :--- | :--- |
| **Latency** | Replay processing overhead | `< 2 ms` p95 local response overhead (excluding configured chaos delays or recorded SSE `delta_ms` intervals). |
| **Certificate Minting** | SNI leaf cert generation & cache lookup | `< 1 ms` on LRU cache hit; `< 15 ms` on ECDSA P-256 leaf mint cache miss. |
| **Streaming Fidelity** | Unbuffered proxy & SSE forwarding | Zero full-response buffering on streaming endpoints; flush per chunk in both Record and Replay modes. |
| **Concurrency** | Parallel connections & race safety | Must safely handle hundreds of concurrent HTTP/1.1 and HTTP/2 streams across wrapped workers; all test suites pass cleanly under `go test -race`. |
| **Binary Footprint** | Zero-dependency single static executable | Pure Go (`1.23+`) with no CGO (`modernc.org/sqlite`), distributed as single binary for macOS (`arm64`, `amd64`) and Windows (`amd64`). |
| **Security & Hygiene** | Secret protection & key isolation | `ca.key` readable only by owning user (`0600`); zero plaintext secrets persisted to cassette files after scrubbing; non-allowlisted domains never decrypted. |
| **Reliability** | Atomic persistence | Cassette writes use temp-file + atomic rename so abrupt process termination never corrupts existing YAML cassettes or SQLite indices. |

---

## 7. CLI Specification & Configuration Schema

### 7.1 CLI Subcommands (Cobra)

| Command | Mode / Role | Key Responsibilities & Flags |
| :--- | :--- | :--- |
| `mockforge init` | Setup | Initializes `~/.config/mockforge/ca.crt` & `ca.key` (ECDSA P-256) and optionally scaffolds a starter `mockforge.yaml` in the current project (`--force` to regenerate CA, `--config` path). |
| `mockforge wrap -- <cmd>` | Runtime Wrapper | Starts proxy + TUI (or `--headless` for CI/logs), injects scoped CA & proxy env vars, runs `<cmd>`, forwards signals, and cleans up on exit. Supports `--mode auto\|record\|replay`, `--config`, `--listen`. |
| `mockforge record` | Explicit Record | Runs standalone proxy in `record` mode on configured listen address, recording and scrubbing all allowlisted traffic. |
| `mockforge replay` | Explicit Offline Replay | Runs standalone proxy strictly in `replay` mode (`0` outbound upstream calls; optional `--synth` flag for cache-miss AI synthesis). |
| `mockforge scenario "<text>"` | AI Rule Compiler | Compiles natural-language edge case description into validated YAML chaos/webhook rules using `.mockforge/schemas/` (`--apply` or preview diff). |
| `mockforge verify` | Drift Check | Sends controlled live samples for recorded routes and outputs structural JSON schema drift report (`--host`, `--route`, `--strict` exit non-zero on drift). |
| `mockforge doctor` | Diagnostics | Audits local Root CA, runtime trust env vars, port binding, `.mockforge/index.db`, and LLM API connectivity. |

### 7.2 `mockforge.yaml` Configuration Schema

```yaml
version: 1
mode: auto # record | replay | auto

proxy:
  listen: 127.0.0.1:8899
  allowlist:
    - api.openai.com
    - api.razorpay.com
    - api.twilio.com

matching:
  ignore_headers:
    - Authorization
    - X-Request-Id
    - Date
    - Cookie
  ignore_json_fields:
    - timestamp
    - created_at
    - nonce
    - idempotency_key
  route_templates:
    - /v1/orders/:id
    - /v1/payments/:id/capture

redaction:
  enabled: true
  entropy_threshold: 4.5
  extra_patterns:
    - 'rzp_(test|live)_[A-Za-z0-9]+'
    - 'sk-[A-Za-z0-9]{20,}'

webhooks:
  target_base_url: http://localhost:3000
  secrets:
    razorpay: ${MOCKFORGE_RAZORPAY_WEBHOOK_SECRET}
    stripe: ${MOCKFORGE_STRIPE_WEBHOOK_SECRET}

chaos:
  rules:
    - name: checkout_retry_and_duplicate_webhook
      enabled: true
      match: POST /v1/payments/*/capture
      latency_ms: 0
      fail_attempts: 2
      fail_status: 429
      retry_after_seconds: 1
      drop_at_chunk: 0
      webhook:
        event: payment.captured
        path: /webhooks/razorpay
        delay_ms: 3000
        duplicate: true
        out_of_order: false

synthesis:
  enabled: true
  provider: gemini # gemini | claude | openai
  model: gemini-2.5-flash
  api_key_env: MOCKFORGE_LLM_API_KEY
```

### 7.3 Cassette File Structure (Illustrative YAML)

```yaml
version: 1
fingerprint: 8f9c2e41a3b7...
source: recorded # recorded | synthetic
host: api.openai.com
route_template: /v1/chat/completions
recorded_at: 2026-12-04T09:30:00Z
request:
  method: POST
  path: /v1/chat/completions
  headers:
    Authorization: "{{REDACTED_BEARER}}"
    Content-Type: application/json
  body:
    model: gpt-4o-mini
    stream: true
    messages:
      - role: user
        content: Hello
response:
  status: 200
  headers:
    Content-Type: text/event-stream
  streaming: true
  chunks:
    - delta_ms: 42
      data: "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\n"
    - delta_ms: 18
      data: "data: {\"choices\":[{\"delta\":{\"content\":\"!\"}}]}\n\n"
    - delta_ms: 10
      data: "data: [DONE]\n\n"
```

---

## 8. System Architecture & Tech Stack

### 8.1 High-Level Component Architecture

```mermaid
flowchart TB
    subgraph Client["Wrapped Dev Subprocess"]
        App["Dev App (Node / Python / Go / curl)"]
        WHReceiver["Local Webhook Endpoint (localhost:3000)"]
    end

    subgraph Core["MockForge Binary"]
        CA["ca/: Root CA, SNI Leaf Mint, LRU, wrap"]
        Proxy["proxy/: CONNECT, Allowlist Router, HTTP/1.1, HTTP/2, SSE"]
        Matcher["matcher/: Normalizer, Stripper, SHA-256 Fingerprinter"]
        Chaos["chaos/: Latency, Retry Sequence, Stream Drop, WH Chaos"]
        State["state/: In-Memory Resource Lifecycle & Cursors"]
        Store["store/: Secret Redactor, YAML/JSON Cassettes, SQLite Index"]
        Webhook["webhook/: Async Scheduler & HMAC-SHA256 Signer"]
        Synth["synth/: Schema Inferrer, Cache-Miss LLM, NL Compiler"]
        Verify["verify/: Live Sampler & Structural Schema Diff"]
        TUI["tui/ & doctor/: Bubble Tea Dashboard & Health Checks"]
    end

    subgraph Upstream["External Services"]
        API["Allowlisted Upstream APIs"]
        Passthrough["Non-Allowlisted / Pinned Domains"]
        LLM["Cloud LLM (Gemini / Claude / OpenAI)"]
    end

    App -->|"HTTPS CONNECT"| Proxy
    Proxy -->|"Not Allowlisted"| Passthrough
    Proxy -->|"Allowlisted SNI"| CA
    Proxy --> Matcher
    Matcher --> Chaos
    Chaos --> Store
    Chaos <--> State
    Store -->|"Record / Verify"| API
    Store -->|"Cache Miss"| Synth
    Synth --> LLM
    State --> Webhook
    Webhook -->|"Signed HTTP POST"| WHReceiver
    Verify --> API
    Verify --> Store
    Proxy -.-> TUI
    Chaos -.-> TUI
```

### 8.2 Package Boundaries

| Package | Primary Interfaces & Responsibilities |
| :--- | :--- |
| `ca/` | Root CA initialization/loading, dynamic SNI leaf cert minting, `hashicorp/golang-lru/v2` caching, and `wrap` subprocess env setup. |
| `proxy/` | TCP listener, HTTP `CONNECT` handling, allowlist vs. raw TCP passthrough, HTTP/1.1 + HTTP/2 TLS MITM servers, SSE chunk forwarding. |
| `matcher/` | Request canonicalizer, volatile header/JSON field stripping, route-template resolution, deterministic fingerprint hashing. |
| `store/` | Regex + Shannon entropy secret redactor, atomic YAML/JSON cassette read/write (`gopkg.in/yaml.v3`), pure-Go SQLite index (`modernc.org/sqlite`). |
| `state/` | In-memory resource registry, ID binding across requests, state transition rules, pagination cursor state. |
| `webhook/` | Timer/queue-based async webhook dispatcher and HMAC-SHA256 signer for Razorpay, Stripe, and Twilio signature schemes. |
| `chaos/` | Rule matching engine, retry-attempt counters, jittered latency injector, mid-stream socket/SSE abort controller, webhook fault modifiers. |
| `synth/` | Structural JSON Schema inferrer, provider-agnostic LLM client (structured JSON), `santhosh-tekuri/jsonschema/v6` validator, NL-to-YAML scenario compiler. |
| `verify/` | Controlled live request sampler and structural JSON schema diffing engine reporting added, removed, and type-changed fields. |
| `tui/` & `doctor/` | Charmbracelet (`Bubble Tea` + `Lip Gloss`) live traffic/chaos UI and system diagnostic checks. |

### 8.3 End-to-End Tech Stack

| Layer | Technology / Library | Purpose |
| :--- | :--- | :--- |
| **Core Language & Runtime** | Go (`1.23+`) | Single cross-platform static binary (macOS & Windows), low-latency concurrent proxying, first-class TLS and HTTP stdlib. |
| **TLS MITM & Cert Minting** | `crypto/tls`, `crypto/x509`, `crypto/ecdsa`, `hashicorp/golang-lru/v2` | Local ECDSA P-256 Root CA, dynamic SNI leaf cert signing, and fast LRU cert caching. |
| **HTTP / HTTP2 / SSE Proxy** | `net/http`, `golang.org/x/net/http2` | `CONNECT` tunneling, transparent passthrough, HTTP/2 framing, and chunk-accurate SSE streaming capture/replay. |
| **Cassette Storage & Index** | YAML/JSON (`gopkg.in/yaml.v3`) + SQLite (`modernc.org/sqlite`, pure Go, no CGO) | Human-readable, Git-committable cassette files paired with an instant local lookup index. |
| **Schema Inference & Validation** | Custom Go structural schema inferrer + `github.com/santhosh-tekuri/jsonschema/v6` | Derives JSON Schemas from recorded traffic, validates AI-synthesized responses, and detects live API schema drift. |
| **Webhook Signing & Redaction** | `crypto/hmac`, `crypto/sha256`, regex + Shannon entropy scanner | Re-signs simulated local webhooks (Stripe/Razorpay/Twilio formats) and strips live secrets before disk persistence. |
| **AI Synthesis Layer** | Provider-agnostic LLM HTTP client (Gemini / Claude / OpenAI with structured JSON output) | Cache-miss endpoint synthesis and natural-language-to-YAML chaos/webhook scenario compilation. |
| **CLI & Live TUI** | Cobra + Charmbracelet (`Bubble Tea`, `Lip Gloss`) | Clean subcommands (`init`, `wrap`, `record`, `replay`, `scenario`, `verify`, `doctor`) and live traffic/chaos dashboard. |
| **Testing & Release** | Go `testing` (`-race`), `httptest.NewTLSServer`, GitHub Actions, GoReleaser | Race-checked MITM/TLS integration suites across macOS and Windows runners with automated binary releases. |

---

## 9. Engineering Risks & Mitigations

| Risk / Technical Challenge | Impact | Planned Mitigation |
| :--- | :--- | :--- |
| **Per-Runtime CA Trust Quirks Across OSes** | `NODE_EXTRA_CA_CERTS` appends to Node's CAs, whereas `SSL_CERT_FILE` and `REQUESTS_CA_BUNDLE` *replace* the CA bundle for OpenSSL/Python; Go binaries on macOS use `Security.framework` and ignore `SSL_CERT_FILE`. | Build a combined temporary CA bundle (system roots + MockForge Root CA) for `SSL_CERT_FILE` / `REQUESTS_CA_BUNDLE`; document Go/macOS behavior explicitly and verify runtime compatibility in `mockforge doctor`. |
| **HTTP/1.1 vs. HTTP/2 Stream Aborts** | `http.Hijacker` works only on HTTP/1.1 for raw TCP mid-response resets; HTTP/2 connections reject hijacking. | Negotiate ALPN deliberately and route mid-stream aborts cleanly per protocol: raw socket close via `http.Hijacker` on HTTP/1.1 and `http2` `RST_STREAM` / `http.ErrAbortHandler` on HTTP/2. |
| **Fingerprint Collisions vs. False Misses** | Stripping too aggressively merges distinct API requests; stripping too little causes constant cache misses on timestamps/UUIDs. | Ship conservative defaults (`Authorization`, `Date`, `X-Request-Id`, ISO timestamps, UUIDs), allow per-host overrides in `mockforge.yaml`, and coordinate path params with `state/` route templates (`/v1/orders/:id`). |
| **Stateful Resource IDs Diverging from Static Cassettes** | `POST /v1/orders` returning `order_9812` must match follow-up `GET /v1/orders/order_9812` even if recorded with a different ID. | Normalize dynamic resource IDs into route templates during matching and inject live session state attributes back into templated replay responses. |
| **LLM Hallucinating Invalid Payloads on Miss** | Invalid or off-contract synthetic responses could break typed application deserializers. | Constrain LLM output using structured JSON mode + inferred host JSON Schema, validate strictly via `santhosh-tekuri/jsonschema/v6` before serving or caching, and fail gracefully on repeated invalid generations. |
| **Secret Leakage in Committed Cassettes** | Developers accidentally pushing API keys, session cookies, or bearer tokens to Git. | Run redaction unconditionally prior to disk serialization using both provider key regexes and Shannon entropy scanning, with unit tests covering common credential formats. |

---

## 10. Phased Delivery Roadmap & Verification Strategy

### Delivery Milestones

| Milestone | Scope | Key Exit Gate |
| :--- | :--- | :--- |
| **M1 — TLS MITM & Wrapper MVP** | `init`, `wrap`, `ca/` (ECDSA P-256 + LRU cache), `proxy/` (`CONNECT`, allowlist vs. TCP passthrough, HTTP/1.1 + HTTP/2 + SSE). | Node, Python, and `curl` successfully execute HTTPS calls through `mockforge wrap` against `httptest.NewTLSServer` with allowlisted interception and non-allowlisted passthrough. |
| **M2 — Record, Fingerprint & Scrub** | `matcher/`, `store/` (YAML/JSON cassettes, `modernc.org/sqlite` index, regex + Shannon entropy redactor, SSE chunk timing capture). | End-to-end Record → Replay works across requests with differing timestamps/UUIDs/tokens; zero plaintext secrets written to cassettes. |
| **M3 — State Machine & Signed Webhooks** | `state/` (ID tracking, transitions, pagination) and `webhook/` (async firing + HMAC-SHA256 signatures for Razorpay/Stripe/Twilio). | Multi-step `POST -> GET -> capture` flow stays state-consistent offline and delivers valid HMAC-signed webhooks verified by local receiver tests. |
| **M4 — Chaos Engine** | `chaos/` (latency/jitter, `429`/`502`/`503` retry sequences, malformed JSON, mid-stream SSE/TCP drops, duplicate & out-of-order webhooks). | Integration tests verify exact retry failure counts, chunk-N SSE aborts, and duplicate/reordered webhook delivery. |
| **M5 — AI Cache-Once Synthesis** | `synth/` (JSON Schema inferrer, `jsonschema/v6` validator, Gemini/Claude/OpenAI client, `mockforge scenario` NL-to-YAML compiler). | Cache miss invokes LLM once, passes schema validation, saves synthetic cassette, and serves hit #2 locally in `< 2 ms` offline. |
| **M6 — Drift Check, TUI, Doctor & Release** | `verify/`, `tui/` (Bubble Tea + Lip Gloss), `doctor/`, GitHub Actions `-race` matrix (macOS + Windows) & GoReleaser. | All suites pass `go test -race ./...` across macOS and Windows runners; static binaries built cleanly by GoReleaser. |

### Verification Strategy

* **Unit & Property Tests**: Canonical request matching, Shannon entropy secret redaction, state machine transitions, HMAC signature generation, and structural JSON schema diffing.
* **Integration Tests (`httptest.NewTLSServer`)**: End-to-end MITM TLS handshakes, HTTP/2 multiplexing, chunked SSE capture/replay timing, raw TCP passthrough verification, and mid-stream drop tests executed with `-race`.
* **Cross-Runtime Smoke Matrix**: Automated validation of `mockforge wrap` driving Node.js (`fetch`/`https`), Python (`requests`/`httpx`), and `curl` clients on macOS and Windows CI runners.

---

## 11. Success Metrics & Release Acceptance Criteria

1. **Replay Speed**: `p95` proxy overhead `< 2 ms` on cached non-streaming replay hits with network disabled.
2. **Zero Code Modification**: 100% of example Node.js, Python, and Go demo integrations run unmodified under `mockforge wrap`.
3. **Secret Safety**: `0` unredacted Authorization tokens, API keys, or webhook secrets persisted across automated redaction test fixtures.
4. **AI Cost Elimination**: `0` LLM calls triggered on repeated hits after the initial synthetic cache miss or scenario compilation.
5. **Race-Free Cross-Platform Build**: `go test -race ./...` passes cleanly on both macOS and Windows GitHub Actions runners, producing single static binaries via GoReleaser.
