package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/chaos"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/store"
	"github.com/Rahul-8283/mockforge/tui"
	"github.com/Rahul-8283/mockforge/verify"
	tea "github.com/charmbracelet/bubbletea"
)

func TestE2E_LiveSchemaDriftDetectionVerify(t *testing.T) {
	var schemaVersion atomic.Int32
	schemaVersion.Store(1)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if schemaVersion.Load() == 1 {
			_, _ = w.Write([]byte(`{"id":"pay_1","amount":5000,"status":"captured"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"pay_2","amount":"5000","receipt_url":"https://cdn.example/r.pdf"}`))
	}))
	defer upstream.Close()
	upURL, _ := url.Parse(upstream.URL)

	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, upURL.Hostname(), upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeRecord,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
	})

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	req, _ := http.NewRequest(http.MethodGet, upstream.URL+"/v1/payments/pay_1", nil)
	req.Header.Set("Authorization", "Bearer live_verify_secret_123")
	resp, err := cli.Do(req)
	cli.CloseIdleConnections()
	stopProxy()
	if err != nil {
		t.Fatalf("record GET failed: %v", err)
	}
	_ = resp.Body.Close()

	// Swap upstream handler to v2 (breaking + non-breaking drift).
	schemaVersion.Store(2)

	rep, err := verify.Run(context.Background(), verify.Options{
		Store:            st,
		Config:           config.Default().Verify,
		HostFilter:       upURL.Host,
		Strict:           true,
		BaseURLOverrides: map[string]string{upURL.Host: upstream.URL},
		HTTPClient:       upstream.Client(),
		LookupEnv: func(k string) string {
			if k == "MOCKFORGE_VERIFY_BEARER" {
				return "live_verify_secret_123"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("verify.Run failed: %v", err)
	}
	if rep.Passed || rep.BreakingCount != 1 || rep.DriftCount != 1 {
		t.Fatalf("expected strict drift failure, got %+v", rep)
	}

	gotKinds := make(map[string]verify.Finding)
	for _, f := range rep.Routes[0].Findings {
		gotKinds[string(f.Kind)+":"+f.Path] = f
	}
	if _, ok := gotKinds["ADDED_FIELD:$.receipt_url"]; !ok {
		t.Fatalf("missing ADDED_FIELD receipt_url in %+v", rep.Routes[0].Findings)
	}
	if _, ok := gotKinds["REMOVED_FIELD:$.status"]; !ok {
		t.Fatalf("missing REMOVED_FIELD status in %+v", rep.Routes[0].Findings)
	}
	if f, ok := gotKinds["TYPE_CHANGED:$.amount"]; !ok || f.ExpectedType != "integer" || f.ActualType != "string" {
		t.Fatalf("expected TYPE_CHANGED integer->string for $.amount, got %+v", rep.Routes[0].Findings)
	}

	var jsonOut bytes.Buffer
	if err := verify.FormatJSON(&jsonOut, rep); err != nil {
		t.Fatalf("FormatJSON: %v", err)
	}
	if !strings.Contains(jsonOut.String(), `"TYPE_CHANGED"`) {
		t.Fatalf("expected TYPE_CHANGED in JSON output:\n%s", jsonOut.String())
	}

	runs, err := st.ListVerifyRuns(context.Background(), 10)
	if err != nil || len(runs) != 1 || runs[0].DriftCount != 1 || runs[0].Passed {
		t.Fatalf("expected 1 persisted verify_runs failure row, got %+v (err=%v)", runs, err)
	}
}

func TestE2E_SingleKeypressOneShotReRecordAndOfflineSafety(t *testing.T) {
	var upstreamVer atomic.Int32
	upstreamVer.Store(1)
	var upstreamCalls atomic.Int32

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"version":%d}`, upstreamVer.Load())
	}))
	upURL, _ := url.Parse(upstream.URL)

	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		upstream.Close()
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	bus := tui.NewEventBus(tui.DefaultEventBusCapacity)
	reRecord := proxy.NewReRecordController()
	m := tui.NewModel(tui.Options{
		Mode:       "replay",
		ListenAddr: "127.0.0.1:0",
		EventBus:   bus,
		ReRecord:   reRecord,
	})

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, upURL.Hostname(), upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeAuto,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
		ReRecord:      reRecord,
		EventSink:     bus,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	// 1. Record v1 with auth header.
	req1, _ := http.NewRequest(http.MethodGet, upstream.URL+"/v1/release", nil)
	req1.Header.Set("Authorization", "Bearer live_rerecord_secret")
	resp1, err := cli.Do(req1)
	if err != nil {
		upstream.Close()
		t.Fatalf("initial GET v1 failed: %v", err)
	}
	b1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if string(b1) != `{"version":1}` {
		upstream.Close()
		t.Fatalf("expected v1, got %s", string(b1))
	}

	// Wait for both FORWARDED and RECORDED events so cassette + fingerprint exist in TUI.
	deadline := time.Now().Add(time.Second)
	for bus.Len() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	// Unwrap Init batch command so Model receives the real eventsUpdatedMsg from EventBus.
	if cmd := m.Init(); cmd != nil {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				if sub != nil {
					next, _ := m.Update(sub())
					m = next.(tui.Model)
				}
			}
		} else if msg != nil {
			next, _ := m.Update(msg)
			m = next.(tui.Model)
		}
	}

	// 2. Switch upstream to v2 and press 'r' in TUI to arm one-shot re-record.
	upstreamVer.Store(2)
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	m = next.(tui.Model)

	req2, _ := http.NewRequest(http.MethodGet, upstream.URL+"/v1/release", nil)
	req2.Header.Set("Authorization", "Bearer live_rerecord_secret")
	resp2, err := cli.Do(req2)
	if err != nil {
		upstream.Close()
		t.Fatalf("re-record GET v2 failed: %v", err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if string(b2) != `{"version":2}` {
		upstream.Close()
		t.Fatalf("expected re-recorded v2, got %s", string(b2))
	}
	if upstreamCalls.Load() != 2 {
		upstream.Close()
		t.Fatalf("expected 2 upstream calls (v1 + 1-shot v2), got %d", upstreamCalls.Load())
	}

	// Wait for async server handler goroutine to finish st.Save + Emit(RECORDED).
	saveDeadline := time.Now().Add(time.Second)
	for bus.EmittedCount() < 4 && time.Now().Before(saveDeadline) {
		time.Sleep(5 * time.Millisecond)
	}

	// Confirm cassette YAML on disk was scrubbed and updated to v2.
	cassettes, err := filepath.Glob(filepath.Join(st.CassettesDir(), "*", "*.yaml"))
	if err != nil || len(cassettes) != 1 {
		upstream.Close()
		t.Fatalf("expected 1 cassette file, got %v (err=%v)", cassettes, err)
	}
	yamlBytes, _ := os.ReadFile(cassettes[0])
	if strings.Contains(string(yamlBytes), "live_rerecord_secret") {
		upstream.Close()
		t.Fatalf("auth secret leaked into re-recorded cassette!")
	}
	if !strings.Contains(string(yamlBytes), `{"version":2}`) {
		upstream.Close()
		t.Fatalf("cassette YAML not updated to v2:\n%s", string(yamlBytes))
	}

	// 3. Shut down upstream completely -> offline replay of v2 succeeds with 0 upstream calls.
	upstream.Close()

	req3, _ := http.NewRequest(http.MethodGet, upstream.URL+"/v1/release", nil)
	req3.Header.Set("Authorization", "Bearer live_rerecord_secret")
	start := time.Now()
	resp3, err := cli.Do(req3)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("offline replay v2 failed: %v", err)
	}
	b3, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if string(b3) != `{"version":2}` || upstreamCalls.Load() != 2 {
		t.Fatalf("expected offline v2 replay with 2 total calls, got body=%s calls=%d", string(b3), upstreamCalls.Load())
	}
	t.Logf("Post re-record offline replay latency (with -race): %v", elapsed)

	// 4. Press 'r' while offline -> upstream 502, existing valid v2 cassette preserved intact.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	_ = next.(tui.Model)

	req4, _ := http.NewRequest(http.MethodGet, upstream.URL+"/v1/release", nil)
	req4.Header.Set("Authorization", "Bearer live_rerecord_secret")
	resp4, err := cli.Do(req4)
	if err != nil {
		t.Fatalf("offline re-record probe failed: %v", err)
	}
	_ = resp4.Body.Close()
	if resp4.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 on offline re-record, got %d", resp4.StatusCode)
	}

	// Subsequent call must still replay intact v2 cassette!
	req5, _ := http.NewRequest(http.MethodGet, upstream.URL+"/v1/release", nil)
	req5.Header.Set("Authorization", "Bearer live_rerecord_secret")
	resp5, err := cli.Do(req5)
	if err != nil {
		t.Fatalf("replay after offline re-record failure failed: %v", err)
	}
	b5, _ := io.ReadAll(resp5.Body)
	_ = resp5.Body.Close()
	if resp5.StatusCode != http.StatusOK || string(b5) != `{"version":2}` {
		t.Fatalf("expected preserved v2 replay after failed offline re-record, got %d: %s", resp5.StatusCode, string(b5))
	}
}

func TestE2E_LiveChaosToggleWithoutRestartViaTUI(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	// Seed cached 200 OK cassette ignoring transport headers added by Go http.Client.
	canon := matcher.NewCanonicalizer(matcher.Options{
		IgnoreHeaders: []string{"accept-encoding", "user-agent", "content-length"},
	})
	reqSample, _ := http.NewRequest(http.MethodGet, "https://api.toggle.test/v1/health", nil)
	cr := canon.Canonicalize(reqSample, nil)
	if _, err := st.Save(context.Background(), &store.Cassette{
		Version:       1,
		Fingerprint:   cr.Fingerprint,
		Host:          "api.toggle.test",
		RouteTemplate: cr.RouteTemplate,
		Source:        "recorded",
		Scrubbed:      true,
		RecordedAt:    time.Now().UTC().Format(time.RFC3339),
		Request:       store.RecordedRequest{Method: "GET", Path: "/v1/health"},
		Response:      store.RecordedResponse{Status: 200, Headers: map[string]string{"Content-Type": "application/json"}, Body: `{"healthy":true}`},
	}); err != nil {
		t.Fatalf("st.Save: %v", err)
	}

	chaosEng := chaos.NewEngine([]config.ChaosRule{
		{Name: "toggle-503", Enabled: false, Match: "GET /v1/health", FailStatus: http.StatusServiceUnavailable},
	})
	m := tui.NewModel(tui.Options{
		Mode:  "replay",
		Chaos: chaosEng,
	})

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.toggle.test", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
		Chaos:         chaosEng,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	checkStatus := func() int {
		r, err := cli.Get("https://api.toggle.test/v1/health")
		if err != nil {
			t.Fatalf("GET /v1/health failed: %v", err)
		}
		var doc map[string]any
		_ = json.NewDecoder(r.Body).Decode(&doc)
		_ = r.Body.Close()
		return r.StatusCode
	}

	// 1. Initially disabled -> 200 OK.
	if s := checkStatus(); s != http.StatusOK {
		t.Fatalf("expected 200 OK initially, got %d", s)
	}

	// 2. Toggle ON in TUI (tab 2 + space) -> next request immediately 503.
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	m = next.(tui.Model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = next.(tui.Model)
	if s := checkStatus(); s != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 CHAOS after TUI toggle ON, got %d", s)
	}

	// 3. Toggle OFF in TUI -> next request immediately 200 OK.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	_ = next.(tui.Model)
	if s := checkStatus(); s != http.StatusOK {
		t.Fatalf("expected 200 OK after TUI toggle OFF, got %d", s)
	}
}
