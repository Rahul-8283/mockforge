package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/app"
	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/chaos"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/state"
	"github.com/Rahul-8283/mockforge/store"
	"github.com/Rahul-8283/mockforge/webhook"
)

func TestSmoke_RealAppCheckoutWebhookHMACAndRetry(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}

	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: caDir}); err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	// Pick a free ephemeral localhost port for the Node.js child's local webhook receiver.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve webhook port: %v", err)
	}
	whAddr := ln.Addr().String()
	_, whPort, _ := net.SplitHostPort(whAddr)
	_ = ln.Close()

	const rzpSecret = "rzp_smoke_hmac_secret_999"

	scriptPath := filepath.Join(t.TempDir(), "checkout_smoke.mjs")
	script := fmt.Sprintf(`
import assert from "node:assert/strict";
import crypto from "node:crypto";
import http from "node:http";

const SECRET = %q;
const seenIds = new Set();
let totalDeliveries = 0;
let validSignatures = 0;

let resolveWebhooks;
const allWebhooksDone = new Promise((res) => { resolveWebhooks = res; });

const server = http.createServer(async (req, res) => {
  if (req.method !== "POST" || req.url !== "/webhooks/razorpay") {
    res.writeHead(404).end();
    return;
  }
  const chunks = [];
  for await (const c of req) chunks.push(c);
  const raw = Buffer.concat(chunks);

  const gotSig = req.headers["x-razorpay-signature"] || "";
  const wantSig = crypto.createHmac("sha256", SECRET).update(raw).digest("hex");
  assert.equal(gotSig.length, wantSig.length);
  assert.ok(crypto.timingSafeEqual(Buffer.from(gotSig), Buffer.from(wantSig)));
  validSignatures++;
  totalDeliveries++;

  const event = JSON.parse(raw.toString("utf8"));
  // Idempotent processing keyed by webhook event ID + entity ID.
  const key = event.id + ":" + event.payload.entity.id;
  seenIds.add(key);

  res.writeHead(200).end("ok");
  if (totalDeliveries >= 2) {
    resolveWebhooks();
  }
});

await new Promise((resolve) => server.listen(%s, "127.0.0.1", resolve));

try {
  // 1. Create order offline via MockForge proxy.
  const createResp = await fetch("https://api.razorpay.local/v1/orders", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ amount: 50000, currency: "INR" }),
  });
  assert.equal(createResp.status, 200);
  const order = await createResp.json();
  assert.ok(order.id.startsWith("order_"));
  assert.equal(order.status, "created");

  // 2. Capture order with retry loop handling chaos 429 + Retry-After.
  let capResp;
  let retries = 0;
  for (let attempt = 0; attempt < 3; attempt++) {
    capResp = await fetch("https://api.razorpay.local/v1/orders/" + order.id + "/capture", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
    });
    if (capResp.status === 429) {
      retries++;
      assert.equal(capResp.headers.get("retry-after"), "1");
      continue;
    }
    break;
  }
  assert.equal(retries, 1);
  assert.equal(capResp.status, 200);
  const captured = await capResp.json();
  assert.equal(captured.status, "captured");

  // 3. Verify GET returns live captured state.
  const getResp = await fetch("https://api.razorpay.local/v1/orders/" + order.id);
  assert.equal(getResp.status, 200);
  const fetched = await getResp.json();
  assert.equal(fetched.status, "captured");

  // 4. Wait for original + duplicate signed webhooks.
  await Promise.race([
    allWebhooksDone,
    new Promise((_, rej) => setTimeout(() => rej(new Error("timed out waiting for webhooks")), 5000)),
  ]);

  assert.equal(totalDeliveries, 2);
  assert.equal(validSignatures, 2);
  assert.equal(seenIds.size, 1); // Duplicate delivered identical event id -> idempotent!
  console.log("smoke-checkout-ok");
} finally {
  server.close();
  server.closeAllConnections?.();
}
`, rzpSecret, whPort)
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatalf("write node checkout script: %v", err)
	}

	cfg := config.Default()
	cfg.Mode = config.ModeReplay
	cfg.Proxy.Listen = "127.0.0.1:0"
	cfg.Proxy.Allowlist = []string{"api.razorpay.local"}
	cfg.Storage.Dir = t.TempDir()
	cfg.Matching.RouteTemplates = []string{"/v1/orders", "/v1/orders/:id", "/v1/orders/:id/capture"}
	cfg.State = config.StateConfig{
		Resources: []state.ResourceConfig{testOrdersResource(true)},
	}
	cfg.Webhooks = config.WebhooksConfig{
		TargetBaseURL: "http://" + whAddr,
		Secrets:       map[string]string{"razorpay": rzpSecret},
		Rules: []config.WebhookRule{
			{
				Event:            "payment.captured",
				Provider:         webhook.ProviderRazorpay,
				Path:             "/webhooks/razorpay",
				DelayMS:          10,
				Duplicate:        true,
				DuplicateDelayMS: 20,
			},
		},
	}
	cfg.Chaos = config.ChaosConfig{
		Rules: []config.ChaosRule{
			{
				Name:         "capture-once-429",
				Enabled:      true,
				Match:        "POST /v1/orders/:id/capture",
				FailAttempts: 1,
				FailStatus:   http.StatusTooManyRequests,
				FailHeaders:  map[string]string{"Retry-After": "1"},
			},
		},
	}

	var stdout, stderr, logs bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	code, err := app.RunWrap(ctx, app.WrapOptions{
		Config:              cfg,
		ConfigDir:           caDir,
		ChildArgs:           []string{nodeBin, scriptPath},
		NoTUI:               true,
		LogLevel:            "info",
		Stdout:              &stdout,
		Stderr:              &stderr,
		LogWriter:           &logs,
		SkipLoopbackNoProxy: true,
	})
	if err != nil || code != 0 {
		t.Fatalf("real-app Node.js smoke test failed (code=%d, err=%v)\nstdout:\n%s\nstderr:\n%s\nlogs:\n%s",
			code, err, stdout.String(), stderr.String(), logs.String())
	}
	if !strings.Contains(stdout.String(), "smoke-checkout-ok") {
		t.Fatalf("expected smoke-checkout-ok in stdout, got %q", stdout.String())
	}
}

func TestE2E_ConcurrentStateChaosWebhookGoroutineLeakCheck(t *testing.T) {
	// Record an SSE cassette up front so the concurrent workload exercises SSE drops too.
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		for i := 1; i <= 10; i++ {
			_, _ = fmt.Fprintf(w, "data: {\"n\":%d}\n\n", i)
			fl.Flush()
		}
	}))
	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	caDir := t.TempDir()
	caRes, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: caDir})
	if err != nil {
		upstream.Close()
		t.Fatalf("EnsureRootCA failed: %v", err)
	}
	minter, err := ca.NewLeafMinter(caRes.CA, ca.LeafMinterOptions{})
	if err != nil {
		upstream.Close()
		t.Fatalf("NewLeafMinter failed: %v", err)
	}

	storageDir := t.TempDir()
	stSeed, err := store.Open(store.Options{Dir: storageDir, Format: store.FormatYAML})
	if err != nil {
		upstream.Close()
		t.Fatalf("seed store.Open failed: %v", err)
	}
	canon := matcher.NewCanonicalizer(matcher.Options{
		RouteTemplates: []string{"/v1/orders", "/v1/orders/:id", "/v1/orders/:id/capture"},
	})
	scrubber := redact.New()

	recURL, stopRec := startRecordReplayE2EProxy(t, minter, upHost, upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeRecord,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         stSeed,
	})
	rootPool := x509.NewCertPool()
	rootPool.AddCert(caRes.CA.Cert)
	recCli := newPipelineTestClient(recURL, rootPool, false)
	seedResp, err := recCli.Get(upstream.URL + "/v1/sse")
	if err != nil {
		recCli.CloseIdleConnections()
		stopRec()
		_ = stSeed.Close()
		upstream.Close()
		t.Fatalf("seed SSE failed: %v", err)
	}
	_, _ = io.ReadAll(seedResp.Body)
	_ = seedResp.Body.Close()
	recCli.CloseIdleConnections()
	stopRec()
	_ = stSeed.Close()
	upstream.Close()

	// Measure goroutine baseline cleanly before starting stress workload.
	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	cfgPath := filepath.Join(t.TempDir(), "mockforge.yaml")
	cfgYAML := fmt.Sprintf(`version: 1
mode: replay
proxy:
  listen: 127.0.0.1:0
  allowlist:
    - %s
    - api.stress.local
storage:
  dir: %s
  format: yaml
chaos:
  hot_reload: true
  rules:
    - name: sse-drop
      enabled: true
      match: /v1/sse
      sse_drop_at_chunk: 3
    - name: slow-cancel
      enabled: true
      match: /v1/orders/order_missing/slow
      latency_ms: 500
`, upHost, storageDir)
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatalf("write stress yaml: %v", err)
	}

	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	st, err := store.Open(store.Options{Dir: storageDir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}

	stateReg := state.NewRegistry([]state.ResourceConfig{testOrdersResource(false)})
	whCtx, cancelWH := context.WithCancel(context.Background())
	whSched := webhook.NewScheduler(whCtx, webhook.Options{
		TargetBaseURL: whSrv.URL,
		Secrets:       map[string]string{"razorpay": "stress_secret"},
		Rules: []webhook.EventRule{
			{Event: "payment.captured", Provider: webhook.ProviderRazorpay, Path: "/wh", DelayMS: 10, Duplicate: true, DuplicateDelayMS: 15},
		},
	})
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load failed: %v", err)
	}
	chaosEng := chaos.NewEngine(cfg.Chaos.Rules)

	watchCtx, cancelWatch := context.WithCancel(context.Background())
	var watchWG sync.WaitGroup
	watchWG.Add(1)
	go func() {
		defer watchWG.Done()
		chaosEng.WatchFile(watchCtx, cfgPath, 50*time.Millisecond, nil)
	}()

	// Start single server allowlisting both upHost and api.stress.local.
	srv, err := proxy.NewServer(proxy.Options{
		ListenAddr:  "127.0.0.1:0",
		Allowlist:   []string{upHost, "api.stress.local"},
		CertManager: minter,
		Interceptor: proxy.NewRecordReplayInterceptor(proxy.PipelineOptions{
			Mode:          config.ModeReplay,
			FastStream:    true,
			Canonicalizer: canon,
			Scrubber:      scrubber,
			Store:         st,
			State:         stateReg,
			Webhooks:      whSched,
			Chaos:         chaosEng,
		}),
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	addr, err := srv.Listen()
	if err != nil {
		t.Fatalf("srv.Listen failed: %v", err)
	}
	srvCtx, cancelSrv := context.WithCancel(context.Background())
	srvErrCh := make(chan error, 1)
	go func() { srvErrCh <- srv.Serve(srvCtx) }()

	stressURL, _ := url.Parse("http://" + addr.String())
	cli := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(stressURL),
			TLSClientConfig: &tls.Config{RootCAs: rootPool},
		},
		Timeout: 5 * time.Second,
	}

	var wg sync.WaitGroup
	// Concurrent hot-reload writer.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 4; i++ {
			_ = os.WriteFile(cfgPath, []byte(cfgYAML), 0o600)
			time.Sleep(25 * time.Millisecond)
		}
	}()

	// Concurrent stateful + webhook workers, canceled latency workers, and SSE drop workers.
	for w := 0; w < 9; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			switch id % 3 {
			case 0:
				r, err := cli.Post("https://api.stress.local/v1/orders", "application/json", nil)
				if err == nil {
					var doc map[string]any
					_ = json.NewDecoder(r.Body).Decode(&doc)
					_ = r.Body.Close()
					if oid, ok := doc["id"].(string); ok {
						r2, err2 := cli.Post("https://api.stress.local/v1/orders/"+oid+"/capture", "application/json", nil)
						if err2 == nil {
							_, _ = io.Copy(io.Discard, r2.Body)
							_ = r2.Body.Close()
						}
					}
				}
			case 1:
				cCtx, cCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
				req, _ := http.NewRequestWithContext(cCtx, http.MethodGet, "https://api.stress.local/v1/orders/order_missing/slow", nil)
				if r, err := cli.Do(req); err == nil {
					_ = r.Body.Close()
				}
				cCancel()
			case 2:
				if r, err := cli.Get(upstream.URL + "/v1/sse"); err == nil {
					_, _ = io.ReadAll(r.Body)
					_ = r.Body.Close()
				}
			}
		}(w)
	}
	wg.Wait()

	// Graceful teardown of client, watcher, proxy, webhooks, and store.
	cli.CloseIdleConnections()
	cancelWatch()
	watchWG.Wait()
	cancelSrv()
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
	_ = srv.Shutdown(shutCtx)
	shutCancel()
	<-srvErrCh

	whShutCtx, whShutCancel := context.WithTimeout(context.Background(), 3*time.Second)
	_ = whSched.Shutdown(whShutCtx)
	whShutCancel()
	cancelWH()
	_ = st.Close()
	whSrv.Close()

	// Assert goroutine count returns to baseline (+ small tolerance for runtime/SQLite background cleanup).
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= baseline+2 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Errorf("possible goroutine leak after teardown: baseline=%d current=%d", baseline, runtime.NumGoroutine())
}
