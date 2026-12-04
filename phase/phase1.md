# Phase 1: Scoped Local Root CA, Zero-Code TLS Interception & Diagnostics

| Metadata | Value |
| :--- | :--- |
| **Phase** | Phase 1 — Core Networking, Scoped Trust & Proxy Foundation |
| **Companion Docs** | [README.md](../README.md) • [PRD.md](../docs/PRD.md) • [TRD.md](../docs/TRD.md) • [phase0.md](phase0.md) |
| **Packages in Scope** | `ca/`, `proxy/`, `doctor/`, `app/`, `cmd/mockforge/` |
| **CLI Commands Delivered** | `mockforge init`, `mockforge wrap`, `mockforge doctor` |
| **Prerequisite** | Phase 0 scaffold (`go.mod`, `config/`, Cobra CLI skeleton, `Makefile`) verified |

---

## 1. Phase 1 Objective, Architectural Role & Scope

Phase 1 builds the entire **network-layer interception and trust foundation** of MockForge. Before recording cassettes, scrubbing secrets, simulating state, or synthesizing responses, MockForge must reliably intercept outbound HTTPS traffic from unmodified developer applications without compromising laptop security or breaking unrelated network connections.

By the end of Phase 1, MockForge acts as a fully functional, zero-code, per-process TLS MITM forwarding proxy and diagnostics tool:
* Applications launched under `mockforge wrap` route outbound HTTP/HTTPS calls through the local proxy automatically.
* Allowlisted API domains terminate TLS cleanly using short-lived, dynamically minted leaf certificates signed by a local ECDSA P-256 Root CA, supporting **HTTP/1.1**, **HTTP/2 (`h2`)**, and **unbuffered Server-Sent Events (SSE)**.
* Non-allowlisted and certificate-pinned domains bypass TLS interception completely via a **raw TCP passthrough tunnel**.
* The proxy exposes clean internal interception and telemetry interfaces so **Phase 2 (recording/replay)** and **Phase 5 (live TUI)** drop in without re-architecting the networking stack.

### Scope Boundary Matrix

| Included in Phase 1 | Deferred to Later Phases |
| :--- | :--- |
| Local ECDSA P-256 Root CA creation & storage (`mockforge init`) | Canonical request fingerprinting (`matcher/` — Phase 2) |
| Combined system + local PEM trust bundle (`ca-bundle.pem`) | Secret redaction (`redact/` — Phase 2) |
| Dynamic SNI leaf cert minting + `golang-lru/v2` caching | YAML/JSON cassettes & SQLite index (`store/` — Phase 2) |
| Scoped subprocess launcher (`mockforge wrap`) & signal propagation | Stateful resource tracking & signed webhooks (`state/`, `webhook/` — Phase 3) |
| `CONNECT` MITM proxy, allowlist routing & raw TCP passthrough | Fault & latency injection rules (`chaos/` — Phase 3) |
| HTTP/1.1, HTTP/2 (`h2`), and live unbuffered SSE forwarding | AI schema inference & cache-miss synthesis (`synth/` — Phase 4) |
| Daemon lifecycle management & graceful shutdown (`app/`) | Structural drift verification (`verify/` — Phase 5) |
| Environment health diagnostics (`mockforge doctor`) | Interactive Bubble Tea dashboard (`tui/` — Phase 5) |

---

## 2. End-to-End Phase 1 System Flow

### 2.1 High-Level Component Architecture

```mermaid
flowchart TB
    subgraph CLI["CLI Layer (cmd/mockforge/)"]
        InitCmd["mockforge init"]
        DocCmd["mockforge doctor"]
        WrapCmd["mockforge wrap -- command"]
    end

    subgraph Core["Phase 1 Core Runtime"]
        Cfg["config/: Load & Validate mockforge.yaml"]
        AppMgr["app/: Startup, Signal Handling & Drain Shutdown"]
        CA["ca/: Root CA, Bundle Builder, SNI Leaf Minter, LRU Cache & Env Builder"]
        Proxy["proxy/: CONNECT Listener, Allowlist Router, TLS Upgrade & Stream Relay"]
        Doc["doctor/: Environment & Port Diagnostic Checks"]
        Sink["Telemetry & Hook Interfaces (Ready for Phase 2 & 5)"]
    end

    subgraph Child["Wrapped Subprocess"]
        DevApp["Node.js / Python / Go / curl"]
    end

    subgraph Upstream["External Network"]
        AllowUp["Allowlisted API Hosts"]
        PassUp["Non-Allowlisted / Pinned Hosts"]
    end

    InitCmd --> CA
    InitCmd --> Cfg
    DocCmd --> Doc
    Doc --> CA
    Doc --> Cfg
    WrapCmd --> AppMgr
    AppMgr --> Cfg
    AppMgr --> CA
    AppMgr --> Proxy
    AppMgr --> DevApp

    DevApp -->|"HTTPS CONNECT"| Proxy
    Proxy -->|"SNI Cert Request"| CA
    Proxy -->|"Events"| Sink
    Proxy -->|"Allowlisted: MITM TLS + Live Relay"| AllowUp
    Proxy -->|"Not Allowlisted: Raw TCP Passthrough"| PassUp
```

### 2.2 End-to-End `mockforge wrap` Handshake & Forwarding Sequence

```mermaid
sequenceDiagram
    participant Dev as Developer
    participant CLI as mockforge wrap
    participant App as app Orchestrator
    participant Proxy as MITM Proxy
    participant CA as CA and LRU Cache
    participant Child as Wrapped Dev App
    participant Up as Upstream Server

    Dev->>CLI: Run mockforge wrap -- dev command
    CLI->>App: Load mockforge.yaml and apply CLI flag overrides
    App->>CA: Verify Root CA and refresh merged CA bundle if stale
    App->>Proxy: Bind listener on configured host and port
    App->>Child: Spawn child with proxy and scoped CA env vars
    Child->>Proxy: Send HTTP CONNECT target:443
    Proxy->>Proxy: Normalize host and check proxy.allowlist

    alt Host NOT in allowlist
        Proxy->>Up: Dial raw TCP with connect timeout
        Proxy-->>Child: 200 Connection Established
        Note over Child,Up: Bidirectional raw TCP tunnel with half-close propagation
    else Host IN allowlist
        Proxy-->>Child: 200 Connection Established
        Child->>Proxy: TLS ClientHello with SNI hostname
        Proxy->>CA: Lookup or mint leaf cert for SNI hostname
        alt LRU Cache Hit
            CA-->>Proxy: Return cached ECDSA leaf certificate
        else LRU Cache Miss
            CA->>CA: Coalesce concurrent requests and mint 24h leaf cert
            CA-->>Proxy: Cache in LRU and return leaf certificate
        end
        Proxy-->>Child: TLS ServerHello with negotiated ALPN h2 or http/1.1
        Child->>Proxy: Decrypted HTTP request over TLS
        Proxy->>Up: Forward request over upstream TLS connection
        Up-->>Proxy: Stream status, headers, and body or SSE chunks
        Proxy-->>Child: Flush chunks immediately without response buffering
    end
```

### 2.3 Proxy Connection State Machine

```mermaid
stateDiagram-v2
    [*] --> Accepted : TCP Accept on Proxy Listener
    Accepted --> ConnectParsed : Read HTTP CONNECT Authority
    Accepted --> PlainHTTP : Read Standard Proxy URI
    Accepted --> Closed : Read Timeout or Malformed Request
    ConnectParsed --> PassthroughDial : Host Not Allowlisted
    ConnectParsed --> TLSUpgrading : Host Allowlisted
    PassthroughDial --> PassthroughTunnel : Upstream Connected + 200 Sent
    PassthroughDial --> Closed : Upstream Dial Failed (502 / Close)
    PassthroughTunnel --> Closed : Bidirectional EOF or Idle Close
    TLSUpgrading --> HTTP1Serving : ALPN http/1.1
    TLSUpgrading --> HTTP2Serving : ALPN h2
    TLSUpgrading --> Closed : Client TLS Handshake Failure
    HTTP1Serving --> StreamingRelay : Upstream Headers Received
    HTTP2Serving --> StreamingRelay : Upstream Headers Received
    PlainHTTP --> StreamingRelay : Upstream Headers Received
    StreamingRelay --> Closed : EOF or Client Abort Cancellation
```

---

## 3. Detailed Subsystem Specifications

### 3.1 Configuration & CLI Integration (`config/`, `cmd/mockforge/`)

Phase 1 connects the CLI command stubs created in Phase 0 to live implementations while preserving backward compatibility with future phases:

| Surface | Phase 1 Behavior |
| :--- | :--- |
| **Global Flags** | `--config` locates `mockforge.yaml`; `--port` overrides `proxy.listen` port dynamically without modifying the config file on disk; `--verbose` / log-level enables structured proxy trace logs. |
| **`mockforge init`** | Supports `--force` (replaces existing Root CA) and `--config-dir` (overrides default config directory). Creates Root CA, generates `ca-bundle.pem`, and writes starter `mockforge.yaml` only if absent. |
| **`mockforge wrap`** | Supports `--port`, `--config`, `--no-tui` (accepted cleanly for future compatibility, outputting concise console logs in Phase 1), and `--` separator before the child command. |
| **`mockforge doctor`** | Supports `--config`, `--config-dir`, and `--json` for machine-readable CI output. |
| **Config Keys Consumed** | `proxy.listen`, `proxy.allowlist`, and `storage.dir` (optional existence check). Unused Phase 2–5 config sections (`chaos`, `webhooks`, `synthesis`, `verify`) remain parsed and validated cleanly without failing startup. |

---

### 3.2 Root CA & Merged Trust Bundle Management (`ca/` & `mockforge init`)

#### Config Directory Resolution
* Resolves via `MOCKFORGE_CONFIG_DIR` environment override or `--config-dir` flag first.
* Otherwise uses the OS-standard user configuration directory (`os.UserConfigDir()` + `mockforge`):
  * **macOS**: `~/Library/Application Support/mockforge` (or XDG location when configured).
  * **Windows**: `%AppData%\mockforge`.

#### ECDSA P-256 Root CA Specification

| Field / Property | Specification | Rationale |
| :--- | :--- | :--- |
| **Key Algorithm** | ECDSA using NIST P-256 (`secp256r1`) | Fast key generation and sub-millisecond leaf cert signing with compact certificates. |
| **Signature Algorithm** | ECDSA with SHA-256 | Modern standard supported by Node.js, OpenSSL, Python, curl, and Windows/macOS crypto stacks. |
| **Serial Number** | Cryptographically random 128-bit positive integer | Prevents serial collisions if multiple CAs are rotated or regenerated. |
| **Subject** | Common Name `MockForge Local Root CA`, Organization `MockForge Dev` | Easily identifiable in certificate inspection and diagnostic output. |
| **Validity Window** | `NotBefore`: current UTC minus 5 minutes; `NotAfter`: plus 10 years | Prevents clock-skew rejection while remaining stable for long-term local dev. |
| **Constraints & Usage** | `IsCA: true`, `BasicConstraintsValid: true`, `MaxPathLenZero: true`, `KeyUsageCertSign \| KeyUsageCRLSign` | Strictly restricts the CA to issuing leaf certs (cannot authorize intermediate CAs). |
| **Subject Key Identifier** | SHA-1/SHA-256 hash of public key bytes | Required by strict X.509 validators (such as OpenSSL 3.x / Python 3.12+). |
| **Storage & Atomicity** | Written atomically via temp file + rename; `ca.key` locked to `0600`, `ca.crt` set to `0644` | Prevents partial key files on crash and protects private key access on multi-user systems. |

#### Init Behavior Matrix

| Existing State | Default (`mockforge init`) | With `--force` |
| :--- | :--- | :--- |
| **No CA exists** | Generates `ca.key`, `ca.crt`, `ca-bundle.pem`, and starter `mockforge.yaml` (if missing). | Same as default. |
| **Valid CA exists** | Keeps existing `ca.key`/`ca.crt`, refreshes `ca-bundle.pem` if missing/stale, leaves `mockforge.yaml` untouched. | Regenerates `ca.key`, `ca.crt`, and `ca-bundle.pem`; leaves `mockforge.yaml` untouched. |
| **Corrupted or mismatched CA/key** | Returns explicit error advising `--force` recovery rather than silently destroying CA material. | Overwrites corrupted material cleanly. |

#### Merged CA Bundle (`ca-bundle.pem`) Construction
* **Problem**: Node.js appends `NODE_EXTRA_CA_CERTS` to its internal roots, whereas OpenSSL, `curl`, and Python (`SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`) **replace** their entire trusted root list with the single file provided.
* **Solution**: MockForge builds `ca-bundle.pem` by extracting system root CAs (reading platform root PEM bundles or system certificate stores on macOS/Windows) and appending `ca.crt`.
* **Staleness Check**: Whenever `wrap` starts or `doctor` runs, MockForge verifies `ca-bundle.pem` contains the current `ca.crt` SHA-256 fingerprint and regenerates it automatically if out of date.

---

### 3.3 Dynamic SNI Leaf Certificate Minting & LRU Cache (`ca/`)

#### Handshake & Minting Lifecycle
1. When TLS termination begins for an allowlisted `CONNECT` tunnel, `tls.Server` invokes MockForge's `GetCertificate` callback with the client's `ClientHelloInfo`.
2. **Hostname Selection**: Reads `ClientHelloInfo.ServerName`. If empty (e.g., client connected directly via IP address or a non-SNI legacy client), falls back to the `CONNECT` target hostname.
3. **Host Normalization**: Lowercases hostname, strips trailing dots, removes port suffixes if present, and rejects empty or invalid host values.
4. **LRU Lookup**: Queries `hashicorp/golang-lru/v2` (default capacity `1024` entries).
   * If found and remaining validity exceeds `1 hour`, returns the cached leaf certificate immediately in microseconds with zero cryptographic signing work.
5. **Singleflight Coalescing on Cache Miss**:
   * Multiple concurrent connections to the same cold hostname coalesce onto a single minting operation so MockForge never signs duplicate certs for parallel browser/API bursts.
6. **Leaf Certificate Profile**:
   * **Keypair**: Dynamically generated ECDSA P-256 leaf key (or shared leaf keypair per runtime session for ultra-low latency if configured, while defaulting to unique per-host leaf keypairs).
   * **Validity**: `NotBefore` = `now - 5m`; `NotAfter` = `now + 24h` (short-lived leaf certs).
   * **SAN Extension**: `DNSNames` populated for domain hostnames; `IPAddresses` populated when target is an IPv4/IPv6 literal (required by RFC 2818 / modern TLS clients).
   * **Key Usage**: `KeyUsageDigitalSignature | KeyUsageKeyEncipherment` and `ExtKeyUsageServerAuth`.
   * **Issuer**: Signed directly by the loaded local Root CA (`ca.crt` + `ca.key`).

---

### 3.4 Scoped Subprocess Environment Wrapper (`ca/`, `app/`, & `mockforge wrap`)

#### Command & Process Lifecycle
* Parses `mockforge wrap [flags] -- <command> [args...]` cleanly; returns an actionable usage error if no child command follows `--`.
* Preserves the caller's working directory, standard input, standard output, and standard error streams directly so dev servers (`npm run dev`, `uvicorn`, `air`, `pytest`) behave identically to running directly in the terminal.

#### Injected Subprocess Environment Variables

| Variable | Value Injected | Purpose & Target Runtimes |
| :--- | :--- | :--- |
| **`HTTP_PROXY`** / **`http_proxy`** | `http://127.0.0.1:<port>` | Routes plain HTTP outbound calls through MockForge across Unix & Windows tools. |
| **`HTTPS_PROXY`** / **`https_proxy`** | `http://127.0.0.1:<port>` | Triggers `CONNECT` tunneling to MockForge in Node.js, Python, Go, curl, Ruby, Rust, etc. |
| **`NO_PROXY`** / **`no_proxy`** | Appends `localhost,127.0.0.1,::1` (preserving user entries) | Prevents local app-to-app or webhook callback traffic from looping back through the proxy. |
| **`NODE_EXTRA_CA_CERTS`** | `<configDir>/ca.crt` | Additive root CA trust for Node.js (`https`, `axios`, `openai`, `razorpay` SDKs). |
| **`NODE_USE_ENV_PROXY`** | `1` (if unset) | Enables built-in environment proxy support in Node.js `fetch` (`undici`) on supported Node 22+/24+ runtimes without app code changes. |
| **`SSL_CERT_FILE`** | `<configDir>/ca-bundle.pem` | Merged CA trust for OpenSSL, Python `httpx`/`ssl`, `curl` (OpenSSL), and Ruby. |
| **`REQUESTS_CA_BUNDLE`** | `<configDir>/ca-bundle.pem` | Merged CA trust specifically honored by Python `requests` (which overrides `SSL_CERT_FILE`). |

#### Platform & Runtime Nuances
* **Secret Isolation**: `ca.key` is never passed in any environment variable.
* **macOS Go Clients**: Go's standard `x509.SystemCertPool()` on macOS queries `Security.framework` directly and ignores `SSL_CERT_FILE`. `doctor` explicitly informs users about this OS behavior when testing Go target processes on macOS.
* **macOS `curl`**: macOS system `curl` uses LibreSSL/OpenSSL or SecureTransport depending on version; `SSL_CERT_FILE` works with Homebrew/OpenSSL `curl` and modern macOS builds, while `doctor` notes any runtime mismatch.
* **Signal & Child Tree Cleanup**:
  * On macOS/Unix: spawns the child in its own process group (`Setpgid`), forwards `SIGINT` and `SIGTERM` to the entire process group so watcher/child processes (`vite`, `nodemon`, `uvicorn --reload`) don't become orphans.
  * On Windows: assigns child processes to a Windows Job Object (or terminates process tree on interrupt) and mirrors child exit codes cleanly.

---

### 3.5 MITM Proxy, Allowlist Router & Streaming Relay (`proxy/`)

#### Listener & Connection Governance
* Binds explicitly to `proxy.listen` (`127.0.0.1:<port>`, default `8899`) before spawning any child process.
* Configures `ReadHeaderTimeout` (prevents slowloris header stalls) while intentionally avoiding aggressive connection-wide `WriteTimeout` / `ReadTimeout` values on active SSE/HTTP streams that would prematurely terminate legitimate long-running LLM responses.

#### Allowlist Matching Rules
* Hostnames extracted from `CONNECT` or plain HTTP `Host` header are normalized (lowercase, port stripped, IPv6 brackets handled).
* **Exact Match**: `api.openai.com` matches only `api.openai.com`.
* **Wildcard Match**: `*.openai.com` matches `api.openai.com` and `files.openai.com` (multi-level subdomain matching clearly documented).
* **Safety Default**: Any host not matching `proxy.allowlist`—or all hosts when `proxy.allowlist` is empty—routes strictly through **Raw TCP Passthrough**.

#### Raw TCP Passthrough Tunnel
1. Dials `targetHost:port` directly using `net.DialTimeout` (default `10s`).
2. If upstream dial fails, replies `502 Bad Gateway` (or closes cleanly if headers already flushed) and emits an error event.
3. Replies `HTTP/1.1 200 Connection Established` to the client.
4. Bridges client and upstream sockets using two concurrent copy loops:
   * Propagates half-close (`CloseWrite` on `*net.TCPConn`) upon EOF in either direction so TLS `close_notify` alerts flush cleanly before closing the full duplex socket.
   * Ensures both sockets close upon completion or error so zero file descriptors leak.

#### MITM TLS Upgrade & Protocol Dispatch
1. Hijacks the `CONNECT` socket via `http.Hijacker` and replies `HTTP/1.1 200 Connection Established`.
2. Wraps the raw socket in `tls.Server` configured with `GetCertificate` (dynamic SNI minting) and `NextProtos: []string{"h2", "http/1.1"}`.
3. Completes the client TLS handshake under a bounded handshake timeout (`10s`).
4. Routes based on `NegotiatedProtocol`:
   * **`h2`**: Hands connection to `http2.Server.ServeConn` targeting MockForge's internal HTTP request handler.
   * **`http/1.1` (or empty ALPN)**: Hands connection via an in-memory single-connection `net.Listener` wrapper to `http.Server` targeting the exact same internal HTTP handler.

#### Phase 1 Upstream Forwarding & Unbuffered SSE
* **Request Reconstruction**: Reconstructs outbound upstream `https://` request preserving method, path, raw query string, headers, and streaming request body (`Content-Length` or chunked).
* **Hop-by-Hop Header Stripping**: Strips proxy-specific headers (`Proxy-Connection`, `Proxy-Authenticate`, `Proxy-Authorization`, `Connection`, `Keep-Alive`, `TE`, `Trailers`, `Upgrade`) before dialing upstream so upstream APIs never reject unexpected proxy headers.
* **No Unexpected Header Mutation**: Does **not** inject `X-Forwarded-For` or `Via` headers by default so upstream providers see the request identically to a direct client call.
* **Upstream Transport**: Uses a shared `http.Transport` with `ForceAttemptHTTP2: true`, sensible idle connection pooling, and **strict upstream TLS certificate verification** (never skips upstream verification).
* **Unbuffered Chunked / SSE Pump**:
  * Copies upstream response status code and headers immediately to downstream `ResponseWriter`.
  * Streams body incrementally via a bounded read buffer (`32 KiB`), calling `http.Flusher.Flush()` immediately after every non-empty read on `text/event-stream`, `chunked` responses, or whenever downstream supports flushing.
  * Ties upstream request `context.Context` directly to downstream `req.Context()` so client cancellation mid-stream immediately tears down the upstream request.

#### Extension Hooks for Phases 2–5
To prevent future refactoring, `proxy/` defines clean internal abstractions in Phase 1:
* **Request Pipeline Hook**: Phase 1 defaults to a pass-through live-forward handler; Phase 2 wraps/replaces this hook with `matcher/` → `store/` (record/replay) → `redact/` without touching `CONNECT`, SNI minting, or ALPN logic.
* **Event Sink Interface**: Emits structured `TrafficEvent` records (`Timestamp`, `Protocol`, `Host`, `Method`, `Path`, `Status`, `LatencyMS`, `Disposition: PASSTHROUGH | FORWARDED | ERROR`, `ErrorSummary`) to a non-blocking sink (logged concisely in Phase 1; consumed by Bubble Tea in Phase 5).

---

### 3.6 Daemon Orchestration & Lifecycle (`app/`)

```mermaid
flowchart TD
    Start["Start mockforge wrap"] --> LoadCfg["1. Load & Validate mockforge.yaml"]
    LoadCfg --> InitCA["2. Ensure Root CA Valid & Refresh ca-bundle.pem"]
    InitCA --> Bind["3. Bind Proxy TCP Listener (Fail Fast on Port Conflict)"]
    Bind --> Spawn["4. Build Scoped Env & Spawn Child Process Group"]
    Spawn --> Wait{"Monitor Signals & Child Process"}
    Wait -->|"Child Exits First"| Drain["5a. Drain Proxy Connections (5s Timeout) -> Mirror Child Exit Code"]
    Wait -->|"SIGINT / SIGTERM Received"| SignalChild["5b. Forward Signal to Child Process Group -> Wait -> Drain Proxy"]
```

* **Fail-Fast Startup**: If `mockforge.yaml` is invalid, Root CA is missing, or the proxy port is occupied, `app/` aborts cleanly *before* spawning the child command.
* **Leak-Free Shutdown**: All proxy goroutines, idle upstream transports, and child process handles are tracked via `sync.WaitGroup` and bounded shutdown contexts (`5s` drain window).

---

### 3.7 Environment Diagnostics (`doctor/` & `mockforge doctor`)

| Check ID | Target | PASS Condition | WARN Condition | FAIL Condition & Remediation |
| :--- | :--- | :--- | :--- | :--- |
| **`DOC-01`** | Root CA Files | `ca.crt` and `ca.key` exist, parse as valid ECDSA CA, and `NotAfter` > 30 days away. | Certificate expires within 30 days. | Missing, unparseable, or expired → prompt `mockforge init` (or `--force`). |
| **`DOC-02`** | Key Permissions | `ca.key` is mode `0600` (Unix/macOS) or owner-restricted ACL (Windows). | Windows ACL slightly permissive. | World/group readable on Unix (`!= 0600`) → suggest `chmod 0600 <path>`. |
| **`DOC-03`** | Merged CA Bundle | `ca-bundle.pem` exists, contains >= 10 system roots, and includes current `ca.crt`. | System root count unexpectedly low. | Missing or stale (doesn't match `ca.crt`) → suggest running `mockforge init` to regenerate. |
| **`DOC-04`** | Project Config | `mockforge.yaml` loads cleanly and passes `Validate()`. | No `mockforge.yaml` in CWD (will use defaults / empty allowlist). | Syntax error or invalid `proxy.listen` / `mode` → pinpoint line/field error. |
| **`DOC-05`** | Proxy Port Bind | TCP listener binds and releases `proxy.listen` cleanly. | N/A | Port already in use (`EADDRINUSE`) → report conflicting address and suggest `--port`. |
| **`DOC-06`** | Shell Env Conflict | No conflicting global `HTTPS_PROXY`, `SSL_CERT_FILE`, or `NODE_EXTRA_CA_CERTS` set. | Proxy/CA env vars already set in outer shell (may interfere outside `wrap`). | N/A |
| **`DOC-07`** | Platform Advisories | Runtime notes rendered cleanly. | On macOS: remind that Go binaries use `Security.framework` rather than `SSL_CERT_FILE`. | N/A |

---

## 4. Logging, Security & Error Catalog

### 4.1 Phase 1 Logging Hygiene
* Logs are written to `stderr` (keeping child `stdout` clean when not running interactive TUI, or formatted cleanly under `--verbose`).
* **Strict Privacy**: Phase 1 logs record `method`, `host`, `path`, `protocol` (`HTTP/1.1` / `h2` / `TCP`), `status`, `latency_ms`, and `disposition` (`PASSTHROUGH` / `FORWARDED` / `ERROR`). Request headers (`Authorization`, `Cookie`) and request/response bodies are **never** printed to terminal logs.

### 4.2 Failure & Status Code Matrix

| Failure Condition | Layer | Proxy Response / Exit Behavior |
| :--- | :--- | :--- |
| **Root CA missing on `wrap`** | `app/` / `ca/` | Exit code `1` before spawning child; actionable prompt to run `mockforge init`. |
| **Port `8899` occupied** | `app/` / `proxy/` | Exit code `1` before spawning child; suggests `--port <free_port>`. |
| **Malformed `CONNECT` authority** | `proxy/` | Responds `400 Bad Request` and closes connection cleanly. |
| **Allowlisted client rejects leaf cert** | `proxy/` | Logs TLS handshake error (typically client missing `wrap` CA env vars) and closes connection cleanly. |
| **Passthrough dial timeout / refused** | `proxy/` | Responds `502 Bad Gateway` before `200` tunnel header is sent, then closes socket. |
| **Upstream HTTPS unreachable or invalid upstream cert** | `proxy/` | Responds `502 Bad Gateway` with clean diagnostic error; logs upstream TLS/network error. |
| **Downstream client disconnects mid-SSE** | `proxy/` | Cancels upstream request context immediately; logs clean cancellation without error panic. |
| **Child process exits with code `N`** | `app/` | Shuts down proxy gracefully and exits MockForge with exact exit code `N`. |

---

## 5. Phase 1 End-of-Phase Testing & Verification Plan

Phase 1 testing runs across four progressive gates before any Phase 2 work begins. Every automated check must pass cleanly with Go's race detector enabled (`-race`).

```mermaid
flowchart LR
    G1["Gate 1: Package Unit Tests (ca/, proxy/, doctor/, app/)"] --> G2["Gate 2: In-Process E2E TLS/HTTP2/SSE Suite (test/e2e/)"]
    G2 --> G3["Gate 3: Cross-Runtime Smoke Matrix (Node, Python, curl)"]
    G3 --> G4["Gate 4: Performance, Leak & Race Sign-Off"]
```

### 5.1 Unit Test Matrix

| Package | Test Suite Focus | Specific Assertions |
| :--- | :--- | :--- |
| **`ca/`** | Root CA Init | Valid X.509 CA constraints, ECDSA P-256 key, `0600` key file permissions, non-overwrite when CA exists, clean overwrite with `--force`. |
| **`ca/`** | Merged Bundle | `ca-bundle.pem` parses multiple PEM blocks, includes system roots + `ca.crt`, and auto-refreshes when `ca.crt` rotates. |
| **`ca/`** | Leaf Mint & LRU | Correct `DNSNames` SAN for domains, `IPAddresses` SAN for IPv4/IPv6, passes `x509.Verify` against Root CA pool, LRU cache hit avoids re-minting, near-expiry certs refresh automatically, 50 concurrent goroutines for one SNI trigger single cert mint. |
| **`ca/`** | Wrap Env Builder | Sets `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`, `NODE_EXTRA_CA_CERTS`, `NODE_USE_ENV_PROXY`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`; preserves existing vars; never exposes `ca.key`. |
| **`proxy/`** | Allowlist Matcher | Exact domain match, wildcard subdomain match (`*.openai.com`), case-insensitivity, port stripping, IPv6 `[::1]:443` parsing, empty allowlist passthrough-all default. |
| **`proxy/`** | Hop-by-Hop Filtering | Proxy headers stripped before upstream dispatch; semantic auth/custom headers preserved untouched. |
| **`doctor/`** | Check Matrix | Healthy fixture passes `DOC-01`..`DOC-05`; missing CA, expired CA, loose `0644` key permission, stale bundle, invalid YAML, and bound port each return exact expected `FAIL`/`WARN` statuses and JSON schema output. |
| **`app/`** | Orchestration & Signals | Port conflict fails before child launch; child exit code `42` mirrors as exit code `42`; `SIGINT` cancels proxy context and cleans up child process. |

### 5.2 Automated E2E MITM Integration Suite (`test/e2e/`)

All `test/e2e/` tests run offline in-process using local `httptest.NewTLSServer` upstreams and require zero internet connectivity:

1. **HTTP/1.1 Allowlisted MITM Interception**:
   * Client trusts MockForge Root CA via `HTTPS_PROXY` and sends `GET`, `POST`, and `DELETE` requests with custom headers and JSON bodies to an allowlisted TLS test server.
   * **Verify**: Upstream receives exact method, path, query, headers, and body; client receives expected response; inspected peer certificate chain terminates at MockForge Root CA.
2. **HTTP/2 (`h2`) ALPN Interception & Multiplexing**:
   * HTTP/2-configured TLS client connects through `CONNECT` proxy to an `h2`-enabled upstream server and dispatches 20 concurrent multiplexed requests over a single TLS connection.
   * **Verify**: `tls.ConnectionState().NegotiatedProtocol == "h2"` on proxy leg, all 20 responses match without frame corruption or race warnings.
3. **Non-Allowlisted Raw TCP Passthrough**:
   * Client trusts an independent upstream test CA (explicitly *not* MockForge's Root CA) for a domain excluded from `proxy.allowlist`.
   * **Verify**: Tunnel succeeds cleanly, client verifies the upstream server's original leaf cert directly, proving MockForge performed raw TCP passthrough without TLS termination.
4. **Unbuffered SSE Streaming Latency Check**:
   * Upstream test server sends 5 SSE `data:` events spaced 60 ms apart, recording server send timestamps.
   * **Verify**: Client reads event 1 well before event 4 is emitted by the server, proving zero response buffering in the proxy.
5. **Client Mid-Stream Abort Propagation**:
   * Client closes connection after receiving 2 of 10 SSE chunks.
   * **Verify**: Upstream handler's request `Context().Done()` fires promptly and no proxy goroutines remain leaked.
6. **Upstream Error & Untrusted Cert Handling**:
   * Unreachable upstream port returns `502 Bad Gateway`; allowlisted upstream presenting an untrusted self-signed certificate fails safely with `502 Bad Gateway`.
7. **Concurrent Mixed Workload Stress Test**:
   * Run concurrent HTTP/1.1, HTTP/2, SSE, and raw TCP passthrough clients simultaneously against 10 distinct SNI hostnames under `go test -race ./...`.

### 5.3 Cross-Runtime & Platform Smoke Verification (`mockforge wrap`)

| Target Runtime | Verification Scenario | Expected Outcome |
| :--- | :--- | :--- |
| **Node.js (`https` & `fetch`)** | Wrap a Node script making HTTPS requests to an allowlisted local TLS test server and a passthrough TLS server. | Intercepted call shows `FORWARDED` disposition in proxy logs; passthrough call shows `PASSTHROUGH`; no TLS trust errors. |
| **Python (`requests` & `httpx`)** | Wrap a Python script testing both libraries against allowlisted and passthrough HTTPS targets. | Merged `REQUESTS_CA_BUNDLE` / `SSL_CERT_FILE` validates both intercepted and non-intercepted HTTPS endpoints seamlessly. |
| **`curl`** | Wrap `curl` with standard GET/POST and `-N` streaming SSE flags against local TLS endpoints. | Headers, bodies, and live SSE chunks render incrementally with exit code `0`. |
| **Signal & Orphan Cleanup** | Wrap a long-running child server (that spawns a sub-worker) and send `SIGINT` (`Ctrl+C`) to `mockforge wrap`. | Both MockForge and child process group exit cleanly within timeout; proxy port `8899` is immediately free afterward. |

### 5.4 Performance & Resource Hygiene Checks

* **Warm Leaf Cert Cache**: Verify repeated connections to a cached SNI hostname avoid ECDSA signing latency (microsecond cache hit).
* **Cold Leaf Minting**: Verify cold ECDSA P-256 leaf minting completes within single-digit milliseconds.
* **Goroutine Leak Check**: Assert `runtime.NumGoroutine()` returns to baseline after completing E2E client sessions and graceful proxy shutdown.
* **Static Binary Verification**: Confirm `make build` produces an executable with zero external CGO runtime dependencies (`CGO_ENABLED=0`).

### 5.5 Phase 1 Sign-Off Gate Checklist

Phase 1 is officially complete and ready for **Phase 2 (`matcher/`, `redact/`, `store/`)** only when:
* [ ] `mockforge init` generates a valid ECDSA P-256 Root CA (`0600` key) and merged `ca-bundle.pem` cleanly across macOS and Windows.
* [ ] `mockforge doctor` accurately diagnoses healthy and broken CA, bundle, config, and port states.
* [ ] `mockforge wrap -- <cmd>` intercepts allowlisted HTTP/1.1, HTTP/2, and unbuffered SSE traffic for Node.js, Python, and `curl`, passes non-allowlisted domains through via raw TCP, and exits cleanly with child exit code parity.
* [ ] All Phase 1 unit tests and `test/e2e/` integration tests pass with zero warnings under `go test -race ./...`.
* [ ] `make vet`, `make lint`, and `make build` (`CGO_ENABLED=0`) succeed cleanly.
