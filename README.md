<div align="center">

<h1><img src="web/app/icon.svg" width="38" height="38" alt="" align="absmiddle"> MockForge</h1>

**Local TLS-Terminating MITM Proxy, Deterministic Record-Replay Engine & AI-Synthesized API Virtualizer**

*Record real HTTPS API flows once. Replay them offline in `< 2 ms` at `$0` cost. Inject realistic chaos, simulate signed stateful webhooks, and synthesize missing endpoints with AI—without changing a single line of application code.*

<p>
  <img src="https://img.shields.io/badge/Go-1.23+-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.23+" />
  <img src="https://img.shields.io/badge/Platforms-macOS_%E2%80%A2_Windows-1F2937?style=for-the-badge&logo=apple&logoColor=white" alt="macOS and Windows" />
  <img src="https://img.shields.io/badge/Binary-Single_Static_Executable-374151?style=for-the-badge&logo=gnubash&logoColor=white" alt="Single Static Binary" />
  <img src="https://img.shields.io/badge/License-MIT-10B981?style=for-the-badge&logo=opensourceinitiative&logoColor=white" alt="MIT License" />
</p>

<p>
  <a href="#the-core-problem">Problem</a> •
  <a href="#end-to-end-system-architecture">Architecture</a> •
  <a href="#end-to-end-lifecycle">End-to-End Lifecycle</a> •
  <a href="#internal-package-boundaries">Packages</a> •
  <a href="#configuration-and-cassette-data-model">Data Model & Config</a> •
  <a href="#cli-command-reference">CLI</a> •
  <a href="#end-to-end-tech-stack">Tech Stack</a> •
  <a href="#key-engineering-challenges">Engineering Challenges</a>
</p>

</div>

---

## Tech Stack at a Glance

<div align="center">

| Core & Networking | Storage & Schemas | Security & Webhooks | AI Synthesis | CLI, TUI & Release |
| :---: | :---: | :---: | :---: | :---: |
| ![Go](https://img.shields.io/badge/Go_1.23+-00ADD8?style=flat-square&logo=go&logoColor=white) | ![YAML](https://img.shields.io/badge/YAML_v3-CB171E?style=flat-square&logo=yaml&logoColor=white) | ![TLS](https://img.shields.io/badge/TLS_MITM_ECDSA_P--256-2C2255?style=flat-square&logo=letsencrypt&logoColor=white) | ![Gemini](https://img.shields.io/badge/Google_Gemini-8E75B2?style=flat-square&logo=googlegemini&logoColor=white) | ![Cobra](https://img.shields.io/badge/Cobra_CLI-00ADD8?style=flat-square&logo=go&logoColor=white) |
| ![HTTP/2](https://img.shields.io/badge/HTTP%2F1.1_%26_HTTP%2F2-0B5FFF?style=flat-square&logo=go&logoColor=white) | ![JSON](https://img.shields.io/badge/JSON_Schema_v6-000000?style=flat-square&logo=json&logoColor=white) | ![HMAC](https://img.shields.io/badge/HMAC--SHA256-1E293B?style=flat-square&logo=openssl&logoColor=white) | ![Claude](https://img.shields.io/badge/Anthropic_Claude-D97757?style=flat-square&logo=anthropic&logoColor=white) | ![Bubble Tea](https://img.shields.io/badge/Charm_Bubble_Tea_%26_Lip_Gloss-FF5F87?style=flat-square&logo=go&logoColor=white) |
| ![LRU](https://img.shields.io/badge/golang--lru%2Fv2-7B42BC?style=flat-square&logo=go&logoColor=white) | ![SQLite](https://img.shields.io/badge/modernc.org%2Fsqlite_%28Pure_Go%29-003B57?style=flat-square&logo=sqlite&logoColor=white) | ![Git](https://img.shields.io/badge/Secret_Scrubbing_%26_Git-F05032?style=flat-square&logo=git&logoColor=white) | ![OpenAI](https://img.shields.io/badge/OpenAI-412991?style=flat-square&logo=openai&logoColor=white) | ![GitHub Actions](https://img.shields.io/badge/GitHub_Actions_%26_GoReleaser-2088FF?style=flat-square&logo=githubactions&logoColor=white) |

</div>

### Supported Intercepted Runtimes & Example API Ecosystems

<div align="center">

![Node.js](https://img.shields.io/badge/Node.js-339933?style=flat-square&logo=nodedotjs&logoColor=white)
![Python](https://img.shields.io/badge/Python_requests%2Fhttpx-3776AB?style=flat-square&logo=python&logoColor=white)
![Go](https://img.shields.io/badge/Go_net%2Fhttp-00ADD8?style=flat-square&logo=go&logoColor=white)
![curl](https://img.shields.io/badge/curl-073551?style=flat-square&logo=curl&logoColor=white)
![Razorpay](https://img.shields.io/badge/Razorpay-02042B?style=flat-square&logo=razorpay&logoColor=3395FF)
![Stripe](https://img.shields.io/badge/Stripe-635BFF?style=flat-square&logo=stripe&logoColor=white)
![Twilio](https://img.shields.io/badge/Twilio-F22F46?style=flat-square&logo=twilio&logoColor=white)
![LLM APIs](https://img.shields.io/badge/Streaming_LLM_SSE-10A37F?style=flat-square&logo=openai&logoColor=white)

</div>

---

## The Core Problem

Modern full-stack and AI applications rely heavily on paid, rate-limited, asynchronous third-party APIs (LLM streaming APIs, Razorpay/Stripe, Twilio, Maps, OAuth). During local development, CI runs, and hackathons, this creates four recurring bottlenecks:

1. **Direct API Burn & Rate Limits**: Every UI reload or integration test loop against an LLM, SMS/voice, or search endpoint consumes paid credits and triggers `429 Too Many Requests` quotas.
2. **Flaky or Offline Development**: Campus Wi-Fi drops, corporate VPN blocks, or third-party sandbox outages stall your entire local build.
3. **Painful Edge-Case Testing**: Deterministically reproducing a duplicate payment webhook, a mid-stream SSE token drop, a partial capture failure, or a 5-second upstream timeout against a live sandbox is slow or impossible.
4. **Hand-Written Mocks Rot Fast**: Manually authored JSON fixtures take time to maintain, omit real headers and error envelopes, and silently diverge the moment an upstream provider changes its API.

**MockForge solves this at the network layer—with zero code changes in your application** (no rewriting SDK base URLs, no `if (MOCK_MODE)` branches).

| Approach | Zero App Code Changes | Offline `< 2 ms` Replay | SSE Timing & Mid-Stream Drops | Stateful IDs & Signed Webhooks | AI Cache-Miss Synthesis | Drift Detection |
| :--- | :---: | :---: | :---: | :---: | :---: | :---: |
| **Live Provider Sandboxes** | Yes | No | No | Slow / Flaky | No | N/A |
| **Hand-Written JSON Mocks** | Rarely | Yes | No | Manual | No | No |
| **MockForge** | **Yes** | **Yes** | **Yes** | **Yes** | **Yes** | **Yes** |

---

## End-to-End System Architecture

MockForge compiles to a **single static Go binary** (`1.23+`) that sits transparently between your local development process and external HTTPS APIs via scoped environment injection (`mockforge wrap -- <command>`).

```mermaid
flowchart TB
    subgraph App["Scoped Dev Process (mockforge wrap)"]
        Proc["Node / Python / Go / curl"]
        Env["HTTPS_PROXY + NODE_EXTRA_CA_CERTS + SSL_CERT_FILE + REQUESTS_CA_BUNDLE"]
        WebhookSrv["Local Webhook Receiver (localhost:3000/webhooks/...)"]
        Proc --- Env
    end

    subgraph MockForge["MockForge Single Static Binary"]
        Proxy["MITM Proxy & Router (proxy/)"]
        CA["Root CA & LRU Leaf Cert Mint (ca/)"]
        Matcher["Semantic Request Fingerprinter (matcher/)"]
        Chaos["Chaos & Fault Engine (chaos/)"]
        State["Stateful Resource Tracker (state/)"]
        Store["Cassette Store: YAML/JSON + SQLite Index (store/)"]
        Synth["AI Cache-Miss Synthesizer & Schema Inferrer (synth/)"]
        Webhook["Async Webhook Scheduler & HMAC Signer (webhook/)"]
        Verify["Schema Drift Verifier (verify/)"]
        TUI["Live Terminal Dashboard (tui/)"]
    end

    subgraph External["External Network"]
        Allowlisted["Allowlisted APIs (api.openai.com, api.razorpay.com, api.twilio.com)"]
        NonAllowlisted["Non-Allowlisted / Pinned Hosts"]
        LLM["Synthesis LLM (Gemini / Claude / OpenAI)"]
    end

    Proc -->|"HTTPS CONNECT"| Proxy
    Proxy -->|"Not in allowlist"| NonAllowlisted
    Proxy -->|"Allowlisted SNI"| CA
    CA -->|"Cached or minted ECDSA leaf cert"| Proxy
    Proxy -->|"Normalized request"| Matcher
    Matcher --> Chaos
    Chaos -->|"Lookup cassette"| Store
    Chaos <-->|"Track IDs & transitions"| State
    Store -->|"Record or Verify"| Allowlisted
    Store -->|"Cache Miss"| Synth
    Synth -->|"Inferred schema + request"| LLM
    LLM -->|"Validated JSON response"| Store
    State -->|"Trigger event"| Webhook
    Webhook -->|"Signed async HTTP POST"| WebhookSrv
    Verify -->|"Sample cassettes vs live"| Allowlisted
    Proxy -.->|"Live traffic stream"| TUI
    Chaos -.->|"Live fault toggles"| TUI
```

### Request Disposition Decision Flow

Every intercepted request is routed through a deterministic pipeline and tagged in the TUI with one of five dispositions (`PASSTHROUGH`, `CHAOS`, `REPLAY`, `RECORD`, `AI-SYNTH`):

```mermaid
flowchart TD
    In["Incoming TCP / CONNECT Request"] --> AllowCheck{"Host in mockforge.yaml allowlist?"}
    AllowCheck -->|No| Pass["PASSTHROUGH: Raw TCP Tunnel Untouched"]
    AllowCheck -->|Yes| TLS["Terminate TLS via SNI Leaf Cert (LRU Cache)"]
    TLS --> Match["Normalize & Compute Semantic Fingerprint"]
    Match --> ChaosCheck{"Matching Chaos or Scenario Rule?"}
    ChaosCheck -->|Fault Triggered| Fault["CHAOS: Inject Latency, 429/502, Malformed JSON, or Stream Drop"]
    ChaosCheck -->|Proceed| ModeCheck{"Operating Mode"}
    ModeCheck -->|Record Mode| UpRecord["RECORD: Forward Upstream -> Scrub Secrets -> Save YAML + SQLite"]
    ModeCheck -->|Replay or Auto Mode| IndexLookup{"Found in SQLite Cassette Index?"}
    IndexLookup -->|Hit| StateApply["REPLAY: Apply State Machine & Stream Chunks (< 2 ms)"]
    IndexLookup -->|Miss in Auto| UpAuto["RECORD: Call Real Upstream -> Infer Schema -> Save Cassette"]
    IndexLookup -->|Miss in Replay| SynthCheck{"AI Cache-Miss Synthesis Enabled?"}
    SynthCheck -->|Yes| AISynth["AI-SYNTH: Send Request + Host Schema to LLM -> Validate -> Save Cassette"]
    SynthCheck -->|No| MissErr["Return 502 MockForge Unrecorded Miss"]
    StateApply --> WHCheck{"Triggers Async Webhook?"}
    Fault --> WHCheck
    UpRecord --> WHCheck
    AISynth --> WHCheck
    WHCheck -->|Yes| FireWH["Schedule & Sign Webhook (HMAC-SHA256) with Webhook Chaos"]
    WHCheck -->|No| Done["Response Delivered to Dev App"]
```

---

## End-to-End Lifecycle

### Phase 1: Scoped Local Root CA & Zero-Code TLS Interception

Rather than forcing developers to install a global root certificate into the OS keychain—which risks system-wide security or breaks certificate-pinned desktop apps—MockForge scopes trust exclusively to the wrapped dev subprocess.

* **Local Root CA Management (`mockforge init`)**: Generates an **ECDSA P-256 Root CA** stored in your user configuration directory.
* **Scoped Environment Injection (`mockforge wrap -- <cmd>`)**: Launches your Node.js, Python, Go, or curl workload with `HTTPS_PROXY`, `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, and `REQUESTS_CA_BUNDLE` configured automatically.
* **Domain Allowlist & Raw TCP Passthrough**: Only hosts explicitly listed in `mockforge.yaml` (e.g., `api.razorpay.com`, `api.twilio.com`, `api.openai.com`) undergo TLS termination. All other domains pass straight through at the raw TCP layer untouched, ensuring local auth servers and pinned hosts never break.
* **Dynamic SNI Leaf Minting**: Reads the client `ClientHello` SNI hostname, mints a short-lived leaf certificate signed by the local Root CA in milliseconds, caches it in `hashicorp/golang-lru/v2`, and cleanly terminates **HTTP/1.1**, **HTTP/2**, and **Server-Sent Events (SSE)**.

```mermaid
sequenceDiagram
    participant CLI as mockforge wrap
    participant App as Dev App Process
    participant Proxy as MITM Proxy
    participant CA as CA Manager
    participant LRU as LRU Cert Cache
    participant Up as Upstream Server

    CLI->>App: Spawn with HTTPS_PROXY and scoped CA env vars
    App->>Proxy: HTTP CONNECT api.openai.com:443
    Proxy->>Proxy: Check mockforge.yaml domain allowlist

    alt Host NOT in allowlist
        Proxy->>Up: Raw TCP dial and bidirectional io.Copy
        Note over App,Up: PASSTHROUGH with zero TLS interception
    else Host IN allowlist
        Proxy-->>App: 200 Connection Established
        App->>Proxy: TLS ClientHello SNI api.openai.com
        Proxy->>LRU: Lookup leaf cert for api.openai.com
        alt Cache Miss
            LRU-->>Proxy: Not found
            Proxy->>CA: Mint short-lived ECDSA leaf cert signed by Root CA
            CA-->>LRU: Store in hashicorp golang-lru v2
        else Cache Hit
            LRU-->>Proxy: Return cached tls.Certificate
        end
        Proxy-->>App: TLS ServerHello + Leaf Cert via ALPN
        Note over App,Proxy: Clean decrypted HTTP/1.1, HTTP/2 and SSE stream
    end
```

---

### Phase 2: Deterministic Recording & Semantic Request Fingerprinting

Exact byte-for-byte matching fails immediately in real applications because SDKs attach fresh timestamps, UUIDs, request IDs, idempotency keys, and rotating auth headers to every request.

* **Canonical Request Fingerprinting (`matcher/`)**: Normalizes method, route template, query parameters, and JSON key ordering while stripping volatile headers and dynamic fields (timestamps, nonces, UUIDs, rotating tokens) before hashing.
* **Streaming Capture (`proxy/`)**: For LLM endpoints using SSE or chunked transfer encoding, MockForge captures every individual chunk alongside its relative inter-chunk delay (`delta_ms`) so replays stream token-by-token identically to the live API.
* **Automatic Secret Scrubbing (`store/`)**: Before writing any cassette to disk, a deterministic redactor combining regex patterns and **Shannon entropy scanning** replaces `Authorization` headers, API keys, cookies, and webhook secrets with safe placeholders—making cassettes safe to commit directly to Git.
* **Dual Storage (`store/`)**: Portable, human-readable **YAML/JSON cassettes** paired with an embedded pure-Go **SQLite index** (`modernc.org/sqlite`) for sub-millisecond lookups.

```mermaid
flowchart LR
    subgraph RequestPath["Semantic Request Fingerprinting Pipeline"]
        Req["Raw Intercepted Request"] --> StripHdr["Strip Volatile Headers (Authorization, Date, X-Request-Id)"]
        StripHdr --> Route["Match Route Template (/v1/orders/:id)"]
        Route --> CanonJSON["Sort JSON Keys & Strip Dynamic Fields (timestamps, UUIDs, nonces)"]
        CanonJSON --> Hash["Compute Canonical SHA-256 Fingerprint"]
        Hash --> SQLite["Lookup in Pure-Go SQLite Index"]
    end

    subgraph RecordPath["Streaming Capture & Secret Scrubbing Pipeline"]
        UpResp["Upstream HTTP / SSE Response"] --> Chunks["Capture Chunks + Inter-Chunk Delay (delta_ms)"]
        Chunks --> Scrub["Secret Redactor (Regex + Shannon Entropy Scanner)"]
        Scrub --> Placeholders["Replace Keys, Cookies, Tokens with Placeholders"]
        Placeholders --> Disk["Write Git-Safe YAML/JSON Cassette"]
        Disk --> UpdateIdx["Insert Fingerprint Metadata into SQLite"]
    end
```

---

### Phase 3: Instant Offline Replay & Stateful Webhook Simulation

Once traffic is captured, MockForge switches to **Replay mode**—answering HTTPS requests locally in **under 2 milliseconds** at **$0 cost**, even completely offline.

* **Stateful Resource Tracking (`state/`)**: Real APIs maintain server-side state. MockForge runs a lightweight in-memory state machine so created resource IDs, status transitions (`created` → `authorized` → `captured`), and pagination cursors remain consistent across chained requests (`POST /v1/orders` → `order_9812` → `GET /v1/orders/order_9812`).
* **Signed Async Webhook Firing (`webhook/`)**: Payment, messaging, and telephony workflows depend on asynchronous server-to-server callbacks. When your app triggers a payment or call action, MockForge schedules and delivers a matching webhook back to your local server (`localhost:3000/webhooks/...`)—cryptographically signed via **HMAC-SHA256** (`X-Razorpay-Signature`, `Stripe-Signature`, Twilio signatures) using your configured local test secret so your production signature verification middleware runs unmodified.

```mermaid
sequenceDiagram
    participant App as Your Backend App
    participant MF as MockForge Proxy and State
    participant WH as Webhook Scheduler and Signer
    participant LocalWH as App Webhook Handler

    App->>MF: POST /v1/orders with amount 50000 INR
    MF->>MF: Generate ID order_9812 and set State to created
    MF-->>App: 200 OK id order_9812 status created under 2 ms

    App->>MF: POST /v1/orders/order_9812/capture
    MF->>MF: Transition State created to authorized to captured
    MF-->>App: 200 OK id order_9812 status captured
    MF->>WH: Enqueue payment.captured event with configured delay

    Note over WH: Construct payload and compute HMAC-SHA256 signature
    WH->>LocalWH: POST /webhooks/razorpay with X-Razorpay-Signature
    LocalWH->>LocalWH: Verify HMAC signature unmodified
    LocalWH-->>WH: 200 OK
```

#### Resource State Machine Transitions

```mermaid
stateDiagram-v2
    [*] --> NonExistent
    NonExistent --> Created : POST /v1/orders (assign order_9812)
    Created --> Authorized : POST /v1/payments/authorize
    Created --> Failed : Chaos 4xx/5xx or Partial Failure Rule
    Authorized --> Captured : POST /v1/orders/order_9812/capture
    Authorized --> Failed : Capture Timeout / 429 Exhausted
    Captured --> Refunded : POST /v1/payments/refund
    Created --> Created : GET /v1/orders/order_9812 (state consistent)
    Captured --> Captured : GET /v1/orders/order_9812 (returns captured)
```

---

### Phase 4: Programmable Chaos & Fault Injection

Through declarative rules in `mockforge.yaml` or hot-reloaded TUI/CLI toggles, MockForge stress-tests resilience against real-world upstream and webhook failures without restarting your application.

* **Network & Protocol Faults**: Fixed or jittered latency spikes, raw TCP connection resets mid-response, and mid-stream SSE disconnects (killing an LLM token stream at chunk `N`, e.g., token 40, to test client recovery).
* **API-Level Faults**: Deterministic `429 Too Many Requests` bursts with `Retry-After` headers, retry-sequence failures (`502`/`503` on attempts 1–2, `200 OK` on attempt 3), and malformed JSON payloads.
* **Webhook Chaos**: Configurable delivery delays, duplicate webhook deliveries (to test idempotency keys), and out-of-order event sequences (e.g., delivering `payment.captured` before `payment.authorized`).

```mermaid
flowchart TD
    Req["Matched Request or Scheduled Webhook"] --> Eval["Chaos Rule Evaluator (chaos/)"]
    Eval --> Lat{"Latency Rule?"}
    Lat -->|Yes| Sleep["Inject Fixed or Jittered Delay"]
    Lat -->|No| RetryCheck
    Sleep --> RetryCheck{"Retry Sequence Counter?"}
    RetryCheck -->|"Attempt 1..N-1"| ForceErr["Return 429 + Retry-After or 502/503"]
    RetryCheck -->|"Attempt >= N"| PayloadCheck{"Payload / Stream Rule?"}
    PayloadCheck -->|Malformed Body| Corrupt["Truncate or Corrupt JSON Body"]
    PayloadCheck -->|Mid-Stream SSE Drop| StreamDrop["Stream Chunks 1..K then Close Socket / RST_STREAM"]
    PayloadCheck -->|Webhook Chaos| WHChaos["Apply Delay, Duplicate Delivery, or Out-of-Order Queue"]
    PayloadCheck -->|Normal| Normal["Proceed with Clean Replay"]
```

```mermaid
sequenceDiagram
    participant Client as Dev App Client
    participant MF as MockForge Chaos Engine

    Note over Client,MF: Scenario A - Mid-Stream LLM SSE Drop at Token 40
    Client->>MF: POST /v1/chat/completions stream true
    loop Tokens 1..40 replayed with recorded delta_ms
        MF-->>Client: SSE token chunk
    end
    MF-xClient: Force TCP Reset or RST_STREAM at Token 40

    Note over Client,MF: Scenario B - Retry Sequence Fail 1-2 Succeed 3
    Client->>MF: POST /v1/payments/capture Attempt 1
    MF-->>Client: 429 Too Many Requests with Retry-After 1
    Client->>MF: POST /v1/payments/capture Attempt 2
    MF-->>Client: 503 Service Unavailable
    Client->>MF: POST /v1/payments/capture Attempt 3
    MF-->>Client: 200 OK Captured
```

---

### Phase 5: AI On-Demand Synthesis (The "Cache-Once" Layer)

Calling an LLM on every mocked HTTP request would be slow, nondeterministic, and expensive. MockForge keeps AI **strictly off the live hot path**, using it solely as a **compile-time / cache-miss synthesizer**:

* **Automatic Schema Inference (`synth/`)**: Continuously analyzes recorded traffic per host to infer compact JSON Schemas and domain conventions (ID prefixes like `pay_` or `order_`, integer currency units like paise/cents, ISO-8601 timestamps, and provider error shapes).
* **Zero-Manual-Fixture Miss Synthesis**: When your app calls a brand-new endpoint or parameter combination absent from the cassette store, MockForge sends the normalized request plus the host's inferred schemas to a fast cloud LLM (Gemini, Claude, or OpenAI using structured JSON output) **once**, validates the generated response against `santhosh-tekuri/jsonschema/v6`, serves it, and saves it permanently as a synthetic cassette. Every subsequent hit replays locally in `< 2 ms` for `$0`.
* **Natural-Language Scenario Compiler (`mockforge scenario`)**: Translates a plain-English edge case into a deterministic local YAML scenario rule grounded in your recorded schemas—executing locally with zero further LLM calls.

```mermaid
flowchart TD
    Miss["Cache Miss on Unrecorded Endpoint"] --> LoadSchema["Load Inferred Host JSON Schemas & Conventions (synth/)"]
    LoadSchema --> CallLLM["Call Provider-Agnostic LLM Once (Gemini / Claude / OpenAI Structured JSON)"]
    CallLLM --> Validate{"Validate with santhosh-tekuri/jsonschema/v6"}
    Validate -->|Invalid Schema| Repair["Retry / Constrain Against Schema"]
    Repair --> Validate
    Validate -->|Valid| Save["Persist as Synthetic Cassette (YAML + SQLite Index)"]
    Save --> Serve["Serve Response to Dev App (AI-SYNTH)"]
    Serve -.->|"All Future Requests"| FastReplay["REPLAY Locally (< 2 ms, $0 Cost, 0 AI Calls)"]
```

```mermaid
flowchart LR
    Prompt["CLI: mockforge scenario 'Razorpay checkout: first capture 429, retry succeeds, webhook fires twice 3s apart'"] --> Context["Attach Recorded Host Schemas & Endpoint Signatures"]
    Context --> Compiler["LLM Scenario Compiler (One-Time Compile)"]
    Compiler --> YAML["Emit Deterministic YAML Rule in mockforge.yaml"]
    YAML --> LocalExec["Chaos & Webhook Engines Execute Locally (Zero Further LLM Calls)"]
```

---

### Phase 6: Schema Drift Detection, Live TUI & Diagnostics

* **Drift Verification (`mockforge verify`)**: Recorded mocks can silently go stale when an API provider adds fields, removes attributes, or changes types. `mockforge verify` sends a controlled sample of recorded requests to the real upstream API, compares response schemas structurally (ignoring dynamic values like IDs and timestamps), and reports **added**, **removed**, or **type-changed** fields.
* **Interactive Terminal Dashboard (`tui/`)**: Built with Charmbracelet (`Bubble Tea` + `Lip Gloss`), displaying live traffic tagged by disposition (`REPLAY`, `RECORD`, `AI-SYNTH`, `CHAOS`, `PASSTHROUGH`), inspecting full request/response pairs, toggling chaos profiles on the fly without restarting your app, and forcing a single-endpoint re-record with one keypress.
* **Diagnostics (`mockforge doctor`)**: Verifies Root CA generation/permissions, scoped proxy env vars across runtimes, local port binding, SQLite index health, and synthesis LLM API connectivity.

```mermaid
flowchart LR
    Index["SQLite Cassette Index"] --> Sampler["Select Controlled Sample per Host/Route"]
    Sampler --> LiveReq["Send Sampled Request to Live Upstream API"]
    Sampler --> StoredSchema["Load Recorded / Inferred JSON Schema"]
    LiveReq --> LiveSchema["Extract Structural Schema from Live Response"]
    StoredSchema --> Diff["Structural JSON Diff Engine (verify/)"]
    LiveSchema --> Diff
    Diff --> Report["Drift Report: Added / Removed / Type-Changed Fields"]
```

---

## Internal Package Boundaries

MockForge enforces strict separation between TLS networking, semantic matching, cassette persistence, stateful/chaos simulation, AI synthesis, drift verification, and terminal UI:

```mermaid
flowchart TD
    CLI["cmd / Cobra CLI & doctor/"] --> TUI["tui/ (Bubble Tea + Lip Gloss)"]
    CLI --> Proxy["proxy/ (CONNECT Tunnel, HTTP/1.1, HTTP/2, SSE)"]
    CLI --> Verify["verify/ (Live vs Cassette Schema Diff)"]
    CLI --> Synth["synth/ (Schema Inferrer, LLM Synth, NL Compiler)"]

    Proxy --> CA["ca/ (ECDSA P-256 Root CA, SNI Leaf Mint, LRU, wrap)"]
    Proxy --> Matcher["matcher/ (Canonicalizer, Volatile Stripper, Fingerprinter)"]
    Proxy --> Chaos["chaos/ (Latency, Status, Retry Counters, Stream Drops)"]
    Proxy --> Store["store/ (YAML/JSON Cassettes, Redactor, SQLite Index)"]
    Proxy --> State["state/ (Resource Tracker & Transitions)"]

    State --> Webhook["webhook/ (Async Scheduler & HMAC-SHA256 Signer)"]
    Chaos --> Webhook
    Synth --> Store
    Verify --> Store
    TUI -.->|"Hot-reload rules & live stream"| Chaos
    TUI -.->|"One-key re-record"| Proxy
```

| Package | Responsibility |
| :--- | :--- |
| `ca/` | ECDSA P-256 Root CA generation/loading, dynamic SNI leaf cert minting, `hashicorp/golang-lru/v2` cache, and scoped subprocess env injection (`wrap`). |
| `proxy/` | HTTP/HTTPS `CONNECT` tunnel handler, allowlist vs. raw TCP passthrough router, HTTP/1.1 + HTTP/2 + SSE streaming interceptor. |
| `matcher/` | Request canonicalizer, volatile header/field stripper, route-template matcher, and semantic SHA-256 request fingerprinter. |
| `store/` | Git-friendly YAML/JSON cassette serializer, regex + Shannon entropy secret redactor, and embedded pure-Go SQLite index (`modernc.org/sqlite`). |
| `state/` | Lightweight in-memory resource state tracker (created IDs, `created -> authorized -> captured` transitions, pagination cursors). |
| `webhook/` | Async webhook job scheduler and cryptographic HMAC-SHA256 signature generator (`X-Razorpay-Signature`, `Stripe-Signature`, Twilio). |
| `chaos/` | Rule evaluator for fixed/jittered latency, HTTP status overrides, retry-sequence counters, mid-stream TCP/SSE resets, and webhook chaos. |
| `synth/` | Traffic-to-JSON-Schema inferrer, cache-miss LLM response generator, `jsonschema/v6` validator, and natural-language-to-YAML scenario compiler. |
| `verify/` | Controlled live API sampler and structural JSON schema diffing engine for detecting API drift. |
| `tui/` & `doctor/` | Live Charmbracelet dashboard (traffic disposition feed, inspector, live chaos toggle, single-key re-record) and environment health diagnostics. |

---

## Configuration and Cassette Data Model

### Entity-Relationship Model

```mermaid
erDiagram
    CASSETTE ||--o{ INTERACTION : contains
    CASSETTE ||--o{ HOST_SCHEMA : infers
    INTERACTION ||--o{ SSE_CHUNK : streams
    INTERACTION ||--o| STATE_TRANSITION : triggers
    STATE_TRANSITION ||--o{ WEBHOOK_JOB : schedules
    CHAOS_RULE }o--o| INTERACTION : modifies
    CHAOS_RULE }o--o| WEBHOOK_JOB : perturbs

    CASSETTE {
        string host PK
        string route_template
        string version
        datetime updated_at
    }
    INTERACTION {
        string fingerprint PK
        string method
        string path
        string source
        int status_code
        boolean scrubbed
        datetime recorded_at
    }
    SSE_CHUNK {
        int sequence PK
        int delta_ms
        string payload
    }
    HOST_SCHEMA {
        string host PK
        string endpoint
        string json_schema
        string id_prefix
    }
    STATE_TRANSITION {
        string entity_id PK
        string resource_type
        string from_state
        string to_state
    }
    WEBHOOK_JOB {
        string job_id PK
        string target_url
        string signature_header
        int delay_ms
        boolean duplicate
    }
    CHAOS_RULE {
        string rule_name PK
        string match_pattern
        int latency_ms
        int fail_until_attempt
        int drop_at_chunk
    }
```

### Illustrative `mockforge.yaml` Configuration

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
  ignore_json_fields:
    - timestamp
    - created_at
    - nonce
    - idempotency_key

webhooks:
  target_base_url: http://localhost:3000
  secrets:
    razorpay: ${MOCKFORGE_RAZORPAY_WEBHOOK_SECRET}
    stripe: ${MOCKFORGE_STRIPE_WEBHOOK_SECRET}

chaos:
  rules:
    - name: checkout_rate_limit_then_duplicate_webhook
      match: POST /v1/payments/*/capture
      fail_attempts: 2
      fail_status: 429
      retry_after_seconds: 1
      webhook:
        event: payment.captured
        path: /webhooks/razorpay
        duplicate: true
        delay_ms: 3000

synthesis:
  enabled: true
  provider: gemini # gemini | claude | openai
```

### Target Local Directory Layout

```text
~/.config/mockforge/
├── ca.crt                  # Local ECDSA P-256 Root CA certificate
└── ca.key                  # Root CA private key (never exposed to apps)

<your-project>/
├── mockforge.yaml          # Allowlist, matching rules, webhooks, chaos scenarios
└── .mockforge/
    ├── index.db            # Local SQLite lookup index (gitignored)
    ├── schemas/            # Inferred host JSON Schemas
    └── cassettes/          # Scrubbed, Git-committable YAML/JSON cassettes
        ├── api.openai.com/
        ├── api.razorpay.com/
        └── api.twilio.com/
```

---

## CLI Command Reference

```mermaid
flowchart LR
    Init["1. mockforge init (Create Local ECDSA Root CA)"] --> Doctor["2. mockforge doctor (Verify CA, Ports & LLM Key)"]
    Doctor --> Wrap["3. mockforge wrap -- npm run dev (Record / Auto / Replay)"]
    Wrap --> Scenario["4. mockforge scenario '...' (Compile NL Edge Cases to YAML)"]
    Wrap --> Verify["5. mockforge verify (Detect Live API Schema Drift)"]
    Verify --> Git["6. Commit Scrubbed YAML Cassettes to Git"]
```

| Command | Purpose |
| :--- | :--- |
| `mockforge init` | Generates the local ECDSA P-256 Root CA and initializes user configuration. |
| `mockforge doctor` | Checks CA files, scoped proxy environment behavior, port availability, SQLite index, and LLM API connectivity. |
| `mockforge wrap -- <cmd>` | Launches any dev command (`node`, `python`, `go`, `curl`) with scoped proxy & CA env vars and starts the MITM engine + live TUI. |
| `mockforge record` | Runs the proxy in explicit **Record** mode, capturing and scrubbing live responses into cassettes. |
| `mockforge replay` | Runs the proxy strictly offline in **Replay** mode (`< 2 ms` latency, zero upstream network calls). |
| `mockforge scenario "<prompt>"` | Compiles a natural-language edge case description into a deterministic local YAML chaos/webhook rule using inferred host schemas. |
| `mockforge verify` | Samples recorded cassettes against live upstream APIs and reports structural schema drift (added, removed, or type-changed fields). |

### Planned End-to-End Developer Workflow

```bash
# 1. Generate local ECDSA P-256 Root CA once
mockforge init

# 2. Verify CA setup, proxy port binding, and optional LLM synthesis key
mockforge doctor

# 3. Launch your app with zero code changes (records on miss, replays on hit)
mockforge wrap -- npm run dev

# 4. Compile a plain-English chaos & webhook edge case into local YAML
mockforge scenario "simulate a Razorpay checkout where the first capture returns 429, the retry succeeds, and the webhook fires twice 3 seconds apart"

# 5. Periodically verify recorded cassettes haven't drifted from live APIs
mockforge verify
```

---

## End-to-End Tech Stack

| Layer | Technology / Library | Purpose |
| :--- | :--- | :--- |
| **Core Language & Runtime** | ![Go](https://img.shields.io/badge/Go_1.23+-00ADD8?style=flat-square&logo=go&logoColor=white) | Single cross-platform static binary (macOS & Windows), low-latency concurrent proxying, first-class TLS and HTTP stdlib. |
| **TLS MITM & Cert Minting** | ![TLS](https://img.shields.io/badge/crypto%2Ftls_%E2%80%A2_x509_%E2%80%A2_ecdsa-2C2255?style=flat-square&logo=letsencrypt&logoColor=white) ![LRU](https://img.shields.io/badge/hashicorp%2Fgolang--lru%2Fv2-7B42BC?style=flat-square&logo=go&logoColor=white) | Local ECDSA P-256 Root CA, dynamic SNI leaf cert signing, and fast in-memory LRU cert caching. |
| **HTTP / HTTP2 / SSE Proxy** | ![HTTP](https://img.shields.io/badge/net%2Fhttp-00ADD8?style=flat-square&logo=go&logoColor=white) ![HTTP2](https://img.shields.io/badge/golang.org%2Fx%2Fnet%2Fhttp2-0B5FFF?style=flat-square&logo=go&logoColor=white) | `CONNECT` tunneling, transparent raw TCP passthrough, HTTP/2 framing, and chunk-accurate SSE streaming capture/replay. |
| **Cassette Storage & Index** | ![YAML](https://img.shields.io/badge/gopkg.in%2Fyaml.v3-CB171E?style=flat-square&logo=yaml&logoColor=white) ![JSON](https://img.shields.io/badge/JSON-000000?style=flat-square&logo=json&logoColor=white) ![SQLite](https://img.shields.io/badge/modernc.org%2Fsqlite_%28No_CGO%29-003B57?style=flat-square&logo=sqlite&logoColor=white) | Human-readable, Git-committable cassette files paired with an embedded pure-Go SQLite index for instant lookups. |
| **Schema Inference & Validation** | ![Go](https://img.shields.io/badge/Custom_Go_Inferrer-00ADD8?style=flat-square&logo=go&logoColor=white) ![JSON Schema](https://img.shields.io/badge/santhosh--tekuri%2Fjsonschema%2Fv6-000000?style=flat-square&logo=json&logoColor=white) | Derives JSON Schemas from recorded traffic, validates AI-synthesized responses, and detects live API schema drift. |
| **Webhook Signing & Redaction** | ![HMAC](https://img.shields.io/badge/crypto%2Fhmac_%E2%80%A2_sha256-1E293B?style=flat-square&logo=openssl&logoColor=white) ![Entropy](https://img.shields.io/badge/Regex_%2B_Shannon_Entropy-F05032?style=flat-square&logo=git&logoColor=white) | Re-signs simulated local webhooks (Stripe/Razorpay/Twilio formats) and strips live secrets before disk persistence. |
| **AI Synthesis Layer** | ![Gemini](https://img.shields.io/badge/Gemini-8E75B2?style=flat-square&logo=googlegemini&logoColor=white) ![Claude](https://img.shields.io/badge/Claude-D97757?style=flat-square&logo=anthropic&logoColor=white) ![OpenAI](https://img.shields.io/badge/OpenAI-412991?style=flat-square&logo=openai&logoColor=white) | Provider-agnostic LLM HTTP client with structured JSON output for cache-miss endpoint synthesis and NL-to-YAML compilation. |
| **CLI & Live TUI** | ![Cobra](https://img.shields.io/badge/Cobra-00ADD8?style=flat-square&logo=go&logoColor=white) ![Bubble Tea](https://img.shields.io/badge/Bubble_Tea_%26_Lip_Gloss-FF5F87?style=flat-square&logo=go&logoColor=white) | Clean subcommands (`init`, `wrap`, `record`, `replay`, `scenario`, `verify`, `doctor`) and live traffic/chaos terminal dashboard. |
| **Testing & Release** | ![Go Test](https://img.shields.io/badge/go_test_--race_%E2%80%A2_httptest-00ADD8?style=flat-square&logo=go&logoColor=white) ![Actions](https://img.shields.io/badge/GitHub_Actions_%E2%80%A2_GoReleaser-2088FF?style=flat-square&logo=githubactions&logoColor=white) | Race-checked MITM/TLS integration suites across macOS and Windows runners with automated static binary releases. |

---

## Key Engineering Challenges

1. **Clean TLS MITM Without Breaking Developer Machines**: Managing per-process certificate trust consistently across Node.js (`NODE_EXTRA_CA_CERTS`), Python `requests`/`httpx` (`REQUESTS_CA_BUNDLE`, `SSL_CERT_FILE`), Go, and `curl` on macOS and Windows—while transparently passing through non-allowlisted or certificate-pinned domains at the raw TCP layer.
2. **Semantic Request Matching**: Naive URL+body hashing produces constant cache misses from rotating JWTs, timestamps, and random UUIDs. Designing a deterministic normalization pipeline that strips volatile metadata while still distinguishing genuinely distinct API calls and coordinating with stateful route templates (`/v1/orders/:id`).
3. **Streaming & Chunk-Level Chaos**: Most mock proxies buffer entire responses before replying, breaking LLM token streaming. Preserving chunk boundaries and inter-chunk `delta_ms` timing—and injecting mid-stream TCP resets or HTTP/2 `RST_STREAM` drops—requires careful unbuffered streaming I/O.
4. **Making AI Deterministic & Zero-Latency After Hit 1**: Constraining LLM outputs with inferred JSON Schemas, validating before persistence, and compiling natural-language edge cases into pure local YAML state machines eliminates latency, cost, and non-determinism from the live request path.

---

## Project Status & License

This repository currently contains the end-to-end architecture specification and documentation for **MockForge**. Implementation is organized around the six lifecycle phases (`ca/` & `proxy/` → `matcher/` & `store/` → `state/` & `webhook/` → `chaos/` → `synth/` → `verify/`, `tui/`, & `doctor/`).

Licensed under the [MIT License](LICENSE).
