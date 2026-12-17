package e2e

import (
	"bufio"
	"bytes"
	"compress/gzip"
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

	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/store"
)

func TestE2E_REC01_RecordOnceReplayOfflineForever(t *testing.T) {
	var upstreamHits atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			_, _ = w.Write([]byte(`{"method":"GET","ok":true}`))
		case http.MethodPost:
			_, _ = w.Write([]byte(`{"method":"POST","amount":50000,"status":"created"}`))
		case http.MethodDelete:
			_, _ = w.Write([]byte(`{"method":"DELETE","deleted":true}`))
		}
	}))
	upURL, _ := url.Parse(upstream.URL)

	_, minter, clientPool := newE2ECA(t)
	storeDir := t.TempDir()
	st, err := store.Open(store.Options{Dir: storeDir, Format: store.FormatYAML})
	if err != nil {
		upstream.Close()
		t.Fatalf("store.Open: %v", err)
	}

	canon := matcher.NewFromConfig(config.Default().Matching)
	recURL, stopRec := startRecordReplayE2EProxy(t, minter, upURL.Hostname(), upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeRecord,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
	})
	recCli := newPipelineTestClient(recURL, clientPool, false)

	// Record GET, POST, DELETE.
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/v1/orders/ord_1", ""},
		{http.MethodPost, "/v1/orders", `{"currency":"INR","amount":50000,"timestamp":111,"nonce":"n1"}`},
		{http.MethodDelete, "/v1/orders/ord_1", ""},
	} {
		var bodyR io.Reader
		if tc.body != "" {
			bodyR = strings.NewReader(tc.body)
		}
		req, _ := http.NewRequest(tc.method, upstream.URL+tc.path, bodyR)
		req.Header.Set("Authorization", "Bearer tok_initial")
		req.Header.Set("X-Request-Id", "req-001")
		req.Header.Set("Content-Type", "application/json")
		resp, err := recCli.Do(req)
		if err != nil {
			recCli.CloseIdleConnections()
			stopRec()
			upstream.Close()
			t.Fatalf("record %s failed: %v", tc.method, err)
		}
		_ = resp.Body.Close()
	}
	recCli.CloseIdleConnections()
	stopRec()

	// Shut down upstream completely.
	upstream.Close()
	hitsBeforeReplay := upstreamHits.Load()

	// Replay with rotated Authorization, fresh X-Request-Id, varying timestamp/nonce, reordered JSON keys.
	repURL, stopRep := startRecordReplayE2EProxy(t, minter, upURL.Hostname(), nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
	})
	defer stopRep()
	defer st.Close()

	repCli := newPipelineTestClient(repURL, clientPool, false)
	defer repCli.CloseIdleConnections()

	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   string
	}{
		{http.MethodGet, "/v1/orders/ord_1", "", `"method":"GET"`},
		{http.MethodPost, "/v1/orders", `{"nonce":"n2","amount":50000,"timestamp":999,"currency":"INR"}`, `"amount":50000`},
		{http.MethodDelete, "/v1/orders/ord_1", "", `"deleted":true`},
	} {
		var bodyR io.Reader
		if tc.body != "" {
			bodyR = strings.NewReader(tc.body)
		}
		req, _ := http.NewRequest(tc.method, upstream.URL+tc.path, bodyR)
		req.Header.Set("Authorization", "Bearer tok_rotated_999")
		req.Header.Set("X-Request-Id", "req-999")
		req.Header.Set("Content-Type", "application/json")
		resp, err := repCli.Do(req)
		if err != nil {
			t.Fatalf("replay %s failed: %v", tc.method, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), tc.want) {
			t.Fatalf("replay %s unexpected (%d): %s", tc.method, resp.StatusCode, string(b))
		}
	}
	if upstreamHits.Load() != hitsBeforeReplay {
		t.Fatalf("expected 0 upstream hits during offline replay, got delta=%d", upstreamHits.Load()-hitsBeforeReplay)
	}
}

func TestE2E_REC02_CompressedUpstreamGzip(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var gz bytes.Buffer
		gw := gzip.NewWriter(&gz)
		_, _ = gw.Write([]byte(`{"gzip":true,"message":"clean utf8"}`))
		_ = gw.Close()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(gz.Bytes())
	}))
	upURL, _ := url.Parse(upstream.URL)

	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		upstream.Close()
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	canon := matcher.NewFromConfig(config.Default().Matching)
	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, upURL.Hostname(), upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeAuto,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	resp1, err := cli.Get(upstream.URL + "/v1/gz")
	if err != nil {
		upstream.Close()
		t.Fatalf("GET gzip failed: %v", err)
	}
	b1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if !strings.Contains(string(b1), `"clean utf8"`) {
		upstream.Close()
		t.Fatalf("unexpected decoded gzip response: %s", string(b1))
	}
	upstream.Close()

	// Wait briefly for server handler goroutine to flush cassette YAML to disk.
	var cassettes []string
	saveDeadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(saveDeadline) {
		cassettes, _ = filepath.Glob(filepath.Join(st.CassettesDir(), "*", "*.yaml"))
		if len(cassettes) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(cassettes) != 1 {
		t.Fatalf("expected 1 YAML cassette, got %v", cassettes)
	}
	raw, _ := os.ReadFile(cassettes[0])
	if !strings.Contains(string(raw), "clean utf8") {
		t.Fatalf("expected decompressed UTF-8 JSON in cassette YAML:\n%s", string(raw))
	}

	// Offline replay succeeds cleanly.
	resp2, err := cli.Get(upstream.URL + "/v1/gz")
	if err != nil {
		t.Fatalf("offline replay gzip failed: %v", err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if !strings.Contains(string(b2), `"clean utf8"`) {
		t.Fatalf("unexpected offline gzip replay: %s", string(b2))
	}
}

func TestE2E_REC03_UnbufferedSSETimedAndFastReplay(t *testing.T) {
	const chunks = 6
	var fifthEmitted atomic.Bool

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for i := 1; i <= chunks; i++ {
			if i == 5 {
				fifthEmitted.Store(true)
			}
			_, _ = fmt.Fprintf(w, "data: {\"seq\":%d}\n\n", i)
			if flusher != nil {
				flusher.Flush()
			}
			if i < chunks {
				time.Sleep(35 * time.Millisecond)
			}
		}
	}))
	upURL, _ := url.Parse(upstream.URL)

	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		upstream.Close()
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	canon := matcher.NewFromConfig(config.Default().Matching)
	recURL, stopRec := startRecordReplayE2EProxy(t, minter, upURL.Hostname(), upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeRecord,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
	})
	recCli := newPipelineTestClient(recURL, clientPool, false)

	resp, err := recCli.Get(upstream.URL + "/v1/sse")
	if err != nil {
		upstream.Close()
		stopRec()
		t.Fatalf("GET SSE failed: %v", err)
	}
	br := bufio.NewReader(resp.Body)
	line1, err := br.ReadString('\n')
	if err != nil || !strings.Contains(line1, `"seq":1`) {
		_ = resp.Body.Close()
		upstream.Close()
		stopRec()
		t.Fatalf("expected chunk 1 immediately, got %q (err=%v)", line1, err)
	}
	if fifthEmitted.Load() {
		_ = resp.Body.Close()
		upstream.Close()
		stopRec()
		t.Fatal("chunk 1 arrived after chunk 5 was already emitted (buffering detected)")
	}
	_, _ = io.Copy(io.Discard, br)
	_ = resp.Body.Close()
	recCli.CloseIdleConnections()
	stopRec()
	upstream.Close()

	// Offline timed replay reproduces cadence (~175ms across 5 intervals).
	timedURL, stopTimed := startRecordReplayE2EProxy(t, minter, upURL.Hostname(), nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		FastStream:    false,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
	})
	timedCli := newPipelineTestClient(timedURL, clientPool, false)
	t0 := time.Now()
	rTimed, err := timedCli.Get(upstream.URL + "/v1/sse")
	if err != nil {
		stopTimed()
		t.Fatalf("timed replay GET failed: %v", err)
	}
	timedBody, _ := io.ReadAll(rTimed.Body)
	_ = rTimed.Body.Close()
	timedDur := time.Since(t0)
	timedCli.CloseIdleConnections()
	stopTimed()
	if timedDur < 100*time.Millisecond || !strings.Contains(string(timedBody), `"seq":6`) {
		t.Fatalf("expected timed SSE cadence (>=100ms, 6 chunks), got %v: %s", timedDur, string(timedBody))
	}

	// FastStream skips delta_ms sleeps instantaneously while preserving chunks.
	fastURL, stopFast := startRecordReplayE2EProxy(t, minter, upURL.Hostname(), nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		FastStream:    true,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
	})
	fastCli := newPipelineTestClient(fastURL, clientPool, false)
	t1 := time.Now()
	rFast, err := fastCli.Get(upstream.URL + "/v1/sse")
	if err != nil {
		stopFast()
		t.Fatalf("fast replay GET failed: %v", err)
	}
	fastBody, _ := io.ReadAll(rFast.Body)
	_ = rFast.Body.Close()
	fastDur := time.Since(t1)
	fastCli.CloseIdleConnections()
	stopFast()
	if fastDur > 80*time.Millisecond || !strings.Contains(string(fastBody), `"seq":6`) {
		t.Fatalf("expected instant fast-stream replay (<80ms, 6 chunks), got %v", fastDur)
	}
}

func TestE2E_REC04_AbortedMidStreamRecordingGuard(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("data: partial\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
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
		Canonicalizer: matcher.NewFromConfig(config.Default().Matching),
		Scrubber:      redact.New(),
		Store:         st,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	resp, err := cli.Get(upstream.URL + "/v1/abort-sse")
	if err == nil {
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
	}

	time.Sleep(30 * time.Millisecond)
	cassettes, _ := filepath.Glob(filepath.Join(st.CassettesDir(), "*", "*.yaml"))
	if len(cassettes) != 0 {
		t.Fatalf("expected 0 partial cassettes after mid-stream abort, got %v", cassettes)
	}
	indexed, _ := st.ListCassettes(context.Background())
	if len(indexed) != 0 {
		t.Fatalf("expected 0 SQLite rows after mid-stream abort, got %d", len(indexed))
	}
}

func TestE2E_REC05_FreshCloneSQLiteIndexRebuild(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"rebuilt":true}`))
	}))
	upURL, _ := url.Parse(upstream.URL)

	_, minter, clientPool := newE2ECA(t)
	storeDir := t.TempDir()
	st, err := store.Open(store.Options{Dir: storeDir, Format: store.FormatYAML})
	if err != nil {
		upstream.Close()
		t.Fatalf("store.Open: %v", err)
	}

	canon := matcher.NewFromConfig(config.Default().Matching)
	recURL, stopRec := startRecordReplayE2EProxy(t, minter, upURL.Hostname(), upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeRecord,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
	})
	cli := newPipelineTestClient(recURL, clientPool, false)
	r1, err := cli.Get(upstream.URL + "/v1/rebuild-check")
	if err != nil {
		upstream.Close()
		t.Fatalf("record failed: %v", err)
	}
	_ = r1.Body.Close()
	cli.CloseIdleConnections()
	stopRec()
	upstream.Close()
	_ = st.Close()

	// Delete index.db* while keeping .mockforge/cassettes/.
	dbMatches, _ := filepath.Glob(filepath.Join(storeDir, "index.db*"))
	for _, p := range dbMatches {
		_ = os.Remove(p)
	}

	st2, err := store.Open(store.Options{Dir: storeDir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open rebuild: %v", err)
	}
	defer st2.Close()

	repURL, stopRep := startRecordReplayE2EProxy(t, minter, upURL.Hostname(), nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st2,
	})
	defer stopRep()

	repCli := newPipelineTestClient(repURL, clientPool, false)
	defer repCli.CloseIdleConnections()

	r2, err := repCli.Get(upstream.URL + "/v1/rebuild-check")
	if err != nil {
		t.Fatalf("replay after rebuild failed: %v", err)
	}
	b2, _ := io.ReadAll(r2.Body)
	_ = r2.Body.Close()
	if r2.StatusCode != http.StatusOK || !strings.Contains(string(b2), `"rebuilt":true`) {
		t.Fatalf("expected offline replay after SQLite rebuild, got %d: %s", r2.StatusCode, string(b2))
	}
}

func TestE2E_REC06_ReplayMissDiagnosticAccuracy(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	canon := matcher.NewFromConfig(config.Default().Matching)
	reqSample, _ := http.NewRequest(http.MethodPost, "https://api.diag.local/v1/orders", strings.NewReader(`{"amount":5000,"currency":"INR"}`))
	reqSample.Header.Set("Content-Type", "application/json")
	cr := canon.Canonicalize(reqSample, []byte(`{"amount":5000,"currency":"INR"}`))
	if _, err := st.Save(context.Background(), &store.Cassette{
		Version:       1,
		Fingerprint:   cr.Fingerprint,
		Host:          "api.diag.local",
		RouteTemplate: "POST /v1/orders",
		Source:        "recorded",
		Scrubbed:      true,
		RecordedAt:    time.Now().UTC().Format(time.RFC3339),
		Request:       store.RecordedRequest{Method: "POST", Path: "/v1/orders", Body: `{"amount":5000,"currency":"INR"}`},
		Response:      store.RecordedResponse{Status: 200, Body: `{"ok":true}`},
	}); err != nil {
		t.Fatalf("st.Save: %v", err)
	}

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, "api.diag.local", nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Strict:        true,
		Canonicalizer: canon,
		Scrubber:      redact.New(),
		Store:         st,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	// Differing JSON payload -> clear 502 diagnostic mentioning route / diff.
	resp, err := cli.Post("https://api.diag.local/v1/orders", "application/json", strings.NewReader(`{"amount":9999,"currency":"USD"}`))
	if err != nil {
		t.Fatalf("POST miss failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 diagnostic on replay miss, got %d", resp.StatusCode)
	}
	var diag map[string]any
	if err := json.Unmarshal(body, &diag); err == nil {
		if _, ok := diag["error"]; !ok {
			t.Fatalf("expected diagnostic error payload, got %s", string(body))
		}
	} else if !strings.Contains(string(body), "/v1/orders") {
		t.Fatalf("expected route template in 502 diagnostic body, got %s", string(body))
	}
}
