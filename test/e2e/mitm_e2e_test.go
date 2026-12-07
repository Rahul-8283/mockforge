package e2e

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
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/proxy"
)

func newE2ECA(t *testing.T) (*ca.RootCA, *ca.LeafMinter, *x509.CertPool) {
	t.Helper()
	res, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}
	minter, err := ca.NewLeafMinter(res.CA, ca.LeafMinterOptions{})
	if err != nil {
		t.Fatalf("NewLeafMinter failed: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(res.CA.Cert)
	return res.CA, minter, pool
}

func startE2EProxy(t *testing.T, opts proxy.Options) (*url.URL, func()) {
	t.Helper()
	if opts.ListenAddr == "" {
		opts.ListenAddr = "127.0.0.1:0"
	}
	srv, err := proxy.NewServer(opts)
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

	proxyURL, _ := url.Parse("http://" + addr.String())
	var stopOnce sync.Once
	return proxyURL, func() {
		stopOnce.Do(func() {
			cancel()
			shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer shutCancel()
			if err := srv.Shutdown(shutCtx); err != nil {
				t.Errorf("proxy shutdown failed: %v", err)
			}
			if err := <-errCh; err != nil {
				t.Errorf("proxy serve error: %v", err)
			}
		})
	}
}

func TestE2E_HTTP11AllowlistedMITM(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Echo-Header", r.Header.Get("X-Custom"))
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, "%s|%s|%s|%s", r.Method, r.URL.Path, r.URL.RawQuery, string(body))
	}))
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)
	upPool := x509.NewCertPool()
	upPool.AddCert(upstream.Certificate())

	proxyURL, stopProxy := startE2EProxy(t, proxy.Options{
		Allowlist:         []string{upHost},
		CertManager:       minter,
		UpstreamTLSConfig: &tls.Config{RootCAs: upPool},
	})
	defer stopProxy()

	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
	}

	for _, tc := range []struct {
		method string
		body   string
	}{
		{method: http.MethodGet, body: ""},
		{method: http.MethodPost, body: `{"order":"o_1"}`},
		{method: http.MethodDelete, body: ""},
	} {
		var bodyReader io.Reader
		if tc.body != "" {
			bodyReader = strings.NewReader(tc.body)
		}
		req, _ := http.NewRequest(tc.method, upstream.URL+"/v1/items?page=2", bodyReader)
		req.Header.Set("X-Custom", "mockforge-e2e")

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s request failed: %v", tc.method, err)
		}
		gotBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s expected 201, got %d", tc.method, resp.StatusCode)
		}
		if resp.Header.Get("X-Echo-Header") != "mockforge-e2e" {
			t.Fatalf("%s missing echoed header: %q", tc.method, resp.Header.Get("X-Echo-Header"))
		}
		want := fmt.Sprintf("%s|/v1/items|page=2|%s", tc.method, tc.body)
		if string(gotBody) != want {
			t.Fatalf("%s body = %q, want %q", tc.method, string(gotBody), want)
		}
		if resp.TLS == nil || len(resp.TLS.VerifiedChains) == 0 {
			t.Fatalf("%s missing verified TLS chain", tc.method)
		}
		rootCN := resp.TLS.VerifiedChains[0][len(resp.TLS.VerifiedChains[0])-1].Subject.CommonName
		if rootCN != "MockForge Local Root CA" {
			t.Fatalf("%s expected MockForge Local Root CA, got %q", tc.method, rootCN)
		}
	}
}

func TestE2E_HTTP2MultiplexingAndALPN(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)

	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "h2:%s:%s", r.Proto, r.URL.Query().Get("id"))
	}))
	upstream.EnableHTTP2 = true
	upstream.StartTLS()
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)
	upPool := x509.NewCertPool()
	upPool.AddCert(upstream.Certificate())

	proxyURL, stopProxy := startE2EProxy(t, proxy.Options{
		Allowlist:         []string{upHost},
		CertManager:       minter,
		UpstreamTLSConfig: &tls.Config{RootCAs: upPool},
	})
	defer stopProxy()

	client := &http.Client{
		Transport: &http.Transport{
			Proxy:             http.ProxyURL(proxyURL),
			ForceAttemptHTTP2: true,
			TLSClientConfig:   &tls.Config{RootCAs: clientPool},
		},
	}

	const count = 20
	var wg sync.WaitGroup
	wg.Add(count)
	for i := range count {
		go func(idx int) {
			defer wg.Done()
			resp, err := client.Get(fmt.Sprintf("%s/mux?id=%d", upstream.URL, idx))
			if err != nil {
				t.Errorf("request %d failed: %v", idx, err)
				return
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()

			if resp.Proto != "HTTP/2.0" {
				t.Errorf("request %d expected HTTP/2.0, got %s", idx, resp.Proto)
			}
			want := fmt.Sprintf("h2:HTTP/2.0:%d", idx)
			if string(body) != want {
				t.Errorf("request %d body = %q, want %q", idx, string(body), want)
			}
		}(i)
	}
	wg.Wait()
}

func TestE2E_NonAllowlistedRawTCPPassthrough(t *testing.T) {
	_, minter, _ := newE2ECA(t)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("raw-passthrough"))
	}))
	defer upstream.Close()

	proxyURL, stopProxy := startE2EProxy(t, proxy.Options{
		Allowlist:   []string{"only-this-domain.example.com"},
		CertManager: minter,
	})
	defer stopProxy()

	// Client explicitly trusts ONLY upstream's own CA, NOT MockForge's Root CA.
	upPool := x509.NewCertPool()
	upPool.AddCert(upstream.Certificate())
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: upPool},
		},
	}

	resp, err := client.Get(upstream.URL + "/health")
	if err != nil {
		t.Fatalf("passthrough request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if string(body) != "raw-passthrough" {
		t.Fatalf("unexpected body %q", string(body))
	}
	if !resp.TLS.PeerCertificates[0].Equal(upstream.Certificate()) {
		t.Fatal("client did not receive upstream server's original leaf certificate")
	}
}

func TestE2E_UnbufferedSSEStreamingLatency(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)

	var (
		mu          sync.Mutex
		serverTimes = make([]time.Time, 0, 5)
	)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for i := range 5 {
			mu.Lock()
			serverTimes = append(serverTimes, time.Now())
			mu.Unlock()
			fmt.Fprintf(w, "data: token-%d\n\n", i)
			flusher.Flush()
			time.Sleep(60 * time.Millisecond)
		}
	}))
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)
	upPool := x509.NewCertPool()
	upPool.AddCert(upstream.Certificate())

	proxyURL, stopProxy := startE2EProxy(t, proxy.Options{
		Allowlist:         []string{upHost},
		CertManager:       minter,
		UpstreamTLSConfig: &tls.Config{RootCAs: upPool},
	})
	defer stopProxy()

	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
	}

	resp, err := client.Get(upstream.URL + "/sse")
	if err != nil {
		t.Fatalf("SSE GET failed: %v", err)
	}
	defer resp.Body.Close()

	reader := bufio.NewReader(resp.Body)
	var firstReadAt time.Time
	var eventsRead int
	for {
		line, err := reader.ReadString('\n')
		if strings.HasPrefix(line, "data:") {
			if eventsRead == 0 {
				firstReadAt = time.Now()
			}
			eventsRead++
		}
		if err != nil {
			break
		}
	}

	if eventsRead != 5 {
		t.Fatalf("expected 5 SSE events, got %d", eventsRead)
	}
	mu.Lock()
	fourthSentAt := serverTimes[3]
	mu.Unlock()

	if !firstReadAt.Before(fourthSentAt) {
		t.Fatalf("SSE appears buffered: first chunk read at %v, 4th chunk sent at %v", firstReadAt, fourthSentAt)
	}
}

func TestE2E_ClientMidStreamAbortAndNoGoroutineLeak(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)
	baseGoroutines := runtime.NumGoroutine()

	aborted := make(chan struct{})
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for i := range 10 {
			select {
			case <-r.Context().Done():
				close(aborted)
				return
			default:
			}
			fmt.Fprintf(w, "data: chunk-%d\n\n", i)
			flusher.Flush()
			time.Sleep(30 * time.Millisecond)
		}
	}))
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)
	upPool := x509.NewCertPool()
	upPool.AddCert(upstream.Certificate())

	proxyURL, stopProxy := startE2EProxy(t, proxy.Options{
		Allowlist:         []string{upHost},
		CertManager:       minter,
		UpstreamTLSConfig: &tls.Config{RootCAs: upPool},
	})

	reqCtx, cancelReq := context.WithCancel(context.Background())
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
	}

	req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, upstream.URL+"/abort", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("SSE GET failed: %v", err)
	}

	reader := bufio.NewReader(resp.Body)
	readChunks := 0
	for readChunks < 2 {
		line, err := reader.ReadString('\n')
		if strings.HasPrefix(line, "data:") {
			readChunks++
		}
		if err != nil {
			t.Fatalf("unexpected read error before 2 chunks: %v", err)
		}
	}

	cancelReq()
	_ = resp.Body.Close()

	select {
	case <-aborted:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream request context did not cancel promptly")
	}

	client.CloseIdleConnections()
	stopProxy()
	upstream.Close()

	// Allow scheduler brief moment for background goroutines to unwind.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseGoroutines+2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > baseGoroutines+4 {
		t.Fatalf("possible goroutine leak: baseline=%d after=%d", baseGoroutines, got)
	}
}

func TestE2E_UpstreamUnreachableAndUntrustedCertReturn502(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)

	untrustedUp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("nope"))
	}))
	defer untrustedUp.Close()

	upURL, _ := url.Parse(untrustedUp.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen temp: %v", err)
	}
	deadAddr := deadLn.Addr().String()
	_ = deadLn.Close()

	proxyURL, stopProxy := startE2EProxy(t, proxy.Options{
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

	// 1. Unreachable upstream port on allowlisted host -> 502.
	resp1, err := client.Get("https://" + deadAddr + "/down")
	if err != nil {
		t.Fatalf("expected 502 response for dead upstream, got transport error: %v", err)
	}
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 for unreachable upstream, got %d", resp1.StatusCode)
	}

	// 2. Untrusted self-signed upstream cert -> 502.
	resp2, err := client.Get(untrustedUp.URL + "/selfsigned")
	if err != nil {
		t.Fatalf("expected 502 response for untrusted upstream cert, got transport error: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 for untrusted upstream cert, got %d", resp2.StatusCode)
	}
}

func TestE2E_ConcurrentMixedWorkload10SNIHosts(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)

	allowUp := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sse" {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprintf(w, "data: %s\n\n", r.Host)
			flusher.Flush()
			return
		}
		fmt.Fprintf(w, "ok:%s:%s", r.Host, r.Proto)
	}))
	allowUp.EnableHTTP2 = true
	allowUp.StartTLS()
	defer allowUp.Close()

	allowURL, _ := url.Parse(allowUp.URL)
	allowPool := x509.NewCertPool()
	allowPool.AddCert(allowUp.Certificate())

	passUp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("pass-ok"))
	}))
	defer passUp.Close()
	passPool := x509.NewCertPool()
	passPool.AddCert(passUp.Certificate())

	proxyURL, stopProxy := startE2EProxy(t, proxy.Options{
		Allowlist:   []string{"*.e2e.local"},
		CertManager: minter,
		UpstreamTLSConfig: &tls.Config{
			RootCAs:    allowPool,
			ServerName: "127.0.0.1",
		},
		UpstreamDialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if strings.Contains(addr, ".e2e.local:") {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, allowURL.Host)
			}
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
		},
	})
	defer stopProxy()

	const sniCount = 10
	var wg sync.WaitGroup
	wg.Add(sniCount*3 + 5)

	// 10 distinct SNI hostnames across HTTP/1.1, HTTP/2, and SSE.
	for i := range sniCount {
		host := fmt.Sprintf("svc%d.e2e.local:443", i)
		for _, h2 := range []bool{false, true} {
			go func(targetHost string, useH2 bool) {
				defer wg.Done()
				c := &http.Client{
					Transport: &http.Transport{
						Proxy:             http.ProxyURL(proxyURL),
						ForceAttemptHTTP2: useH2,
						TLSClientConfig:   &tls.Config{RootCAs: clientPool},
					},
				}
				resp, err := c.Get("https://" + targetHost + "/api")
				if err != nil {
					t.Errorf("MITM GET %s (h2=%v) failed: %v", targetHost, useH2, err)
					return
				}
				body, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if !strings.HasPrefix(string(body), "ok:"+targetHost) {
					t.Errorf("unexpected body for %s: %q", targetHost, string(body))
				}
			}(host, h2)
		}

		go func(targetHost string) {
			defer wg.Done()
			c := &http.Client{
				Transport: &http.Transport{
					Proxy:           http.ProxyURL(proxyURL),
					TLSClientConfig: &tls.Config{RootCAs: clientPool},
				},
			}
			resp, err := c.Get("https://" + targetHost + "/sse")
			if err != nil {
				t.Errorf("SSE %s failed: %v", targetHost, err)
				return
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if !strings.Contains(string(body), targetHost) {
				t.Errorf("expected SSE payload containing %s, got %q", targetHost, string(body))
			}
		}(host)
	}

	// Concurrent raw TCP passthrough requests.
	for i := range 5 {
		go func(idx int) {
			defer wg.Done()
			c := &http.Client{
				Transport: &http.Transport{
					Proxy:           http.ProxyURL(proxyURL),
					TLSClientConfig: &tls.Config{RootCAs: passPool},
				},
			}
			resp, err := c.Get(passUp.URL + "/pt")
			if err != nil {
				t.Errorf("passthrough %d failed: %v", idx, err)
				return
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if string(body) != "pass-ok" {
				t.Errorf("passthrough %d unexpected body %q", idx, string(body))
			}
		}(i)
	}

	wg.Wait()
}
