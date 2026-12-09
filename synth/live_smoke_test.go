//go:build livellm

package synth

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestLiveLLMStructuredJSONRoundTrip(t *testing.T) {
	providers := []string{ProviderGemini, ProviderClaude, ProviderOpenAI}
	schema := json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"required": ["ok", "provider"],
		"properties": {
			"ok": {"type": "boolean"},
			"provider": {"type": "string"}
		}
	}`)

	ranAny := false
	for _, provider := range providers {
		provider := provider
		envVar := ProviderEnvVars[provider]
		apiKey := os.Getenv(envVar)
		t.Run(provider, func(t *testing.T) {
			if apiKey == "" {
				t.Skipf("%s not set", envVar)
			}
			ranAny = true

			cli, err := NewHTTPClient(ClientOptions{
				Provider: provider,
				APIKey:   apiKey,
				Timeout:  20 * time.Second,
			})
			if err != nil {
				t.Fatalf("NewHTTPClient(%s): %v", provider, err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			if err := cli.Ping(ctx); err != nil {
				t.Fatalf("Ping(%s): %v", provider, err)
			}

			out, err := cli.GenerateJSON(ctx, GenerateRequest{
				SystemPrompt: "Return valid JSON matching the schema.",
				UserPrompt:   "Set ok to true and provider to " + provider,
				TargetSchema: schema,
				SchemaName:   "live_smoke",
			})
			if err != nil {
				t.Fatalf("GenerateJSON(%s): %v", provider, err)
			}

			compiled, err := compileJSONSchema(schema)
			if err != nil {
				t.Fatalf("compileJSONSchema: %v", err)
			}
			if err := validateAgainstSchema(compiled, out); err != nil {
				t.Fatalf("schema validation failed for %s: %v (output=%s)", provider, err, string(out))
			}
		})
	}
	if !ranAny {
		t.Log("no live LLM API keys set; all provider subtests skipped")
	}
}
