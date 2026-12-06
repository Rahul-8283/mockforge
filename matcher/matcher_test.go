package matcher

import (
	"bytes"
	"context"
	"crypto/tls"
	"net/http"
	"strings"
	"testing"

	"github.com/Rahul-8283/mockforge/config"
)

func TestRouteMatcherPriorityAndParams(t *testing.T) {
	// Intentionally put wildcard first, then param, then literal to verify priority sorting.
	rm := NewRouteMatcher([]string{
		"/v1/orders/*",
		"/v1/orders/:id",
		"/v1/orders/summary",
		"/v1/users/:user_id/items/:item_id",
		"/v1/files/*filepath",
	})

	tests := []struct {
		path        string
		wantTpl     string
		wantMatched bool
		wantParams  map[string]string
	}{
		{
			path:        "/v1/orders/summary",
			wantTpl:     "/v1/orders/summary",
			wantMatched: true,
		},
		{
			path:        "/v1/orders/order_9812/",
			wantTpl:     "/v1/orders/:id",
			wantMatched: true,
			wantParams:  map[string]string{"id": "order_9812"},
		},
		{
			path:        "/v1/orders/a/b/c",
			wantTpl:     "/v1/orders/*",
			wantMatched: true,
		},
		{
			path:        "//v1//users/u_1/items/i_2",
			wantTpl:     "/v1/users/:user_id/items/:item_id",
			wantMatched: true,
			wantParams:  map[string]string{"user_id": "u_1", "item_id": "i_2"},
		},
		{
			path:        "/v1/files/2026/report.pdf",
			wantTpl:     "/v1/files/*filepath",
			wantMatched: true,
			wantParams:  map[string]string{"filepath": "2026/report.pdf"},
		},
		{
			path:        "/v1/unknown/path/",
			wantTpl:     "/v1/unknown/path",
			wantMatched: false,
		},
	}

	for _, tc := range tests {
		got := rm.Match(tc.path)
		if got.Template != tc.wantTpl || got.Matched != tc.wantMatched {
			t.Errorf("Match(%q) = (%q, matched=%v), want (%q, matched=%v)",
				tc.path, got.Template, got.Matched, tc.wantTpl, tc.wantMatched)
		}
		if len(got.Params) != len(tc.wantParams) {
			t.Errorf("Match(%q) params = %v, want %v", tc.path, got.Params, tc.wantParams)
			continue
		}
		for k, v := range tc.wantParams {
			if got.Params[k] != v {
				t.Errorf("Match(%q) param %q = %q, want %q", tc.path, k, got.Params[k], v)
			}
		}
	}
}

func TestCanonicalizeDeterminismAcrossVolatileFields(t *testing.T) {
	c := NewCanonicalizer(Options{
		RouteTemplates: []string{"/v1/orders/:id"},
	})

	req1, _ := http.NewRequest(http.MethodPost, "https://API.OpenAI.com:443/v1/chat/completions?b=2&a=1&a=0&ts=111&_t=abc", nil)
	req1.TLS = &tls.ConnectionState{}
	req1.Header.Set("Authorization", "Bearer sk-secret-111")
	req1.Header.Set("X-Request-Id", "req-1")
	req1.Header.Set("User-Agent", "sdk/1.0")
	req1.Header.Set("Content-Type", "application/json; charset=utf-8")
	req1.Header.Set("X-Custom-Tenant", "acme")
	body1 := []byte(`{
		"model": "gpt-4o-mini",
		"timestamp": 1700000000,
		"request_id": "abc-123",
		"meta": {"z": 1, "a": 2, "nonce": "n1"},
		"messages": [{"role": "user", "content": "hi"}]
	}`)

	req2, _ := http.NewRequest("post", "https://api.openai.com/v1/chat/completions?nonce=xyz&a=0&b=2&a=1", nil)
	req2.Header.Set("Authorization", "Bearer sk-secret-222")
	req2.Header.Set("X-Request-Id", "req-2")
	req2.Header.Set("Date", "Sun, 06 Dec 2026 10:00:00 GMT")
	req2.Header.Set("Cookie", "session=xyz")
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("x-custom-tenant", "acme")
	body2 := []byte(`{"messages":[{"content":"hi","role":"user"}],"meta":{"a":2,"z":1,"idempotency_key":"k1"},"model":"gpt-4o-mini","created_at":"2026-12-06T00:00:00Z"}`)

	cr1 := c.Canonicalize(req1, body1)
	cr2 := c.Canonicalize(req2, body2)

	if len(cr1.Fingerprint) != 64 {
		t.Fatalf("expected 64-char SHA-256 hex digest, got %d chars (%q)", len(cr1.Fingerprint), cr1.Fingerprint)
	}
	if cr1.Fingerprint != cr2.Fingerprint {
		t.Fatalf("expected identical fingerprints:\ncr1=%+v\ncr2=%+v", cr1, cr2)
	}
	if cr1.Host != "api.openai.com" {
		t.Errorf("expected normalized host api.openai.com, got %q", cr1.Host)
	}
}

func TestCanonicalizeNumericPrecisionAndSemanticDiffs(t *testing.T) {
	c := NewCanonicalizer(Options{})

	reqA, _ := http.NewRequest(http.MethodPost, "https://api.stripe.com/v1/charges", nil)
	reqA.Header.Set("Content-Type", "application/json")
	crInt := c.Canonicalize(reqA, []byte(`{"amount":50000,"big_id":9007199254740993,"model":"gpt-4o"}`))

	crFloat := c.Canonicalize(reqA, []byte(`{"amount":50000.0,"big_id":9007199254740993,"model":"gpt-4o"}`))
	if crInt.Fingerprint == crFloat.Fingerprint {
		t.Fatal("expected 50000 and 50000.0 to preserve exact numeric representation and produce distinct fingerprints")
	}
	if !bytes.Contains(crInt.CanonicalBody, []byte(`"big_id":9007199254740993`)) {
		t.Errorf("expected exact 64-bit integer preservation, got %s", string(crInt.CanonicalBody))
	}

	crDiffModel := c.Canonicalize(reqA, []byte(`{"amount":50000,"big_id":9007199254740993,"model":"gpt-4o-mini"}`))
	if crInt.Fingerprint == crDiffModel.Fingerprint {
		t.Fatal("expected differing semantic field 'model' to produce distinct fingerprints")
	}
}

func TestCanonicalizeIPv6FormAndBinaryBodies(t *testing.T) {
	c := NewCanonicalizer(Options{})

	reqV6, _ := http.NewRequest(http.MethodGet, "https://[::1]:443/v1/ping", nil)
	crV6 := c.Canonicalize(reqV6, nil)
	if crV6.Host != "[::1]" {
		t.Errorf("expected stripped IPv6 default port [::1], got %q", crV6.Host)
	}
	if crV6.BodyType != "empty" {
		t.Errorf("expected empty body type, got %q", crV6.BodyType)
	}

	reqForm1, _ := http.NewRequest(http.MethodPost, "http://example.com:80/token", nil)
	reqForm1.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	crForm1 := c.Canonicalize(reqForm1, []byte("b=2&a=1&a=0"))

	reqForm2, _ := http.NewRequest(http.MethodPost, "http://example.com/token", nil)
	reqForm2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	crForm2 := c.Canonicalize(reqForm2, []byte("a=0&b=2&a=1"))

	if crForm1.Fingerprint != crForm2.Fingerprint {
		t.Errorf("expected identical form-urlencoded fingerprints: %q vs %q", crForm1.Fingerprint, crForm2.Fingerprint)
	}

	reqBin, _ := http.NewRequest(http.MethodPost, "https://example.com/upload", nil)
	reqBin.Header.Set("Content-Type", "application/octet-stream")
	crBin := c.Canonicalize(reqBin, []byte{0x00, 0x01, 0xff})
	if crBin.BodyType != "binary" || len(crBin.CanonicalBody) != 3 {
		t.Errorf("expected raw binary body preserved, got type=%q len=%d", crBin.BodyType, len(crBin.CanonicalBody))
	}
}

type stubCandidateLookup struct {
	records []CandidateRecord
}

func (s stubCandidateLookup) FindCandidates(_ context.Context, _, _, _ string) ([]CandidateRecord, error) {
	return s.records, nil
}

func TestDiagnoseMissExplainsClosestRouteDifference(t *testing.T) {
	c := NewCanonicalizer(Options{
		RouteTemplates: []string{"/v1/chat/completions"},
	})

	req, _ := http.NewRequest(http.MethodPost, "https://api.openai.com/v1/chat/completions?stream=true", nil)
	req.Header.Set("Content-Type", "application/json")
	canon := c.Canonicalize(req, []byte(`{"model":"gpt-4o","temperature":0.2}`))

	lookup := stubCandidateLookup{
		records: []CandidateRecord{
			{
				Fingerprint:   "deadbeef1234",
				Host:          "api.openai.com",
				Method:        http.MethodPost,
				RouteTemplate: "/v1/chat/completions",
				Query:         "stream=false",
				ContentType:   "application/json",
				Body:          []byte(`{"model":"gpt-4o-mini","temperature":0.2}`),
			},
		},
	}

	diag, err := c.DiagnoseMiss(context.Background(), canon, lookup)
	if err != nil {
		t.Fatalf("DiagnoseMiss failed: %v", err)
	}
	if diag.CandidateCount != 1 || diag.ClosestCassette != "deadbeef1234" {
		t.Fatalf("unexpected diagnostic metadata: %+v", diag)
	}
	formatted := diag.Format()
	if !strings.Contains(formatted, `json.model: "gpt-4o" vs recorded "gpt-4o-mini"`) {
		t.Errorf("expected JSON model diff in diagnostic, got:\n%s", formatted)
	}
	if !strings.Contains(formatted, `query.stream: "true" vs recorded "false"`) {
		t.Errorf("expected query diff in diagnostic, got:\n%s", formatted)
	}
}

func TestNewFromConfigWiresIgnoreQueryParams(t *testing.T) {
	cfg := config.Default()
	cfg.Matching.IgnoreQueryParams = []string{"custom_ts"}
	c := NewFromConfig(cfg.Matching)

	r1, _ := http.NewRequest(http.MethodGet, "https://api.example.com/v1/items?custom_ts=111&limit=10", nil)
	r2, _ := http.NewRequest(http.MethodGet, "https://api.example.com/v1/items?custom_ts=222&limit=10", nil)
	if c.Canonicalize(r1, nil).Fingerprint != c.Canonicalize(r2, nil).Fingerprint {
		t.Fatal("expected custom_ts query param from config.MatchingConfig to be ignored")
	}
}
