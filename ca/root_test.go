package ca

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestResolveConfigDirPriority(t *testing.T) {
	t.Setenv("MOCKFORGE_CONFIG_DIR", "/tmp/from-env")

	got, err := ResolveConfigDir("/tmp/from-flag")
	if err != nil {
		t.Fatalf("ResolveConfigDir(flag) failed: %v", err)
	}
	if got != filepath.Clean("/tmp/from-flag") {
		t.Errorf("expected flag override /tmp/from-flag, got %q", got)
	}

	got, err = ResolveConfigDir("")
	if err != nil {
		t.Fatalf("ResolveConfigDir(env) failed: %v", err)
	}
	if got != filepath.Clean("/tmp/from-env") {
		t.Errorf("expected env override /tmp/from-env, got %q", got)
	}

	t.Setenv("MOCKFORGE_CONFIG_DIR", "")
	got, err = ResolveConfigDir("")
	if err != nil {
		t.Fatalf("ResolveConfigDir(default) failed: %v", err)
	}
	if !strings.HasSuffix(got, filepath.Join("mockforge")) {
		t.Errorf("expected path ending in mockforge, got %q", got)
	}
}

func TestEnsureRootCAAndX509Profile(t *testing.T) {
	dir := t.TempDir()
	res, err := EnsureRootCA(EnsureOptions{ConfigDir: dir})
	if err != nil {
		t.Fatalf("EnsureRootCA(fresh) failed: %v", err)
	}
	if !res.Created || res.Regenerated || !res.BundleRefreshed {
		t.Fatalf("unexpected InitResult flags: %+v", res)
	}
	if res.SystemRootCount == 0 {
		t.Error("expected at least 1 system root certificate in merged bundle")
	}

	cert := res.CA.Cert
	if cert.Subject.CommonName != "MockForge Local Root CA" {
		t.Errorf("unexpected CN %q", cert.Subject.CommonName)
	}
	if len(cert.Subject.Organization) != 1 || cert.Subject.Organization[0] != "MockForge Dev" {
		t.Errorf("unexpected Organization %v", cert.Subject.Organization)
	}
	if cert.SignatureAlgorithm != x509.ECDSAWithSHA256 {
		t.Errorf("expected ECDSAWithSHA256, got %v", cert.SignatureAlgorithm)
	}
	if !cert.IsCA || !cert.BasicConstraintsValid || !cert.MaxPathLenZero {
		t.Errorf("expected strict CA constraints, got IsCA=%v Basic=%v MaxPathLenZero=%v",
			cert.IsCA, cert.BasicConstraintsValid, cert.MaxPathLenZero)
	}
	if cert.KeyUsage&(x509.KeyUsageCertSign|x509.KeyUsageCRLSign) != (x509.KeyUsageCertSign | x509.KeyUsageCRLSign) {
		t.Errorf("unexpected KeyUsage %v", cert.KeyUsage)
	}
	if len(cert.SubjectKeyId) == 0 {
		t.Error("expected non-empty SubjectKeyId")
	}
	if cert.SerialNumber == nil || cert.SerialNumber.Sign() <= 0 {
		t.Errorf("expected positive serial number, got %v", cert.SerialNumber)
	}
	if cert.NotAfter.Sub(cert.NotBefore) < 9*365*24*time.Hour {
		t.Errorf("expected ~10-year validity, got %v..%v", cert.NotBefore, cert.NotAfter)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(res.CA.KeyPath)
		if err != nil {
			t.Fatalf("stat ca.key: %v", err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("expected ca.key mode 0600, got %04o", mode)
		}
	}

	// Verify merged bundle trusts BOTH MockForge CA and system roots.
	bundlePEM, err := os.ReadFile(res.CA.BundlePath)
	if err != nil {
		t.Fatalf("read bundle: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(bundlePEM) {
		t.Fatal("failed to parse certs from merged bundle")
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: pool}); err != nil {
		t.Fatalf("Root CA not trusted by merged bundle: %v", err)
	}
}

func TestEnsureRootCAIdempotencyForceAndStaleBundleRefresh(t *testing.T) {
	dir := t.TempDir()
	fakeSysPEM := generateFixtureRootPEM(t, "Fixture System Root")

	first, err := EnsureRootCA(EnsureOptions{ConfigDir: dir, SystemRootsPEM: fakeSysPEM})
	if err != nil {
		t.Fatalf("first init failed: %v", err)
	}

	// Repeat init without --force preserves CA and sees fresh bundle.
	second, err := EnsureRootCA(EnsureOptions{ConfigDir: dir, SystemRootsPEM: fakeSysPEM})
	if err != nil {
		t.Fatalf("second init failed: %v", err)
	}
	if second.Created || second.Regenerated || second.BundleRefreshed {
		t.Fatalf("expected no-op on repeat init, got %+v", second)
	}
	if second.CA.FingerprintSHA256 != first.CA.FingerprintSHA256 {
		t.Fatal("repeat init unexpectedly rotated CA fingerprint")
	}

	// Corrupt/stale bundle gets refreshed automatically without rotating CA.
	if err := os.WriteFile(first.CA.BundlePath, fakeSysPEM, 0o644); err != nil {
		t.Fatalf("write stale bundle: %v", err)
	}
	third, err := EnsureRootCA(EnsureOptions{ConfigDir: dir, SystemRootsPEM: fakeSysPEM})
	if err != nil {
		t.Fatalf("third init failed: %v", err)
	}
	if !third.BundleRefreshed || third.Regenerated {
		t.Fatalf("expected only BundleRefreshed=true, got %+v", third)
	}
	if third.CA.FingerprintSHA256 != first.CA.FingerprintSHA256 {
		t.Fatal("stale bundle refresh unexpectedly rotated CA")
	}

	// --force rotates CA and refreshes bundle.
	fourth, err := EnsureRootCA(EnsureOptions{ConfigDir: dir, Force: true, SystemRootsPEM: fakeSysPEM})
	if err != nil {
		t.Fatalf("force init failed: %v", err)
	}
	if !fourth.Regenerated || !fourth.BundleRefreshed {
		t.Fatalf("expected Regenerated and BundleRefreshed true, got %+v", fourth)
	}
	if fourth.CA.FingerprintSHA256 == first.CA.FingerprintSHA256 {
		t.Fatal("expected new CA fingerprint on --force")
	}
	fresh, err := IsBundleFresh(fourth.CA.BundlePath, fourth.CA.Cert, true)
	if err != nil || !fresh {
		t.Fatalf("expected fresh bundle after force init (fresh=%v, err=%v)", fresh, err)
	}
}

func TestEnsureRootCACorruptOrMismatchedErrorsWithoutForce(t *testing.T) {
	dir := t.TempDir()
	fakeSysPEM := generateFixtureRootPEM(t, "Fixture System Root")

	if _, err := EnsureRootCA(EnsureOptions{ConfigDir: dir, SystemRootsPEM: fakeSysPEM}); err != nil {
		t.Fatalf("seed CA failed: %v", err)
	}

	// Corrupt ca.key.
	if err := os.WriteFile(filepath.Join(dir, rootKeyFileName), []byte("corrupt"), 0o600); err != nil {
		t.Fatalf("corrupt key: %v", err)
	}
	_, err := EnsureRootCA(EnsureOptions{ConfigDir: dir, SystemRootsPEM: fakeSysPEM})
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected error advising --force, got: %v", err)
	}

	// Recover cleanly with --force.
	recovered, err := EnsureRootCA(EnsureOptions{ConfigDir: dir, Force: true, SystemRootsPEM: fakeSysPEM})
	if err != nil {
		t.Fatalf("force recovery failed: %v", err)
	}
	if !recovered.Regenerated {
		t.Fatalf("expected Regenerated=true on recovery, got %+v", recovered)
	}

	// Missing ca.crt (only ca.key exists) must also error without --force.
	if err := os.Remove(filepath.Join(dir, rootCertFileName)); err != nil {
		t.Fatalf("remove ca.crt: %v", err)
	}
	if _, err := EnsureRootCA(EnsureOptions{ConfigDir: dir, SystemRootsPEM: fakeSysPEM}); err == nil {
		t.Fatal("expected error when ca.crt is missing while ca.key exists")
	}
}

func generateFixtureRootPEM(t *testing.T, cn string) []byte {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate fixture key: %v", err)
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(42),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create fixture cert: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
