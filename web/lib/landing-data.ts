export type DispositionKind =
  | "REPLAYED"
  | "RECORDED"
  | "AI-SYNTH"
  | "CHAOS"
  | "WEBHOOK"
  | "PASSTHROUGH"
  | "ERR";

export const LINKS = {
  repo: "https://github.com/Rahul-8283/mockforge",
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

export const RUNTIMES = [
  "Node.js",
  "Python (FastAPI / httpx / requests)",
  "Go net/http",
  "curl",
  "OpenAI SSE",
  "Razorpay",
  "Stripe",
  "Twilio",
] as const;

export interface ProblemItem {
  id: string;
  problem: string;
  pain: string;
  solution: string;
  badge: DispositionKind;
}

export const PROBLEM_ITEMS: ProblemItem[] = [
  {
    id: "burn",
    problem: "Paid API Burn & 429 Quotas",
    pain: "Every UI reload and CI run burns live LLM tokens, SMS credits, or sandbox rate limits.",
    solution:
      "Record real HTTPS calls once, then replay locally from SQLite at $0 cost with zero outbound dials.",
    badge: "REPLAYED",
  },
  {
    id: "offline",
    problem: "Flaky Wi-Fi & Sandbox Outages",
    pain: "A dropped VPN or third-party outage halts your entire local dev loop and test suite.",
    solution:
      "Commit scrubbed YAML cassettes to Git; clones auto-rebuild index.db and run 100% offline.",
    badge: "RECORDED",
  },
  {
    id: "edge",
    problem: "Hard-to-Reproduce Edge Cases",
    pain: "Triggering duplicate webhooks, 429 retry bursts, or mid-stream SSE drops live is nearly impossible.",
    solution:
      "Inject deterministic latency, retries, malformed JSON, TCP RST, and duplicate HMAC webhooks locally.",
    badge: "CHAOS",
  },
  {
    id: "rot",
    problem: "Hand-Written Mocks Silently Rot",
    pain: "Manual JSON fixtures drift from real headers, error envelopes, and updated API response types.",
    solution:
      "Infer Draft 2020-12 schemas automatically, synthesize misses once, and catch drift with verify --strict.",
    badge: "AI-SYNTH",
  },
];

export interface ComparisonRow {
  capability: string;
  sandboxes: string;
  handMocks: string;
  mockforge: string;
}

export const COMPARISON_ROWS: ComparisonRow[] = [
  {
    capability: "Zero app code changes",
    sandboxes: "Yes",
    handMocks: "Rarely",
    mockforge: "Yes",
  },
  {
    capability: "Offline < 2 ms replay",
    sandboxes: "No",
    handMocks: "Yes",
    mockforge: "Yes",
  },
  {
    capability: "SSE timing & mid-stream drops",
    sandboxes: "No",
    handMocks: "No",
    mockforge: "Yes",
  },
  {
    capability: "Stateful IDs & signed webhooks",
    sandboxes: "Slow / Flaky",
    handMocks: "Manual",
    mockforge: "Yes",
  },
  {
    capability: "Cache-once AI synthesis",
    sandboxes: "No",
    handMocks: "No",
    mockforge: "Yes",
  },
  {
    capability: "Live schema drift detection",
    sandboxes: "N/A",
    handMocks: "No",
    mockforge: "Yes",
  },
];

export interface PipelineStage {
  step: string;
  id: string;
  title: string;
  pkg: string;
  badge: DispositionKind;
  summary: string;
  command: string;
  highlights: string[];
}

export const PIPELINE_STAGES: PipelineStage[] = [
  {
    step: "01",
    id: "wrap",
    title: "Scope TLS & Wrap Process",
    pkg: "ca/ · app/",
    badge: "PASSTHROUGH",
    summary:
      "Generates a local ECDSA P-256 Root CA (0600 key) and merged ca-bundle.pem scoped strictly to your child process—never touching your OS keychain.",
    command: "mockforge wrap -- uvicorn main:app --reload",
    highlights: [
      "Injects HTTPS_PROXY, NODE_EXTRA_CA_CERTS, SSL_CERT_FILE, REQUESTS_CA_BUNDLE",
      "Allowlisted hosts terminate TLS via LRU-cached SNI leaf certs",
      "Non-allowlisted & pinned hosts pass through over raw TCP untouched",
    ],
  },
  {
    step: "02",
    id: "record",
    title: "Intercept, Normalize & Scrub",
    pkg: "proxy/ · matcher/ · redact/",
    badge: "RECORDED",
    summary:
      "Handles HTTP/1.1, multiplexed HTTP/2, and unbuffered 32 KiB SSE streams while normalizing volatile headers/JSON fields and scrubbing secrets in memory.",
    command: "mockforge record --allowlist api.openai.com,api.razorpay.com",
    highlights: [
      "6-stage canonicalization into deterministic SHA-256 fingerprints",
      "4-pass scrubber: headers, provider tokens, sensitive keys, Shannon entropy",
      "Decompresses gzip JSON to readable UTF-8 YAML before atomic disk writes",
    ],
  },
  {
    step: "03",
    id: "replay",
    title: "Sub-Millisecond Offline Replay",
    pkg: "store/",
    badge: "REPLAYED",
    summary:
      "Serves recorded or synthesized cassettes from a pure-Go SQLite WAL index (CGO_ENABLED=0) with exact SSE chunk delta_ms pacing or --fast-stream mode.",
    command: "mockforge --mode replay wrap -- pytest",
    highlights: [
      "60 µs HTTP/2 and 81.5 µs HTTP/1.1 P95 loopback overhead",
      "Auto-rebuilds .mockforge/index.db from Git-tracked YAML on fresh clone",
      "Strict miss diagnostics highlight the exact differing field on 502",
    ],
  },
  {
    step: "04",
    id: "chaos",
    title: "State, Webhooks & Chaos",
    pkg: "state/ · webhook/ · chaos/",
    badge: "CHAOS",
    summary:
      "Tracks resource lifecycles offline, fires direct HMAC-signed callbacks to localhost, and injects atomic fault rules hot-reloaded with zero restarts.",
    command: 'mockforge scenario "429 twice on capture, then duplicate webhook" --apply',
    highlights: [
      "Razorpay, Stripe (with timestamp), and Twilio HMAC signatures",
      "Duplicate, delayed, and out-of-order webhook delivery chaos",
      "HTTP/1.1 TCP RST and HTTP/2 RST_STREAM mid-SSE aborts",
    ],
  },
  {
    step: "05",
    id: "verify",
    title: "Synthesize & Verify Drift",
    pkg: "synth/ · verify/",
    badge: "AI-SYNTH",
    summary:
      "Synthesizes unrecorded misses once via Gemini, Claude, or OpenAI against inferred Draft 2020-12 schemas, and checks live API drift in CI.",
    command: "mockforge verify --host api.razorpay.com --strict --json",
    highlights: [
      "Proxy-bypassing LLM client (Proxy: nil) with pre-LLM secret scrubbing",
      "jsonschema/v6 validation gate with bounded repair retries & singleflight",
      "In-memory credential re-hydration for safe read-only drift checks",
    ],
  },
];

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
    host: "api.openai.com",
    path: "/v1/chat/completions",
    fp: "9f4e2c1a7b30",
    reqHeaders: 'Authorization="{{REDACTED_BEARER}}" Content-Type="application/json"',
    respHeaders: 'Content-Type="text/event-stream" Cache-Control="no-cache"',
    body: "",
    sse: [
      { delta: "+48ms", data: 'data: {"id":"chatcmpl-123","choices":[{"delta":{"content":"Hello"}}]}' },
      { delta: "+22ms", data: 'data: {"id":"chatcmpl-123","choices":[{"delta":{"content":" world!"}}]}' },
      { delta: "+14ms", data: "data: [DONE]" },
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
    name: "llm-mid-stream-drop",
    match: "POST /v1/chat/completions",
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

export interface FeatureCard {
  title: string;
  badge: DispositionKind;
  pkg: string;
  description: string;
  iconName:
    | "shield"
    | "lock"
    | "webhook"
    | "sparkles"
    | "activity"
    | "terminal";
}

export const FEATURE_CARDS: FeatureCard[] = [
  {
    title: "Scoped TLS MITM",
    badge: "PASSTHROUGH",
    pkg: "ca/ · proxy/",
    description:
      "Local ECDSA P-256 Root CA and merged ca-bundle.pem scoped strictly to your wrapped child process. Allowlisted hosts terminate HTTP/1.1, HTTP/2, and SSE; pinned hosts pass through over raw TCP.",
    iconName: "shield",
  },
  {
    title: "4-Pass Secret Scrubbing",
    badge: "RECORDED",
    pkg: "redact/ · store/",
    description:
      "Replaces auth headers, provider keys (OpenAI, Stripe, Razorpay, Google, Slack, AWS, JWT), sensitive JSON keys, and high-entropy tokens with typed placeholders before disk writes or LLM calls.",
    iconName: "lock",
  },
  {
    title: "State, Webhooks & Chaos",
    badge: "WEBHOOK",
    pkg: "state/ · webhook/ · chaos/",
    description:
      "Consistent offline order IDs and transitions, async HMAC-signed callbacks (Razorpay, Stripe, Twilio), duplicate/out-of-order delivery, 429 retry counters, SSE drops, and atomic YAML hot reload.",
    iconName: "webhook",
  },
  {
    title: "Cache-Once AI Synthesis",
    badge: "AI-SYNTH",
    pkg: "synth/",
    description:
      "Infers Draft 2020-12 schemas automatically. On cache misses, calls Gemini, Claude, or OpenAI once via Proxy: nil, validates with jsonschema/v6 + repair retries, then replays forever for $0.",
    iconName: "sparkles",
  },
  {
    title: "Live Schema Drift Verify",
    badge: "ERR",
    pkg: "verify/",
    description:
      "Probes recorded cassettes against live upstream APIs with in-memory credential re-hydration, mutating-route guards, AST type diffing, SQLite verify_runs history, and --strict CI exit codes.",
    iconName: "activity",
  },
  {
    title: "Single Static Binary & TUI",
    badge: "REPLAYED",
    pkg: "tui/ · doctor/",
    description:
      "CGO_ENABLED=0 binary for macOS and Windows (arm64/amd64) with Bubble Tea dashboard, cap-512 ring EventBus, App Logs multiplexing, live chaos toggles, one-key re-record, and 11-point doctor.",
    iconName: "terminal",
  },
];

export interface BenchmarkMetric {
  label: string;
  sublabel: string;
  observed: string;
  target: string;
  /** Visual percentage representing headroom relative to SLA target (lower latency = tighter bar). */
  usedPercent: number;
  speedupLabel: string;
}

export const BENCHMARK_METRICS: BenchmarkMetric[] = [
  {
    label: "HTTP/2 Offline Replay (P95)",
    sublabel: "1,000 loopback cached requests",
    observed: "60.0 µs",
    target: "< 2,000 µs",
    usedPercent: 3,
    speedupLabel: "33× faster than SLA",
  },
  {
    label: "HTTP/1.1 Offline Replay (P95)",
    sublabel: "1,000 loopback cached requests",
    observed: "81.5 µs",
    target: "< 2,000 µs",
    usedPercent: 4,
    speedupLabel: "24× faster than SLA",
  },
  {
    label: "Warm SNI Leaf Cert LRU Hit",
    sublabel: "In-memory golang-lru/v2 lookup",
    observed: "164 ns",
    target: "< 100 µs",
    usedPercent: 2,
    speedupLabel: "600× faster than SLA",
  },
  {
    label: "Cold ECDSA P-256 Leaf Mint",
    sublabel: "Singleflight-coalesced signing",
    observed: "188.8 µs",
    target: "< 5,000 µs",
    usedPercent: 4,
    speedupLabel: "26× faster than SLA",
  },
  {
    label: "SSE First-Chunk Flush Overhead",
    sublabel: "Upstream emit → client read",
    observed: "98.0 µs",
    target: "< 2,000 µs",
    usedPercent: 5,
    speedupLabel: "20× faster than SLA",
  },
  {
    label: "SQLite Index Rebuild",
    sublabel: "1,000 YAML cassettes (cold start)",
    observed: "70.8 ms",
    target: "< 500 ms",
    usedPercent: 14,
    speedupLabel: "7× faster than SLA",
  },
];
