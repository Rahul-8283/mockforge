# Phase 3: Stateful Resource Tracking, Signed Async Webhooks & Programmable Chaos

| Metadata | Value |
| :--- | :--- |
| **Phase** | Phase 3 — Stateful Simulation, Cryptographic Webhooks & Fault Injection |
| **Companion Docs** | [README.md](../README.md) • [PRD.md](../docs/PRD.md) • [TRD.md](../docs/TRD.md) • [phase0.md](phase0.md) • [phase1.md](phase1.md) • [phase2.md](phase2.md) |
| **Packages in Scope** | `state/`, `webhook/`, `chaos/`, `proxy/` (fault/state integration), `config/` (hot reload), `app/`, `doctor/` |
| **Capabilities Delivered** | Stateful ID/cursor tracking, HMAC-signed async local webhooks, network/API/SSE/webhook chaos & hot reload |
| **Prerequisite** | Phase 2 (`matcher/`, `redact/`, `store/`, offline `< 2 ms` replay & SSE capture) passing all gates |

---

## 1. Phase 3 Objective, Architectural Role & Scope

Real-world APIs are neither stateless nor reliably well-behaved. A payment integration creates an order ID in one request, fetches or captures that exact ID in the next, waits for an HMAC-signed asynchronous webhook callback on `localhost`, and must survive rate limits, network resets, mid-stream SSE drops, duplicate callbacks, and out-of-order events.

Phase 3 layers **stateful consistency, asynchronous signed webhooks, and programmable chaos engineering** directly onto Phase 2's offline replay engine—enabling developers to test production-grade recovery paths locally in milliseconds without hitting external sandboxes.

### Scope Boundary Matrix

| Included in Phase 3 | Deferred to Later Phases |
| :--- | :--- |
| In-memory stateful resource tracker (`POST` → `GET` ID consistency, transitions, pagination) (`state/`) | Automatic host JSON Schema inference (`synth/` — Phase 4) |
| Asynchronous webhook scheduler & worker pool (`webhook/`) | AI cache-miss endpoint synthesis (`synth/` — Phase 4) |
| Provider-accurate HMAC signing (Razorpay, Stripe, Twilio, generic) | Natural-language scenario compiler (`mockforge scenario` — Phase 4) |
| Network & protocol faults (latency/jitter, TCP resets, HTTP/2 `RST_STREAM`, SSE chunk-`N` drops) (`chaos/`) | Live vs. cassette schema drift verification (`verify/` — Phase 5) |
| API-level faults (`429` + `Retry-After`, stateful retry counters, malformed JSON) | Interactive Bubble Tea TUI dashboard (`tui/` — Phase 5) |
| Webhook chaos (delays, duplicates, out-of-order delivery) | Cross-platform release packaging (GoReleaser — Phase 5) |
| Lock-free `mockforge.yaml` hot-reloading for chaos rules (`atomic.Pointer`) | |

---

## 2. End-to-End Phase 3 System Flow

### 2.1 Phase 3 Component Architecture

```mermaid
flowchart TB
    Proxy["proxy/: Matched Request (After Phase 2 Matcher)"] --> Chaos["chaos/: Atomic Rule Snapshot & Retry Counters"]

    Chaos -->|"Retry Fail / 429 / Latency / Drop"| FaultResp["Deliver Injected Fault (CHAOS)"]
    Chaos -->|"Proceed to Replay"| Store["store/: Load Cassette Template"]

    Store --> State["state/: Hydrate Resource ID, Status & Pagination Cursor"]
    State -->|"Trigger Lifecycle Event?"| WH["webhook/: Async Queue & Webhook Chaos Modifiers"]
    State --> StreamCheck{"Chaos Stream / Body Fault?"}

    StreamCheck -->|"Malformed JSON or SSE Drop at Chunk N"| FaultResp
    StreamCheck -->|"Clean Replay"| AppResp["Deliver Hydrated Response to Dev App (REPLAY)"]

    WH --> Signer["Compute HMAC-SHA256 / Provider Signature"]
    Signer -->|"Direct Local HTTP POST (Bypass Proxy)"| LocalServer["Dev App Webhook Endpoint (localhost:3000)"]
```

### 2.2 Stateful Checkout, Retry Chaos & Duplicate Webhook Sequence

```mermaid
sequenceDiagram
    participant App as Dev Backend App
    participant Proxy as MITM Proxy
    participant Chaos as Chaos Engine
    participant State as State Machine
    participant WH as Webhook Scheduler
    participant LocalWH as Local Webhook Receiver

    App->>Proxy: POST /v1/orders (create order)
    Proxy->>State: Allocate order_9812 with status created
    Proxy-->>App: 200 OK id order_9812 status created

    App->>Proxy: GET /v1/orders/order_9812
    Proxy->>State: Hydrate live entity order_9812
    Proxy-->>App: 200 OK id order_9812 status created

    Note over App,Chaos: Chaos Rule: fail first 2 captures with 429, succeed on attempt 3
    App->>Proxy: POST /v1/orders/order_9812/capture (Attempt 1)
    Proxy->>Chaos: Increment attempt counter to 1
    Chaos-->>App: 429 Too Many Requests with Retry-After 1

    App->>Proxy: POST /v1/orders/order_9812/capture (Attempt 2)
    Proxy->>Chaos: Increment attempt counter to 2
    Chaos-->>App: 429 Too Many Requests with Retry-After 1

    App->>Proxy: POST /v1/orders/order_9812/capture (Attempt 3)
    Proxy->>Chaos: Counter exceeds fail_attempts
    Proxy->>State: Transition order_9812 created to authorized to captured
    Proxy->>WH: Enqueue payment.captured with duplicate true and 3s delay
    Proxy-->>App: 200 OK id order_9812 status captured

    Note over WH,LocalWH: Async Delivery 1 and Duplicate Delivery 2
    WH->>LocalWH: POST /webhooks/razorpay with valid X-Razorpay-Signature (Delivery 1)
    LocalWH-->>WH: 200 OK
    WH->>LocalWH: POST /webhooks/razorpay with identical X-Razorpay-Signature (Delivery 2)
    LocalWH-->>WH: 200 OK (tests app idempotency logic)
```

### 2.3 Stateful Resource Lifecycle State Machine

```mermaid
stateDiagram-v2
    [*] --> NonExistent
    NonExistent --> Created : POST /v1/orders (mint order_9812)
    Created --> Created : GET /v1/orders/:id (consistent read)
    Created --> Authorized : POST /v1/orders/:id/authorize
    Created --> Failed : Chaos 4xx/5xx or Capture Reject
    Authorized --> Captured : POST /v1/orders/:id/capture
    Authorized --> Failed : Timeout or Exhausted Retries
    Captured --> Captured : GET /v1/orders/:id (returns captured)
    Captured --> Refunded : POST /v1/orders/:id/refund
    Refunded --> [*]
```

### 2.4 Chaos Evaluation & Fault Injection Pipeline

```mermaid
flowchart TD
    Req["Matched Request + Route Template"] --> Snapshot["Load Immutable RuleSet via atomic.Pointer"]
    Snapshot --> MatchRule{"Enabled Chaos Rule Matches?"}
    MatchRule -->|No| CleanPath["Continue to Clean Replay & State"]
    MatchRule -->|Yes| Delay["1. Apply Fixed Latency + Jitter (Context-Cancellable)"]
    Delay --> Counter["2. Evaluate Atomic Retry Counter (fail_attempts)"]
    Counter -->|"Attempt <= fail_attempts"| AbortStatus["Return fail_status + fail_headers (429 / 502 / 503)"]
    Counter -->|"Passed or 0"| CorruptCheck{"3. malformed_json enabled?"}
    CorruptCheck -->|Yes| BadJSON["Serve Truncated or Syntactically Invalid JSON"]
    CorruptCheck -->|No| StreamFault{"4. sse_drop_at_chunk > 0 or tcp_reset_mid_body?"}
    StreamFault -->|Yes| MidDrop["Flush Chunks 1..K then Force TCP Reset / H2 RST_STREAM"]
    StreamFault -->|No| CleanWithWH["Proceed to Replay + Apply Webhook Chaos Modifiers"]
```

---

## 3. Detailed Subsystem Specifications

### 3.1 Stateful Resource Tracking Engine (`state/`)

| Requirement | Specification |
| :--- | :--- |
| **In-Memory Entity Registry** | Thread-safe store (`sync.RWMutex`) tracking created resources per workspace session, keyed by `(resource_type, entity_id)` (e.g., `orders`, `order_9812`). |
| **Creation & ID Generation** | On matching `POST /v1/<resource>`, generates a realistic prefixed ID using configured `id_prefix` (e.g., `order_`, `pay_`, `msg_`), sets initial status (e.g., `created`), merges request attributes (such as `amount`, `currency`), and hydrates the JSON replay response with the live ID and status. |
| **Route-Template Coordination** | Consumes extracted path parameters (`:id`) produced by Phase 2's `matcher/` so `GET /v1/orders/order_9812` and `POST /v1/orders/order_9812/capture` resolve to the exact entity created earlier without fingerprinting misses. |
| **State Transition Graph** | Enforces configured `transitions` (e.g., `authorize → authorized`, `capture → captured`, `refund → refunded`). Invalid transitions (e.g., capturing an already refunded order when strict mode is active) return realistic provider-shaped `400` error JSON. |
| **Unknown ID Handling** | When `strict` state tracking is enabled for a resource and a client requests a nonexistent ID, returns a realistic `404` resource-not-found envelope; otherwise falls back cleanly to static cassette replay. |
| **Pagination Cursors** | Tracks created resources in insertion order to support list endpoints (`GET /v1/orders?limit=10&starting_after=order_9812`), returning consistent sliced items, `has_more` booleans, and cursor fields. |
| **Session Reset** | Exposes a clean `Reset()` operation so integration tests or Phase 5 TUI commands can clear accumulated entities between test runs without restarting the proxy. |

---

### 3.2 Asynchronous Webhook Scheduler & HMAC Signer (`webhook/`)

#### Asynchronous Dispatch Architecture
* **Decoupled Worker Pool**: Uses a bounded worker pool (default `4` workers) fed by timer-triggered jobs (`time.AfterFunc` or priority delay queue) linked to the server's root `context.Context`.
* **Direct Local Delivery**: Webhook HTTP client dials `webhooks.target_base_url` directly with proxy settings explicitly disabled—preventing local `localhost:3000/webhooks/...` deliveries from ever looping back through MockForge's MITM proxy.
* **Observability Events**: Emits structured webhook delivery outcomes (`WEBHOOK_SENT`, `WEBHOOK_DUPLICATE`, `WEBHOOK_FAILED` with HTTP status and latency) to the Phase 1 `TrafficSink` interface.

#### Cryptographic Signing Specifications

> **Critical Ordering Rule**: MockForge hydrates all dynamic entity IDs, event timestamps, and payload fields into the final serialized JSON/form byte slice *before* computing the cryptographic signature, guaranteeing the signature matches the exact bytes received by the local app.

| Provider Format | Header Name | Signing Input & Algorithm |
| :--- | :--- | :--- |
| **Razorpay** | `X-Razorpay-Signature` | Lowercase hex digest of `HMAC-SHA256(webhook_secret, raw_body_bytes)`. |
| **Stripe** | `Stripe-Signature` | Formatted as `t=<unix_seconds>,v1=<hex_digest>` where digest is `HMAC-SHA256(webhook_secret, "<unix_seconds>." + raw_body_string)`. |
| **Twilio** | `X-Twilio-Signature` | Base64 digest of `HMAC-SHA1(auth_token, full_target_url + sorted_form_params)` matching Twilio's official callback signature spec. |
| **Generic HMAC** | Configurable (`X-Webhook-Signature` default) | Lowercase hex digest of `HMAC-SHA256(secret, raw_body_bytes)`. |

#### Webhook Chaos Capabilities
* **Delayed Delivery**: Wait configured `delay_ms` (or jittered interval) before executing HTTP `POST`.
* **Duplicate Delivery**: Dispatch the exact identical signed webhook payload multiple times (e.g., `duplicate: true` with `duplicate_delay_ms: 3000`) to validate idempotency key handling in the target app.
* **Out-of-Order Delivery**: Hold earlier lifecycle events (`payment.authorized`) by an offset exceeding a subsequent event (`payment.captured`) so the target app receives events out of chronological sequence and must handle state reconciliation gracefully.

---

### 3.3 Programmable Chaos & Fault Injection Engine (`chaos/`)

#### Network & Protocol Faults

| Fault Type | Mechanism & Protocol Handling |
| :--- | :--- |
| **Fixed & Jittered Latency** | Sleeps for `latency_ms + rand(0..jitter_ms)` before returning response headers; immediately aborts sleep if client cancels request context (`req.Context().Done()`). |
| **Mid-Response TCP Reset (HTTP/1.1)** | Sends partial response headers and initial body bytes, then hijacks the socket via `http.Hijacker`, sets `SetLinger(0)` (forcing TCP `RST`), and closes the raw socket. |
| **HTTP/2 Stream Abort (`h2`)** | Detects HTTP/2 transport where connection hijacking is disallowed and triggers `panic(http.ErrAbortHandler)` inside `ServeHTTP`, emitting an HTTP/2 `RST_STREAM` frame without severing multiplexed sibling streams. |
| **Mid-Stream SSE Token Drop** | Streams recorded chunks `1..sse_drop_at_chunk` obeying `delta_ms` + `Flush()`, then immediately terminates the connection via TCP reset (HTTP/1.1) or `RST_STREAM` (HTTP/2) before chunk `N+1`. |

#### API-Level Faults

| Fault Type | Mechanism & Configuration |
| :--- | :--- |
| **Rate-Limit Bursts (`429`)** | Overrides HTTP status to `429 Too Many Requests` and injects configured `fail_headers` (such as `Retry-After: 1` and provider rate-limit headers) with realistic provider error JSON. |
| **Stateful Retry Counters** | Uses atomic counters (`sync.Map` of `*atomic.Int64` keyed by `rule_name + ":" + route_key`) to deterministically fail attempts `1..fail_attempts` (`429`/`502`/`503`) and automatically succeed on attempt `fail_attempts + 1`. |
| **Malformed / Truncated JSON** | Intentionally corrupts response syntax (unterminated braces, truncated JSON substring, or garbage bytes) while retaining `200 OK` + `application/json` to test defensive client error handling. |

#### Lock-Free Hot Reloading (`chaos/` + `config/`)
* Active chaos rules live behind an immutable snapshot stored in `atomic.Pointer`.
* File-watcher triggers (or future Phase 5 TUI live toggles) validate the updated `mockforge.yaml` completely *before* swapping the atomic pointer.
* **Rollback Safety**: If a developer saves a syntax error in `mockforge.yaml` mid-session, MockForge logs a clear warning and retains the last valid rule snapshot rather than crashing or clearing active rules.
* Exposes counter-reset controls (`ResetCounters()` / per-rule reset) so retry sequences can be re-run cleanly on demand.

---

### 3.4 Pipeline Integration, `app/` & `doctor/` Updates

* **Record-Mode Protection**: Chaos rules apply strictly during `replay` (or `auto` cache hits)—never during `record` mode—so injected faults never corrupt freshly recorded cassettes on disk.
* **Graceful Shutdown**: On `SIGINT`/`SIGTERM`, `app/` signals `webhook/` to cancel pending delayed timers or wait up to the bounded shutdown grace period, ensuring zero stray callbacks or leaked goroutines after exit.
* **`doctor/` Check `DOC-10` (Webhook & Chaos Readiness)**:
  * Verifies `webhooks.target_base_url` parses as a valid HTTP/HTTPS URL.
  * Warns if a rule references a provider webhook secret env var (`${MOCKFORGE_RAZORPAY_WEBHOOK_SECRET}`) that evaluates to empty.
  * Validates chaos rule expressions (`match` route patterns, valid status codes, non-negative delays/chunk indexes).

---

## 4. Edge Cases & Failure Handling Matrix

| Scenario | Expected Phase 3 Behavior |
| :--- | :--- |
| **Client cancels request while sleeping in `latency_ms` chaos** | Context-aware timer wakes up immediately; zero response written, no goroutine leak. |
| **SSE chaos drop configured on HTTP/2 (`h2`) connection** | Uses `RST_STREAM` abort (`ErrAbortHandler`) instead of `http.Hijacker`, keeping concurrent sibling `h2` streams intact. |
| **SSE drop index `sse_drop_at_chunk` exceeds total recorded chunks** | Replays all recorded chunks cleanly without crashing or out-of-bounds panic. |
| **Local webhook target (`localhost:3000`) is down or refuses connection** | Webhook worker logs a structured warning (`WEBHOOK_FAILED`), avoids panicking or stalling the proxy, and respects bounded retry/timeout settings. |
| **App verifies Stripe timestamp tolerance on `Stripe-Signature`** | Signing uses current wall-clock Unix timestamp at actual dispatch time (`t=<now>`), ensuring Stripe's 5-minute replay tolerance always passes. |
| **Developer saves invalid YAML during `hot_reload: true`** | Logs config parse warning and keeps previous valid `atomic.Pointer` rule set active seamlessly. |
| **Retry counter exhaustion across multiple distinct order IDs** | Counter scoping (`rule_name` vs per-route-instance) follows configured scope so retry tests remain predictable. |
| **Two requests mutate the same entity ID concurrently** | `sync.RWMutex` inside `state/` serializes entity transitions cleanly with zero race conditions. |

---

## 5. Phase 3 End-of-Phase Testing & Verification Plan

Phase 3 testing validates state consistency, cryptographic webhook authenticity, deterministic fault injection across HTTP/1.1, HTTP/2, and SSE, and lock-free hot reloads—all under `go test -race ./...`.

```mermaid
flowchart LR
    G1["Gate 1: Package Unit Tests (state/, webhook/, chaos/, doctor/)"] --> G2["Gate 2: Stateful, Webhook & Chaos E2E Suite (test/e2e/)"]
    G2 --> G3["Gate 3: Real SDK Signature & Chaos Recovery Smoke Tests"]
    G3 --> G4["Gate 4: Concurrency, Leak & Race Sign-Off"]
```

### 5.1 Unit Test Matrix

| Package | Test Suite Focus | Specific Assertions |
| :--- | :--- | :--- |
| **`state/`** | Entity & Transitions | Prefix ID generation (`order_`, `pay_`), `POST` -> `GET` hydration consistency, valid state transitions (`created -> authorized -> captured -> refunded`), invalid transition error handling, pagination cursor slicing, `Reset()`, and concurrent transition race tests. |
| **`webhook/`** | HMAC Signatures | Exact signature match against official verification formulas for Razorpay (`X-Razorpay-Signature`), Stripe (`t=...,v1=...`), Twilio (`X-Twilio-Signature`), and generic HMAC-SHA256; verifies signature matches exact serialized payload bytes after ID hydration. |
| **`webhook/`** | Scheduling & Chaos | `delay_ms` timing, duplicate delivery count and spacing, out-of-order queue reordering (`captured` arriving prior to `authorized`), context cancellation on shutdown. |
| **`chaos/`** | Fault Rules & Reload | Route pattern matching, fixed & jittered latency bounds, atomic retry counter sequence (`fail_attempts: 2` passes on attempt 3), malformed JSON generator, `atomic.Pointer` concurrent read/swap under `-race`, invalid reload preserving prior rules. |
| **`doctor/`** | `DOC-10` | Detects malformed webhook URLs, missing referenced webhook secret env vars, and invalid chaos rule fields. |

### 5.2 Automated E2E Stateful, Webhook & Chaos Suite (`test/e2e/`)

All integration tests execute completely offline using local `httptest.Server` / `httptest.NewTLSServer` instances:

1. **Multi-Step Stateful Order Flow**:
   * Execute `POST /v1/orders` → extract returned `id` (`order_...`) → `GET /v1/orders/<id>` → `POST /v1/orders/<id>/authorize` → `POST /v1/orders/<id>/capture` → `GET /v1/orders/<id>`.
   * **Verify**: Returned IDs, status transitions (`created` → `authorized` → `captured`), and list pagination cursors remain consistent across all offline calls.
2. **Signed Async Webhook Delivery & Verification**:
   * Spin up a local `httptest.Server` webhook receiver validating Razorpay and Stripe HMAC signatures using the configured local secret.
   * Trigger `POST /v1/orders/<id>/capture` through MockForge.
   * **Verify**: API call returns `< 2 ms` synchronously while the local webhook receiver asynchronously receives a cryptographically valid callback passing real HMAC signature verification.
3. **Duplicate & Out-of-Order Webhook Chaos**:
   * Enable duplicate delivery (`count: 2`) and out-of-order event rules.
   * **Verify**: Receiver observes exact duplicate signed deliveries for idempotency testing, and out-of-order events arrive in configured inverted order (`payment.captured` before `payment.authorized`).
4. **Deterministic Retry-Sequence Fault (`429` + `Retry-After` -> `200`)**:
   * Configure `fail_attempts: 2, fail_status: 429, Retry-After: 1`.
   * **Verify**: Calls 1 and 2 return `429` with `Retry-After: 1`; call 3 succeeds (`200 OK`) and advances state cleanly.
5. **Mid-Stream SSE Drop (Both HTTP/1.1 & HTTP/2)**:
   * Replay a recorded 30-chunk SSE cassette with `sse_drop_at_chunk: 10`.
   * **Verify**: Client receives chunks 1..10 cleanly, then receives an immediate connection reset / stream abort before chunk 11; on HTTP/2, verify a concurrent multiplexed request on the same connection completes cleanly unaffected.
6. **Malformed JSON & Latency Chaos**:
   * Verify configured latency adds measurable delay within jitter range (and aborts cleanly on client timeout); verify `malformed_json: true` triggers JSON parse failure in standard client decoders.
7. **Live Hot Reload Verification**:
   * Start proxy with zero chaos rules, update `mockforge.yaml` on disk to enable a `503` rule, wait for reload event, and assert the very next HTTP request immediately receives `503` without restarting the proxy.

### 5.3 Cross-Runtime & Concurrency Verification

* **Real App Smoke Test**: Run a local Node.js or Python server verifying payment checkout + webhook HMAC middleware (`crypto.createHmac` / `hmac.compare_digest`) + retry loop + duplicate webhook idempotency completely offline under `mockforge wrap`.
* **Goroutine Leak & Race Check**: Run concurrent stateful requests, hot-reload writes, cancelled latency timers, mid-stream drops, and async webhook deliveries simultaneously under `go test -race ./...` and assert clean goroutine teardown after shutdown.

### 5.4 Phase 3 Sign-Off Gate Checklist

Phase 3 is officially complete and ready for **Phase 4 (`synth/`, AI synthesis & NL compiler)** only when:
* [ ] Stateful tracking keeps `POST` → `GET` IDs, status transitions, and pagination consistent across offline requests.
* [ ] Async webhooks fire directly to local app endpoints with provider-valid Razorpay, Stripe, and Twilio HMAC signatures.
* [ ] Network/protocol faults (latency/jitter, HTTP/1.1 TCP reset, HTTP/2 `RST_STREAM`, SSE chunk-`N` drop), API faults (`429` retry counters, malformed JSON), and webhook chaos (delay, duplicates, out-of-order) pass all E2E tests.
* [ ] Hot-reloading `mockforge.yaml` swaps chaos rules safely with zero lock contention or bad-config crashes.
* [ ] `go test -race ./...`, `make vet`, and `make build` (`CGO_ENABLED=0`) pass with zero warnings.
