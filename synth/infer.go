package synth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Rahul-8283/mockforge/store"
)

const draft202012SchemaURI = "https://json-schema.org/draft/2020-12/schema"

var (
	underscorePrefixRe = regexp.MustCompile(`^([a-zA-Z]{2,12}_)[A-Za-z0-9_-]{3,}$`)
	hyphenPrefixRe     = regexp.MustCompile(`^([a-zA-Z]{2,12}-)[A-Za-z0-9_-]{3,}$`)
	twilioSIDRe        = regexp.MustCompile(`^([A-Z]{2})[0-9a-fA-F]{16,}$`)
)

// Conventions records inferred host/endpoint domain patterns alongside the JSON Schema.
type Conventions struct {
	IDPrefixes      map[string]string `json:"id_prefixes,omitempty"`
	MonetaryFields  []string          `json:"monetary_fields,omitempty"`
	TimestampFields map[string]string `json:"timestamp_fields,omitempty"`
}

// SchemaNode represents a Draft 2020-12 JSON Schema node with incremental merge metadata.
type SchemaNode struct {
	Schema         string                 `json:"$schema,omitempty"`
	Type           any                    `json:"type,omitempty"` // string or []string
	Properties     map[string]*SchemaNode `json:"properties,omitempty"`
	Required       []string               `json:"required,omitempty"`
	Items          *SchemaNode            `json:"items,omitempty"`
	Pattern        string                 `json:"pattern,omitempty"`
	Format         string                 `json:"format,omitempty"`
	SampleCount    int                    `json:"x-sample-count,omitempty"`
	PropertyCounts map[string]int         `json:"x-property-counts,omitempty"`
	Conventions    *Conventions           `json:"x-conventions,omitempty"`
}

// Inferrer incrementally infers Draft 2020-12 JSON Schemas and domain conventions from recorded cassettes.
type Inferrer struct {
	store *store.Store
	mu    sync.Mutex
}

// NewInferrer creates a schema Inferrer backed by st.
func NewInferrer(st *store.Store) *Inferrer {
	return &Inferrer{store: st}
}

// Attach registers the inferrer as an asynchronous post-save hook on the cassette store.
func (inf *Inferrer) Attach(st *store.Store) {
	if inf == nil || st == nil {
		return
	}
	inf.store = st
	st.SetOnRecordSaved(func(c *store.Cassette) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = inf.ObserveCassette(ctx, c)
	})
}

// ObserveCassette extracts request, response, and error-envelope schemas from c and persists them.
func (inf *Inferrer) ObserveCassette(ctx context.Context, c *store.Cassette) error {
	if inf == nil || inf.store == nil || c == nil || c.Host == "" {
		return nil
	}

	route := c.RouteTemplate
	if route == "" {
		route = c.Request.Path
	}
	method := strings.ToUpper(strings.TrimSpace(c.Request.Method))
	if method == "" {
		method = "GET"
	}

	inf.mu.Lock()
	defer inf.mu.Unlock()

	// 1. Request JSON schema
	if c.Request.Body != "" && c.Request.BodyEncoding != "base64" {
		if reqVal, ok := decodeJSON(c.Request.Body); ok {
			if err := inf.mergeAndSave(ctx, c.Host, method, route, store.SchemaKindRequest, reqVal); err != nil {
				return err
			}
		}
	}

	// 2. Response or Error-Envelope JSON schema
	if c.Response.Body != "" && c.Response.BodyEncoding != "base64" {
		if respVal, ok := decodeJSON(c.Response.Body); ok {
			if c.Response.Status >= 400 {
				if err := inf.mergeAndSave(ctx, c.Host, method, route, store.SchemaKindError, respVal); err != nil {
					return err
				}
				if err := inf.mergeAndSave(ctx, c.Host, "*", "*", store.SchemaKindError, respVal); err != nil {
					return err
				}
			} else {
				if err := inf.mergeAndSave(ctx, c.Host, method, route, store.SchemaKindResponse, respVal); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

// RebuildAll clears existing inferred schemas and rebuilds them deterministically from all cassettes in store.
func (inf *Inferrer) RebuildAll(ctx context.Context) (int, error) {
	if inf == nil || inf.store == nil {
		return 0, nil
	}
	if err := inf.store.ClearSchemas(ctx); err != nil {
		return 0, err
	}
	cassettes, err := inf.store.ListCassettes(ctx)
	if err != nil {
		return 0, err
	}
	processed := 0
	for _, c := range cassettes {
		if err := inf.ObserveCassette(ctx, c); err != nil {
			return processed, err
		}
		processed++
	}
	return processed, nil
}

func (inf *Inferrer) mergeAndSave(ctx context.Context, host, method, route, kind string, sample any) error {
	var existing *SchemaNode
	if rec, found, err := inf.store.GetSchemaRecord(ctx, host, method, route, kind); err != nil {
		return err
	} else if found && rec.SchemaJSON != "" {
		var node SchemaNode
		if unmErr := json.Unmarshal([]byte(rec.SchemaJSON), &node); unmErr == nil {
			existing = &node
		}
	}

	conv := &Conventions{}
	if existing != nil && existing.Conventions != nil {
		conv = existing.Conventions
	}
	merged := mergeSchemaNode(existing, sample, "", conv, true)
	merged.Schema = draft202012SchemaURI
	if hasConventions(conv) {
		merged.Conventions = conv
	}

	encoded, err := json.Marshal(merged)
	if err != nil {
		return fmt.Errorf("marshal inferred schema: %w", err)
	}

	return inf.store.SaveSchemaRecord(ctx, store.SchemaRecord{
		Host:          host,
		Method:        method,
		RouteTemplate: route,
		Kind:          kind,
		SampleCount:   merged.SampleCount,
		SchemaJSON:    string(encoded),
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
	})
}

func mergeSchemaNode(existing *SchemaNode, sample any, fieldName string, conv *Conventions, isRoot bool) *SchemaNode {
	node := existing
	if node == nil {
		node = &SchemaNode{}
	}
	if isRoot {
		node.SampleCount++
	}

	valType, format, pattern := classifyValue(sample, fieldName, conv)
	node.Type = unionTypes(node.Type, valType)
	if format != "" && node.Format == "" {
		node.Format = format
	}
	if pattern != "" && node.Pattern == "" {
		node.Pattern = pattern
	}

	switch typed := sample.(type) {
	case map[string]any:
		if node.Properties == nil {
			node.Properties = make(map[string]*SchemaNode, len(typed))
		}
		if node.PropertyCounts == nil {
			node.PropertyCounts = make(map[string]int, len(typed))
		}
		detectMonetaryConvention(typed, conv)

		for k, v := range typed {
			node.PropertyCounts[k]++
			node.Properties[k] = mergeSchemaNode(node.Properties[k], v, k, conv, false)
		}

		// Recompute required fields for root or nested object using parent sample count.
		totalSamples := node.SampleCount
		if !isRoot {
			// For nested objects, track max property count seen in this object.
			for _, cnt := range node.PropertyCounts {
				if cnt > totalSamples {
					totalSamples = cnt
				}
			}
		}
		var req []string
		for k, cnt := range node.PropertyCounts {
			if totalSamples > 0 && cnt == totalSamples {
				req = append(req, k)
			}
		}
		sort.Strings(req)
		node.Required = req

	case []any:
		for _, item := range typed {
			node.Items = mergeSchemaNode(node.Items, item, fieldName, conv, false)
		}
	}

	return node
}

func classifyValue(val any, fieldName string, conv *Conventions) (valType string, format string, pattern string) {
	switch typed := val.(type) {
	case nil:
		return "null", "", ""
	case bool:
		return "boolean", "", ""
	case json.Number:
		s := typed.String()
		if !strings.ContainsAny(s, ".eE") {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				if isTimestampFieldName(fieldName) && isPlausibleEpoch(n) {
					recordTimestampConvention(conv, fieldName, "unix-epoch")
				}
			}
			return "integer", "", ""
		}
		return "number", "", ""
	case string:
		if isISO8601Timestamp(typed) {
			recordTimestampConvention(conv, fieldName, "rfc3339")
			return "string", "date-time", ""
		}
		if isIDFieldName(fieldName) {
			if pat := detectIDPattern(typed); pat != "" {
				if conv != nil {
					if conv.IDPrefixes == nil {
						conv.IDPrefixes = make(map[string]string)
					}
					conv.IDPrefixes[fieldName] = pat
				}
				return "string", "", pat
			}
		}
		return "string", "", ""
	case []any:
		return "array", "", ""
	case map[string]any:
		return "object", "", ""
	default:
		return "string", "", ""
	}
}

func unionTypes(existing any, addition string) any {
	if addition == "" {
		return existing
	}
	if existing == nil {
		return addition
	}
	switch cur := existing.(type) {
	case string:
		if cur == addition {
			return cur
		}
		out := []string{cur, addition}
		sort.Strings(out)
		return out
	case []string:
		if slices.Contains(cur, addition) {
			return cur
		}
		out := append(slices.Clone(cur), addition)
		sort.Strings(out)
		return out
	case []any:
		var strs []string
		for _, item := range cur {
			if s, ok := item.(string); ok {
				strs = append(strs, s)
			}
		}
		if !slices.Contains(strs, addition) {
			strs = append(strs, addition)
		}
		sort.Strings(strs)
		if len(strs) == 1 {
			return strs[0]
		}
		return strs
	default:
		return addition
	}
}

func detectIDPattern(s string) string {
	if m := underscorePrefixRe.FindStringSubmatch(s); len(m) == 2 {
		return "^" + regexp.QuoteMeta(m[1]) + "[A-Za-z0-9_-]+$"
	}
	if m := hyphenPrefixRe.FindStringSubmatch(s); len(m) == 2 {
		return "^" + regexp.QuoteMeta(m[1]) + "[A-Za-z0-9_-]+$"
	}
	if m := twilioSIDRe.FindStringSubmatch(s); len(m) == 2 {
		return "^" + regexp.QuoteMeta(m[1]) + "[0-9a-fA-F]{16,}$"
	}
	return ""
}

func isIDFieldName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return lower == "id" || strings.HasSuffix(lower, "_id") || strings.HasSuffix(lower, "sid")
}

func isTimestampFieldName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return lower == "created" || lower == "created_at" || lower == "updated_at" ||
		lower == "timestamp" || lower == "expires_at" || strings.HasSuffix(lower, "_at")
}

func isPlausibleEpoch(n int64) bool {
	return (n >= 1_000_000_000 && n <= 9_999_999_999) ||
		(n >= 1_000_000_000_000 && n <= 9_999_999_999_999)
}

func isISO8601Timestamp(s string) bool {
	if len(s) < 20 {
		return false
	}
	if _, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return true
	}
	return false
}

func detectMonetaryConvention(obj map[string]any, conv *Conventions) {
	if conv == nil {
		return
	}
	currRaw, hasCurrency := obj["currency"]
	currStr, ok := currRaw.(string)
	if !hasCurrency || !ok || len(currStr) != 3 {
		return
	}
	for _, field := range []string{"amount", "amount_due", "amount_paid", "total", "unit_amount"} {
		val, exists := obj[field]
		if !exists {
			continue
		}
		if num, isNum := val.(json.Number); isNum && !strings.ContainsAny(num.String(), ".eE") {
			entry := field + ":minor-unit(" + strings.ToUpper(currStr) + ")"
			if !slices.Contains(conv.MonetaryFields, entry) {
				conv.MonetaryFields = append(conv.MonetaryFields, entry)
				sort.Strings(conv.MonetaryFields)
			}
		}
	}
}

func recordTimestampConvention(conv *Conventions, fieldName, kind string) {
	if conv == nil || fieldName == "" {
		return
	}
	if conv.TimestampFields == nil {
		conv.TimestampFields = make(map[string]string)
	}
	conv.TimestampFields[fieldName] = kind
}

func hasConventions(c *Conventions) bool {
	return c != nil && (len(c.IDPrefixes) > 0 || len(c.MonetaryFields) > 0 || len(c.TimestampFields) > 0)
}

func decodeJSON(raw string) (any, bool) {
	trimmed := bytes.TrimSpace([]byte(raw))
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var val any
	if err := dec.Decode(&val); err != nil {
		return nil, false
	}
	return val, true
}
