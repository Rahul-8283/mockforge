# Cassette Format, Placeholders & Scenario Rule Reference

> Companion specification to [README.md](../README.md), [PRD.md](PRD.md), and [TRD.md](TRD.md).

This document defines the on-disk layout and schemas for **MockForge cassettes**, **redaction placeholders**, **inferred schemas**, and **chaos/webhook scenario rules**.

---

## 1. Local `.mockforge/` Directory Layout

```text
<project-root>/
├── mockforge.yaml                    # Proxy allowlist, matching rules, webhooks, chaos & AI config
└── .mockforge/
    ├── index.db                      # Gitignored pure-Go SQLite WAL lookup index (auto-rebuilt on clone)
    ├── tmp/                          # Gitignored atomic-write staging directory
    ├── schemas/                      # Git-committable inferred Draft 2020-12 JSON Schemas
    │   ├── api.openai.com.json
    │   └── api.razorpay.com.json
    └── cassettes/                    # Git-committable, secret-scrubbed YAML/JSON cassettes
        ├── api.openai.com/
        │   └── post_v1_chat_completions_9f4e2c1a.yaml
        ├── api.razorpay.com/
        │   ├── post_v1_orders_3b8a10f2.yaml
        │   └── post_v1_orders_id_capture_7c1d44a9.yaml
        └── api.twilio.com/
```

---

## 2. Cassette Schema Specification

Cassettes default to human-readable **YAML** (`storage.format: yaml`) and also support **JSON** (`storage.format: json`). Every cassette is scrubbed by `redact/` before hitting disk.

### 2.1 Top-Level Fields

| Field | Type | Description |
| :--- | :--- | :--- |
| `version` | `int` | Cassette format version (`1`). |
| `fingerprint` | `string` | 64-char lowercase SHA-256 canonical request fingerprint. |
| `host` | `string` | Normalized target hostname (e.g., `api.openai.com`). |
| `route_template` | `string` | Matched route template (`POST /v1/orders/:id`) or raw method + path. |
| `source` | `string` | `recorded` (captured from real upstream) or `synthesized` (generated once by AI + validated via `jsonschema/v6`). |
| `scrubbed` | `bool` | Always `true` for persisted cassettes; `mockforge doctor` warns if `false`. |
| `recorded_at` | `string` | RFC 3339 UTC timestamp of capture or synthesis. |

### 2.2 `request` Object

| Field | Type | Description |
| :--- | :--- | :--- |
| `method` | `string` | Uppercase HTTP method (`GET`, `POST`, `PUT`, `PATCH`, `DELETE`). |
| `path` | `string` | Request URL path at capture time. |
| `query` | `string` | Scrubbed, sorted raw query string (omitted if empty). |
| `headers` | `map[string]string` | Scrubbed request headers (volatile secrets replaced by placeholders). |
| `body` | `string` | Canonicalized/scrubbed UTF-8 or base64-encoded request body. |
| `body_encoding` | `string` | `utf8` (default/omitted) or `base64` (for binary payloads). |

### 2.3 `response` Object

| Field | Type | Description |
| :--- | :--- | :--- |
| `status` | `int` | HTTP response status code (e.g., `200`, `201`, `400`, `429`). |
| `headers` | `map[string]string` | Scrubbed response headers (stale `Content-Encoding` / `Content-Length` stripped after decompression). |
| `streaming` | `bool` | `true` for SSE (`text/event-stream`) or chunked streaming interactions. |
| `body` | `any` / `string` | Structured JSON object/array or string body when `streaming: false`. |
| `body_encoding` | `string` | `utf8` (default) or `base64` for binary/non-UTF-8 assets. |
| `chunks` | `[]SSEChunk` | Ordered chunk list when `streaming: true`. |
| `chunks[].delta_ms` | `int64` | Monotonic delay in milliseconds since the previous chunk was received. |
| `chunks[].data` | `string` | Exact scrubbed UTF-8 chunk payload (e.g., `data: {...}\n\n`). |

---

## 3. Annotated Cassette Examples

### 3.1 Standard REST JSON Cassette (Razorpay Order)

```yaml
version: 1
fingerprint: 3b8a10f2e8c91a4470e12d4b0f91a63e52c8910b7d1a4c2f9e01ab3328cd4190
host: api.razorpay.com
route_template: POST /v1/orders
source: recorded
scrubbed: true
recorded_at: 2026-12-04T09:55:00Z

request:
  method: POST
  path: /v1/orders
  headers:
    Authorization: "{{REDACTED_BEARER}}"
    Content-Type: application/json
  body: '{"amount":50000,"currency":"INR","receipt":"rcpt_demo_01"}'

response:
  status: 200
  headers:
    Content-Type: application/json
  streaming: false
  body: '{"id":"order_9812","entity":"order","amount":50000,"currency":"INR","receipt":"rcpt_demo_01","status":"created"}'
```

### 3.2 Streaming LLM SSE Cassette (OpenAI Chat Completions)

```yaml
version: 1
fingerprint: 9f4e2c1a7b309d4418e52a19bc34fe018723ab45cd67ef890123456789abcdef
host: api.openai.com
route_template: POST /v1/chat/completions
source: recorded
scrubbed: true
recorded_at: 2026-12-04T09:56:12Z

request:
  method: POST
  path: /v1/chat/completions
  headers:
    Authorization: "{{REDACTED_BEARER}}"
    Content-Type: application/json
  body: '{"messages":[{"content":"Say hello in two words","role":"user"}],"model":"gpt-4o-mini","stream":true}'

response:
  status: 200
  headers:
    Cache-Control: no-cache
    Content-Type: text/event-stream
  streaming: true
  chunks:
    - delta_ms: 48
      data: "data: {\"id\":\"chatcmpl-123\",\"choices\":[{\"delta\":{\"content\":\"Hello\"}}]}\n\n"
    - delta_ms: 22
      data: "data: {\"id\":\"chatcmpl-123\",\"choices\":[{\"delta\":{\"content\":\" world!\"}}]}\n\n"
    - delta_ms: 14
      data: "data: [DONE]\n\n"
```

### 3.3 AI-Synthesized Cassette (`source: synthesized`)

```yaml
version: 1
fingerprint: a41c902e77bc128900112233445566778899aabbccddeeff0011223344556677
host: api.razorpay.com
route_template: POST /v1/payments/:id/refund
source: synthesized
scrubbed: true
recorded_at: 2026-12-04T10:02:18Z

request:
  method: POST
  path: /v1/payments/pay_4410/refund
  headers:
    Authorization: "{{REDACTED_BEARER}}"
    Content-Type: application/json
  body: '{"amount":50000}'

response:
  status: 200
  headers:
    Content-Type: application/json
  streaming: false
  body: '{"id":"rfnd_9102","entity":"refund","payment_id":"pay_4410","amount":50000,"currency":"INR","status":"processed"}'
```

---

## 4. Redaction Placeholders Reference

| Placeholder | Triggered By | Notes |
| :--- | :--- | :--- |
| `{{REDACTED_BEARER}}` | `Authorization` / `Proxy-Authorization` headers | Re-hydrated transiently in memory during `mockforge verify`. |
| `{{REDACTED_API_KEY}}` | `X-Api-Key`, `Api-Key`, `X-Auth-Token` headers | Re-hydrated via `verify.credentials` or env vars during `verify`. |
| `{{REDACTED_COOKIE}}` | `Cookie` and `Set-Cookie` headers | Prevents session hijacking via shared cassettes. |
| `{{REDACTED_SIGNATURE}}` | `X-Razorpay-Signature`, `Stripe-Signature`, `X-Twilio-Signature` | Replaced on live recordings; regenerated dynamically by `webhook/` on simulated callbacks. |
| `{{REDACTED_OPENAI_KEY}}` | OpenAI keys (`sk-...`, `sk-proj-...`) | Scrubbed in headers, query params, and bodies. |
| `{{REDACTED_STRIPE_KEY}}` | Stripe keys (`sk_live_...`, `rk_live_...`, `whsec_...`) | Scrubbed in headers, query params, and bodies. |
| `{{REDACTED_RAZORPAY_KEY}}` | Razorpay keys (`rzp_live_...`, `rzp_test_...`) | Scrubbed in headers, query params, and bodies. |
| `{{REDACTED_GOOGLE_KEY}}` | Google API keys (`AIza...`) | Scrubbed in headers, query params, and bodies. |
| `{{REDACTED_SLACK_TOKEN}}` | Slack tokens (`xoxb-...`, `xoxp-...`, `xoxa-...`) | Scrubbed in headers, query params, and bodies. |
| `{{REDACTED_AWS_KEY}}` | AWS Access Key IDs (`AKIA...`, `ASIA...`) | Scrubbed in headers, query params, and bodies. |
| `{{REDACTED_JWT}}` | JSON Web Tokens (`eyJ...`) | Scrubbed in headers, query params, and bodies. |
| `{{REDACTED_SECRET}}` | JSON/query keys matching `secret`, `token`, `password`, `api_key`, `private_key`, `access_key`, `client_secret`, `webhook_secret` | Preserves JSON schema key structure. |
| `{{REDACTED_HIGH_ENTROPY}}` | Unrecognized strings (`len >= 20`) with Shannon entropy `>= 4.5` bits/char | Exempts UUIDs, ISO-8601 timestamps, URLs, and SHA-256 hashes. |

---

## 5. Chaos & Webhook Scenario Rule Reference (`mockforge.yaml`)

Rules under `chaos.rules` can be authored manually, generated by `mockforge scenario "<prompt>"`, or toggled live in the Phase 5 TUI.

| Field | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `name` | `string` | required | Unique rule identifier (also scopes retry attempt counters). |
| `enabled` | `bool` | `true` | Toggle fault rule active/inactive without deleting it. |
| `match` | `string` | required | Method + route pattern (e.g., `POST /v1/orders/:id/capture` or `POST /v1/chat/completions`). |
| `latency_ms` | `int` | `0` | Fixed artificial delay in milliseconds before response starts. |
| `jitter_ms` | `int` | `0` | Additional random latency range `0..jitter_ms`. |
| `fail_attempts` | `int` | `0` | Number of initial requests that return `fail_status` before succeeding normally. |
| `fail_status` | `int` | `503` | HTTP status code returned while `attempt <= fail_attempts` (or always if `fail_attempts` is unset with status override). |
| `fail_headers` | `map[string]string` | `{}` | Extra headers returned on forced failures (e.g., `Retry-After: "1"`). |
| `malformed_json` | `bool` | `false` | Truncates/corrupts JSON response payload to test client parser resilience. |
| `sse_drop_at_chunk` | `int` | `0` | Streams chunks `1..N` with `delta_ms` then aborts (`TCP RST` on HTTP/1.1 or `RST_STREAM` on HTTP/2). |
| `tcp_reset_mid_body` | `bool` | `false` | Sends partial body then resets/aborts the connection mid-response. |
| `counter_scope` | `string` | `route` | Retry attempt counter scope (`route`, `rule`, or `instance`). |

Async webhooks are configured under `webhooks.rules`:

| Field | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `event` | `string` | required | Lifecycle event name (e.g., `payment.captured`). |
| `provider` | `string` | required | Signature scheme: `razorpay`, `stripe`, `twilio`, or `generic`. |
| `path` | `string` | required | Local endpoint path appended to `webhooks.target_base_url` (e.g., `/webhooks/razorpay`). |
| `header_name` | `string` | provider default | Optional signature header override. |
| `delay_ms` | `int` | `0` | Delay in milliseconds before sending the async callback. |
| `jitter_ms` | `int` | `0` | Random jitter added to webhook delay. |
| `duplicate` | `bool` | `false` | Fires duplicate signed webhook deliveries (`duplicate_count` / `duplicate_delay_ms`). |

### Example Scenario Rules

```yaml
chaos:
  hot_reload: true
  rules:
    - name: checkout_rate_limit
      enabled: true
      match: POST /v1/orders/:id/capture
      fail_attempts: 2
      fail_status: 429
      fail_headers:
        Retry-After: "1"

    - name: llm_mid_stream_disconnect
      enabled: false
      match: POST /v1/chat/completions
      sse_drop_at_chunk: 40

webhooks:
  target_base_url: http://localhost:3000
  secrets:
    razorpay: ${MOCKFORGE_RAZORPAY_WEBHOOK_SECRET}
  rules:
    - event: payment.captured
      provider: razorpay
      path: /webhooks/razorpay
      delay_ms: 3000
      duplicate: true
      duplicate_count: 1
      duplicate_delay_ms: 150
```

---

## 6. Git Best Practices

* **Commit**: `mockforge.yaml`, `.mockforge/cassettes/**`, and `.mockforge/schemas/**`.
* **Never Commit**: `.env`, `*.key`, `ca.crt`, `.mockforge/index.db*`, `.mockforge/tmp/`.
* **Fresh Clone Workflow**: When a teammate runs `git clone` and starts `mockforge wrap` or `mockforge replay`, MockForge detects that `.mockforge/index.db` is missing and rebuilds it automatically from the committed YAML cassettes.
