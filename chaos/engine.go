package chaos

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Rahul-8283/mockforge/config"
)

// RuleSnapshot is an immutable chaos rule set swapped atomically via atomic.Pointer.
type RuleSnapshot struct {
	Rules []config.ChaosRule
}

// Decision describes the fault injection actions to apply to a matched request.
type Decision struct {
	Matched         bool
	Aborted         bool // True if client canceled context while sleeping in latency_ms.
	Rule            config.ChaosRule
	InjectStatus    int
	InjectHeaders   map[string]string
	InjectBody      []byte
	MalformedJSON   bool
	SSEDropAtChunk  int
	TCPResetMidBody bool
}

// Engine evaluates chaos rules lock-free and tracks atomic retry counters.
type Engine struct {
	snapshot atomic.Pointer[RuleSnapshot]
	counters sync.Map // string -> *atomic.Int64
}

// NewEngine initializes a chaos Engine with the given rule slice.
func NewEngine(rules []config.ChaosRule) *Engine {
	e := &Engine{}
	e.SwapRules(rules)
	return e
}

// SwapRules atomically replaces the active chaos rule snapshot.
func (e *Engine) SwapRules(rules []config.ChaosRule) {
	cloned := make([]config.ChaosRule, len(rules))
	copy(cloned, rules)
	e.snapshot.Store(&RuleSnapshot{Rules: cloned})
}

// Rules returns a copy of the currently active chaos rules.
func (e *Engine) Rules() []config.ChaosRule {
	snap := e.snapshot.Load()
	if snap == nil {
		return nil
	}
	out := make([]config.ChaosRule, len(snap.Rules))
	copy(out, snap.Rules)
	return out
}

// ActiveCount returns the number of currently enabled chaos rules.
func (e *Engine) ActiveCount() int {
	if e == nil {
		return 0
	}
	snap := e.snapshot.Load()
	if snap == nil {
		return 0
	}
	n := 0
	for _, r := range snap.Rules {
		if r.Enabled {
			n++
		}
	}
	return n
}

// ToggleRule flips the Enabled flag on the rule at index and swaps the atomic snapshot.
func (e *Engine) ToggleRule(index int) (config.ChaosRule, bool) {
	if e == nil {
		return config.ChaosRule{}, false
	}
	rules := e.Rules()
	if index < 0 || index >= len(rules) {
		return config.ChaosRule{}, false
	}
	rules[index].Enabled = !rules[index].Enabled
	toggled := rules[index]
	e.SwapRules(rules)
	return toggled, true
}

// ReloadFromFile loads and validates configPath, atomically swapping rules on success.
// On parse or validation error, it calls warnFn and preserves the previous valid rule snapshot.
func (e *Engine) ReloadFromFile(configPath string, warnFn func(string)) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		if warnFn != nil {
			warnFn(fmt.Sprintf("chaos hot-reload ignored invalid config %q (keeping previous rules): %v", configPath, err))
		}
		return err
	}
	e.SwapRules(cfg.Chaos.Rules)
	return nil
}

// WatchFile polls configPath for modifications until ctx is canceled and hot-reloads chaos rules safely.
func (e *Engine) WatchFile(ctx context.Context, configPath string, interval time.Duration, warnFn func(string)) {
	if interval <= 0 {
		interval = 200 * time.Millisecond
	}
	var lastMod time.Time
	var lastSize int64
	if info, err := os.Stat(configPath); err == nil {
		lastMod = info.ModTime()
		lastSize = info.Size()
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			info, err := os.Stat(configPath)
			if err != nil {
				continue
			}
			if !info.ModTime().Equal(lastMod) || info.Size() != lastSize {
				lastMod = info.ModTime()
				lastSize = info.Size()
				_ = e.ReloadFromFile(configPath, warnFn)
			}
		}
	}
}

// ResetCounters clears all stateful retry counters.
func (e *Engine) ResetCounters() {
	e.counters.Range(func(key, _ any) bool {
		e.counters.Delete(key)
		return true
	})
}

// ResetRuleCounter clears retry counters associated with ruleName.
func (e *Engine) ResetRuleCounter(ruleName string) {
	prefix := ruleName + ":"
	e.counters.Range(func(key, _ any) bool {
		if k, ok := key.(string); ok && strings.HasPrefix(k, prefix) {
			e.counters.Delete(key)
		}
		return true
	})
}

// EvaluatePreResponse checks for a matching enabled rule, applies latency/jitter, and evaluates retry counters.
func (e *Engine) EvaluatePreResponse(ctx context.Context, method, host, path, routeTemplate string) Decision {
	if e == nil {
		return Decision{}
	}
	snap := e.snapshot.Load()
	if snap == nil || len(snap.Rules) == 0 {
		return Decision{}
	}

	var matched *config.ChaosRule
	for i := range snap.Rules {
		r := &snap.Rules[i]
		if !r.Enabled {
			continue
		}
		if ruleMatches(r.Match, method, host, path, routeTemplate) {
			matched = r
			break
		}
	}
	if matched == nil {
		return Decision{}
	}

	// 1. Apply context-cancellable fixed + jittered latency.
	delayMS := matched.LatencyMS
	if matched.JitterMS > 0 {
		delayMS += cryptoRandIntn(matched.JitterMS + 1)
	}
	if delayMS > 0 {
		timer := time.NewTimer(time.Duration(delayMS) * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return Decision{Matched: true, Aborted: true, Rule: *matched}
		}
	}

	// 2. Evaluate atomic retry counter (fail_attempts) or unconditional fail_status.
	if matched.FailAttempts > 0 {
		counterKey := buildCounterKey(*matched, method, path, routeTemplate)
		attempt := e.incrementCounter(counterKey)
		if attempt <= int64(matched.FailAttempts) {
			status := matched.FailStatus
			if status == 0 {
				status = http.StatusTooManyRequests
			}
			return Decision{
				Matched:       true,
				Rule:          *matched,
				InjectStatus:  status,
				InjectHeaders: matched.FailHeaders,
				InjectBody:    buildFaultBody(status, matched.Name),
			}
		}
	} else if matched.FailStatus != 0 {
		return Decision{
			Matched:       true,
			Rule:          *matched,
			InjectStatus:  matched.FailStatus,
			InjectHeaders: matched.FailHeaders,
			InjectBody:    buildFaultBody(matched.FailStatus, matched.Name),
		}
	}

	return Decision{
		Matched:         true,
		Rule:            *matched,
		MalformedJSON:   matched.MalformedJSON,
		SSEDropAtChunk:  matched.SSEDropAtChunk,
		TCPResetMidBody: matched.TCPResetMidBody,
	}
}

func (e *Engine) incrementCounter(key string) int64 {
	val, _ := e.counters.LoadOrStore(key, &atomic.Int64{})
	return val.(*atomic.Int64).Add(1)
}

func buildCounterKey(rule config.ChaosRule, method, path, routeTemplate string) string {
	upperMethod := strings.ToUpper(strings.TrimSpace(method))
	switch strings.ToLower(strings.TrimSpace(rule.CounterScope)) {
	case "rule":
		return rule.Name + ":*"
	case "instance":
		return rule.Name + ":" + upperMethod + ":" + path
	default: // "route"
		target := path
		if routeTemplate != "" {
			target = routeTemplate
		}
		return rule.Name + ":" + upperMethod + ":" + target
	}
}

func ruleMatches(pattern, method, host, path, routeTemplate string) bool {
	pat := strings.TrimSpace(pattern)
	if pat == "" {
		return false
	}

	// Optional "METHOD /path" prefix.
	if parts := strings.SplitN(pat, " ", 2); len(parts) == 2 {
		patMethod := strings.TrimSpace(parts[0])
		pat = strings.TrimSpace(parts[1])
		if patMethod != "*" && !strings.EqualFold(method, patMethod) {
			return false
		}
	}

	// Optional "host/path" prefix when pattern does not start with "/".
	if !strings.HasPrefix(pat, "/") {
		if idx := strings.IndexByte(pat, '/'); idx > 0 {
			patHost := pat[:idx]
			patPath := pat[idx:]
			if !strings.EqualFold(host, patHost) {
				return false
			}
			pat = patPath
		}
	}

	return pathMatches(pat, routeTemplate) || pathMatches(pat, path)
}

func pathMatches(pattern, target string) bool {
	if pattern == "" || target == "" {
		return false
	}
	if pattern == "*" || pattern == target {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(target, prefix)
	}
	pSegs := strings.Split(strings.Trim(pattern, "/"), "/")
	tSegs := strings.Split(strings.Trim(target, "/"), "/")
	if len(pSegs) != len(tSegs) {
		return false
	}
	for i := range pSegs {
		if strings.HasPrefix(pSegs[i], ":") || pSegs[i] == "*" {
			continue
		}
		if pSegs[i] != tSegs[i] {
			return false
		}
	}
	return true
}

func buildFaultBody(status int, ruleName string) []byte {
	msg := http.StatusText(status)
	if msg == "" {
		msg = "injected fault"
	}
	payload := map[string]any{
		"error": map[string]any{
			"type":    "chaos_fault",
			"code":    status,
			"rule":    ruleName,
			"message": msg,
		},
	}
	b, _ := json.Marshal(payload)
	return b
}

func cryptoRandIntn(n int) int {
	if n <= 1 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}
