# Technical Requirements Document (TRD): MockForge

| Metadata | Value |
| :--- | :--- |
| **Product** | MockForge |
| **Companion Docs** | [README.md](../README.md) • [PRD.md](PRD.md) |
| **Document Version** | `1.0` |
| **Status** | Technical Architecture & Implementation Specification |
| **Language & Runtime** | Go `1.23+` (`CGO_ENABLED=0`, Single Static Binary) |
| **Target Platforms** | `darwin/arm64`, `darwin/amd64`, `windows/arm64`, `windows/amd64` |

---

## 1. Technical Scope & Dependency Stack

This document defines the low-level architecture, package contracts, protocol handling, persistence schema, cryptographic specifications, concurrency model, and verification harness for **MockForge**.

### 1.1 Core Libraries & Tooling

| Subsystem | Library / Stdlib Package | Technical Role |
| :--- | :--- | :--- |
| **TLS & PKI** | `crypto/tls`, `crypto/x509`, `crypto/ecdsa`, `crypto/elliptic`, `hashicorp/golang-lru/v2` | Local ECDSA P-256 Root CA, dynamic SNI leaf cert signing, thread-safe in-memory LRU cert cache. |
| **HTTP / HTTP2 / SSE** | `net`, `net/http`, `golang.org/x/net/http2` | Explicit `CONNECT` proxy, raw TCP passthrough, ALPN `h2`/`http/1.1` framing, unbuffered SSE chunk streaming. |
| **Storage & Index** | `gopkg.in/yaml.v3`, `encoding/json`, `modernc.org/sqlite` | Human-readable Git-safe YAML/JSON cassettes + pure-Go SQLite lookup index (zero CGO). |
| **Schema & Validation** | Custom structural inferrer + `github.com/santhosh-tekuri/jsonschema/v6` | Traffic-derived Draft 2020-12 JSON Schemas, validation of AI outputs, structural drift diffing. |
| **Security & Signing** | `crypto/hmac`, `crypto/sha256`, `regexp`, Shannon entropy scanner | Multi-pass pre-persistence secret redaction and provider-compliant webhook HMAC signing. |
| **AI Providers** | Provider-agnostic `net/http` client (Gemini / Claude / OpenAI) | Structured JSON synthesis on cache miss and one-shot natural-language-to-YAML rule compilation. |
| **CLI & TUI** | `github.com/spf13/cobra`, `github.com/charmbracelet/bubbletea`, `github.com/charmbracelet/lipgloss` | Subcommands, non-blocking event-driven live dashboard, live chaos toggles, diagnostics. |
| **Build & Testing** | `testing` (`-race`), `net/http/httptest`, GitHub Actions, GoReleaser | Concurrent MITM TLS integration suites and cross-platform static binary releases. |

---

## 2. Target Repository & Package Architecture

MockForge follows Go standard project layout with strict acyclic dependencies between networking, matching, persistence, simulation, synthesis, and UI layers.

```text
mockforge/
├── cmd/mockforge/           # Entrypoint & Cobra command wiring
├── internal/
│   ├── config/              # mockforge.yaml loader, env interpolation, atomic hot-reload
│   ├── ca/                  # Root CA, SNI leaf minter, LRU cert cache, wrap env builder
│   ├── proxy/               # CONNECT listener, allowlist router, HTTP/1.1, HTTP/2 & SSE engine
│   ├── matcher/             # Header/JSON canonicalizer, route templates, SHA-256 fingerprinter
│   ├── store/               # Secret redactor, YAML/JSON cassette I/O, SQLite index & migrations
│   ├── state/               # In-memory resource state machine & pagination cursor tracker
│   ├── webhook/             # Async webhook scheduler & HMAC-SHA256 provider signers
│   ├── chaos/               # Atomic rule evaluator, retry counters, stream/TCP fault injectors
│   ├── synth/               # Schema inferrer, LLM structured client, jsonschema/v6 validator
│   ├── verify/              # Controlled live sampler & structural JSON schema diff engine
│   ├── tui/                 # Non-blocking event bus, Bubble Tea model & Lip Gloss views
│   └── doctor/              # CA, proxy bundle, port, SQLite, and LLM connectivity checks
├── docs/
│   ├── PRD.md
│   └── TRD.md
├── go.mod
└── README.md
```

### 2.1 Package Dependency DAG (Acyclic)

```mermaid
flowchart TD
    Main["cmd/mockforge"] --> Config["internal/config"]
    Main --> Doctor["internal/doctor"]
    Main --> TUI["internal/tui"]
    Main --> Proxy["internal/proxy"]
    Main --> Verify["internal/verify"]
    Main --> Synth["internal/synth"]

    Proxy --> CA["internal/ca"]
    Proxy --> Matcher["internal/matcher"]
    Proxy --> Chaos["internal/chaos"]
    Proxy --> Store["internal/store"]
    Proxy --> State["internal/state"]
    Proxy --> TUI

    State --> Webhook["internal/webhook"]
    Chaos --> Webhook
    Synth --> Store
    Synth --> Config
    Verify --> Store
    Verify --> Matcher
    Doctor --> CA
    Doctor --> Store
    Doctor --> Synth
```

---

## 3. Core Subsystem Technical Specifications

### 3.1 CA Manager, Leaf Minting & Subprocess Wrapping (`internal/ca/`)

#### Root CA Specification (`mockforge init`)
* **Key Algorithm**: ECDSA over NIST P-256 (`ecdsa.GenerateKey(elliptic.P256(), rand.Reader)`), chosen for sub-millisecond leaf signing latency compared to RSA-2048/4096.
* **Certificate Profile**:
  * X.509 v3 with `IsCA: true`, `BasicConstraintsValid: true`, `MaxPathLenZero: true` (root signs leaf certs directly).
  * `KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign`.
  * Serial Number: 128-bit positive random integer via `crypto/rand`.
  * Subject: `CN=MockForge Local Root CA`, `O=MockForge Dev`.
  * Validity: `notBefore = now - 5m` (clock-skew buffer), `notAfter = now + 10y`.
* **Storage Path & Permissions**:
  * Directory resolved via `os.UserConfigDir()` + `/mockforge` (`~/Library/Application Support/mockforge` or `~/.config/mockforge` on macOS/XDG, `%AppData%\mockforge` on Windows; configurable via `--config-dir`).
  * `ca.key` written with `0600` permissions; `ca.crt` written with `0644`.

#### Dynamic SNI Leaf Cert Minting & LRU Cache
* **Cache Structure**: `hashicorp/golang-lru/v2` (`*lru.Cache[string, *cachedCert]`) sized by default at `1024` entries.
* **Singleflight Deduplication**: Concurrent TLS handshakes for the same SNI host use `singleflight.Group` (or keyed mutex) so a cold cache miss mints the leaf certificate exactly once.
* **Leaf Certificate Profile**:
  * `KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment`.
  * `ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}`.
  * `DNSNames: []string{sniHost}` (or `IPAddresses` if `net.ParseIP(sniHost) != nil`).
  * Validity: `24 hours`, evicted early if `time.Until(leaf.NotAfter) < 1*time.Hour`.

#### Merged CA Bundle & Scoped Env Injection (`mockforge wrap`)
* **Trust Store Behavior**:
  * Node.js treats `NODE_EXTRA_CA_CERTS` as **additive** to its embedded Mozilla CA store.
  * OpenSSL, Python (`requests` / `httpx`), and `curl` treat `SSL_CERT_FILE` and `REQUESTS_CA_BUNDLE` as **replacing** the default trust bundle.
* **Mitigation**: During `init` / `wrap`, MockForge generates `<configDir>/ca-bundle.pem` by concatenating extracted host/Mozilla root certificates with MockForge's `ca.crt`, so wrapped clients still validate non-allowlisted public HTTPS endpoints seamlessly.
* **Injected Subprocess Variables**:
  * `HTTP_PROXY=http://127.0.0.1:<port>`
  * `HTTPS_PROXY=http://127.0.0.1:<port>`
  * `NO_PROXY=localhost,127.0.0.1,::1` (keeps local webhook callbacks and local DB calls direct)
  * `NODE_EXTRA_CA_CERTS=<configDir>/ca.crt`
  * `SSL_CERT_FILE=<configDir>/ca-bundle.pem`
  * `REQUESTS_CA_BUNDLE=<configDir>/ca-bundle.pem`

```mermaid
classDiagram
    class CertManager {
        +EnsureRootCA(dir string, force bool) error
        +MintLeaf(sni string) tls.Certificate
        +GetCertificate(hello ClientHelloInfo) tls.Certificate
        +MergedBundlePath() string
        +WrappedEnv(proxyAddr string) map
    }
    class LRUCache {
        +Get(host string) cachedCert
        +Add(host string, cert cachedCert)
    }
    CertManager --> LRUCache : caches leaf certs
```

---

### 3.2 MITM Proxy, HTTP/1.1, HTTP/2 & SSE Streaming (`internal/proxy/`)

#### Connection Lifecycle
1. Listener binds to `127.0.0.1:<port>` (default `8899`).
2. On incoming request:
   * If `req.Method == http.MethodConnect`:
     * Parse target `host:port`.
     * Check `AllowlistMatcher.Allows(host)` (supports exact match and wildcard `*.domain.tld`).
     * **If NOT allowlisted (`PASSTHROUGH`)**: Dial upstream via `net.DialTimeout("tcp", target, 10*time.Second)`, hijack client connection via `http.Hijacker`, write `HTTP/1.1 200 Connection Established\r\n\r\n`, and bridge bidirectionally with two `io.Copy` goroutines + `CloseWrite()` propagation. Emit `PASSTHROUGH` event to TUI.
     * **If allowlisted (MITM)**: Hijack client connection, write `HTTP/1.1 200 Connection Established\r\n\r\n`, wrap client `net.Conn` with `tls.Server(clientConn, &tls.Config{GetCertificate: ca.GetCertificate, NextProtos: []string{"h2", "http/1.1"}})`.
     * Perform `tlsConn.HandshakeContext(ctx)`.
     * Inspect `tlsConn.ConnectionState().NegotiatedProtocol`:
       * `"h2"` -> hand off `tlsConn` to `http2.Server.ServeConn(tlsConn, &http2.ServeConnOpts{Handler: mitmHandler})`.
       * `"http/1.1"` or `""` -> feed `tlsConn` via a single-connection `net.Listener` into `http.Server{Handler: mitmHandler}`.

```mermaid
sequenceDiagram
    participant Client as Wrapped App
    participant Listener as Proxy HTTP Listener
    participant Router as Allowlist Router
    participant TLS as tls.Server
    participant H2 as http2.Server
    participant H1 as http.Server
    participant Pipe as Request Pipeline

    Client->>Listener: CONNECT api.openai.com:443
    Listener->>Router: Match host against allowlist
    alt Non-allowlisted host
        Router-->>Client: 200 Connection Established
        Router->>Client: Raw TCP passthrough io.Copy
    else Allowlisted host
        Router-->>Client: 200 Connection Established
        Router->>TLS: Handshake with SNI GetCertificate and ALPN
        alt Negotiated h2
            TLS->>H2: ServeConn
            H2->>Pipe: ServeHTTP
        else Negotiated http/1.1
            TLS->>H1: Serve single-conn listener
            H1->>Pipe: ServeHTTP
        end
    end
```

#### Unbuffered SSE & Chunked Streaming Capture/Replay
* **Recording Streaming Responses**:
  * Check `Content-Type: text/event-stream` or `Transfer-Encoding: chunked`.
  * Read upstream response body incrementally using a `32 KiB` buffer (`resp.Body.Read(buf)`).
  * For each non-empty read: compute `deltaMs := time.Since(lastChunkTime).Milliseconds()`, immediately write bytes to downstream `ResponseWriter` and call `flusher.Flush()`, and append `{DeltaMs: deltaMs, Data: string(chunk)}` to an in-memory slice bounded by configurable `max_capture_bytes`.
* **Replaying Streaming Responses**:
  * Set status code and headers, flush headers immediately.
  * For each recorded `SSEChunk`: sleep `time.Duration(chunk.DeltaMs) * time.Millisecond` (cancellable via `req.Context().Done()` and bypassable when `fast_stream_replay: true`), write `chunk.Data`, and call `flusher.Flush()`.
* **Mid-Stream Fault Abortion**:
  * If chaos rule triggers `sse_drop_at_chunk == i` or `tcp_reset_mid_body`:
    * On **HTTP/1.1**: unwrap via `http.Hijacker` (`conn, _, err := w.(http.Hijacker).Hijack()`), set `SetLinger(0)` if `*net.TCPConn` (sending TCP `RST`), and close socket abruptly.
    * On **HTTP/2**: invoke `panic(http.ErrAbortHandler)` inside `ServeHTTP`, causing `golang.org/x/net/http2` to emit `RST_STREAM` without closing unrelated multiplexed streams on the same TCP connection.

---

### 3.3 Semantic Request Matching & Fingerprinting (`internal/matcher/`)

```mermaid
flowchart LR
    In["HTTP Request (Method, Host, Path, Query, Headers, Body)"] --> M1["1. Normalize Method & Host"]
    M1 --> M2["2. Resolve Route Template (/v1/orders/:id)"]
    M2 --> M3["3. Filter Ignored Headers & Sort Remaining"]
    M3 --> M4["4. Filter Ignored Query Params & Sort Keys/Values"]
    M4 --> M5["5. Parse JSON Body -> Strip Dynamic Keys -> Sort Object Keys"]
    M5 --> M6["6. Encode Canonical Payload -> SHA-256 Digest"]
```

1. **Host Normalization**: Lowercase `Host`, strip `:443` for HTTPS and `:80` for HTTP.
2. **Route Template Matching**: Longest-prefix / exact-segment priority tree matching literal segments first and `:param` / `*` wildcards second; extracted path params (`id -> order_9812`) pass into `state/` context without polluting the canonical fingerprint hash.
3. **Header Filtering**: Drop hop-by-hop headers (`Connection`, `Keep-Alive`, `Proxy-Authorization`, `Transfer-Encoding`) plus configured `matching.ignore_headers` (default: `Authorization`, `Date`, `X-Request-Id`, `User-Agent`, `Cookie`).
4. **JSON Canonicalization**:
   * Unmarshal JSON with `json.NewDecoder` using `UseNumber()` (preserving exact numeric representation without float64 precision loss).
   * Recursively traverse maps and arrays: delete any key matching `matching.ignore_json_fields` (e.g., `timestamp`, `created_at`, `nonce`, `uuid`, `idempotency_key`) or dynamic regex patterns (optional UUID/ISO-date auto-stripper).
   * Serialize deterministically with sorted map keys and zero insignificant whitespace.
   * For non-JSON bodies (`application/x-www-form-urlencoded`, raw text), normalize form key order or hash raw trimmed bytes.
5. **Digest Output**: `sha256(method + "\n" + host + "\n" + routeTemplate + "\n" + canonicalQuery + "\n" + canonicalHeaders + "\n" + canonicalBody)` encoded as lowercase 64-char hex.

---

### 3.4 Cassette Store, Secret Redaction & Pure-Go SQLite Index (`internal/store/`)

#### Dual-Layer Persistence
* **Source of Truth (Git-Committable)**: YAML/JSON cassette files under `.mockforge/cassettes/<host>/<route_slug>_<short_hash>.yaml`.
* **Fast Local Lookup Index**: `.mockforge/index.db` managed by `modernc.org/sqlite` (`CGO_ENABLED=0`), configured with:
  * `PRAGMA journal_mode = WAL;`
  * `PRAGMA synchronous = NORMAL;`
  * `PRAGMA busy_timeout = 5000;`
  * `PRAGMA foreign_keys = ON;`
* **Idempotent Index Rebuild**: If `.mockforge/index.db` is missing or gitignored on a teammate's clone, startup automatically scans `.mockforge/cassettes/` and repopulates SQLite tables in milliseconds.

#### SQLite Schema DDL

```sql
CREATE TABLE IF NOT EXISTS cassettes (
    fingerprint     TEXT PRIMARY KEY,
    host            TEXT NOT NULL,
    method          TEXT NOT NULL,
    route_template  TEXT NOT NULL,
    raw_path        TEXT NOT NULL,
    source          TEXT NOT NULL CHECK (source IN ('recorded', 'synthesized')),
    status_code     INTEGER NOT NULL,
    is_streaming    INTEGER NOT NULL DEFAULT 0,
    file_path       TEXT NOT NULL,
    scrubbed        INTEGER NOT NULL DEFAULT 1,
    recorded_at     TEXT NOT NULL,
    updated_at      TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_cassettes_lookup
    ON cassettes (host, method, route_template);

CREATE TABLE IF NOT EXISTS schemas (
    host            TEXT NOT NULL,
    method          TEXT NOT NULL,
    route_template  TEXT NOT NULL,
    json_schema     TEXT NOT NULL,
    conventions     TEXT NOT NULL,
    sample_count    INTEGER NOT NULL DEFAULT 1,
    updated_at      TEXT NOT NULL,
    PRIMARY KEY (host, method, route_template)
);

CREATE TABLE IF NOT EXISTS verify_runs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    host            TEXT NOT NULL,
    fingerprint     TEXT NOT NULL,
    drift_status    TEXT NOT NULL CHECK (drift_status IN ('clean', 'non_breaking', 'breaking', 'error')),
    diff_summary    TEXT NOT NULL,
    checked_at      TEXT NOT NULL
);
```

#### Deterministic Secret Scrubber Specification
Redaction runs synchronously **in memory before any YAML/JSON write or SQLite insertion**:

1. **Header & Cookie Pass**: Replaces `Authorization`, `Proxy-Authorization`, `X-Api-Key`, `Api-Key`, `Cookie`, `Set-Cookie`, and signature headers (`X-Razorpay-Signature`, `Stripe-Signature`) with typed placeholders (`{{REDACTED_BEARER}}`, `{{REDACTED_API_KEY}}`, `{{REDACTED_COOKIE}}`).
2. **Regex Pattern Pass**: Matches known secret formats (`sk-[A-Za-z0-9_-]{20,}`, `sk_(live|test)_[A-Za-z0-9]{16,}`, `rzp_(live|test)_[A-Za-z0-9]{14,}`, `AIza[0-9A-Za-z_-]{35}`, JWT `eyJ[A-Za-z0-9_-]+\.eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`, `xox[baprs]-...`).
3. **JSON Sensitive Key Pass**: Redacts string values whose key matches `(?i)(secret|token|password|api_key|private_key|access_key|client_secret)`.
4. **Shannon Entropy Pass**: Scans string tokens (`len >= 20`, no whitespace, excluding UUIDs, ISO timestamps, and URLs) computing base-2 Shannon entropy:
   * `H = -sum((count(c)/N) * log2(count(c)/N))`
   * Strings exceeding threshold (`H >= 4.5`) are scrubbed to `{{REDACTED_HIGH_ENTROPY}}`.

---

### 3.5 Stateful Resource Tracker & Signed Webhook Engine (`internal/state/`, `internal/webhook/`)

#### Stateful Resource State Machine (`internal/state/`)
* Protected by `sync.RWMutex` per workspace session.
* Stores `Entity{ID, ResourceType, Status, Attributes map[string]any, CreatedAt, UpdatedAt}`.
* **Flow Execution**:
  * `POST /v1/<resource>`: Generates deterministic or prefix-matched ID (`order_9812`), initializes state (`created`), persists entity in memory, injects generated ID into JSON response body.
  * `GET /v1/<resource>/:id`: Intercepts cassette replay body and hydrates dynamic state attributes (`id`, `status`, `updated_at`) from live entity state; returns `404` JSON error envelope if entity ID is unknown and strict state checking is enabled.
  * `POST /v1/<resource>/:id/<action>`: Validates transition against `state.resources.<name>.transitions` (e.g., `authorize -> authorized`, `capture -> captured`), mutates entity state atomically, and emits state-transition event to `webhook/`.
  * **Pagination Cursors**: Tracks `GET /v1/<resource>?starting_after=<id>&limit=<n>` slices over created in-memory entities when cursor tracking is active.

#### Async Webhook Scheduler & HMAC Signers (`internal/webhook/`)
* Bounded worker pool (`4` workers by default) consuming scheduled `WebhookJob` items via `time.AfterFunc` timers linked to server `ctx`.
* **Provider Signing Implementations**:
  * **Razorpay**: `X-Razorpay-Signature: hex(HMAC_SHA256(secret, bodyBytes))`
  * **Stripe**: `Stripe-Signature: t=<unix_sec>,v1=hex(HMAC_SHA256(secret, "<unix_sec>." + string(bodyBytes)))`
  * **Twilio**: `X-Twilio-Signature: base64(HMAC_SHA1(authToken, fullURL + sortedFormParams))` (matching Twilio's documented webhook validation spec)
  * **Generic**: Configurable `signature_header` with `hex(HMAC_SHA256(secret, bodyBytes))`.
* **Delivery & Chaos Scheduling**:
  * Applies configured `delay_ms` before dispatch.
  * When `duplicate: true`, schedules a second identical signed delivery (`delay_ms + duplicate_gap_ms`).
  * When `out_of_order_before` is configured, defers the earlier lifecycle event behind the later event's scheduled timestamp so the app receives e.g. `payment.captured` prior to `payment.authorized`.

---

### 3.6 Chaos & Fault Injection Engine (`internal/chaos/`)

```mermaid
flowchart TD
    In["Request + Matched Route"] --> Load["Atomic Load Snapshot (atomic.Pointer)"]
    Load --> Match{"Match Enabled Rule?"}
    Match -->|No| Pass["Pass to Replay / Record"]
    Match -->|Yes| Lat["Apply latency_ms + random jitter(0..jitter_ms)"]
    Lat --> Retry{"fail_attempts > 0?"}
    Retry -->|"atomic.Add(1) <= fail_attempts"| ErrResp["Return fail_status + fail_headers (429/502/503)"]
    Retry -->|"Attempts exceeded or 0"| Mal{"malformed_json == true?"}
    Mal -->|Yes| Trunc["Corrupt / Truncate JSON Response"]
    Mal -->|No| Stream{"sse_drop_at_chunk > 0 or tcp_reset_mid_body?"}
    Stream -->|Yes| Drop["Stream 1..K Chunks then Hijack Close / RST_STREAM"]
    Stream -->|No| Clean["Proceed with Clean Replay + Webhook Chaos"]
```

* **Zero-Lock Rule Swaps**: `ChaosEngine` stores active config in `atomic.Pointer[RuleSet]`. File-watcher reloads (`fsnotify` or polling) and TUI key toggles build a new immutable `RuleSet` and swap the pointer atomically without stalling in-flight requests.
* **Per-Route Retry Counters**: `sync.Map` mapping `ruleName + ":" + routeKey` -> `*atomic.Int64`, resettable via TUI keypress or CLI reload.

---

### 3.7 AI Schema Inferrer, Cache-Miss Synthesizer & NL Compiler (`internal/synth/`)

#### Automatic Structural Schema Inference
* Runs asynchronously on every newly recorded interaction (via `Record` or `Auto` mode) without blocking the client response.
* Merges structural JSON AST observations per `(host, method, route_template)`:
  * Tracks field presence frequency (`observedCount / totalSamples`) to distinguish `required` vs. optional fields.
  * Detects semantic conventions into `conventions` metadata:
    * ID prefixes (`^pay_`, `^order_`, `^chatcmpl-`, `^SM[0-9a-f]{32}$`).
    * Monetary unit conventions (integer minor units like `amount: 50000`, `currency: "INR"` / `"USD"`).
    * Timestamp formats (`RFC3339`, Unix epoch seconds).

#### Cache-Miss Synthesis & Schema Validation Loop

```mermaid
flowchart TD
    Miss["Replay Cache Miss"] --> Check{"synthesis.enabled == true?"}
    Check -->|No| Return502["Return 502 MockForge Unrecorded Miss"]
    Check -->|Yes| LoadSchema["Load Inferred Host Schema & Conventions from SQLite"]
    LoadSchema --> Call["Call Configured LLM (Gemini / Claude / OpenAI) with Structured JSON Output"]
    Call --> Parse["Parse Candidate HTTP Status, Headers & JSON Body"]
    Parse --> Val{"Validate Body with santhosh-tekuri/jsonschema/v6"}
    Val -->|Pass| Persist["Scrub & Write Synthetic Cassette (source=synthesized) + Update SQLite"]
    Persist --> Serve["Serve Response & Emit AI-SYNTH Event"]
    Val -->|Fail| Retry{"attempt < max_repair_retries?"}
    Retry -->|Yes| Repair["Send Validation Error Diagnostics to LLM"]
    Repair --> Parse
    Retry -->|No| Fallback["Return 502 Synthesis Validation Failed"]
```

* **Provider Abstraction (`LLMProvider` interface)**:
  * `GenerateJSON(ctx context.Context, systemPrompt, userPrompt string, responseSchema json.RawMessage) ([]byte, error)`
  * Concrete `net/http` adapters for **Google Gemini** (`responseMimeType: "application/json"`, `responseSchema`), **Anthropic Claude** (`tool_use` / structured JSON schema), and **OpenAI** (`response_format: json_schema`).
  * Configured strictly via standard env vars (`GEMINI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`).

#### Natural-Language Scenario Compiler (`mockforge scenario`)
* Reads all inferred host schemas + route templates for the project.
* Prompts the LLM once with MockForge's strict `ChaosRule` JSON Schema.
* Validates generated JSON rule against `jsonschema/v6`, converts cleanly to YAML via `gopkg.in/yaml.v3`, previews the diff to the developer (or applies directly with `--apply`), and saves to `mockforge.yaml`.

---

### 3.8 Schema Drift Verifier, Live TUI & Doctor (`internal/verify/`, `internal/tui/`, `internal/doctor/`)

#### Structural Drift Verification (`internal/verify/`)
* **Credential Re-hydration**: Reads scrubbed cassettes (containing `{{REDACTED_BEARER}}`) and resolves real auth tokens transiently in memory from `mockforge.yaml` environment bindings (never written back to disk).
* **Structural Diff Engine**:
  * Extracts recursive structural trees (`Object{fields}`, `Array{elemType}`, `String`, `Number`, `Boolean`, `Null`) from both the recorded cassette/schema and the live upstream response.
  * **Ignored**: Concrete runtime scalar values (IDs, dates, timestamps, token counts, latencies).
  * **Detected**:
    * `ADDED_FIELD` (non-breaking by default)
    * `REMOVED_FIELD` (breaking)
    * `TYPE_CHANGED` (breaking, e.g., `string` -> `integer` or `object` -> `array`)

#### Live TUI Architecture (`internal/tui/`)
* **Non-Blocking Telemetry**: Proxy publishes `TrafficEvent{Timestamp, Host, Method, Path, Status, LatencyMs, Disposition, Fingerprint, ReqPreview, RespPreview}` into a bounded buffered channel (`cap = 512`) with non-blocking `select { case ch <- ev: default: dropOldestAndPush() }` so UI rendering stalls can never slow down API proxying.
* **Bubble Tea Components**:
  * Top Disposition Bar + Active Chaos Profile Indicator.
  * Scrollable Traffic Table (`REPLAY`, `RECORD`, `AI-SYNTH`, `CHAOS`, `PASSTHROUGH` color-coded via `lipgloss`).
  * Split Request / Response / SSE Chunk Inspector.
  * Interactive Keybindings: toggle chaos rules live, force single-endpoint re-record (`r` marks fingerprint for one-shot upstream bypass), reset retry counters.

#### Environment Diagnostics (`internal/doctor/`)
Runs deterministic checks returning structured pass/warn/fail diagnostics:
1. Root CA exists, valid X.509 CA constraints, not expired, `ca.key` permissions `0600`.
2. Merged CA bundle exists and matches current `ca.crt` hash.
3. Proxy listen address (`127.0.0.1:8899`) successfully binds & releases.
4. `mockforge.yaml` parses cleanly with valid allowlist, regexes, and chaos rules.
5. `.mockforge/index.db` passes `PRAGMA integrity_check`.
6. Optional `--check-llm`: verifies configured LLM API key presence and performs lightweight auth check.

---

## 4. Concurrency, Lifecycle & Shutdown Model

```mermaid
sequenceDiagram
    participant OS as OS Signal Handler
    participant Cmd as mockforge wrap
    participant Proxy as MITM Proxy Server
    participant Child as Wrapped Dev Process
    participant WH as Webhook Worker Pool
    participant DB as SQLite Store

    OS->>Cmd: SIGINT / SIGTERM
    Cmd->>Child: Forward signal to child process group
    Child-->>Cmd: Child exits cleanly
    Cmd->>Proxy: Server.Shutdown(5s timeout)
    Proxy->>WH: Drain or cancel pending webhook timers
    WH-->>Proxy: Workers stopped
    Cmd->>DB: PRAGMA wal_checkpoint(TRUNCATE) and Close
    Cmd-->>OS: Exit with child exit code
```

* All long-lived components accept a shared root `context.Context` cancelled upon `SIGINT`/`SIGTERM` or wrapped child exit.
* Every goroutine spawned in `proxy/`, `webhook/`, `tui/`, and `config/` watcher is tracked with `sync.WaitGroup` and bounded shutdown timeouts (`5s`) to prevent leaked descriptors or corrupted SQLite WAL state.
* Every package must pass `go test -race ./...` with zero race detector warnings.

---

## 5. Verification, Testing & Release Pipeline

### 5.1 Automated Test Matrix

| Test Layer | Harness / Tooling | Coverage Scope |
| :--- | :--- | :--- |
| **Unit Tests** | `go test -race ./internal/...` | ECDSA CA/leaf minting, LRU eviction, JSON canonicalizer, route matcher, regex + Shannon entropy redactor, state transitions, HMAC signatures, structural JSON schema diffing. |
| **MITM & Streaming Integration** | `httptest.NewTLSServer` (HTTP/1.1 & `h2`) | Full `CONNECT` -> SNI MITM -> record -> scrub -> offline `< 2 ms` replay -> SSE `delta_ms` streaming -> HTTP/1.1 TCP reset & HTTP/2 `RST_STREAM` mid-stream drops -> async signed webhook delivery. |
| **AI Synthesis Tests** | Mock LLM `httptest.Server` | Cache-miss synthesis triggers exactly 1 LLM call, invalid JSON triggers repair retry against `jsonschema/v6`, valid output persists and replays at `$0` thereafter. |
| **Cross-Runtime Smoke Tests** | Real `node`, `python3`, `go`, `curl` subprocesses | Validates `mockforge wrap` scoped CA trust & passthrough behavior on both macOS and Windows. |

### 5.2 CI/CD & Release Pipeline

* **GitHub Actions CI**: Matrix across `macos-latest` and `windows-latest` running `go vet ./...`, `go test -race ./...`, and cross-runtime `mockforge wrap` integration checks.
* **GoReleaser**: Builds `CGO_ENABLED=0` static binaries for `darwin/arm64`, `darwin/amd64`, `windows/arm64`, and `windows/amd64`, generating SHA-256 checksums and versioned GitHub Releases.
