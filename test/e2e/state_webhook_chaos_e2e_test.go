package e2e

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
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

func testOrdersResource(strict bool) state.ResourceConfig {
	return state.ResourceConfig{
		Name:           "orders",
		CollectionPath: "/v1/orders",
		ItemTemplate:   "/v1/orders/:id",
		IDPrefix:       "order_",
		InitialStatus:  "created",
		Strict:         strict,
		Transitions: map[string]state.TransitionRule{
			"authorize": {From: []string{"created"}, To: "authorized", Event: "payment.authorized"},
			"capture":   {From: []string{"created", "authorized"}, To: "captured", Event: "payment.captured"},
			"refund":    {From: []string{"captured"}, To: "refunded", Event: "payment.refunded"},
		},
	}
}

func TestE2E_MultiStepStatefulOrderFlow(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	stateReg := state.NewRegistry([]state.ResourceConfig{testOrdersResource(true)})
	canon := matcher.NewCanonicalizer(matcher.Options{
		RouteTemplates: []string{
			"/v1/orders",
			"/v1/orders/:id",
			"/v1/orders/:id/authorize",
			"/v1/orders/:id/capture",
		},
	})

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.orders.local", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
		State:         stateReg,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	base := "https://api.orders.local"

	// Create 3 orders and verify transitions on the first.
	var createdIDs []string
	for i := 0; i < 3; i++ {
		req, _ := http.NewRequest(http.MethodPost, base+"/v1/orders", strings.NewReader(fmt.Sprintf(`{"amount":%d,"currency":"INR"}`, 1000*(i+1))))
		req.Header.Set("Content-Type", "application/json")
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("POST /v1/orders #%d failed: %v", i, err)
		}
		var doc map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&doc)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /v1/orders #%d status=%d", i, resp.StatusCode)
		}
		id, _ := doc["id"].(string)
		if !strings.HasPrefix(id, "order_") || doc["status"] != "created" {
			t.Fatalf("unexpected created order #%d: %v", i, doc)
		}
		createdIDs = append(createdIDs, id)
	}

	targetID := createdIDs[0]

	// GET -> authorize -> capture -> GET
	for _, step := range []struct {
		method     string
		path       string
		wantStatus string
	}{
		{http.MethodGet, "/v1/orders/" + targetID, "created"},
		{http.MethodPost, "/v1/orders/" + targetID + "/authorize", "authorized"},
		{http.MethodPost, "/v1/orders/" + targetID + "/capture", "captured"},
		{http.MethodGet, "/v1/orders/" + targetID, "captured"},
	} {
		req, _ := http.NewRequest(step.method, base+step.path, nil)
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", step.method, step.path, err)
		}
		var doc map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&doc)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || doc["id"] != targetID || doc["status"] != step.wantStatus {
			t.Fatalf("%s %s = status %d doc=%v, want id=%s status=%s",
				step.method, step.path, resp.StatusCode, doc, targetID, step.wantStatus)
		}
	}

	// Verify pagination cursor slicing.
	listResp1, err := cli.Get(base + "/v1/orders?limit=2")
	if err != nil {
		t.Fatalf("GET /v1/orders?limit=2 failed: %v", err)
	}
	var page1 struct {
		Data       []map[string]any `json:"data"`
		HasMore    bool             `json:"has_more"`
		NextCursor string           `json:"next_cursor"`
	}
	_ = json.NewDecoder(listResp1.Body).Decode(&page1)
	_ = listResp1.Body.Close()
	if len(page1.Data) != 2 || !page1.HasMore || page1.NextCursor != createdIDs[1] {
		t.Fatalf("unexpected page1: %+v", page1)
	}

	listResp2, err := cli.Get(base + "/v1/orders?limit=2&starting_after=" + page1.NextCursor)
	if err != nil {
		t.Fatalf("GET /v1/orders?starting_after failed: %v", err)
	}
	var page2 struct {
		Data    []map[string]any `json:"data"`
		HasMore bool             `json:"has_more"`
	}
	_ = json.NewDecoder(listResp2.Body).Decode(&page2)
	_ = listResp2.Body.Close()
	if len(page2.Data) != 1 || page2.HasMore || page2.Data[0]["id"] != createdIDs[2] {
		t.Fatalf("unexpected page2: %+v", page2)
	}
}

func TestE2E_SignedAsyncWebhookDeliveryAndVerification(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	const rzpSecret = "rzp_e2e_secret_123"
	const stripeSecret = "whsec_e2e_secret_456"

	var (
		mu       sync.Mutex
		verified = make(map[string]string) // path -> verified order ID
		doneCh   = make(chan struct{}, 4)
	)

	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/webhooks/razorpay":
			gotSig := r.Header.Get("X-Razorpay-Signature")
			mac := hmac.New(sha256.New, []byte(rzpSecret))
			mac.Write(raw)
			wantSig := hex.EncodeToString(mac.Sum(nil))
			if gotSig != wantSig {
				http.Error(w, "bad razorpay signature", http.StatusUnauthorized)
				return
			}
		case "/webhooks/stripe":
			hdr := r.Header.Get("Stripe-Signature")
			parts := strings.Split(hdr, ",")
			if len(parts) != 2 {
				http.Error(w, "bad stripe header format", http.StatusUnauthorized)
				return
			}
			ts := strings.TrimPrefix(parts[0], "t=")
			v1 := strings.TrimPrefix(parts[1], "v1=")
			tsNum, err := strconv.ParseInt(ts, 10, 64)
			if err != nil || time.Since(time.Unix(tsNum, 0)) > 5*time.Minute {
				http.Error(w, "stripe timestamp out of window", http.StatusUnauthorized)
				return
			}
			mac := hmac.New(sha256.New, []byte(stripeSecret))
			mac.Write([]byte(ts + "." + string(raw)))
			wantSig := hex.EncodeToString(mac.Sum(nil))
			if v1 != wantSig {
				http.Error(w, "bad stripe signature", http.StatusUnauthorized)
				return
			}
		default:
			http.NotFound(w, r)
			return
		}

		var env struct {
			Payload struct {
				Entity struct {
					ID string `json:"id"`
				} `json:"entity"`
			} `json:"payload"`
		}
		_ = json.Unmarshal(raw, &env)

		mu.Lock()
		verified[r.URL.Path] = env.Payload.Entity.ID
		mu.Unlock()
		doneCh <- struct{}{}
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	sched := webhook.NewScheduler(context.Background(), webhook.Options{
		TargetBaseURL: whSrv.URL,
		Secrets: map[string]string{
			"razorpay": rzpSecret,
			"stripe":   stripeSecret,
		},
		Rules: []webhook.EventRule{
			{Event: "payment.captured", Provider: webhook.ProviderRazorpay, Path: "/webhooks/razorpay", DelayMS: 10},
			{Event: "payment.captured", Provider: webhook.ProviderStripe, Path: "/webhooks/stripe", DelayMS: 10},
		},
	})
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = sched.Shutdown(shutCtx)
	}()

	stateReg := state.NewRegistry([]state.ResourceConfig{testOrdersResource(true)})
	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.pay.local", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{RouteTemplates: []string{"/v1/orders", "/v1/orders/:id", "/v1/orders/:id/capture"}}),
		Scrubber:      redact.New(),
		Store:         st,
		State:         stateReg,
		Webhooks:      sched,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	createResp, err := cli.Post("https://api.pay.local/v1/orders", "application/json", strings.NewReader(`{"amount":50000}`))
	if err != nil {
		t.Fatalf("create order failed: %v", err)
	}
	var created map[string]any
	_ = json.NewDecoder(createResp.Body).Decode(&created)
	_ = createResp.Body.Close()
	orderID := created["id"].(string)

	// Measure synchronous capture call return time while webhooks fire asynchronously.
	t0 := time.Now()
	capResp, err := cli.Post("https://api.pay.local/v1/orders/"+orderID+"/capture", "application/json", nil)
	if err != nil {
		t.Fatalf("capture order failed: %v", err)
	}
	_, _ = io.ReadAll(capResp.Body)
	_ = capResp.Body.Close()
	syncElapsed := time.Since(t0)

	if capResp.StatusCode != http.StatusOK {
		t.Fatalf("capture status=%d", capResp.StatusCode)
	}
	if !raceDetectorEnabled && os.Getenv("CI") == "" && syncElapsed >= 10*time.Millisecond {
		t.Logf("sync capture elapsed=%v", syncElapsed)
	}

	for i := 0; i < 2; i++ {
		select {
		case <-doneCh:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for signed webhook %d/2", i+1)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if verified["/webhooks/razorpay"] != orderID || verified["/webhooks/stripe"] != orderID {
		t.Fatalf("verified webhook map = %v, want both=%s", verified, orderID)
	}
}

func TestE2E_DuplicateAndOutOfOrderWebhookChaos(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	type hookHit struct {
		event string
		sig   string
		body  string
	}
	var (
		mu   sync.Mutex
		hits []hookHit
		ch   = make(chan struct{}, 8)
	)
	const secret = "rzp_chaos_secret"
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var doc struct {
			Event string `json:"event"`
		}
		_ = json.Unmarshal(raw, &doc)
		mu.Lock()
		hits = append(hits, hookHit{
			event: doc.Event,
			sig:   r.Header.Get("X-Razorpay-Signature"),
			body:  string(raw),
		})
		mu.Unlock()
		ch <- struct{}{}
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	sched := webhook.NewScheduler(context.Background(), webhook.Options{
		TargetBaseURL: whSrv.URL,
		Secrets:       map[string]string{"razorpay": secret},
		Rules: []webhook.EventRule{
			// Hold payment.authorized longer so payment.captured arrives first (out-of-order).
			{Event: "payment.authorized", Provider: webhook.ProviderRazorpay, Path: "/wh", DelayMS: 120},
			{Event: "payment.captured", Provider: webhook.ProviderRazorpay, Path: "/wh", DelayMS: 5, DuplicateCount: 2, DuplicateDelayMS: 15},
		},
	})
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = sched.Shutdown(shutCtx)
	}()

	stateReg := state.NewRegistry([]state.ResourceConfig{testOrdersResource(true)})
	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.chaoswh.local", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
		State:         stateReg,
		Webhooks:      sched,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	createResp, err := cli.Post("https://api.chaoswh.local/v1/orders", "application/json", nil)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	var doc map[string]any
	_ = json.NewDecoder(createResp.Body).Decode(&doc)
	_ = createResp.Body.Close()
	id := doc["id"].(string)

	for _, action := range []string{"authorize", "capture"} {
		r, err := cli.Post("https://api.chaoswh.local/v1/orders/"+id+"/"+action, "application/json", nil)
		if err != nil {
			t.Fatalf("%s failed: %v", action, err)
		}
		_, _ = io.ReadAll(r.Body)
		_ = r.Body.Close()
	}

	// Expect 4 total deliveries: 3 payment.captured (1 + 2 dupes) + 1 payment.authorized.
	for i := 0; i < 4; i++ {
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for webhook %d/4", i+1)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if hits[0].event != "payment.captured" || hits[3].event != "payment.authorized" {
		t.Fatalf("expected payment.captured before payment.authorized (out-of-order), got order=%v", hits)
	}
	if hits[0].body != hits[1].body || hits[1].body != hits[2].body || hits[0].sig != hits[1].sig {
		t.Fatalf("expected 3 identical duplicate payment.captured payloads and signatures")
	}
}

func TestE2E_DeterministicRetrySequence429(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	stateReg := state.NewRegistry([]state.ResourceConfig{testOrdersResource(true)})
	chaosEng := chaos.NewEngine([]config.ChaosRule{
		{
			Name:         "capture-rate-limit",
			Enabled:      true,
			Match:        "POST /v1/orders/:id/capture",
			FailAttempts: 2,
			FailStatus:   http.StatusTooManyRequests,
			FailHeaders:  map[string]string{"Retry-After": "1"},
		},
	})

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.retry.local", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{RouteTemplates: []string{"/v1/orders", "/v1/orders/:id", "/v1/orders/:id/capture"}}),
		Scrubber:      redact.New(),
		Store:         st,
		State:         stateReg,
		Chaos:         chaosEng,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	createResp, err := cli.Post("https://api.retry.local/v1/orders", "application/json", nil)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	var doc map[string]any
	_ = json.NewDecoder(createResp.Body).Decode(&doc)
	_ = createResp.Body.Close()
	id := doc["id"].(string)

	for attempt := 1; attempt <= 2; attempt++ {
		r, err := cli.Post("https://api.retry.local/v1/orders/"+id+"/capture", "application/json", nil)
		if err != nil {
			t.Fatalf("attempt %d failed: %v", attempt, err)
		}
		_, _ = io.ReadAll(r.Body)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusTooManyRequests || r.Header.Get("Retry-After") != "1" {
			t.Fatalf("attempt %d: got status=%d Retry-After=%q, want 429 and 1", attempt, r.StatusCode, r.Header.Get("Retry-After"))
		}
	}

	// Attempt 3 succeeds and advances state to captured.
	r3, err := cli.Post("https://api.retry.local/v1/orders/"+id+"/capture", "application/json", nil)
	if err != nil {
		t.Fatalf("attempt 3 failed: %v", err)
	}
	var capDoc map[string]any
	_ = json.NewDecoder(r3.Body).Decode(&capDoc)
	_ = r3.Body.Close()
	if r3.StatusCode != http.StatusOK || capDoc["status"] != "captured" {
		t.Fatalf("attempt 3: got status=%d doc=%v, want 200 captured", r3.StatusCode, capDoc)
	}
}

func TestE2E_MidStreamSSEDropHTTP11AndHTTP2(t *testing.T) {
	for _, useH2 := range []bool{false, true} {
		name := "http11"
		if useH2 {
			name = "http2"
		}
		t.Run(name, func(t *testing.T) {
			_, minter, clientPool := newE2ECA(t)

			upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/sibling" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"sibling":"ok"}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fl := w.(http.Flusher)
				for i := 1; i <= 30; i++ {
					_, _ = fmt.Fprintf(w, "data: {\"chunk\":%d}\n\n", i)
					fl.Flush()
					time.Sleep(5 * time.Millisecond)
				}
			}))
			upstream.EnableHTTP2 = useH2
			upstream.StartTLS()

			upURL, _ := url.Parse(upstream.URL)
			upHost, _, _ := net.SplitHostPort(upURL.Host)

			st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
			if err != nil {
				upstream.Close()
				t.Fatalf("store.Open failed: %v", err)
			}
			defer st.Close()

			canon := matcher.NewCanonicalizer(matcher.Options{})
			scrubber := redact.New()

			// Record 30-chunk SSE + sibling route cleanly (chaos never runs in record mode!).
			recURL, stopRec := startRecordReplayE2EProxy(t, minter, upHost, upstream.Certificate(), nil, proxy.PipelineOptions{
				Mode:          config.ModeRecord,
				Canonicalizer: canon,
				Scrubber:      scrubber,
				Store:         st,
				Chaos: chaos.NewEngine([]config.ChaosRule{
					{Name: "ignored-during-record", Enabled: true, Match: "/v1/sse", FailStatus: 500},
				}),
			})
			recCli := newPipelineTestClient(recURL, clientPool, useH2)
			for _, p := range []string{"/v1/sse", "/v1/sibling"} {
				r, err := recCli.Get(upstream.URL + p)
				if err != nil {
					recCli.CloseIdleConnections()
					stopRec()
					upstream.Close()
					t.Fatalf("record %s failed: %v", p, err)
				}
				_, _ = io.ReadAll(r.Body)
				_ = r.Body.Close()
			}
			recCli.CloseIdleConnections()
			stopRec()
			upstream.Close()

			// Replay with sse_drop_at_chunk: 10.
			chaosEng := chaos.NewEngine([]config.ChaosRule{
				{Name: "drop-10", Enabled: true, Match: "/v1/sse", SSEDropAtChunk: 10},
			})
			repURL, stopRep := startRecordReplayE2EProxy(t, minter, upHost, nil, nil, proxy.PipelineOptions{
				Mode:          config.ModeReplay,
				FastStream:    true,
				Canonicalizer: canon,
				Scrubber:      scrubber,
				Store:         st,
				Chaos:         chaosEng,
			})
			defer stopRep()

			cli := newPipelineTestClient(repURL, clientPool, useH2)
			defer cli.CloseIdleConnections()

			// Warm sibling first on h2 so single multiplexed TCP conn is established.
			if useH2 {
				rW, err := cli.Get(upstream.URL + "/v1/sibling")
				if err != nil {
					t.Fatalf("h2 warmup failed: %v", err)
				}
				_, _ = io.ReadAll(rW.Body)
				_ = rW.Body.Close()
			}

			resp, err := cli.Get(upstream.URL + "/v1/sse")
			if err != nil {
				t.Fatalf("GET /v1/sse failed before headers: %v", err)
			}
			reader := bufio.NewReader(resp.Body)
			chunksRead := 0
			var streamReadErr error
			for {
				line, rErr := reader.ReadString('\n')
				if strings.HasPrefix(line, "data:") {
					chunksRead++
				}
				if rErr != nil {
					streamReadErr = rErr
					break
				}
			}
			_ = resp.Body.Close()

			if chunksRead != 10 {
				t.Errorf("expected exactly 10 SSE chunks before drop, got %d (err=%v)", chunksRead, streamReadErr)
			}
			if streamReadErr == nil || streamReadErr == io.EOF {
				t.Errorf("expected abrupt stream reset error (not clean io.EOF), got %v", streamReadErr)
			}

			if useH2 {
				sibResp, err := cli.Get(upstream.URL + "/v1/sibling")
				if err != nil {
					t.Fatalf("multiplexed HTTP/2 sibling request failed after RST_STREAM: %v", err)
				}
				sibBody, _ := io.ReadAll(sibResp.Body)
				_ = sibResp.Body.Close()
				if string(sibBody) != `{"sibling":"ok"}` {
					t.Errorf("unexpected HTTP/2 sibling body %q", string(sibBody))
				}
			}
		})
	}
}

func TestE2E_MalformedJSONAndLatencyChaos(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	stateReg := state.NewRegistry([]state.ResourceConfig{testOrdersResource(true)})
	chaosEng := chaos.NewEngine([]config.ChaosRule{
		{
			Name:          "slow-corrupt",
			Enabled:       true,
			Match:         "POST /v1/orders",
			LatencyMS:     50,
			JitterMS:      20,
			MalformedJSON: true,
		},
	})

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.mal.local", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
		State:         stateReg,
		Chaos:         chaosEng,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	// 1. Latency + malformed JSON
	t0 := time.Now()
	resp, err := cli.Post("https://api.mal.local/v1/orders", "application/json", strings.NewReader(`{"amount":100}`))
	if err != nil {
		t.Fatalf("POST /v1/orders failed: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	elapsed := time.Since(t0)

	if elapsed < 45*time.Millisecond {
		t.Errorf("expected >= 45ms injected latency, got %v", elapsed)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK with malformed JSON, got %d", resp.StatusCode)
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err == nil {
		t.Fatalf("expected json.Unmarshal failure on malformed_json body %q", string(raw))
	}

	// 2. Client context cancellation aborts latency sleep cleanly.
	chaosEng.SwapRules([]config.ChaosRule{
		{Name: "long-sleep", Enabled: true, Match: "POST /v1/orders", LatencyMS: 3000},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	t1 := time.Now()
	reqCancel, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.mal.local/v1/orders", nil)
	if cancelResp, err := cli.Do(reqCancel); err == nil {
		_ = cancelResp.Body.Close()
		t.Fatal("expected request timeout during 3000ms latency chaos")
	}
	if time.Since(t1) > 500*time.Millisecond {
		t.Errorf("canceled latency request took too long (%v)", time.Since(t1))
	}
}

func TestE2E_LiveHotReloadVerification(t *testing.T) {
	caDir := t.TempDir()
	caRes, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: caDir})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	storageDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "mockforge.yaml")
	initialYAML := fmt.Sprintf(`version: 1
mode: replay
proxy:
  listen: 127.0.0.1:0
  allowlist:
    - api.hotreload.local
storage:
  dir: %s
  format: yaml
state:
  resources:
    - name: orders
      collection_path: /v1/orders
      item_template: /v1/orders/:id
      id_prefix: order_
      strict: true
chaos:
  hot_reload: true
  rules: []
`, storageDir)
	if err := os.WriteFile(cfgPath, []byte(initialYAML), 0o600); err != nil {
		t.Fatalf("write initial yaml: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addrCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- app.RunProxy(ctx, app.ProxyOptions{
			Config:     cfg,
			ConfigPath: cfgPath,
			ConfigDir:  caDir,
			LogLevel:   "warn",
			OnListen: func(addr string) {
				addrCh <- addr
			},
		})
	}()

	var bound string
	select {
	case bound = <-addrCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for RunProxy")
	}
	defer func() {
		cancel()
		<-errCh
	}()

	rootPool := x509.NewCertPool()
	rootPEM, _ := os.ReadFile(caRes.CA.CertPath)
	rootPool.AppendCertsFromPEM(rootPEM)
	proxyURL, _ := url.Parse("http://" + bound)
	cli := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: rootPool},
		},
		Timeout: 5 * time.Second,
	}
	defer cli.CloseIdleConnections()

	// Step 1: With zero chaos rules, POST /v1/orders succeeds with 200 OK.
	r1, err := cli.Post("https://api.hotreload.local/v1/orders", "application/json", nil)
	if err != nil {
		t.Fatalf("initial POST failed: %v", err)
	}
	_, _ = io.ReadAll(r1.Body)
	_ = r1.Body.Close()
	if r1.StatusCode != http.StatusOK {
		t.Fatalf("expected initial status 200, got %d", r1.StatusCode)
	}

	// Step 2: Update mockforge.yaml on disk to enable a 503 rule without restarting proxy.
	updatedYAML := strings.ReplaceAll(initialYAML, "rules: []", `rules:
    - name: live-503
      enabled: true
      match: POST /v1/orders
      fail_status: 503`)
	if err := os.WriteFile(cfgPath, []byte(updatedYAML), 0o600); err != nil {
		t.Fatalf("write updated yaml: %v", err)
	}

	// Poll briefly for the 200ms WatchFile tick to swap the atomic.Pointer snapshot.
	deadline := time.Now().Add(3 * time.Second)
	got503 := false
	for time.Now().Before(deadline) {
		r, err := cli.Post("https://api.hotreload.local/v1/orders", "application/json", nil)
		if err == nil {
			_, _ = io.ReadAll(r.Body)
			_ = r.Body.Close()
			if r.StatusCode == http.StatusServiceUnavailable {
				got503 = true
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !got503 {
		t.Fatal("expected hot-reloaded proxy to return 503 without restart")
	}
}
