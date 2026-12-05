package ca

import (
	"errors"
	"fmt"
	"net"
	"strings"
)

// WrapEnvOptions configures optional behavior for WrappedEnv.
type WrapEnvOptions struct {
	SkipLoopbackNoProxy bool
}

// WrappedEnv returns a copy of baseEnv with scoped proxy and CA trust environment
// variables injected for a child process. It never exposes ca.key.
func WrappedEnv(baseEnv []string, root *RootCA, proxyAddr string) ([]string, error) {
	return WrappedEnvWithOptions(baseEnv, root, proxyAddr, WrapEnvOptions{})
}

// WrappedEnvWithOptions builds the scoped child environment with optional overrides.
func WrappedEnvWithOptions(baseEnv []string, root *RootCA, proxyAddr string, opts WrapEnvOptions) ([]string, error) {
	if root == nil || root.CertPath == "" || root.BundlePath == "" {
		return nil, errors.New("valid RootCA with CertPath and BundlePath is required")
	}

	proxyURL, err := normalizeProxyURL(proxyAddr)
	if err != nil {
		return nil, err
	}

	envMap := make(map[string]string, len(baseEnv)+10)
	order := make([]string, 0, len(baseEnv)+10)
	set := func(k, v string) {
		if _, exists := envMap[k]; !exists {
			order = append(order, k)
		}
		envMap[k] = v
	}
	get := func(k string) (string, bool) {
		v, ok := envMap[k]
		return v, ok
	}

	for _, entry := range baseEnv {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		set(k, v)
	}

	set("HTTP_PROXY", proxyURL)
	set("http_proxy", proxyURL)
	set("HTTPS_PROXY", proxyURL)
	set("https_proxy", proxyURL)

	if !opts.SkipLoopbackNoProxy {
		existingNoProxy, _ := get("NO_PROXY")
		if existingNoProxy == "" {
			existingNoProxy, _ = get("no_proxy")
		}
		mergedNoProxy := mergeNoProxy(existingNoProxy, "localhost", "127.0.0.1", "::1")
		set("NO_PROXY", mergedNoProxy)
		set("no_proxy", mergedNoProxy)
	}

	set("NODE_EXTRA_CA_CERTS", root.CertPath)
	if _, alreadySet := get("NODE_USE_ENV_PROXY"); !alreadySet {
		set("NODE_USE_ENV_PROXY", "1")
	}
	set("SSL_CERT_FILE", root.BundlePath)
	set("REQUESTS_CA_BUNDLE", root.BundlePath)

	out := make([]string, 0, len(order))
	for _, k := range order {
		out = append(out, k+"="+envMap[k])
	}
	return out, nil
}

func normalizeProxyURL(proxyAddr string) (string, error) {
	addr := strings.TrimSpace(proxyAddr)
	if addr == "" {
		return "", errors.New("proxy listen address must not be empty")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("invalid proxy address %q: %w", proxyAddr, err)
	}
	if port == "" {
		return "", fmt.Errorf("proxy address %q missing port", proxyAddr)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port), nil
}

func mergeNoProxy(existing string, required ...string) string {
	seen := make(map[string]struct{})
	var items []string
	add := func(s string) {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		items = append(items, trimmed)
	}

	for _, part := range strings.Split(existing, ",") {
		add(part)
	}
	for _, req := range required {
		add(req)
	}
	return strings.Join(items, ",")
}
