package verify

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/store"
)

var placeholderRe = regexp.MustCompile(`\{\{REDACTED_[A-Z0-9_]+\}\}`)

// RehydratedRequest holds transiently populated live request data solely in memory.
type RehydratedRequest struct {
	Headers map[string]string
	Query   string
}

// RehydrateRequest clones cassette headers/query in memory, applies explicit VerifyConfig
// credentials or well-known env bindings, and errors cleanly if any {{REDACTED_*}} placeholder
// cannot be resolved (never sending placeholders to live APIs and never modifying c on disk).
func RehydrateRequest(c *store.Cassette, cfg config.VerifyConfig, lookupEnv func(string) string) (RehydratedRequest, error) {
	if lookupEnv == nil {
		lookupEnv = os.Getenv
	}

	headers := make(map[string]string, len(c.Request.Headers))
	for k, v := range c.Request.Headers {
		headers[k] = v
	}

	hostKey := strings.ToLower(strings.TrimSpace(c.Host))
	applyCredBlock := func(cred config.VerifyCredentialConfig) {
		for k, v := range cred.Headers {
			resolved := expandEnvWith(v, lookupEnv)
			if resolved != "" {
				headers[setHeaderCaseInsensitive(headers, k)] = resolved
			}
		}
	}
	if globalCred, ok := cfg.Credentials["*"]; ok {
		applyCredBlock(globalCred)
	}
	if hostCred, ok := findCredentialBlock(cfg.Credentials, hostKey); ok {
		applyCredBlock(hostCred)
	}

	// Attempt host/placeholder env resolution for any remaining {{REDACTED_*}} headers.
	for k, v := range headers {
		if !placeholderRe.MatchString(v) {
			continue
		}
		if resolved, ok := resolveHeaderPlaceholder(hostKey, k, v, lookupEnv); ok {
			headers[k] = resolved
			continue
		}
		return RehydratedRequest{}, fmt.Errorf(
			"missing live credential for host %q header %q (%s); set %s or configure verify.credentials in mockforge.yaml",
			c.Host, k, v, expectedEnvHint(hostKey, v),
		)
	}

	query := c.Request.Query
	if query != "" {
		parsed, err := url.ParseQuery(query)
		if err == nil {
			applyQueryBlock := func(cred config.VerifyCredentialConfig) {
				for k, v := range cred.QueryParams {
					resolved := expandEnvWith(v, lookupEnv)
					if resolved != "" {
						parsed.Set(k, resolved)
					}
				}
			}
			if globalCred, ok := cfg.Credentials["*"]; ok {
				applyQueryBlock(globalCred)
			}
			if hostCred, ok := findCredentialBlock(cfg.Credentials, hostKey); ok {
				applyQueryBlock(hostCred)
			}

			for k, vals := range parsed {
				for i, val := range vals {
					if !placeholderRe.MatchString(val) {
						continue
					}
					if resolved, ok := resolveQueryPlaceholder(hostKey, k, val, lookupEnv); ok {
						vals[i] = resolved
						continue
					}
					return RehydratedRequest{}, fmt.Errorf(
						"missing live credential for host %q query param %q (%s); set %s or configure verify.credentials",
						c.Host, k, val, expectedEnvHint(hostKey, val),
					)
				}
			}
			query = parsed.Encode()
		}
	}

	return RehydratedRequest{
		Headers: headers,
		Query:   query,
	}, nil
}

func findCredentialBlock(m map[string]config.VerifyCredentialConfig, host string) (config.VerifyCredentialConfig, bool) {
	for k, v := range m {
		if strings.EqualFold(strings.TrimSpace(k), host) {
			return v, true
		}
	}
	return config.VerifyCredentialConfig{}, false
}

func setHeaderCaseInsensitive(headers map[string]string, target string) string {
	for existing := range headers {
		if strings.EqualFold(existing, target) {
			return existing
		}
	}
	return target
}

func expandEnvWith(s string, lookupEnv func(string) string) string {
	return os.Expand(s, lookupEnv)
}

func resolveHeaderPlaceholder(host, headerName, placeholder string, lookupEnv func(string) string) (string, bool) {
	token, envName := lookupProviderCredential(host, placeholder, lookupEnv)
	if !envName && token == "" {
		return "", false
	}
	if strings.EqualFold(headerName, "Authorization") {
		if strings.HasPrefix(token, "Bearer ") || strings.HasPrefix(token, "Basic ") {
			return token, true
		}
		if (strings.Contains(host, "razorpay") || strings.Contains(host, "twilio")) && strings.Contains(token, ":") {
			return "Basic " + base64.StdEncoding.EncodeToString([]byte(token)), true
		}
		return "Bearer " + token, true
	}
	return token, true
}

func resolveQueryPlaceholder(host, _ string, placeholder string, lookupEnv func(string) string) (string, bool) {
	token, ok := lookupProviderCredential(host, placeholder, lookupEnv)
	return token, ok
}

func lookupProviderCredential(host, placeholder string, lookupEnv func(string) string) (string, bool) {
	// Razorpay/Twilio key+secret pairs.
	if strings.Contains(host, "razorpay") || strings.Contains(placeholder, "RAZORPAY") {
		if k, s := lookupEnv("RAZORPAY_KEY_ID"), lookupEnv("RAZORPAY_KEY_SECRET"); k != "" && s != "" {
			return k + ":" + s, true
		}
	}
	if strings.Contains(host, "twilio") {
		if sid, tok := lookupEnv("TWILIO_ACCOUNT_SID"), lookupEnv("TWILIO_AUTH_TOKEN"); sid != "" && tok != "" {
			return sid + ":" + tok, true
		}
	}

	var candidates []string
	switch {
	case strings.Contains(placeholder, "OPENAI") || strings.Contains(host, "openai"):
		candidates = append(candidates, "OPENAI_API_KEY")
	case strings.Contains(placeholder, "STRIPE") || strings.Contains(host, "stripe"):
		candidates = append(candidates, "STRIPE_SECRET_KEY")
	case strings.Contains(placeholder, "GOOGLE") || strings.Contains(host, "generativelanguage"):
		candidates = append(candidates, "GEMINI_API_KEY")
	case strings.Contains(host, "anthropic"):
		candidates = append(candidates, "ANTHROPIC_API_KEY")
	}
	candidates = append(candidates, "MOCKFORGE_VERIFY_BEARER", "MOCKFORGE_VERIFY_API_KEY", "OPENAI_API_KEY", "STRIPE_SECRET_KEY", "GEMINI_API_KEY", "ANTHROPIC_API_KEY")

	for _, envVar := range candidates {
		if val := strings.TrimSpace(lookupEnv(envVar)); val != "" {
			return val, true
		}
	}
	return "", false
}

func expectedEnvHint(host, placeholder string) string {
	switch {
	case strings.Contains(placeholder, "OPENAI") || strings.Contains(host, "openai"):
		return "OPENAI_API_KEY"
	case strings.Contains(placeholder, "STRIPE") || strings.Contains(host, "stripe"):
		return "STRIPE_SECRET_KEY"
	case strings.Contains(placeholder, "RAZORPAY") || strings.Contains(host, "razorpay"):
		return "RAZORPAY_KEY_ID/RAZORPAY_KEY_SECRET"
	case strings.Contains(host, "twilio"):
		return "TWILIO_ACCOUNT_SID/TWILIO_AUTH_TOKEN"
	case strings.Contains(placeholder, "GOOGLE") || strings.Contains(host, "generativelanguage"):
		return "GEMINI_API_KEY"
	case strings.Contains(host, "anthropic"):
		return "ANTHROPIC_API_KEY"
	default:
		return "MOCKFORGE_VERIFY_BEARER or MOCKFORGE_VERIFY_API_KEY"
	}
}
