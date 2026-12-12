package e2e

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Rahul-8283/mockforge/doctor"
)

func buildMockForgeBinary(t *testing.T) string {
	t.Helper()
	binName := "mockforge"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(t.TempDir(), binName)
	cmd := exec.Command("go", "build", "-o", binPath, "../../cmd/mockforge")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build mockforge binary failed: %v\n%s", err, string(out))
	}
	return binPath
}

func TestE2E_TLS01_InitReInitAndDoctorLifecycle(t *testing.T) {
	bin := buildMockForgeBinary(t)
	workDir := t.TempDir()
	caDir := filepath.Join(workDir, "ca")
	storeDir := filepath.Join(workDir, ".mockforge")

	runCLI := func(args ...string) (string, string, int) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = workDir
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if err == nil {
			return stdout.String(), stderr.String(), 0
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			return stdout.String(), stderr.String(), exitErr.ExitCode()
		}
		t.Fatalf("exec %v failed: %v\nstdout:\n%s\nstderr:\n%s", args, err, stdout.String(), stderr.String())
		return "", "", 1
	}

	// 1. Initial `mockforge init` creates ECDSA P-256 Root CA + ca-bundle.pem.
	out, errOut, code := runCLI("init", "--config-dir", caDir)
	if code != 0 {
		t.Fatalf("mockforge init failed (code=%d):\n%s\n%s", code, out, errOut)
	}

	certPath := filepath.Join(caDir, "ca.crt")
	keyPath := filepath.Join(caDir, "ca.key")
	bundlePath := filepath.Join(caDir, "ca-bundle.pem")
	for _, p := range []string{certPath, keyPath, bundlePath} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected %s after init: %v", p, err)
		}
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(keyPath)
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected ca.key mode 0600, got %o", info.Mode().Perm())
		}
	}

	origCert, _ := os.ReadFile(certPath)
	origKey, _ := os.ReadFile(keyPath)
	block, _ := pem.Decode(origCert)
	if block == nil {
		t.Fatal("failed to decode ca.crt PEM")
	}
	parsedCert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	ecPub, ok := parsedCert.PublicKey.(*ecdsa.PublicKey)
	if !ok || ecPub.Curve != elliptic.P256() || !parsedCert.IsCA {
		t.Fatalf("expected ECDSA P-256 CA cert, got %T curve=%v IsCA=%v", parsedCert.PublicKey, ecPub, parsedCert.IsCA)
	}

	// 2. Repeat `mockforge init` preserves existing keys.
	out, errOut, code = runCLI("init", "--config-dir", caDir)
	if code != 0 {
		t.Fatalf("repeat mockforge init failed (code=%d):\n%s\n%s", code, out, errOut)
	}
	repeatCert, _ := os.ReadFile(certPath)
	repeatKey, _ := os.ReadFile(keyPath)
	if !bytes.Equal(origCert, repeatCert) || !bytes.Equal(origKey, repeatKey) {
		t.Fatal("repeat init unexpectedly rotated existing Root CA")
	}

	// 3. `mockforge init --force` rotates keys and refreshes bundle.
	out, errOut, code = runCLI("init", "--force", "--config-dir", caDir)
	if code != 0 {
		t.Fatalf("mockforge init --force failed (code=%d):\n%s\n%s", code, out, errOut)
	}
	rotatedCert, _ := os.ReadFile(certPath)
	rotatedKey, _ := os.ReadFile(keyPath)
	if bytes.Equal(origCert, rotatedCert) || bytes.Equal(origKey, rotatedKey) {
		t.Fatal("init --force did not rotate Root CA cert/key")
	}

	// 4. `mockforge doctor --json` passes DOC-01..DOC-11 cleanly.
	cfgPath := filepath.Join(workDir, "mockforge.yaml")
	cfgYAML := fmt.Sprintf("version: 1\nmode: replay\nproxy:\n  listen: 127.0.0.1:0\nstorage:\n  dir: %s\n  format: yaml\n", storeDir)
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatalf("write mockforge.yaml: %v", err)
	}

	docOut, docErr, code := runCLI("doctor", "--config", cfgPath, "--config-dir", caDir, "--json")
	if code != 0 {
		t.Fatalf("expected healthy doctor exit 0, got %d:\n%s\n%s", code, docOut, docErr)
	}
	var rep doctor.Report
	if err := json.Unmarshal([]byte(docOut), &rep); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v\n%s", err, docOut)
	}
	if !rep.Healthy || len(rep.Checks) < 11 {
		t.Fatalf("expected healthy report with 11 DOC checks, got healthy=%v len=%d", rep.Healthy, len(rep.Checks))
	}

	// 5. Break CA, key permissions (on Unix), and bind port -> verify exact doctor failures.
	occupiedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen occupied port: %v", err)
	}
	defer occupiedLn.Close()

	busyCfgYAML := fmt.Sprintf("version: 1\nmode: replay\nproxy:\n  listen: %s\nstorage:\n  dir: %s\n  format: yaml\n", occupiedLn.Addr().String(), storeDir)
	if err := os.WriteFile(cfgPath, []byte(busyCfgYAML), 0o600); err != nil {
		t.Fatalf("write busy mockforge.yaml: %v", err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(keyPath, 0o644)
	}
	_ = os.Remove(certPath)

	failOut, _, failCode := runCLI("doctor", "--config", cfgPath, "--config-dir", caDir, "--json")
	if failCode == 0 {
		t.Fatalf("expected non-zero doctor exit on broken CA/port, got 0:\n%s", failOut)
	}
	var failRep doctor.Report
	if err := json.Unmarshal([]byte(failOut), &failRep); err != nil {
		t.Fatalf("unmarshal failed doctor JSON: %v\n%s", err, failOut)
	}
	statusByID := make(map[string]doctor.Status)
	for _, c := range failRep.Checks {
		statusByID[c.ID] = c.Status
	}
	if statusByID["DOC-01"] != doctor.StatusFail || statusByID["DOC-05"] != doctor.StatusFail {
		t.Fatalf("expected DOC-01 and DOC-05 FAIL, got %+v", statusByID)
	}
	if runtime.GOOS != "windows" && statusByID["DOC-02"] != doctor.StatusFail {
		t.Fatalf("expected DOC-02 FAIL on loose permissions, got %+v", statusByID)
	}
}
