package e2e

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/app"
	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/config"
)

// startLocalhostTLSServer creates an httptest server with a leaf cert valid for "localhost"
// and returns both the server and its PEM root certificate for inclusion in SystemRootsPEM.
func startLocalhostTLSServer(t *testing.T, handler http.Handler) (*httptest.Server, []byte) {
	t.Helper()

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("gen key: %v", err)
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(9001),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create localhost cert: %v", err)
	}

	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{der},
			PrivateKey:  priv,
		}},
	}
	srv.StartTLS()
	srv.URL = strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)

	rootPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return srv, rootPEM
}

func TestSmoke_WrapNodeJS(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}

	allowSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "node-mitm-ok")
	}))
	defer allowSrv.Close()

	passSrv, passPEM := startLocalhostTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "node-pass-ok")
	}))
	defer passSrv.Close()

	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{
		ConfigDir:      caDir,
		SystemRootsPEM: passPEM,
	}); err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	allowURL, _ := url.Parse(allowSrv.URL)
	allowHost, _, _ := net.SplitHostPort(allowURL.Host)
	upPool := x509.NewCertPool()
	upPool.AddCert(allowSrv.Certificate())

	scriptPath := filepath.Join(t.TempDir(), "smoke.mjs")
	script := fmt.Sprintf(`
import assert from "node:assert/strict";
const r1 = await fetch(%q);
assert.equal(r1.status, 200);
assert.equal(await r1.text(), "node-mitm-ok");
// Passthrough host uses a self-signed test cert (not in NODE_EXTRA_CA_CERTS);
// verify the connection reaches passthrough (TLS fails on upstream cert, not MockForge CA).
await assert.rejects(() => fetch(%q));
console.log("node-ok");
`, allowSrv.URL+"/mitm", passSrv.URL+"/pass")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatalf("write node script: %v", err)
	}

	cfg := config.Default()
	cfg.Proxy.Listen = "127.0.0.1:0"
	cfg.Proxy.Allowlist = []string{allowHost}
	cfg.Storage.Dir = t.TempDir()

	var stdout, stderr, logs bytes.Buffer
	code, err := app.RunWrap(context.Background(), app.WrapOptions{
		Config:              cfg,
		ConfigDir:           caDir,
		ChildArgs:           []string{nodeBin, scriptPath},
		LogLevel:            "debug",
		Stdout:              &stdout,
		Stderr:              &stderr,
		LogWriter:           &logs,
		UpstreamTLSConfig:   &tls.Config{RootCAs: upPool},
		SystemRootsPEM:      passPEM,
		SkipLoopbackNoProxy: true,
	})
	if err != nil || code != 0 {
		t.Fatalf("Node.js wrap failed (code=%d, err=%v)\nstdout:\n%s\nstderr:\n%s\nlogs:\n%s",
			code, err, stdout.String(), stderr.String(), logs.String())
	}
	if !strings.Contains(stdout.String(), "node-ok") {
		t.Fatalf("expected node-ok in stdout, got %q", stdout.String())
	}
	if !strings.Contains(logs.String(), "disposition=FORWARDED") || !strings.Contains(logs.String(), "disposition=PASSTHROUGH") {
		t.Fatalf("expected both FORWARDED and PASSTHROUGH dispositions in logs, got:\n%s", logs.String())
	}
}

func TestSmoke_WrapPython(t *testing.T) {
	pyBin, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}

	allowSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "py-mitm-ok")
	}))
	defer allowSrv.Close()

	passSrv, passPEM := startLocalhostTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "py-pass-ok")
	}))
	defer passSrv.Close()

	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{
		ConfigDir:      caDir,
		SystemRootsPEM: passPEM,
	}); err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	allowURL, _ := url.Parse(allowSrv.URL)
	allowHost, _, _ := net.SplitHostPort(allowURL.Host)
	upPool := x509.NewCertPool()
	upPool.AddCert(allowSrv.Certificate())

	scriptPath := filepath.Join(t.TempDir(), "smoke.py")
	script := fmt.Sprintf(`
import urllib.request
with urllib.request.urlopen(%q) as r1:
    assert r1.read().decode() == "py-mitm-ok"
with urllib.request.urlopen(%q) as r2:
    assert r2.read().decode() == "py-pass-ok"
try:
    import requests
    assert requests.get(%q).text == "py-mitm-ok"
    assert requests.get(%q).text == "py-pass-ok"
except ImportError:
    pass
try:
    import httpx
    assert httpx.get(%q).text == "py-mitm-ok"
    assert httpx.get(%q).text == "py-pass-ok"
except ImportError:
    pass
print("python-ok")
`, allowSrv.URL, passSrv.URL, allowSrv.URL, passSrv.URL, allowSrv.URL, passSrv.URL)
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatalf("write python script: %v", err)
	}

	cfg := config.Default()
	cfg.Proxy.Listen = "127.0.0.1:0"
	cfg.Proxy.Allowlist = []string{allowHost}
	cfg.Storage.Dir = t.TempDir()

	var stdout, stderr, logs bytes.Buffer
	code, err := app.RunWrap(context.Background(), app.WrapOptions{
		Config:              cfg,
		ConfigDir:           caDir,
		ChildArgs:           []string{pyBin, scriptPath},
		LogLevel:            "debug",
		Stdout:              &stdout,
		Stderr:              &stderr,
		LogWriter:           &logs,
		UpstreamTLSConfig:   &tls.Config{RootCAs: upPool},
		SystemRootsPEM:      passPEM,
		SkipLoopbackNoProxy: true,
	})
	if err != nil || code != 0 {
		t.Fatalf("Python wrap failed (code=%d, err=%v)\nstdout:\n%s\nstderr:\n%s\nlogs:\n%s",
			code, err, stdout.String(), stderr.String(), logs.String())
	}
	if !strings.Contains(stdout.String(), "python-ok") {
		t.Fatalf("expected python-ok in stdout, got %q", stdout.String())
	}
	if !strings.Contains(logs.String(), "disposition=FORWARDED") || !strings.Contains(logs.String(), "disposition=PASSTHROUGH") {
		t.Fatalf("expected both FORWARDED and PASSTHROUGH in logs, got:\n%s", logs.String())
	}
}

func TestSmoke_WrapCurlSSE(t *testing.T) {
	curlBin, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl not installed")
	}

	allowSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sse" {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprint(w, "data: one\n\ndata: two\n\n")
			flusher.Flush()
			return
		}
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "curl:%s:%s", r.Method, string(body))
	}))
	defer allowSrv.Close()

	caDir := t.TempDir()
	res, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: caDir})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	allowURL, _ := url.Parse(allowSrv.URL)
	allowHost, _, _ := net.SplitHostPort(allowURL.Host)
	upPool := x509.NewCertPool()
	upPool.AddCert(allowSrv.Certificate())

	cfg := config.Default()
	cfg.Proxy.Listen = "127.0.0.1:0"
	cfg.Proxy.Allowlist = []string{allowHost}
	cfg.Storage.Dir = t.TempDir()

	var stdout, stderr, logs bytes.Buffer
	// Pass --cacert explicitly to handle macOS SecureTransport curl builds while routing via HTTPS_PROXY.
	code, err := app.RunWrap(context.Background(), app.WrapOptions{
		Config:              cfg,
		ConfigDir:           caDir,
		ChildArgs:           []string{curlBin, "-sS", "-N", "--cacert", res.CA.BundlePath, allowSrv.URL + "/sse"},
		LogLevel:            "debug",
		Stdout:              &stdout,
		Stderr:              &stderr,
		LogWriter:           &logs,
		UpstreamTLSConfig:   &tls.Config{RootCAs: upPool},
		SkipLoopbackNoProxy: true,
	})
	if err != nil || code != 0 {
		t.Fatalf("curl wrap failed (code=%d, err=%v)\nstdout:\n%s\nstderr:\n%s\nlogs:\n%s",
			code, err, stdout.String(), stderr.String(), logs.String())
	}
	if !strings.Contains(stdout.String(), "data: one") || !strings.Contains(stdout.String(), "data: two") {
		t.Fatalf("expected SSE chunks in curl output, got %q", stdout.String())
	}
	if !strings.Contains(logs.String(), "disposition=FORWARDED") {
		t.Fatalf("expected FORWARDED log for curl, got:\n%s", logs.String())
	}
}

func TestSmoke_WrapSignalCleanupFreesProxyPort(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell sub-worker cleanup test uses /bin/sh")
	}

	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{ConfigDir: caDir}); err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	// Pick a free concrete port so we can verify it is released cleanly after shutdown.
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe port: %v", err)
	}
	portAddr := probe.Addr().String()
	_ = probe.Close()

	cfg := config.Default()
	cfg.Proxy.Listen = portAddr
	cfg.Storage.Dir = t.TempDir()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	// Spawn a shell that spawns a sub-worker (sleep 30) and waits.
	_, err = app.RunWrap(ctx, app.WrapOptions{
		Config:    cfg,
		ConfigDir: caDir,
		ChildArgs: []string{"/bin/sh", "-c", "sleep 30 & wait"},
	})
	if err == nil {
		t.Fatal("expected cancellation error")
	}

	// Proxy port must be immediately free to re-bind after RunWrap returns.
	rebind, err := net.Listen("tcp", portAddr)
	if err != nil {
		t.Fatalf("expected proxy port %s to be free after wrap exit, got: %v", portAddr, err)
	}
	_ = rebind.Close()
}
