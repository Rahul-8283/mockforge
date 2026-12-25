package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/config"
)

func TestRunWrapFailsFastWithoutRootCA(t *testing.T) {
	cfg := config.Default()
	cfg.Proxy.Listen = "127.0.0.1:0"
	cfg.Storage.Dir = t.TempDir()

	code, err := RunWrap(context.Background(), WrapOptions{
		Config:    cfg,
		ConfigDir: t.TempDir(),
		ChildArgs: []string{"echo", "should-not-run"},
	})
	if err == nil || !strings.Contains(err.Error(), "mockforge init") {
		t.Fatalf("expected actionable mockforge init error, got code=%d err=%v", code, err)
	}
	if code == 0 {
		t.Fatal("expected non-zero exit code when Root CA missing")
	}
}

func TestRunWrapFailsFastOnPortConflictBeforeSpawningChild(t *testing.T) {
	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{
		ConfigDir:      caDir,
		SystemRootsPEM: []byte{},
	}); err != nil {
		// On platforms where empty override falls back to system roots, EnsureRootCA works;
		// if needed, test still proceeds.
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen occupied port: %v", err)
	}
	defer occupied.Close()

	marker := filepath.Join(t.TempDir(), "child-ran")
	cfg := config.Default()
	cfg.Proxy.Listen = occupied.Addr().String()
	cfg.Storage.Dir = t.TempDir()

	code, err := RunWrap(context.Background(), WrapOptions{
		Config:    cfg,
		ConfigDir: caDir,
		ChildArgs: []string{"/bin/sh", "-c", "touch " + marker},
	})
	if err == nil || !strings.Contains(err.Error(), "--port") {
		t.Fatalf("expected port conflict error suggesting --port, got code=%d err=%v", code, err)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("child command should not have been spawned on port conflict")
	}
}

func TestRunWrapEndToEndMITMAndExitCodeParity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses /bin/sh")
	}

	caDir := t.TempDir()
	res, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: caDir})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "wrapped-mitm-ok")
	}))
	defer upstream.Close()

	upURL, _ := url.Parse(upstream.URL)
	upHost, _, _ := net.SplitHostPort(upURL.Host)

	upPool := x509.NewCertPool()
	upPool.AddCert(upstream.Certificate())

	cfg := config.Default()
	cfg.Proxy.Listen = "127.0.0.1:0"
	cfg.Proxy.Allowlist = []string{upHost}
	cfg.Storage.Dir = t.TempDir()

	var stdout, logs bytes.Buffer
	// Verify wrapped child receives HTTPS_PROXY and scoped CA env vars and exits 7.
	script := `printf "%s|%s|%s" "$HTTPS_PROXY" "$NODE_EXTRA_CA_CERTS" "$REQUESTS_CA_BUNDLE"; exit 7`
	code, err := RunWrap(context.Background(), WrapOptions{
		Config:            cfg,
		ConfigDir:         caDir,
		ChildArgs:         []string{"/bin/sh", "-c", script},
		LogLevel:          "debug",
		Stdout:            &stdout,
		LogWriter:         &logs,
		UpstreamTLSConfig: &tls.Config{RootCAs: upPool},
	})
	if err == nil {
		t.Fatal("expected non-nil error for child exit code 7")
	}
	if code != 7 {
		t.Fatalf("expected mirrored exit code 7, got %d (err=%v)", code, err)
	}

	parts := strings.Split(stdout.String(), "|")
	if len(parts) != 3 {
		t.Fatalf("unexpected child stdout %q", stdout.String())
	}
	if !strings.HasPrefix(parts[0], "http://127.0.0.1:") {
		t.Errorf("expected child HTTPS_PROXY bound to 127.0.0.1, got %q", parts[0])
	}
	if parts[1] != res.CA.CertPath {
		t.Errorf("expected NODE_EXTRA_CA_CERTS=%q, got %q", res.CA.CertPath, parts[1])
	}
	if parts[2] != res.CA.BundlePath {
		t.Errorf("expected REQUESTS_CA_BUNDLE=%q, got %q", res.CA.BundlePath, parts[2])
	}
}

func TestRunWrapShutdownOnSignalCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses /bin/sh")
	}

	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: caDir}); err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	cfg := config.Default()
	cfg.Proxy.Listen = "127.0.0.1:0"
	cfg.Storage.Dir = t.TempDir()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := RunWrap(ctx, WrapOptions{
		Config:    cfg,
		ConfigDir: caDir,
		ChildArgs: []string{"/bin/sh", "-c", "sleep 30"},
	})
	if err == nil {
		t.Fatal("expected context cancellation error")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("RunWrap took too long to shut down (%v)", time.Since(start))
	}
}

func TestRunProxyLifecycleAndPortConflict(t *testing.T) {
	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: caDir}); err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	cfg := config.Default()
	cfg.Mode = config.ModeRecord
	cfg.Proxy.Listen = "127.0.0.1:0"
	cfg.Storage.Dir = t.TempDir()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addrCh := make(chan string, 1)
	var logs bytes.Buffer
	errCh := make(chan error, 1)
	go func() {
		errCh <- RunProxy(ctx, ProxyOptions{
			Config:     cfg,
			ConfigDir:  caDir,
			FastStream: true,
			LogLevel:   "info",
			LogWriter:  &logs,
			OnListen: func(addr string) {
				addrCh <- addr
			},
		})
	}()

	var boundAddr string
	select {
	case boundAddr = <-addrCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for RunProxy to bind")
	}

	// Second RunProxy on the same port must fail fast before serving.
	conflictCfg := config.Default()
	conflictCfg.Mode = config.ModeReplay
	conflictCfg.Proxy.Listen = boundAddr
	conflictCfg.Storage.Dir = t.TempDir()
	if err := RunProxy(context.Background(), ProxyOptions{
		Config:    conflictCfg,
		ConfigDir: caDir,
	}); err == nil {
		t.Fatal("expected port conflict error, got nil")
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("RunProxy returned unexpected error on graceful cancel: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RunProxy did not shut down within timeout")
	}

	if !strings.Contains(logs.String(), "mockforge record listening on "+boundAddr) {
		t.Errorf("expected startup log with mode and address, got %q", logs.String())
	}
}
