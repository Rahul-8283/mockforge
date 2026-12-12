package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Rahul-8283/mockforge/state"
	"gopkg.in/yaml.v3"
)

// Mode controls how MockForge handles intercepted requests.
type Mode string

const (
	ModeAuto   Mode = "auto"
	ModeRecord Mode = "record"
	ModeReplay Mode = "replay"
)

// Config represents the top-level mockforge.yaml configuration.
type Config struct {
	Version   int             `yaml:"version"`
	Mode      Mode            `yaml:"mode"`
	Proxy     ProxyConfig     `yaml:"proxy"`
	Storage   StorageConfig   `yaml:"storage"`
	Matching  MatchingConfig  `yaml:"matching"`
	State     StateConfig     `yaml:"state,omitempty"`
	Webhooks  WebhooksConfig  `yaml:"webhooks"`
	Chaos     ChaosConfig     `yaml:"chaos"`
	Synthesis SynthesisConfig `yaml:"synthesis"`
	Verify    VerifyConfig    `yaml:"verify"`
}

// ProxyConfig configures the local MITM listener and host allowlist.
type ProxyConfig struct {
	Listen    string   `yaml:"listen"`
	Allowlist []string `yaml:"allowlist"`
}

// StorageConfig configures cassette persistence and index location.
type StorageConfig struct {
	Dir             string `yaml:"dir"`
	Format          string `yaml:"format"`
	MaxCaptureBytes int64  `yaml:"max_capture_bytes,omitempty"`
}

// MatchingConfig configures semantic request normalization and route templates.
type MatchingConfig struct {
	IgnoreHeaders     []string `yaml:"ignore_headers"`
	IgnoreQueryParams []string `yaml:"ignore_query_params,omitempty"`
	IgnoreJSONFields  []string `yaml:"ignore_json_fields"`
	RouteTemplates    []string `yaml:"route_templates"`
}

// StateConfig configures in-memory stateful resource tracking.
type StateConfig struct {
	Resources []state.ResourceConfig `yaml:"resources,omitempty"`
}

// WebhookRule configures an asynchronous webhook callback and optional chaos modifiers.
type WebhookRule struct {
	Event            string `yaml:"event" json:"event"`
	Provider         string `yaml:"provider" json:"provider"`
	Path             string `yaml:"path" json:"path"`
	HeaderName       string `yaml:"header_name,omitempty" json:"header_name,omitempty"`
	DelayMS          int    `yaml:"delay_ms,omitempty" json:"delay_ms,omitempty"`
	JitterMS         int    `yaml:"jitter_ms,omitempty" json:"jitter_ms,omitempty"`
	Duplicate        bool   `yaml:"duplicate,omitempty" json:"duplicate,omitempty"`
	DuplicateCount   int    `yaml:"duplicate_count,omitempty" json:"duplicate_count,omitempty"`
	DuplicateDelayMS int    `yaml:"duplicate_delay_ms,omitempty" json:"duplicate_delay_ms,omitempty"`
}

// WebhooksConfig configures async local webhook delivery targets and signing secrets.
type WebhooksConfig struct {
	TargetBaseURL string            `yaml:"target_base_url"`
	Secrets       map[string]string `yaml:"secrets"`
	Rules         []WebhookRule     `yaml:"rules,omitempty"`
}

// ChaosConfig configures fault injection rules and live hot-reloading.
type ChaosConfig struct {
	HotReload bool        `yaml:"hot_reload"`
	Rules     []ChaosRule `yaml:"rules"`
}

// ChaosRule defines fault behavior for matching routes.
type ChaosRule struct {
	Name            string            `yaml:"name" json:"name"`
	Enabled         bool              `yaml:"enabled" json:"enabled"`
	Match           string            `yaml:"match" json:"match"`
	LatencyMS       int               `yaml:"latency_ms" json:"latency_ms,omitempty"`
	JitterMS        int               `yaml:"jitter_ms" json:"jitter_ms,omitempty"`
	FailAttempts    int               `yaml:"fail_attempts" json:"fail_attempts,omitempty"`
	FailStatus      int               `yaml:"fail_status" json:"fail_status,omitempty"`
	FailHeaders     map[string]string `yaml:"fail_headers" json:"fail_headers,omitempty"`
	SSEDropAtChunk  int               `yaml:"sse_drop_at_chunk" json:"sse_drop_at_chunk,omitempty"`
	TCPResetMidBody bool              `yaml:"tcp_reset_mid_body" json:"tcp_reset_mid_body,omitempty"`
	MalformedJSON   bool              `yaml:"malformed_json,omitempty" json:"malformed_json,omitempty"`
	CounterScope    string            `yaml:"counter_scope,omitempty" json:"counter_scope,omitempty"`
}

// SynthesisConfig configures AI cache-miss synthesis and scenario compilation.
type SynthesisConfig struct {
	Enabled          bool   `yaml:"enabled"`
	Provider         string `yaml:"provider"`
	Model            string `yaml:"model,omitempty"`
	MaxRepairRetries int    `yaml:"max_repair_retries"`
	OfflineFallback  bool   `yaml:"offline_fallback,omitempty"`
}

// VerifyCredentialConfig maps host headers and query params used transiently during live verification.
type VerifyCredentialConfig struct {
	Headers     map[string]string `yaml:"headers,omitempty"`
	QueryParams map[string]string `yaml:"query_params,omitempty"`
}

// VerifyConfig configures live API schema drift verification.
type VerifyConfig struct {
	SamplePerRoute     int                               `yaml:"sample_per_route"`
	FailOnRemovedField bool                              `yaml:"fail_on_removed_field"`
	FailOnTypeChange   bool                              `yaml:"fail_on_type_change"`
	FailOnAddedField   bool                              `yaml:"fail_on_added_field"`
	SafeRoutes         []string                          `yaml:"safe_routes,omitempty"`
	Credentials        map[string]VerifyCredentialConfig `yaml:"credentials,omitempty"`
}

// Default returns baseline configuration values.
func Default() Config {
	return Config{
		Version: 1,
		Mode:    ModeAuto,
		Proxy: ProxyConfig{
			Listen: "127.0.0.1:8899",
		},
		Storage: StorageConfig{
			Dir:             ".mockforge",
			Format:          "yaml",
			MaxCaptureBytes: 10 * 1024 * 1024,
		},
		Matching: MatchingConfig{
			IgnoreHeaders: []string{
				"Authorization", "Proxy-Authorization", "X-Request-Id", "Date", "User-Agent", "Cookie",
			},
			IgnoreQueryParams: []string{
				"ts", "nonce", "_t",
			},
			IgnoreJSONFields: []string{
				"timestamp", "created_at", "updated_at", "nonce", "request_id", "idempotency_key",
			},
		},
		Synthesis: SynthesisConfig{
			Provider:         "gemini",
			MaxRepairRetries: 2,
		},
		Verify: VerifyConfig{
			SamplePerRoute:     1,
			FailOnRemovedField: true,
			FailOnTypeChange:   true,
		},
	}
}

// Load reads a YAML file, expands ${ENV} placeholders, applies defaults, and validates.
func Load(path string) (Config, error) {
	cfg := Default()
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read config %q: %w", path, err)
	}
	expanded := os.ExpandEnv(string(raw))
	if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %q: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// LoadOrDefault loads config from path, or returns Default() when explicit is false and the file is absent.
func LoadOrDefault(path string, explicit bool) (Config, bool, error) {
	cfg, err := Load(path)
	if err == nil {
		return cfg, true, nil
	}
	if !explicit && errors.Is(err, os.ErrNotExist) {
		return Default(), false, nil
	}
	return cfg, false, err
}

// ApplyOverrides mutates in-memory runtime fields from CLI flags without altering disk files.
func (c *Config) ApplyOverrides(mode string, port int) error {
	if mode != "" {
		c.Mode = Mode(mode)
	}
	if port != 0 {
		if port < 1 || port > 65535 {
			return fmt.Errorf("invalid port %d (expected 1..65535)", port)
		}
		host, _, err := net.SplitHostPort(c.Proxy.Listen)
		if err != nil || host == "" {
			host = "127.0.0.1"
		}
		c.Proxy.Listen = net.JoinHostPort(host, strconv.Itoa(port))
	}
	return c.Validate()
}

// WriteStarterIfAbsent writes a default configuration file atomically if path does not already exist.
func WriteStarterIfAbsent(path string) (bool, error) {
	data, err := yaml.Marshal(Default())
	if err != nil {
		return false, fmt.Errorf("marshal starter config: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, fmt.Errorf("create starter config %q: %w", path, err)
	}
	defer f.Close()

	if _, err := f.Write(data); err != nil {
		return false, fmt.Errorf("write starter config %q: %w", path, err)
	}
	return true, nil
}

// Validate enforces structural and runtime constraints.
func (c Config) Validate() error {
	if c.Version != 1 {
		return fmt.Errorf("unsupported config version %d (expected 1)", c.Version)
	}
	if !slices.Contains([]Mode{ModeAuto, ModeRecord, ModeReplay}, c.Mode) {
		return fmt.Errorf("invalid mode %q", c.Mode)
	}
	if _, _, err := net.SplitHostPort(c.Proxy.Listen); err != nil {
		return fmt.Errorf("invalid proxy.listen %q: %w", c.Proxy.Listen, err)
	}
	if !slices.Contains([]string{"yaml", "json"}, c.Storage.Format) {
		return fmt.Errorf("invalid storage.format %q", c.Storage.Format)
	}
	if c.Storage.Dir == "" {
		return errors.New("storage.dir must not be empty")
	}
	if c.Storage.MaxCaptureBytes < 0 {
		return fmt.Errorf("storage.max_capture_bytes must be >= 0 (got %d)", c.Storage.MaxCaptureBytes)
	}
	if c.Synthesis.Enabled && !slices.Contains([]string{"gemini", "claude", "openai"}, c.Synthesis.Provider) {
		return fmt.Errorf("invalid synthesis.provider %q", c.Synthesis.Provider)
	}
	for i, r := range c.Chaos.Rules {
		if r.Enabled && strings.TrimSpace(r.Match) == "" {
			return fmt.Errorf("chaos.rules[%d].match must not be empty when enabled", i)
		}
		if r.LatencyMS < 0 || r.JitterMS < 0 || r.FailAttempts < 0 || r.SSEDropAtChunk < 0 {
			return fmt.Errorf("chaos.rules[%d] delays, attempts, and chunk indexes must be >= 0", i)
		}
		if r.FailStatus != 0 && (r.FailStatus < 100 || r.FailStatus > 599) {
			return fmt.Errorf("chaos.rules[%d].fail_status %d out of range (100..599)", i, r.FailStatus)
		}
		if r.CounterScope != "" && !slices.Contains([]string{"route", "rule", "instance"}, r.CounterScope) {
			return fmt.Errorf("chaos.rules[%d].counter_scope %q invalid (expected route|rule|instance)", i, r.CounterScope)
		}
	}
	return nil
}
