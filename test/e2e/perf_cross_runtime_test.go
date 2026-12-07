package e2e

import (
	"bytes"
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
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/app"
	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/store"
)

func TestSmoke_CrossRuntimeRecordThenOfflineReplay(t *testing.T) {
	nodeBin, nodeErr := exec.LookPath("node")
	curlBin, curlErr := exec.LookPath("curl")
	pyBin, pyErr := exec.LookPath("python3")

	if nodeErr != nil && curlErr != nil && pyErr != nil {
		t.Skip("none of node, curl, or python3 are installed")
	}

	var upstreamHits atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"ok":true,"runtime":%q}`, strings.TrimPrefix(r.URL.Path, "/v1/"))
	}))

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)
	upPool := x509.NewCertPool()
	upPool.AddCert(upstream.Certificate())

	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: caDir}); err != nil {
		upstream.Close()
		t.Fatalf("EnsureRootCA failed: %v", err)
	}
	storageDir := t.TempDir()

	runRuntime := func(t *testing.T, mode config.Mode, name string, args []string) string {
		t.Helper()
		cfg := config.Default()
		cfg.Mode = mode
		cfg.Proxy.Listen = "127.0.0.1:0"
		cfg.Proxy.Allowlist = []string{upHost}
		cfg.Storage.Dir = storageDir

		var stdout, stderr, logs bytes.Buffer
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		var upTLS *tls.Config
		if mode == config.ModeRecord {
			upTLS = &tls.Config{RootCAs: upPool}
		}

		code, err := app.RunWrap(ctx, app.WrapOptions{
			Config:              cfg,
			ConfigDir:           caDir,
			ChildArgs:           args,
			NoTUI:               true,
			LogLevel:            "info",
			Stdout:              &stdout,
			Stderr:              &stderr,
			LogWriter:           &logs,
			UpstreamTLSConfig:   upTLS,
			SkipLoopbackNoProxy: true,
		})
		if err != nil || code != 0 {
			t.Fatalf("%s (%s) failed: code=%d err=%v\nstdout=%s\nstderr=%s\nlogs=%s",
				name, mode, code, err, stdout.String(), stderr.String(), logs.String())
		}
		return strings.TrimSpace(stdout.String())
	}

	type runtimeSpec struct {
		name string
		args []string
	}
	var runtimes []runtimeSpec

	if nodeErr == nil {
		script := fmt.Sprintf(`fetch(%q + "/v1/node").then(r => r.text()).then(t => process.stdout.write(t)).catch(e => { console.error(e); process.exit(1); });`, upstream.URL)
		runtimes = append(runtimes, runtimeSpec{
			name: "nodejs",
			args: []string{nodeBin, "-e", script},
		})
	}
	if pyErr == nil && exec.Command(pyBin, "--version").Run() == nil {
		hasRequests := exec.Command(pyBin, "-c", "import requests").Run() == nil
		if hasRequests {
			script := fmt.Sprintf(`import requests; r = requests.get(%q + "/v1/python", timeout=5); r.raise_for_status(); print(r.text, end="")`, upstream.URL)
			runtimes = append(runtimes, runtimeSpec{
				name: "python-requests",
				args: []string{pyBin, "-c", script},
			})
		} else {
			script := fmt.Sprintf(`import urllib.request; print(urllib.request.urlopen(%q + "/v1/python", timeout=5).read().decode(), end="")`, upstream.URL)
			runtimes = append(runtimes, runtimeSpec{
				name: "python-urllib",
				args: []string{pyBin, "-c", script},
			})
		}
	}
	if curlErr == nil {
		bundlePath := filepath.Join(caDir, "ca-bundle.pem")
		runtimes = append(runtimes, runtimeSpec{
			name: "curl",
			args: []string{curlBin, "-fsS", "--cacert", bundlePath, upstream.URL + "/v1/curl"},
		})
	}

	recordedOutputs := make(map[string]string, len(runtimes))
	for _, rt := range runtimes {
		recordedOutputs[rt.name] = runRuntime(t, config.ModeRecord, rt.name, rt.args)
	}

	// Shut down upstream completely before offline replay!
	upstream.Close()

	for _, rt := range runtimes {
		replayed := runRuntime(t, config.ModeReplay, rt.name, rt.args)
		if replayed != recordedOutputs[rt.name] {
			t.Errorf("%s replay mismatch: got %q, want %q", rt.name, replayed, recordedOutputs[rt.name])
		}
	}
}

func TestPerf_ReplayLatencyP95Under2ms(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"perf_1","ok":true}`)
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
	recCli := newPipelineTestClient(recURL, clientPool, true)
	resp, err := recCli.Get(upstream.URL + "/v1/perf")
	if err != nil {
		recCli.CloseIdleConnections()
		stopRec()
		upstream.Close()
		t.Fatalf("seed record failed: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	recCli.CloseIdleConnections()
	stopRec()
	upstream.Close()

	repURL, stopRep := startRecordReplayE2EProxy(t, minter, upHost, nil, nil, proxy.PipelineOptions{
		Mode:          config.ModeReplay,
		Canonicalizer: canon,
		Scrubber:      scrubber,
		Store:         st,
	})
	defer stopRep()

	for _, useH2 := range []bool{false, true} {
		label := "http11"
		if useH2 {
			label = "http2"
		}
		t.Run(label, func(t *testing.T) {
			cli := newPipelineTestClient(repURL, clientPool, useH2)
			defer cli.CloseIdleConnections()

			// Warm up connection & leaf cert cache.
			for i := 0; i < 5; i++ {
				r, err := cli.Get(upstream.URL + "/v1/perf")
				if err != nil {
					t.Fatalf("warmup failed: %v", err)
				}
				_, _ = io.ReadAll(r.Body)
				_ = r.Body.Close()
			}

			const n = 1000
			latencies := make([]time.Duration, n)
			for i := 0; i < n; i++ {
				t0 := time.Now()
				r, err := cli.Get(upstream.URL + "/v1/perf")
				if err != nil {
					t.Fatalf("replay iter %d failed: %v", i, err)
				}
				_, _ = io.ReadAll(r.Body)
				_ = r.Body.Close()
				latencies[i] = time.Since(t0)
			}

			slices.Sort(latencies)
			p50 := latencies[n*50/100]
			p95 := latencies[n*95/100]
			t.Logf("%s cached replay over %d requests: P50=%v P95=%v (race=%v)", label, n, p50, p95, raceDetectorEnabled)
			if !raceDetectorEnabled && os.Getenv("CI") == "" && p95 >= 2*time.Millisecond {
				t.Errorf("%s P95 replay latency %v exceeded 2ms target", label, p95)
			}
		})
	}
}

func BenchmarkReplayLatency(b *testing.B) {
	res, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: b.TempDir()})
	if err != nil {
		b.Fatalf("EnsureRootCA failed: %v", err)
	}
	minter, err := ca.NewLeafMinter(res.CA, ca.LeafMinterOptions{})
	if err != nil {
		b.Fatalf("NewLeafMinter failed: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(res.CA.Cert)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"bench_1","ok":true}`)
	}))
	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)
	upPool := x509.NewCertPool()
	upPool.AddCert(upstream.Certificate())

	st, err := store.Open(store.Options{Dir: b.TempDir(), Format: store.FormatYAML})
	if err != nil {
		upstream.Close()
		b.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	canon := matcher.NewCanonicalizer(matcher.Options{})
	scrubber := redact.New()

	recSrv, err := proxy.NewServer(proxy.Options{
		ListenAddr:        "127.0.0.1:0",
		Allowlist:         []string{upHost},
		CertManager:       minter,
		UpstreamTLSConfig: &tls.Config{RootCAs: upPool},
		Interceptor: proxy.NewRecordReplayInterceptor(proxy.PipelineOptions{
			Mode:          config.ModeRecord,
			Canonicalizer: canon,
			Scrubber:      scrubber,
			Store:         st,
		}),
	})
	if err != nil {
		b.Fatalf("NewServer failed: %v", err)
	}
	recAddr, _ := recSrv.Listen()
	recCtx, recCancel := context.WithCancel(context.Background())
	go func() { _ = recSrv.Serve(recCtx) }()
	recURL, _ := url.Parse("http://" + recAddr.String())
	recCli := newPipelineTestClient(recURL, pool, true)
	r, err := recCli.Get(upstream.URL + "/v1/bench")
	if err != nil {
		b.Fatalf("seed record failed: %v", err)
	}
	_, _ = io.ReadAll(r.Body)
	_ = r.Body.Close()
	recCli.CloseIdleConnections()
	recCancel()
	_ = recSrv.Shutdown(context.Background())
	upstream.Close()

	repSrv, err := proxy.NewServer(proxy.Options{
		ListenAddr:  "127.0.0.1:0",
		Allowlist:   []string{upHost},
		CertManager: minter,
		Interceptor: proxy.NewRecordReplayInterceptor(proxy.PipelineOptions{
			Mode:          config.ModeReplay,
			Canonicalizer: canon,
			Scrubber:      scrubber,
			Store:         st,
		}),
	})
	if err != nil {
		b.Fatalf("NewServer replay failed: %v", err)
	}
	repAddr, _ := repSrv.Listen()
	repCtx, repCancel := context.WithCancel(context.Background())
	go func() { _ = repSrv.Serve(repCtx) }()
	defer func() {
		repCancel()
		_ = repSrv.Shutdown(context.Background())
	}()

	repURL, _ := url.Parse("http://" + repAddr.String())
	cli := newPipelineTestClient(repURL, pool, true)
	defer cli.CloseIdleConnections()

	// Warmup.
	wResp, err := cli.Get(upstream.URL + "/v1/bench")
	if err != nil {
		b.Fatalf("warmup failed: %v", err)
	}
	_, _ = io.ReadAll(wResp.Body)
	_ = wResp.Body.Close()

	b.ResetTimer()
	for b.Loop() {
		resp, err := cli.Get(upstream.URL + "/v1/bench")
		if err != nil {
			b.Fatalf("bench replay failed: %v", err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}

func TestE2E_ConcurrentMixedRecordReplayAndSSEStress(t *testing.T) {
	_, minter, clientPool := newE2ECA(t)

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/sse") {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			for i := 0; i < 3; i++ {
				_, _ = fmt.Fprintf(w, "data: {\"i\":%d}\n\n", i)
				flusher.Flush()
				time.Sleep(5 * time.Millisecond)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"path":%q,"ok":true}`, r.URL.Path)
	}))
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	proxyURL, stopProxy := startRecordReplayE2EProxy(t, minter, upHost, upstream.Certificate(), nil, proxy.PipelineOptions{
		Mode:          config.ModeAuto,
		FastStream:    true,
		Canonicalizer: matcher.NewCanonicalizer(matcher.Options{}),
		Scrubber:      redact.New(),
		Store:         st,
	})
	defer stopProxy()

	cli := newPipelineTestClient(proxyURL, clientPool, true)
	defer cli.CloseIdleConnections()

	const workers = 16
	const iters = 4
	var wg sync.WaitGroup
	errs := make(chan error, workers*iters)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				path := fmt.Sprintf("/v1/item/%d", id%4)
				if id%3 == 0 {
					path = fmt.Sprintf("/v1/sse/%d", id%2)
				}
				resp, err := cli.Get(upstream.URL + path)
				if err != nil {
					errs <- err
					return
				}
				_, _ = io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					errs <- fmt.Errorf("status %d for %s", resp.StatusCode, path)
					return
				}
			}
		}(w)
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent mixed workload error: %v", err)
	}
}
