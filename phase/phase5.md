# Phase 5: Live Schema Drift Verification, Interactive TUI & Release Automation

| Metadata | Value |
| :--- | :--- |
| **Phase** | Phase 5 — Drift Detection, Live Terminal Dashboard & Cross-Platform Release |
| **Companion Docs** | [README.md](../README.md) • [PRD.md](../docs/PRD.md) • [TRD.md](../docs/TRD.md) • [phase0.md](phase0.md) • [phase1.md](phase1.md) • [phase2.md](phase2.md) • [phase3.md](phase3.md) • [phase4.md](phase4.md) |
| **Packages & Files in Scope** | `verify/`, `tui/`, `proxy/` (one-shot re-record & telemetry), `app/`, `cmd/mockforge/`, `docs/`, `.github/workflows/`, `.goreleaser.yaml` |
| **CLI Commands & UX Delivered** | `mockforge verify`, interactive Bubble Tea TUI dashboard, cross-platform static releases |
| **Prerequisite** | Phases 1–4 passing all unit, E2E, and `-race` checks |

---

## 1. Phase 5 Objective, Architectural Role & Scope

Phase 5 completes MockForge as a production-ready developer tool and CI platform. Recorded cassettes silently lose value if providers change API shapes undetected or if developers have to edit YAML and restart servers manually to test edge cases. Phase 5 closes both loops:

1. **Structural Schema Drift Detection (`mockforge verify`)**: Samples recorded cassettes against real upstream APIs, ignores dynamic values (IDs, timestamps), and flags added, removed, or type-changed fields before breaking changes hit production.
2. **Interactive Terminal Dashboard (`tui/`)**: Provides real-time visibility into every intercepted request (`REPLAY`, `RECORD`, `AI-SYNTH`, `CHAOS`, `PASSTHROUGH`), deep request/response/SSE inspection, live chaos profile toggling without restarts, and one-keypress endpoint re-recording.
3. **Final Documentation & Cross-Platform Release Automation**: Completes user troubleshooting/format guides in `docs/` and automates static (`CGO_ENABLED=0`) macOS & Windows builds via GitHub Actions and GoReleaser.

### Scope Boundary Matrix

| Included in Phase 5 | Release Target |
| :--- | :--- |
| Controlled live API sampling & transient secret re-hydration (`verify/`) | `v1.0.0` GA Release |
| Recursive structural JSON schema diff engine & `--strict` CI exit codes | `v1.0.0` GA Release |
| Non-blocking ring-buffered telemetry bus & Bubble Tea + Lip Gloss TUI (`tui/`) | `v1.0.0` GA Release |
| Live chaos rule toggling & single-keypress re-record override | `v1.0.0` GA Release |
| Child dev-process log multiplexing / clean `--no-tui` headless fallback | `v1.0.0` GA Release |
| Completed `docs/` guides (`architecture.md`, `cassette-format.md`, `troubleshooting.md`) | `v1.0.0` GA Release |
| Multi-OS GitHub Actions CI & GoReleaser static binary packaging | `v1.0.0` GA Release |

---

## 2. End-to-End Phase 5 System Flow

### 2.1 Phase 5 Component & Control Architecture

```mermaid
flowchart TB
    subgraph TUIControl["Interactive Terminal Dashboard (tui/)"]
        StreamView["Live Traffic Feed (REPLAY / RECORD / AI-SYNTH / CHAOS / PASSTHROUGH)"]
        Inspector["Split Request / Response / SSE Chunk Inspector"]
        Controls["Live Chaos Toggle & Single-Key Re-Record (r)"]
    end

    subgraph Runtime["Live Proxy Runtime"]
        Bus["Non-Blocking Ring-Buffered EventBus (cap = 512)"]
        Proxy["proxy/: Request Pipeline + One-Shot Re-Record Override"]
        Chaos["chaos/: Atomic Rule Snapshot (atomic.Pointer)"]
        Store["store/: Cassettes, Schemas & verify_runs SQLite Table"]
    end

    subgraph VerifyFlow["Drift Verification (mockforge verify)"]
        Verify["verify/: Controlled Sampler & Credential Re-Hydrator"]
        Diff["Structural JSON Tree Diff Engine"]
        Report["CLI Drift Summary / JSON Report / Strict CI Exit Code"]
    end

    Proxy -->|"Non-blocking telemetry"| Bus
    Bus --> StreamView
    StreamView --> Inspector
    Controls -->|"Atomic chaos toggle"| Chaos
    Controls -->|"Mark fingerprint one-shot bypass"| Proxy
    Proxy <--> Store

    Store --> Verify
    Verify -->|"Live HTTP sample (with env auth)"| LiveAPI["Real Upstream API"]
    LiveAPI --> Diff
    Store --> Diff
    Diff --> Report
    Diff -->|"Record run history"| Store
```

### 2.2 Live TUI Re-Record & Chaos Toggle Sequence

```mermaid
sequenceDiagram
    participant Dev as Developer in TUI
    participant TUI as Bubble Tea Dashboard
    participant Chaos as Chaos Engine
    participant Proxy as MITM Proxy
    participant Store as Cassette Store
    participant Redact as Secret Scrubber
    participant Up as Live Upstream API

    Note over Dev,TUI: Live Chaos Toggle Without App Restart
    Dev->>TUI: Press key to toggle 429 chaos rule ON
    TUI->>Chaos: Swap atomic.Pointer RuleSet with rule enabled
    Note over Proxy,Chaos: Very next app request receives 429 CHAOS immediately

    Note over Dev,Up: Single-Keypress Re-Record on Selected Endpoint
    Dev->>TUI: Select endpoint and press r (re-record)
    TUI->>Proxy: Register one-shot bypass for selected fingerprint
    Note over Proxy: App retries request normally
    Proxy->>Proxy: Detect one-shot re-record flag and bypass replay cache
    Proxy->>Up: Forward live request upstream
    Up-->>Proxy: Fresh upstream response
    Proxy->>Redact: Scrub secrets before persistence
    Redact-->>Store: Overwrite YAML cassette and update SQLite index
    Proxy->>Proxy: Clear one-shot bypass flag
    Proxy-->>TUI: Emit RECORD disposition event
```

### 2.3 Structural Schema Drift Detection (`mockforge verify`)

```mermaid
flowchart LR
    Index["SQLite Cassette Index"] --> Filter["Filter by --host & sample_per_route (Safe Idempotent Guard)"]
    Filter --> Hydrate["Re-Hydrate Scrubbed Auth Headers in Memory from Env Vars"]
    Hydrate --> Probe["Send Controlled Live Request to Real Upstream"]
    Probe --> LiveAST["Extract Live Structural JSON Tree (Types, Keys, Arrays)"]
    Index --> BaseAST["Load Baseline Cassette / Inferred Schema Tree"]
    LiveAST --> Diff["Structural Diff Engine (Ignore Dynamic Scalar Values)"]
    BaseAST --> Diff
    Diff --> Classify{"Classify Drift"}
    Classify -->|"Exact match"| Clean["CLEAN (Exit 0)"]
    Classify -->|"New keys present"| Added["ADDED_FIELD (Non-Breaking Warning)"]
    Classify -->|"Expected key missing"| Removed["REMOVED_FIELD (Breaking under --strict)"]
    Classify -->|"Type mismatch e.g. string to int"| Changed["TYPE_CHANGED (Breaking under --strict)"]
```

### 2.4 Automated CI & Cross-Platform Release Pipeline

```mermaid
flowchart LR
    Push["Push / PR or Tag v*"] --> CI["GitHub Actions Matrix (macos-latest & windows-latest)"]
    CI --> Vet["go vet ./... & Dependency Verify"]
    Vet --> Race["go test -race ./... (Unit + E2E + Cross-Runtime)"]
    Race --> BuildTag{"Is Release Tag v*?"}
    BuildTag -->|No| DoneCI["CI Green Check"]
    BuildTag -->|Yes| Release["GoReleaser (CGO_ENABLED=0): darwin/windows x amd64/arm64"]
    Release --> Artifacts["Attach Static Archives + checksums.txt to GitHub Release"]
```

---

## 3. Detailed Subsystem Specifications

### 3.1 Live API Schema Drift Verification (`verify/` & `mockforge verify`)

| Requirement | Specification |
| :--- | :--- |
| **Controlled Sampling** | Selects up to `verify.sample_per_route` recorded interactions per `(host, method, route_template)` from SQLite, supporting `--host` filtering to avoid burning unnecessary live quota. |
| **Mutating Route Safety Guard** | Defaults to verifying read/idempotent routes (`GET`, `HEAD`, or safe configured routes) and requires explicit `--allow-mutating` opt-in before re-sending `POST`/`PUT`/`DELETE` cassettes (such as live payments or SMS messages) to real external APIs. |
| **In-Memory Credential Re-Hydration** | Scrubbed placeholders (`{{REDACTED_BEARER}}`, `{{REDACTED_API_KEY}}`) are replaced transiently in memory using configured `mockforge.yaml` / environment credential bindings (`${OPENAI_API_KEY}`, `${RAZORPAY_KEY_ID}`)—never modifying cassette files on disk. |
| **Structural Tree Extraction** | Parses live response JSON and baseline cassette/inferred schema into structural AST nodes (`Object` fields, `Array` element union types, `String`, `Number`, `Boolean`, `Null`), ignoring dynamic scalar runtime values (IDs, dates, timestamps, token counts). |
| **Drift Classification** | Classifies differences cleanly as `CLEAN`, `ADDED_FIELD`, `REMOVED_FIELD`, `TYPE_CHANGED` (e.g., `integer` → `string`), or `STATUS_CHANGED` (e.g., `200` → `404`). |
| **Configurable Policy & Exit Codes** | Applies `verify.fail_on_removed_field`, `fail_on_type_change`, and `fail_on_added_field`; returns exit code `1` when `--strict` is set and breaking drift occurs (for scheduled CI workflows). |
| **Reporting & Audit History** | Prints a readable terminal table, supports `--json` structured output, and logs verification timestamps and summaries into the SQLite `verify_runs` table. |

---

### 3.2 Interactive Terminal Dashboard (`tui/` — Bubble Tea + Lip Gloss)

#### Non-Blocking Event Bus Architecture
* Proxy, chaos, state, and webhook engines publish `TrafficEvent` messages (`Timestamp`, `Host`, `Method`, `Path`, `Protocol`, `Status`, `LatencyMS`, `Disposition`, `Fingerprint`, `ReqHeaders/BodyPreview`, `RespHeaders/BodyPreview`, `SSEChunks`) into a bounded ring-buffered channel (`cap = 512`).
* **Zero Backpressure Guarantee**: If TUI rendering lags behind a high-throughput burst, oldest unconsumed display events are dropped cleanly in memory—ensuring UI rendering can **never** block or degrade proxy `< 2 ms` replay latency.

#### TTY Detection, Child Logs & Terminal Safety
* **Automatic Mode Selection**: Activates Bubble Tea alternate-screen UI when running in an interactive terminal unless `--no-tui` is specified; automatically switches to clean single-line structured logging in non-TTY pipes or CI environments.
* **Child Output Multiplexing**: In `mockforge wrap`, child process `stdout`/`stderr` streams are routed into a toggleable **App Logs** tab inside the TUI so child dev server output (`npm run dev`, `uvicorn`) never corrupts Bubble Tea terminal framing.
* **Terminal Restoration**: Always restores normal cursor and raw terminal mode on exit, child failure, `SIGINT`, or panic recovery.

#### TUI Views & Keybindings

| Pane / Action | Functionality |
| :--- | :--- |
| **Top Status Header** | Displays active mode (`AUTO` / `RECORD` / `REPLAY`), proxy bind address, active chaos rule count, and live counters per disposition. |
| **Traffic Disposition Feed** | Real-time scrollable list color-coded by Lip Gloss badges: `REPLAY`, `RECORD`, `AI-SYNTH`, `CHAOS`, `PASSTHROUGH`, plus `WEBHOOK` events, status codes, and latency in `ms`. |
| **Request / Response Inspector** | Split-pane viewer showing scrubbed headers, formatted JSON payloads, and recorded/replayed SSE chunk lists with per-chunk `delta_ms`. |
| **Live Chaos Toggle Panel** | Lists rules from `mockforge.yaml`; pressing toggle key flips rule `enabled` status and atomically swaps `chaos/`'s `atomic.Pointer` rule snapshot immediately with zero app restart. |
| **Single-Key Re-Record (`r`)** | Marks the selected interaction's canonical fingerprint for a one-shot cache bypass; the very next matching request forwards upstream, scrubs secrets, updates YAML + SQLite, and automatically resumes replay mode. |
| **Filter & Counter Controls** | `/` filters traffic feed by host/path/disposition; `c` resets Phase 3 retry counters and in-memory state cleanly. |

---

### 3.3 Documentation Completion (`docs/`)

Finalize the remaining user-facing reference guides in `docs/` so onboarding, cassette review, and debugging are self-contained:
* **`docs/architecture.md`**: Consolidates TLS MITM trust boundaries, ALPN `h2`/`http/1.1` dispatch, non-blocking SSE streaming, and lock-free concurrency diagrams from [TRD.md](../docs/TRD.md).
* **`docs/cassette-format.md`**: Documents every YAML/JSON cassette field, redaction placeholder, SSE `delta_ms` chunk array, stateful route annotations, and chaos scenario YAML schema.
* **`docs/troubleshooting.md`**: Step-by-step troubleshooting playbook for macOS & Windows CA bundle issues, Node.js `NODE_USE_ENV_PROXY` / `NODE_EXTRA_CA_CERTS`, Python `REQUESTS_CA_BUNDLE`, macOS Go `Security.framework` caveat, port conflicts, and `mockforge doctor` error codes.

---

### 3.4 Cross-Platform CI & GoReleaser Automation

* **GitHub Actions CI (`.github/workflows/ci.yml`)**:
  * Matrix across `macos-latest` and `windows-latest` running `go mod verify`, `go vet ./...`, full unit + `test/e2e/` suite under `go test -race ./...`, cross-runtime `wrap` smoke checks, and static `CGO_ENABLED=0` binary build check.
* **GoReleaser & Release Workflow (`.goreleaser.yaml`, `.github/workflows/release.yml`)**:
  * Triggered automatically on `v*` tags; compiles reproducible static binaries (`CGO_ENABLED=0`) for `darwin/arm64`, `darwin/amd64`, `windows/arm64`, and `windows/amd64`, embeds `version`/`commit`/`date` via `ldflags`, packages `.tar.gz` (macOS) and `.zip` (Windows), and publishes `checksums.txt` to GitHub Releases.

---

## 4. Edge Cases & Failure Handling Matrix

| Scenario | Expected Phase 5 Behavior |
| :--- | :--- |
| **`mockforge verify` encounters mutating `POST`/`DELETE` cassettes** | Skips mutating endpoints with explicit warning unless `--allow-mutating` is passed, preventing accidental live charges or deletes. |
| **Live env var missing during `verify` credential re-hydration** | Skips sending unauthenticated placeholder (`{{REDACTED_BEARER}}`), flags `ERROR` for that route with exact missing env var name. |
| **Single-keypress re-record (`r`) pressed while user is offline** | Live upstream request fails (`502`) and **preserves the existing valid cassette** on disk untouched; clears the one-shot bypass cleanly. |
| **TUI receives 1,000+ RPS traffic burst** | Ring-buffered EventBus drops oldest UI display items gracefully without blocking proxy goroutines or exceeding bounded memory. |
| **Wrapped app prints noisy stdout/stderr logs in `wrap`** | Child output redirects cleanly into the TUI's App Logs pane (or prints normally under `--no-tui`), avoiding broken TUI layouts. |
| **Terminal crashed or `SIGINT` received while TUI is active** | `defer` / shutdown cleanup restores terminal raw state and cursor visibility cleanly before exiting. |
| **`mockforge verify` receives non-JSON text/HTML upstream error (e.g. `502` maintenance page)** | Reports structured `STATUS_CHANGED` / `NON_JSON_RESPONSE` drift clearly instead of crashing JSON parser. |

---

## 5. Phase 5 End-of-Phase Testing, Full Regression & Release Plan

Phase 5 verification combines unit tests for `verify/` and `tui/`, full E2E drift/re-record/toggle scenarios, full-repository regression across Phases 1–5, and cross-platform GoReleaser dry-run checks.

```mermaid
flowchart LR
    G1["Gate 1: Unit Tests (verify/ diff, tui/ model & EventBus)"] --> G2["Gate 2: Drift, Re-Record & Toggle E2E Suite (test/e2e/)"]
    G2 --> G3["Gate 3: Full System Regression (Phases 1 to 5 under -race)"]
    G3 --> G4["Gate 4: macOS/Windows CI & GoReleaser Snapshot Sign-Off"]
```

### 5.1 Unit Test Matrix

| Package | Test Suite Focus | Specific Assertions |
| :--- | :--- | :--- |
| **`verify/`** | Structural Diff Engine | Ignores changed scalar IDs/timestamps (`CLEAN`); detects added key (`ADDED_FIELD`), removed key (`REMOVED_FIELD`), primitive/container type change (`TYPE_CHANGED`), nested object & array item drift, status code drift, and `--strict` exit code logic. |
| **`verify/`** | Credential Re-Hydration | Injects `${VAR}` tokens solely into outbound verification request headers in memory; verifies cassette files on disk remain completely unchanged/scrubbed; fails cleanly when env var unset. |
| **`verify/`** | Mutating Route Safety | Defaults to skipping non-idempotent `POST`/`DELETE` routes unless `--allow-mutating` is explicitly set. |
| **`tui/`** | Ring-Buffered EventBus | Flood test pushing 10,000 events with slow/paused consumer completes immediately without blocking sender, stays bounded in memory, and passes `-race`. |
| **`tui/`** | Headless Bubble Tea Model | Simulates `TrafficEvent` streams, `tea.WindowSizeMsg`, `/` filtering, inspector selection, live chaos toggle key (`Space`/toggle), `r` single-key re-record trigger, `c` counter reset, and clean quit. |

### 5.2 Automated E2E Drift, Live TUI Hook & Full Regression (`test/e2e/`)

1. **Live Schema Drift Detection (`mockforge verify`)**:
   * Record baseline interactions against an in-process v1 `httptest.NewTLSServer` (e.g., returning `{ id: "pay_1", amount: 5000, status: "captured" }`).
   * Swap server handler to v2 adding `"receipt_url"`, removing `"status"`, and changing `"amount"` from integer `5000` to string `"5000"`.
   * Run `verify` engine with `--strict --json`.
   * **Verify**: Report flags `ADDED_FIELD (receipt_url)`, `REMOVED_FIELD (status)`, `TYPE_CHANGED (amount: integer -> string)`, persists run in SQLite `verify_runs`, and returns non-zero exit status.
2. **Single-Keypress One-Shot Re-Record Cycle**:
   * Serve cached v1 response in `replay` mode, then switch upstream server to v2 payload `{ version: 2 }`.
   * Trigger the one-shot re-record override for that fingerprint via proxy control interface.
   * Issue next request → **Verify**: Proxy calls upstream v2 once, emits `RECORD` event, scrubs auth headers, updates YAML + SQLite on disk, and the following offline call replays `{ version: 2 }` in `< 2 ms`.
3. **Offline Safety on Failed Re-Record**:
   * Trigger one-shot re-record while upstream is shut down → verify existing v1 cassette remains intact on disk.
4. **Live Chaos Toggle Without Restart**:
   * Send request → receives `200 OK (REPLAY)`.
   * Toggle chaos `503` rule ON via live control interface → very next request receives `503 (CHAOS)`.
   * Toggle chaos rule OFF → next request immediately returns `200 OK (REPLAY)`.
5. **Full Phases 1–5 End-to-End Regression**:
   * Execute complete test suite (`./...`, `test/e2e/...`) covering CA/TLS MITM, HTTP/1.1 + HTTP/2 + SSE, fingerprinting, scrubbing, SQLite rebuild, stateful checkout, signed webhooks, chaos drops, AI cache-once synthesis, drift verification, and TUI event streaming under `go test -race ./...`.

### 5.3 Cross-Platform Build & Release Verification

| Check | Verification Method & Target |
| :--- | :--- |
| **Multi-OS CI Matrix** | Run full `go vet ./...` and `go test -race ./...` + cross-runtime Node/Python/`curl` smoke tests on both `macos-latest` and `windows-latest`. |
| **GoReleaser Snapshot** | Run `goreleaser release --snapshot --clean` verifying `CGO_ENABLED=0` static binaries build cleanly for `darwin/arm64`, `darwin/amd64`, `windows/arm64`, and `windows/amd64` alongside `checksums.txt`. |
| **Binary Smoke Check** | Execute packaged artifact `--help`, `version`, `init`, and `doctor` checks on target OS confirming zero shared C-library runtime dependencies. |

### 5.4 Phase 5 & `v1.0` Release Sign-Off Gate Checklist

MockForge `v1.0` is ready for release only when every item below passes:
* [x] `mockforge verify` detects structural drift (`ADDED_FIELD`, `REMOVED_FIELD`, `TYPE_CHANGED`), re-hydrates credentials strictly in memory, enforces mutating-route safety, and exits cleanly for CI under `--strict`.
* [x] Interactive Bubble Tea TUI displays real-time traffic dispositions, inspects JSON/SSE chunks, toggles chaos live without restarts, triggers one-shot re-records cleanly, multiplexes child output, and never slows down proxy throughput.
* [x] All documentation (`README.md`, `docs/PRD.md`, `docs/TRD.md`, `architecture.md`, `cassette-format.md`, `troubleshooting.md`, `phase0`–`phase5`) is complete and accurate.
* [x] Full test suite passes with zero warnings under `go vet ./...` and `go test -race ./...` locally; `macos-latest` and `windows-latest` CI workflows are configured in `.github/workflows/ci.yml`.
* [x] Static `CGO_ENABLED=0` binaries verified locally for `darwin/arm64`, `darwin/amd64`, `windows/arm64`, and `windows/amd64`; `.goreleaser.yaml` and `.github/workflows/release.yml` configured for `v*` tag releases.
