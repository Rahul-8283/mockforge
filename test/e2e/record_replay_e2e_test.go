package e2e

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/store"
	_ "modernc.org/sqlite"
)

func newPipelineTestClient(proxyURL *url.URL, rootPool *x509.CertPool, h2 bool) *http.Client {
	tr := &http.Transport{
		Proxy:             http.ProxyURL(proxyURL),
		TLSClientConfig:   &tls.Config{RootCAs: rootPool},
		ForceAttemptHTTP2: h2,
	}
	if !h2 {
		tr.TLSNextProto = make(map[string]func(authority string, c *tls.Conn) http.RoundTripper)
	}
	return &http.Client{Transport: tr, Timeout: 10 * time.Second}
}

func startRecordReplayE2EProxy(
	t *testing.T,
	minter *ca.LeafMinter,
	allowHost string,
	upCert *x509.Certificate,
	dialFn func(ctx context.Context, network, addr string) (net.Conn, error),
	pOpts proxy.PipelineOptions,
) (*url.URL, func()) {
	t.Helper()
	var upPool *x509.CertPool
	if upCert != nil {
		upPool = x509.NewCertPool()
		upPool.AddCert(upCert)
	}
	if pOpts.EventSink == nil {
		pOpts.EventSink = proxy.EventSinkFunc(func(ev proxy.TrafficEvent) {
			if ev.Disposition == proxy.DispositionError || ev.ErrorSummary != "" {
				t.Logf("proxy event: %+v", ev)
			}
		})
	}
	return startE2EProxy(t, proxy.Options{
		Allowlist:           []string{allowHost},
		CertManager:         minter,
		UpstreamTLSConfig:   &tls.Config{RootCAs: upPool},
		UpstreamDialContext: dialFn,
		EventSink:           pOpts.EventSink,
		Interceptor:         proxy.NewRecordReplayInterceptor(pOpts),
	})
}

func TestE2E_FullRecordThenOfflineReplay_HTTP11AndHTTP2(t *testing.T) {
	for _, useH2 := range []bool{false, true} {
		name := "http11"
		if useH2 {
			name = "http2"
		}
		t.Run(name, func(t *testing.T) {
			_, minter, clientPool := newE2ECA(t)
			var upstreamHits atomic.Int32

			upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstreamHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Upstream-Tag", "deterministic-ok")
				_, _ = io.WriteString(w, `{"id":"resp_1","model":"gpt-4o-mini","ok":true}`)
			}))
			upstream.EnableHTTP2 = useH2
			upstream.StartTLS()

			upURL, _ := url.Parse(upstream.URL)
			upHost, _, _ := net.SplitHostPort(upURL.Host)

			st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
			if err != nil {
				upstream.Close()
				t.Fatalf("store.Open failed: %v", err)
			}
			defer st.Close()

			canon := matcher.NewCanonicalizer(matcher.Options{
				RouteTemplates: []string{"/v1/chat/completions"},
			})
			scrubber := redact.New()

			// 1. Record live against upstream (1 call).
			recURL, stopRec := startRecordReplayE2EProxy(t, minter, upHost, upstream.Certificate(), nil, proxy.PipelineOptions{
				Mode:          config.ModeAuto,
				Canonicalizer: canon,
				Scrubber:      scrubber,
				Store:         st,
			})
			recClient := newPipelineTestClient(recURL, clientPool, useH2)

			req1, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o-mini","timestamp":1000,"messages":[{"role":"user","content":"hi"}]}`))
			req1.Header.Set("Content-Type", "application/json")
			req1.Header.Set("Authorization", "Bearer token-one")
			req1.Header.Set("X-Request-Id", "req-1")

			resp1, err := recClient.Do(req1)
			if err != nil {
				recClient.CloseIdleConnections()
				stopRec()
				upstream.Close()
				t.Fatalf("record request failed: %v", err)
			}
			body1, _ := io.ReadAll(resp1.Body)
			_ = resp1.Body.Close()
			recClient.CloseIdleConnections()
			stopRec()
			upstream.Close() // Completely offline from here.

			if resp1.StatusCode != http.StatusOK || upstreamHits.Load() != 1 {
				t.Fatalf("expected 200 and 1 upstream hit, got status=%d hits=%d", resp1.StatusCode, upstreamHits.Load())
			}

			// 2. Switch to replay mode with rotated auth, fresh X-Request-Id, new timestamp, and reordered JSON keys.
			var dialCount atomic.Int32
			repURL, stopRep := startRecordReplayE2EProxy(t, minter, upHost, nil, func(ctx context.Context, network, addr string) (net.Conn, error) {
				dialCount.Add(1)
				return nil, fmt.Errorf("unexpected outbound dial in replay mode to %s", addr)
			}, proxy.PipelineOptions{
				Mode:          config.ModeReplay,
				Canonicalizer: canon,
				Scrubber:      scrubber,
				Store:         st,
			})
			defer stopRep()

			repClient := newPipelineTestClient(repURL, clientPool, useH2)
			defer repClient.CloseIdleConnections()

			req2, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{"messages":[{"content":"hi","role":"user"}],"timestamp":2000,"model":"gpt-4o-mini"}`))
			req2.Header.Set("Content-Type", "application/json")
			req2.Header.Set("Authorization", "Bearer rotated-token-two")
			req2.Header.Set("X-Request-Id", "req-2")

			resp2, err := repClient.Do(req2)
			if err != nil {
				t.Fatalf("offline replay failed: %v", err)
			}
			body2, _ := io.ReadAll(resp2.Body)
			_ = resp2.Body.Close()

			if resp2.StatusCode != http.StatusOK {
				t.Fatalf("expected 200 OK on replay, got %d", resp2.StatusCode)
			}
			if resp2.Header.Get("X-Upstream-Tag") != "deterministic-ok" {
				t.Errorf("expected replayed header X-Upstream-Tag=deterministic-ok, got %q", resp2.Header.Get("X-Upstream-Tag"))
			}
			if string(body2) != string(body1) {
				t.Errorf("replayed body mismatch: got %q, want %q", string(body2), string(body1))
			}
			if dialCount.Load() != 0 {
				t.Errorf("expected 0 outbound dials in replay mode, got %d", dialCount.Load())
			}
		})
	}
}

func TestE2E_PrePersistenceSecretScrubbingAudit(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)

	openAIKey := "sk-" + "1234567890abcdefghij1234"
	stripeKey := "sk_live_" + "1234567890abcdef12"
	jwtToken := "eyJhbGciOiJIUzI1NiJ9" + ".eyJzdWIiOiIxMjM0NTY3ODkwIn0" + ".SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"
	highEntropy := "9fK2mP8qR4vW7xZ1bN6cL3jH5tY0dG"
	cookieSecret := "session_id=topsecretcookievalue123"

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", cookieSecret+"; HttpOnly")
		_, _ = fmt.Fprintf(w, `{"stripe":%q,"opaque_blob":%q,"ok":true}`, stripeKey, highEntropy)
	}))
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	storageDir := t.TempDir()
	st, err := store.Open(store.Options{Dir: storageDir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, upHost, upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeRecord,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
	})

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	reqBody := fmt.Sprintf(`{"api_key":%q,"note":"hello"}`, openAIKey)
	req, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/audit", strings.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+jwtToken)
	req.Header.Set("Cookie", cookieSecret)

	resp, err := cli.Do(req)
	if err != nil {
		cli.CloseIdleConnections()
		stopProxy()
		_ = st.Close()
		t.Fatalf("record audit request failed: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	cli.CloseIdleConnections()
	stopProxy()
	if err := st.Close(); err != nil {
		t.Fatalf("store close failed: %v", err)
	}

	cassettes, err := filepath.Glob(filepath.Join(storageDir, "cassettes", "*", "*.yaml"))
	if err != nil || len(cassettes) != 1 {
		t.Fatalf("expected 1 cassette file, got %v (err=%v)", cassettes, err)
	}
	diskBytes, err := os.ReadFile(cassettes[0])
	if err != nil {
		t.Fatalf("read cassette YAML: %v", err)
	}
	diskText := string(diskBytes)

	for _, raw := range []string{openAIKey, stripeKey, jwtToken, highEntropy, cookieSecret} {
		if strings.Contains(diskText, raw) {
			t.Fatalf("raw secret %q leaked into cassette YAML:\n%s", raw, diskText)
		}
	}
	for _, placeholder := range []string{
		redact.PlaceholderBearer,
		redact.PlaceholderCookie,
		redact.PlaceholderStripeKey,
		redact.PlaceholderHighEntropy,
	} {
		if !strings.Contains(diskText, placeholder) {
			t.Errorf("expected placeholder %s in cassette YAML:\n%s", placeholder, diskText)
		}
	}

	// Inspect index.db rows directly.
	db, err := sql.Open("sqlite", filepath.Join(storageDir, "index.db"))
	if err != nil {
		t.Fatalf("open index.db: %v", err)
	}
	defer db.Close()

	rows, err := db.Query("SELECT fingerprint, host, method, route_template, path, file_path, scrubbed FROM cassettes")
	if err != nil {
		t.Fatalf("query index.db: %v", err)
	}
	defer rows.Close()

	var rowCount int
	for rows.Next() {
		rowCount++
		var fp, host, method, rt, path, fpPath string
		var scrubbed int
		if err := rows.Scan(&fp, &host, &method, &rt, &path, &fpPath, &scrubbed); err != nil {
			t.Fatalf("scan index row: %v", err)
		}
		if scrubbed != 1 {
			t.Errorf("expected scrubbed=1 in index.db, got %d", scrubbed)
		}
		combined := fp + host + method + rt + path + fpPath
		for _, raw := range []string{openAIKey, stripeKey, jwtToken, highEntropy, cookieSecret} {
			if strings.Contains(combined, raw) {
				t.Fatalf("raw secret %q appeared in index.db row", raw)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate index rows: %v", err)
	}
	if rowCount != 1 {
		t.Fatalf("expected 1 row in index.db, got %d", rowCount)
	}
}

func TestE2E_SSETimedCaptureAndOfflineReplay(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for i := 1; i <= 5; i++ {
			if i > 1 {
				time.Sleep(50 * time.Millisecond)
			}
			_, _ = fmt.Fprintf(w, "data: {\"chunk\":%d}\n\n", i)
			flusher.Flush()
		}
	}))
	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		upstream.Close()
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	canon := matcher.NewCanonicalizer(matcher.Options{})
	scrubber := redact.New()

	recURL, stopRec := startRecordReplayE2EProxy(t, minter, upHost, upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeRecord,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})
	recCli := newPipelineTestClient(recURL, clientPool, false)
	resp, err := recCli.Get(upstream.URL + "/v1/sse")
	if err != nil {
		recCli.CloseIdleConnections()
		stopRec()
		upstream.Close()
		t.Fatalf("record SSE failed: %v", err)
	}
	liveBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	recCli.CloseIdleConnections()
	stopRec()
	upstream.Close()

	// Standard timed offline replay: 4 intervals * 50ms ~= 200ms.
	timedURL, stopTimed := startRecordReplayE2EProxy(t, minter, upHost, nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		FastStream:    false,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})
	defer stopTimed()
	timedCli := newPipelineTestClient(timedURL, clientPool, false)
	defer timedCli.CloseIdleConnections()

	t0 := time.Now()
	timedResp, err := timedCli.Get(upstream.URL + "/v1/sse")
	if err != nil {
		t.Fatalf("timed replay failed: %v", err)
	}
	br := bufio.NewReader(timedResp.Body)
	var timedChunks int
	var timedBuf bytes.Buffer
	for {
		line, rErr := br.ReadString('\n')
		timedBuf.WriteString(line)
		if strings.HasPrefix(line, "data:") {
			timedChunks++
		}
		if rErr != nil {
			break
		}
	}
	_ = timedResp.Body.Close()
	timedElapsed := time.Since(t0)

	if timedChunks != 5 || timedElapsed < 140*time.Millisecond {
		t.Fatalf("expected 5 timed chunks over >=140ms, got chunks=%d elapsed=%v", timedChunks, timedElapsed)
	}

	// Fast-stream offline replay: skips delta_ms delays while keeping exact chunk boundaries.
	fastURL, stopFast := startRecordReplayE2EProxy(t, minter, upHost, nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		FastStream:    true,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})
	defer stopFast()
	fastCli := newPipelineTestClient(fastURL, clientPool, false)
	defer fastCli.CloseIdleConnections()

	t1 := time.Now()
	fastResp, err := fastCli.Get(upstream.URL + "/v1/sse")
	if err != nil {
		t.Fatalf("fast-stream replay failed: %v", err)
	}
	fastBody, _ := io.ReadAll(fastResp.Body)
	_ = fastResp.Body.Close()
	fastElapsed := time.Since(t1)

	if fastElapsed >= 100*time.Millisecond {
		t.Errorf("expected --fast-stream replay <100ms, took %v", fastElapsed)
	}
	if !bytes.Equal(fastBody, liveBody) || !bytes.Equal(timedBuf.Bytes(), liveBody) {
		t.Errorf("SSE replay body mismatch vs live recording")
	}
}

func TestE2E_AbortedMidStreamRecordingProtection(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	var upstreamEntered atomic.Bool

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamEntered.Store(true)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for i := 1; i <= 5; i++ {
			_, _ = fmt.Fprintf(w, "data: {\"n\":%d}\n\n", i)
			flusher.Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(40 * time.Millisecond):
			}
		}
	}))
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	storageDir := t.TempDir()
	st, err := store.Open(store.Options{Dir: storageDir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, upHost, upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeRecord,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, false)
	defer cli.CloseIdleConnections()

	reqCtx, cancelReq := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, upstream.URL+"/v1/abort", nil)
	resp, err := cli.Do(req)
	if err != nil {
		cancelReq()
		t.Fatalf("initial SSE request failed: %v", err)
	}

	reader := bufio.NewReader(resp.Body)
	dataCount := 0
	for dataCount < 2 {
		line, rErr := reader.ReadString('\n')
		if strings.HasPrefix(line, "data:") {
			dataCount++
		}
		if rErr != nil {
			break
		}
	}
	cancelReq()
	_ = resp.Body.Close()

	// Allow proxy handler goroutine to unwind and verify nothing was written.
	time.Sleep(80 * time.Millisecond)

	if !upstreamEntered.Load() {
		t.Fatal("expected request to reach upstream")
	}
	cassettes, err := filepath.Glob(filepath.Join(storageDir, "cassettes", "*", "*.yaml"))
	if err != nil {
		t.Fatalf("glob cassettes: %v", err)
	}
	if len(cassettes) != 0 {
		t.Fatalf("expected 0 cassettes after client abort at chunk 2/5, got %v", cassettes)
	}

	db, err := sql.Open("sqlite", filepath.Join(storageDir, "index.db"))
	if err != nil {
		t.Fatalf("open index.db: %v", err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM cassettes").Scan(&count); err != nil {
		t.Fatalf("count index rows: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected 0 rows in index.db after aborted stream, got %d", count)
	}
}

func TestE2E_CompressedUpstreamGzipCycle(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		var gz bytes.Buffer
		gw := gzip.NewWriter(&gz)
		_, _ = gw.Write([]byte(`{"status":"compressed-ok","amount":50000}`))
		_ = gw.Close()
		_, _ = w.Write(gz.Bytes())
	}))
	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	storageDir := t.TempDir()
	st, err := store.Open(store.Options{Dir: storageDir, Format: store.FormatYAML})
	if err != nil {
		upstream.Close()
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	canon := matcher.NewCanonicalizer(matcher.Options{})
	scrubber := redact.New()

	recURL, stopRec := startRecordReplayE2EProxy(t, minter, upHost, upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeAuto,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})
	recCli := newPipelineTestClient(recURL, clientPool, false)
	recResp, err := recCli.Get(upstream.URL + "/v1/gzip")
	if err != nil {
		recCli.CloseIdleConnections()
		stopRec()
		upstream.Close()
		t.Fatalf("gzip record failed: %v", err)
	}
	_, _ = io.ReadAll(recResp.Body)
	_ = recResp.Body.Close()
	recCli.CloseIdleConnections()
	stopRec()
	upstream.Close()

	cassettes, err := filepath.Glob(filepath.Join(storageDir, "cassettes", "*", "*.yaml"))
	if err != nil || len(cassettes) != 1 {
		t.Fatalf("expected 1 cassette file, got %v (err=%v)", cassettes, err)
	}
	yamlBytes, _ := os.ReadFile(cassettes[0])
	if !strings.Contains(string(yamlBytes), `"status":"compressed-ok"`) {
		t.Fatalf("expected readable plaintext JSON in stored YAML cassette:\n%s", string(yamlBytes))
	}

	repURL, stopRep := startRecordReplayE2EProxy(t, minter, upHost, nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})
	defer stopRep()
	repCli := newPipelineTestClient(repURL, clientPool, false)
	defer repCli.CloseIdleConnections()

	repResp, err := repCli.Get(upstream.URL + "/v1/gzip")
	if err != nil {
		t.Fatalf("gzip offline replay failed: %v", err)
	}
	repBody, _ := io.ReadAll(repResp.Body)
	_ = repResp.Body.Close()

	var decoded map[string]any
	if err := json.Unmarshal(repBody, &decoded); err != nil {
		t.Fatalf("failed to decode replayed JSON (%q): %v", string(repBody), err)
	}
	if repResp.StatusCode != http.StatusOK || decoded["status"] != "compressed-ok" || decoded["amount"] != float64(50000) {
		t.Fatalf("unexpected replayed JSON: status=%d body=%q", repResp.StatusCode, string(repBody))
	}
}

func TestE2E_FreshCloneSQLiteRebuildVerification(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"rebuilt":true}`)
	}))
	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	storageDir := t.TempDir()
	st, err := store.Open(store.Options{Dir: storageDir, Format: store.FormatYAML})
	if err != nil {
		upstream.Close()
		t.Fatalf("store.Open failed: %v", err)
	}

	canon := matcher.NewCanonicalizer(matcher.Options{})
	scrubber := redact.New()

	recURL, stopRec := startRecordReplayE2EProxy(t, minter, upHost, upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeRecord,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})
	recCli := newPipelineTestClient(recURL, clientPool, false)
	resp, err := recCli.Get(upstream.URL + "/v1/rebuild")
	if err != nil {
		recCli.CloseIdleConnections()
		stopRec()
		_ = st.Close()
		upstream.Close()
		t.Fatalf("record failed: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	recCli.CloseIdleConnections()
	stopRec()
	_ = st.Close()
	upstream.Close()

	// Delete index.db while keeping cassettes/.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(filepath.Join(storageDir, "index.db"+suffix))
	}

	rebuiltStore, err := store.Open(store.Options{Dir: storageDir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("reopen store for rebuild failed: %v", err)
	}
	defer rebuiltStore.Close()

	repURL, stopRep := startRecordReplayE2EProxy(t, minter, upHost, nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         rebuiltStore,
	})
	defer stopRep()

	repCli := newPipelineTestClient(repURL, clientPool, false)
	defer repCli.CloseIdleConnections()
	repResp, err := repCli.Get(upstream.URL + "/v1/rebuild")
	if err != nil {
		t.Fatalf("replay after rebuild failed: %v", err)
	}
	repBody, _ := io.ReadAll(repResp.Body)
	_ = repResp.Body.Close()
	if repResp.StatusCode != http.StatusOK || string(repBody) != `{"rebuilt":true}` {
		t.Fatalf("unexpected rebuilt replay response: status=%d body=%q", repResp.StatusCode, string(repBody))
	}
}

func TestE2E_ReplayMissDiagnosticVerification(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		upstream.Close()
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	canon := matcher.NewCanonicalizer(matcher.Options{
		RouteTemplates: []string{"/v1/chat/completions"},
	})
	scrubber := redact.New()

	recURL, stopRec := startRecordReplayE2EProxy(t, minter, upHost, upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeRecord,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})
	recCli := newPipelineTestClient(recURL, clientPool, false)
	recReq, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o-mini"}`))
	recReq.Header.Set("Content-Type", "application/json")
	recResp, err := recCli.Do(recReq)
	if err != nil {
		recCli.CloseIdleConnections()
		stopRec()
		upstream.Close()
		t.Fatalf("record failed: %v", err)
	}
	_, _ = io.ReadAll(recResp.Body)
	_ = recResp.Body.Close()
	recCli.CloseIdleConnections()
	stopRec()
	upstream.Close()

	var dialCount atomic.Int32
	repURL, stopRep := startRecordReplayE2EProxy(t, minter, upHost, nil, func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialCount.Add(1)
		return nil, fmt.Errorf("unexpected outbound dial to %s", addr)
	}, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Strict:        true,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})
	defer stopRep()

	repCli := newPipelineTestClient(repURL, clientPool, false)
	defer repCli.CloseIdleConnections()

	// Same route, different model field -> 502 with field diff diagnostic.
	missReq, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o"}`))
	missReq.Header.Set("Content-Type", "application/json")
	missResp, err := repCli.Do(missReq)
	if err != nil {
		t.Fatalf("replay miss request failed: %v", err)
	}
	missBody, _ := io.ReadAll(missResp.Body)
	_ = missResp.Body.Close()
	if missResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway, got %d", missResp.StatusCode)
	}
	if !strings.Contains(string(missBody), `json.model: "gpt-4o" vs recorded "gpt-4o-mini"`) {
		t.Fatalf("expected actionable field mismatch diagnostic, got:\n%s", string(missBody))
	}

	// Completely unrecorded endpoint -> 502 with zero upstream dials.
	unknownResp, err := repCli.Get(upstream.URL + "/v1/unrecorded")
	if err != nil {
		t.Fatalf("unrecorded endpoint request failed: %v", err)
	}
	unknownBody, _ := io.ReadAll(unknownResp.Body)
	_ = unknownResp.Body.Close()
	if unknownResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway on unrecorded endpoint, got %d", unknownResp.StatusCode)
	}
	if !strings.Contains(string(unknownBody), "/v1/unrecorded") {
		t.Fatalf("expected route path in 502 diagnostic, got:\n%s", string(unknownBody))
	}
	if dialCount.Load() != 0 {
		t.Errorf("expected 0 outbound dials in replay mode, got %d", dialCount.Load())
	}
}
