package synth

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/store"
)

func TestInferrerMergesSchemasRequirednessAndConventions(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(store.Options{Dir: dir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	inf := NewInferrer(st)
	inf.Attach(st)

	samples := []*store.Cassette{
		{
			Version:       1,
			Fingerprint:   "fp1",
			Host:          "api.razorpay.com",
			RouteTemplate: "/v1/orders",
			Source:        "recorded",
			Scrubbed:      true,
			RecordedAt:    time.Now().UTC().Format(time.RFC3339),
			Request: store.RecordedRequest{
				Method: "POST",
				Path:   "/v1/orders",
				Body:   `{"amount":50000,"currency":"INR","notes":"first"}`,
			},
			Response: store.RecordedResponse{
				Status: 200,
				Body:   `{"id":"order_abc1234","payment_id":"pay_xyz9876","amount":50000,"currency":"INR","created_at":1733550000,"updated_at":"2026-12-08T06:00:00Z","metadata":null,"notes":"first"}`,
			},
		},
		{
			Version:       1,
			Fingerprint:   "fp2",
			Host:          "api.razorpay.com",
			RouteTemplate: "/v1/orders",
			Source:        "recorded",
			Scrubbed:      true,
			RecordedAt:    time.Now().UTC().Format(time.RFC3339),
			Request: store.RecordedRequest{
				Method: "POST",
				Path:   "/v1/orders",
				Body:   `{"amount":75000,"currency":"INR"}`,
			},
			Response: store.RecordedResponse{
				Status: 200,
				Body:   `{"id":"order_def5678","payment_id":"pay_uvw4321","amount":75000,"currency":"INR","created_at":1733550100,"updated_at":"2026-12-08T06:05:00Z","metadata":{"plan":"pro"}}`,
			},
		},
		{
			Version:       1,
			Fingerprint:   "fp3",
			Host:          "api.razorpay.com",
			RouteTemplate: "/v1/orders",
			Source:        "recorded",
			Scrubbed:      true,
			RecordedAt:    time.Now().UTC().Format(time.RFC3339),
			Request: store.RecordedRequest{
				Method: "POST",
				Path:   "/v1/orders",
				Body:   `{"amount":12000,"currency":"INR"}`,
			},
			Response: store.RecordedResponse{
				Status: 200,
				Body:   `{"id":"order_ghi9012","payment_id":"pay_lmn6543","amount":12000,"currency":"INR","created_at":1733550200,"updated_at":"2026-12-08T06:10:00Z","metadata":{"plan":"team"}}`,
			},
		},
		{
			Version:       1,
			Fingerprint:   "fp_err",
			Host:          "api.razorpay.com",
			RouteTemplate: "/v1/orders",
			Source:        "recorded",
			Scrubbed:      true,
			RecordedAt:    time.Now().UTC().Format(time.RFC3339),
			Request: store.RecordedRequest{
				Method: "POST",
				Path:   "/v1/orders",
				Body:   `{"amount":-1,"currency":"INR"}`,
			},
			Response: store.RecordedResponse{
				Status: 400,
				Body:   `{"error":{"code":"BAD_REQUEST_ERROR","description":"amount must be positive"}}`,
			},
		},
	}

	// Save via store.Save -> triggers async incremental schema inference.
	for _, c := range samples {
		if _, err := st.Save(context.Background(), c); err != nil {
			t.Fatalf("Save(%s) failed: %v", c.Fingerprint, err)
		}
	}
	st.WaitBackground()

	rec, found, err := st.GetSchemaRecord(context.Background(), "api.razorpay.com", "POST", "/v1/orders", store.SchemaKindResponse)
	if err != nil || !found {
		t.Fatalf("expected inferred response schema, found=%v err=%v", found, err)
	}
	if rec.SampleCount != 3 {
		t.Fatalf("expected sample_count=3, got %d", rec.SampleCount)
	}

	var schema SchemaNode
	if err := json.Unmarshal([]byte(rec.SchemaJSON), &schema); err != nil {
		t.Fatalf("unmarshal schema JSON: %v", err)
	}
	if schema.Schema != draft202012SchemaURI {
		t.Errorf("expected Draft 2020-12 $schema, got %q", schema.Schema)
	}
	if !slices.Contains(schema.Required, "id") || !slices.Contains(schema.Required, "amount") {
		t.Errorf("expected id and amount in required, got %v", schema.Required)
	}
	if slices.Contains(schema.Required, "notes") {
		t.Errorf("expected intermittent field 'notes' NOT to be required, got %v", schema.Required)
	}
	metaTypes, _ := schema.Properties["metadata"].Type.([]any)
	if len(metaTypes) != 2 {
		t.Errorf("expected union type [null, object] for metadata, got %v", schema.Properties["metadata"].Type)
	}
	if schema.Properties["id"].Pattern != `^order_[A-Za-z0-9_-]+$` {
		t.Errorf("unexpected id pattern: %q", schema.Properties["id"].Pattern)
	}
	if schema.Properties["updated_at"].Format != "date-time" {
		t.Errorf("expected date-time format on updated_at, got %q", schema.Properties["updated_at"].Format)
	}
	if schema.Conventions == nil ||
		schema.Conventions.IDPrefixes["payment_id"] != `^pay_[A-Za-z0-9_-]+$` ||
		!slices.Contains(schema.Conventions.MonetaryFields, "amount:minor-unit(INR)") ||
		schema.Conventions.TimestampFields["created_at"] != "unix-epoch" ||
		schema.Conventions.TimestampFields["updated_at"] != "rfc3339" {
		t.Errorf("unexpected conventions: %+v", schema.Conventions)
	}

	// Verify host-level error envelope capture.
	errRec, errFound, err := st.GetSchemaRecord(context.Background(), "api.razorpay.com", "*", "*", store.SchemaKindError)
	if err != nil || !errFound {
		t.Fatalf("expected host error envelope schema, found=%v err=%v", errFound, err)
	}
	if !strings.Contains(errRec.SchemaJSON, "BAD_REQUEST_ERROR") && !strings.Contains(errRec.SchemaJSON, `"error"`) {
		t.Errorf("unexpected error envelope schema: %s", errRec.SchemaJSON)
	}

	// Verify exported .mockforge/schemas/<host>.json exists and is valid JSON.
	exportPath := filepath.Join(st.SchemasDir(), "api.razorpay.com.json")
	exportBytes, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("read exported host schema %q: %v", exportPath, err)
	}
	var exportObj map[string]any
	if err := json.Unmarshal(exportBytes, &exportObj); err != nil {
		t.Fatalf("invalid exported JSON: %v", err)
	}

	// Verify RebuildAll reconstructs schemas cleanly from cassettes on disk.
	count, err := inf.RebuildAll(context.Background())
	if err != nil || count != 4 {
		t.Fatalf("RebuildAll = (%d, %v), want (4, nil)", count, err)
	}
}
