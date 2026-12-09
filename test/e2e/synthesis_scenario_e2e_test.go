package e2e

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/chaos"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/state"
	"github.com/Rahul-8283/mockforge/store"
	"github.com/Rahul-8283/mockforge/synth"
	"github.com/Rahul-8283/mockforge/webhook"
	"gopkg.in/yaml.v3"
)

func openAIEnvelopeResponse(contentJSON string) []byte {
	resp := map[string]any{
		"choices": []map[string]any{
			{
				"message": map[string]any{
					"content": contentJSON,
				},
			},
		},
	}
	b, _ := json.Marshal(resp)
	return b
}

func TestE2E_Hit1SynthesizeHit2FreeOfflineReplay(t *testing.T) {
	var llmCalls atomic.Int32
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(openAIEnvelopeResponse(`{
			"status": 201,
			"headers": {"Content-Type": "application/json"},
			"body": {"id": "rfnd_e2e_001", "status": "processed", "amount": 5000}
		}`))
	}))
	defer mockLLM.Close()

	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	llmClient, err := synth.NewHTTPClient(synth.ClientOptions{
		Provider: "openai",
		APIKey:   "test-openai-key",
		BaseURL:  mockLLM.URL,
	})
	if err != nil {
		t.Fatalf("NewHTTPClient failed: %v", err)
	}
	synthesizer, err := synth.NewSynthesizer(synth.SynthesizerOptions{
		Client:           llmClient,
		Store:            st,
		Scrubber:         redact.New(),
		MaxRepairRetries: 2,
	})
	if err != nil {
		t.Fatalf("NewSynthesizer failed: %v", err)
	}

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.payments.local", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
		Synthesizer:   synthesizer,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	// Hit 1: unrecorded POST /v1/refunds -> synthesizes via mockLLM.
	req1, _ := http.NewRequest(http.MethodPost, "https://api.payments.local/v1/refunds", strings.NewReader(`{"payment_id":"pay_123","amount":5000}`))
	req1.Header.Set("Content-Type", "application/json")
	resp1, err := cli.Do(req1)
	if err != nil {
		t.Fatalf("Hit 1 failed: %v", err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if resp1.StatusCode != http.StatusCreated || !strings.Contains(string(body1), "rfnd_e2e_001") {
		t.Fatalf("unexpected Hit 1 response %d: %s", resp1.StatusCode, string(body1))
	}
	if llmCalls.Load() != 1 {
		t.Fatalf("expected mockLLM calls == 1 after Hit 1, got %d", llmCalls.Load())
	}

	// Verify cassette persisted on disk with source: synthesized.
	cassettes, err := filepath.Glob(filepath.Join(st.CassettesDir(), "*", "*.yaml"))
	if err != nil || len(cassettes) != 1 {
		t.Fatalf("expected 1 synthetic cassette on disk, got %v (err=%v)", cassettes, err)
	}
	rawYAML, err := os.ReadFile(cassettes[0])
	if err != nil {
		t.Fatalf("read cassette: %v", err)
	}
	if !strings.Contains(string(rawYAML), "source: synthesized") {
		t.Fatalf("expected source: synthesized in cassette YAML:\n%s", string(rawYAML))
	}

	// Stop mock LLM completely before Hit 2.
	mockLLM.Close()

	// Hit 2: replay locally from SQLite with zero LLM involvement.
	req2, _ := http.NewRequest(http.MethodPost, "https://api.payments.local/v1/refunds", strings.NewReader(`{"payment_id":"pay_123","amount":5000}`))
	req2.Header.Set("Content-Type", "application/json")
	start := time.Now()
	resp2, err := cli.Do(req2)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Hit 2 failed with LLM stopped: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusCreated || !strings.Contains(string(body2), "rfnd_e2e_001") {
		t.Fatalf("unexpected Hit 2 response %d: %s", resp2.StatusCode, string(body2))
	}
	if llmCalls.Load() != 1 {
		t.Fatalf("expected mockLLM calls to remain 1 on Hit 2, got %d", llmCalls.Load())
	}
	t.Logf("Hit 2 offline replay latency (with -race): %v", elapsed)
}

func TestE2E_PreLLMSecretScrubbing(t *testing.T) {
	var capturedBodyMu sync.Mutex
	var capturedBody string

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		capturedBodyMu.Lock()
		capturedBody = string(b)
		capturedBodyMu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(openAIEnvelopeResponse(`{
			"status": 200,
			"headers": {"Content-Type": "application/json"},
			"body": {"id": "ch_1", "paid": true}
		}`))
	}))
	defer mockLLM.Close()

	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	llmClient, err := synth.NewHTTPClient(synth.ClientOptions{
		Provider: "openai",
		APIKey:   "test-openai-key",
		BaseURL:  mockLLM.URL,
	})
	if err != nil {
		t.Fatalf("NewHTTPClient failed: %v", err)
	}
	synthesizer, err := synth.NewSynthesizer(synth.SynthesizerOptions{
		Client:   llmClient,
		Store:    st,
		Scrubber: redact.New(),
	})
	if err != nil {
		t.Fatalf("NewSynthesizer failed: %v", err)
	}

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.payments.local", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
		Synthesizer:   synthesizer,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	req, _ := http.NewRequest(http.MethodPost, "https://api.payments.local/v1/charges", strings.NewReader(`{"amount":1000,"api_key":"secret_xyz"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer sk_live_secret123")
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("POST /v1/charges failed: %v", err)
	}
	_ = resp.Body.Close()

	capturedBodyMu.Lock()
	prompt := capturedBody
	capturedBodyMu.Unlock()

	if strings.Contains(prompt, "sk_live_secret123") || strings.Contains(prompt, "secret_xyz") {
		t.Fatalf("live secret leaked into LLM prompt:\n%s", prompt)
	}
	if !strings.Contains(prompt, "{{REDACTED_BEARER}}") || !strings.Contains(prompt, "{{REDACTED_SECRET}}") {
		t.Fatalf("expected redaction placeholders in LLM prompt, got:\n%s", prompt)
	}
}

func TestE2E_ConcurrentCacheMissSingleflightDeduplication(t *testing.T) {
	var llmCalls atomic.Int32
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		time.Sleep(30 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(openAIEnvelopeResponse(`{
			"status": 200,
			"headers": {"Content-Type": "application/json"},
			"body": {"id": "po_sf_1", "status": "queued"}
		}`))
	}))
	defer mockLLM.Close()

	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	llmClient, err := synth.NewHTTPClient(synth.ClientOptions{
		Provider: "openai",
		APIKey:   "test-openai-key",
		BaseURL:  mockLLM.URL,
	})
	if err != nil {
		t.Fatalf("NewHTTPClient failed: %v", err)
	}
	synthesizer, err := synth.NewSynthesizer(synth.SynthesizerOptions{
		Client:   llmClient,
		Store:    st,
		Scrubber: redact.New(),
	})
	if err != nil {
		t.Fatalf("NewSynthesizer failed: %v", err)
	}

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.payments.local", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
		Synthesizer:   synthesizer,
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
			req, _ := http.NewRequest(http.MethodPost, "https://api.payments.local/v1/payouts", strings.NewReader(`{"amount":2500}`))
			req.Header.Set("Content-Type", "application/json")
			resp, err := cli.Do(req)
			if err != nil {
				errs <- err
				return
			}
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), "po_sf_1") {
				errs <- fmt.Errorf("unexpected response %d: %s", resp.StatusCode, string(b))
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent request failed: %v", e)
	}
	if llmCalls.Load() != 1 {
		t.Fatalf("expected 1 LLM call for 10 concurrent misses, got %d", llmCalls.Load())
	}
}

func TestE2E_SynthesisValidationFailureGuard(t *testing.T) {
	var llmCalls atomic.Int32
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		// Invalid status 999 violates envelope schema across all retries.
		_, _ = w.Write(openAIEnvelopeResponse(`{"status": 999, "body": "invalid"}`))
	}))
	defer mockLLM.Close()

	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	llmClient, err := synth.NewHTTPClient(synth.ClientOptions{
		Provider: "openai",
		APIKey:   "test-openai-key",
		BaseURL:  mockLLM.URL,
	})
	if err != nil {
		t.Fatalf("NewHTTPClient failed: %v", err)
	}
	synthesizer, err := synth.NewSynthesizer(synth.SynthesizerOptions{
		Client:           llmClient,
		Store:            st,
		Scrubber:         redact.New(),
		MaxRepairRetries: 2,
	})
	if err != nil {
		t.Fatalf("NewSynthesizer failed: %v", err)
	}

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.payments.local", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
		Synthesizer:   synthesizer,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	req, _ := http.NewRequest(http.MethodPost, "https://api.payments.local/v1/broken", strings.NewReader(`{"x":1}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("POST /v1/broken failed: %v", err)
	}
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway on schema failure, got %d", resp.StatusCode)
	}
	if llmCalls.Load() != 3 {
		t.Fatalf("expected 3 attempts (1 + 2 retries), got %d", llmCalls.Load())
	}
	cassettes, err := filepath.Glob(filepath.Join(st.CassettesDir(), "*", "*.yaml"))
	if err != nil || len(cassettes) != 0 {
		t.Fatalf("expected 0 cassettes on disk, got %v (err=%v)", cassettes, err)
	}
	entries, err := st.ListCassettes(context.Background())
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected 0 SQLite entries, got %d (err=%v)", len(entries), err)
	}
}

func TestE2E_NLScenarioCompilationAndOfflineChaosExecution(t *testing.T) {
	// Webhook receiver for duplicate signed webhooks.
	const whSecret = "whsec_e2e_scenario"
	var (
		whMu      sync.Mutex
		whCount   int
		whValid   int
	)
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sig := r.Header.Get("X-Razorpay-Signature")
		mac := hmac.New(sha256.New, []byte(whSecret))
		mac.Write(body)
		expected := hex.EncodeToString(mac.Sum(nil))
		whMu.Lock()
		whCount++
		if hmac.Equal([]byte(sig), []byte(expected)) {
			whValid++
		}
		whMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	// Mock LLM compiler returning 429 retry + duplicate webhook rule.
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(openAIEnvelopeResponse(`{
			"chaos_rules": [
				{
					"name": "capture-429-retry",
					"enabled": true,
					"match": "POST /v1/orders/:id/capture",
					"fail_attempts": 2,
					"fail_status": 429,
					"counter_scope": "route"
				}
			],
			"webhook_rules": [
				{
					"event": "payment.captured",
					"provider": "razorpay",
					"path": "/webhooks/razorpay",
					"delay_ms": 10,
					"duplicate": true,
					"duplicate_count": 1,
					"duplicate_delay_ms": 15
				}
			]
		}`))
	}))

	dir := t.TempDir()
	cfgDir := filepath.Join(dir, ".mockforge")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir .mockforge: %v", err)
	}
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: cfgDir}); err != nil {
		t.Fatalf("EnsureRootCA: %v", err)
	}

	cfg := config.Default()
	cfg.Proxy.Listen = "127.0.0.1:0"
	cfg.Proxy.Allowlist = []string{"api.checkout.local"}
	cfg.Chaos.HotReload = false
	cfg.Matching.RouteTemplates = []string{"/v1/orders", "/v1/orders/:id", "/v1/orders/:id/capture"}
	cfg.Webhooks.TargetBaseURL = whSrv.URL
	cfg.Webhooks.Secrets = map[string]string{"razorpay": whSecret}

	cfgPath := filepath.Join(dir, "mockforge.yaml")
	cfgBytes, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(cfgPath, cfgBytes, 0o644); err != nil {
		t.Fatalf("write mockforge.yaml: %v", err)
	}

	// Compile NL scenario and apply to mockforge.yaml.
	llmClient, err := synth.NewHTTPClient(synth.ClientOptions{
		Provider: "openai",
		APIKey:   "test-openai-key",
		BaseURL:  mockLLM.URL,
	})
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}
	compiler, err := synth.NewScenarioCompiler(llmClient, redact.New())
	if err != nil {
		t.Fatalf("NewScenarioCompiler: %v", err)
	}
	compiled, err := compiler.Compile(context.Background(), synth.CompileRequest{
		Prompt:     "Return 429 twice on POST /v1/checkout then succeed and send duplicate signed razorpay payment.captured webhooks",
		Config:     cfg,
		SchemasDir: filepath.Join(cfgDir, "schemas"),
	})
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if err := synth.ApplyScenarioToConfigFile(cfgPath, compiled); err != nil {
		t.Fatalf("ApplyScenarioToConfigFile failed: %v", err)
	}

	// Shut down mock LLM completely before running MockForge in offline replay mode.
	mockLLM.Close()

	loadedCfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}

	stReplay, err := store.Open(store.Options{Dir: cfgDir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open replay: %v", err)
	}
	defer stReplay.Close()

	whRules := make([]webhook.EventRule, 0, len(loadedCfg.Webhooks.Rules))
	for _, r := range loadedCfg.Webhooks.Rules {
		whRules = append(whRules, webhook.EventRule{
			Event:            r.Event,
			Provider:         r.Provider,
			Path:             r.Path,
			HeaderName:       r.HeaderName,
			DelayMS:          r.DelayMS,
			JitterMS:         r.JitterMS,
			Duplicate:        r.Duplicate,
			DuplicateCount:   r.DuplicateCount,
			DuplicateDelayMS: r.DuplicateDelayMS,
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	_, minter, clientPool := newE2ECA(t)
	whDisp := webhook.NewScheduler(ctx, webhook.Options{
		TargetBaseURL: loadedCfg.Webhooks.TargetBaseURL,
		Secrets:       loadedCfg.Webhooks.Secrets,
		Rules:         whRules,
	})

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.checkout.local", nil, nil, proxy.PipelineOptions{
		Mode: config.ModeReplay,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{
			IgnoreHeaders:     loadedCfg.Matching.IgnoreHeaders,
			IgnoreQueryParams: loadedCfg.Matching.IgnoreQueryParams,
			IgnoreJSONFields:  loadedCfg.Matching.IgnoreJSONFields,
			RouteTemplates:    loadedCfg.Matching.RouteTemplates,
		}),
		Scrubber: redact.New(),
		Store:    stReplay,
		State:    state.NewRegistry([]state.ResourceConfig{testOrdersResource(true)}),
		Chaos:    chaos.NewEngine(loadedCfg.Chaos.Rules),
		Webhooks: whDisp,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	createResp, err := cli.Post("https://api.checkout.local/v1/orders", "application/json", strings.NewReader(`{"amount":5000,"currency":"INR"}`))
	if err != nil {
		t.Fatalf("create order failed: %v", err)
	}
	var created map[string]any
	_ = json.NewDecoder(createResp.Body).Decode(&created)
	_ = createResp.Body.Close()
	orderID, _ := created["id"].(string)
	if orderID == "" {
		t.Fatalf("expected order id from POST /v1/orders, got %v", created)
	}

	statuses := make([]int, 0, 3)
	for i := 0; i < 3; i++ {
		req, _ := http.NewRequest(http.MethodPost, "https://api.checkout.local/v1/orders/"+orderID+"/capture", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("capture attempt %d failed: %v", i+1, err)
		}
		_ = resp.Body.Close()
		statuses = append(statuses, resp.StatusCode)
	}
	if statuses[0] != 429 || statuses[1] != 429 || statuses[2] != 200 {
		t.Fatalf("expected [429, 429, 200], got %v", statuses)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		whMu.Lock()
		gotCount := whCount
		gotValid := whValid
		whMu.Unlock()
		if gotCount >= 2 && gotValid == gotCount {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	whMu.Lock()
	t.Fatalf("expected 2 valid signed duplicate webhooks, got count=%d valid=%d", whCount, whValid)
	whMu.Unlock()
}
