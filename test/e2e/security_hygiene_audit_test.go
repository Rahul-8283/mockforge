package e2e

import (
	"bytes"
	"crypto/x509"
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
	"testing"

	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/store"
	"github.com/Rahul-8283/mockforge/synth"
	"github.com/Rahul-8283/mockforge/tui"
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
