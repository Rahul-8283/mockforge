package e2e

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/store"
)

func BenchmarkWarmSNILeafCertLRUHit(b *testing.B) {
	res, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: b.TempDir()})
	if err != nil {
		b.Fatalf("EnsureRootCA: %v", err)
	}
	minter, err := ca.NewLeafMinter(res.CA, ca.LeafMinterOptions{})
	if err != nil {
		b.Fatalf("NewLeafMinter: %v", err)
	}

	hello := &tls.ClientHelloInfo{ServerName: "api.warm.local"}
	if _, err := minter.GetCertificate(hello, "api.warm.local"); err != nil {
		b.Fatalf("warmup GetCertificate: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := minter.GetCertificate(hello, "api.warm.local"); err != nil {
			b.Fatalf("GetCertificate: %v", err)
		}
	}
}

func BenchmarkColdECDSAP256LeafCertMint(b *testing.B) {
	res, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: b.TempDir()})
	if err != nil {
		b.Fatalf("EnsureRootCA: %v", err)
	}
	minter, err := ca.NewLeafMinter(res.CA, ca.LeafMinterOptions{})
	if err != nil {
		b.Fatalf("NewLeafMinter: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		host := fmt.Sprintf("cold-%d.local", i)
		var wg sync.WaitGroup
		for c := 0; c < 4; c++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := minter.GetCertificate(&tls.ClientHelloInfo{ServerName: host}, host); err != nil {
					b.Errorf("cold mint %s: %v", host, err)
				}
			}()
		}
		wg.Wait()
	}
}

func BenchmarkUnbufferedSSEFirstChunkFlushLatency(b *testing.B) {
	res, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: b.TempDir()})
	if err != nil {
		b.Fatalf("EnsureRootCA: %v", err)
	}
	minter, err := ca.NewLeafMinter(res.CA, ca.LeafMinterOptions{})
	if err != nil {
		b.Fatalf("NewLeafMinter: %v", err)
	}
	rootPool := x509.NewCertPool()
	rootPool.AddCert(res.CA.Cert)

	emitAtCh := make(chan time.Time, 16)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		emitAtCh <- time.Now()
		_, _ = io.WriteString(w, "data: {\"chunk\":1}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer upstream.Close()
	upURL, _ := url.Parse(upstream.URL)
	upPool := x509.NewCertPool()
	upPool.AddCert(upstream.Certificate())

	srv, err := proxy.NewServer(proxy.Options{
		ListenAddr:        "127.0.0.1:0",
		Allowlist:         []string{upURL.Hostname()},
		CertManager:       minter,
		UpstreamTLSConfig: &tls.Config{RootCAs: upPool},
	})
	if err != nil {
		b.Fatalf("NewServer: %v", err)
	}
	addr, _ := srv.Listen()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}()

	pURL, _ := url.Parse("http://" + addr.String())
	cli := newPipelineTestClient(pURL, rootPool, false)
	defer cli.CloseIdleConnections()

	// Warm connection.
	rWarm, err := cli.Get(upstream.URL + "/sse")
	if err != nil {
		b.Fatalf("warmup SSE: %v", err)
	}
	<-emitAtCh
	_, _ = io.Copy(io.Discard, rWarm.Body)
	_ = rWarm.Body.Close()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r, err := cli.Get(upstream.URL + "/sse")
		if err != nil {
			b.Fatalf("GET SSE: %v", err)
		}
		br := bufio.NewReader(r.Body)
		line, readErr := br.ReadString('\n')
		readAt := time.Now()
		emitAt := <-emitAtCh
		_, _ = io.Copy(io.Discard, br)
		_ = r.Body.Close()
		if readErr != nil || !strings.Contains(line, `"chunk":1`) {
			b.Fatalf("bad SSE read: line=%q err=%v", line, readErr)
		}
		b.ReportMetric(float64(readAt.Sub(emitAt).Microseconds()), "flush_us/op")
	}
}

func BenchmarkSQLiteIndexRebuild1000YAMLCassettes(b *testing.B) {
	dir := b.TempDir()
	st, err := store.Open(store.Options{Dir: dir, Format: store.FormatYAML})
	if err != nil {
		b.Fatalf("store.Open: %v", err)
	}

	canon := matcher.NewCanonicalizer(matcher.Options{})
	for i := 0; i < 1000; i++ {
		path := fmt.Sprintf("/v1/bench/%d", i)
		req, _ := http.NewRequest(http.MethodGet, "https://api.bench.local"+path, nil)
		cr := canon.Canonicalize(req, nil)
		if _, err := st.Save(context.Background(), &store.Cassette{
			Version:       1,
			Fingerprint:   cr.Fingerprint,
			Host:          "api.bench.local",
			RouteTemplate: path,
			Source:        "recorded",
			Scrubbed:      true,
			RecordedAt:    time.Now().UTC().Format(time.RFC3339),
			Request:       store.RecordedRequest{Method: "GET", Path: path},
			Response:      store.RecordedResponse{Status: 200, Body: `{"ok":true}`},
		}); err != nil {
			b.Fatalf("seed cassette %d: %v", i, err)
		}
	}
	_ = st.Close()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		dbFiles, _ := filepath.Glob(filepath.Join(dir, "index.db*"))
		for _, f := range dbFiles {
			_ = os.Remove(f)
		}
		b.StartTimer()

		rebuilt, err := store.Open(store.Options{Dir: dir, Format: store.FormatYAML})
		if err != nil {
			b.Fatalf("rebuild store.Open: %v", err)
		}
		b.StopTimer()
		_ = rebuilt.Close()
		b.StartTimer()
	}
}

func TestPerf_CertCacheMintAndSQLiteRebuildSLAs(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("skipping strict SLA wall-clock assertions under -race")
	}

	// 1. Warm SNI LRU hit < 0.1ms and Cold ECDSA P-256 mint < 5ms.
	res, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatalf("EnsureRootCA: %v", err)
	}
	minter, err := ca.NewLeafMinter(res.CA, ca.LeafMinterOptions{})
	if err != nil {
		t.Fatalf("NewLeafMinter: %v", err)
	}

	coldStart := time.Now()
	if _, err := minter.GetCertificate(&tls.ClientHelloInfo{ServerName: "api.sla.local"}, "api.sla.local"); err != nil {
		t.Fatalf("cold mint: %v", err)
	}
	coldDur := time.Since(coldStart)
	if coldDur >= 5*time.Millisecond {
		t.Fatalf("cold ECDSA P-256 mint took %v (target < 5ms)", coldDur)
	}

	warmStart := time.Now()
	const warmIters = 1000
	for i := 0; i < warmIters; i++ {
		if _, err := minter.GetCertificate(&tls.ClientHelloInfo{ServerName: "api.sla.local"}, "api.sla.local"); err != nil {
			t.Fatalf("warm hit: %v", err)
		}
	}
	warmPerOp := time.Since(warmStart) / warmIters
	if warmPerOp >= 100*time.Microsecond {
		t.Fatalf("warm SNI LRU hit took %v/op (target < 0.1ms)", warmPerOp)
	}
	t.Logf("Cold mint=%v Warm LRU hit=%v/op", coldDur, warmPerOp)

	// 2. 1,000 YAML cassettes SQLite index rebuild < 500ms.
	dir := t.TempDir()
	st, err := store.Open(store.Options{Dir: dir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	canon := matcher.NewCanonicalizer(matcher.Options{})
	for i := 0; i < 1000; i++ {
		path := fmt.Sprintf("/v1/sla/%d", i)
		req, _ := http.NewRequest(http.MethodGet, "https://api.sla.local"+path, nil)
		cr := canon.Canonicalize(req, nil)
		_, _ = st.Save(context.Background(), &store.Cassette{
			Version: 1, Fingerprint: cr.Fingerprint, Host: "api.sla.local", RouteTemplate: path,
			Source: "recorded", Scrubbed: true, RecordedAt: time.Now().UTC().Format(time.RFC3339),
			Request:  store.RecordedRequest{Method: "GET", Path: path},
			Response: store.RecordedResponse{Status: 200, Body: `{"ok":true}`},
		})
	}
	_ = st.Close()
	dbFiles, _ := filepath.Glob(filepath.Join(dir, "index.db*"))
	for _, f := range dbFiles {
		_ = os.Remove(f)
	}

	rebuildStart := time.Now()
	rebuilt, err := store.Open(store.Options{Dir: dir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("rebuild store.Open: %v", err)
	}
	rebuildDur := time.Since(rebuildStart)
	_ = rebuilt.Close()
	t.Logf("SQLite rebuild (1,000 YAML cassettes)=%v", rebuildDur)
	if rebuildDur >= 500*time.Millisecond {
		t.Fatalf("SQLite 1,000-cassette rebuild took %v (target < 500ms)", rebuildDur)
	}
}
