package ca

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestWrappedEnvInjectsScopedVarsWithoutKey(t *testing.T) {
	rootRes, err := EnsureRootCA(EnsureOptions{
		ConfigDir:      t.TempDir(),
		SystemRootsPEM: generateFixtureRootPEM(t, "Fixture System Root"),
	})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	base := []string{
		"PATH=/usr/bin:/bin",
		"NO_PROXY=internal.corp,localhost",
		"CUSTOM_SECRET=keep_me",
	}

	env, err := WrappedEnv(base, rootRes.CA, "0.0.0.0:8899")
	if err != nil {
		t.Fatalf("WrappedEnv failed: %v", err)
	}

	got := make(map[string]string, len(env))
	for _, entry := range env {
		k, v, _ := strings.Cut(entry, "=")
		got[k] = v
		if strings.Contains(v, filepath.Base(rootRes.CA.KeyPath)) {
			t.Fatalf("private key path %q leaked into env var %s=%q", rootRes.CA.KeyPath, k, v)
		}
	}

	wantExact := map[string]string{
		"PATH":                "/usr/bin:/bin",
		"CUSTOM_SECRET":       "keep_me",
		"HTTP_PROXY":          "http://127.0.0.1:8899",
		"http_proxy":          "http://127.0.0.1:8899",
		"HTTPS_PROXY":         "http://127.0.0.1:8899",
		"https_proxy":         "http://127.0.0.1:8899",
		"NO_PROXY":            "internal.corp,localhost,127.0.0.1,::1",
		"no_proxy":            "internal.corp,localhost,127.0.0.1,::1",
		"NODE_EXTRA_CA_CERTS": rootRes.CA.CertPath,
		"NODE_USE_ENV_PROXY":  "1",
		"SSL_CERT_FILE":       rootRes.CA.BundlePath,
		"REQUESTS_CA_BUNDLE":  rootRes.CA.BundlePath,
	}

	for k, want := range wantExact {
		if got[k] != want {
			t.Errorf("env[%q] = %q, want %q", k, got[k], want)
		}
	}
}

func TestWrappedEnvPreservesExplicitNodeUseEnvProxy(t *testing.T) {
	rootRes, err := EnsureRootCA(EnsureOptions{
		ConfigDir:      t.TempDir(),
		SystemRootsPEM: generateFixtureRootPEM(t, "Fixture System Root"),
	})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	env, err := WrappedEnv([]string{"NODE_USE_ENV_PROXY=0"}, rootRes.CA, "127.0.0.1:9900")
	if err != nil {
		t.Fatalf("WrappedEnv failed: %v", err)
	}

	for _, entry := range env {
		if entry == "NODE_USE_ENV_PROXY=0" {
			return
		}
	}
	t.Fatalf("expected existing NODE_USE_ENV_PROXY=0 to be preserved, got %v", env)
}
