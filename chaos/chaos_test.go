package chaos

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/config"
)

func TestChaosLatencyJitterAndContextCancel(t *testing.T) {
	e := NewEngine([]config.ChaosRule{
		{
			Name:      "slow-chat",
			Enabled:   true,
			Match:     "POST /v1/chat/*",
			LatencyMS: 35,
			JitterMS:  25,
		},
	})

	t0 := time.Now()
	dec := e.EvaluatePreResponse(context.Background(), http.MethodPost, "api.openai.com", "/v1/chat/completions", "/v1/chat/completions")
	elapsed := time.Since(t0)
	if !dec.Matched || dec.Aborted {
		t.Fatalf("expected matched non-aborted decision, got %+v", dec)
	}
	if elapsed < 30*time.Millisecond {
		t.Errorf("expected >= 30ms latency, got %v", elapsed)
	}

	// Context cancellation aborts latency sleep immediately.
	eSlow := NewEngine([]config.ChaosRule{
		{Name: "very-slow", Enabled: true, Match: "/v1/slow", LatencyMS: 3000},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	t1 := time.Now()
	decCancel := eSlow.EvaluatePreResponse(ctx, http.MethodGet, "example.com", "/v1/slow", "/v1/slow")
	if !decCancel.Aborted || time.Since(t1) > 1500*time.Millisecond {
		t.Fatalf("expected fast abort on canceled context, got aborted=%v elapsed=%v", decCancel.Aborted, time.Since(t1))
	}
}

func TestChaosRetryCountersAndRateLimit429(t *testing.T) {
	e := NewEngine([]config.ChaosRule{
		{
			Name:         "capture-429",
			Enabled:      true,
			Match:        "POST /v1/orders/:id/capture",
			FailAttempts: 2,
			FailStatus:   http.StatusTooManyRequests,
			FailHeaders:  map[string]string{"Retry-After": "1"},
		},
	})

	for attempt := 1; attempt <= 2; attempt++ {
		dec := e.EvaluatePreResponse(context.Background(), http.MethodPost, "api.razorpay.com", "/v1/orders/order_1/capture", "/v1/orders/:id/capture")
		if dec.InjectStatus != http.StatusTooManyRequests {
			t.Fatalf("attempt %d: expected 429, got %d", attempt, dec.InjectStatus)
		}
		rec := httptest.NewRecorder()
		WriteStatusFault(rec, dec)
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" {
			t.Fatalf("attempt %d: unexpected 429 response code=%d Retry-After=%q", attempt, rec.Code, rec.Header().Get("Retry-After"))
		}
	}

	// Attempt 3 succeeds.
	dec3 := e.EvaluatePreResponse(context.Background(), http.MethodPost, "api.razorpay.com", "/v1/orders/order_1/capture", "/v1/orders/:id/capture")
	if dec3.InjectStatus != 0 {
		t.Fatalf("attempt 3: expected 0 fault status (pass), got %d", dec3.InjectStatus)
	}

	// ResetRuleCounter re-arms the retry sequence.
	e.ResetRuleCounter("capture-429")
	decReset := e.EvaluatePreResponse(context.Background(), http.MethodPost, "api.razorpay.com", "/v1/orders/order_1/capture", "/v1/orders/:id/capture")
	if decReset.InjectStatus != http.StatusTooManyRequests {
		t.Fatalf("after ResetRuleCounter: expected 429, got %d", decReset.InjectStatus)
	}

	// Instance scope isolates retry counters across distinct order IDs.
	eInst := NewEngine([]config.ChaosRule{
		{
			Name:         "per-order-429",
			Enabled:      true,
			Match:        "POST /v1/orders/:id/capture",
			FailAttempts: 1,
			FailStatus:   http.StatusTooManyRequests,
			CounterScope: "instance",
		},
	})
	if d := eInst.EvaluatePreResponse(context.Background(), http.MethodPost, "api.razorpay.com", "/v1/orders/order_1/capture", "/v1/orders/:id/capture"); d.InjectStatus != 429 {
		t.Fatalf("order_1 attempt 1: expected 429, got %d", d.InjectStatus)
	}
	if d := eInst.EvaluatePreResponse(context.Background(), http.MethodPost, "api.razorpay.com", "/v1/orders/order_1/capture", "/v1/orders/:id/capture"); d.InjectStatus != 0 {
		t.Fatalf("order_1 attempt 2: expected 0, got %d", d.InjectStatus)
	}
	if d := eInst.EvaluatePreResponse(context.Background(), http.MethodPost, "api.razorpay.com", "/v1/orders/order_2/capture", "/v1/orders/:id/capture"); d.InjectStatus != 429 {
		t.Fatalf("order_2 attempt 1: expected separate counter 429, got %d", d.InjectStatus)
	}
}

func TestChaosCorruptJSONAndProtocolAborts(t *testing.T) {
	bad := CorruptJSON([]byte(`{"id":"order_1","status":"captured","amount":50000}`))
	var parsed any
	if err := json.Unmarshal(bad, &parsed); err == nil {
		t.Fatalf("expected CorruptJSON output %q to fail json.Unmarshal", string(bad))
	}

	// HTTP/1.1 mid-body TCP reset
	h1Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeMidBodyTCPReset(w, r, http.StatusOK, map[string]string{"Content-Type": "application/json"}, []byte(`{"hello":"world"}`))
	}))
	defer h1Srv.Close()

	resp, err := http.Get(h1Srv.URL)
	if err == nil {
		_, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr == nil {
			t.Fatal("expected HTTP/1.1 mid-body TCP reset to fail client read")
		}
	}

	// HTTP/2 RST_STREAM abort leaves sibling multiplexed stream unaffected.
	h2Srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/abort" {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "partial")
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			AbortConnection(w, r)
			return
		}
		_, _ = io.WriteString(w, "sibling-ok")
	}))
	h2Srv.EnableHTTP2 = true
	h2Srv.StartTLS()
	defer h2Srv.Close()

	cli := h2Srv.Client()
	tr := cli.Transport.(*http.Transport)
	tr.ForceAttemptHTTP2 = true

	// Warm up h2 connection.
	rWarm, err := cli.Get(h2Srv.URL + "/ok")
	if err != nil {
		t.Fatalf("h2 warmup failed: %v", err)
	}
	_, _ = io.ReadAll(rWarm.Body)
	_ = rWarm.Body.Close()

	// Trigger RST_STREAM on /abort and verify sibling /ok still succeeds on same h2 connection.
	rAbort, err := cli.Get(h2Srv.URL + "/abort")
	if err == nil {
		_, err = io.ReadAll(rAbort.Body)
		_ = rAbort.Body.Close()
	}
	if err == nil {
		t.Fatal("expected stream error on HTTP/2 RST_STREAM /abort")
	}

	rSib, err := cli.Get(h2Srv.URL + "/ok")
	if err != nil {
		t.Fatalf("sibling HTTP/2 request failed after RST_STREAM: %v", err)
	}
	sibBody, _ := io.ReadAll(rSib.Body)
	_ = rSib.Body.Close()
	if string(sibBody) != "sibling-ok" {
		t.Fatalf("unexpected sibling body %q", string(sibBody))
	}
}

func TestChaosConcurrentSwapAndInvalidReloadRollback(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "mockforge.yaml")
	validYAML := `version: 1
mode: replay
proxy:
  listen: 127.0.0.1:8899
chaos:
  hot_reload: true
  rules:
    - name: initial-503
      enabled: true
      match: /v1/orders
      fail_status: 503
`
	if err := os.WriteFile(cfgPath, []byte(validYAML), 0o600); err != nil {
		t.Fatalf("write valid config: %v", err)
	}

	e := NewEngine(nil)
	if err := e.ReloadFromFile(cfgPath, nil); err != nil {
		t.Fatalf("initial ReloadFromFile failed: %v", err)
	}
	if dec := e.EvaluatePreResponse(context.Background(), http.MethodGet, "api.test", "/v1/orders", "/v1/orders"); dec.InjectStatus != 503 {
		t.Fatalf("expected 503 after initial reload, got %d", dec.InjectStatus)
	}

	// Write invalid YAML -> ReloadFromFile warns and preserves previous 503 rule.
	if err := os.WriteFile(cfgPath, []byte("version: [\nbad_yaml"), 0o600); err != nil {
		t.Fatalf("write invalid config: %v", err)
	}
	var warnMsg string
	if err := e.ReloadFromFile(cfgPath, func(msg string) { warnMsg = msg }); err == nil {
		t.Fatal("expected error for invalid YAML reload")
	}
	if !strings.Contains(warnMsg, "keeping previous rules") {
		t.Errorf("expected rollback warning, got %q", warnMsg)
	}
	if dec := e.EvaluatePreResponse(context.Background(), http.MethodGet, "api.test", "/v1/orders", "/v1/orders"); dec.InjectStatus != 503 {
		t.Fatalf("expected preserved 503 rule after failed reload, got %d", dec.InjectStatus)
	}

	// Concurrent SwapRules + EvaluatePreResponse under -race.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if id%2 == 0 {
					e.SwapRules([]config.ChaosRule{{
						Name:       fmt.Sprintf("r-%d", j),
						Enabled:    true,
						Match:      "/v1/orders",
						FailStatus: 429,
					}})
				} else {
					_ = e.EvaluatePreResponse(context.Background(), http.MethodGet, "api.test", "/v1/orders", "/v1/orders")
				}
			}
		}(i)
	}
	wg.Wait()
}
