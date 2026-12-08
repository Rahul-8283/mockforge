package synth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Rahul-8283/mockforge/redact"
)

func TestHTTPClientProvidersProxyBypassAndPreLLMScrubbing(t *testing.T) {
	// Poison ambient proxy env vars to prove LLM client bypasses MockForge's proxy.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")

	rawSecret := "sk-" + "1234567890abcdefghij1234"
	targetSchema := json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"id":{"type":"string"}}}`)

	tests := []struct {
		provider string
		wantPath string
		checkReq func(t *testing.T, r *http.Request, body []byte)
		respJSON string
	}{
		{
			provider: ProviderGemini,
			wantPath: "/v1beta/models/gemini-2.5-flash:generateContent",
			checkReq: func(t *testing.T, r *http.Request, body []byte) {
				if r.Header.Get("x-goog-api-key") != "test-key" {
					t.Errorf("missing x-goog-api-key header")
				}
				if !strings.Contains(string(body), `"responseMimeType":"application/json"`) {
					t.Errorf("expected responseMimeType in Gemini payload: %s", string(body))
				}
				if strings.Contains(string(body), `"$schema"`) {
					t.Errorf("expected $schema stripped for Gemini responseSchema: %s", string(body))
				}
			},
			respJSON: `{"candidates":[{"content":{"parts":[{"text":"{\"id\":\"ref_1\"}"}]}}]}`,
		},
		{
			provider: ProviderClaude,
			wantPath: "/v1/messages",
			checkReq: func(t *testing.T, r *http.Request, body []byte) {
				if r.Header.Get("x-api-key") != "test-key" || r.Header.Get("anthropic-version") == "" {
					t.Errorf("missing Claude auth/version headers")
				}
				if !strings.Contains(string(body), `"tool_choice":{"name":"refund_schema","type":"tool"}`) {
					t.Errorf("expected forced tool_choice in Claude payload: %s", string(body))
				}
			},
			respJSON: `{"content":[{"type":"tool_use","input":{"id":"ref_1"}}]}`,
		},
		{
			provider: ProviderOpenAI,
			wantPath: "/v1/chat/completions",
			checkReq: func(t *testing.T, r *http.Request, body []byte) {
				if r.Header.Get("Authorization") != "Bearer test-key" {
					t.Errorf("missing OpenAI Bearer header")
				}
				if !strings.Contains(string(body), `"type":"json_schema"`) {
					t.Errorf("expected response_format json_schema in OpenAI payload: %s", string(body))
				}
			},
			respJSON: `{"choices":[{"message":{"content":"{\"id\":\"ref_1\"}"}}]}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.provider, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					w.WriteHeader(http.StatusOK)
					return
				}
				if r.URL.Path != tc.wantPath {
					t.Errorf("path = %q, want %q", r.URL.Path, tc.wantPath)
				}
				raw, _ := io.ReadAll(r.Body)
				if strings.Contains(string(raw), rawSecret) {
					t.Fatalf("raw secret leaked in outbound %s prompt: %s", tc.provider, string(raw))
				}
				if !strings.Contains(string(raw), redact.PlaceholderOpenAIKey) {
					t.Errorf("expected redacted placeholder in prompt: %s", string(raw))
				}
				tc.checkReq(t, r, raw)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.respJSON)
			}))
			defer srv.Close()

			cli, err := NewHTTPClient(ClientOptions{
				Provider: tc.provider,
				APIKey:   "test-key",
				BaseURL:  srv.URL,
			})
			if err != nil {
				t.Fatalf("NewHTTPClient(%s) failed: %v", tc.provider, err)
			}

			if err := cli.Ping(context.Background()); err != nil {
				t.Fatalf("Ping(%s) failed: %v", tc.provider, err)
			}

			out, err := cli.GenerateJSON(context.Background(), GenerateRequest{
				SystemPrompt: "Generate API mock JSON.",
				UserPrompt:   "Request used token " + rawSecret,
				TargetSchema: targetSchema,
				SchemaName:   "refund_schema",
			})
			if err != nil {
				t.Fatalf("GenerateJSON(%s) failed: %v", tc.provider, err)
			}
			var parsed map[string]string
			if err := json.Unmarshal(out, &parsed); err != nil || parsed["id"] != "ref_1" {
				t.Fatalf("unexpected output for %s: %q (err=%v)", tc.provider, string(out), err)
			}
		})
	}
}

func TestHTTPClientMissingKeyAndScrubHTTPContext(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	cli, err := NewHTTPClient(ClientOptions{Provider: ProviderGemini})
	if err != nil {
		t.Fatalf("NewHTTPClient failed: %v", err)
	}
	if _, err := cli.GenerateJSON(context.Background(), GenerateRequest{UserPrompt: "hi"}); err == nil || !strings.Contains(err.Error(), "GEMINI_API_KEY") {
		t.Fatalf("expected missing GEMINI_API_KEY error, got: %v", err)
	}

	h := http.Header{
		"Authorization": []string{"Bearer super-secret-jwt"},
		"Content-Type":  []string{"application/json"},
	}
	ctxStr := ScrubHTTPContext(nil, "POST", "api.stripe.com", "/v1/refunds", "api_key=raw_123", h, []byte(`{"secret":"s_123","amount":500}`))
	for _, leaked := range []string{"super-secret-jwt", "raw_123", "s_123"} {
		if strings.Contains(ctxStr, leaked) {
			t.Fatalf("ScrubHTTPContext leaked %q in:\n%s", leaked, ctxStr)
		}
	}
	if !strings.Contains(ctxStr, redact.PlaceholderBearer) || !strings.Contains(ctxStr, redact.PlaceholderSecret) {
		t.Fatalf("expected redaction placeholders in:\n%s", ctxStr)
	}
}
