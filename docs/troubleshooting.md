# MockForge Troubleshooting Guide

> Companion guide to [README.md](../README.md), [architecture.md](architecture.md), and [cassette-format.md](cassette-format.md).

Use this guide to diagnose TLS trust issues, proxy bypass/routing quirks, cache misses, webhook signature mismatches, and platform-specific behavior across macOS and Windows.

---

## 1. Quick Triage Workflow

```mermaid
flowchart TD
    Start["Issue Encountered"] --> RunDoc["Run: mockforge doctor"]
    RunDoc --> DocFail{"Any DOC Check Failed?"}
    DocFail -->|Yes| FixDoc["Fix CA, Permissions, Config, or Port per Section 2"]
    DocFail -->|No| IssueType{"Symptom Category"}
    IssueType -->|"SSL / Cert Error"| RuntimeTLS["Check Runtime Section 3 (Node / Python / curl / Go)"]
    IssueType -->|"Traffic Not Intercepted"| CheckProxy["Verify mockforge wrap + proxy.allowlist"]
    IssueType -->|"Unexpected 502 Cache Miss"| CheckMatch["Check Replay Miss Diff + matching Rules (Section 4)"]
    IssueType -->|"Webhook / Verify / LLM Error"| CheckAsync["Check NO_PROXY, HMAC Secrets & Env Keys (Section 5)"]
```

Always start by running:
* `mockforge doctor` (or `mockforge doctor --check-llm` if using AI synthesis).

---

## 2. `mockforge doctor` Check Codes (`DOC-01`–`DOC-11`)

| Code | What Failed | Root Cause & Fix |
| :--- | :--- | :--- |
| **`DOC-01`** | Root CA missing / expired | Run `mockforge init` to create `~/.config/mockforge/ca.crt` & `ca.key` (or `mockforge init --force` if expired/corrupted). |
| **`DOC-02`** | Loose `ca.key` permissions | Private key must not be readable by other users. On macOS/Unix run `chmod 600` on `ca.key`. |
| **`DOC-03`** | Missing or stale `ca-bundle.pem` | Re-run `mockforge init` so the combined system + MockForge bundle regenerates matching `ca.crt`. |
| **`DOC-04`** | Invalid `mockforge.yaml` | Check `version: 1`, `mode` (`auto\|record\|replay`), `proxy.listen` (`host:port`), and `storage.format` (`yaml\|json`). |
| **`DOC-05`** | Proxy port already in use | Another process is bound to `127.0.0.1:8899`. Free the port (`lsof -i :8899` on macOS, `netstat -ano` on Windows) or pass `--port 8900`. |
| **`DOC-06`** | Conflicting outer shell env vars | Your current shell already defines `HTTPS_PROXY`, `SSL_CERT_FILE`, or `NODE_EXTRA_CA_CERTS`. Unset stale shell exports before running `mockforge wrap`. |
| **`DOC-07`** | macOS Go `Security.framework` advisory | Informational reminder that Go child binaries on macOS ignore `SSL_CERT_FILE` (see Section 3.4). |
| **`DOC-08`** | SQLite index error (`index.db`) | Delete `.mockforge/index.db*` and restart MockForge—it rebuilds automatically from `.mockforge/cassettes/`. |
| **`DOC-09`** | Unredacted secret warning in cassettes | A cassette has `scrubbed: false` or high-entropy values; re-record cleanly or scrub before committing to Git. |
| **`DOC-10`** | Webhook / chaos config error | Check `webhooks.target_base_url` syntax and ensure `${MOCKFORGE_*_WEBHOOK_SECRET}` env vars are set in `.env` / shell. |
| **`DOC-11`** | AI synthesis key / connectivity error | Ensure `GEMINI_API_KEY`, `ANTHROPIC_API_KEY`, or `OPENAI_API_KEY` matches `synthesis.provider` and is exported. |

---

## 3. Runtime-Specific TLS & Proxy Issues

### 3.1 Node.js (`https`, `axios`, `undici`, native `fetch`)

* **Error: `UNABLE_TO_VERIFY_LEAF_SIGNATURE` or `SELF_SIGNED_CERT_IN_CHAIN`**
  * **Cause**: The process was launched directly instead of via `mockforge wrap -- <cmd>`, so `NODE_EXTRA_CA_CERTS` is missing.
  * **Fix**: Always start your dev server through `mockforge wrap -- npm run dev`.
* **Symptom: Node `https` / `axios` works, but native `fetch(...)` bypasses MockForge completely**
  * **Cause**: Node.js built-in `fetch` uses `undici`, which historically ignores `HTTPS_PROXY` unless proxy env support is enabled.
  * **Fix**: Ensure you are on Node `22.21+` / `24+` (where `mockforge wrap` injects `NODE_USE_ENV_PROXY=1`), or pass `--use-env-proxy` if your Node version requires the CLI flag.

### 3.2 Python (`requests`, `httpx`, `urllib`, `aiohttp`)

* **Error: `SSLCertVerificationError` on allowlisted OR passthrough domains**
  * **Cause**: `requests` reads `REQUESTS_CA_BUNDLE`, while `httpx` and `ssl` read `SSL_CERT_FILE`. If either variable points only to `ca.crt` (instead of `ca-bundle.pem`), public domains fail verification.
  * **Fix**: Use `mockforge wrap` (which sets both to `ca-bundle.pem`), and run `mockforge doctor` to verify `DOC-03` is green.
* **Symptom: `aiohttp` ignores proxy**
  * **Cause**: `aiohttp.ClientSession()` disables environment proxy reading unless `trust_env=True` is set in the client.

### 3.3 `curl` (macOS & Windows)

* **Error: `curl: (60) SSL certificate problem: unable to get local issuer certificate`**
  * **Cause**: On macOS, some `curl` builds linked against LibreSSL/SecureTransport may ignore `SSL_CERT_FILE` depending on OS version.
  * **Fix**: Test with Homebrew OpenSSL `curl` or verify via `--cacert ~/.config/mockforge/ca-bundle.pem` (or `~/Library/Application Support/mockforge/ca-bundle.pem` depending on config dir) when debugging outside `wrap`.

### 3.4 Go Client Applications (`net/http`)

* **Error on macOS: `x509: certificate signed by unknown authority` inside a wrapped Go app**
  * **Cause**: On macOS, Go's `crypto/x509` queries Apple's `Security.framework` keychain rather than `SSL_CERT_FILE`, so scoped env vars cannot add a Root CA to Go binaries on macOS without OS keychain trust.
  * **Workaround Options**:
    1. Run Go HTTP integration tests on Linux/Windows where `SSL_CERT_FILE` is honored, or
    2. Explicitly load `ca.crt` inside a dev-only test harness `http.Transport.TLSClientConfig.RootCAs` if you prefer not to trust the Root CA in macOS Keychain.

---

## 4. Matching, Streaming & Passthrough Issues

### 4.1 Certificate-Pinned Apps Break Under `wrap`
* **Symptom**: A desktop SDK or mobile/auth tool fails TLS handshake immediately after connecting through MockForge.
* **Fix**: Remove its hostname from `proxy.allowlist` in `mockforge.yaml`. Non-allowlisted domains pass through at the raw TCP layer untouched.

### 4.2 Unexpected `502` Cache Misses in `replay` Mode
* **Symptom**: You recorded an endpoint, switched to `replay`, and subsequent calls return `502 MockForge Unrecorded Miss`.
* **Cause**: A dynamic request field (e.g., `trace_id`, `client_ts`, or custom header) is changing every run and wasn't stripped before hashing.
* **Fix**: Read the `502` diagnostic diff in the response/TUI, then add the volatile header to `matching.ignore_headers` or the volatile JSON key to `matching.ignore_json_fields` in `mockforge.yaml` and re-record once.

### 4.3 SSE Token Streaming Appears Buffered
* **Symptom**: LLM tokens appear all at once instead of streaming word by word.
* **Checks**:
  1. Ensure `--fast-stream` is not active if you want realistic `delta_ms` pacing.
  2. Verify the recorded cassette has `streaming: true` and `Content-Type: text/event-stream`.
  3. Confirm your frontend/reverse proxy (e.g., Vite/Next.js dev proxy) isn't buffering upstream responses.

---

## 5. Webhooks, `verify` & Synthesis Issues

* **Local Webhooks Never Reach `localhost:3000`**
  * Check `webhooks.target_base_url` in `mockforge.yaml` matches the exact port your app listens on.
  * Confirm your local webhook route is running; check MockForge logs/TUI for `WEBHOOK_FAILED` status codes.
* **Webhook Signature Verification Fails (`401` / `403` from Your App)**
  * Ensure your app's test webhook secret matches the value exported in `.env` (`MOCKFORGE_RAZORPAY_WEBHOOK_SECRET`, `MOCKFORGE_STRIPE_WEBHOOK_SECRET`, etc.).
  * For **Stripe**, ensure your machine clock isn't skewed by more than 5 minutes (Stripe checks timestamp tolerance on `t=`).
* **`mockforge verify` Returns `401 Unauthorized` or `ERROR: missing live credential`**
  * Saved cassettes store `{{REDACTED_BEARER}}` / `{{REDACTED_API_KEY}}` placeholders. Export your live key in `.env`/shell (`OPENAI_API_KEY`, `STRIPE_SECRET_KEY`, `RAZORPAY_KEY_ID` + `RAZORPAY_KEY_SECRET`, `GEMINI_API_KEY`, `ANTHROPIC_API_KEY`, `MOCKFORGE_VERIFY_BEARER`, or configure `verify.credentials` in `mockforge.yaml`) before running `mockforge verify`.
* **`mockforge verify` Skips `POST` / `DELETE` Endpoints**
  * By design, `verify` skips non-idempotent mutating endpoints unless listed in `verify.safe_routes` or `--allow-mutating` is passed, preventing accidental live charges or SMS sends.
* **`mockforge doctor --check-llm` Fails Inside `mockforge wrap`**
  * Both `synth/` and `doctor --check-llm` use `Proxy: nil` to bypass MockForge's proxy; verify your `GEMINI_API_KEY` / `ANTHROPIC_API_KEY` / `OPENAI_API_KEY` is valid and outbound HTTPS is reachable.

---

## 6. macOS & Windows Quick Fixes

* **Find what is using port `8899`**:
  * macOS: `lsof -nP -iTCP:8899 -sTCP:LISTEN`
  * Windows (PowerShell): `Get-NetTCPConnection -LocalPort 8899` or `netstat -ano | findstr :8899`
* **Windows `ca-bundle.pem` / Firewall Prompt**:
  * On first run, Windows Defender Firewall may prompt for `127.0.0.1` loopback listening—allow Private network access, or run `mockforge doctor` to confirm `DOC-01`–`DOC-05` are green.
* **TUI / Terminal Left in Raw Mode After Abnormal Exit**:
  * MockForge automatically restores cursor and alternate screen on exit or panic; if an external `kill -9` leaves your terminal garbled, run `reset` (macOS/Linux) or `cls` (Windows).
  * In CI/non-TTY pipes or when you want plain logs, pass `--no-tui`.
* **Orphan Dev Server Still Running After Exit**:
  * Always let `mockforge wrap` exit cleanly on `Ctrl+C` (`SIGINT`) rather than `kill -9` so it can terminate the child process group.
* **Corrupted SQLite Index (`SQLITE_CORRUPT` / `SQLITE_BUSY`)**:
  * Close all running `mockforge` instances, delete `.mockforge/index.db*`, and restart—MockForge automatically rebuilds `index.db` from `.mockforge/cassettes/`.
