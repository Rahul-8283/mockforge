# MockForge Test Fixtures

Sample secret-scrubbed YAML cassettes used for fixture validation, schema inspection, and documentation examples.

- `sample_razorpay_order.yaml` — Standard REST JSON request/response cassette (`POST /v1/orders`).
- `sample_openai_sse.yaml` — Timed SSE streaming cassette (`POST /v1/chat/completions`, `streaming: true`, `chunks[].delta_ms`).

All fixtures are validated automatically by `TestFixtures_ValidScrubbedCassettesAndSQLiteRoundTrip` in `test/e2e/fixtures_test.go`.
