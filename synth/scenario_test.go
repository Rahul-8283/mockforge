package synth

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rahul-8283/mockforge/config"
)

func TestScenarioCompilerValidatesGeneratesYAMLAndWarnsOnUnknownRoute(t *testing.T) {
	schemasDir := t.TempDir()
	schemaExport := `{"host":"api.razorpay.com","endpoints":[{"method":"POST","route_template":"/v1/orders/:id/capture","kind":"response"}]}`
	if err := os.WriteFile(filepath.Join(schemasDir, "api.razorpay.com.json"), []byte(schemaExport), 0o600); err != nil {
		t.Fatalf("write schema export: %v", err)
	}

	cfg := config.Default()
	cfg.Matching.RouteTemplates = []string{"/v1/orders/:id/capture"}
	cfg.Webhooks.TargetBaseURL = "http://localhost:3000"
	cfg.Webhooks.Secrets = map[string]string{"razorpay": "rzp_sec"}

	var capturedPrompt string
	compiler, err := NewScenarioCompiler(stubProvider{fn: func(_ context.Context, req GenerateRequest) ([]byte, error) {
		capturedPrompt = req.UserPrompt
		return []byte(`{
			"chaos_rules": [{
				"name": "capture-429-once",
				"enabled": true,
				"match": "POST /v1/orders/:id/capture",
				"fail_attempts": 1,
				"fail_status": 429,
				"fail_headers": {"Retry-After": "1"}
			}],
			"webhook_rules": [{
				"event": "payment.captured",
				"provider": "razorpay",
				"path": "/webhooks/razorpay",
				"duplicate": true,
				"duplicate_delay_ms": 3000
			}]
		}`), nil
	}}, nil)
	if err != nil {
		t.Fatalf("NewScenarioCompiler failed: %v", err)
	}

	compiled, err := compiler.Compile(context.Background(), CompileRequest{
		Prompt:     "first capture returns 429, retry succeeds, and razorpay webhook fires twice 3s apart",
		Config:     cfg,
		SchemasDir: schemasDir,
	})
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if !strings.Contains(capturedPrompt, "/v1/orders/:id/capture") || !strings.Contains(capturedPrompt, "razorpay") {
		t.Errorf("expected grounded route/provider context in prompt:\n%s", capturedPrompt)
	}
	if len(compiled.Warnings) != 0 {
		t.Errorf("expected 0 warnings for known route, got %v", compiled.Warnings)
	}
	if !strings.Contains(string(compiled.YAMLBytes), "capture-429-once") || !strings.Contains(string(compiled.YAMLBytes), "payment.captured") {
		t.Errorf("unexpected YAML output:\n%s", string(compiled.YAMLBytes))
	}

	// Verify ApplyScenarioToConfigFile preserves ${ENV} placeholders.
	cfgPath := filepath.Join(t.TempDir(), "mockforge.yaml")
	initial := "version: 1\nmode: replay\nproxy:\n  listen: 127.0.0.1:8899\nstorage:\n  dir: .mockforge\n  format: yaml\nwebhooks:\n  target_base_url: http://localhost:3000\n  secrets:\n    razorpay: ${MOCKFORGE_RAZORPAY_WEBHOOK_SECRET}\n"
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatalf("write initial config: %v", err)
	}
	if err := ApplyScenarioToConfigFile(cfgPath, compiled); err != nil {
		t.Fatalf("ApplyScenarioToConfigFile failed: %v", err)
	}
	mergedRaw, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(mergedRaw), "${MOCKFORGE_RAZORPAY_WEBHOOK_SECRET}") {
		t.Fatalf("expected ${ENV} placeholder preserved in merged config:\n%s", string(mergedRaw))
	}
	if !strings.Contains(string(mergedRaw), "capture-429-once") {
		t.Fatalf("expected merged chaos rule in config:\n%s", string(mergedRaw))
	}

	// Unseen route emits non-fatal warning.
	warnCompiler, _ := NewScenarioCompiler(stubProvider{fn: func(_ context.Context, _ GenerateRequest) ([]byte, error) {
		return []byte(`{"chaos_rules":[{"name":"unseen","enabled":true,"match":"/v1/brand_new","latency_ms":200}]}`), nil
	}}, nil)
	warnCompiled, err := warnCompiler.Compile(context.Background(), CompileRequest{Prompt: "slow unseen route", Config: cfg})
	if err != nil {
		t.Fatalf("Compile unseen route failed: %v", err)
	}
	if len(warnCompiled.Warnings) == 0 {
		t.Error("expected non-fatal warning for unseen route")
	}
}

func TestScenarioCompilerRejectsInvalidSchemaOutput(t *testing.T) {
	badCompiler, _ := NewScenarioCompiler(stubProvider{fn: func(_ context.Context, _ GenerateRequest) ([]byte, error) {
		return []byte(`{"chaos_rules":[{"name":"bad","enabled":true,"match":"/v1/x","fail_status":999}]}`), nil
	}}, nil)
	if _, err := badCompiler.Compile(context.Background(), CompileRequest{Prompt: "bad status", Config: config.Default()}); err == nil {
		t.Fatal("expected schema validation error for fail_status 999")
	}
}
