package e2e

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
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
	"github.com/Rahul-8283/mockforge/webhook"
)

func TestE2E_CHA01_MultiStepStatefulAndPagination(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	canon := matcher.NewCanonicalizer(matcher.Options{
		RouteTemplates: []string{"/v1/orders", "/v1/orders/:id", "/v1/orders/:id/authorize", "/v1/orders/:id/capture"},
	})
	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.state.local", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
		State:         state.NewRegistry([]state.ResourceConfig{testOrdersResource(true)}),
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	var ids []string
	for i := 0; i < 3; i++ {
		r, err := cli.Post("https://api.state.local/v1/orders", "application/json", strings.NewReader(`{"amount":1000,"currency":"INR"}`))
		if err != nil {
			t.Fatalf("create order %d failed: %v", i, err)
		}
		var doc map[string]any
		_ = json.NewDecoder(r.Body).Decode(&doc)
		_ = r.Body.Close()
		ids = append(ids, doc["id"].(string))
	}

	// Transition first order: authorize -> capture -> verify status.
	for _, step := range []struct {
		suffix string
		want   string
	}{
		{"/authorize", "authorized"},
		{"/capture", "captured"},
	} {
		r, err := cli.Post("https://api.state.local/v1/orders/"+ids[0]+step.suffix, "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("transition %s failed: %v", step.suffix, err)
		}
		var doc map[string]any
		_ = json.NewDecoder(r.Body).Decode(&doc)
		_ = r.Body.Close()
		if doc["status"] != step.want {
			t.Fatalf("expected status %q, got %v", step.want, doc["status"])
		}
	}

	// GET updated state and cursor-paginated list (limit=1 & starting_after).
	g, err := cli.Get("https://api.state.local/v1/orders/" + ids[0])
	if err != nil {
		t.Fatalf("GET order failed: %v", err)
	}
	var got map[string]any
	_ = json.NewDecoder(g.Body).Decode(&got)
	_ = g.Body.Close()
	if got["status"] != "captured" {
		t.Fatalf("expected GET status=captured, got %v", got["status"])
	}

	l1, err := cli.Get("https://api.state.local/v1/orders?limit=1")
	if err != nil {
		t.Fatalf("list page 1 failed: %v", err)
	}
	var page1 struct {
		Data    []map[string]any `json:"data"`
		HasMore bool             `json:"has_more"`
	}
	_ = json.NewDecoder(l1.Body).Decode(&page1)
	_ = l1.Body.Close()
	if len(page1.Data) != 1 || !page1.HasMore {
		t.Fatalf("unexpected page 1 pagination: %+v", page1)
	}
}

func TestE2E_CHA02_CryptographicWebhookHMAC(t *testing.T) {
	const (
		rzpSecret    = "rzp_secret_123"
		stripeSecret = "whsec_stripe_123"
		twilioToken  = "twilio_auth_123"
	)
	var (
		mu       sync.Mutex
		verified = map[string]bool{}
	)
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/wh/razorpay":
			mac := hmac.New(sha256.New, []byte(rzpSecret))
			mac.Write(raw)
			want := hex.EncodeToString(mac.Sum(nil))
			if hmac.Equal([]byte(r.Header.Get("X-Razorpay-Signature")), []byte(want)) {
				verified["razorpay"] = true
			}
		case "/wh/stripe":
			parts := strings.Split(r.Header.Get("Stripe-Signature"), ",")
			var ts, v1 string
			for _, p := range parts {
				if strings.HasPrefix(p, "t=") {
					ts = strings.TrimPrefix(p, "t=")
				} else if strings.HasPrefix(p, "v1=") {
					v1 = strings.TrimPrefix(p, "v1=")
				}
			}
			tsInt, err := strconv.ParseInt(ts, 10, 64)
			if err == nil && time.Since(time.Unix(tsInt, 0)).Abs() < 5*time.Minute {
				mac := hmac.New(sha256.New, []byte(stripeSecret))
				mac.Write([]byte(ts + "." + string(raw)))
				want := hex.EncodeToString(mac.Sum(nil))
				if hmac.Equal([]byte(v1), []byte(want)) {
					verified["stripe"] = true
				}
			}
		case "/wh/twilio":
			params, _ := url.ParseQuery(string(raw))
			keys := make([]string, 0, len(params))
			for k := range params {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			fullURL := "http://" + r.Host + r.URL.Path
			for _, k := range keys {
				fullURL += k + params.Get(k)
			}
			mac := hmac.New(sha1.New, []byte(twilioToken))
			mac.Write([]byte(fullURL))
			want := base64.StdEncoding.EncodeToString(mac.Sum(nil))
			if hmac.Equal([]byte(r.Header.Get("X-Twilio-Signature")), []byte(want)) {
				verified["twilio"] = true
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sched := webhook.NewScheduler(ctx, webhook.Options{
		TargetBaseURL: whSrv.URL,
		Secrets: map[string]string{
			"razorpay": rzpSecret,
			"stripe":   stripeSecret,
			"twilio":   twilioToken,
		},
		Rules: []webhook.EventRule{
			{Event: "payment.captured", Provider: "razorpay", Path: "/wh/razorpay", DelayMS: 5},
			{Event: "payment.captured", Provider: "stripe", Path: "/wh/stripe", DelayMS: 5},
			{Event: "payment.captured", Provider: "twilio", Path: "/wh/twilio", DelayMS: 5},
		},
	})
	sched.Schedule("payment.captured", &state.Entity{ID: "ord_hmc_1", Status: "captured"})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		ok := verified["razorpay"] && verified["stripe"] && verified["twilio"]
		mu.Unlock()
		if ok {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	t.Fatalf("expected all 3 provider HMAC verifications, got %+v", verified)
	mu.Unlock()
}

func TestE2E_CHA03_WebhookDelayDuplicateAndOutOfOrder(t *testing.T) {
	const secret = "whsec_cha03"
	var (
		mu     sync.Mutex
		events []string
	)
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		ev, _ := payload["event"].(string)
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sched := webhook.NewScheduler(ctx, webhook.Options{
		TargetBaseURL: whSrv.URL,
		Secrets:       map[string]string{"razorpay": secret},
		Rules: []webhook.EventRule{
			{Event: "payment.authorized", Provider: "razorpay", Path: "/wh", DelayMS: 120},
			{Event: "payment.captured", Provider: "razorpay", Path: "/wh", DelayMS: 10, Duplicate: true, DuplicateCount: 1, DuplicateDelayMS: 20},
		},
	})

	sched.Schedule("payment.authorized", &state.Entity{ID: "ord_1", Status: "authorized"})
	sched.Schedule("payment.captured", &state.Entity{ID: "ord_1", Status: "captured"})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(events)
		mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 3 || events[0] != "payment.captured" || events[1] != "payment.captured" || events[2] != "payment.authorized" {
		t.Fatalf("expected [payment.captured payment.captured payment.authorized], got %v", events)
	}
}

func TestE2E_CHA04_RetrySequence429AndMalformedJSON(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	canon := matcher.NewCanonicalizer(matcher.Options{
		IgnoreHeaders:  []string{"accept-encoding", "user-agent", "content-length"},
		RouteTemplates: []string{"/v1/retry", "/v1/corrupt"},
	})
	for _, route := range []string{"/v1/retry", "/v1/corrupt"} {
		req, _ := http.NewRequest(http.MethodPost, "https://api.chaos.local"+route, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		cr := canon.Canonicalize(req, []byte(`{}`))
		_, _ = st.Save(context.Background(), &store.Cassette{
			Version: 1, Fingerprint: cr.Fingerprint, Host: "api.chaos.local", RouteTemplate: route,
			Source: "recorded", Scrubbed: true, RecordedAt: time.Now().UTC().Format(time.RFC3339),
			Request:  store.RecordedRequest{Method: "POST", Path: route, Body: `{}`},
			Response: store.RecordedResponse{Status: 200, Headers: map[string]string{"Content-Type": "application/json"}, Body: `{"ok":true}`},
		})
	}

	chaosEng := chaos.NewEngine([]config.ChaosRule{
		{Name: "retry-429", Enabled: true, Match: "POST /v1/retry", FailAttempts: 2, FailStatus: 429, FailHeaders: map[string]string{"Retry-After": "1"}},
		{Name: "bad-json", Enabled: true, Match: "POST /v1/corrupt", MalformedJSON: true},
	})
	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.chaos.local", nil, nil, proxy.PipelineOptions{
		Mode: config.ModeReplay, Canonicalizer: canon, Scrubber: redact.New(), Store: st, Chaos: chaosEng,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	statuses := make([]int, 0, 3)
	for i := 0; i < 3; i++ {
		r, err := cli.Post("https://api.chaos.local/v1/retry", "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("retry attempt %d failed: %v", i+1, err)
		}
		_ = r.Body.Close()
		statuses = append(statuses, r.StatusCode)
	}
	if statuses[0] != 429 || statuses[1] != 429 || statuses[2] != 200 {
		t.Fatalf("expected [429 429 200], got %v", statuses)
	}

	badResp, err := cli.Post("https://api.chaos.local/v1/corrupt", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("POST /v1/corrupt failed: %v", err)
	}
	badBytes, _ := io.ReadAll(badResp.Body)
	_ = badResp.Body.Close()
	var doc map[string]any
	if err := json.Unmarshal(badBytes, &doc); err == nil {
		t.Fatalf("expected malformed JSON parse error, got valid JSON: %s", string(badBytes))
	}
}

func TestE2E_CHA05_MidStreamSSEDropHTTP11AndHTTP2(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	chunks := make([]store.StreamChunk, 0, 15)
	for i := 1; i <= 15; i++ {
		chunks = append(chunks, store.StreamChunk{DeltaMS: 5, Data: fmt.Sprintf("data: {\"n\":%d}\n\n", i)})
	}
	canon := matcher.NewCanonicalizer(matcher.Options{
		IgnoreHeaders:  []string{"accept-encoding", "user-agent", "content-length"},
		RouteTemplates: []string{"/v1/stream", "/v1/ok"},
	})

	reqDrop, _ := http.NewRequest(http.MethodGet, "https://api.sse-drop.local/v1/stream", nil)
	crDrop := canon.Canonicalize(reqDrop, nil)
	_, _ = st.Save(context.Background(), &store.Cassette{
		Version: 1, Fingerprint: crDrop.Fingerprint, Host: "api.sse-drop.local", RouteTemplate: "/v1/stream",
		Source: "recorded", Scrubbed: true, RecordedAt: time.Now().UTC().Format(time.RFC3339),
		Request:  store.RecordedRequest{Method: "GET", Path: "/v1/stream"},
		Response: store.RecordedResponse{Status: 200, Streaming: true, Headers: map[string]string{"Content-Type": "text/event-stream"}, Chunks: chunks},
	})

	reqOK, _ := http.NewRequest(http.MethodGet, "https://api.sse-drop.local/v1/ok", nil)
	crOK := canon.Canonicalize(reqOK, nil)
	_, _ = st.Save(context.Background(), &store.Cassette{
		Version: 1, Fingerprint: crOK.Fingerprint, Host: "api.sse-drop.local", RouteTemplate: "/v1/ok",
		Source: "recorded", Scrubbed: true, RecordedAt: time.Now().UTC().Format(time.RFC3339),
		Request:  store.RecordedRequest{Method: "GET", Path: "/v1/ok"},
		Response: store.RecordedResponse{Status: 200, Headers: map[string]string{"Content-Type": "application/json"}, Body: `{"healthy":true}`},
	})

	chaosEng := chaos.NewEngine([]config.ChaosRule{
		{Name: "drop-5", Enabled: true, Match: "GET /v1/stream", SSEDropAtChunk: 5},
	})
	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.sse-drop.local", nil, nil, proxy.PipelineOptions{
		Mode: config.ModeReplay, FastStream: true, Canonicalizer: canon, Scrubber: redact.New(), Store: st, Chaos: chaosEng,
	})
	defer stopProxy()

	for _, h2 := range []bool{false, true} {
		cli := newPipelineTestClient(proxyURL, clientPool, h2)
		resp, err := cli.Get("https://api.sse-drop.local/v1/stream")
		if err != nil {
			cli.CloseIdleConnections()
			t.Fatalf("GET stream (h2=%v) failed: %v", h2, err)
		}
		sc := bufio.NewScanner(resp.Body)
		seen := 0
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "data:") {
				seen++
			}
		}
		scanErr := sc.Err()
		_ = resp.Body.Close()
		if seen != 5 || scanErr == nil {
			cli.CloseIdleConnections()
			t.Fatalf("h2=%v: expected 5 chunks + stream abort error, got seen=%d err=%v", h2, seen, scanErr)
		}

		// Sibling HTTP/2 or HTTP/1.1 request remains healthy.
		rOK, err := cli.Get("https://api.sse-drop.local/v1/ok")
		if err != nil || rOK.StatusCode != 200 {
			cli.CloseIdleConnections()
			t.Fatalf("sibling request failed (h2=%v): status=%v err=%v", h2, rOK, err)
		}
		_ = rOK.Body.Close()
		cli.CloseIdleConnections()
	}
}

func TestE2E_CHA06_LiveConfigHotReloadAndRollback(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	canon := matcher.NewCanonicalizer(matcher.Options{
		IgnoreHeaders:  []string{"accept-encoding", "user-agent", "content-length"},
		RouteTemplates: []string{"/v1/hot"},
	})
	req, _ := http.NewRequest(http.MethodGet, "https://api.hot.local/v1/hot", nil)
	cr := canon.Canonicalize(req, nil)
	_, _ = st.Save(context.Background(), &store.Cassette{
		Version: 1, Fingerprint: cr.Fingerprint, Host: "api.hot.local", RouteTemplate: "/v1/hot",
		Source: "recorded", Scrubbed: true, RecordedAt: time.Now().UTC().Format(time.RFC3339),
		Request:  store.RecordedRequest{Method: "GET", Path: "/v1/hot"},
		Response: store.RecordedResponse{Status: 200, Body: `{"ok":true}`},
	})

	cfgPath := filepath.Join(t.TempDir(), "mockforge.yaml")
	_ = os.WriteFile(cfgPath, []byte("version: 1\nmode: replay\nproxy:\n  listen: 127.0.0.1:0\nchaos:\n  hot_reload: true\n  rules: []\n"), 0o600)

	chaosEng := chaos.NewEngine(nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var warnCount atomic.Int32
	go chaosEng.WatchFile(ctx, cfgPath, 25*time.Millisecond, func(string) { warnCount.Add(1) })

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.hot.local", nil, nil, proxy.PipelineOptions{
		Mode: config.ModeReplay, Canonicalizer: canon, Scrubber: redact.New(), Store: st, Chaos: chaosEng,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	checkStatus := func() int {
		r, err := cli.Get("https://api.hot.local/v1/hot")
		if err != nil {
			t.Fatalf("GET /v1/hot: %v", err)
		}
		_ = r.Body.Close()
		return r.StatusCode
	}
	if s := checkStatus(); s != 200 {
		t.Fatalf("expected 200 initially, got %d", s)
	}

	// Enable 503 rule live.
	_ = os.WriteFile(cfgPath, []byte("version: 1\nmode: replay\nproxy:\n  listen: 127.0.0.1:0\nchaos:\n  hot_reload: true\n  rules:\n    - name: hot-503\n      enabled: true\n      match: GET /v1/hot\n      fail_status: 503\n"), 0o600)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if checkStatus() == 503 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if s := checkStatus(); s != 503 {
		t.Fatalf("expected hot-reloaded 503, got %d", s)
	}

	// Write malformed YAML -> logs warning and retains prior valid 503 rule.
	_ = os.WriteFile(cfgPath, []byte("version: [broken"), 0o600)
	time.Sleep(80 * time.Millisecond)
	if warnCount.Load() == 0 {
		t.Fatal("expected hot-reload warning on malformed YAML")
	}
	if s := checkStatus(); s != 503 {
		t.Fatalf("expected prior valid 503 rule retained after malformed YAML, got %d", s)
	}
}
