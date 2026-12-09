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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/store"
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

	storageDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "mockforge.yaml")
	cfgContent := "version: 1\nmode: auto\nproxy:\n  listen: 127.0.0.1:0\nstorage:\n  dir: " + storageDir + "\n"
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o600); err != nil {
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

func TestDoctorSQLiteIndexAndCassetteHygiene(t *testing.T) {
	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{
		ConfigDir:      caDir,
		SystemRootsPEM: fixtureRootsPEM(t, 12),
	}); err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	storageDir := t.TempDir()
	st, err := store.Open(store.Options{Dir: storageDir, Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	if _, err := st.Save(t.Context(), &store.Cassette{
		Version:       1,
		Fingerprint:   "abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890",
		Host:          "api.openai.com",
		RouteTemplate: "/v1/chat/completions",
		Source:        "recorded",
		Scrubbed:      true,
		RecordedAt:    time.Now().UTC().Format(time.RFC3339),
		Request: store.RecordedRequest{
			Method: "POST",
			Path:   "/v1/chat/completions",
			Body:   `{"model":"gpt-4o-mini"}`,
		},
		Response: store.RecordedResponse{
			Status: 200,
			Body:   `{"ok":true}`,
		},
	}); err != nil {
		t.Fatalf("st.Save failed: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("st.Close failed: %v", err)
	}

	cfgPath := filepath.Join(t.TempDir(), "mockforge.yaml")
	cfgYAML := "version: 1\nmode: auto\nproxy:\n  listen: 127.0.0.1:0\nstorage:\n  dir: " + storageDir + "\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cleanRep := Run(Options{
		ConfigPath:     cfgPath,
		ExplicitConfig: true,
		ConfigDir:      caDir,
		LookupEnv:      func(string) (string, bool) { return "", false },
		GOOS:           "windows",
	})
	if c := findCheck(t, cleanRep, "DOC-08"); c.Status != StatusPass {
		t.Errorf("expected DOC-08 PASS, got %s (%s)", c.Status, c.Message)
	}
	if c := findCheck(t, cleanRep, "DOC-09"); c.Status != StatusPass {
		t.Errorf("expected DOC-09 PASS, got %s (%s)", c.Status, c.Message)
	}

	// Corrupt index.db and write an unredacted cassette fixture.
	if err := os.WriteFile(filepath.Join(storageDir, "index.db"), []byte("not-a-sqlite-db"), 0o600); err != nil {
		t.Fatalf("corrupt index.db: %v", err)
	}
	badCassette := filepath.Join(storageDir, "cassettes", "api.openai.com", "bad.yaml")
	badYAML := "version: 1\nfingerprint: fp_bad\nhost: api.openai.com\nroute_template: /v1/chat/completions\nscrubbed: false\nrequest:\n  method: POST\n  path: /v1/chat/completions\nresponse:\n  status: 200\n  body: ok\n"
	if err := os.WriteFile(badCassette, []byte(badYAML), 0o600); err != nil {
		t.Fatalf("write bad cassette: %v", err)
	}

	dirtyRep := Run(Options{
		ConfigPath:     cfgPath,
		ExplicitConfig: true,
		ConfigDir:      caDir,
		LookupEnv:      func(string) (string, bool) { return "", false },
		GOOS:           "windows",
	})
	if c := findCheck(t, dirtyRep, "DOC-08"); c.Status != StatusFail {
		t.Errorf("expected DOC-08 FAIL on corrupted index.db, got %s (%s)", c.Status, c.Message)
	}
	if c := findCheck(t, dirtyRep, "DOC-09"); c.Status != StatusWarn {
		t.Errorf("expected DOC-09 WARN on unredacted cassette, got %s (%s)", c.Status, c.Message)
	}
}

func TestDoctorDOC10WebhookAndChaosReadiness(t *testing.T) {
	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{
		ConfigDir:      caDir,
		SystemRootsPEM: fixtureRootsPEM(t, 12),
	}); err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	// 1. Valid webhook URL + empty referenced secret -> WARN
	warnCfgPath := filepath.Join(t.TempDir(), "warn.yaml")
	warnYAML := `version: 1
mode: replay
proxy:
  listen: 127.0.0.1:0
storage:
  dir: ` + t.TempDir() + `
webhooks:
  target_base_url: http://localhost:3000
  secrets:
    razorpay: ${MISSING_RZP_SECRET}
  rules:
    - event: payment.captured
      provider: razorpay
      path: /webhooks/razorpay
`
	if err := os.WriteFile(warnCfgPath, []byte(warnYAML), 0o600); err != nil {
		t.Fatalf("write warn config: %v", err)
	}
	warnRep := Run(Options{
		ConfigPath:     warnCfgPath,
		ExplicitConfig: true,
		ConfigDir:      caDir,
		LookupEnv:      func(string) (string, bool) { return "", false },
		GOOS:           "windows",
	})
	if c := findCheck(t, warnRep, "DOC-10"); c.Status != StatusWarn {
		t.Errorf("expected DOC-10 WARN on empty webhook secret, got %s (%s)", c.Status, c.Message)
	}

	// 2. Malformed webhook URL -> FAIL
	badURLPath := filepath.Join(t.TempDir(), "badurl.yaml")
	badURLYAML := "version: 1\nmode: replay\nproxy:\n  listen: 127.0.0.1:0\nstorage:\n  dir: " + t.TempDir() + "\nwebhooks:\n  target_base_url: ftp://not-http\n"
	if err := os.WriteFile(badURLPath, []byte(badURLYAML), 0o600); err != nil {
		t.Fatalf("write badurl config: %v", err)
	}
	badURLRep := Run(Options{
		ConfigPath:     badURLPath,
		ExplicitConfig: true,
		ConfigDir:      caDir,
		LookupEnv:      func(string) (string, bool) { return "", false },
		GOOS:           "windows",
	})
	if c := findCheck(t, badURLRep, "DOC-10"); c.Status != StatusFail {
		t.Errorf("expected DOC-10 FAIL on invalid webhook URL, got %s (%s)", c.Status, c.Message)
	}

	// 3. Invalid chaos rule fields -> FAIL
	badChaosCfg := config.Default()
	badChaosCfg.Chaos.Rules = []config.ChaosRule{
		{Name: "bad", Enabled: true, Match: "", FailStatus: 999, LatencyMS: -5},
	}
	if c := checkWebhookAndChaosReadiness(badChaosCfg); c.Status != StatusFail {
		t.Errorf("expected DOC-10 FAIL on invalid chaos rule fields, got %s (%s)", c.Status, c.Message)
	}
}

func TestDoctorDOC11AISynthesisReadiness(t *testing.T) {
	caDir := t.TempDir()
	if _, err := ca.EnsureRootCA(ca.EnsureOptions{
		ConfigDir:      caDir,
		SystemRootsPEM: fixtureRootsPEM(t, 12),
	}); err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	cfgPath := filepath.Join(t.TempDir(), "mockforge.yaml")
	enabledYAML := "version: 1\nmode: replay\nproxy:\n  listen: 127.0.0.1:0\nstorage:\n  dir: " + t.TempDir() + "\nsynthesis:\n  enabled: true\n  provider: gemini\n"
	if err := os.WriteFile(cfgPath, []byte(enabledYAML), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	// 1. Missing GEMINI_API_KEY -> FAIL
	repMissing := Run(Options{
		ConfigPath:     cfgPath,
		ExplicitConfig: true,
		ConfigDir:      caDir,
		LookupEnv:      func(string) (string, bool) { return "", false },
		GOOS:           "windows",
	})
	if c := findCheck(t, repMissing, "DOC-11"); c.Status != StatusFail {
		t.Errorf("expected DOC-11 FAIL when GEMINI_API_KEY missing, got %s (%s)", c.Status, c.Message)
	}

	// 2. --check-llm pass and fail against stub server
	pingOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer pingOK.Close()

	repPingOK := Run(Options{
		ConfigPath:     cfgPath,
		ExplicitConfig: true,
		ConfigDir:      caDir,
		LookupEnv:      func(k string) (string, bool) { return "test-key", k == "GEMINI_API_KEY" },
		GOOS:           "windows",
		CheckLLM:       true,
		LLMBaseURL:     pingOK.URL,
	})
	if c := findCheck(t, repPingOK, "DOC-11"); c.Status != StatusPass {
		t.Errorf("expected DOC-11 PASS on reachable LLM stub, got %s (%s)", c.Status, c.Message)
	}

	pingFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer pingFail.Close()

	repPingFail := Run(Options{
		ConfigPath:     cfgPath,
		ExplicitConfig: true,
		ConfigDir:      caDir,
		LookupEnv:      func(k string) (string, bool) { return "bad-key", k == "GEMINI_API_KEY" },
		GOOS:           "windows",
		CheckLLM:       true,
		LLMBaseURL:     pingFail.URL,
	})
	if c := findCheck(t, repPingFail, "DOC-11"); c.Status != StatusFail {
		t.Errorf("expected DOC-11 FAIL on 401 LLM ping, got %s (%s)", c.Status, c.Message)
	}
}
