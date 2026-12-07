package proxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/store"
)

func startPipelineProxy(
	t *testing.T,
	allowHost string,
	upCert *x509.Certificate,
	opts PipelineOptions,
) (proxyURL *url.URL, client *http.Client, shutdown func()) {
	t.Helper()

	caRes, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}
	minter, err := ca.NewLeafMinter(caRes.CA, ca.LeafMinterOptions{})
	if err != nil {
		t.Fatalf("NewLeafMinter failed: %v", err)
	}

	var upPool *x509.CertPool
	if upCert != nil {
		upPool = x509.NewCertPool()
		upPool.AddCert(upCert)
	}

	srv, err := NewServer(Options{
		ListenAddr:        "127.0.0.1:0",
		Allowlist:         []string{allowHost},
		CertManager:       minter,
		UpstreamTLSConfig: &tls.Config{RootCAs: upPool},
		Interceptor:       NewRecordReplayInterceptor(opts),
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	addr, err := srv.Listen()
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = srv.Serve(ctx) }()

	pURL, _ := url.Parse("http://" + addr.String())
	rootPool := x509.NewCertPool()
	rootPEM, _ := os.ReadFile(caRes.CA.CertPath)
	rootPool.AppendCertsFromPEM(rootPEM)

	cli := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(pURL),
			TLSClientConfig: &tls.Config{RootCAs: rootPool},
		},
		Timeout: 10 * time.Second,
	}

	return pURL, cli, func() {
		cancel()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
		cli.CloseIdleConnections()
	}
}

func TestPipelineSSECaptureTimedReplayAndFastStream(t *testing.T) {
	var upstreamHits atomic.Int32
	secret := "sk-" + "1234567890abcdefghij1234"

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		flusher := w.(http.Flusher)

		events := []string{
			"data: {\"token\":\"one\"}\n\n",
			fmt.Sprintf("data: {\"token\":\"two\",\"leaked\":%q}\n\n", secret),
			"data: {\"token\":\"three\"}\n\n",
			"data: [DONE]\n\n",
		}
		for i, ev := range events {
			if i > 0 {
				time.Sleep(35 * time.Millisecond)
			}
			_, _ = io.WriteString(w, ev)
			flusher.Flush()
		}
	}))
	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	canon := matcher.NewCanonicalizer(matcher.Options{})
	scrubber := redact.New()

	// 1. Record mode: stream SSE live and capture with delta_ms.
	_, recClient, stopRec := startPipelineProxy(t, upHost, upstream.Certificate(), PipelineOptions{
		Mode:          config.ModeRecord,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})

	req, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o-mini"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer top-secret-jwt")

	resp, err := recClient.Do(req)
	if err != nil {
		stopRec()
		upstream.Close()
		t.Fatalf("record SSE request failed: %v", err)
	}
	bodyBytes, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	stopRec()
	upstream.Close() // Completely offline from here on!

	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("record status=%d err=%v", resp.StatusCode, err)
	}
	if !strings.Contains(string(bodyBytes), "data: [DONE]") {
		t.Fatalf("expected [DONE] in live recorded stream, got %q", string(bodyBytes))
	}
	if upstreamHits.Load() != 1 {
		t.Fatalf("expected 1 upstream hit, got %d", upstreamHits.Load())
	}

	// Verify cassette persisted without raw secrets.
	cassettes, err := filepath.Glob(filepath.Join(st.CassettesDir(), "*", "*.yaml"))
	if err != nil || len(cassettes) != 1 {
		t.Fatalf("expected 1 saved cassette YAML, got %v (err=%v)", cassettes, err)
	}
	diskYAML, _ := os.ReadFile(cassettes[0])
	if strings.Contains(string(diskYAML), secret) || strings.Contains(string(diskYAML), "top-secret-jwt") {
		t.Fatalf("raw secret leaked to disk YAML:\n%s", string(diskYAML))
	}

	// 2. Offline timed replay (FastStream=false): honors recorded delta_ms.
	_, timedClient, stopTimed := startPipelineProxy(t, upHost, nil, PipelineOptions{
		Mode:          config.ModeReplay,
		FastStream:    false,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})
	defer stopTimed()

	t0 := time.Now()
	reqTimed, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o-mini","timestamp":999}`))
	reqTimed.Header.Set("Content-Type", "application/json")
	reqTimed.Header.Set("Authorization", "Bearer rotated-token")
	respTimed, err := timedClient.Do(reqTimed)
	if err != nil {
		t.Fatalf("timed replay failed: %v", err)
	}
	reader := bufio.NewReader(respTimed.Body)
	var replayed strings.Builder
	for {
		line, rErr := reader.ReadString('\n')
		replayed.WriteString(line)
		if rErr != nil {
			break
		}
	}
	_ = respTimed.Body.Close()
	timedElapsed := time.Since(t0)

	if timedElapsed < 60*time.Millisecond {
		t.Errorf("expected timed SSE replay to honor delta_ms (>= 60ms), took %v", timedElapsed)
	}
	if !strings.Contains(replayed.String(), "data: [DONE]") || !strings.Contains(replayed.String(), redact.PlaceholderOpenAIKey) {
		t.Errorf("unexpected timed replay body:\n%s", replayed.String())
	}

	// 3. Offline fast-stream replay (FastStream=true): skips delta_ms delays.
	_, fastClient, stopFast := startPipelineProxy(t, upHost, nil, PipelineOptions{
		Mode:          config.ModeReplay,
		FastStream:    true,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})
	defer stopFast()

	t1 := time.Now()
	reqFast, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o-mini"}`))
	reqFast.Header.Set("Content-Type", "application/json")
	respFast, err := fastClient.Do(reqFast)
	if err != nil {
		t.Fatalf("fast-stream replay failed: %v", err)
	}
	fastBody, _ := io.ReadAll(respFast.Body)
	_ = respFast.Body.Close()
	fastElapsed := time.Since(t1)

	if fastElapsed >= 60*time.Millisecond {
		t.Errorf("expected --fast-stream replay to skip delays (< 60ms), took %v", fastElapsed)
	}
	if string(fastBody) != replayed.String() {
		t.Errorf("fast-stream body mismatch:\ngot:\n%s\nwant:\n%s", string(fastBody), replayed.String())
	}
}

func TestPipelineIncompleteStreamDiscarded(t *testing.T) {
	var upstreamHit atomic.Bool
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHit.Store(true)
		// Hijack and drop TCP mid-chunked response to trigger io.ErrUnexpectedEOF in proxy.
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("ResponseWriter does not implement Hijacker")
		}
		conn, buf, err := hj.Hijack()
		if err != nil {
			t.Fatalf("Hijack failed: %v", err)
		}
		_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n")
		_, _ = buf.WriteString("15\r\ndata: {\"chunk\":1}\n\n\r\n")
		_ = buf.Flush()
		_ = conn.Close() // Abrupt close without 0\r\n\r\n chunk terminator!
	}))
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	_, cli, stop := startPipelineProxy(t, upHost, upstream.Certificate(), PipelineOptions{
		Mode:          config.ModeAuto,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
	})
	defer stop()

	resp, err := cli.Get(upstream.URL + "/v1/stream")
	if err == nil {
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
	}
	if !upstreamHit.Load() {
		t.Fatal("expected request to reach upstream before mid-stream drop")
	}

	cassettes, err := filepath.Glob(filepath.Join(st.CassettesDir(), "*", "*.yaml"))
	if err != nil {
		t.Fatalf("glob cassettes: %v", err)
	}
	if len(cassettes) != 0 {
		t.Fatalf("expected 0 cassettes after aborted stream, found %v", cassettes)
	}
}

func TestPipelineGzipRecordAndReplayMiss502(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		var gz bytes.Buffer
		gw := gzip.NewWriter(&gz)
		_, _ = gw.Write([]byte(`{"answer":"42","model":"gpt-4o-mini"}`))
		_ = gw.Close()
		_, _ = w.Write(gz.Bytes())
	}))
	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	canon := matcher.NewCanonicalizer(matcher.Options{
		RouteTemplates: []string{"/v1/chat/completions"},
	})
	scrubber := redact.New()

	_, recCli, stopRec := startPipelineProxy(t, upHost, upstream.Certificate(), PipelineOptions{
		Mode:          config.ModeAuto,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})

	req, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o-mini"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := recCli.Do(req)
	if err != nil {
		stopRec()
		upstream.Close()
		t.Fatalf("gzip record failed: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	stopRec()
	upstream.Close()

	// Replay offline: hit returns readable JSON; miss returns 502 with diagnostic.
	_, repCli, stopRep := startPipelineProxy(t, upHost, nil, PipelineOptions{
		Mode:          config.ModeReplay,
		Strict:        true,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})
	defer stopRep()

	hitReq, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o-mini"}`))
	hitReq.Header.Set("Content-Type", "application/json")
	hitResp, err := repCli.Do(hitReq)
	if err != nil {
		t.Fatalf("replay hit failed: %v", err)
	}
	hitBody, _ := io.ReadAll(hitResp.Body)
	_ = hitResp.Body.Close()
	if hitResp.StatusCode != http.StatusOK || !strings.Contains(string(hitBody), `"answer":"42"`) {
		t.Fatalf("unexpected replay hit: status=%d body=%q", hitResp.StatusCode, string(hitBody))
	}

	missReq, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o"}`))
	missReq.Header.Set("Content-Type", "application/json")
	missResp, err := repCli.Do(missReq)
	if err != nil {
		t.Fatalf("replay miss request failed: %v", err)
	}
	missBody, _ := io.ReadAll(missResp.Body)
	_ = missResp.Body.Close()
	if missResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 on replay miss, got %d", missResp.StatusCode)
	}
	if missResp.Header.Get("X-MockForge-Replay-Strict") != "true" || !strings.HasPrefix(string(missBody), "[strict] ") {
		t.Errorf("expected strict replay header and [strict] prefix, header=%q body=%q",
			missResp.Header.Get("X-MockForge-Replay-Strict"), string(missBody))
	}
	if !strings.Contains(string(missBody), `json.model: "gpt-4o" vs recorded "gpt-4o-mini"`) {
		t.Fatalf("expected route mismatch diagnostic in 502 body, got:\n%s", string(missBody))
	}
}

func TestPipelineMaxCaptureBytesStreamsWithoutPersisting(t *testing.T) {
	payload := bytes.Repeat([]byte{0x42}, 1024)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(payload)
	}))
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	st, err := store.Open(store.Options{
		Dir:             t.TempDir(),
		Format:          store.FormatYAML,
		MaxCaptureBytes: 128,
	})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	var (
		eventsMu sync.Mutex
		events   []TrafficEvent
	)
	sink := EventSinkFunc(func(ev TrafficEvent) {
		eventsMu.Lock()
		events = append(events, ev)
		eventsMu.Unlock()
	})

	_, cli, stop := startPipelineProxy(t, upHost, upstream.Certificate(), PipelineOptions{
		Mode:          config.ModeAuto,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
		EventSink:     sink,
	})

	resp, err := cli.Get(upstream.URL + "/large.bin")
	if err != nil {
		stop()
		t.Fatalf("GET /large.bin failed: %v", err)
	}
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	stop()

	if !bytes.Equal(got, payload) {
		t.Fatalf("expected full %d bytes streamed to client, got %d", len(payload), len(got))
	}

	cassettes, err := filepath.Glob(filepath.Join(st.CassettesDir(), "*", "*.yaml"))
	if err != nil {
		t.Fatalf("glob cassettes: %v", err)
	}
	if len(cassettes) != 0 {
		t.Fatalf("expected 0 cassettes when payload exceeds max_capture_bytes, got %v", cassettes)
	}

	var sawWarning bool
	eventsMu.Lock()
	for _, ev := range events {
		if strings.Contains(ev.ErrorSummary, "max_capture_bytes") {
			sawWarning = true
		}
	}
	eventsMu.Unlock()
	if !sawWarning {
		t.Fatalf("expected warning TrafficEvent for max_capture_bytes, got %+v", events)
	}
}
