package synth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/redact"
	"gopkg.in/yaml.v3"
)

const scenarioJSONSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "chaos_rules": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["name", "enabled", "match"],
        "properties": {
          "name": { "type": "string", "minLength": 1 },
          "enabled": { "type": "boolean" },
          "match": { "type": "string", "minLength": 1 },
          "latency_ms": { "type": "integer", "minimum": 0 },
          "jitter_ms": { "type": "integer", "minimum": 0 },
          "fail_attempts": { "type": "integer", "minimum": 0 },
          "fail_status": { "type": "integer", "minimum": 100, "maximum": 599 },
          "fail_headers": {
            "type": "object",
            "additionalProperties": { "type": "string" }
          },
          "sse_drop_at_chunk": { "type": "integer", "minimum": 0 },
          "tcp_reset_mid_body": { "type": "boolean" },
          "malformed_json": { "type": "boolean" },
          "counter_scope": { "type": "string", "enum": ["route", "rule", "instance"] }
        }
      }
    },
    "webhook_rules": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["event", "provider", "path"],
        "properties": {
          "event": { "type": "string", "minLength": 1 },
          "provider": { "type": "string", "enum": ["razorpay", "stripe", "twilio", "generic"] },
          "path": { "type": "string", "minLength": 1 },
          "header_name": { "type": "string" },
          "delay_ms": { "type": "integer", "minimum": 0 },
          "jitter_ms": { "type": "integer", "minimum": 0 },
          "duplicate": { "type": "boolean" },
          "duplicate_count": { "type": "integer", "minimum": 0 },
          "duplicate_delay_ms": { "type": "integer", "minimum": 0 }
        }
      }
    }
  }
}`

// CompileRequest configures a natural-language scenario compilation pass.
type CompileRequest struct {
	Prompt     string
	Config     config.Config
	SchemasDir string
}

// CompiledScenario holds the schema-validated ChaosRules, WebhookRules, warnings, and YAML snippet.
type CompiledScenario struct {
	ChaosRules   []config.ChaosRule   `json:"chaos_rules,omitempty"`
	WebhookRules []config.WebhookRule `json:"webhook_rules,omitempty"`
	Warnings     []string             `json:"warnings,omitempty"`
	YAMLBytes    []byte               `json:"-"`
}

// ScenarioCompiler converts plain-English failure/webhook descriptions into validated YAML rules.
type ScenarioCompiler struct {
	client   ProviderClient
	scrubber *redact.Scrubber
}

// NewScenarioCompiler constructs a ScenarioCompiler using client and scrubber.
func NewScenarioCompiler(client ProviderClient, scrubber *redact.Scrubber) (*ScenarioCompiler, error) {
	if client == nil {
		return nil, errors.New("scenario compiler requires a non-nil ProviderClient")
	}
	if scrubber == nil {
		scrubber = redact.New()
	}
	return &ScenarioCompiler{
		client:   client,
		scrubber: scrubber,
	}, nil
}

// Compile translates req.Prompt into schema-validated ChaosRule and WebhookRule YAML.
func (sc *ScenarioCompiler) Compile(ctx context.Context, req CompileRequest) (*CompiledScenario, error) {
	if sc == nil {
		return nil, errors.New("scenario compiler is nil")
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return nil, errors.New("scenario prompt must not be empty")
	}

	compiledSchema, err := compileJSONSchema([]byte(scenarioJSONSchema))
	if err != nil {
		return nil, fmt.Errorf("compile scenario schema: %w", err)
	}

	grounding, knownRoutes := assembleScenarioGrounding(req.Config, req.SchemasDir)
	sysPrompt := "You are MockForge's scenario compiler. Translate the user's plain-English test scenario into deterministic chaos_rules and/or webhook_rules JSON strictly conforming to the target schema. Never invent unsupported fields."
	userPrompt := fmt.Sprintf("Natural-Language Scenario:\n%s\n\nProject Grounding:\n%s",
		sc.scrubber.ScrubText(prompt), grounding)

	rawOut, err := sc.client.GenerateJSON(ctx, GenerateRequest{
		SystemPrompt: sysPrompt,
		UserPrompt:   userPrompt,
		TargetSchema: json.RawMessage(scenarioJSONSchema),
		SchemaName:   "compiled_scenario",
	})
	if err != nil {
		return nil, fmt.Errorf("LLM scenario compilation failed: %w", err)
	}

	if err := validateAgainstSchema(compiledSchema, rawOut); err != nil {
		return nil, fmt.Errorf("compiled scenario failed schema validation: %w", err)
	}

	var out CompiledScenario
	if err := json.Unmarshal(rawOut, &out); err != nil {
		return nil, fmt.Errorf("decode compiled scenario: %w", err)
	}
	if len(out.ChaosRules) == 0 && len(out.WebhookRules) == 0 {
		return nil, errors.New("compiled scenario produced neither chaos_rules nor webhook_rules")
	}

	// Validate against config.Config rules as well.
	testCfg := config.Default()
	testCfg.Chaos.Rules = out.ChaosRules
	if err := testCfg.Validate(); err != nil {
		return nil, fmt.Errorf("compiled chaos rule validation failed: %w", err)
	}

	// Emit non-fatal warnings if any chaos rule references an unseen route.
	for _, r := range out.ChaosRules {
		if !routeKnown(r.Match, knownRoutes) {
			out.Warnings = append(out.Warnings, fmt.Sprintf(
				"chaos rule %q matches %q which was not found in recorded schemas or route_templates; verify `match` or record that endpoint first",
				r.Name, r.Match,
			))
		}
	}

	yamlDoc := struct {
		Chaos    *config.ChaosConfig    `yaml:"chaos,omitempty"`
		Webhooks *config.WebhooksConfig `yaml:"webhooks,omitempty"`
	}{}
	if len(out.ChaosRules) > 0 {
		yamlDoc.Chaos = &config.ChaosConfig{
			HotReload: req.Config.Chaos.HotReload,
			Rules:     out.ChaosRules,
		}
	}
	if len(out.WebhookRules) > 0 {
		yamlDoc.Webhooks = &config.WebhooksConfig{
			TargetBaseURL: req.Config.Webhooks.TargetBaseURL,
			Rules:         out.WebhookRules,
		}
	}

	yamlBytes, err := yaml.Marshal(yamlDoc)
	if err != nil {
		return nil, fmt.Errorf("marshal compiled scenario YAML: %w", err)
	}
	out.YAMLBytes = yamlBytes
	return &out, nil
}

// ApplyScenarioToConfigFile safely merges compiled rules into cfgPath (preserving ${ENV} placeholders)
// and validates the full configuration before atomic write.
func ApplyScenarioToConfigFile(cfgPath string, compiled *CompiledScenario) error {
	if compiled == nil {
		return errors.New("cannot apply nil compiled scenario")
	}

	cfg := config.Default()
	raw, err := os.ReadFile(cfgPath)
	if err == nil {
		// Unmarshal raw YAML without os.ExpandEnv so ${ENV} secret placeholders stay intact on disk.
		if unmErr := yaml.Unmarshal(raw, &cfg); unmErr != nil {
			return fmt.Errorf("parse existing config %q: %w", cfgPath, unmErr)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read config %q: %w", cfgPath, err)
	}

	for _, nr := range compiled.ChaosRules {
		replaced := false
		for i, existing := range cfg.Chaos.Rules {
			if existing.Name == nr.Name {
				cfg.Chaos.Rules[i] = nr
				replaced = true
				break
			}
		}
		if !replaced {
			cfg.Chaos.Rules = append(cfg.Chaos.Rules, nr)
		}
	}

	for _, nw := range compiled.WebhookRules {
		replaced := false
		for i, existing := range cfg.Webhooks.Rules {
			if existing.Event == nw.Event && existing.Provider == nw.Provider && existing.Path == nw.Path {
				cfg.Webhooks.Rules[i] = nw
				replaced = true
				break
			}
		}
		if !replaced {
			cfg.Webhooks.Rules = append(cfg.Webhooks.Rules, nw)
		}
	}

	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("merged config invalid: %w", err)
	}

	outBytes, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal merged config: %w", err)
	}

	dir := filepath.Dir(cfgPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".mockforge-cfg-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(outBytes); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, cfgPath); err != nil {
		return fmt.Errorf("replace config %q: %w", cfgPath, err)
	}
	cleanup = false
	return nil
}

func assembleScenarioGrounding(cfg config.Config, schemasDir string) (string, map[string]struct{}) {
	knownRoutes := make(map[string]struct{})
	for _, rt := range cfg.Matching.RouteTemplates {
		knownRoutes[normalizeRouteForCheck(rt)] = struct{}{}
	}

	var schemaSummaries []string
	if schemasDir != "" {
		if entries, err := os.ReadDir(schemasDir); err == nil {
			for _, ent := range entries {
				if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
					continue
				}
				raw, err := os.ReadFile(filepath.Join(schemasDir, ent.Name()))
				if err != nil {
					continue
				}
				var exp struct {
					Host      string `json:"host"`
					Endpoints []struct {
						Method        string `json:"method"`
						RouteTemplate string `json:"route_template"`
						Kind          string `json:"kind"`
					} `json:"endpoints"`
				}
				if err := json.Unmarshal(raw, &exp); err == nil {
					for _, ep := range exp.Endpoints {
						if ep.RouteTemplate != "" && ep.RouteTemplate != "*" {
							knownRoutes[normalizeRouteForCheck(ep.RouteTemplate)] = struct{}{}
							schemaSummaries = append(schemaSummaries, fmt.Sprintf("%s %s%s (%s)", ep.Method, exp.Host, ep.RouteTemplate, ep.Kind))
						}
					}
				}
			}
		}
	}
	sort.Strings(schemaSummaries)

	var b strings.Builder
	if len(cfg.Matching.RouteTemplates) > 0 {
		fmt.Fprintf(&b, "Route Templates: %s\n", strings.Join(cfg.Matching.RouteTemplates, ", "))
	}
	if len(schemaSummaries) > 0 {
		fmt.Fprintf(&b, "Recorded Host Schemas: %s\n", strings.Join(schemaSummaries, "; "))
	}
	if cfg.Webhooks.TargetBaseURL != "" {
		fmt.Fprintf(&b, "Webhook TargetBaseURL: %s\n", cfg.Webhooks.TargetBaseURL)
	}
	if len(cfg.Webhooks.Secrets) > 0 {
		providers := make([]string, 0, len(cfg.Webhooks.Secrets))
		for p := range cfg.Webhooks.Secrets {
			providers = append(providers, p)
		}
		sort.Strings(providers)
		fmt.Fprintf(&b, "Configured Webhook Providers: %s\n", strings.Join(providers, ", "))
	}
	return b.String(), knownRoutes
}

func routeKnown(matchPattern string, knownRoutes map[string]struct{}) bool {
	if len(knownRoutes) == 0 {
		return false
	}
	pat := normalizeRouteForCheck(matchPattern)
	if _, ok := knownRoutes[pat]; ok {
		return true
	}
	for rt := range knownRoutes {
		if strings.HasSuffix(pat, "*") && strings.HasPrefix(rt, strings.TrimSuffix(pat, "*")) {
			return true
		}
	}
	return false
}

func normalizeRouteForCheck(raw string) string {
	s := strings.TrimSpace(raw)
	if parts := strings.SplitN(s, " ", 2); len(parts) == 2 {
		s = strings.TrimSpace(parts[1])
	}
	if !strings.HasPrefix(s, "/") {
		if idx := strings.IndexByte(s, '/'); idx >= 0 {
			s = s[idx:]
		}
	}
	return bytes.NewBufferString(s).String()
}
