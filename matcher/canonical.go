package matcher

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Rahul-8283/mockforge/config"
)

// DefaultIgnoreHeaders lists headers dropped before semantic fingerprinting when not overridden.
var DefaultIgnoreHeaders = []string{
	"Authorization",
	"Proxy-Authorization",
	"X-Request-Id",
	"Date",
	"User-Agent",
	"Cookie",
}

// DefaultIgnoreQueryParams lists volatile query parameters dropped before fingerprinting.
var DefaultIgnoreQueryParams = []string{
	"ts",
	"nonce",
	"_t",
}

// DefaultIgnoreJSONFields lists dynamic JSON keys removed recursively before fingerprinting.
var DefaultIgnoreJSONFields = []string{
	"timestamp",
	"created_at",
	"updated_at",
	"nonce",
	"request_id",
	"idempotency_key",
}

var hopByHopHeaders = map[string]struct{}{
	"connection":          {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"te":                  {},
	"trailer":             {},
	"transfer-encoding":   {},
	"upgrade":             {},
	"host":                {},
	"content-length":      {},
}

// Options configures semantic request canonicalization and fingerprinting.
type Options struct {
	IgnoreHeaders     []string
	IgnoreQueryParams []string
	IgnoreJSONFields  []string
	RouteTemplates    []string
}

// HeaderPair represents a normalized, lowercase HTTP header entry.
type HeaderPair struct {
	Name  string `json:"name" yaml:"name"`
	Value string `json:"value" yaml:"value"`
}

// QueryParam represents a normalized query parameter key and its sorted values.
type QueryParam struct {
	Key    string   `json:"key" yaml:"key"`
	Values []string `json:"values" yaml:"values"`
}

// CanonicalRequest holds the normalized request representation and its SHA-256 fingerprint.
type CanonicalRequest struct {
	Method        string
	Host          string
	RawPath       string
	RouteTemplate string
	RouteParams   map[string]string
	Headers       []HeaderPair
	Query         []QueryParam
	BodyType      string
	CanonicalBody []byte
	Fingerprint   string
}

// Canonicalizer normalizes HTTP requests into deterministic semantic fingerprints.
type Canonicalizer struct {
	ignoreHeaders     map[string]struct{}
	ignoreQueryParams map[string]struct{}
	ignoreJSONFields  map[string]struct{}
	routes            *RouteMatcher
}

// NewCanonicalizer builds a Canonicalizer from matching configuration options.
func NewCanonicalizer(opts Options) *Canonicalizer {
	headers := opts.IgnoreHeaders
	if headers == nil {
		headers = DefaultIgnoreHeaders
	}
	queryParams := opts.IgnoreQueryParams
	if queryParams == nil {
		queryParams = DefaultIgnoreQueryParams
	}
	jsonFields := opts.IgnoreJSONFields
	if jsonFields == nil {
		jsonFields = DefaultIgnoreJSONFields
	}

	return &Canonicalizer{
		ignoreHeaders:     toLowerSet(headers),
		ignoreQueryParams: toLowerSet(queryParams),
		ignoreJSONFields:  toExactSet(jsonFields),
		routes:            NewRouteMatcher(opts.RouteTemplates),
	}
}

// NewFromConfig builds a Canonicalizer from config.MatchingConfig.
func NewFromConfig(cfg config.MatchingConfig) *Canonicalizer {
	return NewCanonicalizer(Options{
		IgnoreHeaders:     cfg.IgnoreHeaders,
		IgnoreQueryParams: cfg.IgnoreQueryParams,
		IgnoreJSONFields:  cfg.IgnoreJSONFields,
		RouteTemplates:    cfg.RouteTemplates,
	})
}

// Canonicalize normalizes an *http.Request and its body bytes into a CanonicalRequest with a SHA-256 fingerprint.
func (c *Canonicalizer) Canonicalize(req *http.Request, body []byte) CanonicalRequest {
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}

	scheme := ""
	rawHost := req.Host
	rawPath := "/"
	rawQuery := ""
	if req.URL != nil {
		scheme = strings.ToLower(strings.TrimSpace(req.URL.Scheme))
		if rawHost == "" {
			rawHost = req.URL.Host
		}
		if req.URL.Path != "" {
			rawPath = req.URL.Path
		}
		rawQuery = req.URL.RawQuery
	}
	if scheme == "" && req.TLS != nil {
		scheme = "https"
	}

	host := normalizeHost(rawHost, scheme)
	normPath := NormalizePath(rawPath)
	routeMatch := c.routes.Match(normPath)
	headers := c.canonicalizeHeaders(req.Header)
	query := c.canonicalizeQuery(rawQuery)
	bodyType, canonBody := c.canonicalizeBody(req.Header.Get("Content-Type"), body)

	cr := CanonicalRequest{
		Method:        method,
		Host:          host,
		RawPath:       normPath,
		RouteTemplate: routeMatch.Template,
		RouteParams:   routeMatch.Params,
		Headers:       headers,
		Query:         query,
		BodyType:      bodyType,
		CanonicalBody: canonBody,
	}
	cr.Fingerprint = computeFingerprint(cr)
	return cr
}

func normalizeHost(rawHost, scheme string) string {
	host := strings.ToLower(strings.TrimSpace(rawHost))
	if host == "" {
		return ""
	}

	if h, p, err := net.SplitHostPort(host); err == nil {
		if (scheme == "https" && p == "443") || (scheme == "http" && p == "80") || (scheme == "" && (p == "443" || p == "80")) {
			return formatBareHost(h)
		}
		return net.JoinHostPort(h, p)
	}
	return formatBareHost(strings.Trim(host, "[]"))
}

func formatBareHost(h string) string {
	if strings.Contains(h, ":") {
		return "[" + h + "]"
	}
	return h
}

func (c *Canonicalizer) canonicalizeHeaders(h http.Header) []HeaderPair {
	if len(h) == 0 {
		return nil
	}

	dynamicHop := make(map[string]struct{})
	for _, connVal := range h.Values("Connection") {
		for _, tok := range strings.Split(connVal, ",") {
			if name := strings.ToLower(strings.TrimSpace(tok)); name != "" {
				dynamicHop[name] = struct{}{}
			}
		}
	}

	var pairs []HeaderPair
	for name, vals := range h {
		lower := strings.ToLower(strings.TrimSpace(name))
		if lower == "" {
			continue
		}
		if _, isHop := hopByHopHeaders[lower]; isHop {
			continue
		}
		if _, isDynHop := dynamicHop[lower]; isDynHop {
			continue
		}
		if _, ignored := c.ignoreHeaders[lower]; ignored {
			continue
		}
		for _, v := range vals {
			val := strings.TrimSpace(v)
			if lower == "content-type" {
				val = normalizeContentTypeHeader(val)
			}
			pairs = append(pairs, HeaderPair{
				Name:  lower,
				Value: val,
			})
		}
	}

	slices.SortFunc(pairs, func(a, b HeaderPair) int {
		if a.Name != b.Name {
			return strings.Compare(a.Name, b.Name)
		}
		return strings.Compare(a.Value, b.Value)
	})
	return pairs
}

func normalizeContentTypeHeader(raw string) string {
	mt, params, err := mime.ParseMediaType(raw)
	if err != nil || mt == "" {
		return strings.ToLower(strings.TrimSpace(raw))
	}
	mt = strings.ToLower(mt)
	if len(params) == 0 {
		return mt
	}
	// Strip redundant utf-8 charset parameter so "application/json; charset=utf-8"
	// matches "application/json".
	if cs, ok := params["charset"]; ok && strings.EqualFold(cs, "utf-8") {
		delete(params, "charset")
	}
	if len(params) == 0 {
		return mt
	}
	return mime.FormatMediaType(mt, params)
}

func (c *Canonicalizer) canonicalizeQuery(rawQuery string) []QueryParam {
	if rawQuery == "" {
		return nil
	}
	parsed, err := url.ParseQuery(rawQuery)
	if err != nil || len(parsed) == 0 {
		return nil
	}

	keys := make([]string, 0, len(parsed))
	for k := range parsed {
		if _, ignored := c.ignoreQueryParams[strings.ToLower(k)]; ignored {
			continue
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)

	out := make([]QueryParam, 0, len(keys))
	for _, k := range keys {
		vals := slices.Clone(parsed[k])
		sort.Strings(vals)
		out = append(out, QueryParam{Key: k, Values: vals})
	}
	return out
}

func (c *Canonicalizer) canonicalizeBody(contentType string, body []byte) (string, []byte) {
	if len(body) == 0 {
		return "empty", nil
	}

	mediaType := ""
	if contentType != "" {
		if mt, _, err := mime.ParseMediaType(contentType); err == nil {
			mediaType = strings.ToLower(mt)
		}
	}

	switch {
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		if len(bytes.TrimSpace(body)) == 0 {
			return "empty", nil
		}
		if canon, ok := canonicalizeJSON(body, c.ignoreJSONFields); ok {
			return "json", canon
		}
		return "text", bytes.TrimSpace(body)

	case mediaType == "application/x-www-form-urlencoded":
		trimmed := strings.TrimSpace(string(body))
		if trimmed == "" {
			return "empty", nil
		}
		if parsed, err := url.ParseQuery(trimmed); err == nil {
			return "form", []byte(encodeSortedValues(parsed))
		}
		return "text", bytes.TrimSpace(body)

	case strings.HasPrefix(mediaType, "text/") || mediaType == "application/xml" || strings.HasSuffix(mediaType, "+xml"):
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) == 0 {
			return "empty", nil
		}
		return "text", trimmed

	default:
		return "binary", bytes.Clone(body)
	}
}

func canonicalizeJSON(body []byte, ignoreFields map[string]struct{}) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()

	var val any
	if err := dec.Decode(&val); err != nil {
		return nil, false
	}
	// Ensure no trailing non-whitespace tokens exist.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, false
	}

	cleaned := stripJSONFields(val, ignoreFields)
	var buf bytes.Buffer
	if err := encodeCanonicalJSON(&buf, cleaned); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

func stripJSONFields(val any, ignoreFields map[string]struct{}) any {
	switch typed := val.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, v := range typed {
			if _, ignored := ignoreFields[k]; ignored {
				continue
			}
			out[k] = stripJSONFields(v, ignoreFields)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = stripJSONFields(item, ignoreFields)
		}
		return out
	default:
		return val
	}
}

func encodeCanonicalJSON(buf *bytes.Buffer, val any) error {
	switch typed := val.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if typed {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case json.Number:
		buf.WriteString(typed.String())
	case string:
		b, err := json.Marshal(typed)
		if err != nil {
			return err
		}
		buf.Write(b)
	case []any:
		buf.WriteByte('[')
		for i, item := range typed {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := encodeCanonicalJSON(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for k := range typed {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, err := json.Marshal(k)
			if err != nil {
				return err
			}
			buf.Write(kb)
			buf.WriteByte(':')
			if err := encodeCanonicalJSON(buf, typed[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		b, err := json.Marshal(typed)
		if err != nil {
			return err
		}
		buf.Write(b)
	}
	return nil
}

func encodeSortedValues(vals url.Values) string {
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var buf strings.Builder
	first := true
	for _, k := range keys {
		vs := slices.Clone(vals[k])
		sort.Strings(vs)
		for _, v := range vs {
			if !first {
				buf.WriteByte('&')
			}
			first = false
			buf.WriteString(url.QueryEscape(k))
			buf.WriteByte('=')
			buf.WriteString(url.QueryEscape(v))
		}
	}
	return buf.String()
}

func computeFingerprint(cr CanonicalRequest) string {
	h := sha256.New()
	writeFramed := func(tag string, data []byte) {
		fmt.Fprintf(h, "%s:%d:", tag, len(data))
		h.Write(data)
		h.Write([]byte{'\n'})
	}

	writeFramed("M", []byte(cr.Method))
	writeFramed("H", []byte(cr.Host))
	writeFramed("R", []byte(cr.RouteTemplate))

	writeFramed("HC", []byte(strconv.Itoa(len(cr.Headers))))
	for _, hdr := range cr.Headers {
		writeFramed("HN", []byte(hdr.Name))
		writeFramed("HV", []byte(hdr.Value))
	}

	writeFramed("QC", []byte(strconv.Itoa(len(cr.Query))))
	for _, qp := range cr.Query {
		writeFramed("QK", []byte(qp.Key))
		writeFramed("QVC", []byte(strconv.Itoa(len(qp.Values))))
		for _, v := range qp.Values {
			writeFramed("QV", []byte(v))
		}
	}

	writeFramed("BT", []byte(cr.BodyType))
	writeFramed("B", cr.CanonicalBody)

	return hex.EncodeToString(h.Sum(nil))
}

func toLowerSet(items []string) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		if trimmed := strings.ToLower(strings.TrimSpace(item)); trimmed != "" {
			set[trimmed] = struct{}{}
		}
	}
	return set
}

func toExactSet(items []string) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			set[trimmed] = struct{}{}
		}
	}
	return set
}
