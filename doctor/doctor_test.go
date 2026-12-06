package doctor

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
)

func fixtureRootsPEM(t *testing.T, count int) []byte {
	t.Helper()
	var buf bytes.Buffer
	for i := range count {
		priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatalf("gen key: %v", err)
		}
		now := time.Now().UTC()
		tmpl := &x509.Certificate{
			SerialNumber:          big.NewInt(int64(i + 100)),
			Subject:               pkix.Name{CommonName: "Fixture Root"},
			NotBefore:             now.Add(-time.Hour),
			NotAfter:              now.Add(24 * time.Hour),
			KeyUsage:              x509.KeyUsageCertSign,
			BasicConstraintsValid: true,
			IsCA:                  true,
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
		if err != nil {
			t.Fatalf("create cert: %v", err)
		}
		_ = pem.Encode(&buf, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	return buf.Bytes()
}

func findCheck(t *testing.T, rep Report, id string) CheckResult {
	t.Helper()
	for _, c := range rep.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("missing check %s in report", id)
	return CheckResult{}
}

func TestDoctorHealthyReport(t *testing.T) {
	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{
		ConfigDir:      caDir,
		SystemRootsPEM: fixtureRootsPEM(t, 12),
	}); err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	cfgPath := filepath.Join(t.TempDir(), "mockforge.yaml")
	if err := os.WriteFile(cfgPath, []byte("version: 1\nmode: auto\nproxy:\n  listen: 127.0.0.1:0\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	rep := Run(Options{
		ConfigPath:     cfgPath,
		ExplicitConfig: true,
		ConfigDir:      caDir,
		LookupEnv:      func(string) (string, bool) { return "", false },
		GOOS:           "windows",
	})

	if !rep.Healthy || rep.Failed != 0 || rep.Warned != 0 {
		t.Fatalf("expected completely healthy report, got %+v", rep)
	}
	for _, c := range rep.Checks {
		if c.Status != StatusPass {
			t.Errorf("expected %s PASS, got %s (%s)", c.ID, c.Status, c.Message)
		}
	}
}

func TestDoctorDetectsFailuresAndWarnings(t *testing.T) {
	caDir := t.TempDir()
	res, err := ca.EnsureRootCA(ca.EnsureOptions{
		ConfigDir:      caDir,
		SystemRootsPEM: fixtureRootsPEM(t, 2), // < 10 system roots -> WARN on DOC-03
	})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(res.CA.KeyPath, 0o644); err != nil {
			t.Fatalf("chmod ca.key: %v", err)
		}
	}

	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen occupied: %v", err)
	}
	defer occupied.Close()

	badCfg := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(badCfg, []byte("version: 99\n"), 0o600); err != nil {
		t.Fatalf("write bad config: %v", err)
	}

	rep := Run(Options{
		ConfigPath:     badCfg,
		ExplicitConfig: true,
		ConfigDir:      caDir,
		LookupEnv: func(k string) (string, bool) {
			if k == "HTTPS_PROXY" {
				return "http://127.0.0.1:8899", true
			}
			return "", false
		},
		GOOS: "darwin",
		Now:  func() time.Time { return res.CA.Cert.NotAfter.Add(-10 * 24 * time.Hour) },
	})

	if rep.Healthy {
		t.Fatal("expected unhealthy report")
	}
	if c := findCheck(t, rep, "DOC-01"); c.Status != StatusWarn {
		t.Errorf("expected DOC-01 WARN for near-expiry CA, got %s", c.Status)
	}
	if runtime.GOOS != "windows" {
		if c := findCheck(t, rep, "DOC-02"); c.Status != StatusFail || !strings.Contains(c.Remediation, "chmod 0600") {
			t.Errorf("expected DOC-02 FAIL with chmod remediation, got %+v", c)
		}
	}
	if c := findCheck(t, rep, "DOC-03"); c.Status != StatusWarn {
		t.Errorf("expected DOC-03 WARN for low system root count, got %s", c.Status)
	}
	if c := findCheck(t, rep, "DOC-04"); c.Status != StatusFail {
		t.Errorf("expected DOC-04 FAIL for invalid config, got %s", c.Status)
	}
	if c := findCheck(t, rep, "DOC-06"); c.Status != StatusWarn {
		t.Errorf("expected DOC-06 WARN for HTTPS_PROXY conflict, got %s", c.Status)
	}
	if c := findCheck(t, rep, "DOC-07"); c.Status != StatusWarn {
		t.Errorf("expected DOC-07 WARN on darwin, got %s", c.Status)
	}

	// Verify occupied port triggers DOC-05 FAIL.
	portCfg := filepath.Join(t.TempDir(), "port.yaml")
	if err := os.WriteFile(portCfg, []byte("version: 1\nmode: auto\nproxy:\n  listen: "+occupied.Addr().String()+"\n"), 0o600); err != nil {
		t.Fatalf("write port config: %v", err)
	}
	portRep := Run(Options{
		ConfigPath:     portCfg,
		ExplicitConfig: true,
		ConfigDir:      t.TempDir(), // missing CA -> DOC-01 FAIL
		LookupEnv:      func(string) (string, bool) { return "", false },
		GOOS:           "windows",
	})
	if c := findCheck(t, portRep, "DOC-01"); c.Status != StatusFail {
		t.Errorf("expected DOC-01 FAIL on missing CA, got %s", c.Status)
	}
	if c := findCheck(t, portRep, "DOC-05"); c.Status != StatusFail || !strings.Contains(c.Remediation, "--port") {
		t.Errorf("expected DOC-05 FAIL suggesting --port, got %+v", c)
	}

	// Verify stale bundle triggers DOC-03 FAIL even when CA is valid.
	staleDir := t.TempDir()
	staleRes, err := ca.EnsureRootCA(ca.EnsureOptions{
		ConfigDir:      staleDir,
		SystemRootsPEM: fixtureRootsPEM(t, 12),
	})
	if err != nil {
		t.Fatalf("EnsureRootCA(staleDir) failed: %v", err)
	}
	if err := os.WriteFile(staleRes.CA.BundlePath, fixtureRootsPEM(t, 12), 0o644); err != nil {
		t.Fatalf("write stale bundle: %v", err)
	}
	staleRep := Run(Options{
		ConfigPath: filepath.Join(t.TempDir(), "missing.yaml"),
		ConfigDir:  staleDir,
		LookupEnv:  func(string) (string, bool) { return "", false },
		GOOS:       "windows",
	})
	if c := findCheck(t, staleRep, "DOC-03"); c.Status != StatusFail {
		t.Errorf("expected DOC-03 FAIL on stale bundle, got %s", c.Status)
	}
	if c := findCheck(t, staleRep, "DOC-04"); c.Status != StatusWarn {
		t.Errorf("expected DOC-04 WARN on missing implicit config, got %s", c.Status)
	}

	// Verify expired CA triggers DOC-01 FAIL.
	expiredRep := Run(Options{
		ConfigPath: filepath.Join(t.TempDir(), "missing.yaml"),
		ConfigDir:  staleDir,
		LookupEnv:  func(string) (string, bool) { return "", false },
		GOOS:       "windows",
		Now:        func() time.Time { return staleRes.CA.Cert.NotAfter.Add(24 * time.Hour) },
	})
	if c := findCheck(t, expiredRep, "DOC-01"); c.Status != StatusFail {
		t.Errorf("expected DOC-01 FAIL on expired CA, got %s", c.Status)
	}
}

func TestFormatTextAndJSON(t *testing.T) {
	rep := Report{
		Checks: []CheckResult{
			{ID: "DOC-01", Target: "Root CA Files", Status: StatusPass, Message: "ok"},
			{ID: "DOC-05", Target: "Proxy Port Bind", Status: StatusFail, Message: "busy", Remediation: "use --port"},
		},
		Passed:  1,
		Failed:  1,
		Healthy: false,
	}

	var textBuf bytes.Buffer
	if err := FormatText(&textBuf, rep); err != nil {
		t.Fatalf("FormatText failed: %v", err)
	}
	if !strings.Contains(textBuf.String(), "[PASS] DOC-01") || !strings.Contains(textBuf.String(), "Fix: use --port") {
		t.Fatalf("unexpected FormatText output:\n%s", textBuf.String())
	}

	var jsonBuf bytes.Buffer
	if err := FormatJSON(&jsonBuf, rep); err != nil {
		t.Fatalf("FormatJSON failed: %v", err)
	}
	var decoded Report
	if err := json.Unmarshal(jsonBuf.Bytes(), &decoded); err != nil {
		t.Fatalf("FormatJSON produced invalid JSON: %v", err)
	}
	if decoded.Failed != 1 || decoded.Healthy {
		t.Fatalf("unexpected decoded JSON report: %+v", decoded)
	}
}
