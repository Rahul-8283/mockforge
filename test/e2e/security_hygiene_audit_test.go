package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/x509"
	"database/sql"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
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
	"github.com/Rahul-8283/mockforge/tui"
	"github.com/Rahul-8283/mockforge/webhook"
	_ "modernc.org/sqlite"
)

func TestE2E_SecurityAuditZeroSecretsInDiskSQLiteLLMPromptsLogsAndKeyIsolation(t *testing.T) {
	secrets := []string{
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJ1c2VyXzEyMyJ9.sIgNaTuReSeCrEt999",
		"sk-proj-TestAuditOpenAIKey1234567890abcd",
		"sk_live_51TestAuditStripeSecretKey999999",
		"rzp_live_TestAuditRazorpayKey888",
		"AIzaSyTestAuditGoogleApiKey1234567890",
		"AKIAIOSFODNN7EXAMPLE",
		"audit_secret_cookie_value_999",
		"X9kQ7mP2vZ8nL4wR6tY1bC5fJ3hD0gK9sA2eU",
	}

	// 1. Key Isolation Check: Root CA mode 0600 and ca.key excluded from wrap child env.
	caDir := t.TempDir()
	caRes, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: caDir})
	if err != nil {
		t.Fatalf("EnsureRootCA: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(caRes.CA.KeyPath)
		if err != nil {
			t.Fatalf("stat ca.key: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected ca.key mode 0600, got %o", info.Mode().Perm())
		}
	}
	wrappedEnv, err := ca.WrappedEnvWithOptions([]string{"PATH=" + os.Getenv("PATH")}, caRes.CA, "127.0.0.1:8899", ca.WrapEnvOptions{})
	if err != nil {
		t.Fatalf("WrappedEnvWithOptions: %v", err)
	}
	keyPEM, _ := os.ReadFile(caRes.CA.KeyPath)
	for _, kv := range wrappedEnv {
		if strings.Contains(kv, caRes.CA.KeyPath) || strings.Contains(kv, "ca.key") || (len(keyPEM) > 0 && strings.Contains(kv, string(keyPEM[:min(32, len(keyPEM))]))) {
			t.Fatalf("ca.key exposed in wrapped child env: %q", kv)
		}
	}

	// Upstream returns live-shaped secrets in Set-Cookie and JSON body.
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "session_id="+secrets[6]+"; HttpOnly")
		_, _ = w.Write([]byte(`{
			"id": "pay_audit_1",
			"stripe_token": "` + secrets[2] + `",
			"aws_access": "` + secrets[5] + `",
			"high_entropy": "` + secrets[7] + `"
		}`))
	}))
	defer upstream.Close()
	upURL, _ := url.Parse(upstream.URL)

	// Mock LLM captures exact HTTP prompt body for audit.
	var (
		llmMu      sync.Mutex
		llmPrompts []string
	)
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		llmMu.Lock()
		llmPrompts = append(llmPrompts, string(b))
		llmMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(openAIEnvelopeResponse(`{"status":200,"headers":{"Content-Type":"application/json"},"body":{"synthesized":true}}`))
	}))
	defer mockLLM.Close()

	workDir := t.TempDir()
	storeDir := filepath.Join(workDir, ".mockforge")
	cfgPath := filepath.Join(workDir, "mockforge.yaml")
	_ = os.WriteFile(cfgPath, []byte("version: 1\nmode: auto\nproxy:\n  listen: 127.0.0.1:0\n  allowlist:\n    - "+upURL.Hostname()+"\nwebhooks:\n  secrets:\n    razorpay: ${MOCKFORGE_RAZORPAY_WEBHOOK_SECRET}\n"), 0o600)

	st, err := store.Open(store.Options{Dir: storeDir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	synth.NewInferrer(st).Attach(st)

	llmCli, _ := synth.NewHTTPClient(synth.ClientOptions{Provider: "openai", APIKey: "k", BaseURL: mockLLM.URL})
	syn, _ := synth.NewSynthesizer(synth.SynthesizerOptions{Client: llmCli, Store: st, Scrubber: redact.New()})

	bus := tui.NewEventBus(tui.DefaultEventBusCapacity)
	minter, err := ca.NewLeafMinter(caRes.CA, ca.LeafMinterOptions{})
	if err != nil {
		t.Fatalf("NewLeafMinter: %v", err)
	}
	rootPool := x509.NewCertPool()
	rootPool.AddCert(caRes.CA.Cert)

	// Run Phase 1: record in ModeAuto.
	canon := matcher.NewFromConfig(config.Default().Matching)
	recURL, stopRec := startRecordReplayE2EProxy(t, minter, upURL.Hostname(), upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeAuto,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
		EventSink:     bus,
	})
	recCli := newPipelineTestClient(recURL, rootPool, false)
	reqBody := `{"openai":"` + secrets[1] + `","rzp":"` + secrets[3] + `","google":"` + secrets[4] + `"}`
	r1, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/audit?token="+url.QueryEscape(secrets[7]), strings.NewReader(reqBody))
	r1.Header.Set("Authorization", "Bearer "+secrets[0])
	r1.Header.Set("Content-Type", "application/json")
	resp1, err := recCli.Do(r1)
	if err != nil {
		t.Fatalf("record POST failed: %v", err)
	}
	_ = resp1.Body.Close()
	recCli.CloseIdleConnections()
	stopRec()

	// Run Phase 2: unrecorded miss in ModeReplay -> triggers LLM synthesis with scrubbed context.
	repURL, stopRep := startRecordReplayE2EProxy(t, minter, upURL.Hostname(), nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
		Synthesizer:   syn,
		EventSink:     bus,
	})
	repCli := newPipelineTestClient(repURL, rootPool, false)
	r2, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/synth-audit?key="+url.QueryEscape(secrets[4]), strings.NewReader(`{"jwt":"`+secrets[0]+`","stripe":"`+secrets[2]+`"}`))
	r2.Header.Set("Authorization", "Bearer "+secrets[1])
	r2.Header.Set("Content-Type", "application/json")
	resp2, err := repCli.Do(r2)
	if err != nil {
		t.Fatalf("synth POST failed: %v", err)
	}
	_ = resp2.Body.Close()
	repCli.CloseIdleConnections()
	stopRep()

	st.WaitBackground()
	_ = st.Close()

	// 2. Filesystem Scan across .mockforge/cassettes/**, .mockforge/schemas/**, index.db, and mockforge.yaml.
	var scannedFiles int
	err = filepath.WalkDir(workDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		scannedFiles++
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, sec := range secrets {
			if bytes.Contains(raw, []byte(sec)) {
				t.Fatalf("RAW SECRET %q leaked to disk file %s", sec, path)
			}
		}
		return nil
	})
	if err != nil || scannedFiles < 3 {
		t.Fatalf("expected >=3 files scanned in workspace, scanned=%d err=%v", scannedFiles, err)
	}

	// 3. LLM Prompt Scan.
	llmMu.Lock()
	allPrompts := strings.Join(llmPrompts, "\n")
	llmMu.Unlock()
	if allPrompts == "" {
		t.Fatal("expected mockLLM to capture at least 1 synthesis prompt")
	}
	for _, sec := range secrets {
		if strings.Contains(allPrompts, sec) {
			t.Fatalf("RAW SECRET %q leaked into outbound LLM prompt", sec)
		}
	}

	// 4. TUI EventBus Payload Scan.
	events := bus.DrainBatch(0)
	if len(events) == 0 {
		t.Fatal("expected TrafficEvents in EventBus")
	}
	for _, ev := range events {
		joined := strings.Join([]string{ev.ReqBodyPreview, ev.RespBodyPreview, ev.ErrorSummary}, "\n")
		for k, v := range ev.ReqHeaders {
			joined += "\n" + k + "=" + v
		}
		for k, v := range ev.RespHeaders {
			joined += "\n" + k + "=" + v
		}
		for _, sec := range secrets {
			if strings.Contains(joined, sec) {
				t.Fatalf("RAW SECRET %q leaked into TUI TrafficEvent (%s %s)", sec, ev.Method, ev.Path)
			}
		}
	}

	// Re-check ca.key permissions stayed 0600 after full run.
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(caRes.CA.KeyPath)
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("ca.key permissions drifted to %o", info.Mode().Perm())
		}
	}
}

func countOpenFDs() int {
	if runtime.GOOS == "windows" {
		return 0
	}
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		return -1
	}
	return len(entries)
}

func TestE2E_ConcurrencyGoroutineFDAndSQLiteCheckpointAudit(t *testing.T) {
	runtime.GC()
	time.Sleep(30 * time.Millisecond)
	baseGoroutines := runtime.NumGoroutine()
	baseFDs := countOpenFDs()

	var whCount atomic.Int32
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		whCount.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	_, minter, clientPool := newE2ECA(t)
	storeDir := t.TempDir()
	st, err := store.Open(store.Options{Dir: storeDir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	canon := matcher.NewCanonicalizer(matcher.Options{
		IgnoreHeaders:  []string{"accept-encoding", "user-agent", "content-length"},
		RouteTemplates: []string{"/v1/fast", "/v1/sse-abort", "/v1/orders", "/v1/orders/:id", "/v1/orders/:id/capture"},
	})

	// Seed JSON + SSE cassettes.
	reqFast, _ := http.NewRequest(http.MethodGet, "https://api.leak.test/v1/fast", nil)
	crFast := canon.Canonicalize(reqFast, nil)
	_, _ = st.Save(context.Background(), &store.Cassette{
		Version: 1, Fingerprint: crFast.Fingerprint, Host: "api.leak.test", RouteTemplate: "/v1/fast",
		Source: "recorded", Scrubbed: true, RecordedAt: time.Now().UTC().Format(time.RFC3339),
		Request:  store.RecordedRequest{Method: "GET", Path: "/v1/fast"},
		Response: store.RecordedResponse{Status: 200, Headers: map[string]string{"Content-Type": "application/json"}, Body: `{"ok":true}`},
	})

	chunks := make([]store.StreamChunk, 0, 10)
	for i := 1; i <= 10; i++ {
		chunks = append(chunks, store.StreamChunk{DeltaMS: 2, Data: fmt.Sprintf("data: {\"i\":%d}\n\n", i)})
	}
	reqSSE, _ := http.NewRequest(http.MethodGet, "https://api.leak.test/v1/sse-abort", nil)
	crSSE := canon.Canonicalize(reqSSE, nil)
	_, _ = st.Save(context.Background(), &store.Cassette{
		Version: 1, Fingerprint: crSSE.Fingerprint, Host: "api.leak.test", RouteTemplate: "/v1/sse-abort",
		Source: "recorded", Scrubbed: true, RecordedAt: time.Now().UTC().Format(time.RFC3339),
		Request:  store.RecordedRequest{Method: "GET", Path: "/v1/sse-abort"},
		Response: store.RecordedResponse{Status: 200, Streaming: true, Headers: map[string]string{"Content-Type": "text/event-stream"}, Chunks: chunks},
	})

	whCtx, cancelWH := context.WithCancel(context.Background())
	sched := webhook.NewScheduler(whCtx, webhook.Options{
		TargetBaseURL: whSrv.URL,
		Secrets:       map[string]string{"razorpay": "whsec_leak_audit"},
		Rules:         []webhook.EventRule{{Event: "payment.captured", Provider: "razorpay", Path: "/wh", DelayMS: 5}},
	})
	chaosEng := chaos.NewEngine([]config.ChaosRule{
		{Name: "drop-sse", Enabled: true, Match: "GET /v1/sse-abort", SSEDropAtChunk: 3},
	})
	bus := tui.NewEventBus(tui.DefaultEventBusCapacity)

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.leak.test", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		FastStream:    true,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
		State:         state.NewRegistry([]state.ResourceConfig{testOrdersResource(true)}),
		Chaos:         chaosEng,
		Webhooks:      sched,
		EventSink:     bus,
	})

	cliH1 := newPipelineTestClient(proxyURL, clientPool, false)
	cliH2 := newPipelineTestClient(proxyURL, clientPool, true)

	// Sustained concurrent mixed HTTP/1.1, HTTP/2, SSE abort, and stateful webhook workload.
	var wg sync.WaitGroup
	for w := 0; w < 6; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			cli := cliH1
			if id%2 == 1 {
				cli = cliH2
			}
			for iter := 0; iter < 5; iter++ {
				if r, err := cli.Get("https://api.leak.test/v1/fast"); err == nil {
					_, _ = io.Copy(io.Discard, r.Body)
					_ = r.Body.Close()
				}
				if r, err := cli.Get("https://api.leak.test/v1/sse-abort"); err == nil {
					sc := bufio.NewScanner(r.Body)
					for sc.Scan() {
					}
					if sc.Err() == nil {
						t.Errorf("expected SSE abort stream error on /v1/sse-abort")
					}
					_ = r.Body.Close()
				}
			}
		}(w)
	}
	// Trigger a stateful order -> capture webhook inside the mix.
	if cr, err := cliH1.Post("https://api.leak.test/v1/orders", "application/json", strings.NewReader(`{"amount":5000}`)); err == nil {
		var body bytes.Buffer
		_, _ = io.Copy(&body, cr.Body)
		_ = cr.Body.Close()
		var id string
		if idx := strings.Index(body.String(), "order_"); idx >= 0 {
			end := strings.IndexAny(body.String()[idx:], `" ,}`)
			if end > 0 {
				id = body.String()[idx : idx+end]
			}
		}
		if id != "" {
			if capR, err := cliH1.Post("https://api.leak.test/v1/orders/"+id+"/capture", "application/json", strings.NewReader(`{}`)); err == nil {
				_ = capR.Body.Close()
			}
		}
	}
	wg.Wait()

	// Shut down clients, proxy, webhooks, and SQLite cleanly.
	cliH1.CloseIdleConnections()
	cliH2.CloseIdleConnections()
	stopProxy()
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
	if err := sched.Shutdown(shutCtx); err != nil {
		shutCancel()
		t.Fatalf("webhook Shutdown: %v", err)
	}
	shutCancel()
	cancelWH()
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}

	// Verify SQLite has zero lingering locks via PRAGMA wal_checkpoint(TRUNCATE).
	db, err := sql.Open("sqlite", filepath.Join(storeDir, "index.db"))
	if err != nil {
		t.Fatalf("open index.db: %v", err)
	}
	var busy, logFrames, checkpointed int
	if err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE);").Scan(&busy, &logFrames, &checkpointed); err != nil {
		_ = db.Close()
		t.Fatalf("wal_checkpoint failed: %v", err)
	}
	_ = db.Close()
	if busy != 0 {
		t.Fatalf("expected SQLite wal_checkpoint busy=0, got %d", busy)
	}

	// Verify goroutines and FDs return to baseline cleanly.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= baseGoroutines+2 && (baseFDs < 0 || countOpenFDs() <= baseFDs+2) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	gotG := runtime.NumGoroutine()
	if gotG > baseGoroutines+2 {
		t.Fatalf("goroutine leak detected: baseline=%d current=%d", baseGoroutines, gotG)
	}
	if baseFDs >= 0 {
		if gotFDs := countOpenFDs(); gotFDs > baseFDs+2 {
			t.Fatalf("FD leak detected: baseline=%d current=%d", baseFDs, gotFDs)
		}
	}
}
