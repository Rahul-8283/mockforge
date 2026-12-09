package synth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Rahul-8283/mockforge/redact"
)

// Supported LLM provider names.
const (
	ProviderGemini = "gemini"
	ProviderClaude = "claude"
	ProviderOpenAI = "openai"

	defaultClientTimeout = 20 * time.Second
	defaultAnthropicVer  = "2023-06-01"
)

// DefaultModels maps each supported provider to its default fast structured-JSON model.
var DefaultModels = map[string]string{
	ProviderGemini: "gemini-2.5-flash",
	ProviderClaude: "claude-sonnet-4-20250514",
	ProviderOpenAI: "gpt-4o-mini",
}

// ProviderEnvVars maps each provider to its standard API key environment variable.
var ProviderEnvVars = map[string]string{
	ProviderGemini: "GEMINI_API_KEY",
	ProviderClaude: "ANTHROPIC_API_KEY",
	ProviderOpenAI: "OPENAI_API_KEY",
}

var defaultBaseURLs = map[string]string{
	ProviderGemini: "https://generativelanguage.googleapis.com",
	ProviderClaude: "https://api.anthropic.com",
	ProviderOpenAI: "https://api.openai.com",
}

// GenerateRequest describes a single structured-JSON LLM synthesis or compilation call.
type GenerateRequest struct {
	SystemPrompt string
	UserPrompt   string
	TargetSchema json.RawMessage
	SchemaName   string
}

// ProviderClient abstracts structured-JSON generation across Gemini, Claude, and OpenAI.
type ProviderClient interface {
	GenerateJSON(ctx context.Context, req GenerateRequest) ([]byte, error)
	Ping(ctx context.Context) error
}

// ClientOptions configures a direct (proxy-bypassing) LLM HTTP client.
type ClientOptions struct {
	Provider string
	Model    string
	APIKey   string
	BaseURL  string // Optional override for testing with httptest.Server.
	Timeout  time.Duration
	Scrubber *redact.Scrubber
}

// HTTPClient implements ProviderClient over net/http with Proxy: nil and pre-LLM redaction.
type HTTPClient struct {
	provider string
	model    string
	apiKey   string
	baseURL  string
	httpCli  *http.Client
	scrubber *redact.Scrubber
}

// NewHTTPClient creates a proxy-bypassing, secret-scrubbing LLM client for opts.Provider.
func NewHTTPClient(opts ClientOptions) (*HTTPClient, error) {
	provider := strings.ToLower(strings.TrimSpace(opts.Provider))
	if provider == "" {
		provider = ProviderGemini
	}
	defaultModel, ok := DefaultModels[provider]
	if !ok {
		return nil, fmt.Errorf("unsupported synthesis provider %q (expected gemini|claude|openai)", opts.Provider)
	}

	model := strings.TrimSpace(opts.Model)
	if model == "" {
		model = defaultModel
	}
	baseURL := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultBaseURLs[provider]
	}

	apiKey := strings.TrimSpace(opts.APIKey)
	if apiKey == "" {
		if envName := ProviderEnvVars[provider]; envName != "" {
			apiKey = strings.TrimSpace(os.Getenv(envName))
		}
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultClientTimeout
	}
	scrubber := opts.Scrubber
	if scrubber == nil {
		scrubber = redact.New()
	}

	return &HTTPClient{
		provider: provider,
		model:    model,
		apiKey:   apiKey,
		baseURL:  baseURL,
		httpCli: &http.Client{
			Timeout: timeout,
			// Explicitly disable proxy env lookup so LLM requests never loop through MockForge's MITM proxy.
			Transport: &http.Transport{
				Proxy: nil,
			},
		},
		scrubber: scrubber,
	}, nil
}

// GenerateJSON scrubs prompts in memory, dispatches to the configured LLM provider, and returns JSON bytes.
func (c *HTTPClient) GenerateJSON(ctx context.Context, req GenerateRequest) ([]byte, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("missing API key for provider %q (set %s)", c.provider, ProviderEnvVars[c.provider])
	}

	// Unconditionally scrub outbound prompts before any network call.
	sysPrompt := c.scrubber.ScrubText(req.SystemPrompt)
	userPrompt := c.scrubber.ScrubText(req.UserPrompt)
	schemaName := strings.TrimSpace(req.SchemaName)
	if schemaName == "" {
		schemaName = "mockforge_output"
	}

	var (
		endpoint string
		headers  = map[string]string{"Content-Type": "application/json"}
		payload  any
	)

	switch c.provider {
	case ProviderGemini:
		endpoint = fmt.Sprintf("%s/v1beta/models/%s:generateContent", c.baseURL, c.model)
		headers["x-goog-api-key"] = c.apiKey
		genCfg := map[string]any{
			"responseMimeType": "application/json",
		}
		if cleanedSchema := sanitizeSchemaForGemini(req.TargetSchema); cleanedSchema != nil {
			genCfg["responseSchema"] = cleanedSchema
		}
		body := map[string]any{
			"contents": []map[string]any{
				{
					"role":  "user",
					"parts": []map[string]any{{"text": userPrompt}},
				},
			},
			"generationConfig": genCfg,
		}
		if sysPrompt != "" {
			body["systemInstruction"] = map[string]any{
				"parts": []map[string]any{{"text": sysPrompt}},
			}
		}
		payload = body

	case ProviderClaude:
		endpoint = c.baseURL + "/v1/messages"
		headers["x-api-key"] = c.apiKey
		headers["anthropic-version"] = defaultAnthropicVer

		var inputSchema any = map[string]any{"type": "object"}
		if len(bytes.TrimSpace(req.TargetSchema)) > 0 {
			var parsed any
			if err := json.Unmarshal(req.TargetSchema, &parsed); err == nil {
				inputSchema = parsed
			}
		}
		body := map[string]any{
			"model":      c.model,
			"max_tokens": 4096,
			"messages": []map[string]any{
				{"role": "user", "content": userPrompt},
			},
			"tools": []map[string]any{
				{
					"name":         schemaName,
					"description":  "Return structured JSON strictly conforming to the schema.",
					"input_schema": inputSchema,
				},
			},
			"tool_choice": map[string]any{
				"type": "tool",
				"name": schemaName,
			},
		}
		if sysPrompt != "" {
			body["system"] = sysPrompt
		}
		payload = body

	case ProviderOpenAI:
		endpoint = c.baseURL + "/v1/chat/completions"
		headers["Authorization"] = "Bearer " + c.apiKey

		var schemaObj any = map[string]any{"type": "object"}
		if len(bytes.TrimSpace(req.TargetSchema)) > 0 {
			var parsed any
			if err := json.Unmarshal(req.TargetSchema, &parsed); err == nil {
				schemaObj = parsed
			}
		}
		var msgs []map[string]any
		if sysPrompt != "" {
			msgs = append(msgs, map[string]any{"role": "system", "content": sysPrompt})
		}
		msgs = append(msgs, map[string]any{"role": "user", "content": userPrompt})
		payload = map[string]any{
			"model":    c.model,
			"messages": msgs,
			"response_format": map[string]any{
				"type": "json_schema",
				"json_schema": map[string]any{
					"name":   schemaName,
					"schema": schemaObj,
				},
			},
		}
	}

	rawReq, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal %s request: %w", c.provider, err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return nil, fmt.Errorf("build %s request: %w", c.provider, err)
	}
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}

	resp, err := c.httpCli.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("%s API request failed: %w", c.provider, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("read %s response: %w", c.provider, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s API returned status %d: %s", c.provider, resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	return c.extractStructuredJSON(respBody)
}

// Ping executes a lightweight metadata check to verify LLM API key and reachability.
func (c *HTTPClient) Ping(ctx context.Context) error {
	if c.apiKey == "" {
		return fmt.Errorf("missing API key for provider %q (set %s)", c.provider, ProviderEnvVars[c.provider])
	}

	var endpoint string
	headers := make(map[string]string)
	switch c.provider {
	case ProviderGemini:
		endpoint = fmt.Sprintf("%s/v1beta/models/%s", c.baseURL, c.model)
		headers["x-goog-api-key"] = c.apiKey
	case ProviderClaude:
		endpoint = c.baseURL + "/v1/models"
		headers["x-api-key"] = c.apiKey
		headers["anthropic-version"] = defaultAnthropicVer
	case ProviderOpenAI:
		endpoint = c.baseURL + "/v1/models"
		headers["Authorization"] = "Bearer " + c.apiKey
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := c.httpCli.Do(req)
	if err != nil {
		return fmt.Errorf("%s ping failed: %w", c.provider, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s ping returned HTTP %d", c.provider, resp.StatusCode)
	}
	return nil
}

func (c *HTTPClient) extractStructuredJSON(respBody []byte) ([]byte, error) {
	switch c.provider {
	case ProviderGemini:
		var out struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal(respBody, &out); err != nil {
			return nil, fmt.Errorf("parse gemini response: %w", err)
		}
		if len(out.Candidates) == 0 || len(out.Candidates[0].Content.Parts) == 0 {
			return nil, errors.New("gemini response contained no candidate parts")
		}
		return []byte(strings.TrimSpace(out.Candidates[0].Content.Parts[0].Text)), nil

	case ProviderClaude:
		var out struct {
			Content []struct {
				Type  string          `json:"type"`
				Text  string          `json:"text"`
				Input json.RawMessage `json:"input"`
			} `json:"content"`
		}
		if err := json.Unmarshal(respBody, &out); err != nil {
			return nil, fmt.Errorf("parse claude response: %w", err)
		}
		for _, block := range out.Content {
			if block.Type == "tool_use" && len(bytes.TrimSpace(block.Input)) > 0 {
				return bytes.TrimSpace(block.Input), nil
			}
		}
		for _, block := range out.Content {
			if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
				return []byte(strings.TrimSpace(block.Text)), nil
			}
		}
		return nil, errors.New("claude response contained no tool_use or text content")

	case ProviderOpenAI:
		var out struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(respBody, &out); err != nil {
			return nil, fmt.Errorf("parse openai response: %w", err)
		}
		if len(out.Choices) == 0 || strings.TrimSpace(out.Choices[0].Message.Content) == "" {
			return nil, errors.New("openai response contained no message content")
		}
		return []byte(strings.TrimSpace(out.Choices[0].Message.Content)), nil
	}

	return nil, fmt.Errorf("unsupported provider %q", c.provider)
}

func sanitizeSchemaForGemini(raw json.RawMessage) any {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	delete(m, "$schema")
	return m
}

// ScrubHTTPContext formats and scrubs an HTTP request's headers, query, and body before LLM prompting.
func ScrubHTTPContext(scrubber *redact.Scrubber, method, host, path, rawQuery string, headers http.Header, body []byte) string {
	if scrubber == nil {
		scrubber = redact.New()
	}
	scrubbedHeaders := scrubber.ScrubHeaders(headers)
	scrubbedQuery := scrubber.ScrubQuery(rawQuery)
	ct := ""
	if headers != nil {
		ct = headers.Get("Content-Type")
	}
	scrubbedBody := scrubber.ScrubBody(ct, body)

	var b strings.Builder
	fmt.Fprintf(&b, "Method: %s\nHost: %s\nPath: %s\n", method, host, path)
	if scrubbedQuery != "" {
		fmt.Fprintf(&b, "Query: %s\n", scrubbedQuery)
	}
	if len(scrubbedHeaders) > 0 {
		if hdrBytes, err := json.Marshal(scrubbedHeaders); err == nil {
			fmt.Fprintf(&b, "Headers: %s\n", string(hdrBytes))
		}
	}
	if len(scrubbedBody) > 0 {
		fmt.Fprintf(&b, "Body: %s\n", string(scrubbedBody))
	}
	return b.String()
}
