<div align="center">

<p>
  <img src="web/app/icon.svg" width="72" height="72" alt="MockForge logo" />
</p>

<h1>MockForge</h1>

<p><strong>Record live HTTPS APIs once. Replay them offline in &lt; 2&nbsp;ms at $0 cost.</strong></p>

<p>
  A single static Go binary and local TLS-terminating MITM proxy that captures real API traffic,<br />
  simulates retries, streaming drops, and signed webhooks, synthesizes missing endpoints with Gemini,<br />
  and catches live schema drift — <strong>with zero code changes in your app.</strong>
</p>

<p>
  <a href="https://github.com/Rahul-8283/mockforge/releases/tag/v1.0.0"><img src="https://img.shields.io/badge/Release-v1.0.0-FF5917?style=for-the-badge" alt="Release v1.0.0" /></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.27.4-007D9C?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.27.4" /></a>
  <a href=".goreleaser.yaml"><img src="https://img.shields.io/badge/macOS_%C2%B7_Windows-arm64_%7C_amd64-242424?style=for-the-badge&logo=apple&logoColor=white" alt="macOS and Windows" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-1F6FEB?style=for-the-badge" alt="MIT License" /></a>
</p>

<table>
  <tr>
    <td align="center" width="20%"><strong>&lt; 2 ms</strong><br /><sub>Offline replay latency</sub></td>
    <td align="center" width="20%"><strong>$0</strong><br /><sub>Repeat API cost</sub></td>
    <td align="center" width="20%"><strong>0 lines</strong><br /><sub>App code changes</sub></td>
    <td align="center" width="20%"><strong>HTTP/1.1 · h2 · SSE</strong><br /><sub>Protocol fidelity</sub></td>
    <td align="center" width="20%"><strong>macOS · Windows</strong><br /><sub>Static binary (no CGO)</sub></td>
  </tr>
</table>

<p>
  <a href="#quickstart"><strong>Quickstart</strong></a> ·
  <a href="#index"><strong>Full Index</strong></a> ·
  <a href="#architecture"><strong>Architecture</strong></a> ·
  <a href="#test-a-checkout"><strong>Checkout Demo</strong></a> ·
  <a href="#verify-live-api-drift"><strong>Drift Verify</strong></a> ·
  <a href="#command-reference"><strong>CLI Reference</strong></a> ·
  <a href="https://github.com/Rahul-8283/mockforge/releases/tag/v1.0.0"><strong>Download v1.0.0</strong></a>
</p>

</div>

---

## Index

<table width="100%">
  <thead>
    <tr>
      <th align="left" width="34%">Overview &amp; Architecture</th>
      <th align="left" width="33%">Setup, Config &amp; Docs</th>
      <th align="left" width="33%">Testing, AI &amp; Operations</th>
    </tr>
  </thead>
  <tbody>
    <tr>
      <td valign="top">
        <strong><a href="#why-mockforge">Why MockForge</a></strong><br />
        &nbsp;&nbsp;• <a href="#where-the-time-goes">Where the time goes</a><br />
        &nbsp;&nbsp;• <a href="#one-recording-several-experiments">One recording, several experiments</a><br /><br />
        <strong><a href="#from-capture-to-verification">From capture to verification</a></strong><br />
        &nbsp;&nbsp;• <a href="#first-run--capture-a-baseline">First run · capture a baseline</a><br />
        &nbsp;&nbsp;• <a href="#second-run--take-the-provider-out-of-the-loop">Second run · offline replay</a><br />
        &nbsp;&nbsp;• <a href="#third-run--test-recovery">Third run · test recovery</a><br />
        &nbsp;&nbsp;• <a href="#later--check-what-changed-upstream">Later · check upstream drift</a><br />
        &nbsp;&nbsp;• <a href="#what-stays-local">What stays local</a><br /><br />
        <strong><a href="#checkout-under-failure">Checkout under failure</a></strong><br /><br />
        <strong><a href="#architecture">Architecture</a></strong><br />
        &nbsp;&nbsp;• <a href="#choose-a-mode">Choose a mode</a><br />
        &nbsp;&nbsp;• <a href="#how-trust-works">How trust works</a><br /><br />
        <strong><a href="#what-makes-a-replay-match">What makes a replay match?</a></strong><br />
        &nbsp;&nbsp;• <a href="#inside-a-cassette">Inside a cassette</a><br />
        &nbsp;&nbsp;• <a href="#how-requests-reach-a-response">How requests reach a response</a><br />
        &nbsp;&nbsp;• <a href="#from-a-matching-rule-to-a-useful-fixture">From a matching rule to a fixture</a><br />
        &nbsp;&nbsp;• <a href="#how-data-moves-through-storage">How data moves through storage</a><br />
        &nbsp;&nbsp;• <a href="#review-a-recording-before-reuse">Review a recording before reuse</a><br />
        &nbsp;&nbsp;• <a href="#inside-the-go-application">Inside the Go application</a><br />
        &nbsp;&nbsp;• <a href="#streaming-playback">Streaming playback</a>
      </td>
      <td valign="top">
        <strong><a href="#how-gemini-fills-a-gap">How Gemini fills a gap</a></strong><br />
        <strong><a href="#how-recordings-stay-useful">How recordings stay useful</a></strong><br />
        <strong><a href="#tech-stack">Tech stack</a></strong><br /><br />
        <strong><a href="#quickstart">Quickstart</a></strong><br />
        &nbsp;&nbsp;• <a href="#1-install-the-cli-from-source">1. Install the CLI from source</a><br />
        &nbsp;&nbsp;• <a href="#2-create-a-test-project">2. Create a test project</a><br />
        &nbsp;&nbsp;• <a href="#3-record-a-response">3. Record a response</a><br />
        &nbsp;&nbsp;• <a href="#4-replay-it">4. Replay it</a><br />
        &nbsp;&nbsp;• <a href="#5-wrap-your-own-app">5. Wrap your own app</a><br /><br />
        <strong><a href="#configure-a-project">Configure a project</a></strong><br />
        &nbsp;&nbsp;• <a href="#keep-unrelated-services-outside-the-recording">Exclude unrelated services</a><br />
        &nbsp;&nbsp;• <a href="#separate-fixture-sets">Separate fixture sets</a><br />
        &nbsp;&nbsp;• <a href="#tune-the-request-match">Tune the request match</a><br />
        &nbsp;&nbsp;• <a href="#choose-a-client">Choose a client</a><br />
        &nbsp;&nbsp;• <a href="#run-the-proxy-separately">Run the proxy separately</a><br /><br />
        <strong>Reference Docs</strong><br />
        &nbsp;&nbsp;• <a href="docs/architecture.md">docs/architecture.md</a><br />
        &nbsp;&nbsp;• <a href="docs/cassette-format.md">docs/cassette-format.md</a><br />
        &nbsp;&nbsp;• <a href="docs/troubleshooting.md">docs/troubleshooting.md</a><br />
        &nbsp;&nbsp;• <a href="docs/PRD.md">docs/PRD.md</a> · <a href="docs/TRD.md">docs/TRD.md</a>
      </td>
      <td valign="top">
        <strong><a href="#test-a-checkout">Test a checkout</a></strong><br />
        &nbsp;&nbsp;• <a href="#run-the-flow">Run the flow</a><br />
        &nbsp;&nbsp;• <a href="#more-failure-cases">More failure cases</a><br />
        &nbsp;&nbsp;• <a href="#inspect-state-after-a-retry">Inspect state after a retry</a><br />
        &nbsp;&nbsp;• <a href="#choose-which-requests-share-a-retry-counter">Shared retry counters</a><br />
        &nbsp;&nbsp;• <a href="#reproduce-a-slow-response">Reproduce a slow response</a><br />
        &nbsp;&nbsp;• <a href="#test-a-broken-payload">Test a broken payload</a><br />
        &nbsp;&nbsp;• <a href="#interrupt-an-event-stream">Interrupt an event stream</a><br /><br />
        <strong><a href="#gemini-setup">Gemini setup</a></strong><br /><br />
        <strong><a href="#verify-live-api-drift">Verify live API drift</a></strong><br />
        &nbsp;&nbsp;• <a href="#read-a-verification-report">Read a verification report</a><br />
        &nbsp;&nbsp;• <a href="#separate-replay-and-live-checks-in-ci">Separate replay &amp; live CI checks</a><br />
        &nbsp;&nbsp;• <a href="#decide-what-to-refresh">Decide what to refresh</a><br /><br />
        <strong><a href="#read-the-traffic-dashboard">Read the traffic dashboard</a></strong><br />
        <strong><a href="#command-reference">Command reference</a></strong><br />
        <strong><a href="#development">Development</a></strong><br />
        <strong><a href="#troubleshooting">Troubleshooting</a></strong>
      </td>
    </tr>
  </tbody>
</table>

---

## Why MockForge

A checkout request fails twice. The third attempt succeeds. Then the payment service delivers the same signed event twice.

**Does the customer get one order or two?**

A successful checkout in a sandbox tells you little about that sequence. You need to control the order of events, keep the same order ID across retries, and observe what your application actually does with the second callback.

MockForge lets you reproduce that sequence locally. Your application still makes HTTPS requests through its usual client. The proxy can play back a real exchange, simulate an order changing state, or interrupt the response at a point you choose.

### Where the time goes

| Everyday task | What gets in the way | What you can repeat locally |
| :--- | :--- | :--- |
| Polish a streaming chat interface | Each refresh starts another model request | The same chunks and pauses, including an interrupted answer |
| Debug checkout retries | A sandbox rarely rate-limits on cue | Two HTTP 429 responses followed by a successful capture |
| Reproduce a customer-facing bug | The original response has changed | A reviewed recording of the relevant exchange |
| Test a webhook handler | Delivery timing depends on another system | Signed callbacks with controlled delays and duplicates |
| Run a regression suite | External availability changes from run to run | A fixed collection of request and response pairs |
| Upgrade an SDK | The client starts sending different fields | A replay miss that exposes differences in the request |

### One recording, several experiments

A **cassette** is a local file containing one HTTP exchange. It keeps the request metadata, the response, and any recorded stream chunks together. You can inspect it in an editor and reuse it across development sessions.

```mermaid
flowchart LR
    API["Live API"] -->|Record| C[("Reviewed cassette")]
    C --> UI["Replay the original response"]
    C --> Retry["Fail the first two requests"]
    C --> Slow["Add a delay"]
    C --> Stream["Interrupt a recorded stream"]
    UI --> Checks["Observe the application"]
    Retry --> Checks
    Slow --> Checks
    Stream --> Checks
    style C fill:#fff0e5,stroke:#f45111,color:#26190f
```

For a frontend developer, this means the same loading state can be inspected after every change.
For a backend developer, it means a retry policy can be exercised against a predictable failure.
For a team, the recording gives everyone a concrete example of the exchange behind a bug.

## From capture to verification

Follow a single order lookup through the project. The application requests `GET /v1/orders/order_42` using its existing SDK.

### First run · capture a baseline

The wrapped client opens a connection through MockForge. If the hostname is on the allowlist, the proxy can inspect the request. In record mode it forwards the call, returns the provider response, and saves a scrubbed copy.

```mermaid
sequenceDiagram
    participant A as Order screen
    participant P as MockForge
    participant U as Orders API
    participant S as Local store
    A->>P: GET /v1/orders/order_42
    P->>U: Forward request
    U-->>P: 200 with order details
    P-->>A: Deliver response
    P->>P: Scrub captured data
    P->>S: Write cassette and index fingerprint
```

The application can use the live response immediately. The stored copy may contain placeholders for sensitive values, so check anything your application expects to read back.

### Second run · take the provider out of the loop

Switch to replay. If the request matches the stored fingerprint, MockForge returns the saved status, headers, and body. A matching local replay makes no request to the orders API.

```mermaid
sequenceDiagram
    participant A as Order screen
    participant P as MockForge
    participant S as Local store
    A->>P: Repeat lookup with a fresh request ID
    P->>P: Ignore configured volatile fields
    P->>S: Look up fingerprint
    S-->>P: Recorded exchange
    P-->>A: 200 with saved order details
    A->>P: Request a different currency
    P-->>A: 502 if unmatched and synthesis is off
```

A miss can be useful. If an SDK upgrade changes the currency or drops an important parameter, the test should draw attention to that change.

### Third run · test recovery

Keep the baseline and change one condition at a time. Start with the clean replay, then introduce a delay or a failed attempt. Compare what the user sees and what the backend writes.

| Experiment | Expected evidence |
| :--- | :--- |
| Replay the original order | The same amount and currency appear. |
| Add a two-second delay | The loading indicator clears when the request finishes. |
| Fail the first two attempts | The client respects its retry budget. |
| Deliver a second payment event | The database contains one fulfillment for the order. |
| Return an incomplete response | The UI offers a recovery path and preserves user input. |

### Later · check what changed upstream

A saved response can remain perfectly reproducible after the real API has changed. Run a separate live verification job to find those differences. Review the report before refreshing a baseline.

```mermaid
flowchart LR
    A["Capture"] --> B["Review"]
    B --> C["Replay in tests"]
    C --> D["Verify a live sample"]
    D --> E{"Breaking change?"}
    E -->|Yes| F["Update client and tests"]
    F --> A
    E -->|No| C
```

### What stays local

| Operation | Network behavior |
| :--- | :--- |
| Replay a cassette hit | Reads from local storage. |
| Simulate an order | Uses the current process's resource registry. |
| Deliver a webhook | Sends a request to the configured receiver. Use a loopback target for local tests. |
| Record or handle a normal `auto` miss | Contacts the upstream API. |
| Reach a host outside the allowlist | Opens a passthrough tunnel to the destination. |
| Generate a response or compile a scenario | Sends context to Gemini and requires a network connection. |
| Verify a sample | Sends eligible requests to the live API. |

Recording can incur normal provider charges. You can repeat a local hit without paying for another upstream call. Keep Gemini disabled during offline tests.

## Checkout under failure

The order lookup illustrates recorded replay. A checkout adds a second requirement. Each action must see the result of the previous action.

MockForge can model the order in memory and generate an ID when the application creates it. A capture request uses that ID, and a successful transition schedules a webhook. The receiver runs its usual signature checks.

```mermaid
sequenceDiagram
    participant App as Checkout
    participant M as MockForge
    participant H as Webhook handler
    App->>M: POST /v1/orders
    M-->>App: 200 created with order ID
    loop First two capture attempts
        App->>M: POST capture
        M-->>App: 429 Retry-After
    end
    App->>M: POST capture
    M-->>App: 200 captured
    M->>H: Signed payment.captured
    M->>H: Duplicate delivery
    Note over H: Fulfill the order once
```

The example later in this guide uses a single `capture` transition. The first two requests fail before the state changes. Only the third attempt can trigger the payment event.

```mermaid
stateDiagram-v2
    [*] --> Created : Create order
    Created --> Created : First rate limit
    Created --> Created : Second rate limit
    Created --> Captured : Capture succeeds
    Captured --> Captured : Read current state
    Captured --> Captured : Duplicate event delivered
```

The two deliveries represent the same business event. Your application decides how to prevent duplicate fulfillment. Inspect both the callback log and the final database state.

[Run the checkout example](#test-a-checkout) after the [quickstart](#quickstart).

## Architecture

MockForge runs as a Go executable. The website is a separate frontend. You can use the entire proxy workflow without running a web server or provisioning a database.

```mermaid
flowchart TB
    CLI["MockForge CLI"] --> App["Wrapped process"]
    App -->|HTTPS CONNECT| Gate{"Host on allowlist?"}
    Gate -->|No| Tunnel["Encrypted TCP tunnel"]
    Tunnel --> Live["Upstream API"]
    Gate -->|Yes| TLS["Local TLS termination"]
    CA["Local CA and leaf cache"] --> TLS
    TLS --> Handler["HTTP/1.1 and HTTP/2 handler"]
    Handler --> Match["Request fingerprint"]
    Match --> Engine["Mode, state and fault rules"]
    Engine -->|Record| Live
    Live -->|Capture| Clean["Redaction"]
    Clean --> Store[("Cassette files and SQLite index")]
    Store -->|Replay| Engine
    Engine -->|Transition| Hooks["Webhook scheduler"]
    Hooks --> Receiver["Local handler"]
    Engine -.->|Optional miss| AI["Schema-checked synthesis"]
    AI --> Store
    style Engine fill:#fff0e5,stroke:#f45111,color:#26190f
```

### Choose a mode

These defaults apply to intercepted requests without synthesis, state, or fault rules. `auto` is the default when the configuration omits `mode`.

| Mode | Matching cassette | No matching cassette | Best fit |
| :--- | :--- | :--- | :--- |
| `record` | Call upstream and refresh | Call upstream and save | Capture a baseline |
| `replay` | Serve locally | Return a diagnostic 502 | Repeatable tests |
| `auto` | Serve locally | Call upstream and save | Explore a new flow |

**Offline scope matters.** A host outside the allowlist passes through to the network in every mode. An empty list intercepts nothing. For isolated tests, disable synthesis, avoid re-recording, and restrict outbound traffic in the test environment if required.

### How trust works

```mermaid
sequenceDiagram
    participant CLI as mockforge wrap
    participant App as Child process
    participant P as Local proxy
    participant CA as Local CA
    CLI->>P: Start loopback listener
    CLI->>App: Launch with proxy and trust variables
    App->>P: CONNECT allowlisted host
    P-->>App: Tunnel established
    App->>P: TLS handshake
    P->>CA: Get or mint host certificate
    CA-->>P: Signed leaf
    P-->>App: Negotiate HTTP/1.1 or HTTP/2
    App->>P: HTTPS request
    P-->>App: Live or replayed response
```

- `wrap` sets `HTTP_PROXY`, `HTTPS_PROXY`, and lowercase equivalents for the child process. It adds loopback hosts to `NO_PROXY`.
- Node receives `NODE_EXTRA_CA_CERTS` and, unless already set, `NODE_USE_ENV_PROXY=1`. Runtime support for environment proxies varies.
- `SSL_CERT_FILE` and `REQUESTS_CA_BUNDLE` point to the merged bundle so compatible clients can also validate public certificates.
- The local root stays out of the system trust store. Keep `ca.key` private. Only intercept traffic you are authorized to inspect.

Use exact hostnames or quoted wildcards such as `"*.example.com"`. A wildcard covers subdomains. Add `example.com` separately to include the apex.

## What makes a replay match?

Two requests can differ in a timestamp and still mean the same thing. Two requests that differ in currency probably should produce different responses. Matching rules let you express that distinction.

```mermaid
flowchart LR
    A["Method and host"] --> B["Resolve route"]
    B --> C["Filter headers and query"]
    C --> D["Normalize JSON"]
    D --> E["SHA-256 fingerprint"]
    E --> F[("Lookup")]
```

For example, these requests share a fingerprint under the default query rules if the remaining headers and body match.

```http
GET /v1/orders?currency=INR&ts=101
GET /v1/orders?ts=202&currency=INR
```

Changing `currency=INR` to `currency=USD` creates a different request. The matcher also sorts JSON object keys and ignores configured fields recursively.

| Setting | Purpose | Example |
| :--- | :--- | :--- |
| `matching.ignore_headers` | Exclude volatile headers | `X-Request-Id` |
| `matching.ignore_query_params` | Exclude transient parameters | `ts`, `nonce` |
| `matching.ignore_json_fields` | Exclude dynamic body fields | `created_at` |
| `matching.route_templates` | Group paths and extract parameters | `/v1/orders/:id` |

Keep business fields in the fingerprint. If two users receive different results for identical requests, isolate their recordings in separate `storage.dir` directories. Authorization and cookies are ignored by default.

### Inside a cassette

```mermaid
erDiagram
    CASSETTE ||--|| REQUEST : contains
    CASSETTE ||--|| RESPONSE : returns
    RESPONSE ||--o{ CHUNK : streams
    CASSETTE {
        string fingerprint
        string host
        string route_template
        string source
        bool scrubbed
    }
    REQUEST {
        string method
        string path
        string query
        string body
    }
    RESPONSE {
        int status
        bool streaming
        string body
    }
    CHUNK {
        int delta_ms
        string data
    }
```

| Default location | What lives there |
| :--- | :--- |
| `mockforge.yaml` | Project settings, routes, and rules |
| `.mockforge/cassettes/` | Reviewable YAML exchanges, or JSON with `storage.format: json` |
| `.mockforge/index.db` | SQLite lookup index rebuilt from cassette files when absent |
| `.mockforge/schemas/` | Inferred response schemas used by synthesis |

The default non-streaming capture limit is **10 MiB**. Adjust `storage.max_capture_bytes` for larger payloads.

Matching and redaction serve different purposes. Ignoring a field changes lookup behavior. The scrubber masks recognized credentials and sensitive values before persistence. Review bodies, URLs, and personal data before sharing any recording.

See [cassette format](docs/cassette-format.md) for the file layout and [example configuration](mockforge.example.yaml) for more options.

### How requests reach a response

Record mode deliberately refreshes a fixture. Replay and auto first look for local data. A configured state resource can handle a request even when there is no cassette.

```mermaid
flowchart TD
    Req["Intercepted request"] --> Record{"Record or armed refresh?"}
    Record -->|Yes| Live["Forward and capture"]
    Record -->|No| Lookup["Look up fingerprint"]
    Lookup --> Fault{"Applicable status fault?"}
    Fault -->|Yes| Fail["Return injected error"]
    Fault -->|No| State{"Handled by a state resource?"}
    State -->|Yes| Sim["Return resource and schedule matching event"]
    State -->|No| Found{"Cassette found?"}
    Found -->|Yes| Replay["Serve body or timed chunks"]
    Found -->|No| AI{"Eligible for Gemini?"}
    AI -->|Yes| Generate["Generate and validate"]
    AI -->|No| Auto{"Auto mode?"}
    Auto -->|Yes| Live
    Auto -->|No| Miss["Report replay miss"]
```

A one-shot refresh is an explicit request to contact the provider. Use it on a selected traffic entry when you intend to replace one response. Avoid arming it for a request that could create a charge or trigger a message.

### From a matching rule to a useful fixture

Consider an orders endpoint that accepts currency, customer ID, and a client timestamp. The timestamp changes every time a test starts. The other fields affect what the customer sees.

```json
{
  "currency": "INR",
  "customer_id": "customer_42",
  "timestamp": "2026-01-10T10:00:00Z",
  "items": [
    { "sku": "book", "quantity": 2 }
  ]
}
```

Use the following checks when choosing which fields to ignore.

| Change | Expected result under the default body rules |
| :--- | :--- |
| Move `currency` after `items` | Same fingerprint for equivalent JSON objects |
| Change only `timestamp` | Same fingerprint |
| Change `quantity` from 2 to 3 | Different fingerprint |
| Replace `customer_42` with `customer_87` | Different fingerprint |
| Change the HTTP method | Different fingerprint |

Route templates require the same care. A path parameter can be useful for grouping requests, but different IDs can refer to customers with different permissions. Use separate fixture directories if grouping them would hide a difference that matters.

### How data moves through storage

```mermaid
flowchart TD
    R["Captured request and response"] --> S["Redact recognized secrets"]
    S --> F["Write YAML or JSON cassette"]
    F --> I[("SQLite index")]
    F --> H["Infer schema for suitable responses"]
    Q["Incoming fingerprint"] --> I
    I -->|File location| Read["Read cassette"]
    Read --> Body["Decode response body"]
    Read --> Chunks["Read timed chunks"]
```

The index accelerates lookup. The cassette holds the exchange. When moving a fixture set between machines, preserve the cassette directory structure and the matching configuration used to create it.

| Data | Lifetime | What to do with it |
| :--- | :--- | :--- |
| CA private key | Local installation | Keep it private to the machine or test environment. |
| Host leaf certificates | Process cache | Let the proxy mint them as needed. |
| Scrubbed exchanges | Across runs | Review before copying or sharing. |
| Retry counters | Proxy session | Reset before repeating an experiment. |
| Simulated order state | Proxy session | Create fresh orders for a new run. |
| Inferred schemas | Project storage | Inspect when a generated response has the wrong shape. |

### Review a recording before reuse

1. Confirm the hostname and method belong to the intended test.
2. Inspect the URL path and query for customer identifiers or embedded credentials.
3. Check request and response headers for application-specific authentication fields.
4. Review text, nested JSON, and stream chunks for personal data.
5. Confirm that any replacement values still let the client exercise the behavior under test.
6. Replay with the original provider unavailable and confirm the expected traffic entry.

Secret detection cannot identify every private field. A name, street address, or internal account label can look like ordinary application data.

### Inside the Go application

```mermaid
flowchart TB
    C["cmd/mockforge"] --> A["app"]
    A --> CF["config"]
    A --> CA["ca"]
    A --> P["proxy"]
    A --> T["tui"]
    P --> M["matcher"]
    P --> R["redact"]
    P --> S["store"]
    P --> F["chaos"]
    P --> ST["state"]
    P --> W["webhook"]
    P --> AI["synth"]
    AI --> S
    C --> V["verify"]
    V --> S
    C --> D["doctor"]
```

| Where to look | Responsibility |
| :--- | :--- |
| [cmd/mockforge](cmd/mockforge/) | Parse flags, launch commands, and return exit codes. |
| [app](app/) | Wire the proxy, storage, terminal, and child process together. |
| [config](config/) | Load YAML, expand environment variables, apply defaults, and validate settings. |
| [ca](ca/) | Manage root certificates, trust bundles, leaf caching, and child environment variables. |
| [proxy](proxy/) | Handle CONNECT, TLS, HTTP routing, recording, replay, and traffic events. |
| [matcher](matcher/) | Resolve templates, compute fingerprints, and explain near matches. |
| [redact](redact/) | Replace recognized sensitive data before persistence. |
| [store](store/) | Read and write cassettes, maintain the index, and store response schemas. |
| [state](state/) | Track entities, list pages, and enforce transitions. |
| [chaos](chaos/) | Match fault rules, track attempts, and reload configuration. |
| [webhook](webhook/) | Schedule callbacks, sign payloads, and report delivery outcomes. |
| [synth](synth/) | Infer schemas, validate Gemini output, and compile scenarios. |
| [verify](verify/) | Select samples, restore credentials, and report live differences. |
| [doctor](doctor/) | Diagnose the local environment. |
| [tui](tui/) | Display events and control replay experiments. |
| [test/e2e](test/e2e/) | Exercise integrations, failure cases, and performance. |
| [web](web/) | Present the product through the standalone landing page. |

### Streaming playback

MockForge records chunks with inter-chunk delays. Replay preserves those pauses by default. Use `--fast-stream` to skip the waits when testing the assembled result.

```mermaid
sequenceDiagram
    participant C as Cassette
    participant P as Replay engine
    participant UI as Streaming UI
    C->>P: Chunk 1
    P-->>UI: Flush data
    C->>P: Chunk 2 and delta_ms
    Note over P: Wait unless fast-stream is enabled
    P-->>UI: Flush data
    alt Drop rule triggered
        P--xUI: Abort stream
    else Normal playback
        P-->>UI: Remaining chunks
    end
```

## How Gemini fills a gap

A recording answers a question you have already asked. Sometimes the UI needs an example of a response that you have never seen, such as an empty page for a new filter.

MockForge can use an inferred schema to ask Gemini for a candidate response. It validates the result and stores a successful example so the next matching request can run locally. The generated data still needs review. A structurally valid answer can represent the wrong business outcome.

Gemini can also turn a description of a failure into YAML rules. Once reviewed, the rules execute in the local proxy. See [Gemini setup](#gemini-setup) for the credential and example command.

## How recordings stay useful

A passing replay confirms your app still handles a saved response. Use `verify` separately to see whether the provider still returns the same shape.

```mermaid
flowchart LR
    A["Sample cassettes"] --> B{"Safe route?"}
    B -->|No| C["Skip"]
    B -->|Yes| D["Probe live API"]
    D --> E["Compare status and JSON fields"]
    E --> F["Text or JSON report"]
```

## Tech stack

| Layer | Technologies |
| :--- | :--- |
| Proxy | ![Go](https://img.shields.io/badge/Go-007D9C?style=flat-square&logo=go&logoColor=white) ![net/http](https://img.shields.io/badge/net%2Fhttp-292929?style=flat-square&logo=go&logoColor=white) ![HTTP/2](https://img.shields.io/badge/HTTP%2F2-292929?style=flat-square&logo=go&logoColor=white) ![TLS](https://img.shields.io/badge/TLS-292929?style=flat-square&logo=go&logoColor=white) ![LRU](https://img.shields.io/badge/LRU-292929?style=flat-square&logo=go&logoColor=white) ![singleflight](https://img.shields.io/badge/singleflight-292929?style=flat-square&logo=go&logoColor=white) |
| Terminal | ![Cobra](https://img.shields.io/badge/Cobra-007D9C?style=flat-square&logo=go&logoColor=white) ![Bubble Tea](https://img.shields.io/badge/Bubble_Tea-9B428D?style=flat-square&logo=go&logoColor=white) ![Lip Gloss](https://img.shields.io/badge/Lip_Gloss-9B428D?style=flat-square&logo=go&logoColor=white) ![go-isatty](https://img.shields.io/badge/go--isatty-292929?style=flat-square&logo=go&logoColor=white) |
| Storage | ![SQLite](https://img.shields.io/badge/SQLite-003B57?style=flat-square&logo=sqlite&logoColor=white) ![YAML v3](https://img.shields.io/badge/YAML_v3-A82432?style=flat-square&logo=yaml&logoColor=white) ![JSON Schema](https://img.shields.io/badge/JSON_Schema-292929?style=flat-square&logo=json&logoColor=white) |
| Web | ![Next.js](https://img.shields.io/badge/Next.js-292929?style=flat-square&logo=nextdotjs&logoColor=white) ![React](https://img.shields.io/badge/React-185B70?style=flat-square&logo=react&logoColor=white) ![TypeScript](https://img.shields.io/badge/TypeScript-3178C6?style=flat-square&logo=typescript&logoColor=white) ![Tailwind CSS](https://img.shields.io/badge/Tailwind_CSS-08677C?style=flat-square&logo=tailwindcss&logoColor=white) ![Lucide](https://img.shields.io/badge/Lucide-AB3434?style=flat-square&logo=lucide&logoColor=white) |
| 3D and motion | ![Three.js](https://img.shields.io/badge/Three.js-292929?style=flat-square&logo=threedotjs&logoColor=white) ![React Three Fiber](https://img.shields.io/badge/React_Three_Fiber-185B70?style=flat-square&logo=react&logoColor=white) ![Drei](https://img.shields.io/badge/Drei-185B70?style=flat-square&logo=react&logoColor=white) ![Motion](https://img.shields.io/badge/Motion-292929?style=flat-square&logo=framer&logoColor=white) ![Lenis](https://img.shields.io/badge/Lenis-292929?style=flat-square&logo=javascript&logoColor=white) |
| AI | ![Google Gemini](https://img.shields.io/badge/Google_Gemini-6752B9?style=flat-square&logo=googlegemini&logoColor=white) |
| Tooling | ![Node.js](https://img.shields.io/badge/Node.js-327429?style=flat-square&logo=nodedotjs&logoColor=white) ![npm](https://img.shields.io/badge/npm-AC2121?style=flat-square&logo=npm&logoColor=white) ![Shiki](https://img.shields.io/badge/Shiki-292929?style=flat-square&logo=typescript&logoColor=white) ![ESLint](https://img.shields.io/badge/ESLint-4B32C3?style=flat-square&logo=eslint&logoColor=white) ![GoReleaser](https://img.shields.io/badge/GoReleaser-007D9C?style=flat-square&logo=go&logoColor=white) ![GitHub Actions](https://img.shields.io/badge/GitHub_Actions-225DC7?style=flat-square&logo=githubactions&logoColor=white) |

See [Go dependencies](go.mod) and [website dependencies](web/package.json) for the complete manifests. The site includes optional animation and highlighting packages.

## Quickstart

This example needs Go **1.27.4** as specified in [go.mod](go.mod), curl, and one live HTTPS request. No provider account or AI key is required.

### 1. Install the CLI from source

From the repository root, install the local checkout into your Go binary directory. Make sure that directory is on your `PATH`.

```sh
go install ./cmd/mockforge
mockforge version
```

### 2. Create a test project

```sh
mkdir mockforge-demo
cd mockforge-demo
mockforge init
```

`init` creates a local certificate authority (CA), a merged trust bundle, and a starter `mockforge.yaml`. It preserves an existing project config.

In this new demo directory, replace the starter YAML with the following minimal configuration.

```yaml
version: 1
mode: replay
proxy:
  listen: 127.0.0.1:8899
  allowlist: [example.com]
```

### 3. Record a response

```sh
mockforge doctor
mockforge wrap --no-tui --mode record -- curl -fsS https://example.com/
```

Look for `disposition=RECORDED` and a file under `.mockforge/cassettes/`. The mode override applies only to this run.

### 4. Replay it

```sh
mockforge wrap --no-tui --mode replay -- curl -fsS https://example.com/
```

You should see the Example Domain page and `disposition=REPLAYED`. The proxy can now answer that request with the upstream unavailable.

Change the path to see what an unrecorded request looks like.

```sh
mockforge wrap --no-tui --mode replay -- curl -i https://example.com/missing
```

Expect **HTTP 502** with a replay diagnostic. If you see a live response, check the allowlist and whether `NO_PROXY` excludes the host.

### 5. Wrap your own app

In your app directory, run `mockforge init`, edit `proxy.allowlist`, and pick the command you already use. These examples assume your client honors environment proxy settings.

```sh
mockforge wrap --mode record -- npm run dev
mockforge wrap --mode replay -- python -m pytest
mockforge wrap --mode replay --fast-stream --no-tui -- npm test
```

The `--` separates MockForge flags from the child command. Each `wrap` starts its own proxy, so run one example at a time on the default port.

## Configure a project

Use the minimal configuration first. Add the sections below as you need them. Each fragment belongs at the top level of `mockforge.yaml`. If a section already exists, merge its fields into the existing section.

### Keep unrelated services outside the recording

```yaml
proxy:
  listen: 127.0.0.1:8899
  allowlist:
    - orders.example.com
    - "*.sandbox.example.com"
```

| Host | Result |
| :--- | :--- |
| `orders.example.com` | Exact match |
| `payments.sandbox.example.com` | Wildcard match |
| `eu.payments.sandbox.example.com` | Wildcard match |
| `sandbox.example.com` | Passthrough unless listed separately |
| `login.example.com` | Passthrough |

Use the smallest host list that covers your test. If a client uses certificate pinning, leave that destination outside interception unless the client provides a compatible test configuration.

### Separate fixture sets

```yaml
storage:
  dir: .mockforge/checkout-sandbox
  format: yaml
  max_capture_bytes: 10485760
```

For different accounts or experiments, keep a separate configuration file per fixture set. Use the same file for recording and replaying a given set.

```sh
mockforge wrap -c checkout-sandbox.yaml --mode record -- npm run test:checkout
mockforge wrap -c checkout-sandbox.yaml --mode replay -- npm run test:checkout
```

These examples assume your application defines a `test:checkout` script. Substitute the command your project uses.

### Tune the request match

```yaml
matching:
  ignore_headers:
    - Authorization
    - Proxy-Authorization
    - X-Request-Id
    - Date
    - User-Agent
    - Cookie
    - X-Trace-Id
  ignore_query_params: [ts, nonce, _t]
  ignore_json_fields:
    - timestamp
    - created_at
    - updated_at
    - nonce
    - request_id
    - idempotency_key
  route_templates:
    - /v1/orders
    - /v1/orders/:id
    - /v1/orders/:id/capture
```

Explicit lists replace the corresponding defaults. Keep any default entries you still need. If you change which fields participate in a fingerprint, capture the affected requests again.

An idempotency key is often unique per run. If your test specifically checks how different keys affect the result, remove `idempotency_key` from the ignore list and control its value in the test.

### Choose a client

| Client | What to check |
| :--- | :--- |
| curl | Confirm the build accepts the scoped CA bundle and respects `HTTPS_PROXY`. |
| Node.js | Check environment proxy support in the runtime and HTTP library. |
| Python Requests | Check `REQUESTS_CA_BUNDLE` and whether the session trusts environment settings. |
| Python HTTPX | Check `SSL_CERT_FILE` and environment proxy support. |
| Go | Verify how the client loads roots on its target operating system. |

On macOS, a Go client using the system certificate store may ignore `SSL_CERT_FILE`. A test-specific client can load the local root explicitly. Keep certificate verification enabled.

### Run the proxy separately

Use a standalone proxy when the application is launched by an IDE or a separate process manager.

```sh
mockforge replay --strict --no-tui
```

In a second terminal, point the client at the same listener and pass the CA bundle that `init` reported.

```sh
curl --proxy http://127.0.0.1:8899 \
  --cacert "/path/to/mockforge/ca-bundle.pem" \
  -i https://example.com/
```

Replace the bundle path with the local value. This assumes you recorded the quickstart request and started the standalone listener in that demo directory.

Use `mockforge record --allowlist example.com` for a standalone recording session. Stop the existing listener first if both commands use port 8899.

## Test a checkout

A simulated orders API rejects the first two capture attempts, accepts the third, then sends a duplicate signed webhook.

Save this as `checkout.yaml` alongside the demo config. Export `MOCKFORGE_RAZORPAY_WEBHOOK_SECRET` in your shell and configure the same test secret in your local receiver.

```yaml
version: 1
mode: replay
proxy:
  allowlist: [orders.example.com]
matching:
  route_templates:
    - /v1/orders
    - /v1/orders/:id
    - /v1/orders/:id/capture
state:
  resources:
    - name: orders
      collection_path: /v1/orders
      item_template: /v1/orders/:id
      id_prefix: order_
      initial_status: created
      strict: true
      transitions:
        capture:
          from: [created]
          to: captured
          event: payment.captured
chaos:
  hot_reload: true
  rules:
    - name: rate-limit-capture
      enabled: true
      match: POST /v1/orders/:id/capture
      fail_attempts: 2
      fail_status: 429
      fail_headers:
        Retry-After: "1"
webhooks:
  target_base_url: http://localhost:3000
  secrets:
    razorpay: ${MOCKFORGE_RAZORPAY_WEBHOOK_SECRET}
  rules:
    - event: payment.captured
      provider: razorpay
      path: /webhooks/razorpay
      duplicate: true
      duplicate_delay_ms: 500
```

### Run the flow

Start your webhook receiver on port 3000. Then open a wrapped shell so the order, retry counters, and callback scheduler share one proxy process.

```sh
mockforge wrap -c checkout.yaml --no-tui -- sh
```

Inside that shell, create an order and copy the returned `id` into the variable below.

```sh
api=https://orders.example.com/v1/orders
curl -sS -H 'Content-Type: application/json' -d '{"amount":2500,"currency":"INR"}' "$api"

id=order_REPLACE_ME
for attempt in 1 2 3; do
  curl -i -X POST "$api/$id/capture"
  sleep 1
done
curl -sS "$api/$id"
```

Expect **429 → 429 → 200** and a final status of `captured`. Check that the receiver verified both signatures and applied the business action once. Keep the shell open for the checks below. Run `exit` when you finish.

State lives in memory. Restarting the proxy resets resources. Recorded cassettes persist across runs. The webhook scheduler supports Razorpay, Stripe, Twilio, and generic signing.

### More failure cases

| Rule field | Test |
| :--- | :--- |
| `latency_ms`, `jitter_ms` | Does the UI stay responsive while a response is delayed? |
| `fail_attempts`, `fail_status`, `fail_headers` | Does the client respect retry limits and response headers? |
| `malformed_json` | Can the client recover when parsing fails? |
| `tcp_reset_mid_body` | Does a partial response leave behind incorrect state? |
| `sse_drop_at_chunk` | Can the user resume an interrupted stream? |

### Inspect state after a retry

Run these checks inside the same wrapped shell before exiting. The `api` and `id` variables come from the example above.

```sh
curl -i "$api/$id"
curl -i "$api?limit=2"
curl -i "$api?limit=2&starting_after=$id"
```

With only one order, a page after that ID may be empty. Create several orders to exercise pagination. Use the last ID from one page as the cursor for the next.

| Check | What it reveals |
| :--- | :--- |
| Fetch the order after the first 429 | The failed capture left the resource in `created`. |
| Fetch it after the successful retry | The original ID now resolves to `captured`. |
| Attempt capture again | The configured transition accepts only `created` orders. |
| Look up an unknown ID | Strict mode can surface a missing resource. |
| Restart the wrapped shell | In-memory entities are gone. |

### Choose which requests share a retry counter

A retry test can give misleading results if another order consumes the first failure. Pick a counter scope that matches the experiment.

| `counter_scope` | Counter groups | Useful for |
| :--- | :--- | :--- |
| `route` | Rule, method, and route template when available | A shared endpoint outage |
| `instance` | Rule, method, and concrete request path | A separate retry sequence per order path |
| `rule` | All requests matching the rule name | A failure budget shared across several routes |

If two order IDs use the same template, the default route counter can be shared. Set `counter_scope: instance` on the checkout rule to give each ID its own first two failures.

### Reproduce a slow response

Apply this fragment to a configuration with a recorded order lookup. Use a fixed delay for repeatable assertions. Add jitter when exploring timing-sensitive behavior.

```yaml
chaos:
  hot_reload: true
  rules:
    - name: slow-order-lookup
      enabled: true
      match: GET /v1/orders/:id
      latency_ms: 2000
      jitter_ms: 0
```

Check whether a second click sends another request while the first is pending. Navigate away before the response arrives and confirm that the old result cannot overwrite the new screen.

### Test a broken payload

```yaml
chaos:
  rules:
    - name: malformed-order
      enabled: true
      match: GET /v1/orders/:id
      malformed_json: true
```

Start with a cassette that contains valid JSON. Confirm that the client handles a parsing failure without showing a successful empty order. Disable the rule and replay again to test recovery.

The first enabled matching rule wins. Put a narrow rule before a broad match, or disable competing rules while isolating a failure.

### Interrupt an event stream

```yaml
chaos:
  rules:
    - name: interrupt-stream
      enabled: true
      match: POST /v1/chat
      sse_drop_at_chunk: 5
```

Use a recorded streaming response with enough chunks to reach the drop point. A captured chunk is a unit of network data. It can contain part of one event or several events.

| Observe | A useful assertion |
| :--- | :--- |
| Before the drop | Partial content is visible. |
| At the drop | The client leaves the loading state. |
| During recovery | Any automatic retries are bounded. |
| After reconnecting | The UI handles repeated content correctly. |

## Gemini setup

Synthesis is off by default. Enable it when you need a plausible response for an unrecorded request. The model receives context from your project, so use approved test data and account for provider costs.

```yaml
synthesis:
  enabled: true
  provider: gemini
  max_repair_retries: 2
```

Set `GEMINI_API_KEY` in the environment that launches MockForge. Keep its value out of the project YAML. The same key powers scenario compilation.

```sh
mockforge doctor --check-llm
```

This diagnostic makes a live Gemini request. Ordinary recording and local replay work without a Gemini key.

```mermaid
flowchart TD
    Miss["Eligible replay miss"] --> Schema["Select response schema"]
    Schema --> Prompt["Prepare scrubbed context"]
    Prompt --> Model["Request candidate JSON"]
    Model --> Valid{"Matches schema?"}
    Valid -->|Yes| Save["Save synthesized cassette"]
    Save --> Next["Replay subsequent matches locally"]
    Valid -->|No| Budget{"Retries left?"}
    Budget -->|Yes| Model
    Budget -->|No| Error["Return 502"]
    style Save fill:#fff0e5,stroke:#f45111,color:#26190f
```

- `replay --strict` disables synthesis on misses. For `wrap --mode replay`, keep `synthesis.enabled` false for local-only responses on intercepted routes.
- In `auto`, set `synthesis.offline_fallback: true` to prefer synthesis on a miss. The model call still needs connectivity.
- A synthesized fixture is a test assumption. Confirm it against a real response before treating it as a provider contract.

You can also generate fault rules from a description. The `scenario` command calls Gemini independently of automatic miss synthesis.

```sh
mockforge scenario --provider gemini --out retries.yaml "Return 429 twice on POST /v1/orders"
```

Review the generated YAML before merging it. The `--apply` option updates your project configuration directly.

## Verify live API drift

A passing replay confirms your app still handles a saved response. Use `verify` separately to see whether the provider still returns the same shape.

```sh
mockforge verify --host api.example.com --strict --json
```

Replace the host with one you recorded. Verification sends **live requests**. Supply fresh credentials through the environment or `verify.credentials` when recordings contain redacted values.

By default, verification samples one cassette per route, flags removed fields and type changes, and tolerates added fields. GET and HEAD are eligible by default. Review `verify.safe_routes` carefully before including writes. `--allow-mutating` can trigger real side effects.

### Read a verification report

The verifier groups non-streaming cassettes by host, method, and route template. It excludes streaming responses from the sample. Keep stream behavior covered by replay tests.

```yaml
verify:
  sample_per_route: 2
  fail_on_removed_field: true
  fail_on_type_change: true
  fail_on_added_field: false
```

With this policy, a newly added optional field can appear in a report without failing the check. A removed field can break a client that expects it to be present.

| Recorded response | Live response | Review |
| :--- | :--- | :--- |
| `{"amount":2500}` | `{"amount":3100}` | The numeric value changed while the type stayed the same. |
| `{"amount":2500}` | `{"amount":"2500"}` | The amount changed from a number to a string. |
| `{"id":"order_1"}` | `{}` | The response lost the ID field. |
| `{"id":"order_1"}` | `{"id":"order_2","region":"IN"}` | The provider added a region field. |

### Separate replay and live checks in CI

```mermaid
flowchart TB
    Build["Build application"] --> Local["Run replay tests"]
    Local --> Match{"Expected responses?"}
    Match -->|Yes| Pass["Regression suite passes"]
    Match -->|No| Inspect["Inspect miss or assertion"]
    Scheduled["Separate live job"] --> Verify["Verify reviewed routes"]
    Verify --> Report["Inspect drift report"]
    Report --> Decision{"Client change needed?"}
    Decision -->|Yes| Update["Update tests and fixtures"]
    Decision -->|No| Keep["Keep baseline"]
```

For the replay job, prepare a clean test directory with the reviewed cassettes and matching configuration. Initialize trust in the job environment. Keep synthesis disabled and make sure the application fails when it receives an unexpected response.

```sh
mockforge init
mockforge doctor --json
mockforge wrap --mode replay --no-tui --fast-stream -- npm test
```

Use the application's test command in place of `npm test`. The wrapped command's exit status matters. A client that ignores HTTP errors can still exit successfully after a replay miss.

For live checks, use a dedicated test account and a reviewed host filter. In strict mode, breaking changes and verification errors produce a nonzero exit status. A skipped route has no live comparison.

### Decide what to refresh

1. Inspect the failing request and identify which input changed.
2. Confirm that the recorded interaction still represents the intended behavior.
3. Check for missing credentials or a provider outage before classifying a difference as drift.
4. If the contract changed, update the client and its assertions.
5. Record a fresh exchange against a controlled test account.
6. Review the new cassette and rerun the local suite.

## Read the traffic dashboard

The terminal dashboard ties each request to a decision. The same HTTP status can have different causes. A 429 captured from a provider and a 429 from a retry rule need different fixes.

| Traffic entry | What happened |
| :--- | :--- |
| `PASSTHROUGH` | A connection went through the proxy without local TLS interception. |
| `FORWARDED` | The proxy sent the request upstream. |
| `RECORDED` | MockForge captured the exchange for reuse. |
| `REPLAYED` | The proxy served a local response, which can include a simulated resource. |
| `CHAOS` | A configured fault affected the request. |
| `AI-SYNTH` | A generated response handled a missing exchange. |
| `WEBHOOK_SENT` | The callback scheduler reported a delivery. |
| `WEBHOOK_DUPLICATE` | The scheduler sent an additional copy. |
| `WEBHOOK_FAILED` | The receiver or delivery path needs attention. |
| `ERROR` | Inspect the error summary, route, and fingerprint. |

Use `--no-tui` for noninteractive runs. Keep logs private when request paths or error summaries could identify a customer.

## Command reference

| Command | Purpose | Useful options |
| :--- | :--- | :--- |
| `mockforge init` | Create CA files and starter config | `--config-dir`, `--force` to replace CA files |
| `mockforge doctor` | Check trust, ports, storage, and readiness | `--json`, `--check-llm` |
| `mockforge wrap -- <command>` | Start a proxy and launch a child | `--mode`, `--no-tui`, `--fast-stream` |
| `mockforge record` | Run a standalone recording proxy | `--allowlist`, `--port` |
| `mockforge replay` | Run a standalone replay proxy | `--strict`, `--fast-stream` |
| `mockforge scenario "<description>"` | Generate YAML rules | `--provider`, `--out`, `--apply` |
| `mockforge verify` | Compare recordings with live APIs | `--host`, `--strict`, `--json` |
| `mockforge version` | Print build metadata | |

Use `-c` to select a config file and `-v` for debug logs. With standalone proxies, configure your client's proxy and CA trust explicitly.

**Terminal controls** — Switch between traffic, chaos, and logs with `1`, `2`, or `3`. Navigate with `j` and `k`, filter with `/`, toggle rules with `Space`, clear retry counters and in-memory resources with `c`, and quit with `q`. Pressing `r` arms a live re-record for the next matching request.

## Development

Run these checks from the repository root.

```sh
go vet ./...
go test -race ./...
go test ./test/e2e -run '^$' -bench '^BenchmarkReplayLatency$' -benchmem
```

**Measured replay latency** was **53.2 µs/op** across 22,004 iterations on an Apple M5 running macOS arm64. The [benchmark](test/e2e/perf_cross_runtime_test.go) records a small JSON response, shuts down the upstream, warms the connection, and times repeated requests. Larger payloads, new connections, and intentional delays change the result.

To run the landing page locally, use [web/](web/).

```sh
cd web
npm ci
npm run dev
```

[CI](.github/workflows/ci.yml) checks macOS and Windows builds. [GoReleaser](.goreleaser.yaml) packages amd64 and arm64 binaries.

## Troubleshooting

| Symptom | First check |
| :--- | :--- |
| No captured requests | Check `proxy.allowlist`, `NO_PROXY`, and whether the client honors proxy variables. |
| TLS verification fails | Run `mockforge doctor`. Some clients use their own trust store or pin certificates. |
| Unexpected 502 | Compare the route, query, headers, and body in the miss diagnostic. |
| Missing callback | Check the receiver URL, shared secret, and transition event name. |

[Architecture guide](docs/architecture.md) · [Cassette reference](docs/cassette-format.md) · [Troubleshooting guide](docs/troubleshooting.md) · [MIT License](LICENSE)

