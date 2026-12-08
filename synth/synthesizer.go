package synth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/store"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/sync/singleflight"
)

const defaultMaxRepairRetries = 2

// SynthesisRequest carries a cache-miss request for one-time AI mock generation.
type SynthesisRequest struct {
	Canonical  matcher.CanonicalRequest
	RawHeaders http.Header
	RawQuery   string
	RawBody    []byte
}

// SynthesizerOptions configures cache-miss synthesis, schema validation, and persistence.
type SynthesizerOptions struct {
	Client           ProviderClient
	Store            *store.Store
	Scrubber         *redact.Scrubber
	MaxRepairRetries int
}

type synthesizedEnvelope struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    json.RawMessage   `json:"body,omitempty"`
	Chunks  []store.StreamChunk `json:"chunks,omitempty"`
}

// Synthesizer generates, validates, scrubs, and persists synthetic cassettes on cache misses.
type Synthesizer struct {
	client           ProviderClient
	store            *store.Store
	scrubber         *redact.Scrubber
	maxRepairRetries int
	sf               singleflight.Group
}

// NewSynthesizer constructs a cache-miss Synthesizer.
func NewSynthesizer(opts SynthesizerOptions) (*Synthesizer, error) {
	if opts.Client == nil {
		return nil, errors.New("synthesizer requires a non-nil ProviderClient")
	}
	if opts.Store == nil {
		return nil, errors.New("synthesizer requires a non-nil Store")
	}
	scrubber := opts.Scrubber
	if scrubber == nil {
		scrubber = redact.New()
	}
	retries := opts.MaxRepairRetries
	if retries < 0 {
		retries = defaultMaxRepairRetries
	}
	return &Synthesizer{
		client:           opts.Client,
		store:            opts.Store,
		scrubber:         scrubber,
		maxRepairRetries: retries,
	}, nil
}

// Synthesize generates a schema-validated synthetic cassette for req, deduplicating
// concurrent misses on the same canonical fingerprint via singleflight.
func (s *Synthesizer) Synthesize(ctx context.Context, req SynthesisRequest) (*store.Cassette, error) {
	if s == nil {
		return nil, errors.New("synthesizer is nil")
	}
	key := req.Canonical.Fingerprint
	if key == "" {
		return nil, errors.New("canonical fingerprint is required for synthesis")
	}

	res, err, _ := s.sf.Do(key, func() (any, error) {
		// Double-check store inside singleflight in case another caller just finished saving.
		if existing, found, getErr := s.store.Get(ctx, key); getErr == nil && found {
			return existing, nil
		}
		return s.synthesizeOnce(ctx, req)
	})
	if err != nil {
		return nil, err
	}
	return res.(*store.Cassette), nil
}

func (s *Synthesizer) synthesizeOnce(ctx context.Context, req SynthesisRequest) (*store.Cassette, error) {
	streaming := isStreamingSynthesisRequest(req.RawHeaders, req.RawBody)
	ctxPrompt, bodySchemaRaw := s.assembleContext(ctx, req, streaming)

	targetSchemaBytes, err := buildEnvelopeSchema(streaming, bodySchemaRaw)
	if err != nil {
		return nil, fmt.Errorf("build synthesis target schema: %w", err)
	}
	compiledSchema, err := compileJSONSchema(targetSchemaBytes)
	if err != nil {
		return nil, fmt.Errorf("compile synthesis target schema: %w", err)
	}

	sysPrompt := "You are MockForge's API mock synthesizer. Emit strictly valid JSON matching the provided schema, realistic provider conventions, and minor-unit monetary values. Never include real secrets."
	userPrompt := ctxPrompt

	var (
		validBytes []byte
		lastErr    error
	)

	for attempt := 0; attempt <= s.maxRepairRetries; attempt++ {
		rawOut, genErr := s.client.GenerateJSON(ctx, GenerateRequest{
			SystemPrompt: sysPrompt,
			UserPrompt:   userPrompt,
			TargetSchema: targetSchemaBytes,
			SchemaName:   "synthesized_response",
		})
		if genErr != nil {
			return nil, fmt.Errorf("LLM synthesis failed: %w", genErr)
		}

		if valErr := validateAgainstSchema(compiledSchema, rawOut); valErr != nil {
			lastErr = valErr
			userPrompt = fmt.Sprintf("%s\n\nPrevious output failed JSON Schema validation:\n%s\n\nPrevious invalid output:\n%s\n\nFix all schema violations and return valid JSON only.",
				ctxPrompt, valErr.Error(), string(rawOut))
			continue
		}

		validBytes = rawOut
		lastErr = nil
		break
	}

	if lastErr != nil {
		return nil, fmt.Errorf("synthesized response failed schema validation after %d attempt(s): %w", s.maxRepairRetries+1, lastErr)
	}

	var env synthesizedEnvelope
	if err := json.Unmarshal(validBytes, &env); err != nil {
		return nil, fmt.Errorf("decode validated synthesis envelope: %w", err)
	}

	cassette := s.buildSyntheticCassette(req, env, streaming)
	if _, err := s.store.Save(ctx, cassette); err != nil {
		return nil, fmt.Errorf("persist synthetic cassette: %w", err)
	}
	return cassette, nil
}

func (s *Synthesizer) assembleContext(ctx context.Context, req SynthesisRequest, streaming bool) (string, json.RawMessage) {
	scrubbedReq := ScrubHTTPContext(
		s.scrubber,
		req.Canonical.Method,
		req.Canonical.Host,
		req.Canonical.RawPath,
		req.RawQuery,
		req.RawHeaders,
		req.RawBody,
	)

	var bodySchema json.RawMessage
	var b strings.Builder
	b.WriteString("Synthesize a realistic HTTP response for this scrubbed API request:\n")
	b.WriteString(scrubbedReq)
	if streaming {
		b.WriteString("\nStreaming: true (return SSE chunks[] ending with data: [DONE]\\n\\n and realistic delta_ms >= 5).\n")
	}

	// 1. Check exact endpoint schema first.
	if rec, found, err := s.store.GetSchemaRecord(ctx, req.Canonical.Host, req.Canonical.Method, req.Canonical.RouteTemplate, store.SchemaKindResponse); err == nil && found {
		bodySchema = stripSchemaMetaForValidation(json.RawMessage(rec.SchemaJSON))
		fmt.Fprintf(&b, "\nExact Endpoint Response Schema (samples=%d):\n%s\n", rec.SampleCount, rec.SchemaJSON)
	} else if hostSchemas, err := s.store.GetHostSchemas(ctx, req.Canonical.Host); err == nil && len(hostSchemas) > 0 {
		b.WriteString("\nInferred Host Schemas & Conventions:\n")
		limit := min(len(hostSchemas), 4)
		for _, hs := range hostSchemas[:limit] {
			fmt.Fprintf(&b, "- %s %s (%s, samples=%d): %s\n", hs.Method, hs.RouteTemplate, hs.Kind, hs.SampleCount, hs.SchemaJSON)
		}
	} else {
		b.WriteString("\nSchema Sample Count: 0 (no prior recorded traffic for this host; infer from HTTP/JSON envelope and URL/request clues)\n")
	}

	if errRec, errFound, err := s.store.GetSchemaRecord(ctx, req.Canonical.Host, "*", "*", store.SchemaKindError); err == nil && errFound {
		fmt.Fprintf(&b, "\nHost Error Envelope Schema:\n%s\n", errRec.SchemaJSON)
	}

	return b.String(), bodySchema
}

func (s *Synthesizer) buildSyntheticCassette(req SynthesisRequest, env synthesizedEnvelope, streaming bool) *store.Cassette {
	cr := req.Canonical
	scrubbedReqHeaders := flattenHeaders(s.scrubber.ScrubHeaders(req.RawHeaders))
	reqCT := ""
	if req.RawHeaders != nil {
		reqCT = req.RawHeaders.Get("Content-Type")
	}
	scrubbedReqBody := s.scrubber.ScrubBody(reqCT, req.RawBody)
	reqBodyStr, reqBodyEnc := store.EncodePayload(reqCT, scrubbedReqBody)

	scrubbedRespHeaders := s.scrubber.ScrubHeaderMap(store.StripStaleEncodingHeaders(env.Headers))
	if scrubbedRespHeaders == nil {
		scrubbedRespHeaders = make(map[string]string)
	}

	resp := store.RecordedResponse{
		Status:    env.Status,
		Headers:   scrubbedRespHeaders,
		Streaming: streaming,
	}

	if streaming {
		if scrubbedRespHeaders["Content-Type"] == "" {
			scrubbedRespHeaders["Content-Type"] = "text/event-stream"
		}
		chunks := make([]store.StreamChunk, 0, len(env.Chunks)+1)
		hasDone := false
		for _, ch := range env.Chunks {
			data := ch.Data
			if !strings.HasPrefix(strings.TrimSpace(data), "data:") {
				data = "data: " + strings.TrimSpace(data) + "\n\n"
			}
			if !strings.HasSuffix(data, "\n\n") {
				data = strings.TrimRight(data, "\r\n") + "\n\n"
			}
			if strings.Contains(data, "[DONE]") {
				hasDone = true
			}
			scrubbed := s.scrubber.ScrubSSEChunk([]byte(data))
			chunks = append(chunks, store.StreamChunk{
				DeltaMS: max(0, ch.DeltaMS),
				Data:    string(scrubbed),
			})
		}
		if !hasDone {
			chunks = append(chunks, store.StreamChunk{
				DeltaMS: 10,
				Data:    "data: [DONE]\n\n",
			})
		}
		resp.Chunks = chunks
	} else {
		if scrubbedRespHeaders["Content-Type"] == "" {
			scrubbedRespHeaders["Content-Type"] = "application/json"
		}
		rawBody := bytes.TrimSpace(env.Body)
		if len(rawBody) > 0 && rawBody[0] == '"' {
			var strBody string
			if err := json.Unmarshal(rawBody, &strBody); err == nil {
				rawBody = []byte(strBody)
			}
		}
		scrubbedBody := s.scrubber.ScrubBody(scrubbedRespHeaders["Content-Type"], rawBody)
		bodyStr, bodyEnc := store.EncodePayload(scrubbedRespHeaders["Content-Type"], scrubbedBody)
		resp.Body = bodyStr
		resp.BodyEncoding = bodyEnc
	}

	return &store.Cassette{
		Version:       1,
		Fingerprint:   cr.Fingerprint,
		Host:          cr.Host,
		RouteTemplate: cr.RouteTemplate,
		Source:        "synthesized",
		Scrubbed:      true,
		RecordedAt:    time.Now().UTC().Format(time.RFC3339),
		Request: store.RecordedRequest{
			Method:       cr.Method,
			Path:         cr.RawPath,
			Query:        s.scrubber.ScrubQuery(req.RawQuery),
			Headers:      scrubbedReqHeaders,
			Body:         reqBodyStr,
			BodyEncoding: reqBodyEnc,
		},
		Response: resp,
	}
}

func buildEnvelopeSchema(streaming bool, bodySchema json.RawMessage) ([]byte, error) {
	props := map[string]any{
		"status": map[string]any{
			"type":    "integer",
			"minimum": 200,
			"maximum": 599,
		},
		"headers": map[string]any{
			"type":                 "object",
			"additionalProperties": map[string]any{"type": "string"},
		},
	}

	required := []string{"status"}
	if streaming {
		required = append(required, "chunks")
		props["chunks"] = map[string]any{
			"type":     "array",
			"minItems": 1,
			"items": map[string]any{
				"type":     "object",
				"required": []string{"delta_ms", "data"},
				"properties": map[string]any{
					"delta_ms": map[string]any{"type": "integer", "minimum": 0},
					"data":     map[string]any{"type": "string", "minLength": 1},
				},
			},
		}
	} else {
		required = append(required, "body")
		if len(bodySchema) > 0 {
			var parsed any
			if err := json.Unmarshal(bodySchema, &parsed); err == nil {
				props["body"] = parsed
			} else {
				props["body"] = map[string]any{"type": []string{"object", "array", "string"}}
			}
		} else {
			props["body"] = map[string]any{"type": []string{"object", "array", "string"}}
		}
	}

	envelope := map[string]any{
		"$schema":    draft202012SchemaURI,
		"type":       "object",
		"required":   required,
		"properties": props,
	}
	return json.Marshal(envelope)
}

func compileJSONSchema(schemaBytes []byte) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaBytes))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("target.json", doc); err != nil {
		return nil, err
	}
	return c.Compile("target.json")
}

func validateAgainstSchema(sch *jsonschema.Schema, candidate []byte) error {
	val, err := jsonschema.UnmarshalJSON(bytes.NewReader(candidate))
	if err != nil {
		return fmt.Errorf("invalid JSON syntax: %w", err)
	}
	return sch.Validate(val)
}

func stripSchemaMetaForValidation(raw json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	stripCustomXKeywords(m)
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return b
}

func stripCustomXKeywords(m map[string]any) {
	delete(m, "$schema")
	delete(m, "x-sample-count")
	delete(m, "x-property-counts")
	delete(m, "x-conventions")
	if props, ok := m["properties"].(map[string]any); ok {
		for _, v := range props {
			if sub, ok := v.(map[string]any); ok {
				stripCustomXKeywords(sub)
			}
		}
	}
	if items, ok := m["items"].(map[string]any); ok {
		stripCustomXKeywords(items)
	}
}

func isStreamingSynthesisRequest(h http.Header, body []byte) bool {
	if h != nil && strings.Contains(strings.ToLower(h.Get("Accept")), "text/event-stream") {
		return true
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var m map[string]any
		if err := json.Unmarshal(trimmed, &m); err == nil {
			if stream, ok := m["stream"].(bool); ok && stream {
				return true
			}
		}
	}
	return false
}

func flattenHeaders(h http.Header) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, vals := range h {
		if len(vals) > 0 {
			out[k] = strings.Join(vals, ", ")
		}
	}
	return out
}
