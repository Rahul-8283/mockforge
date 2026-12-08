package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/state"
)

func TestWebhookSignersMatchProviderSpecs(t *testing.T) {
	body := []byte(`{"id":"evt_1","order_id":"order_abc"}`)
	ts := time.Unix(1733550000, 0).UTC()

	// 1. Razorpay: HMAC-SHA256(secret, raw_body) lowercase hex
	hdr, val, err := Sign(SignOptions{
		Provider: ProviderRazorpay,
		Secret:   "rzp_secret",
		RawBody:  body,
	})
	if err != nil || hdr != "X-Razorpay-Signature" {
		t.Fatalf("razorpay sign failed: hdr=%q err=%v", hdr, err)
	}
	wantRzpMAC := hmac.New(sha256.New, []byte("rzp_secret"))
	wantRzpMAC.Write(body)
	if val != hex.EncodeToString(wantRzpMAC.Sum(nil)) {
		t.Errorf("razorpay signature mismatch: got %q", val)
	}

	// 2. Stripe: t=<unix>,v1=HMAC-SHA256(secret, "<unix>." + raw_body)
	hdr, val, err = Sign(SignOptions{
		Provider:  ProviderStripe,
		Secret:    "whsec_test",
		RawBody:   body,
		Timestamp: ts,
	})
	if err != nil || hdr != "Stripe-Signature" {
		t.Fatalf("stripe sign failed: hdr=%q err=%v", hdr, err)
	}
	wantStripeMAC := hmac.New(sha256.New, []byte("whsec_test"))
	wantStripeMAC.Write([]byte("1733550000." + string(body)))
	wantStripe := "t=1733550000,v1=" + hex.EncodeToString(wantStripeMAC.Sum(nil))
	if val != wantStripe {
		t.Errorf("stripe signature = %q, want %q", val, wantStripe)
	}

	// 3. Twilio: Base64(HMAC-SHA1(auth_token, url + sorted_params))
	targetURL := "https://localhost:3000/webhooks/twilio"
	form := url.Values{"To": {"+15550001111"}, "From": {"+15559998888"}, "MessageStatus": {"delivered"}}
	hdr, val, err = Sign(SignOptions{
		Provider:   ProviderTwilio,
		Secret:     "twilio_auth_token",
		TargetURL:  targetURL,
		FormParams: form,
	})
	if err != nil || hdr != "X-Twilio-Signature" {
		t.Fatalf("twilio sign failed: hdr=%q err=%v", hdr, err)
	}
	wantTwilioMAC := hmac.New(sha1.New, []byte("twilio_auth_token"))
	wantTwilioMAC.Write([]byte(targetURL + "From+15559998888MessageStatusdeliveredTo+15550001111"))
	if val != base64.StdEncoding.EncodeToString(wantTwilioMAC.Sum(nil)) {
		t.Errorf("twilio signature mismatch: got %q", val)
	}

	// 4. Generic custom header
	hdr, val, err = Sign(SignOptions{
		Provider:   ProviderGeneric,
		Secret:     "gen_secret",
		HeaderName: "X-Custom-Sig",
		RawBody:    body,
	})
	if err != nil || hdr != "X-Custom-Sig" || len(val) != 64 {
		t.Fatalf("generic sign failed: hdr=%q val=%q err=%v", hdr, val, err)
	}
}

func TestSchedulerDeliveryDuplicateOutOfOrderAndProxyBypass(t *testing.T) {
	// Ensure HTTP_PROXY is poisoned to prove webhook client bypasses proxy env vars.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")

	type receivedHook struct {
		path string
		sig  string
		body []byte
	}
	var (
		mu       sync.Mutex
		received []receivedHook
		doneCh   = make(chan struct{}, 10)
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		received = append(received, receivedHook{
			path: r.URL.Path,
			sig:  r.Header.Get("X-Razorpay-Signature"),
			body: body,
		})
		mu.Unlock()
		doneCh <- struct{}{}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var (
		evMu   sync.Mutex
		events []proxy.TrafficEvent
	)
	sink := proxy.EventSinkFunc(func(ev proxy.TrafficEvent) {
		evMu.Lock()
		events = append(events, ev)
		evMu.Unlock()
	})

	secret := "rzp_live_secret_123"
	sched := NewScheduler(context.Background(), Options{
		TargetBaseURL: srv.URL,
		Secrets:       map[string]string{"razorpay": secret},
		EventSink:     sink,
		Rules: []EventRule{
			{
				// Hold earlier event longer to test out-of-order delivery.
				Event:    "payment.authorized",
				Provider: ProviderRazorpay,
				Path:     "/webhooks/razorpay",
				DelayMS:  250,
			},
			{
				Event:            "payment.captured",
				Provider:         ProviderRazorpay,
				Path:             "/webhooks/razorpay",
				DelayMS:          5,
				Duplicate:        true,
				DuplicateDelayMS: 20,
			},
		},
	})
	ent := &state.Entity{ID: "order_9812", Type: "orders", Status: "captured"}
	sched.Schedule("payment.authorized", ent)
	sched.Schedule("payment.captured", ent)

	// Expect 3 deliveries total: captured (1) + captured duplicate (2) + authorized (3).
	for i := 0; i < 3; i++ {
		select {
		case <-doneCh:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for webhook delivery %d/3", i+1)
		}
	}

	// Shut down scheduler so all in-flight emitEvent calls complete before inspecting events.
	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := sched.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 3 {
		t.Fatalf("expected 3 deliveries, got %d", len(received))
	}

	// Verify out-of-order: payment.captured arrived before payment.authorized.
	if !strings.Contains(string(received[0].body), `"payment.captured"`) {
		t.Errorf("expected first delivery to be payment.captured (out-of-order), got %s", string(received[0].body))
	}
	if !strings.Contains(string(received[2].body), `"payment.authorized"`) {
		t.Errorf("expected last delivery to be payment.authorized, got %s", string(received[2].body))
	}

	// Verify duplicate deliveries carry identical payload & valid HMAC signature for hydrated entity.
	if string(received[0].body) != string(received[1].body) || received[0].sig != received[1].sig {
		t.Errorf("duplicate webhook did not match original payload/signature")
	}
	for i, rec := range received {
		if !strings.Contains(string(rec.body), "order_9812") {
			t.Errorf("delivery %d missing hydrated entity ID: %s", i, string(rec.body))
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(rec.body)
		wantSig := hex.EncodeToString(mac.Sum(nil))
		if rec.sig != wantSig {
			t.Errorf("delivery %d signature invalid: got %q, want %q", i, rec.sig, wantSig)
		}
	}

	evMu.Lock()
	var sentCount, dupCount int
	for _, ev := range events {
		switch ev.Disposition {
		case proxy.DispositionWebhookSent:
			sentCount++
		case proxy.DispositionWebhookDuplicate:
			dupCount++
		}
	}
	evMu.Unlock()
	if sentCount != 2 || dupCount != 1 {
		t.Errorf("expected 2 WEBHOOK_SENT and 1 WEBHOOK_DUPLICATE events, got sent=%d dup=%d", sentCount, dupCount)
	}
}

func TestSchedulerTargetDownAndShutdownCancelPendingTimers(t *testing.T) {
	evCh := make(chan proxy.TrafficEvent, 4)
	sink := proxy.EventSinkFunc(func(ev proxy.TrafficEvent) {
		evCh <- ev
	})

	// Unreachable local target -> emits WEBHOOK_FAILED without panicking or stalling.
	sched := NewScheduler(context.Background(), Options{
		TargetBaseURL:  "http://127.0.0.1:1",
		Secrets:        map[string]string{"generic": "s"},
		RequestTimeout: 500 * time.Millisecond,
		EventSink:      sink,
		Rules: []EventRule{
			{Event: "order.failed", Provider: ProviderGeneric, Path: "/hook"},
			{Event: "order.delayed", Provider: ProviderGeneric, Path: "/hook", DelayMS: 5000},
		},
	})

	sched.Schedule("order.failed", &state.Entity{ID: "order_1", Type: "orders", Status: "failed"})
	sched.Schedule("order.delayed", &state.Entity{ID: "order_2", Type: "orders", Status: "created"})

	select {
	case ev := <-evCh:
		if ev.Disposition != proxy.DispositionWebhookFailed {
			t.Fatalf("expected WEBHOOK_FAILED for unreachable target, got %s", ev.Disposition)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for WEBHOOK_FAILED event")
	}

	// Shutdown must cancel the 5000ms delayed timer immediately.
	t0 := time.Now()
	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := sched.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	if time.Since(t0) > 1*time.Second {
		t.Fatalf("Shutdown waited too long (%v); pending timer was not canceled", time.Since(t0))
	}
}
