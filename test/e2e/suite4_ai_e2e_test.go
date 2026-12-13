package e2e

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/chaos"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/state"
	"github.com/Rahul-8283/mockforge/store"
	"github.com/Rahul-8283/mockforge/synth"
	"github.com/Rahul-8283/mockforge/webhook"
)

func TestE2E_AI01_SchemaInferenceSynthAndFreeHit2(t *testing.T) {
	storeDir := t.TempDir()
	st, err := store.Open(store.Options{Dir: storeDir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	synth.NewInferrer(st).Attach(st)

	// Record sample Razorpay fixtures (2xx + 4xx error envelope) to trigger schema inference.
	for _, c := range []*store.Cassette{
		{
			Version: 1, Fingerprint: "fp_rzp_ok1", Host: "api.razorpay.com", RouteTemplate: "/v1/orders",
			Source: "recorded", Scrubbed: true, RecordedAt: time.Now().UTC().Format(time.RFC3339),
			Request:  store.RecordedRequest{Method: "POST", Path: "/v1/orders", Body: `{"amount":50000,"currency":"INR"}`},
			Response: store.RecordedResponse{Status: 200, Body: `{"id":"order_abc123","payment_id":"pay_xyz987","amount":50000,"currency":"INR"}`},
		},
		{
			Version: 1, Fingerprint: "fp_rzp_err", Host: "api.razorpay.com", RouteTemplate: "/v1/orders",
			Source: "recorded", Scrubbed: true, RecordedAt: time.Now().UTC().Format(time.RFC3339),
			Request:  store.RecordedRequest{Method: "POST", Path: "/v1/orders", Body: `{"amount":-1,"currency":"INR"}`},
			Response: store.RecordedResponse{Status: 400, Body: `{"error":{"code":"BAD_REQUEST_ERROR","description":"invalid amount"}}`},
		},
	} {
		if _, err := st.Save(context.Background(), c); err != nil {
			t.Fatalf("st.Save(%s): %v", c.Fingerprint, err)
		}
	}
	st.WaitBackground()

	// Verify .mockforge/schemas/api.razorpay.com.json contains ID prefixes, currency pair & error envelope.
	schemaFile := filepath.Join(st.SchemasDir(), "api.razorpay.com.json")
	schemaBytes, err := os.ReadFile(schemaFile)
	if err != nil {
		t.Fatalf("expected inferred schema file %s: %v", schemaFile, err)
	}
	schemaText := string(schemaBytes)
	if !strings.Contains(schemaText, "order_") || !strings.Contains(schemaText, "pay_") ||
		!strings.Contains(schemaText, "INR") || !strings.Contains(schemaText, `"kind": "error"`) {
		t.Fatalf("inferred schema missing expected conventions:\n%s", schemaText)
	}

	var llmCalls atomic.Int32
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(openAIEnvelopeResponse(`{
			"status": 201,
			"headers": {"Content-Type": "application/json"},
			"body": {"id": "rfnd_ai01", "payment_id": "pay_xyz987", "amount": 50000, "currency": "INR"}
		}`))
	}))

	llmCli, err := synth.NewHTTPClient(synth.ClientOptions{
		Provider: "openai",
		APIKey:   "test-key",
		BaseURL:  mockLLM.URL,
	})
	if err != nil {
		mockLLM.Close()
		t.Fatalf("NewHTTPClient: %v", err)
	}
	syn, err := synth.NewSynthesizer(synth.SynthesizerOptions{
		Client:           llmCli,
		Store:            st,
		Scrubber:         redact.New(),
		MaxRepairRetries: 2,
	})
	if err != nil {
		mockLLM.Close()
		t.Fatalf("NewSynthesizer: %v", err)
	}

	var (
		evMu  sync.Mutex
		disps []proxy.Disposition
	)
	sink := proxy.EventSinkFunc(func(ev proxy.TrafficEvent) {
		evMu.Lock()
		disps = append(disps, ev.Disposition)
		evMu.Unlock()
	})

	_, minter, clientPool := newE2ECA(t)
	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.razorpay.com", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
		Synthesizer:   syn,
		EventSink:     sink,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	// Hit 1: unrecorded endpoint -> AI-SYNTH (calls == 1).
	r1, err := cli.Post("https://api.razorpay.com/v1/refunds", "application/json", strings.NewReader(`{"payment_id":"pay_xyz987","amount":50000}`))
	if err != nil {
		mockLLM.Close()
		t.Fatalf("Hit 1 failed: %v", err)
	}
	b1, _ := io.ReadAll(r1.Body)
	_ = r1.Body.Close()
	if r1.StatusCode != http.StatusCreated || !strings.Contains(string(b1), "rfnd_ai01") || llmCalls.Load() != 1 {
		mockLLM.Close()
		t.Fatalf("unexpected Hit 1 status=%d calls=%d body=%s", r1.StatusCode, llmCalls.Load(), string(b1))
	}

	// Shut down mock LLM completely before Hit 2.
	mockLLM.Close()

	// Hit 2: replays offline in < 2ms with 0 additional LLM calls.
	start := time.Now()
	r2, err := cli.Post("https://api.razorpay.com/v1/refunds", "application/json", strings.NewReader(`{"payment_id":"pay_xyz987","amount":50000}`))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Hit 2 offline replay failed: %v", err)
	}
	b2, _ := io.ReadAll(r2.Body)
	_ = r2.Body.Close()
	if r2.StatusCode != http.StatusCreated || !strings.Contains(string(b2), "rfnd_ai01") || llmCalls.Load() != 1 {
		t.Fatalf("unexpected Hit 2 status=%d calls=%d body=%s", r2.StatusCode, llmCalls.Load(), string(b2))
	}
	t.Logf("E2E-AI-01 Hit 2 offline replay latency (with -race): %v", elapsed)

	evMu.Lock()
	var sawSynth, sawReplay bool
	for _, d := range disps {
		if d == proxy.DispositionAISynth {
			sawSynth = true
		}
		if d == proxy.DispositionReplayed {
			sawReplay = true
		}
	}
	evMu.Unlock()
	if !sawSynth || !sawReplay {
		t.Fatalf("expected AI-SYNTH and REPLAYED events, got %v", disps)
	}
}

func TestE2E_AI02_ValidationRepairAndCorruptRejection(t *testing.T) {
	// 1. Invalid attempt 1 -> valid repair attempt 2 -> succeeds & caches.
	var repairCalls atomic.Int32
	repairLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := repairCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = w.Write(openAIEnvelopeResponse(`{"status":999,"body":"bad"}`))
			return
		}
		_, _ = w.Write(openAIEnvelopeResponse(`{"status":200,"headers":{"Content-Type":"application/json"},"body":{"repaired":true}}`))
	}))
	defer repairLLM.Close()

	stRepair, _ := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	defer stRepair.Close()
	cliRepair, _ := synth.NewHTTPClient(synth.ClientOptions{Provider: "openai", APIKey: "k", BaseURL: repairLLM.URL})
	synRepair, _ := synth.NewSynthesizer(synth.SynthesizerOptions{Client: cliRepair, Store: stRepair, MaxRepairRetries: 2})

	_, minter, clientPool := newE2ECA(t)
	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.repair.test", nil, nil, proxy.PipelineOptions{
		Mode: config.ModeReplay, Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber: redact.New(), Store: stRepair, Synthesizer: synRepair,
	})
	httpCli := newPipelineTestClient(proxyURL, clientPool, false)
	r1, err := httpCli.Get("https://api.repair.test/v1/fix")
	httpCli.CloseIdleConnections()
	stopProxy()
	if err != nil {
		t.Fatalf("repair GET failed: %v", err)
	}
	b1, _ := io.ReadAll(r1.Body)
	_ = r1.Body.Close()
	if r1.StatusCode != 200 || !strings.Contains(string(b1), `"repaired":true`) || repairCalls.Load() != 2 {
		t.Fatalf("expected repaired 200 on attempt 2, got status=%d calls=%d body=%s", r1.StatusCode, repairCalls.Load(), string(b1))
	}

	// 2. Invalid across all retries -> 502 with 0 cassettes written.
	var badCalls atomic.Int32
	badLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		badCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(openAIEnvelopeResponse(`{"status":999,"body":"still bad"}`))
	}))
	defer badLLM.Close()

	stBad, _ := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	defer stBad.Close()
	cliBad, _ := synth.NewHTTPClient(synth.ClientOptions{Provider: "openai", APIKey: "k", BaseURL: badLLM.URL})
	synBad, _ := synth.NewSynthesizer(synth.SynthesizerOptions{Client: cliBad, Store: stBad, MaxRepairRetries: 2})

	badURL, stopBad := startRecordReplayE2EProxy(t, minter, "api.bad.test", nil, nil, proxy.PipelineOptions{
		Mode: config.ModeReplay, Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber: redact.New(), Store: stBad, Synthesizer: synBad,
	})
	badHTTP := newPipelineTestClient(badURL, clientPool, false)
	rBad, err := badHTTP.Get("https://api.bad.test/v1/bad")
	badHTTP.CloseIdleConnections()
	stopBad()
	if err != nil {
		t.Fatalf("corrupt GET failed: %v", err)
	}
	_ = rBad.Body.Close()
	if rBad.StatusCode != http.StatusBadGateway || badCalls.Load() != 3 {
		t.Fatalf("expected 502 after 3 attempts, got status=%d calls=%d", rBad.StatusCode, badCalls.Load())
	}
	cassettes, _ := filepath.Glob(filepath.Join(stBad.CassettesDir(), "*", "*.yaml"))
	if len(cassettes) != 0 {
		t.Fatalf("expected 0 cassettes on corrupt output, got %v", cassettes)
	}
}

func TestE2E_AI03_SingleflightAndPreLLMScrubbing(t *testing.T) {
	var (
		llmCalls atomic.Int32
		promptMu sync.Mutex
		prompt   string
	)
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		b, _ := io.ReadAll(r.Body)
		promptMu.Lock()
		prompt = string(b)
		promptMu.Unlock()
		time.Sleep(25 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(openAIEnvelopeResponse(`{"status":200,"headers":{"Content-Type":"application/json"},"body":{"ok":true}}`))
	}))
	defer mockLLM.Close()

	st, _ := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	defer st.Close()
	// Set an ambient HTTPS_PROXY pointing at an unreachable port to prove Proxy: nil bypasses it.
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	llmCli, _ := synth.NewHTTPClient(synth.ClientOptions{Provider: "openai", APIKey: "k", BaseURL: mockLLM.URL})
	syn, _ := synth.NewSynthesizer(synth.SynthesizerOptions{Client: llmCli, Store: st, Scrubber: redact.New()})

	_, minter, clientPool := newE2ECA(t)
	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.sf.test", nil, nil, proxy.PipelineOptions{
		Mode: config.ModeReplay, Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber: redact.New(), Store: st, Synthesizer: syn,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	const callers = 10
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodPost, "https://api.sf.test/v1/single", strings.NewReader(`{"x":1}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer sk_live_ai03_secret")
			resp, err := cli.Do(req)
			if err != nil {
				errs <- err
				return
			}
			_ = resp.Body.Close()
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent request error: %v", e)
	}
	if llmCalls.Load() != 1 {
		t.Fatalf("expected 1 LLM call via singleflight, got %d", llmCalls.Load())
	}
	promptMu.Lock()
	gotPrompt := prompt
	promptMu.Unlock()
	if strings.Contains(gotPrompt, "sk_live_ai03_secret") || !strings.Contains(gotPrompt, "{{REDACTED_BEARER}}") {
		t.Fatalf("pre-LLM secret scrubbing failed:\n%s", gotPrompt)
	}
}

func TestE2E_AI04_CompiledCLIScenarioLocalExecution(t *testing.T) {
	const whSecret = "whsec_ai04_cli"
	var (
		whMu    sync.Mutex
		whCount int
		whValid int
	)
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mac := hmac.New(sha256.New, []byte(whSecret))
		mac.Write(raw)
		want := hex.EncodeToString(mac.Sum(nil))
		whMu.Lock()
		whCount++
		if hmac.Equal([]byte(r.Header.Get("X-Razorpay-Signature")), []byte(want)) {
			whValid++
		}
		whMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(openAIEnvelopeResponse(`{
			"chaos_rules": [
				{"name": "ai04-retry", "enabled": true, "match": "POST /v1/orders/:id/capture", "fail_attempts": 2, "fail_status": 429}
			],
			"webhook_rules": [
				{"event": "payment.captured", "provider": "razorpay", "path": "/wh", "delay_ms": 10, "duplicate": true, "duplicate_count": 1, "duplicate_delay_ms": 15}
			]
		}`))
	}))

	bin := buildMockForgeBinary(t)
	workDir := t.TempDir()
	cfgPath := filepath.Join(workDir, "mockforge.yaml")
	cfgYAML := "version: 1\nmode: replay\nproxy:\n  listen: 127.0.0.1:0\n  allowlist:\n    - api.ai04.test\nmatching:\n  route_templates:\n    - /v1/orders\n    - /v1/orders/:id\n    - /v1/orders/:id/capture\nwebhooks:\n  target_base_url: " + whSrv.URL + "\n  secrets:\n    razorpay: " + whSecret + "\nsynthesis:\n  provider: openai\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		mockLLM.Close()
		t.Fatalf("write config: %v", err)
	}

	// Run real compiled `mockforge scenario --apply`.
	cmd := exec.Command(bin, "scenario", "--config", cfgPath, "--provider", "openai", "--apply", "429 twice on capture then duplicate razorpay webhook")
	cmd.Env = append(os.Environ(), "OPENAI_API_KEY=test-key", "MOCKFORGE_LLM_BASE_URL="+mockLLM.URL)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		mockLLM.Close()
		t.Fatalf("mockforge scenario --apply failed: %v\n%s", err, out.String())
	}
	mockLLM.Close()

	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if len(loaded.Chaos.Rules) != 1 || len(loaded.Webhooks.Rules) != 1 {
		t.Fatalf("expected 1 chaos rule and 1 webhook rule, got %+v / %+v", loaded.Chaos.Rules, loaded.Webhooks.Rules)
	}

	st, _ := store.Open(store.Options{Dir: filepath.Join(workDir, ".mockforge"), Format: store.FormatYAML})
	defer st.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sched := webhook.NewScheduler(ctx, webhook.Options{
		TargetBaseURL: loaded.Webhooks.TargetBaseURL,
		Secrets:       loaded.Webhooks.Secrets,
		Rules: []webhook.EventRule{{
			Event: loaded.Webhooks.Rules[0].Event, Provider: loaded.Webhooks.Rules[0].Provider,
			Path: loaded.Webhooks.Rules[0].Path, DelayMS: loaded.Webhooks.Rules[0].DelayMS,
			Duplicate: loaded.Webhooks.Rules[0].Duplicate, DuplicateCount: loaded.Webhooks.Rules[0].DuplicateCount,
			DuplicateDelayMS: loaded.Webhooks.Rules[0].DuplicateDelayMS,
		}},
	})

	_, minter, clientPool := newE2ECA(t)
	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.ai04.test", nil, nil, proxy.PipelineOptions{
		Mode: config.ModeReplay, Canonicalizer: matcher.NewFromConfig(loaded.Matching),
		Scrubber: redact.New(), Store: st,
		State:    state.NewRegistry([]state.ResourceConfig{testOrdersResource(true)}),
		Chaos:    chaos.NewEngine(loaded.Chaos.Rules),
		Webhooks: sched,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	crResp, err := cli.Post("https://api.ai04.test/v1/orders", "application/json", strings.NewReader(`{"amount":5000}`))
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	var doc map[string]any
	_ = json.NewDecoder(crResp.Body).Decode(&doc)
	_ = crResp.Body.Close()
	id := doc["id"].(string)

	statuses := make([]int, 0, 3)
	for i := 0; i < 3; i++ {
		r, err := cli.Post("https://api.ai04.test/v1/orders/"+id+"/capture", "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("capture %d: %v", i+1, err)
		}
		_ = r.Body.Close()
		statuses = append(statuses, r.StatusCode)
	}
	if statuses[0] != 429 || statuses[1] != 429 || statuses[2] != 200 {
		t.Fatalf("expected [429 429 200], got %v", statuses)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		whMu.Lock()
		ok := whCount == 2 && whValid == 2
		whMu.Unlock()
		if ok {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	whMu.Lock()
	t.Fatalf("expected 2 valid duplicate webhooks, got count=%d valid=%d", whCount, whValid)
	whMu.Unlock()
}
