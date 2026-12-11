# MockForge Architecture & Deep-Dive Systems Design

> Companion specification to [README.md](../README.md), [PRD.md](PRD.md), and [TRD.md](TRD.md).

This document details MockForge's internal architecture, scoped TLS MITM trust model, HTTP/1.1 + HTTP/2 + SSE streaming pipeline, semantic matching, lock-free concurrency design, and graceful shutdown mechanics.

---

## 1. High-Level Layering & Package Dependency Graph

MockForge compiles into a **single static Go binary** (`Go 1.23+`, `CGO_ENABLED=0`) organized into focused, acyclic packages. Only `cmd/mockforge` and `app/` wire subsystems together; lower-level packages communicate via narrow interfaces and never import `app/` or `tui/` directly.

```mermaid
flowchart TD
    CLI["cmd/mockforge (Cobra CLI)"] --> App["app/ (Daemon Lifecycle & Mode Orchestration)"]
    CLI --> Doctor["doctor/ (11-Point Environment Diagnostics)"]
    CLI --> SynthCLI["synth/ (mockforge scenario Compiler)"]
    CLI --> VerifyCLI["verify/ (mockforge verify Drift Checker)"]

    App --> Config["config/ (YAML + Env + Atomic Hot Reload)"]
    App --> CA["ca/ (Root CA, Merged Bundle, SNI Leaf Mint, LRU, wrap)"]
    App --> Proxy["proxy/ (CONNECT Tunnel, Allowlist, HTTP/1.1, H2 & SSE)"]
    App --> Store["store/ (YAML/JSON Cassettes + Pure-Go SQLite WAL)"]
    App --> TUI["tui/ (Bubble Tea + Non-Blocking Ring EventBus)"]

    Proxy --> CA
    Proxy --> Matcher["matcher/ (Canonicalizer & SHA-256 Fingerprinter)"]
    Proxy --> Chaos["chaos/ (Atomic RuleSet & Retry Counters)"]
    Proxy --> State["state/ (Resource Tracker & Transitions)"]
    Proxy --> Redact["redact/ (4-Pass Secret Scrubber)"]
    Proxy --> Store
    Proxy --> Synth["synth/ (Schema Inferrer & Cache-Miss LLM)"]

    State --> Webhook["webhook/ (Async Worker Pool & HMAC Signers)"]
    Chaos --> Webhook
    Synth --> Redact
    Synth --> Store
    VerifyCLI --> Store
    VerifyCLI --> Matcher
```

---

## 2. Scoped TLS MITM Trust Model (`ca/`)

Installing a custom Root CA into the macOS Keychain or Windows Trusted Root Store affects every application on the machine (browsers, banking apps, OS updaters) and creates security friction. MockForge instead isolates certificate trust strictly to the wrapped development subprocess tree launched by `mockforge wrap`.

### 2.1 Local Root CA & Merged Trust Bundle

1. **ECDSA P-256 Root CA (`ca.crt` + `ca.key`)**:
   * Generated once via `mockforge init` in `os.UserConfigDir()/mockforge`.
   * Uses NIST P-256 (`secp256r1`) so dynamic leaf certificate signing completes in single-digit milliseconds without noticeable TLS handshake lag.
   * Configured with `IsCA: true`, `BasicConstraintsValid: true`, `MaxPathLenZero: true`, `KeyUsageCertSign | KeyUsageCRLSign`, 128-bit random serial, and `SubjectKeyId` (required by OpenSSL 3.x and Python 3.12+).
   * `ca.key` is written atomically (`0600` permissions) and **never** exposed to wrapped child processes.
2. **Why `ca-bundle.pem` Exists**:
   * **Node.js** (`NODE_EXTRA_CA_CERTS`) *appends* MockForge's Root CA to its built-in Mozilla roots.
   * **OpenSSL, Python (`requests` / `httpx`), and `curl`** (`SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`) *replace* the entire default CA bundle with the specified file.
   * To ensure wrapped Python/`curl` apps can still verify genuine public HTTPS certificates on **passthrough** domains, MockForge generates `ca-bundle.pem` by combining system root CAs with `ca.crt`, refreshing it automatically if `ca.crt` changes.

### 2.2 Dynamic SNI Leaf Minting & LRU Cache

```mermaid
sequenceDiagram
    participant App as Wrapped Dev App
    participant Proxy as MITM Proxy
    participant LRU as golang-lru v2 Cache
    participant SF as Singleflight Group
    participant RootCA as Local ECDSA Root CA

    App->>Proxy: TLS ClientHello (SNI = api.razorpay.com)
    Proxy->>LRU: Lookup normalized host api.razorpay.com
    alt Cache Hit (TTL remaining > 1h)
        LRU-->>Proxy: Return cached tls.Certificate (microseconds)
    else Cache Miss or Near Expiry
        Proxy->>SF: Coalesce concurrent requests for api.razorpay.com
        SF->>RootCA: Mint 24h ECDSA P-256 leaf cert with DNS/IP SAN
        RootCA-->>SF: Signed leaf certificate
        SF->>LRU: Store in bounded LRU (1,024 entries)
        SF-->>Proxy: Shared leaf certificate returned to all waiters
    end
```

* **Bounded Memory**: The `hashicorp/golang-lru/v2` cache caps memory growth at `1,024` leaf entries; leaf certificates are never written to disk.
* **IP Literal Support**: If a client connects to an IP literal rather than a hostname, SANs populate `IPAddresses` rather than `DNSNames` per RFC 2818.
* **Singleflight Coalescing**: Burst traffic (e.g., 20 concurrent calls on app boot to `api.openai.com`) triggers exactly one ECDSA signing operation.

---

## 3. Proxy Pipeline, ALPN & Streaming Mechanics (`proxy/`)

### 3.1 Allowlist Routing & Raw TCP Passthrough

Every `CONNECT host:port` request passes through a strict allowlist check:
* **Allowlisted Host** (exact match or `*.domain.tld` wildcard): Hijacks the `CONNECT` socket, sends `HTTP/1.1 200 Connection Established`, and upgrades to `tls.Server` (`NextProtos: []string{"h2", "http/1.1"}`).
* **Non-Allowlisted Host** (or empty allowlist): Dials upstream over raw TCP, replies `200 Connection Established`, and runs two bidirectional `io.Copy` loops with TCP `CloseWrite()` half-close propagation. Certificate-pinned apps and local auth providers pass through completely encrypted end-to-end.

### 3.2 HTTP/1.1 vs. HTTP/2 (`h2`) & Unbuffered SSE

```mermaid
flowchart LR
    TLS["tls.Server Handshake Complete"] --> ALPN{"Negotiated ALPN?"}
    ALPN -->|"h2"| H2["http2.Server.ServeConn"]
    ALPN -->|"http/1.1 or empty"| H1["Single-Conn net.Listener -> http.Server"]
    H2 --> Handler["Unified HTTP Request Pipeline"]
    H1 --> Handler
    Handler -->|"Streaming Response"| Pump["32 KiB Read Loop + Immediate Flusher.Flush"]
```

* **Zero Response Buffering**: For `text/event-stream` and chunked responses, the proxy reads upstream chunks in a `32 KiB` loop, computes monotonic `delta_ms` between chunks, writes downstream immediately, and invokes `http.Flusher.Flush()`.
* **No Read/Write Stream Kill Timers**: Listener timeouts protect header parsing (`ReadHeaderTimeout`) while avoiding connection-wide `WriteTimeout` deadlines that would prematurely sever legitimate multi-minute LLM token streams.
* **Protocol-Aware Mid-Stream Fault Aborts**:
  * **HTTP/1.1**: Unwraps the raw socket via `http.Hijacker`, sets `SetLinger(0)` on `*net.TCPConn` to emit an immediate TCP `RST`, and closes the socket.
  * **HTTP/2 (`h2`)**: `http.Hijacker` is unsupported on multiplexed HTTP/2 streams. MockForge instead panics with `http.ErrAbortHandler` inside `ServeHTTP`, causing `golang.org/x/net/http2` to transmit a stream-level `RST_STREAM` frame while keeping sibling multiplexed streams healthy.

---

## 4. Semantic Matching, Redaction & Dual Storage (`matcher/`, `redact/`, `store/`)

### 4.1 Semantic Fingerprinting (`matcher/`)
Requests pass through six deterministic normalization stages before SHA-256 hashing:
1. Lowercase host, strip default `:443` / `:80`, uppercase HTTP method.
2. Match priority route template tree (`literal` > `:param` > `*`), mapping `/v1/orders/order_9812` to `/v1/orders/:id` and forwarding extracted path parameters to `state/`.
3. Strip hop-by-hop headers and `matching.ignore_headers` (`Authorization`, `Date`, `X-Request-Id`, `Cookie`, etc.); sort remaining headers.
4. Filter ignored query parameters and sort remaining query keys/values lexicographically.
5. Decode JSON bodies with `json.Decoder.UseNumber()` (preserving exact integer precision), recursively strip `matching.ignore_json_fields` (`timestamp`, `created_at`, `nonce`, `request_id`, `idempotency_key`), sort map keys, and serialize compactly.
6. Compute canonical SHA-256 hex fingerprint.

### 4.2 Four-Pass Pre-Persistence Secret Scrubber (`redact/`)
Redaction runs unconditionally in memory *before* any YAML/JSON write, SQLite insert, or outbound LLM synthesis prompt:
1. **Header & Cookie Pass**: Replaces `Authorization`, `Proxy-Authorization`, `X-Api-Key`, `Cookie`, `Set-Cookie`, and webhook signature headers with typed placeholders.
2. **Provider Token Regex Pass**: Scrubs OpenAI (`sk-...`), Stripe (`sk_live_...`, `whsec_...`), Razorpay (`rzp_live_...`), Google (`AIza...`), Slack (`xox...`), AWS (`AKIA...`), and JWTs (`eyJ...`).
3. **JSON/Query Sensitive Key Pass**: Scrubs string values under sensitive key names (`secret`, `token`, `password`, `api_key`, `private_key`, `client_secret`).
4. **Shannon Entropy Pass**: Computes base-2 Shannon entropy on unbroken tokens (`len >= 20`) and scrubs high-entropy strings (`H >= 4.5` bits/char) while exempting UUIDs, ISO-8601 timestamps, URLs, and SHA-256 fingerprints.

### 4.3 Dual Storage & Fresh-Clone Rebuild (`store/`)
* **Git-Friendly Source of Truth**: Cassettes are written atomically (temp file + rename) as UTF-8 YAML/JSON files under `.mockforge/cassettes/`. Upstream `gzip`/`deflate` JSON responses are decompressed before saving so Git diffs stay readable.
* **Embedded SQLite WAL Index**: `modernc.org/sqlite` (`CGO_ENABLED=0`) manages `.mockforge/index.db` in WAL mode for `< 2 ms` replay lookups. If `index.db` is absent after a fresh `git clone`, startup rebuilds it automatically from `.mockforge/cassettes/`.

---

## 5. Concurrency Model, Lock Domains & Graceful Shutdown

| Component | Concurrency Mechanism | Guarantee |
| :--- | :--- | :--- |
| **Chaos Rules (`chaos/`)** | Immutable `RuleSet` swapped via `atomic.Pointer` | Zero-lock reads on every request; bad YAML hot-reloads fail safely while preserving prior valid rules. |
| **Retry Counters (`chaos/`)** | `sync.Map` of `*atomic.Int64` keyed by rule + route | Thread-safe deterministic retry sequences (`429` × 2 → `200`) under parallel load. |
| **Entity State (`state/`)** | Dedicated `sync.RWMutex` per session | Serializes `created -> authorized -> captured` transitions cleanly across concurrent requests. |
| **Webhook Delivery (`webhook/`)** | Bounded worker pool (`4` workers) + `time.AfterFunc` | Direct local delivery (`Proxy: nil`) prevents proxy recursion and never stalls API responses. |
| **TUI Telemetry (`tui/`)** | Non-blocking ring-buffered `EventBus` (`cap = 512`) | Drops oldest display events under 1,000+ RPS bursts so UI lag never slows proxy latency. |
| **AI Synthesis (`synth/`)** | `singleflight` miss coalescing + `Proxy: nil` transport | Concurrent identical cache misses trigger exactly 1 LLM call and never recurse through MockForge. |
| **One-Shot Re-Record (`proxy/`)** | `ReRecordController` (`sync.Mutex` armed fingerprint set) | Bypasses replay cache for a single matching request; preserves existing cassettes if upstream is offline. |

---

## 6. Live Drift Verification (`verify/`) & Interactive TUI Control Flow (`tui/`)

### 6.1 Structural Schema Drift Verification (`verify/`)
```mermaid
flowchart LR
    SQLite["store/: SQLite Cassettes + Schemas"] --> Sample["Controlled Sampler (--host, sample_per_route)"]
    Sample --> Guard{"Safe Method or --allow-mutating?"}
    Guard -->|No| Skip["SKIPPED (Mutating Safety Guard)"]
    Guard -->|Yes| Rehydrate["In-Memory Credential Re-Hydration (Env / verify.credentials)"]
    Rehydrate --> Probe["Direct Upstream Probe (Proxy: nil)"]
    Probe --> Diff["Recursive Structural AST Diff (ast.go + diff.go)"]
    Diff --> Report["Terminal Table / --json / --strict Exit Code + verify_runs SQLite Audit"]
```

* **Zero Disk Mutation**: Re-hydrated tokens exist strictly in memory for the live probe; cassettes on disk remain scrubbed.
* **Policy-Driven CI**: Classifies differences as `CLEAN`, `ADDED_FIELD`, `REMOVED_FIELD`, `TYPE_CHANGED`, `STATUS_CHANGED`, or `NON_JSON_RESPONSE` and persists audit summaries in the SQLite `verify_runs` table.

### 6.2 Interactive TUI & Child Multiplexing (`tui/`, `app/`)
* **Automatic TTY & `--no-tui` Fallback**: `app.RunWrap` and `app.RunProxy` check `tui.IsInteractiveTTY`—launching Bubble Tea alternate-screen mode in interactive terminals (unless `--no-tui` is set) and falling back to single-line structured console logs in pipes/CI.
* **Child Output Multiplexing**: In `mockforge wrap`, child `stdout`/`stderr` streams route into a bounded `tui.LogBuffer` (`512` lines) rendered in the **App Logs** tab so noisy dev servers never corrupt Bubble Tea framing.
* **Live Controls**: `Space` atomically flips `chaos.Engine` rules via `atomic.Pointer`, `r` arms `proxy.ReRecordController` for one-shot upstream refresh, `/` filters traffic live, and `c` resets chaos counters and in-memory state.

---

## 7. Graceful Shutdown Sequence

1. `SIGINT`/`SIGTERM` (or child exit in `mockforge wrap`) cancels the root `context.Context`.
2. In `wrap` mode, signals propagate to the child process group (`Setpgid` on macOS/Unix; process tree / Job Object on Windows) and MockForge waits for child exit to mirror its exit code.
3. Proxy listener stops accepting new connections and drains active requests up to a bounded `5s` timeout.
4. Webhook worker pool cancels pending delayed timers cleanly.
5. SQLite executes `PRAGMA wal_checkpoint(TRUNCATE)` and closes cleanly.
