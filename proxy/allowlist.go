package proxy

import (
	"fmt"
	"net"
	"strings"

	"github.com/Rahul-8283/mockforge/ca"
)

// Allowlist evaluates whether a target host should undergo TLS MITM interception.
// An empty allowlist defaults to passthrough-all for safety.
type Allowlist struct {
	exact     map[string]struct{}
	wildcards []string // stored as ".example.com" for "*.example.com"
}

// NewAllowlist compiles exact and wildcard (*.domain) host patterns.
func NewAllowlist(patterns []string) *Allowlist {
	al := &Allowlist{
		exact: make(map[string]struct{}),
	}
	for _, raw := range patterns {
		p := strings.ToLower(strings.TrimSpace(raw))
		p = strings.TrimRight(p, ".")
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "*.") {
			suffix := strings.TrimPrefix(p, "*") // ".domain.tld"
			if len(suffix) > 1 {
				al.wildcards = append(al.wildcards, suffix)
			}
			continue
		}
		al.exact[p] = struct{}{}
	}
	return al
}

// Allows reports whether host matches the configured allowlist.
func (a *Allowlist) Allows(rawHost string) bool {
	if a == nil || (len(a.exact) == 0 && len(a.wildcards) == 0) {
		return false
	}

	host, err := ca.NormalizeHost(rawHost)
	if err != nil {
		return false
	}

	if _, ok := a.exact[host]; ok {
		return true
	}
	for _, suffix := range a.wildcards {
		// "*.openai.com" (suffix ".openai.com") matches "api.openai.com" and "v1.api.openai.com",
		// but not bare "openai.com".
		if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
			return true
		}
	}
	return false
}

// SplitAuthority parses a CONNECT or Host authority into normalized host and port.
func SplitAuthority(authority, defaultPort string) (host, port string, err error) {
	trimmed := strings.TrimSpace(authority)
	if trimmed == "" {
		return "", "", fmt.Errorf("empty authority")
	}

	if h, p, splitErr := net.SplitHostPort(trimmed); splitErr == nil {
		norm, normErr := ca.NormalizeHost(h)
		if normErr != nil {
			return "", "", normErr
		}
		if p == "" {
			p = defaultPort
		}
		if p == "" {
			return "", "", fmt.Errorf("missing port in %q", authority)
		}
		return norm, p, nil
	}

	norm, normErr := ca.NormalizeHost(trimmed)
	if normErr != nil {
		return "", "", fmt.Errorf("invalid authority %q: %w", authority, normErr)
	}
	if defaultPort == "" {
		return "", "", fmt.Errorf("missing port in %q", authority)
	}
	return norm, defaultPort, nil
}
