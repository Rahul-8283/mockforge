package redact

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// Typed redaction placeholders emitted across the four scrubbing passes.
const (
	PlaceholderBearer      = "{{REDACTED_BEARER}}"
	PlaceholderAPIKey      = "{{REDACTED_API_KEY}}"
	PlaceholderCookie      = "{{REDACTED_COOKIE}}"
	PlaceholderSignature   = "{{REDACTED_SIGNATURE}}"
	PlaceholderOpenAIKey   = "{{REDACTED_OPENAI_KEY}}"
	PlaceholderStripeKey   = "{{REDACTED_STRIPE_KEY}}"
	PlaceholderRazorpayKey = "{{REDACTED_RAZORPAY_KEY}}"
	PlaceholderGoogleKey   = "{{REDACTED_GOOGLE_KEY}}"
	PlaceholderSlackToken  = "{{REDACTED_SLACK_TOKEN}}"
	PlaceholderAWSKey      = "{{REDACTED_AWS_KEY}}"
	PlaceholderJWT         = "{{REDACTED_JWT}}"
	PlaceholderSecret      = "{{REDACTED_SECRET}}"
	PlaceholderHighEntropy = "{{REDACTED_HIGH_ENTROPY}}"
)

const (
	defaultEntropyMinLen    = 20
	defaultEntropyThreshold = 4.5
)

var sensitiveHeaderPlaceholders = map[string]string{
	"authorization":       PlaceholderBearer,
	"proxy-authorization": PlaceholderBearer,
	"x-api-key":           PlaceholderAPIKey,
	"api-key":             PlaceholderAPIKey,
	"cookie":              PlaceholderCookie,
	"set-cookie":          PlaceholderCookie,
	"x-razorpay-signature": PlaceholderSignature,
	"stripe-signature":     PlaceholderSignature,
	"x-twilio-signature":   PlaceholderSignature,
}

type tokenRule struct {
	re          *regexp.Regexp
	placeholder string
}

var providerTokenRules = []tokenRule{
	{re: regexp.MustCompile(`\bsk-proj-[A-Za-z0-9_-]{16,}\b`), placeholder: PlaceholderOpenAIKey},
	{re: regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`), placeholder: PlaceholderOpenAIKey},
	{re: regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{16,}\b`), placeholder: PlaceholderStripeKey},
	{re: regexp.MustCompile(`\bwhsec_[A-Za-z0-9]{16,}\b`), placeholder: PlaceholderStripeKey},
	{re: regexp.MustCompile(`\brzp_(?:live|test)_[A-Za-z0-9]{12,}\b`), placeholder: PlaceholderRazorpayKey},
	{re: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{20,}\b`), placeholder: PlaceholderGoogleKey},
	{re: regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z-]{10,}\b`), placeholder: PlaceholderSlackToken},
	{re: regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), placeholder: PlaceholderAWSKey},
	{re: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{4,}\.eyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\b`), placeholder: PlaceholderJWT},
}

var (
	uuidRe    = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	iso8601Re = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?$`)
	sha256Re  = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	redactRe  = regexp.MustCompile(`^\{\{REDACTED_[A-Z0-9_]+\}\}$`)
)

// Scrubber performs deterministic 4-pass secret and PII redaction in memory.
type Scrubber struct {
	entropyMinLen    int
	entropyThreshold float64
}

// New creates a Scrubber with standard Phase 2 redaction rules.
func New() *Scrubber {
	return &Scrubber{
		entropyMinLen:    defaultEntropyMinLen,
		entropyThreshold: defaultEntropyThreshold,
	}
}

// ScrubHeaders returns a scrubbed clone of an http.Header (Pass 1 + Pass 2 + Pass 4).
func (s *Scrubber) ScrubHeaders(h http.Header) http.Header {
	if h == nil {
		return nil
	}
	out := make(http.Header, len(h))
	for name, vals := range h {
		lower := strings.ToLower(strings.TrimSpace(name))
		if ph, sensitive := sensitiveHeaderPlaceholders[lower]; sensitive {
			out[name] = []string{ph}
			continue
		}
		cloned := make([]string, len(vals))
		for i, v := range vals {
			cloned[i] = s.ScrubText(v)
		}
		out[name] = cloned
	}
	return out
}

// ScrubHeaderMap returns a scrubbed copy of a flat string header map.
func (s *Scrubber) ScrubHeaderMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		lower := strings.ToLower(strings.TrimSpace(k))
		if ph, sensitive := sensitiveHeaderPlaceholders[lower]; sensitive {
			out[k] = ph
			continue
		}
		out[k] = s.ScrubText(v)
	}
	return out
}

// ScrubQuery scrubs sensitive query parameter keys (Pass 3) and token/entropy values (Pass 2 + Pass 4).
func (s *Scrubber) ScrubQuery(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	parsed, err := url.ParseQuery(rawQuery)
	if err != nil {
		return s.ScrubText(rawQuery)
	}
	for k, vals := range parsed {
		if isSensitiveKey(k) {
			for i, v := range vals {
				if v != "" && !isRedactedPlaceholder(v) {
					vals[i] = PlaceholderSecret
				}
			}
			continue
		}
		for i, v := range vals {
			vals[i] = s.ScrubText(v)
		}
	}
	return parsed.Encode()
}

// ScrubText applies Pass 2 (known provider token patterns) and Pass 4 (Shannon entropy) to plain text.
func (s *Scrubber) ScrubText(text string) string {
	if text == "" {
		return ""
	}
	out := scrubProviderTokens(text)
	return s.scrubHighEntropyText(out)
}

// ContainsSecret reports whether text still contains an unredacted provider token or high-entropy string.
func (s *Scrubber) ContainsSecret(text string) bool {
	if text == "" {
		return false
	}
	for _, rule := range providerTokenRules {
		if rule.re.MatchString(text) {
			return true
		}
	}
	for _, tok := range splitUnbrokenTokens(text) {
		if s.isHighEntropySecret(tok) {
			return true
		}
	}
	return false
}

func scrubProviderTokens(text string) string {
	out := text
	for _, rule := range providerTokenRules {
		out = rule.re.ReplaceAllString(out, rule.placeholder)
	}
	return out
}

func (s *Scrubber) scrubHighEntropyText(text string) string {
	if len(text) < s.entropyMinLen {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))

	i := 0
	for i < len(text) {
		if isTokenSeparator(rune(text[i])) {
			b.WriteByte(text[i])
			i++
			continue
		}
		j := i
		for j < len(text) && !isTokenSeparator(rune(text[j])) {
			j++
		}
		tok := text[i:j]
		if s.isHighEntropySecret(tok) {
			b.WriteString(PlaceholderHighEntropy)
		} else {
			b.WriteString(tok)
		}
		i = j
	}
	return b.String()
}

func (s *Scrubber) isHighEntropySecret(tok string) bool {
	cleaned := strings.Trim(tok, `"'`+"`"+`,;()[]{}<>`)
	if len(cleaned) < s.entropyMinLen {
		return false
	}
	if isExemptFormat(cleaned) {
		return false
	}
	return shannonEntropy(cleaned) >= s.entropyThreshold
}

func isExemptFormat(tok string) bool {
	if isRedactedPlaceholder(tok) {
		return true
	}
	if uuidRe.MatchString(tok) || iso8601Re.MatchString(tok) || sha256Re.MatchString(tok) {
		return true
	}
	lower := strings.ToLower(tok)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return true
	}
	return false
}

func isRedactedPlaceholder(s string) bool {
	return redactRe.MatchString(strings.TrimSpace(s))
}

func isSensitiveKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	if strings.Contains(k, "secret") || strings.Contains(k, "password") {
		return true
	}
	switch k {
	case "token", "api_key", "apikey", "private_key", "privatekey",
		"access_key", "accesskey", "refresh_token", "refreshtoken",
		"access_token", "id_token", "auth_token", "session_token":
		return true
	}
	return strings.HasSuffix(k, "_token") ||
		strings.HasSuffix(k, "_api_key") ||
		strings.HasSuffix(k, "_private_key") ||
		strings.HasSuffix(k, "_access_key")
}

func splitUnbrokenTokens(text string) []string {
	return strings.FieldsFunc(text, isTokenSeparator)
}

func isTokenSeparator(r rune) bool {
	return unicode.IsSpace(r) || r == '=' || r == '&' || r == '"' || r == '\'' || r == ','
}

// shannonEntropy computes base-2 Shannon entropy (bits per byte/character).
func shannonEntropy(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	var counts [256]int
	for i := 0; i < len(s); i++ {
		counts[s[i]]++
	}
	length := float64(len(s))
	var entropy float64
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) / length
		entropy -= p * math.Log2(p)
	}
	return entropy
}

func (s *Scrubber) scrubJSONValue(val any) any {
	switch typed := val.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, v := range typed {
			if isSensitiveKey(k) {
				if str, ok := v.(string); ok && str != "" && !isRedactedPlaceholder(str) {
					out[k] = PlaceholderSecret
					continue
				}
			}
			out[k] = s.scrubJSONValue(v)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = s.scrubJSONValue(item)
		}
		return out
	case string:
		return s.ScrubText(typed)
	default:
		return val
	}
}

func (s *Scrubber) scrubJSONBytes(body []byte) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()

	var val any
	if err := dec.Decode(&val); err != nil {
		return nil, false
	}
	scrubbed := s.scrubJSONValue(val)
	encoded, err := json.Marshal(scrubbed)
	if err != nil {
		return nil, false
	}
	return encoded, true
}
