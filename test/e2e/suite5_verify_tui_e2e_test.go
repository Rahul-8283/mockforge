package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/app"
	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/chaos"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/store"
	"github.com/Rahul-8283/mockforge/tui"
	"github.com/Rahul-8283/mockforge/verify"
	tea "github.com/charmbracelet/bubbletea"
)

func TestE2E_VER01_StructuralDriftAndMutatingGuardCLI(t *testing.T) {
	workDir := t.TempDir()
	storeDir := filepath.Join(workDir, ".mockforge")
	st, err := store.Open(store.Options{Dir: storeDir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	// Seed GET (safe) and POST (mutating) v1 cassettes with redacted auth placeholder.
	for _, c := range []*store.Cassette{
		{
			Version: 1, Fingerprint: "fp_ver01_get", Host: "api.ver01.test", RouteTemplate: "/v1/payments/:id",
			Source: "recorded", Scrubbed: true, RecordedAt: time.Now().UTC().Format(time.RFC3339),
			Request:  store.RecordedRequest{Method: "GET", Path: "/v1/payments/pay_1", Headers: map[string]string{"Authorization": redact.PlaceholderBearer}},
			Response: store.RecordedResponse{Status: 200, Body: `{"id":"pay_1","amount":5000,"status":"captured","updated_at":"2026-01-01T00:00:00Z"}`},
		},
		{
			Version: 1, Fingerprint: "fp_ver01_post", Host: "api.ver01.test", RouteTemplate: "/v1/charges",
			Source: "recorded", Scrubbed: true, RecordedAt: time.Now().UTC().Format(time.RFC3339),
			Request:  store.RecordedRequest{Method: "POST", Path: "/v1/charges", Headers: map[string]string{"Authorization": redact.PlaceholderBearer}, Body: `{"amount":1000}`},
			Response: store.RecordedResponse{Status: 201, Body: `{"id":"ch_1","paid":true}`},
		},
	} {
		if _, err := st.Save(context.Background(), c); err != nil {
			t.Fatalf("st.Save(%s): %v", c.Fingerprint, err)
		}
	}
	_ = st.Close()

	var (
		gotAuth  atomic.Value
		postHits atomic.Int32
	)
	liveSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth.Store(r.Header.Get("Authorization"))
		if r.Method == http.MethodPost {
			postHits.Add(1)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"ch_2","paid":true}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// Changed id/updated_at (ignored), added receipt_url, removed status, amount integer -> string.
		_, _ = w.Write([]byte(`{"id":"pay_999","amount":"5000","receipt_url":"https://example.com/r.pdf","updated_at":"2026-12-13T00:00:00Z"}`))
	}))
	defer liveSrv.Close()

	cfgPath := filepath.Join(workDir, "mockforge.yaml")
	cfgYAML := fmt.Sprintf("version: 1\nmode: replay\nproxy:\n  listen: 127.0.0.1:0\nstorage:\n  dir: %s\n  format: yaml\n", storeDir)
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	bin := buildMockForgeBinary(t)
	cmd := exec.Command(bin, "verify", "--config", cfgPath, "--host", "api.ver01.test", "--strict", "--json")
	cmd.Env = append(os.Environ(),
		"MOCKFORGE_VERIFY_BASE_URL="+liveSrv.URL,
		"MOCKFORGE_VERIFY_BEARER=ver01_ephemeral_token",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	exitErr, isExit := err.(*exec.ExitError)
	if !isExit || exitErr.ExitCode() != 1 {
		t.Fatalf("expected verify --strict exit 1, got err=%v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}

	var rep verify.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal verify JSON: %v\n%s", err, stdout.String())
	}
	if rep.TotalRoutes != 2 || rep.SkippedCount != 1 || rep.DriftCount != 1 || rep.BreakingCount != 1 || rep.Passed {
		t.Fatalf("unexpected verify report: %+v", rep)
	}
	if postHits.Load() != 0 {
		t.Fatalf("mutating POST route executed without --allow-mutating: %d", postHits.Load())
	}
	if auth, _ := gotAuth.Load().(string); auth != "Bearer ver01_ephemeral_token" {
		t.Fatalf("expected in-memory rehydrated bearer token, got %q", auth)
	}

	// Ensure cassette files on disk remain scrubbed.
	files, _ := filepath.Glob(filepath.Join(storeDir, "cassettes", "*", "*.yaml"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		if strings.Contains(string(b), "ver01_ephemeral_token") {
			t.Fatalf("cassette %s leaked ephemeral verify token!", f)
		}
	}

	// Ensure verify_runs audit row persisted in SQLite.
	stCheck, err := store.Open(store.Options{Dir: storeDir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer stCheck.Close()
	runs, err := stCheck.ListVerifyRuns(context.Background(), 5)
	if err != nil || len(runs) != 1 || runs[0].DriftCount != 1 || runs[0].Passed {
		t.Fatalf("expected 1 verify_runs row, got %+v (err=%v)", runs, err)
	}
}

func TestE2E_TUI01_BurstTelemetryToggleAndOneKeyReRecord(t *testing.T) {
	// 1. Burst 2,000 events into cap-512 ring EventBus with paused consumer -> non-blocking & bounded.
	bus := tui.NewEventBus(tui.DefaultEventBusCapacity)
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				bus.Emit(proxy.TrafficEvent{
					Host: "api.burst.test", Method: "GET", Path: "/v1/items",
					Status: 200, LatencyMS: 1, Disposition: proxy.DispositionReplayed,
				})
			}
		}()
	}
	wg.Wait()
	if bus.EmittedCount() != 2000 || bus.Len() != tui.DefaultEventBusCapacity || bus.DroppedCount() != 2000-tui.DefaultEventBusCapacity {
		t.Fatalf("unexpected EventBus burst stats: emitted=%d len=%d dropped=%d", bus.EmittedCount(), bus.Len(), bus.DroppedCount())
	}
	_ = bus.DrainBatch(0)

	// 2. Live chaos toggle via TUI model (`2` + `Space`).
	chaosEng := chaos.NewEngine([]config.ChaosRule{
		{Name: "tui01-503", Enabled: false, Match: "GET /v1/state", FailStatus: http.StatusServiceUnavailable},
	})
	reRecord := proxy.NewReRecordController()
	m := tui.NewModel(tui.Options{
		Mode: "replay", ListenAddr: "127.0.0.1:0", EventBus: bus, Chaos: chaosEng, ReRecord: reRecord,
	})
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	m = next.(tui.Model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = next.(tui.Model)
	if !chaosEng.Rules()[0].Enabled {
		t.Fatal("expected Space on Chaos tab to enable rule live")
	}

	// 3. Re-record key ('r') arms fingerprint on selected event cleanly.
	bus.Emit(proxy.TrafficEvent{
		Host: "api.tui01.test", Method: "GET", Path: "/v1/data",
		Status: 200, LatencyMS: 1, Disposition: proxy.DispositionReplayed, Fingerprint: "fp_tui01_abc",
	})
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")})
	m = next.(tui.Model)
	if cmd := m.Init(); cmd != nil {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				if sub != nil {
					next, _ = m.Update(sub())
					m = next.(tui.Model)
				}
			}
		} else if msg != nil {
			next, _ = m.Update(msg)
			m = next.(tui.Model)
		}
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	_ = next.(tui.Model)
	if !reRecord.Consume("fp_tui01_abc") {
		t.Fatal("expected pressing 'r' to arm one-shot re-record for fp_tui01_abc")
	}
}

func TestE2E_TUI02_LogMultiplexingAndNoTUIFallback(t *testing.T) {
	// 1. Verify LogBuffer captures child stdout/stderr lines cleanly without corrupting framing.
	lb := tui.NewLogBuffer(16)
	_, _ = lb.Write([]byte("line-1\nline-2\n"))
	lines := lb.Lines()
	if len(lines) != 2 || lines[0] != "line-1" || lines[1] != "line-2" {
		t.Fatalf("unexpected LogBuffer lines: %v", lines)
	}

	// 2. Verify `mockforge wrap --no-tui` falls back cleanly in piped CI and propagates child exit code.
	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: caDir}); err != nil {
		t.Fatalf("EnsureRootCA: %v", err)
	}

	cfg := config.Default()
	cfg.Proxy.Listen = "127.0.0.1:0"
	cfg.Storage.Dir = t.TempDir()

	var stdout, stderr bytes.Buffer
	code, err := app.RunWrap(context.Background(), app.WrapOptions{
		Config:    cfg,
		ConfigDir: caDir,
		ChildArgs: []string{"sh", "-c", "echo wrapped-child-ok; exit 7"},
		NoTUI:     true,
		Stdout:    &stdout,
		Stderr:    &stderr,
		LogWriter: io.Discard,
	})
	if code != 7 {
		t.Fatalf("expected child exit code 7 propagated cleanly, got code=%d err=%v", code, err)
	}
	if !strings.Contains(stdout.String(), "wrapped-child-ok") {
		t.Fatalf("expected child stdout in --no-tui fallback, got %q", stdout.String())
	}
}
