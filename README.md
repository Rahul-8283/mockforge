<div align="center">

<h1><img src="web/app/icon.svg" width="38" height="38" alt="" align="absmiddle"> MockForge</h1>

**Local TLS-Terminating MITM Proxy, Deterministic Record-Replay Engine & Gemini-Powered API Virtualizer**

*Record real HTTPS API flows once. Replay them offline in `< 2 ms` at `$0` cost. Inject realistic chaos, simulate signed stateful webhooks, and synthesize missing endpoints with Gemini—without changing a single line of application code.*

<p>
  <img src="https://img.shields.io/badge/Go-1.27.4-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.27.4" />
  <img src="https://img.shields.io/badge/Platforms-macOS_%E2%80%A2_Windows-1F2937?style=for-the-badge&logo=apple&logoColor=white" alt="macOS and Windows" />
  <img src="https://img.shields.io/badge/Binary-Single_Static_Executable-374151?style=for-the-badge&logo=gnubash&logoColor=white" alt="Single Static Binary" />
  <img src="https://img.shields.io/badge/License-MIT-10B981?style=for-the-badge&logo=opensourceinitiative&logoColor=white" alt="MIT License" />
</p>

<p>
  <a href="#the-core-problem">Problem</a> •
  <a href="#end-to-end-product-flow">Product Flow</a> •
  <a href="#architecture">Architecture</a> •
  <a href="#end-to-end-lifecycle-details">Lifecycle</a> •
  <a href="#internal-package-boundaries">Packages</a> •
  <a href="#configuration-and-cassette-data-model">Data Model & Config</a> •
  <a href="#cli-command-reference">CLI</a> •
  <a href="#end-to-end-tech-stack">Tech Stack</a> •
  <a href="#key-engineering-challenges">Engineering Challenges</a>
</p>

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

## End-to-End Product Flow

MockForge follows a six-stage development loop. Capture one representative flow from a real provider. Replay it locally while building. Add the exact failures your application must survive. Run the workflow offline in CI. Then verify a controlled sample against the live provider when you want to detect contract drift.

```mermaid
flowchart LR
    A["Existing application"] --> B["Scoped wrap environment"]
    B --> C{"Host allowlisted?"}
    C -->|No| D["Encrypted passthrough"]
    C -->|Yes| E["Local TLS termination"]
    E --> F["Semantic fingerprint"]
    F --> G{"Cassette match?"}
    G -->|Yes| H["Replay locally"]
    G -->|No, record/auto| I["Call upstream and capture"]
    G -->|No, replay| J["Gemini synthesis or 502"]
    H --> K["State and chaos rules"]
    I --> K
    J --> K
    K --> L["Response and signed webhook"]
    style F fill:#fff0e5,stroke:#f45111,color:#26190f
    style K fill:#fff0e5,stroke:#f45111,color:#26190f
```

```mermaid
sequenceDiagram
    participant Dev as Developer
    participant App as Existing app
    participant MF as MockForge
    participant API as Provider API
    participant Store as Local cassette store
    Dev->>MF: Configure allowlist and rules
    Dev->>App: Run existing command through wrap
    App->>MF: HTTPS request
    MF->>Store: Normalize and look up fingerprint
    alt Record or auto miss
        MF->>API: Forward request
        API-->>MF: Response or SSE stream
        MF->>Store: Scrub and persist exchange
    else Replay hit
        Store-->>MF: Response and stream timing
    else Replay miss with Gemini enabled
        MF->>MF: Build scrubbed schema prompt
        MF->>Store: Validate and persist generated response
    end
    MF-->>App: Response, injected fault, or state response
    MF-->>App: Optional signed webhook callback
```

The result is a feedback loop. The first live call becomes a fixture. Every subsequent local call is fast and deterministic. Chaos and state rules turn that fixture into a realistic test surface. `verify` closes the loop by showing when the provider contract has changed.

## Architecture

MockForge compiles to a **single static Go binary** (`1.27.4`) that sits transparently between your local development process and external HTTPS APIs via scoped environment injection (`mockforge wrap -- <command>`).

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
        Allowlisted["Allowlisted APIs (api.example.com, api.razorpay.com, api.twilio.com)"]
        NonAllowlisted["Non-Allowlisted / Pinned Hosts"]
        LLM["Gemini API"]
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
    SynthCheck -->|Yes| AISynth["AI-SYNTH: Send Request + Host Schema to Gemini -> Validate -> Save Cassette"]
    SynthCheck -->|No| MissErr["Return 502 MockForge Unrecorded Miss"]
    StateApply --> WHCheck{"Triggers Async Webhook?"}
    Fault --> WHCheck
    UpRecord --> WHCheck
    AISynth --> WHCheck
    WHCheck -->|Yes| FireWH["Schedule & Sign Webhook (HMAC-SHA256) with Webhook Chaos"]
    WHCheck -->|No| Done["Response Delivered to Dev App"]
```

---

## End-to-end lifecycle details

### Scoped trust and interception

`mockforge init` creates an ECDSA P-256 root CA in the user configuration directory. `mockforge wrap -- <command>` injects proxy and CA variables into the child process. The CA is not installed globally, and `ca.key` is never exposed to the child. Exact and wildcard allowlisted hosts are terminated locally. Other hosts remain raw TCP passthrough, preserving certificate-pinned services and local authentication providers.

### Capture and match

The matcher resolves route templates, removes configured volatile headers and query values, strips selected JSON fields recursively, sorts stable values, and hashes the canonical representation with SHA-256. Redaction runs before any cassette, SQLite, schema, or Gemini write. Streaming responses are captured as ordered chunks with `delta_ms`, then replayed with original timing or instantly with `--fast-stream`.

### Replay, state, and callbacks

A replay hit serves from YAML or JSON. A miss in `record` or `auto` forwards upstream and saves a scrubbed cassette. A miss in `replay` returns a diagnostic 502 unless Gemini synthesis is enabled. State resources generate IDs, enforce transitions, and keep chained requests consistent. Successful transitions can enqueue signed Razorpay, Stripe, Twilio, or generic webhook callbacks.

```mermaid
flowchart TD
    Request["Request"] --> Fingerprint["Canonical fingerprint"]
    Fingerprint --> Hit{"Cassette hit?"}
    Hit -->|Yes| State["Apply state and chaos"]
    Hit -->|No| Mode{"Mode"}
    Mode -->|record or auto| Capture["Forward, redact, save"]
    Mode -->|replay| Gemini{"Gemini enabled?"}
    Gemini -->|Yes| Synthesize["Validate and save response"]
    Gemini -->|No| Miss["Diagnostic 502 miss"]
    Capture --> State
    Synthesize --> State
    State --> Response["Replay or simulated response"]
```

### Chaos and confidence

Chaos rules add fixed or jittered latency, deterministic retry failures, custom response headers, malformed JSON, TCP resets, and SSE drops. The TUI exposes traffic, chaos, logs, filters, counters, and one-shot re-recording. `mockforge doctor` checks CA files, permissions, bundle health, ports, SQLite integrity, cassette hygiene, webhook readiness, and Gemini readiness.

```mermaid
sequenceDiagram
    participant App as Application
    participant MF as MockForge
    participant Hook as Local webhook receiver
    App->>MF: Capture or replay request
    MF-->>App: 429, stream drop, or normal response
    App->>MF: Retry request
    MF-->>App: Successful state transition
    MF->>Hook: Signed callback
    MF->>Hook: Optional duplicate callback
```

### Drift verification

`mockforge verify` samples recordings by host and route, sends controlled probes to the live API, compares status and response structure, and reports removed fields, type changes, or other findings. Mutating routes are skipped unless explicitly approved.

---

## Internal Package Boundaries

MockForge enforces strict separation between TLS networking, semantic matching, cassette persistence, stateful/chaos simulation, AI synthesis, drift verification, and terminal UI:

```mermaid
flowchart TD
    CLI["cmd / Cobra CLI & doctor/"] --> TUI["tui/ (Bubble Tea + Lip Gloss)"]
    CLI --> Proxy["proxy/ (CONNECT Tunnel, HTTP/1.1, HTTP/2, SSE)"]
    CLI --> Verify["verify/ (Live vs Cassette Schema Diff)"]
    CLI --> Synth["synth/ (Schema Inferrer, Gemini Synth, NL Compiler)"]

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
| `synth/` | Traffic-to-JSON-Schema inferrer, Gemini response generator, `jsonschema/v6` validator, and natural-language-to-YAML scenario compiler. |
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
    - api.example.com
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
  provider: gemini
```

Export the only required AI credential before enabling synthesis or compiling a scenario.

```sh
export GEMINI_API_KEY=your-gemini-key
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
        ├── api.example.com/
        ├── api.razorpay.com/
        └── api.twilio.com/
```

---

## CLI Command Reference

```mermaid
flowchart LR
    Init["1. mockforge init (Create Local ECDSA Root CA)"] --> Doctor["2. mockforge doctor (Verify CA, Ports & Gemini Key)"]
    Doctor --> Wrap["3. mockforge wrap -- npm run dev (Record / Auto / Replay)"]
    Wrap --> Scenario["4. mockforge scenario '...' (Compile NL Edge Cases to YAML)"]
    Wrap --> Verify["5. mockforge verify (Detect Live API Schema Drift)"]
    Verify --> Git["6. Commit Scrubbed YAML Cassettes to Git"]
```

| Command | Purpose |
| :--- | :--- |
| `mockforge init` | Generates the local ECDSA P-256 Root CA and initializes user configuration. |
| `mockforge doctor` | Checks CA files, scoped proxy environment behavior, port availability, SQLite index, and Gemini API connectivity. |
| `mockforge wrap -- <cmd>` | Launches any dev command (`node`, `python`, `go`, `curl`) with scoped proxy & CA env vars and starts the MITM engine + live TUI. |
| `mockforge record` | Runs the proxy in explicit **Record** mode, capturing and scrubbing live responses into cassettes. |
| `mockforge replay` | Runs the proxy strictly offline in **Replay** mode (`< 2 ms` latency, zero upstream network calls). |
| `mockforge scenario "<prompt>"` | Compiles a natural-language edge case description into a deterministic local YAML chaos/webhook rule using inferred host schemas. |
| `mockforge verify` | Samples recorded cassettes against live upstream APIs and reports structural schema drift (added, removed, or type-changed fields). |

### Planned End-to-End Developer Workflow

```bash
# 1. Generate local ECDSA P-256 Root CA once
mockforge init

# 2. Verify CA setup, proxy port binding, and optional Gemini synthesis key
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
| **Core Language & Runtime** | ![Go](https://img.shields.io/badge/Go_1.27.4-00ADD8?style=flat-square&logo=go&logoColor=white) | Single cross-platform static binary (macOS & Windows), low-latency concurrent proxying, first-class TLS and HTTP stdlib. |
| **TLS MITM & Cert Minting** | ![TLS](https://img.shields.io/badge/crypto%2Ftls_%E2%80%A2_x509_%E2%80%A2_ecdsa-2C2255?style=flat-square&logo=letsencrypt&logoColor=white) ![LRU](https://img.shields.io/badge/hashicorp%2Fgolang--lru%2Fv2-7B42BC?style=flat-square&logo=go&logoColor=white) | Local ECDSA P-256 Root CA, dynamic SNI leaf cert signing, and fast in-memory LRU cert caching. |
| **HTTP / HTTP2 / SSE Proxy** | ![HTTP](https://img.shields.io/badge/net%2Fhttp-00ADD8?style=flat-square&logo=go&logoColor=white) ![HTTP2](https://img.shields.io/badge/golang.org%2Fx%2Fnet%2Fhttp2-0B5FFF?style=flat-square&logo=go&logoColor=white) | `CONNECT` tunneling, transparent raw TCP passthrough, HTTP/2 framing, and chunk-accurate SSE streaming capture/replay. |
| **Cassette Storage & Index** | ![YAML](https://img.shields.io/badge/gopkg.in%2Fyaml.v3-CB171E?style=flat-square&logo=yaml&logoColor=white) ![JSON](https://img.shields.io/badge/JSON-000000?style=flat-square&logo=json&logoColor=white) ![SQLite](https://img.shields.io/badge/modernc.org%2Fsqlite_%28No_CGO%29-003B57?style=flat-square&logo=sqlite&logoColor=white) | Human-readable, Git-committable cassette files paired with an embedded pure-Go SQLite index for instant lookups. |
| **Schema Inference & Validation** | ![Go](https://img.shields.io/badge/Custom_Go_Inferrer-00ADD8?style=flat-square&logo=go&logoColor=white) ![JSON Schema](https://img.shields.io/badge/santhosh--tekuri%2Fjsonschema%2Fv6-000000?style=flat-square&logo=json&logoColor=white) | Derives JSON Schemas from recorded traffic, validates AI-synthesized responses, and detects live API schema drift. |
| **Webhook Signing & Redaction** | ![HMAC](https://img.shields.io/badge/crypto%2Fhmac_%E2%80%A2_sha256-1E293B?style=flat-square&logo=openssl&logoColor=white) ![Entropy](https://img.shields.io/badge/Regex_%2B_Shannon_Entropy-F05032?style=flat-square&logo=git&logoColor=white) | Re-signs simulated local webhooks (Stripe/Razorpay/Twilio formats) and strips live secrets before disk persistence. |
| **AI Synthesis Layer** | ![Gemini](https://img.shields.io/badge/Google_Gemini-8E75B2?style=flat-square&logo=googlegemini&logoColor=white) | Gemini HTTP client with structured JSON output for cache-miss endpoint synthesis and NL-to-YAML compilation. |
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

This repository contains the working MockForge implementation and its end-to-end documentation. The code is organized around the lifecycle phases (`ca/` and `proxy/` → `matcher/` and `store/` → `state/` and `webhook/` → `chaos/` → `synth/` → `verify/`, `tui/`, and `doctor/`).

Licensed under the [MIT License](LICENSE).

