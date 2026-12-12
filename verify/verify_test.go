package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/store"
)

func TestDiffASTStructuralClassificationAndPolicy(t *testing.T) {
	baseJSON := []byte(`{
		"id": "pay_001",
		"amount": 5000,
		"status": "captured",
		"created_at": "2026-01-01T00:00:00Z",
		"customer": {"name": "Alice", "tier": "pro"},
		"items": [{"sku": "sku_1", "qty": 2}]
	}`)

	// Exact same structure with completely different dynamic scalar values -> CLEAN.
	cleanLiveJSON := []byte(`{
		"id": "pay_99999",
		"amount": 12500,
		"status": "refunded",
		"created_at": "2026-12-09T09:00:00Z",
		"customer": {"name": "Bob", "tier": "enterprise"},
		"items": [{"sku": "sku_99", "qty": 7}]
	}`)

	baseAST, err := BuildASTFromJSON(baseJSON)
	if err != nil {
		t.Fatalf("BuildASTFromJSON(base): %v", err)
	}
	cleanAST, err := BuildASTFromJSON(cleanLiveJSON)
	if err != nil {
		t.Fatalf("BuildASTFromJSON(clean): %v", err)
	}
	policy := config.Default().Verify
	if findings := DiffAST(baseAST, cleanAST, policy); len(findings) != 0 {
		t.Fatalf("expected CLEAN (0 findings) on scalar value changes, got %+v", findings)
	}

	// Drift payload: amount integer -> string, status removed, customer.tier integer,
	// items[].qty removed, receipt_url added.
	driftLiveJSON := []byte(`{
		"id": "pay_999",
		"amount": "5000",
		"created_at": "2026-12-09T09:00:00Z",
		"receipt_url": "https://example.com/receipt.pdf",
		"customer": {"name": "Alice", "tier": 3},
		"items": [{"sku": "sku_1"}]
	}`)
	driftAST, err := BuildASTFromJSON(driftLiveJSON)
	if err != nil {
		t.Fatalf("BuildASTFromJSON(drift): %v", err)
	}

	findings := DiffAST(baseAST, driftAST, policy)
	gotKinds := map[string]Finding{}
	for _, f := range findings {
		gotKinds[string(f.Kind)+":"+f.Path] = f
	}

	expect := []struct {
		key      string
		breaking bool
	}{
		{"TYPE_CHANGED:$.amount", true},
		{"REMOVED_FIELD:$.status", true},
		{"TYPE_CHANGED:$.customer.tier", true},
		{"REMOVED_FIELD:$.items[].qty", true},
		{"ADDED_FIELD:$.receipt_url", false},
	}
	for _, want := range expect {
		f, ok := gotKinds[want.key]
		if !ok {
			t.Fatalf("missing finding %s in %+v", want.key, findings)
		}
		if f.Breaking != want.breaking {
			t.Fatalf("finding %s breaking=%v, want %v", want.key, f.Breaking, want.breaking)
		}
	}

	// Optional field in inferred schema must not trigger REMOVED_FIELD if absent.
	schemaDoc := []byte(`{"type":"object","required":["id","amount"],"properties":{"id":{"type":"string"},"amount":{"type":"integer"}}}`)
	mergedBase := MergeSchemaOptionality(baseAST, schemaDoc)
	optionalRemoved := DiffAST(mergedBase, cleanAST, policy)
	if len(optionalRemoved) != 0 {
		t.Fatalf("expected 0 findings, got %+v", optionalRemoved)
	}
}

func TestRehydrateRequestInMemoryAndMissingCredentialError(t *testing.T) {
	c := &store.Cassette{
		Host:          "api.openai.com",
		RouteTemplate: "/v1/models",
		Request: store.RecordedRequest{
			Method: "GET",
			Path:   "/v1/models",
			Query:  "api_key=" + redact.PlaceholderAPIKey,
			Headers: map[string]string{
				"Authorization": redact.PlaceholderBearer,
			},
		},
	}

	// Missing env var must fail cleanly without exposing placeholder.
	_, err := RehydrateRequest(c, config.VerifyConfig{}, func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "OPENAI_API_KEY") {
		t.Fatalf("expected missing credential error naming OPENAI_API_KEY, got %v", err)
	}

	// Provided env var rehydrates strictly in memory, leaving cassette unchanged.
	cfg := config.VerifyConfig{
		Credentials: map[string]config.VerifyCredentialConfig{
			"api.openai.com": {
				QueryParams: map[string]string{"api_key": "${TEST_QP_KEY}"},
			},
		},
	}
	rehydrated, err := RehydrateRequest(c, cfg, func(k string) string {
		switch k {
		case "OPENAI_API_KEY":
			return "sk-live-inmem-123"
		case "TEST_QP_KEY":
			return "qp-secret-456"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatalf("RehydrateRequest failed: %v", err)
	}
	if rehydrated.Headers["Authorization"] != "Bearer sk-live-inmem-123" {
		t.Fatalf("unexpected Authorization header %q", rehydrated.Headers["Authorization"])
	}
	if !strings.Contains(rehydrated.Query, "api_key=qp-secret-456") {
		t.Fatalf("unexpected rehydrated query %q", rehydrated.Query)
	}
	// Original cassette must remain scrubbed.
	if c.Request.Headers["Authorization"] != redact.PlaceholderBearer {
		t.Fatalf("cassette mutated in place! got %q", c.Request.Headers["Authorization"])
	}
}

func TestVerifyRunnerSamplingMutatingGuardNonJSONAndSQLiteAudit(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(store.Options{Dir: dir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	// Seed 3 cassettes: GET /v1/orders/:id, POST /v1/charges (mutating), GET /v1/broken-html
	cassettes := []*store.Cassette{
		{
			Version:       1,
			Fingerprint:   "fp_get_order",
			Host:          "api.payments.test",
			RouteTemplate: "/v1/orders/:id",
			Source:        "recorded",
			Scrubbed:      true,
			RecordedAt:    time.Now().UTC().Format(time.RFC3339),
			Request: store.RecordedRequest{
				Method:  "GET",
				Path:    "/v1/orders/ord_1",
				Headers: map[string]string{"Authorization": redact.PlaceholderBearer},
			},
			Response: store.RecordedResponse{
				Status: 200,
				Body:   `{"id":"ord_1","amount":5000,"status":"paid"}`,
			},
		},
		{
			Version:       1,
			Fingerprint:   "fp_post_charge",
			Host:          "api.payments.test",
			RouteTemplate: "/v1/charges",
			Source:        "recorded",
			Scrubbed:      true,
			RecordedAt:    time.Now().UTC().Format(time.RFC3339),
			Request: store.RecordedRequest{
				Method:  "POST",
				Path:    "/v1/charges",
				Headers: map[string]string{"Authorization": redact.PlaceholderBearer},
				Body:    `{"amount":1000}`,
			},
			Response: store.RecordedResponse{
				Status: 201,
				Body:   `{"id":"ch_1","paid":true}`,
			},
		},
		{
			Version:       1,
			Fingerprint:   "fp_other_host",
			Host:          "api.other.test",
			RouteTemplate: "/v1/ping",
			Source:        "recorded",
			Scrubbed:      true,
			RecordedAt:    time.Now().UTC().Format(time.RFC3339),
			Request:       store.RecordedRequest{Method: "GET", Path: "/v1/ping"},
			Response:      store.RecordedResponse{Status: 200, Body: `{"pong":true}`},
		},
	}
	for _, c := range cassettes {
		if _, err := st.Save(context.Background(), c); err != nil {
			t.Fatalf("st.Save(%s): %v", c.Fingerprint, err)
		}
	}

	var postCalls atomic.Int32
	var gotAuth string
	liveSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/v1/orders/ord_1":
			w.Header().Set("Content-Type", "application/json")
			// Return non-breaking added field + type change on amount + removed status.
			_, _ = w.Write([]byte(`{"id":"ord_2","amount":"5000","receipt":"ok"}`))
		case "/v1/charges":
			postCalls.Add(1)
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("<html>502 Bad Gateway</html>"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer liveSrv.Close()

	// Run 1: default (AllowMutating=false) with host filter -> POST /v1/charges skipped, api.other.test excluded.
	rep, err := Run(context.Background(), Options{
		Store:            st,
		Config:           config.Default().Verify,
		HostFilter:       "api.payments.test",
		AllowMutating:    false,
		Strict:           true,
		BaseURLOverrides: map[string]string{"api.payments.test": liveSrv.URL},
		LookupEnv: func(k string) string {
			if k == "MOCKFORGE_VERIFY_BEARER" {
				return "live_tok_999"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("verify.Run failed: %v", err)
	}
	if gotAuth != "Bearer live_tok_999" {
		t.Fatalf("expected rehydrated Authorization header, got %q", gotAuth)
	}
	if postCalls.Load() != 0 {
		t.Fatalf("mutating POST route was called without --allow-mutating! count=%d", postCalls.Load())
	}
	if rep.TotalRoutes != 2 || rep.SkippedCount != 1 || rep.DriftCount != 1 || rep.BreakingCount != 1 || rep.Passed {
		t.Fatalf("unexpected Run 1 report: %+v", rep)
	}

	// Verify cassette YAML on disk was never modified with live_tok_999.
	matches, _ := filepath.Glob(filepath.Join(st.CassettesDir(), "*", "*.yaml"))
	for _, p := range matches {
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), "live_tok_999") {
			t.Fatalf("cassette %s leaked rehydrated token to disk!", p)
		}
	}

	// Run 2: AllowMutating=true -> hits POST /v1/charges and classifies HTML 502 as STATUS_CHANGED + NON_JSON_RESPONSE.
	rep2, err := Run(context.Background(), Options{
		Store:            st,
		Config:           config.Default().Verify,
		HostFilter:       "api.payments.test",
		AllowMutating:    true,
		Strict:           true,
		BaseURLOverrides: map[string]string{"api.payments.test": liveSrv.URL},
		LookupEnv: func(k string) string {
			if k == "MOCKFORGE_VERIFY_BEARER" {
				return "live_tok_999"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("verify.Run 2 failed: %v", err)
	}
	if postCalls.Load() != 1 {
		t.Fatalf("expected POST /v1/charges to run once with AllowMutating=true, got %d", postCalls.Load())
	}
	if rep2.DriftCount != 2 || rep2.BreakingCount != 2 || rep2.Passed {
		t.Fatalf("unexpected Run 2 report: %+v", rep2)
	}

	// Verify formatters work cleanly.
	var textBuf bytes.Buffer
	if err := FormatText(&textBuf, rep2); err != nil {
		t.Fatalf("FormatText: %v", err)
	}
	if !strings.Contains(textBuf.String(), "NON_JSON_RESPONSE") {
		t.Fatalf("expected NON_JSON_RESPONSE in text output:\n%s", textBuf.String())
	}
	var jsonBuf bytes.Buffer
	if err := FormatJSON(&jsonBuf, rep2); err != nil {
		t.Fatalf("FormatJSON: %v", err)
	}
	var decoded Report
	if err := json.Unmarshal(jsonBuf.Bytes(), &decoded); err != nil || decoded.TotalRoutes != 2 {
		t.Fatalf("invalid JSON report: err=%v decoded=%+v", err, decoded)
	}

	// Confirm both runs logged into SQLite verify_runs table.
	runs, err := st.ListVerifyRuns(context.Background(), 10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("expected 2 verify_runs rows in SQLite, got %d (err=%v)", len(runs), err)
	}
}
