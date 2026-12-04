# Phase 6: Comprehensive End-to-End Testing, Security Audits & Release Qualification

| Metadata | Value |
| :--- | :--- |
| **Phase** | Phase 6 — Full-System E2E QA, Polyglot Matrix, Security & Performance Sign-Off |
| **Companion Docs** | [README.md](../README.md) • [PRD.md](../docs/PRD.md) • [TRD.md](../docs/TRD.md) • [phase0.md](phase0.md) • [phase1.md](phase1.md) • [phase2.md](phase2.md) • [phase3.md](phase3.md) • [phase4.md](phase4.md) • [phase5.md](phase5.md) |
| **Test Artifacts in Scope** | `test/e2e/`, `test/fixtures/`, compiled `mockforge` binary, CI workflows, GoReleaser artifacts |
| **Scope** | Full end-to-end functional, protocol, security, concurrency, polyglot runtime, performance, and release verification across Phases 0–5 |
| **Prerequisite** | All features and unit tests from Phases 0–5 implemented |

---

## 1. Phase 6 Objective & QA Strategy

While Phases 1–5 verify each subsystem in isolation and via targeted feature integration tests, **Phase 6 serves as the comprehensive end-to-end quality gate** prior to tagging `v1.0.0`. Every test in Phase 6 exercises the **real compiled `mockforge` CLI binary** against realistic multi-service application flows—proving that TLS interception, fingerprinting, secret scrubbing, offline replay, stateful webhooks, chaos engineering, AI cache-once synthesis, drift detection, and the Bubble Tea TUI work seamlessly together across **macOS** and **Windows**.

### Core Qualification Pillars
1. **Zero-Code Application Compatibility**: Unmodified Node.js, Python, Go, and `curl` clients work end-to-end under `mockforge wrap`.
2. **Total Offline Determinism**: Once recorded or synthesized, multi-step workflows (including SSE streaming, state transitions, and signed webhooks) run reliably with outbound network access disabled.
3. **Zero Credential Exposure**: Live secrets never touch disk cassettes, SQLite tables, outbound LLM synthesis prompts, or terminal logs.
4. **Protocol & Fault Precision**: HTTP/1.1, HTTP/2 (`h2`), SSE chunk timing, TCP `RST`, HTTP/2 `RST_STREAM`, and HMAC verification operate accurately without races or descriptor leaks.
5. **Performance & Release Readiness**: Replay overhead stays `< 2 ms` P95, `go test -race ./...` passes across all OS runners, and static (`CGO_ENABLED=0`) GoReleaser packages pass smoke tests.

---

## 2. End-to-End Test Architecture & Qualification Pipeline

### 2.1 E2E Test Harness Topology (`test/e2e/` & `test/fixtures/`)

```mermaid
flowchart TB
    subgraph Runner["Automated E2E Test Harness (test/e2e/)"]
        Orchestrator["Go Test Runner + Process Controller"]
        Polyglot["Unmodified Sample Clients: Node.js, Python, Go, curl"]
        LocalApp["Local App Webhook Receiver (localhost:3000)"]
    end

    subgraph SUT["System Under Test (Compiled mockforge Binary)"]
        CLI["CLI Commands: init, doctor, wrap, record, replay, scenario, verify"]
        Proxy["MITM Proxy + CA + Matcher + Redact + Store + State + Chaos + Synth + TUI"]
    end

    subgraph Sandboxes["Local Deterministic Test Servers (httptest.NewTLSServer)"]
        LLMUp["Mock Streaming OpenAI/Gemini SSE Upstream"]
        PayUp["Mock Razorpay/Stripe Orders & Capture Upstream"]
        PassUp["Non-Allowlisted / Pinned TLS Server (Independent CA)"]
        SynthLLM["Mock Synthesis LLM Server (Atomic Call Counter)"]
    end

    Orchestrator --> CLI
    CLI --> Proxy
    Orchestrator --> Polyglot
    Polyglot -->|"mockforge wrap"| Proxy
    Proxy -->|"Allowlisted MITM"| LLMUp
    Proxy -->|"Allowlisted MITM"| PayUp
    Proxy -->|"Raw TCP Passthrough"| PassUp
    Proxy -->|"Cache-Miss Synthesis (Hit 1 Only)"| SynthLLM
    Proxy -->|"HMAC-SHA256 Async POST"| LocalApp
```

### 2.2 Golden-Path Full Lifecycle E2E Journey

```mermaid
sequenceDiagram
    participant QA as E2E Test Driver
    participant CLI as mockforge CLI
    participant App as Wrapped Polyglot App
    participant MF as MockForge Engine
    participant Up as Local Upstream Servers
    participant WH as App Webhook Handler
    participant LLM as Mock Synthesis LLM

    Note over QA,LLM: Stage 1 - Bootstrap & Health Check
    QA->>CLI: mockforge init and mockforge doctor --json
    CLI-->>QA: ECDSA Root CA ready and all DOC-01..11 checks pass

    Note over QA,LLM: Stage 2 - Online Record (Auto Mode)
    QA->>CLI: mockforge wrap -- app (mode auto)
    App->>MF: POST /v1/chat/completions (SSE) + POST /v1/orders + Passthrough call
    MF->>Up: Forward allowlisted calls and passthrough non-allowlisted TCP
    Up-->>MF: Return compressed JSON and timed SSE chunks
    MF-->>App: Stream immediately while scrubbing secrets into YAML and SQLite

    Note over QA,LLM: Stage 3 - Shutdown Upstreams & Run 100% Offline Replay + State + Chaos
    QA->>Up: Shutdown upstream servers completely
    App->>MF: Repeat chat SSE + stateful checkout with 429 retry rule and duplicate webhook
    MF-->>App: Replay SSE in under 2 ms, fail 429 x2, succeed on retry 3
    MF->>WH: Fire duplicate HMAC-SHA256 signed webhooks directly to localhost
    WH-->>MF: Signature verified and duplicate handled idempotently

    Note over QA,LLM: Stage 4 - AI Cache-Once Synthesis + Scenario Compiler
    App->>MF: Request unrecorded POST /v1/refunds
    MF->>LLM: Send scrubbed request + inferred host schema (Call 1)
    LLM-->>MF: Valid JSON matching jsonschema v6
    MF-->>App: Serve AI-SYNTH and save permanent cassette
    QA->>LLM: Shutdown synthesis LLM server
    App->>MF: Repeat POST /v1/refunds
    MF-->>App: Replay locally in under 2 ms (0 LLM calls)

    Note over QA,LLM: Stage 5 - Drift Verification & Live TUI Re-Record
    QA->>Up: Start v2 upstream with removed and type-changed fields
    QA->>CLI: mockforge verify --strict --json
    CLI-->>QA: Report REMOVED_FIELD and TYPE_CHANGED with exit code 1
```

### 2.3 Six-Gate Release Qualification Funnel

```mermaid
flowchart LR
    G1["Gate 1: Static Analysis & Race Suite"] --> G2["Gate 2: Protocol, TLS & Streaming E2E"]
    G2 --> G3["Gate 3: State, Webhook, Chaos & AI E2E"]
    G3 --> G4["Gate 4: Polyglot Runtime Matrix"]
    G4 --> G5["Gate 5: Security, Secret & Leak Audits"]
    G5 --> G6["Gate 6: Benchmarks & GoReleaser Binary QA"]
```

---

## 3. Detailed End-to-End Test Suites (`test/e2e/`)

### 3.1 Suite 1 — Scoped TLS, Protocol & Passthrough Verification

| Test ID | Scenario | End-to-End Assertions |
| :--- | :--- | :--- |
| **`E2E-TLS-01`** | **Init, Re-Init & Doctor Lifecycle** | `mockforge init` creates ECDSA P-256 Root CA (`ca.key` mode `0600`) and `ca-bundle.pem`; repeat `init` preserves keys; `--force` rotates keys and refreshes bundle; `doctor --json` passes `DOC-01`..`DOC-11` cleanly and reports exact failures when CA, permissions, or port are broken. |
| **`E2E-TLS-02`** | **HTTP/1.1 & HTTP/2 (`h2`) MITM + LRU Cache** | Wrapped clients send concurrent HTTP/1.1 and multiplexed HTTP/2 requests across multiple allowlisted SNI hosts and IP literals; verify `h2` ALPN negotiation, SAN matches, singleflight coalescing on cold hostnames, and LRU cache hits on subsequent bursts. |
| **`E2E-TLS-03`** | **Raw TCP Passthrough & Certificate Pinning Safety** | Non-allowlisted HTTPS server using an independent CA (not trusted by MockForge) serves requests through `mockforge wrap`; verify client receives the upstream server's original certificate untouched and validates public roots cleanly via `ca-bundle.pem`. |
| **`E2E-TLS-04`** | **Untrusted Upstream & Unreachable Host Handling** | Allowlisted upstream presenting an invalid self-signed certificate fails securely with `502 Bad Gateway` (no silent TLS bypass); unreachable host returns `502 Bad Gateway` cleanly without panics. |

---

### 3.2 Suite 2 — Fingerprinting, Secret Scrubbing & Offline Streaming Replay

| Test ID | Scenario | End-to-End Assertions |
| :--- | :--- | :--- |
| **`E2E-REC-01`** | **Record Once, Replay Offline Forever** | Record `GET`, `POST`, and `DELETE` flows against live `httptest.NewTLSServer`; shut down upstream completely; issue repeat requests in `replay` mode with rotated `Authorization` tokens, fresh `X-Request-Id`, varying `timestamp`/`nonce`/`uuid`, reordered JSON keys, and exact numeric values (`50000`); verify 100% cache hits with zero network dials. |
| **`E2E-REC-02`** | **Compressed Upstream (`gzip`) Handling** | Upstream sends `gzip`-compressed JSON; verify YAML cassette stores human-readable plaintext UTF-8 JSON with stale encoding headers stripped, and offline replay returns clean JSON decoded seamlessly by clients. |
| **`E2E-REC-03`** | **Unbuffered SSE Capture, Timed Replay & Fast Mode** | Upstream emits 10 SSE chunks spaced 40 ms apart; verify online record flushes chunk 1 before chunk 5 is emitted; shut down upstream; verify timed offline replay reproduces chunk cadence and `--fast-stream` completes instantaneously while preserving chunk boundaries. |
| **`E2E-REC-04`** | **Aborted Stream Recording Guard** | Interrupt upstream mid-SSE during `record` mode; verify client sees expected stream error and **no partial cassette** is persisted to `.mockforge/cassettes/` or SQLite. |
| **`E2E-REC-05`** | **Fresh Git Clone Index Rebuild** | Delete `.mockforge/index.db` while retaining `.mockforge/cassettes/`; restart MockForge in `replay` mode; verify SQLite index rebuilds automatically and all previously recorded endpoints replay immediately. |
| **`E2E-REC-06`** | **Replay Miss Diagnostic Accuracy** | Query an unrecorded payload against a recorded route in `replay` mode; verify zero upstream traffic and clear `502` response identifying the matching route template and differing JSON field. |

---

### 3.3 Suite 3 — Stateful APIs, Signed Webhooks & Programmable Chaos

| Test ID | Scenario | End-to-End Assertions |
| :--- | :--- | :--- |
| **`E2E-CHA-01`** | **Multi-Step Stateful Resource & Pagination Consistency** | Execute `POST /v1/orders` → capture returned ID (`order_...`) → `GET /v1/orders/<id>` → `POST /authorize` → `POST /capture` → `GET /v1/orders/<id>` + list query pagination (`limit`, `starting_after`); verify consistent IDs, status transitions, and cursors 100% offline. |
| **`E2E-CHA-02`** | **Cryptographic Async Webhook Delivery** | Local webhook server running genuine **Razorpay**, **Stripe**, and **Twilio** HMAC verification logic receives asynchronous callbacks on `localhost` triggered by `capture`; verify valid signatures, timestamp freshness (`Stripe-Signature`), and proxy bypass (`NO_PROXY`). |
| **`E2E-CHA-03`** | **Webhook Chaos (Delay, Duplicates, Out-of-Order)** | Configure duplicate (`count: 2`, `3s` gap) and out-of-order rules; verify exact duplicate signed deliveries test app idempotency and out-of-order events invert delivery sequence (`payment.captured` before `payment.authorized`). |
| **`E2E-CHA-04`** | **API Retry Sequence & Malformed JSON** | Configure `fail_attempts: 2, fail_status: 429, Retry-After: 1`; verify calls 1–2 return `429`, call 3 returns `200 OK`; separately verify `malformed_json: true` triggers JSON parser failure on client. |
| **`E2E-CHA-05`** | **Mid-Stream SSE Drops (HTTP/1.1 & HTTP/2)** | Replay 30-chunk SSE stream with `sse_drop_at_chunk: 12`; verify client receives chunks 1..12 cleanly and aborts before chunk 13 via TCP `RST` (HTTP/1.1) or `RST_STREAM` (HTTP/2, leaving concurrent sibling `h2` streams intact). |
| **`E2E-CHA-06`** | **Live Config Hot Reload & Rollback** | Modify `mockforge.yaml` live to enable a `503` rule → next request returns `503` without restart; write malformed YAML → proxy logs warning and retains prior valid rules cleanly. |

---

### 3.4 Suite 4 — AI "Cache-Once" Synthesis & NL Scenario Compiler

| Test ID | Scenario | End-to-End Assertions |
| :--- | :--- | :--- |
| **`E2E-AI-01`** | **Schema Inference -> Cache-Miss Synth -> Free Hit 2+** | Record sample Razorpay/Stripe fixtures, verify `.mockforge/schemas/` infers ID prefixes (`pay_`/`order_`), minor-unit currency, and error envelopes; hit unrecorded endpoint with mock LLM server running (counter = `1`, `AI-SYNTH` tag, `jsonschema/v6` pass, `source: synthesized` saved); stop mock LLM server; hit endpoint again → replays `< 2 ms` offline (`0` LLM calls). |
| **`E2E-AI-02`** | **Validation Repair & Corrupt Output Rejection** | Mock LLM returns invalid JSON schema on attempt 1 and valid JSON on repair attempt 2 → succeeds and caches; when invalid across all retries → returns `502` with zero cassettes written. |
| **`E2E-AI-03`** | **Concurrent Miss Singleflight & Pre-LLM Scrubbing** | Fire 10 simultaneous unrecorded calls with live-shaped Bearer tokens → mock LLM receives exactly `1` call containing **only** scrubbed placeholders (`{{REDACTED_BEARER}}`) via direct proxy-bypass transport. |
| **`E2E-AI-04`** | **NL Scenario Compilation to Local Execution** | Run `mockforge scenario "..." --apply` against mock LLM compiler; shut down LLM; run compiled scenario (`429` retry + duplicate webhook) purely locally in `replay` mode. |

---

### 3.5 Suite 5 — Drift Verification (`verify`) & Interactive TUI (`tui`)

| Test ID | Scenario | End-to-End Assertions |
| :--- | :--- | :--- |
| **`E2E-VER-01`** | **Structural Drift Detection & Mutating Guard** | Verify v1 cassettes against updated v2 upstream server: detects `ADDED_FIELD`, `REMOVED_FIELD`, `TYPE_CHANGED`, ignores changed IDs/timestamps, re-hydrates env auth transiently in memory (cassette files unchanged), skips mutating routes without `--allow-mutating`, logs `verify_runs`, and exits `1` under `--strict --json`. |
| **`E2E-TUI-01`** | **Non-Blocking Telemetry, Live Toggle & One-Key Re-Record** | Drive 1,000+ RPS proxy burst into ring-buffered TUI EventBus without proxy slowdown; toggle chaos rules live; press `r` to force single-endpoint re-record against updated upstream and verify subsequent offline replay uses updated cassette; verify failed offline re-record preserves prior valid cassette. |
| **`E2E-TUI-02`** | **TTY Multiplexing & Clean Terminal Restore** | Verify child stdout/stderr routes into App Logs pane cleanly under `mockforge wrap`, `--no-tui` falls back cleanly in piped CI, and `SIGINT` restores terminal raw state and exits with child's exit code. |

---

## 4. Cross-Runtime & Cross-Platform Polyglot Smoke Matrix

Every row below runs using **real subprocesses under `mockforge wrap`** on both **macOS (`darwin`)** and **Windows (`windows`)** runners with zero application code changes:

| Runtime / Client | Tested Scenarios | macOS | Windows |
| :--- | :--- | :---: | :---: |
| **Node.js (`https`, `axios`, native `fetch`)** | `NODE_EXTRA_CA_CERTS` + `NODE_USE_ENV_PROXY` allowlisted HTTPS, SSE chunk reading, passthrough public CA trust, signed webhook Express/HTTP server, `SIGINT` process-group cleanup. | Required | Required |
| **Python (`requests` & `httpx`)** | Merged `REQUESTS_CA_BUNDLE` & `SSL_CERT_FILE` validating both allowlisted MITM and non-allowlisted passthrough servers, streaming SSE iteration, retry recovery, HMAC verification. | Required | Required |
| **`curl`** | `HTTPS_PROXY` + `SSL_CERT_FILE` GET/POST, compressed response handling, `-N` unbuffered SSE streaming, non-zero exit propagation. | Required | Required |
| **Go (`net/http`)** | Proxy routing via `HTTPS_PROXY`; verifies Windows trust handling and confirms `doctor` surfaces macOS `Security.framework` advisory clearly. | Advisory / Proxy Check | Required |

---

## 5. Security, Privacy & Resource Hygiene Audits

### 5.1 Pre-Persistence & Runtime Secret Audit
Run an automated end-to-end audit after executing all E2E suites using synthetic live-shaped credentials (Bearer JWTs, `sk-proj-...`, `sk_live_...`, `rzp_live_...`, `AIza...`, `AKIA...`, `Set-Cookie` headers, and high-entropy secrets):
* **Filesystem Scan**: Assert zero occurrences of any raw test secret across `.mockforge/cassettes/**`, `.mockforge/schemas/**`, `.mockforge/index.db`, and `mockforge.yaml`.
* **LLM & Log Scan**: Assert zero occurrences of raw test secrets in mock LLM received prompts and proxy `stderr` / TUI event payloads.
* **Key Isolation Check**: Assert `ca.key` maintains `0600` permissions, never appears in `wrap` child env vars, and no global OS root trust store was modified.

### 5.2 Concurrency, Memory & Descriptor Leak Audit
* **Race Detector**: Run full package and E2E suites under `go test -race ./...` with zero data race reports.
* **Goroutine & FD Baseline Check**: Run sustained mixed HTTP/1.1, HTTP/2, SSE, chaos-abort, and webhook workload, shut down proxy gracefully, and assert `runtime.NumGoroutine()` and open socket/file-descriptor counts return cleanly to baseline with zero leaked timers or SQLite locks (`PRAGMA wal_checkpoint(TRUNCATE)` succeeds cleanly).

---

## 6. Performance Benchmarks & SLA Targets

| Benchmark Metric | Target SLA | Measurement Method |
| :--- | :--- | :--- |
| **Offline Replay Proxy Overhead (HTTP/1.1 & HTTP/2)** | **`< 2 ms` P95** | Loopback `go test -bench` across 1,000 cached requests (chaos latency disabled) |
| **Warm SNI Leaf Cert LRU Hit** | **`< 0.1 ms`** | In-memory `golang-lru/v2` lookup microbenchmark |
| **Cold ECDSA P-256 Leaf Cert Mint** | **`< 5 ms`** | Concurrent handshake singleflight microbenchmark |
| **Unbuffered SSE First-Chunk Flush Latency** | **`< 2 ms` overhead** | Delta between upstream chunk emit and client read |
| **SQLite Index Rebuild (1,000 YAML Cassettes)** | **`< 500 ms`** | Cold startup rebuild benchmark with deleted `index.db` |

---

## 7. CI/CD & Release Binary Qualification

1. **GitHub Actions CI (`.github/workflows/ci.yml`)**:
   * Runs `go mod verify`, `go vet ./...`, `go test -race ./...`, full `test/e2e/`, and polyglot `wrap` smoke checks on both `macos-latest` and `windows-latest`.
2. **GoReleaser Dry-Run & Artifact Inspection (`.goreleaser.yaml`)**:
   * Execute snapshot build verifying static (`CGO_ENABLED=0`) archives for all 4 targets: `darwin/arm64`, `darwin/amd64`, `windows/arm64`, `windows/amd64`.
   * Verify SHA-256 `checksums.txt` matches archives, zero external dynamic C libraries are linked, and executing `--help`, `version`, `init`, and `doctor` on the packaged binary succeeds out of the box.

---

## 8. Final `v1.0.0` Production Sign-Off Checklist

MockForge `v1.0.0` is cleared for release only when every gate below passes:

* [ ] **Gate 1 (Static & Race)**: `go vet ./...` and `go test -race ./...` pass with zero warnings across all packages.
* [ ] **Gate 2 (TLS & Protocol E2E)**: Suites `E2E-TLS-01`..`04` and `E2E-REC-01`..`06` pass (`< 2 ms` offline replay, HTTP/1.1 + `h2`, raw passthrough, SSE timing, gzip, SQLite rebuild).
* [ ] **Gate 3 (State, Webhook, Chaos & AI E2E)**: Suites `E2E-CHA-01`..`06`, `E2E-AI-01`..`04`, `E2E-VER-01`, and `E2E-TUI-01`..`02` pass end-to-end.
* [ ] **Gate 4 (Polyglot Matrix)**: Unmodified Node.js, Python (`requests` & `httpx`), and `curl` apps pass under `mockforge wrap` on both macOS and Windows.
* [ ] **Gate 5 (Security & Hygiene)**: Zero raw secrets persisted on disk/logs/LLM prompts, `ca.key` protected, zero goroutine/FD leaks.
* [ ] **Gate 6 (Performance & Release)**: P95 `< 2 ms` replay benchmark confirmed, macOS & Windows CI green, and GoReleaser `CGO_ENABLED=0` static binaries verified.
