# Phase 4: AI On-Demand Synthesis ("Cache-Once" Layer) & Scenario Compiler

| Metadata | Value |
| :--- | :--- |
| **Phase** | Phase 4 — Automatic Schema Inference, Cache-Miss AI Synthesis & NL Compiler |
| **Companion Docs** | [README.md](../README.md) • [PRD.md](../docs/PRD.md) • [TRD.md](../docs/TRD.md) • [phase0.md](phase0.md) • [phase1.md](phase1.md) • [phase2.md](phase2.md) • [phase3.md](phase3.md) |
| **Packages in Scope** | `synth/`, `store/` (schema tables & synthetic tag), `redact/`, `proxy/` (cache-miss hook), `doctor/`, `cmd/mockforge/` |
| **CLI Commands Delivered** | `mockforge scenario "<prompt>"` + cache-miss synthesis in `wrap` / `replay` |
| **Prerequisite** | Phase 3 (`state/`, `webhook/`, `chaos/`, hot reload) passing all gates |

---

## 1. Phase 4 Objective, Architectural Role & Scope

Putting an LLM directly in the live request path of a mock server is slow, costly, and nondeterministic. Phase 4 takes the opposite approach—using AI **strictly off the live hot path** as a **compile-time and cache-miss synthesizer**:

1. **Continuous Schema Inference**: MockForge continuously learns compact JSON Schemas and domain conventions (ID prefixes, currency units, timestamps, error envelopes) from traffic already recorded in Phase 2.
2. **Cache-Once Endpoint Synthesis**: When an application hits an unrecorded endpoint or parameter combination, MockForge sends the scrubbed request and inferred host schemas to a fast cloud LLM **once**, validates the generated response strictly against `santhosh-tekuri/jsonschema/v6`, serves it, and saves it permanently as a synthetic cassette. Every future request replays locally in `< 2 ms` at `$0` cost.
3. **Natural-Language Scenario Compilation (`mockforge scenario`)**: Developers describe complex failure and webhook edge cases in plain English; the LLM compiles them once into deterministic local YAML rules executed natively by Phase 3's `chaos/` and `webhook/` engines.

### Scope Boundary Matrix

| Included in Phase 4 | Deferred to Phase 5 |
| :--- | :--- |
| Structural JSON Schema inference & convention extraction (`synth/`) | Live upstream vs. cassette schema drift verification (`verify/`) |
| SQLite `schemas` persistence & `.mockforge/schemas/` JSON export | Interactive Bubble Tea live dashboard (`tui/`) |
| Provider-agnostic LLM HTTP client (Gemini, Claude, OpenAI structured JSON) | Single-keypress re-record & live TUI chaos toggles |
| Pre-LLM secret redaction & singleflight miss deduplication | Cross-platform release packaging (GitHub Actions + GoReleaser) |
| `santhosh-tekuri/jsonschema/v6` response validation + bounded repair retries | |
| Permanent synthetic cassette persistence (`source: synthesized`) | |
| `mockforge scenario` NL-to-YAML compiler & `doctor/` `DOC-11` check | |

---

## 2. End-to-End Phase 4 System Flow

### 2.1 Phase 4 Component Architecture

```mermaid
flowchart TB
    Recorded["store/: Recorded Cassettes"] -->|"Async AST Analysis"| Inferrer["synth/: Structural Schema & Convention Inferrer"]
    Inferrer -->|"Persist Draft 2020-12 JSON Schemas"| SchemaDB["store/: SQLite schemas Table + .mockforge/schemas/"]

    Proxy["proxy/: Replay Cache Miss"] -->|"synthesis.enabled == true"| RedactReq["redact/: Scrub Outbound Prompt Context"]
    SchemaDB -->|"Load Host Schemas & Conventions"| Synthesizer["synth/: Cache-Miss LLM Synthesizer"]
    RedactReq --> Synthesizer
    Synthesizer -->|"Structured JSON Output"| LLM["Gemini / Claude / OpenAI (Direct HTTP, Bypass Proxy)"]
    LLM --> Validator{"santhosh-tekuri/jsonschema/v6 Validator"}
    Validator -->|"Invalid (retry <= max_repair_retries)"| Synthesizer
    Validator -->|"Valid"| SaveSynth["store/: Save Synthetic Cassette (source = synthesized)"]
    SaveSynth -->|"Serve AI-SYNTH + Hit 2+ Replays REPLAY"| Proxy

    CLI["mockforge scenario 'prompt'"] --> Compiler["synth/: NL Scenario Compiler"]
    SchemaDB --> Compiler
    Compiler --> LLM
    Compiler -->|"Validate against ChaosRule Schema"| YAMLOut["config/: Write Deterministic YAML Rule to mockforge.yaml"]
```

### 2.2 "Cache-Once" Synthesis vs. Subsequent Zero-Cost Replay Sequence

```mermaid
sequenceDiagram
    participant App as Dev App
    participant Proxy as MITM Proxy
    participant Store as Cassette Store and SQLite
    participant Redact as Secret Scrubber
    participant Synth as AI Synthesizer
    participant LLM as Gemini or Claude or OpenAI

    Note over App,LLM: Hit 1 - Unrecorded Endpoint Miss
    App->>Proxy: POST /v1/refunds with payment_id and Bearer token
    Proxy->>Store: Lookup canonical fingerprint in SQLite
    Store-->>Proxy: Cache Miss
    Proxy->>Redact: Scrub Authorization and secrets before LLM prompt
    Redact-->>Synth: Scrubbed request + inferred host JSON schema
    Synth->>LLM: Single structured JSON generation call
    LLM-->>Synth: Candidate response JSON
    Synth->>Synth: Validate against santhosh-tekuri jsonschema v6
    Synth->>Store: Write permanent cassette with source synthesized
    Synth-->>Proxy: Validated response
    Proxy-->>App: 200 OK tagged AI-SYNTH

    Note over App,LLM: Hit 2+ - Offline Forever, Zero AI Calls
    App->>Proxy: POST /v1/refunds (same semantic call)
    Proxy->>Store: Lookup canonical fingerprint in SQLite
    Store-->>Proxy: Cache Hit
    Proxy-->>App: 200 OK under 2 ms tagged REPLAY (0 LLM calls)
```

### 2.3 Automatic Structural Schema Inference Pipeline

```mermaid
flowchart LR
    Sample["Recorded JSON Interaction"] --> AST["Parse JSON AST (UseNumber)"]
    AST --> Types["Extract Field Types, Array Item Shapes & Required Counts"]
    AST --> Conv["Detect Conventions: ID Prefixes, Minor-Unit Currency, ISO-8601, Error Envelopes"]
    Types --> Merge["Merge with Prior Host/Endpoint Schema in SQLite"]
    Conv --> Merge
    Merge --> Export["Persist Schema to SQLite + .mockforge/schemas/<host>.json"]
```

### 2.4 Natural-Language Scenario Compiler Pipeline

```mermaid
flowchart LR
    Prompt["CLI: mockforge scenario 'first capture 429, retry succeeds, webhook fires twice 3s apart'"] --> Context["Attach Recorded Route Templates, Webhook Providers & Schemas"]
    Context --> LLMComp["One-Time LLM Compilation (Structured ChaosRule Output)"]
    LLMComp --> RuleVal{"Validate against ChaosRule JSON Schema"}
    RuleVal -->|Valid| YAML["Serialize Deterministic YAML Rule"]
    YAML --> Preview["Preview Diff or --apply to mockforge.yaml"]
    Preview --> Local["Executes Locally in Phase 3 chaos/ + webhook/ (0 Runtime AI Calls)"]
```

---

## 3. Detailed Subsystem Specifications

### 3.1 Automatic Schema & Convention Inference (`synth/` + `store/`)

MockForge automatically builds a compact structural knowledge base for every allowlisted API host without requiring users to write OpenAPI specs or schemas manually:

| Capability | Technical Specification |
| :--- | :--- |
| **Incremental Trigger** | Runs asynchronously whenever `store/` saves a newly recorded interaction (via `record` or `auto` miss), plus provides an offline rebuild pass over existing `.mockforge/cassettes/` files. |
| **Structural AST Merging** | Recursively merges observed JSON request/response payloads per `(host, method, route_template)`, emitting Draft 2020-12 JSON Schema objects with type unions when nullable/polymorphic fields appear. |
| **Requiredness Tracking** | Tracks `sample_count` alongside per-property occurrence counts so fields present in all observed samples remain `required` while intermittent fields remain optional. |
| **ID Prefix Detection** | Scans identifier fields (`id`, `*_id`) for recurring token prefixes (e.g., `order_`, `pay_`, `cus_`, `chatcmpl-`, `SM...`) and records regex hints (`^pay_[A-Za-z0-9]+$`). |
| **Monetary & Temporal Conventions** | Identifies integer currency pairs (e.g., `amount: 50000` + `currency: "INR"` / `"USD"` signifying paise/cents) and distinguishes `RFC3339` ISO-8601 strings from Unix epoch integers. |
| **Error Envelope Capture** | Groups non-`2xx` recorded responses separately per host so synthesized `4xx`/`5xx` responses adopt the exact error structure of Razorpay, Stripe, Twilio, or OpenAI. |
| **Dual Persistence** | Persisted in SQLite `schemas` table for fast synthesis lookup and exported to human-readable `.mockforge/schemas/<host>.json` files. |

---

### 3.2 Provider-Agnostic LLM HTTP Client (`synth/`)

| Requirement | Specification |
| :--- | :--- |
| **Unified Interface** | Single lightweight internal provider abstraction accepting system instructions, user context prompt, and strict target JSON Schema, returning structured JSON bytes. |
| **Multi-Provider Support** | Native `net/http` adapters for **Google Gemini** (`responseMimeType: application/json` + `responseSchema`), **Anthropic Claude** (schema-enforced structured JSON tool/output), and **OpenAI** (`response_format: json_schema`). |
| **Proxy Loop Prevention** | Explicitly disables proxy lookup (`Proxy: nil` on its `http.Transport`) so LLM API calls triggered inside `mockforge wrap` never route back through MockForge's own MITM proxy. |
| **Pre-LLM Secret Scrubbing** | Every outbound synthesis context passes unconditionally through Phase 2's `redact/` scrubber first so real API tokens, cookies, and PII never leave the developer's machine. |
| **Timeouts & Safety** | Enforces bounded per-call timeouts (e.g., `15s`–`30s`) and remains completely dormant whenever `synthesis.enabled: false` or when operating strictly offline. |

---

### 3.3 Cache-Miss Synthesis & Schema Validation Loop (`synth/`, `proxy/`, `store/`)

1. **Trigger Check**: Fires on an unrecorded cache miss in `replay` mode (or `auto` mode when offline synth fallback is configured) *only* when `synthesis.enabled: true`.
2. **Singleflight Deduplication**: Concurrent unrecorded requests sharing the same canonical fingerprint coalesce onto a single LLM request so parallel UI requests never incur duplicate AI calls.
3. **Context Assembly**: Collects the scrubbed canonical request, exact endpoint JSON Schema (if available from earlier hits) or sibling schemas from the same host (`api.razorpay.com`), plus extracted host conventions.
4. **Schema Validation Gate (`santhosh-tekuri/jsonschema/v6`)**:
   * Validates that the LLM output parses as a valid HTTP status (`200`–`599`), header map, and response body conforming to the compiled target JSON Schema.
   * **Bounded Repair Loop**: If validation fails, passes the exact schema validation error paths back to the LLM up to `synthesis.max_repair_retries` (default `2`).
   * **Strict Rejection**: If validation still fails after retries, refuses to persist anything and returns a clear `502` synthesis-validation error rather than saving invalid mock data.
5. **Synthetic Cassette Persistence**: Passes synthesized payload through `redact/`, writes the permanent cassette under `.mockforge/cassettes/<host>/` tagged `source: synthesized` (so developers can inspect or refine AI-generated mocks in Git), and inserts it into SQLite.
6. **Zero-Cost Replay Forever**: Hit 1 returns tagged `AI-SYNTH`; Hit 2 and every future run hit SQLite directly in `< 2 ms` as `REPLAY` with zero LLM involvement.
7. **Streaming Endpoint Synthesis**: If the missed request specifies `stream: true` (e.g., an unrecorded OpenAI chat parameter combination), synthesizes a valid chunk array (`chunks[]`) with realistic `delta_ms` pacing and SSE `[DONE]` terminator, ready for timed replay.

---

### 3.4 Natural-Language Scenario Compiler (`mockforge scenario` & `synth/`)

* **CLI Interface**: `mockforge scenario "<plain-English description>"` supporting:
  * `--provider <gemini|claude|openai>` (overrides `synthesis.provider`)
  * `--apply` (safely merges compiled rules into `mockforge.yaml` after validation; without `--apply`, prints a clean YAML snippet/diff to stdout for review)
  * `--out <file>` (writes compiled scenario YAML to a dedicated file)
* **Compiler Grounding**: Supplies the LLM with:
  * Existing route templates and inferred host schemas from `.mockforge/schemas/`
  * Configured webhook providers and `target_base_url` from `mockforge.yaml`
  * MockForge's strict internal `ChaosRule` JSON Schema (matching Phase 3 fields: `match`, `latency_ms`, `jitter_ms`, `fail_attempts`, `fail_status`, `fail_headers`, `sse_drop_at_chunk`, `tcp_reset_mid_body`, `webhook.{event, provider, path, delay_ms, duplicate}`).
* **Schema-Validated YAML Output**: Validates the compiled rule against the `ChaosRule` schema using `jsonschema/v6` before serializing to clean YAML via `gopkg.in/yaml.v3`.
* **100% Local Execution**: Once compiled, the resulting YAML rule runs purely locally inside Phase 3's `chaos/` and `webhook/` engines with **zero** runtime LLM calls.

---

### 3.5 Diagnostics Update (`doctor/`)

* **`DOC-11` (AI Synthesis Readiness)**:
  * Skipped cleanly (`PASS` — disabled) if `synthesis.enabled: false`.
  * When enabled, verifies `synthesis.provider` is valid (`gemini` | `claude` | `openai`) and the corresponding API key environment variable (`GEMINI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`) is populated.
  * When invoked with `mockforge doctor --check-llm`, executes a lightweight authenticated metadata/ping request (using direct proxy-bypass transport) to confirm live LLM API reachability.

---

## 4. Edge Cases & Failure Handling Matrix

| Scenario | Expected Phase 4 Behavior |
| :--- | :--- |
| **`synthesis.enabled: false` on cache miss** | Zero LLM network calls; behaves identically to Phase 2 (`502` mismatch diagnostic). |
| **Brand-new host with zero prior recorded traffic** | Synthesizes using universal HTTP/JSON response envelope + URL/request clues and marks low schema sample count without failing. |
| **10 concurrent misses on the exact same unrecorded endpoint** | Singleflight key deduplication triggers exactly `1` LLM request; all 10 callers receive the validated synthetic response cleanly. |
| **LLM produces malformed JSON or violates inferred `jsonschema/v6` types** | Triggers up to `max_repair_retries` correction attempts; if still invalid, returns `502` and never writes a broken cassette. |
| **LLM API key missing, expired, or rate-limited (`429`)** | Returns actionable `502` diagnostic naming missing env var (`GEMINI_API_KEY` etc.) or upstream LLM status without hanging proxy. |
| **Wrapped app sends `Authorization: Bearer live_key` on a cache miss** | `redact/` scrubs the token *before* building the LLM prompt—live secrets never reach the synthesis provider. |
| **Synthesis client runs inside `mockforge wrap` (with `HTTPS_PROXY` set)** | Synthesis HTTP transport explicitly bypasses proxy environment variables so it never loops back into MockForge. |
| **NL scenario describes a route not yet seen in recorded schemas** | Compiler generates the best-effort YAML rule using standard REST conventions and emits a non-fatal warning suggesting recording or adjusting `match`. |

---

## 5. Phase 4 End-of-Phase Testing & Verification Plan

Phase 4 verification validates schema inference accuracy, strict pre-LLM secret redaction, schema-constrained synthesis validation & repair, "cache-once" zero-cost replay guarantees, and natural-language scenario compilation—all automated offline using local mock LLM `httptest.Server` fixtures under `go test -race ./...`.

```mermaid
flowchart LR
    G1["Gate 1: Unit Tests (synth/ inferrer, adapters, validator, compiler)"] --> G2["Gate 2: Offline Cache-Once & Scenario E2E Suite (test/e2e/)"]
    G2 --> G3["Gate 3: Optional Live LLM Smoke Check"]
    G3 --> G4["Gate 4: Race Detector & Exit Gate Sign-Off"]
```

### 5.1 Unit Test Matrix

| Package | Test Suite Focus | Specific Assertions |
| :--- | :--- | :--- |
| **`synth/`** | Schema & Convention Inference | Merges 3+ JSON payloads accurately; marks consistently present keys as `required` and intermittent keys optional; detects nullable types; extracts `order_`/`pay_` ID regex prefixes, integer minor-unit currency hints, and `4xx` error envelope shapes. |
| **`synth/`** | LLM Provider Adapters | Verifies request JSON formatting, auth headers, and structured output parsing for Gemini, Claude, and OpenAI against local `httptest.Server` stubs; confirms `Proxy: nil` ignores ambient `HTTPS_PROXY`. |
| **`synth/`** | Schema Validation & Repair | Valid response passes `santhosh-tekuri/jsonschema/v6` on attempt 1; invalid type triggers repair prompt with exact JSON path error and succeeds on attempt 2; exhausting `max_repair_retries` returns error with zero disk writes. |
| **`synth/`** | NL Scenario Compiler | Converts prompt descriptions into valid `ChaosRule` YAML (retry counters, latency, duplicate webhooks); rejects invalid/unsupported compiler outputs cleanly. |
| **`doctor/`** | `DOC-11` | Reports `PASS` when disabled; warns/fails when enabled with missing API key; verifies `--check-llm` pass/fail against stub server. |

### 5.2 Automated E2E AI Synthesis & Scenario Suite (`test/e2e/`)

All core integration tests run offline without external API keys using local `httptest.Server` mock LLM endpoints:

1. **Hit-1 Synthesize, Hit-2+ Free Offline Replay ("Cache-Once" Proof)**:
   * Start MockForge in `replay` mode with `synthesis.enabled: true` pointing at an in-process mock LLM server tracking an atomic request counter.
   * Send unrecorded `POST /v1/refunds` request (Hit 1) → verify mock LLM counter == `1`, response succeeds, and `.mockforge/cassettes/` contains a new YAML file with `source: synthesized`.
   * Stop the mock LLM server completely (`mockLLM.Close()`).
   * Send the semantically equivalent request again (Hit 2) → verify response succeeds locally in `< 2 ms` with mock LLM counter remaining `1`.
2. **Pre-LLM Secret Scrubbing Verification**:
   * Send an unrecorded request containing `Authorization: Bearer sk_live_secret123` and JSON field `api_key: "secret_xyz"`.
   * Inspect the exact HTTP prompt body received by the mock LLM server.
   * **Verify**: Zero live credentials appear in the LLM prompt (`{{REDACTED_BEARER}}` / `{{REDACTED_SECRET}}` used instead).
3. **Concurrent Cache-Miss Singleflight Deduplication**:
   * Fire 10 simultaneous unrecorded requests for the exact same fingerprint against the proxy.
   * **Verify**: Mock LLM server receives exactly `1` synthesis call while all 10 clients receive valid responses under `-race`.
4. **Validation Failure Guard**:
   * Configure mock LLM to return schema-violating JSON across all retries.
   * **Verify**: Proxy returns `502`, zero synthetic cassette files are created on disk, and SQLite contains zero invalid entries.
5. **NL Scenario Compilation & Offline Chaos Execution**:
   * Run `mockforge scenario "..." --apply` against mock LLM compiler returning a `429` retry + duplicate webhook rule.
   * Reload/start MockForge in `replay` mode with zero LLM server running and execute the checkout flow.
   * **Verify**: Compiled rule triggers `429` retries followed by `200 OK` and duplicate signed webhooks purely locally.

### 5.3 Optional Live LLM Smoke Check & Concurrency Hygiene

* **Gated Live Smoke Test**: Dedicated build-tagged or env-gated test (runs only when a real provider key is explicitly set) verifying real structured-JSON round-trips against Gemini/Claude/OpenAI.
* **Race & Static Checks**: Full `go test -race ./...`, `make vet`, and `make build` (`CGO_ENABLED=0`).

### 5.4 Phase 4 Sign-Off Gate Checklist

Phase 4 is officially complete and ready for **Phase 5 (`verify/`, `tui/`, release automation)** only when:
* [x] Schema inferrer automatically derives Draft 2020-12 JSON Schemas and host conventions from recorded cassettes.
* [x] Cache-miss synthesis scrubs secrets before calling the LLM, validates responses via `santhosh-tekuri/jsonschema/v6`, and persists permanent synthetic cassettes (`source: synthesized`).
* [x] Hit 2+ replays synthetically generated endpoints locally in `< 2 ms` with `0` LLM calls.
* [x] `mockforge scenario` compiles plain-English edge cases into validated YAML rules executed natively by Phase 3 engines.
* [x] All Phase 4 unit tests and `test/e2e/` tests pass with zero warnings under `go test -race ./...`.
