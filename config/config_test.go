package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultValidate(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatalf("Default().Validate() returned unexpected error: %v", err)
	}
}

func TestLoadExampleConfigAndEnvExpansion(t *testing.T) {
	t.Setenv("MOCKFORGE_RAZORPAY_WEBHOOK_SECRET", "rzp_test_secret_123")
	t.Setenv("MOCKFORGE_STRIPE_WEBHOOK_SECRET", "whsec_test_456")

	cfg, err := Load(filepath.Join("..", "mockforge.example.yaml"))
	if err != nil {
		t.Fatalf("Load(mockforge.example.yaml) failed: %v", err)
	}

	if cfg.Mode != ModeAuto {
		t.Errorf("expected mode %q, got %q", ModeAuto, cfg.Mode)
	}
	if cfg.Proxy.Listen != "127.0.0.1:8899" {
		t.Errorf("expected proxy.listen 127.0.0.1:8899, got %q", cfg.Proxy.Listen)
	}
	if len(cfg.Proxy.Allowlist) != 3 {
		t.Errorf("expected 3 allowlist hosts, got %d", len(cfg.Proxy.Allowlist))
	}
	if cfg.Webhooks.Secrets["razorpay"] != "rzp_test_secret_123" {
		t.Errorf("expected expanded razorpay secret, got %q", cfg.Webhooks.Secrets["razorpay"])
	}
	if cfg.Webhooks.Secrets["stripe"] != "whsec_test_456" {
		t.Errorf("expected expanded stripe secret, got %q", cfg.Webhooks.Secrets["stripe"])
	}
}

func TestLoadMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "does-not-exist.yaml"))
	if err == nil {
		t.Fatal("expected error when loading missing config file, got nil")
	}
}

func TestLoadInvalidYAML(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(p, []byte("version: [\n"), 0o600); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("expected parse error for invalid YAML, got nil")
	}
}

func TestValidateErrors(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{
			name:   "unsupported version",
			mutate: func(c *Config) { c.Version = 2 },
		},
		{
			name:   "invalid mode",
			mutate: func(c *Config) { c.Mode = "passthrough" },
		},
		{
			name:   "invalid proxy listen",
			mutate: func(c *Config) { c.Proxy.Listen = "invalid-no-port" },
		},
		{
			name:   "invalid storage format",
			mutate: func(c *Config) { c.Storage.Format = "toml" },
		},
		{
			name:   "empty storage dir",
			mutate: func(c *Config) { c.Storage.Dir = "" },
		},
		{
			name:   "negative storage max_capture_bytes",
			mutate: func(c *Config) { c.Storage.MaxCaptureBytes = -1 },
		},
		{
			name: "invalid synthesis provider when enabled",
			mutate: func(c *Config) {
				c.Synthesis.Enabled = true
				c.Synthesis.Provider = "unknown-llm"
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			tc.mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Errorf("expected validation error for %s, got nil", tc.name)
			}
		})
	}
}

func TestLoadOrDefault(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "mockforge.yaml")

	cfg, found, err := LoadOrDefault(missing, false)
	if err != nil {
		t.Fatalf("LoadOrDefault(implicit missing) failed: %v", err)
	}
	if found {
		t.Fatal("expected found=false when implicit config is absent")
	}
	if cfg.Proxy.Listen != "127.0.0.1:8899" {
		t.Errorf("expected default listen address, got %q", cfg.Proxy.Listen)
	}

	if _, _, err := LoadOrDefault(missing, true); err == nil {
		t.Fatal("expected error when explicit config path is missing")
	}
}

func TestApplyOverrides(t *testing.T) {
	cfg := Default()
	cfg.Proxy.Listen = "0.0.0.0:8899"

	if err := cfg.ApplyOverrides("replay", 9090); err != nil {
		t.Fatalf("ApplyOverrides returned unexpected error: %v", err)
	}
	if cfg.Mode != ModeReplay {
		t.Errorf("expected mode replay, got %q", cfg.Mode)
	}
	if cfg.Proxy.Listen != "0.0.0.0:9090" {
		t.Errorf("expected host preserved with overridden port 0.0.0.0:9090, got %q", cfg.Proxy.Listen)
	}

	if err := cfg.ApplyOverrides("", 70000); err == nil {
		t.Fatal("expected error for out-of-range port 70000")
	}
	if err := cfg.ApplyOverrides("badmode", 0); err == nil {
		t.Fatal("expected error for invalid mode")
	}
}

func TestWriteStarterIfAbsent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mockforge.yaml")

	created, err := WriteStarterIfAbsent(p)
	if err != nil {
		t.Fatalf("WriteStarterIfAbsent(new) failed: %v", err)
	}
	if !created {
		t.Fatal("expected created=true for new starter file")
	}

	loaded, err := Load(p)
	if err != nil {
		t.Fatalf("Load(starter) failed: %v", err)
	}
	if loaded.Proxy.Listen != "127.0.0.1:8899" {
		t.Errorf("expected default listen in starter file, got %q", loaded.Proxy.Listen)
	}

	if err := os.WriteFile(p, []byte("version: 1\nmode: replay\nproxy:\n  listen: 127.0.0.1:7777\n"), 0o600); err != nil {
		t.Fatalf("overwrite custom file: %v", err)
	}

	created, err = WriteStarterIfAbsent(p)
	if err != nil {
		t.Fatalf("WriteStarterIfAbsent(existing) failed: %v", err)
	}
	if created {
		t.Fatal("expected created=false when file already exists")
	}

	loaded, err = Load(p)
	if err != nil {
		t.Fatalf("Load(existing) failed: %v", err)
	}
	if loaded.Proxy.Listen != "127.0.0.1:7777" {
		t.Errorf("expected existing config untouched, got %q", loaded.Proxy.Listen)
	}
}
