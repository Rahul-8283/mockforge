package synth

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/store"
)

type stubProvider struct {
	fn func(ctx context.Context, req GenerateRequest) ([]byte, error)
}

func (s stubProvider) GenerateJSON(ctx context.Context, req GenerateRequest) ([]byte, error) {
	return s.fn(ctx, req)
}

func (s stubProvider) Ping(_ context.Context) error { return nil }

func TestSynthesizerSchemaValidationAndRepairLoop(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(store.Options{Dir: dir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	// Seed an endpoint schema requiring integer amount and string id.
	inf := NewInferrer(st)
	_ = inf.ObserveCassette(context.Background(), &store.Cassette{
		Version:       1,
		Fingerprint:   "seed",
		Host:          "api.razorpay.com",
		RouteTemplate: "/v1/refunds",
		Source:        "recorded",
		Scrubbed:      true,
		RecordedAt:    time.Now().UTC().Format(time.RFC3339),
		Request:       store.RecordedRequest{Method: "POST", Path: "/v1/refunds"},
		Response:      store.RecordedResponse{Status: 200, Body: `{"id":"rfnd_1","amount":50000}`},
	})

	var calls atomic.Int32
	var sawRepairPrompt atomic.Bool

	syn, err := NewSynthesizer(SynthesizerOptions{
		Store:            st,
		Scrubber:         redact.New(),
		MaxRepairRetries: 2,
		Client: stubProvider{fn: func(_ context.Context, req GenerateRequest) ([]byte, error) {
			n := calls.Add(1)
			if n == 1 {
				// Violates integer type for "amount".
				return []byte(`{"status":200,"body":{"id":"rfnd_2","amount":"bad-string"}}`), nil
			}
			if strings.Contains(req.UserPrompt, "Previous output failed JSON Schema validation") {
				sawRepairPrompt.Store(true)
			}
			return []byte(`{"status":200,"body":{"id":"rfnd_2","amount":50000}}`), nil
		}},
	})
	if err != nil {
		t.Fatalf("NewSynthesizer failed: %v", err)
	}

	canon := matcher.NewCanonicalizer(matcher.Options{RouteTemplates: []string{"/v1/refunds"}})
	httpReq, _ := http.NewRequest(http.MethodPost, "https://api.razorpay.com/v1/refunds", strings.NewReader(`{"payment_id":"pay_1"}`))
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer raw_secret_token")
	cr := canon.Canonicalize(httpReq, []byte(`{"payment_id":"pay_1"}`))

	cassette, err := syn.Synthesize(context.Background(), SynthesisRequest{
		Canonical:  cr,
		RawHeaders: httpReq.Header,
		RawBody:    []byte(`{"payment_id":"pay_1"}`),
	})
	if err != nil {
		t.Fatalf("Synthesize failed: %v", err)
	}
	if calls.Load() != 2 || !sawRepairPrompt.Load() {
		t.Fatalf("expected 2 attempts with repair prompt, got calls=%d sawRepair=%v", calls.Load(), sawRepairPrompt.Load())
	}
	if cassette.Source != "synthesized" || !cassette.Scrubbed {
		t.Fatalf("expected source=synthesized scrubbed=true, got source=%q scrubbed=%v", cassette.Source, cassette.Scrubbed)
	}

	// Subsequent store.Get must hit immediately with zero LLM calls.
	loaded, found, err := st.Get(context.Background(), cr.Fingerprint)
	if err != nil || !found || loaded.Source != "synthesized" {
		t.Fatalf("expected persisted synthetic cassette in store, found=%v err=%v", found, err)
	}
}

func TestSynthesizerExhaustedRetriesRefusesPersistence(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(store.Options{Dir: dir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	var calls atomic.Int32
	syn, err := NewSynthesizer(SynthesizerOptions{
		Store:            st,
		MaxRepairRetries: 1,
		Client: stubProvider{fn: func(_ context.Context, _ GenerateRequest) ([]byte, error) {
			calls.Add(1)
			return []byte(`{"status":999}`), nil // Invalid status > 599 and missing body
		}},
	})
	if err != nil {
		t.Fatalf("NewSynthesizer failed: %v", err)
	}

	cr := matcher.NewCanonicalizer(matcher.Options{}).Canonicalize(
		mustNewRequest(http.MethodPost, "https://api.test/v1/items"),
		[]byte(`{}`),
	)
	if _, err := syn.Synthesize(context.Background(), SynthesisRequest{Canonical: cr}); err == nil {
		t.Fatal("expected synthesis validation failure after retries")
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 attempts (1 initial + 1 retry), got %d", calls.Load())
	}

	cassettes, _ := filepath.Glob(filepath.Join(st.CassettesDir(), "*", "*.yaml"))
	if len(cassettes) != 0 {
		t.Fatalf("expected 0 cassettes written on validation failure, got %v", cassettes)
	}
}

func TestSynthesizerSingleflightAndStreamingSSE(t *testing.T) {
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	var calls atomic.Int32
	syn, err := NewSynthesizer(SynthesizerOptions{
		Store: st,
		Client: stubProvider{fn: func(_ context.Context, _ GenerateRequest) ([]byte, error) {
			calls.Add(1)
			time.Sleep(25 * time.Millisecond)
			return []byte(`{
				"status": 200,
				"chunks": [
					{"delta_ms": 10, "data": "data: {\"token\":\"hello\"}\n\n"}
				]
			}`), nil
		}},
	})
	if err != nil {
		t.Fatalf("NewSynthesizer failed: %v", err)
	}

	body := []byte(`{"model":"gpt-4o","stream":true}`)
	req := mustNewRequest(http.MethodPost, "https://api.openai.com/v1/chat/completions")
	req.Header.Set("Content-Type", "application/json")
	cr := matcher.NewCanonicalizer(matcher.Options{}).Canonicalize(req, body)

	const callers = 10
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := syn.Synthesize(context.Background(), SynthesisRequest{
				Canonical:  cr,
				RawHeaders: req.Header,
				RawBody:    body,
			})
			if err != nil {
				errs <- err
				return
			}
			if !c.Response.Streaming || len(c.Response.Chunks) != 2 || !strings.Contains(c.Response.Chunks[1].Data, "[DONE]") {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatalf("concurrent synthesis error: %v", e)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("expected singleflight to coalesce 10 misses into 1 LLM call, got %d", calls.Load())
	}
}

func mustNewRequest(method, rawURL string) *http.Request {
	r, _ := http.NewRequest(method, rawURL, nil)
	return r
}
