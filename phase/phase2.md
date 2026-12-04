# Phase 2: Semantic Fingerprinting, Secret Scrubbing, Cassette Recording & Offline Replay

| Metadata | Value |
| :--- | :--- |
| **Phase** | Phase 2 — Deterministic Record, Redact & Sub-2ms Offline Replay |
| **Companion Docs** | [README.md](../README.md) • [PRD.md](../docs/PRD.md) • [TRD.md](../docs/TRD.md) • [phase0.md](phase0.md) • [phase1.md](phase1.md) |
| **Packages in Scope** | `matcher/`, `redact/`, `store/`, `proxy/` (pipeline hook), `app/`, `doctor/`, `cmd/mockforge/` |
| **CLI Commands Delivered** | `mockforge record`, `mockforge replay`, `--mode` (`auto` \| `record` \| `replay`) on `mockforge wrap` |
| **Prerequisite** | Phase 1 (`ca/`, `proxy/`, `doctor/`, `app/`, `init`, `wrap`) passing all gates |

---

## 1. Phase 2 Objective, Architectural Role & Scope

Phase 2 transforms MockForge from a transparent Phase 1 forwarding proxy into a **deterministic record-and-replay virtualization engine**. Instead of calling upstream APIs on every reload or test run, MockForge normalizes incoming requests into semantic fingerprints, scrubs all sensitive credentials before touching disk, stores human-readable cassettes alongside a pure-Go SQLite lookup index, and replays future matching hits—including token-by-token SSE streams—offline in under `2 ms` at `$0` cost.

### Scope Boundary Matrix

| Included in Phase 2 | Deferred to Later Phases |
| :--- | :--- |
| Semantic request canonicalization & SHA-256 fingerprinting (`matcher/`) | Stateful resource ID tracking & transitions (`state/` — Phase 3) |
| Route-template resolution (`/v1/orders/:id`) | Async HMAC-signed webhook scheduling (`webhook/` — Phase 3) |
| Multi-pass secret & PII redaction via regex + Shannon entropy (`redact/`) | Fault, latency, retry & mid-stream drop chaos (`chaos/` — Phase 3) |
| Git-friendly YAML/JSON cassette persistence + pure-Go SQLite WAL index (`store/`) | Automatic JSON Schema inference & AI cache-miss synth (`synth/` — Phase 4) |
| Streaming SSE/chunked capture with `delta_ms` inter-chunk timing | Natural-language scenario compiler (`mockforge scenario` — Phase 4) |
| Compressed body (`gzip`/`deflate`) normalization & binary fallback handling | Live schema drift verification (`verify/` — Phase 5) |
| `record`, `replay`, and `auto` modes + `mockforge record` / `mockforge replay` | Interactive Bubble Tea TUI dashboard (`tui/` — Phase 5) |

---

## 2. End-to-End Phase 2 System Flow

### 2.1 Phase 2 Architecture & Package Integration

```mermaid
flowchart TB
    Proxy["proxy/: Decrypted HTTP/1.1, HTTP/2 & SSE Request"] --> Matcher["matcher/: Canonicalizer, Route Templates & SHA-256 Fingerprint"]
    Matcher --> Mode{"Operating Mode"}

    Mode -->|Record Mode| ForwardUp["Forward to Real Upstream (Tee Stream)"]
    Mode -->|Replay or Auto Mode| Lookup["store/: Query SQLite Index (.mockforge/index.db)"]

    Lookup -->|Cache Hit| ReadCassette["Load YAML/JSON Cassette (or Hot Cache)"]
    ReadCassette --> StreamReplay["Replay Response or Timed SSE Chunks (< 2 ms)"]

    Lookup -->|Miss in Auto Mode| ForwardUp
    Lookup -->|Miss in Replay Mode| Miss502["Return 502 with Route Mismatch Diagnostic"]

    ForwardUp -->|"Complete Response + delta_ms Chunks"| Redact["redact/: 4-Pass Regex + Shannon Entropy Scrubber"]
    Redact --> WriteStore["store/: Atomic YAML/JSON Write + SQLite Upsert"]
    WriteStore --> Deliver["Response Streamed to Dev App"]
```

### 2.2 Record-Once & Offline Replay Sequence

```mermaid
sequenceDiagram
    participant App as Wrapped Dev App
    participant Proxy as MITM Proxy
    participant Matcher as Semantic Matcher
    participant Store as Cassette Store and SQLite
    participant Redact as Secret Scrubber
    participant Up as Real Upstream API

    Note over App,Up: Hit 1 - Auto or Record Mode (Online)
    App->>Proxy: POST /v1/chat/completions with Bearer key and timestamp
    Proxy->>Matcher: Normalize headers, route, and sorted JSON body
    Matcher-->>Proxy: Canonical SHA-256 fingerprint
    Proxy->>Store: Lookup fingerprint in SQLite index
    Store-->>Proxy: Cache Miss
    Proxy->>Up: Forward original request with real Authorization header
    loop Streaming Upstream Chunks
        Up-->>Proxy: SSE token chunk
        Proxy-->>App: Flush chunk immediately while recording delta_ms
    end
    Proxy->>Redact: Scrub headers, cookies, API keys, and high-entropy tokens
    Redact-->>Store: Clean scrubbed interaction
    Store->>Store: Write YAML cassette atomically and upsert SQLite index

    Note over App,Up: Hit 2 - Replay Mode (100% Offline, Wi-Fi Off)
    App->>Proxy: POST /v1/chat/completions with new request_id and timestamp
    Proxy->>Matcher: Normalize and compute SHA-256 fingerprint
    Matcher-->>Proxy: Same canonical SHA-256 fingerprint
    Proxy->>Store: Lookup fingerprint in SQLite index
    Store-->>Proxy: Cache Hit (< 2 ms)
    loop Recorded SSE Chunks
        Store-->>Proxy: Chunk payload + delta_ms
        Proxy-->>App: Flush chunk with preserved timing (0 upstream calls)
    end
```

### 2.3 Canonical Request Fingerprinting Pipeline

```mermaid
flowchart LR
    Raw["Raw Decrypted Request"] --> N1["1. Normalize Method & Host (lowercase, strip :443/:80)"]
    N1 --> N2["2. Resolve Route Template (/v1/orders/:id)"]
    N2 --> N3["3. Strip Hop-by-Hop & Volatile Headers (Auth, Date, X-Request-Id)"]
    N3 --> N4["4. Filter & Sort Query Parameters"]
    N4 --> N5["5. Parse JSON Body (UseNumber) -> Strip Dynamic Fields -> Sort Keys"]
    N5 --> N6["6. Encode Canonical Frame -> SHA-256 Hex Fingerprint"]
```

### 2.4 Mode & Recording Disposition State Machine

```mermaid
stateDiagram-v2
    [*] --> RequestParsed : Decrypted HTTP Request
    RequestParsed --> Fingerprinted : Canonical Hash Computed
    Fingerprinted --> RecordUpstream : Mode = record
    Fingerprinted --> IndexCheck : Mode = auto or replay
    IndexCheck --> ReplayServing : SQLite Hit
    IndexCheck --> AutoUpstream : SQLite Miss (Mode = auto)
    IndexCheck --> MissDiagnostic : SQLite Miss (Mode = replay)
    RecordUpstream --> CaptureComplete : Upstream EOF Reached Cleanly
    AutoUpstream --> CaptureComplete : Upstream EOF Reached Cleanly
    RecordUpstream --> CaptureAborted : Client Cancel or Upstream Stream Error
    AutoUpstream --> CaptureAborted : Client Cancel or Upstream Stream Error
    CaptureComplete --> ScrubbedAndPersisted : Redact Secrets -> Write YAML + SQLite
    CaptureAborted --> Discarded : Never Persist Partial Cassette
    ReplayServing --> [*]
    ScrubbedAndPersisted --> [*]
    MissDiagnostic --> [*]
```

---

## 3. Detailed Subsystem Specifications

### 3.1 Operating Modes & CLI Commands (`cmd/mockforge/`, `app/`)

| Mode / Command | Behavior on Cache Hit | Behavior on Cache Miss | Upstream Network Calls |
| :--- | :--- | :--- | :--- |
| **`auto`** (default in `wrap`) | Replays local cassette in `< 2 ms`. | Forwards to real upstream, scrubs secrets, persists cassette, replays on all future hits. | Only on first unrecorded miss. |
| **`record`** (`mockforge record` / `--mode record`) | Forwards to real upstream and updates/overwrites the matching cassette with fresh data. | Forwards to real upstream, scrubs secrets, and persists new cassette. | Always calls upstream. |
| **`replay`** (`mockforge replay` / `--mode replay`) | Replays local cassette in `< 2 ms` completely offline. | Returns `502 Bad Gateway` with diagnostic report identifying closest route match (AI synthesis plugs in here in Phase 4). | **Zero** outbound calls guaranteed. |

#### CLI Additions in Phase 2
* **`mockforge record`**: Runs standalone proxy in `record` mode (`--port`, `--config`, `--allowlist`).
* **`mockforge replay`**: Runs standalone proxy strictly offline in `replay` mode (`--port`, `--config`, `--strict`, `--fast-stream`).
* **`mockforge wrap --mode <auto|record|replay>`**: Allows overriding `mockforge.yaml` mode per run without editing config files, plus `--fast-stream` to skip SSE `delta_ms` sleeps during rapid CI runs.

---

### 3.2 Semantic Request Canonicalizer & Fingerprinter (`matcher/`)

Naive URL + raw-body hashing breaks on real-world SDKs because clients inject rotating JWTs, timestamps, UUIDs, request IDs, idempotency keys, and unordered JSON map keys. `matcher/` solves this with a deterministic, configurable normalization pipeline:

| Stage | Normalization Rules |
| :--- | :--- |
| **1. Method & Host** | Uppercase HTTP method; lowercase hostname; strip default ports (`:443` for HTTPS, `:80` for HTTP). |
| **2. Route Template Resolution** | Evaluate `matching.route_templates` using a priority segment matcher (exact literal segments outrank `:param` variables, which outrank `*` wildcards). Maps `/v1/orders/order_9812` to `/v1/orders/:id` while extracting captured parameters (`id = order_9812`) for Phase 3 state hydration. Unmatched paths fall back to their normalized raw path. |
| **3. Header Filtering** | Drop all hop-by-hop headers and case-insensitive matches against `matching.ignore_headers` (default: `Authorization`, `Proxy-Authorization`, `X-Request-Id`, `Date`, `User-Agent`, `Cookie`). Sort remaining semantic headers lexicographically by lowercase name and normalized value. |
| **4. Query Parameter Canonicalization** | Remove configured ignored query parameters (e.g., `ts`, `nonce`, `_t`), sort query keys alphabetically, and sort repeated values per key. |
| **5. Body Canonicalization** | Dispatch by `Content-Type`: **JSON** bodies decode with exact number preservation (`UseNumber`), recursively delete any key listed in `matching.ignore_json_fields` (`timestamp`, `created_at`, `updated_at`, `nonce`, `request_id`, `idempotency_key`), sort all object keys deterministically, and serialize compactly without whitespace. **Form-urlencoded** bodies sort keys and values. **Text/Binary** bodies hash trimmed or raw bytes cleanly. |
| **6. Digest Computation** | Concatenate normalized fields with unambiguous length/newline delimiters and emit lowercase 64-character SHA-256 hex digest. |

#### Mismatch Diagnostics on Replay Miss
When a lookup misses in `replay` mode, `matcher/` queries `store/` for cassettes sharing the same `(host, method, route_template)` so the `502` error response explains *why* the request missed (e.g., matching route found, differing JSON field `model: "gpt-4o"` vs recorded `"gpt-4o-mini"`).

---

### 3.3 Deterministic Secret & PII Scrubber (`redact/`)

Redaction executes **unconditionally in memory before any cassette file or SQLite row is written**. Both request and response artifacts (headers, query strings, JSON fields, plain text, and SSE chunks) pass through four deterministic scrubbing layers:

| Pass | Detection Mechanism | Placeholder / Output Behavior |
| :--- | :--- | :--- |
| **Pass 1: Header & Cookie Scrubbing** | Exact case-insensitive match on sensitive HTTP headers (`Authorization`, `Proxy-Authorization`, `X-Api-Key`, `Api-Key`, `Cookie`, `Set-Cookie`, `X-Razorpay-Signature`, `Stripe-Signature`, `X-Twilio-Signature`). | Replaced with typed placeholders (`{{REDACTED_BEARER}}`, `{{REDACTED_API_KEY}}`, `{{REDACTED_COOKIE}}`, `{{REDACTED_SIGNATURE}}`) so header presence stays documented without exposing values. |
| **Pass 2: Known Provider Token Patterns** | Compiled regex rules for common credential formats: OpenAI (`sk-...`, `sk-proj-...`), Stripe (`sk_live_...`, `sk_test_...`, `rk_...`, `whsec_...`), Razorpay (`rzp_live_...`, `rzp_test_...`), Google (`AIza...`), Slack (`xox...`), AWS (`AKIA...`), and JWTs (`eyJ...`). | Matched substrings replaced inline with provider/token-type placeholders (preserving surrounding JSON or SSE text structure). |
| **Pass 3: Sensitive Key-Name Traversal** | Recursive JSON & URL-query walk matching key patterns (`secret`, `token`, `password`, `api_key`, `private_key`, `access_key`, `client_secret`, `webhook_secret`, `refresh_token`). | Non-empty string values under matching keys replaced with `{{REDACTED_SECRET}}`. |
| **Pass 4: Shannon Entropy Scanner** | Tokenizes unbroken strings (`length >= 20`, no whitespace) and computes base-2 Shannon entropy (`H`). Values meeting threshold (`H >= 4.5` bits/char) are redacted—while explicitly exempting safe structured formats (standard UUIDs, ISO-8601 timestamps, `https://` URLs, SHA-256 fingerprints, and normal prose). | High-entropy unknown secrets replaced with `{{REDACTED_HIGH_ENTROPY}}`. |

#### Streaming SSE Scrubbing Rule
Each captured SSE chunk (`data: ...`) passes through Pass 2, Pass 3 (if valid JSON payload inside `data:`), and Pass 4 before persistence, guaranteeing tokens or session IDs echoed back in streaming responses never leak to disk.

---

### 3.4 Dual-Layer Cassette Store & SQLite Index (`store/`)

#### Storage Layout & Format
* **Git-Committable Source of Truth**: Human-readable YAML (default) or JSON files written under `<storage.dir>/cassettes/<host>/<method>_<route_slug>_<short_hash>.yaml`.
* **Embedded Lookup Index**: Pure-Go SQLite database (`modernc.org/sqlite`, zero CGO) stored at `<storage.dir>/index.db` (gitignored).
* **SQLite Configuration**: WAL journal mode (`PRAGMA journal_mode = WAL`), `PRAGMA synchronous = NORMAL`, `PRAGMA busy_timeout = 5000`, and `PRAGMA foreign_keys = ON` to support high-concurrency proxy reads alongside recording writes.

#### Cassette Artifact Contents
Each cassette captures a complete, self-contained interaction record:
* **Metadata**: `version`, `fingerprint`, `host`, `route_template`, `source` (`recorded`), `scrubbed: true`, `recorded_at` (RFC 3339 UTC).
* **Normalized Request**: `method`, `path`, sanitized `query`, scrubbed `headers`, and canonical `body` (or base64 marker for binary requests).
* **Recorded Response**: `status`, scrubbed `headers` (with uncompressed body semantics), `streaming` flag, and either full `body` (text/JSON or base64-encoded binary) or ordered `chunks[]` with `delta_ms` and `data`.

#### Content-Encoding, Charset & Binary Safety
* **Upstream Compression Handling**: Upstream APIs frequently return `Content-Encoding: gzip` or `deflate` even for JSON payloads. During recording, MockForge decompresses the upstream response transparently before scrubbing and saving readable UTF-8 YAML, stripping stale `Content-Encoding` / `Content-Length` headers from the saved cassette so diffs remain readable in Git and replay recalculates clean headers.
* **Binary Payloads**: Non-UTF-8 or binary content types (`image/*`, `application/octet-stream`, `application/pdf`) are stored cleanly with explicit `body_encoding: base64` (subject to configurable max capture size) so YAML files never break UTF-8 encoding.

#### Atomic Persistence & Concurrency Control
* **Atomic File Write**: Writes serialized cassette bytes to a temporary file in `.mockforge/tmp/`, flushes, and performs an atomic rename to target cassette path—ensuring Ctrl+C mid-write never produces half-written YAML.
* **Singleflight / Per-Fingerprint Locking**: Concurrent cache misses for the exact same canonical fingerprint serialize cassette writes cleanly so SQLite and filesystem state never collide.
* **In-Memory Replay Cache**: Optionally caches parsed cassette responses in memory (keyed by fingerprint + file mtime) to keep repeated replay lookups reliably well below the `< 2 ms` P95 target.
* **Automatic Index Rebuild**: On startup, if `index.db` does not exist (e.g., fresh repository clone) or via explicit rebuild, `store/` walks `.mockforge/cassettes/` and repopulates SQLite tables deterministically from disk YAML/JSON files.

---

### 3.5 Streaming Capture, Incomplete Stream Protection & Timed Replay (`proxy/` + `store/`)

* **Non-Buffering Capture**: Upstream response chunks stream immediately to the client via `http.Flusher` (matching Phase 1) while being teed into an in-memory capture buffer recording exact inter-chunk `delta_ms`.
* **Incomplete Recording Guard**: If the upstream connection drops unexpectedly mid-stream or the client cancels before `EOF` / SSE `[DONE]`, the incomplete buffer is **discarded** and never written to disk—preventing broken partial recordings from poisoning future offline replays.
* **Timed Offline Replay**: In `replay` / `auto` hit mode, each stored chunk waits for its recorded `delta_ms` via a context-cancellable timer (exiting immediately if client disconnects) before writing and flushing. Passing `--fast-stream` skips artificial `delta_ms` delays for rapid automated tests.

---

### 3.6 Lifecycle & Diagnostics Updates (`app/`, `doctor/`)

* **`app/` Wiring**: Initializes `store/` (opens SQLite WAL + runs schema migration / auto-rebuild if missing), creates `matcher/` and `redact/`, installs the Phase 2 interception pipeline into `proxy/`, and executes `PRAGMA wal_checkpoint(TRUNCATE)` + clean DB close during graceful shutdown.
* **`doctor/` Additions**:
  * **`DOC-08` (SQLite Index Health)**: Checks `.mockforge/index.db` exists (or parent dir writable) and passes `PRAGMA integrity_check`.
  * **`DOC-09` (Cassette Hygiene Audit)**: Scans existing `.mockforge/cassettes/` files for `scrubbed: false` or accidental unredacted high-entropy secrets and warns before Git commits.

---

## 4. Edge Cases & Failure Handling Matrix

| Scenario | Expected Phase 2 Behavior |
| :--- | :--- |
| **Upstream returns `gzip`-compressed JSON** | Proxy relays cleanly to client, decompresses for secret scrubbing & readable YAML storage, and replays valid response without `Content-Encoding` mismatch. |
| **JSON request contains large integer IDs or monetary values (`50000`)** | `UseNumber()` preserves exact numeric representation during canonicalization and YAML/JSON persistence (never mangled into float scientific notation). |
| **Upstream or client aborts mid-SSE recording** | Stream error propagated cleanly to client; partial cassette discarded so corrupt streams are never cached. |
| **Teammate clones repo (`.mockforge/index.db` absent)** | Startup auto-detects existing cassettes on disk and rebuilds `index.db` automatically before serving first request. |
| **Replay cache miss in `replay` mode** | Zero outbound network calls made; returns `502 Bad Gateway` with diagnostic comparison against nearest matching route template. |
| **Two concurrent requests hit same unrecorded fingerprint in `auto` mode** | Atomic write + per-fingerprint lock prevent partial file overwrite or SQLite `SQLITE_BUSY` errors. |
| **Non-JSON or empty request body (`GET`, `DELETE`, `multipart/form-data`)** | Canonicalizer hashes method, host, route template, query, headers, and raw/form body cleanly without assuming JSON. |
| **Large binary response exceeds `max_capture_bytes`** | Streamed directly to client without OOM buffering; logs warning that payload exceeded cassette capture limit. |

---

## 5. Phase 2 End-of-Phase Testing & Verification Plan

Phase 2 verification exercises semantic matching determinism, secret scrubbing guarantees, SQLite/YAML persistence integrity, offline `< 2 ms` replay performance, and SSE streaming fidelity—all verified under `go test -race ./...`.

```mermaid
flowchart LR
    G1["Gate 1: Unit Tests (matcher/, redact/, store/)"] --> G2["Gate 2: Offline Record-Scrub-Replay E2E Suite (test/e2e/)"]
    G2 --> G3["Gate 3: Cross-Runtime & Latency Benchmarks (< 2 ms P95)"]
    G3 --> G4["Gate 4: Race Detector & Exit Gate Sign-Off"]
```

### 5.1 Unit Test Matrix

| Package | Test Suite Focus | Specific Assertions |
| :--- | :--- | :--- |
| **`matcher/`** | Canonicalization & Fingerprinting | Identical SHA-256 across reordered JSON keys, whitespace differences, rotated `Authorization` tokens, varying `X-Request-Id` / `timestamp` / `nonce`; distinct SHA-256 when semantic fields (`model`, `amount`, query filter) differ; exact numeric preservation (`50000` vs `50000.0`). |
| **`matcher/`** | Route Templates | Priority ordering (literal segment beats `:id` beats `*`), parameter extraction accuracy, unmatched route fallback. |
| **`redact/`** | Secret & PII Scrubber | Comprehensive corpus covering Bearer JWTs, OpenAI/Stripe/Razorpay/Google/Slack/AWS keys, cookies, sensitive JSON/query keys, high-entropy unknown strings, and SSE `data:` chunks—verifying zero raw secrets remain while normal prose, UUIDs, timestamps, and model names remain intact. |
| **`store/`** | YAML/JSON & SQLite WAL | Atomic temp-file rename write safety, YAML and JSON round-trip equality, gzip decompression storage, binary base64 encoding, concurrent read/write stress under `-race`, and full `index.db` deletion + rebuild recovery. |
| **`doctor/`** | `DOC-08` & `DOC-09` | Detects corrupted SQLite index and flags unredacted test fixtures cleanly. |

### 5.2 Automated E2E Record & Replay Integration Suite (`test/e2e/`)

All integration tests run completely offline using `httptest.NewTLSServer`:

1. **Full Record-Then-Offline-Replay Cycle (HTTP/1.1 & HTTP/2)**:
   * Run `auto`/`record` against live `httptest.NewTLSServer` (upstream call count = 1).
   * Shut down the upstream TLS server completely (`server.Close()`).
   * Switch to `replay` mode and issue semantically equivalent requests (with rotated `Authorization`, fresh `X-Request-Id`, new `timestamp`, and reordered JSON keys).
   * **Verify**: All requests return `200 OK` with exact expected response headers/bodies completely offline.
2. **Pre-Persistence Secret Scrubbing Audit**:
   * Record requests/responses containing live-shaped bearer tokens, API keys, cookies, and high-entropy secrets.
   * Inspect every generated YAML file under `.mockforge/cassettes/` and every row in `.mockforge/index.db`.
   * **Verify**: Zero raw secrets appear anywhere on disk; expected typed placeholders exist instead.
3. **SSE Timed Capture & Offline Streaming Replay**:
   * Upstream TLS server streams 5 SSE chunks with 50 ms spacing.
   * Record once, shut down upstream, replay offline in both standard timed mode and `--fast-stream` mode.
   * **Verify**: Standard timed replay delivers chunks progressively honoring recorded `delta_ms`; `--fast-stream` completes almost instantaneously while preserving exact chunk boundaries.
4. **Aborted Mid-Stream Recording Protection**:
   * Force upstream stream drop or client disconnect at chunk 2 of 5 during `record` mode.
   * **Verify**: No incomplete cassette is persisted to disk or indexed in SQLite.
5. **Compressed Upstream Response (`gzip`) Cycle**:
   * Upstream returns `gzip`-encoded JSON; verify stored YAML cassette contains readable plaintext JSON and subsequent offline replay returns valid JSON decoded cleanly by standard HTTP clients.
6. **Fresh Clone SQLite Rebuild Verification**:
   * Delete `.mockforge/index.db` while keeping `.mockforge/cassettes/`, restart proxy in `replay` mode, and verify requests still hit and replay immediately.
7. **Replay Miss Diagnostic Verification**:
   * Request an unrecorded endpoint in `replay` mode; verify zero upstream dials occur and proxy returns `502` containing actionable route/field mismatch details.

### 5.3 Cross-Runtime & Performance Verification

| Check | Verification Method & Target |
| :--- | :--- |
| **Cross-Runtime Record/Replay** | Wrap Node.js (`openai`/HTTP client or `fetch`), Python `requests`, and `curl` during a recording run against a local TLS test server, stop the upstream server, and verify all three runtimes succeed identically in `mockforge wrap --mode replay`. |
| **Replay Latency Benchmark** | `go test -bench` benchmark measuring 1,000 cached HTTP/1.1 & HTTP/2 replays over loopback; verify P95 proxy overhead stays strictly `< 2 ms`. |
| **Concurrency & Race Safety** | Parallel `auto` record misses, concurrent `replay` hits, and SSE streams run simultaneously under `go test -race ./...` with zero race warnings or SQLite lock failures. |
| **Build Hygiene** | `make vet`, `make lint`, and `make build` (`CGO_ENABLED=0`, verifying pure-Go `modernc.org/sqlite` compiles statically with no C compiler). |

### 5.4 Phase 2 Sign-Off Gate Checklist

Phase 2 is officially complete and ready for **Phase 3 (`state/`, `webhook/`, `chaos/`)** only when:
* [ ] Semantic fingerprinter reliably matches requests across volatile headers, dynamic timestamps/UUIDs/nonces, and reordered JSON keys.
* [ ] Deterministic secret scrubber removes 100% of test tokens, auth headers, cookies, and high-entropy secrets before writing cassettes.
* [ ] YAML/JSON cassettes and pure-Go SQLite WAL index (`modernc.org/sqlite`) pass atomic write, rebuild, and `-race` concurrency tests.
* [ ] Streaming SSE capture preserves chunk boundaries and `delta_ms`, discards aborted streams, and replays cleanly offline.
* [ ] Local offline replay achieves `< 2 ms` P95 latency overhead at `$0` upstream calls.
* [ ] Static binary compiles cleanly with `CGO_ENABLED=0` across macOS and Windows CI targets.
