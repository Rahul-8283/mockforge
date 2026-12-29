export type DispositionKind =
  | "REPLAYED"
  | "RECORDED"
  | "AI-SYNTH"
  | "CHAOS"
  | "WEBHOOK"
  | "PASSTHROUGH"
  | "ERR";

const GEMINI_STREAM_PATH = "/v1beta/models/gemini-2.5-flash:streamGenerateContent";

export const LINKS = {
  repo: "https://github.com/Rahul-8283/mockforge",
  github: "https://github.com/Rahul-8283",
  linkedin: "https://www.linkedin.com/in/rahul-ls",
  release: "https://github.com/Rahul-8283/mockforge/releases/tag/v1.0.0",
  docs: {
    architecture:
      "https://github.com/Rahul-8283/mockforge/blob/main/docs/architecture.md",
    cassettes:
      "https://github.com/Rahul-8283/mockforge/blob/main/docs/cassette-format.md",
    troubleshooting:
      "https://github.com/Rahul-8283/mockforge/blob/main/docs/troubleshooting.md",
  },
  version: "v1.0.0",
} as const;

export const INSTALL_QUICK_CMD =
  "go install github.com/Rahul-8283/mockforge/cmd/mockforge@v1.0.0";

export interface TuiSampleEvent {
  id: string;
  disposition: DispositionKind;
  status: number;
  latency: string;
  method: string;
  host: string;
  path: string;
  fp: string;
  reqHeaders: string;
  respHeaders: string;
  body: string;
  sse?: { delta: string; data: string }[];
}

export const TUI_SAMPLE_EVENTS: TuiSampleEvent[] = [
  {
    id: "ev-1",
    disposition: "REPLAYED",
    status: 200,
    latency: "0ms",
    method: "GET",
    host: "jsonplaceholder.typicode.com",
    path: "/todos/1",
    fp: "405af9da9dfb",
    reqHeaders: 'Accept="*/*" User-Agent="curl/8.14.1"',
    respHeaders:
      'Content-Type="application/json; charset=utf-8" Report-To="...s={{REDACTED_HIGH_ENTROPY}}" Server="cloudflare"',
    body: `{
  "completed": false,
  "id": 1,
  "title": "delectus aut autem",
  "userId": 1
}`,
  },
  {
    id: "ev-2",
    disposition: "RECORDED",
    status: 200,
    latency: "1042ms",
    method: "GET",
    host: "jsonplaceholder.typicode.com",
    path: "/todos/1",
    fp: "405af9da9dfb",
    reqHeaders: 'Accept="*/*" User-Agent="curl/8.14.1"',
    respHeaders:
      'Content-Type="application/json; charset=utf-8" Cf-Cache-Status="HIT" Report-To="...s={{REDACTED_HIGH_ENTROPY}}"',
    body: `{
  "completed": false,
  "id": 1,
  "title": "delectus aut autem",
  "userId": 1
}`,
  },
  {
    id: "ev-3",
    disposition: "AI-SYNTH",
    status: 201,
    latency: "412ms",
    method: "POST",
    host: "api.razorpay.com",
    path: "/v1/refunds",
    fp: "a41c902e77bc",
    reqHeaders: 'Authorization="{{REDACTED_BEARER}}" Content-Type="application/json"',
    respHeaders: 'Content-Type="application/json" X-MockForge-Source="synthesized"',
    body: `{
  "id": "rfnd_9102",
  "entity": "refund",
  "payment_id": "pay_4410",
  "amount": 50000,
  "currency": "INR",
  "status": "processed"
}`,
  },
  {
    id: "ev-4",
    disposition: "REPLAYED",
    status: 200,
    latency: "1ms",
    method: "POST",
    host: "generativelanguage.googleapis.com",
    path: `${GEMINI_STREAM_PATH}?alt=sse`,
    fp: "9f4e2c1a7b30",
    reqHeaders: 'x-goog-api-key="{{REDACTED_API_KEY}}" Content-Type="application/json"',
    respHeaders: 'Content-Type="text/event-stream" Cache-Control="no-cache"',
    body: "",
    sse: [
      { delta: "+48ms", data: 'data: {"candidates":[{"content":{"parts":[{"text":"Hello"}],"role":"model"}}]}' },
      { delta: "+22ms", data: 'data: {"candidates":[{"content":{"parts":[{"text":" world!"}],"role":"model"}}]}' },
      { delta: "+14ms", data: 'data: {"candidates":[{"finishReason":"STOP"}]}' },
    ],
  },
  {
    id: "ev-5",
    disposition: "CHAOS",
    status: 429,
    latency: "0ms",
    method: "POST",
    host: "api.razorpay.com",
    path: "/v1/orders/order_9812/capture",
    fp: "7c1d44a9e3b2",
    reqHeaders: 'Authorization="{{REDACTED_BEARER}}" Content-Type="application/json"',
    respHeaders: 'Retry-After="1" Content-Type="application/json"',
    body: `{
  "error": {
    "code": "RATE_LIMIT_ERROR",
    "description": "chaos rule capture-rate-limit (attempt 1/2)"
  }
}`,
  },
  {
    id: "ev-6",
    disposition: "WEBHOOK",
    status: 200,
    latency: "3ms",
    method: "POST",
    host: "127.0.0.1:8000",
    path: "/webhooks/razorpay",
    fp: "wh_evt_8821",
    reqHeaders: 'X-Razorpay-Signature="hmac_sha256_verified" Content-Type="application/json"',
    respHeaders: 'Content-Type="application/json"',
    body: `{
  "event": "payment.captured",
  "payload": {
    "entity": {
      "id": "order_9812",
      "status": "captured"
    }
  }
}`,
  },
];

export interface ChaosSampleRule {
  name: string;
  match: string;
  fault: string;
  enabled: boolean;
}

export const INITIAL_CHAOS_RULES: ChaosSampleRule[] = [
  {
    name: "capture-rate-limit",
    match: "POST /v1/orders/:id/capture",
    fault: "429 × 2 attempts (Retry-After: 1)",
    enabled: true,
  },
  {
    name: "gemini-mid-stream-drop",
    match: `POST ${GEMINI_STREAM_PATH}`,
    fault: "sse_drop_at_chunk: 40 (RST_STREAM)",
    enabled: false,
  },
  {
    name: "slow-checkout-latency",
    match: "POST /v1/orders",
    fault: "latency_ms: 1500, jitter_ms: 300",
    enabled: false,
  },
];

export const APP_LOG_LINES = [
  "INFO:     Uvicorn running on http://127.0.0.1:8000 (Press CTRL+C to quit)",
  "INFO:     Started reloader process [41928] using WatchFiles",
  "INFO:     Application startup complete.",
  'INFO:     127.0.0.1:54102 - "POST /checkout HTTP/1.1" 200 OK',
  'INFO:     127.0.0.1:54118 - "POST /webhooks/razorpay HTTP/1.1" 200 OK (HMAC valid)',
  'INFO:     127.0.0.1:54120 - "POST /chat HTTP/1.1" 200 OK (SSE streamed)',
];

export const BENCHMARK_METRICS = [
  { label: "HTTP/2 replay · P95", observed: "60 µs" },
  { label: "HTTP/1.1 replay · P95", observed: "81.5 µs" },
  { label: "First SSE chunk overhead", observed: "98 µs" },
  { label: "Index rebuild · 1,000 cassettes", observed: "70.8 ms" },
  { label: "Cached certificate lookup", observed: "164 ns" },
  { label: "New certificate signing", observed: "188.8 µs" },
] as const;
