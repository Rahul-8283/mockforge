package proxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
)

func setupTestCA(t *testing.T) (*ca.RootCA, *ca.LeafMinter) {
	t.Helper()
	res, err := ca.EnsureRootCA(ca.EnsureOptions{
		ConfigDir:      t.TempDir(),
		SystemRootsPEM: []byte{}, // Test pool uses RootCA directly; empty sys roots triggers host fallback only if needed.
	})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}
	minter, err := ca.NewLeafMinter(res.CA, ca.LeafMinterOptions{})
	if err != nil {
		t.Fatalf("NewLeafMinter failed: %v", err)
	}
	return res.CA, minter
}

func startTestProxy(t *testing.T, opts Options) (proxyURL *url.URL, shutdown func()) {
	t.Helper()
	if opts.ListenAddr == "" {
		opts.ListenAddr = "127.0.0.1:0"
	}
	srv, err := NewServer(opts)
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	addr, err := srv.Listen()
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ctx)
	}()

	u, _ := url.Parse("http://" + addr.String())
	return u, func() {
		cancel()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer shutCancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			t.Errorf("Shutdown failed: %v", err)
		}
		if err := <-errCh; err != nil {
			t.Errorf("Serve returned unexpected error: %v", err)
		}
	}
}

func TestMITMHTTP11AndHTTP2AndHeaderHygiene(t *testing.T) {
	root, minter := setupTestCA(t)

	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Via") != "" {
			t.Errorf("unexpected proxy-injected header: xff=%q via=%q", r.Header.Get("X-Forwarded-For"), r.Header.Get("Via"))
		}
		if r.Header.Get("Proxy-Connection") != "" {
			t.Errorf("hop-by-hop Proxy-Connection was not stripped")
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("expected Authorization header preserved, got %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("X-Upstream-Proto", r.Proto)
		fmt.Fprintf(w, "ok:%s:%s", r.Method, r.URL.RawQuery)
	}))
	upstream.EnableHTTP2 = true
	upstream.StartTLS()
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	upPool := x509.NewCertPool()
	upPool.AddCert(upstream.Certificate())

	var mu sync.Mutex
	var events []TrafficEvent

	proxyURL, stopProxy := startTestProxy(t, Options{
		Allowlist:         []string{upHost},
		CertManager:       minter,
		UpstreamTLSConfig: &tls.Config{RootCAs: upPool},
		EventSink: EventSinkFunc(func(ev TrafficEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		}),
	})
	defer stopProxy()

	clientPool := x509.NewCertPool()
	clientPool.AddCert(root.Cert)

	// Verify both HTTP/1.1 and HTTP/2 client paths.
	for _, attemptH2 := range []bool{false, true} {
		client := &http.Client{
			Transport: &http.Transport{
				Proxy:             http.ProxyURL(proxyURL),
				ForceAttemptHTTP2: attemptH2,
				TLSClientConfig:   &tls.Config{RootCAs: clientPool},
			},
		}

		req, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/orders?limit=5", strings.NewReader(`{"amount":500}`))
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set("Proxy-Connection", "keep-alive")

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("client request (h2=%v) failed: %v", attemptH2, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK || string(body) != "ok:POST:limit=5" {
			t.Fatalf("unexpected response (h2=%v): status=%d body=%q", attemptH2, resp.StatusCode, string(body))
		}
		if resp.TLS == nil || len(resp.TLS.VerifiedChains) == 0 {
			t.Fatalf("expected verified TLS chain from MockForge CA")
		}
		rootSubject := resp.TLS.VerifiedChains[0][len(resp.TLS.VerifiedChains[0])-1].Subject.CommonName
		if rootSubject != "MockForge Local Root CA" {
			t.Fatalf("expected MockForge Local Root CA, got %q", rootSubject)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) < 2 || events[0].Disposition != DispositionForwarded {
		t.Fatalf("expected FORWARDED telemetry events, got %+v", events)
	}
}

func TestRawTCPPassthroughPreservesUpstreamCert(t *testing.T) {
	_, minter := setupTestCA(t)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("passthrough-ok"))
	}))
	defer upstream.Close()

	// Empty allowlist => raw TCP passthrough; client trusts ONLY upstream's own CA, NOT MockForge's.
	var mu sync.Mutex
	var events []TrafficEvent
	proxyURL, stopProxy := startTestProxy(t, Options{
		Allowlist:   nil,
		CertManager: minter,
		EventSink: EventSinkFunc(func(ev TrafficEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		}),
	})
	defer stopProxy()

	upPool := x509.NewCertPool()
	upPool.AddCert(upstream.Certificate())

	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: upPool},
		},
	}

	resp, err := client.Get(upstream.URL + "/ping")
	if err != nil {
		t.Fatalf("passthrough GET failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if string(body) != "passthrough-ok" {
		t.Fatalf("unexpected passthrough body %q", string(body))
	}
	if !resp.TLS.PeerCertificates[0].Equal(upstream.Certificate()) {
		t.Fatal("expected client to see upstream's original certificate on passthrough")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) == 0 || events[0].Disposition != DispositionPassthrough {
		t.Fatalf("expected PASSTHROUGH event, got %+v", events)
	}
}

func TestUnbufferedSSEStreamingAndClientAbort(t *testing.T) {
	root, minter := setupTestCA(t)

	gateCh := make(chan struct{})
	abortedCh := make(chan struct{})

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)

		_, _ = io.WriteString(w, "data: chunk-1\n\n")
		flusher.Flush()

		// Wait for client to read chunk-1 OR cancel.
		select {
		case <-gateCh:
		case <-r.Context().Done():
			close(abortedCh)
			return
		}

		_, _ = io.WriteString(w, "data: chunk-2\n\n")
		flusher.Flush()

		<-r.Context().Done()
		close(abortedCh)
	}))
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	upPool := x509.NewCertPool()
	upPool.AddCert(upstream.Certificate())
	clientPool := x509.NewCertPool()
	clientPool.AddCert(root.Cert)

	proxyURL, stopProxy := startTestProxy(t, Options{
		Allowlist:         []string{upHost},
		CertManager:       minter,
		UpstreamTLSConfig: &tls.Config{RootCAs: upPool},
	})
	defer stopProxy()

	reqCtx, cancelReq := context.WithCancel(context.Background())
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
	}

	req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, upstream.URL+"/stream", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("SSE request failed: %v", err)
	}

	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "data: chunk-1" {
		t.Fatalf("expected immediate chunk-1 before server released gate, got %q (err=%v)", line, err)
	}
	close(gateCh)

	// Abort client mid-stream and verify upstream handler context cancels promptly.
	cancelReq()
	_ = resp.Body.Close()

	select {
	case <-abortedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected upstream request context to cancel promptly on client abort")
	}
}

func TestUntrustedUpstreamReturns502(t *testing.T) {
	root, minter := setupTestCA(t)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("should-not-reach"))
	}))
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	clientPool := x509.NewCertPool()
	clientPool.AddCert(root.Cert)

	// Note: UpstreamTLSConfig intentionally does NOT trust upstream.Certificate().
	proxyURL, stopProxy := startTestProxy(t, Options{
		Allowlist:   []string{upHost},
		CertManager: minter,
	})
	defer stopProxy()

	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
	}

	resp, err := client.Get(upstream.URL)
	if err != nil {
		t.Fatalf("expected 502 response, got transport error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway for untrusted upstream cert, got %d", resp.StatusCode)
	}
}

func TestFailureMatrixMalformedConnectClientCertRejectAndPassthrough502(t *testing.T) {
	_, minter := setupTestCA(t)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()
	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	var mu sync.Mutex
	var events []TrafficEvent
	proxyURL, stopProxy := startTestProxy(t, Options{
		Allowlist:   []string{upHost},
		CertManager: minter,
		EventSink: EventSinkFunc(func(ev TrafficEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		}),
	})
	defer stopProxy()

	// 1. Malformed CONNECT authority -> 400 Bad Request and clean close.
	conn, err := net.DialTimeout("tcp", proxyURL.Host, 2*time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	_, _ = io.WriteString(conn, "CONNECT missingport HTTP/1.1\r\nHost: missingport\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodConnect})
	_ = conn.Close()
	if err != nil {
		t.Fatalf("read malformed CONNECT response: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for malformed CONNECT, got %d", resp.StatusCode)
	}

	// 2. Allowlisted client rejects MockForge leaf cert -> logs TLS handshake error and closes cleanly.
	untrustingClient := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: x509.NewCertPool()}, // empty pool
		},
	}
	if _, err := untrustingClient.Get(upstream.URL); err == nil {
		t.Fatal("expected TLS verification error when client does not trust MockForge Root CA")
	}

	// 3. Passthrough dial refused -> 502 Bad Gateway before 200 tunnel header.
	ptProxyURL, stopPT := startTestProxy(t, Options{
		Allowlist:   nil,
		CertManager: minter,
		EventSink: EventSinkFunc(func(ev TrafficEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		}),
	})
	defer stopPT()

	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen temp: %v", err)
	}
	closedAddr := closedLn.Addr().String()
	_ = closedLn.Close()

	ptConn, err := net.DialTimeout("tcp", ptProxyURL.Host, 2*time.Second)
	if err != nil {
		t.Fatalf("dial passthrough proxy: %v", err)
	}
	_, _ = io.WriteString(ptConn, "CONNECT "+closedAddr+" HTTP/1.1\r\nHost: "+closedAddr+"\r\n\r\n")
	ptResp, err := http.ReadResponse(bufio.NewReader(ptConn), &http.Request{Method: http.MethodConnect})
	_ = ptConn.Close()
	if err != nil {
		t.Fatalf("read passthrough 502 response: %v", err)
	}
	ptResp.Body.Close()
	if ptResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway on refused passthrough dial, got %d", ptResp.StatusCode)
	}

	// Give async handshake goroutine a moment to emit ERROR event.
	deadline := time.Now().Add(2 * time.Second)
	var sawTLSHint, saw400, saw502 bool
	for time.Now().Before(deadline) {
		mu.Lock()
		for _, ev := range events {
			if ev.Status == http.StatusBadRequest && ev.Disposition == DispositionError {
				saw400 = true
			}
			if ev.Status == http.StatusBadGateway && ev.Disposition == DispositionError {
				saw502 = true
			}
			if ev.Protocol == "TLS" && strings.Contains(ev.ErrorSummary, "mockforge wrap") {
				sawTLSHint = true
			}
		}
		mu.Unlock()
		if saw400 && saw502 && sawTLSHint {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !saw400 || !saw502 || !sawTLSHint {
		t.Fatalf("missing expected failure events: saw400=%v saw502=%v sawTLSHint=%v", saw400, saw502, sawTLSHint)
	}
}
