package redact

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

func TestScrubHeadersPass1(t *testing.T) {
	s := New()
	h := http.Header{
		"Authorization":        []string{"Bearer super-secret-jwt-value"},
		"Proxy-Authorization":  []string{"Basic dXNlcjpwYXNz"},
		"X-Api-Key":            []string{"key-12345"},
		"Api-Key":              []string{"key-67890"},
		"Cookie":               []string{"session=abc123"},
		"Set-Cookie":           []string{"session=abc123; HttpOnly"},
		"X-Razorpay-Signature": []string{"sig_rzp"},
		"Stripe-Signature":     []string{"t=123,v1=sig"},
		"X-Twilio-Signature":   []string{"sig_tw"},
		"X-Custom-Header":      []string{"normal-value"},
	}

	got := s.ScrubHeaders(h)
	want := map[string]string{
		"Authorization":        PlaceholderBearer,
		"Proxy-Authorization":  PlaceholderBearer,
		"X-Api-Key":            PlaceholderAPIKey,
		"Api-Key":              PlaceholderAPIKey,
		"Cookie":               PlaceholderCookie,
		"Set-Cookie":           PlaceholderCookie,
		"X-Razorpay-Signature": PlaceholderSignature,
		"Stripe-Signature":     PlaceholderSignature,
		"X-Twilio-Signature":   PlaceholderSignature,
		"X-Custom-Header":      "normal-value",
	}

	for k, w := range want {
		if g := got.Get(k); g != w {
			t.Errorf("header %s = %q, want %q", k, g, w)
		}
	}
	if h.Get("Authorization") != "Bearer super-secret-jwt-value" {
		t.Error("ScrubHeaders mutated input header map")
	}
}

func TestScrubProviderTokensPass2(t *testing.T) {
	s := New()

	// Construct test tokens via concatenation so static scanners don't treat test fixtures as live keys.
	corpus := []struct {
		name string
		raw  string
		want string
	}{
		{"openai", "sk-" + "1234567890abcdefghij1234", PlaceholderOpenAIKey},
		{"openai-proj", "sk-proj-" + "abcdef1234567890ABCD", PlaceholderOpenAIKey},
		{"stripe-live", "sk_live_" + "1234567890abcdef12", PlaceholderStripeKey},
		{"stripe-test", "sk_test_" + "1234567890abcdef12", PlaceholderStripeKey},
		{"stripe-rk", "rk_live_" + "1234567890abcdef12", PlaceholderStripeKey},
		{"stripe-whsec", "whsec_" + "1234567890abcdef12", PlaceholderStripeKey},
		{"razorpay-live", "rzp_live_" + "1234567890ab", PlaceholderRazorpayKey},
		{"razorpay-test", "rzp_test_" + "1234567890ab", PlaceholderRazorpayKey},
		{"google", "AIza" + "SyDaBcDeFgHiJkLmNoPqRsTuVwXyZ", PlaceholderGoogleKey},
		{"slack", "xoxb-" + "1234567890-abcdef", PlaceholderSlackToken},
		{"aws", "AKIA" + "IOSFODNN7EXAMPLE", PlaceholderAWSKey},
		{"jwt", "eyJhbGciOiJIUzI1NiJ9" + ".eyJzdWIiOiIxMjM0NTY3ODkwIn0" + ".SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c", PlaceholderJWT},
	}

	for _, tc := range corpus {
		t.Run(tc.name, func(t *testing.T) {
			out := s.ScrubText("prefix " + tc.raw + " suffix")
			if strings.Contains(out, tc.raw) {
				t.Fatalf("raw token leaked in output: %q", out)
			}
			if !strings.Contains(out, tc.want) {
				t.Fatalf("expected placeholder %q, got %q", tc.want, out)
			}
		})
	}
}

func TestScrubSensitiveKeysAndQueryPass3(t *testing.T) {
	s := New()

	query := s.ScrubQuery("model=gpt-4o&api_key=rawkey123&refresh_token=rt_123&empty=")
	if strings.Contains(query, "rawkey123") || strings.Contains(query, "rt_123") {
		t.Fatalf("query secrets leaked: %q", query)
	}
	if !strings.Contains(query, "model=gpt-4o") {
		t.Fatalf("non-sensitive query param missing: %q", query)
	}

	jsonBody := []byte(`{
		"model": "gpt-4o-mini",
		"amount": 50000,
		"usage": {"prompt_tokens": 12},
		"auth": {
			"client_secret": "cs_12345",
			"webhook_secret": "wh_12345",
			"password": "hunter2",
			"private_key": "pem_data",
			"access_key": "ak_data",
			"token": "tok_data",
			"empty_secret": ""
		}
	}`)
	scrubbed := string(s.ScrubBody("application/json", jsonBody))
	for _, leaked := range []string{"cs_12345", "wh_12345", "hunter2", "pem_data", "ak_data", "tok_data"} {
		if strings.Contains(scrubbed, leaked) {
			t.Fatalf("JSON secret %q leaked in %s", leaked, scrubbed)
		}
	}
	for _, preserved := range []string{`"model":"gpt-4o-mini"`, `"amount":50000`, `"prompt_tokens":12`, `"empty_secret":""`} {
		if !strings.Contains(scrubbed, preserved) {
			t.Errorf("expected %s preserved in %s", preserved, scrubbed)
		}
	}
}

func TestScrubEntropyAndSafeExemptionsPass4(t *testing.T) {
	s := New()

	highEntropySecret := "9fK2mP8qR4vW7xZ1bN6cL3jH5tY0dG"
	uuid := "550e8400-e29b-41d4-a716-446655440000"
	isoTS := "2026-12-06T10:39:34.123Z"
	httpsURL := "https://api.openai.com/v1/chat/completions"
	sha256Hex := "5ef2a64e635a17621de3bdf5c50246a6e8701e66e7c184d7e5361bb4b3a94b10"
	prose := "The quick brown fox jumps over the lazy dog in production."

	input := strings.Join([]string{
		highEntropySecret,
		uuid,
		isoTS,
		httpsURL,
		sha256Hex,
		prose,
	}, " ")

	out := s.ScrubText(input)
	if strings.Contains(out, highEntropySecret) {
		t.Fatalf("high-entropy secret leaked in %q", out)
	}
	if !strings.Contains(out, PlaceholderHighEntropy) {
		t.Fatalf("expected %s in %q", PlaceholderHighEntropy, out)
	}
	for _, safe := range []string{uuid, isoTS, httpsURL, sha256Hex, prose} {
		if !strings.Contains(out, safe) {
			t.Errorf("safe value %q was over-redacted in %q", safe, out)
		}
	}
}

func TestScrubSSEChunk(t *testing.T) {
	s := New()

	chunk := []byte("event: message\ndata: {\"token\":\"tok_secret_123\",\"text\":\"hello\",\"key\":\"sk-" + "1234567890abcdefghij1234\"}\n\ndata: [DONE]\n\n")
	got := string(s.ScrubSSEChunk(chunk))

	if strings.Contains(got, "tok_secret_123") || strings.Contains(got, "1234567890abcdefghij1234") {
		t.Fatalf("SSE chunk leaked secret: %q", got)
	}
	if !strings.Contains(got, PlaceholderSecret) || !strings.Contains(got, PlaceholderOpenAIKey) {
		t.Fatalf("expected typed placeholders in SSE chunk: %q", got)
	}
	if !strings.Contains(got, "data: [DONE]") || !strings.Contains(got, `"text":"hello"`) {
		t.Fatalf("expected normal SSE content and [DONE] preserved: %q", got)
	}

	if s.ContainsSecret(got) {
		t.Fatalf("ContainsSecret reported true on already-scrubbed chunk: %q", got)
	}
	if !s.ContainsSecret(string(chunk)) {
		t.Fatal("ContainsSecret failed to detect secret in raw chunk")
	}

	bin := []byte{0x00, 0x01, 0xff}
	if !bytes.Equal(s.ScrubBody("application/octet-stream", bin), bin) {
		t.Fatal("binary body should not be modified")
	}
}
