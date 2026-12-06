package ca

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	rootCertFileName = "ca.crt"
	rootKeyFileName  = "ca.key"
	bundleFileName   = "ca-bundle.pem"
)

// EnsureOptions controls Root CA and merged bundle initialization.
type EnsureOptions struct {
	ConfigDir      string
	Force          bool
	SystemRootsPEM []byte // Optional override used in deterministic tests.
}

// RootCA holds a validated local ECDSA Root CA and its filesystem paths.
type RootCA struct {
	Cert              *x509.Certificate
	Key               *ecdsa.PrivateKey
	CertPEM           []byte
	FingerprintSHA256 string
	Dir               string
	CertPath          string
	KeyPath           string
	BundlePath        string
}

// InitResult describes the outcome of EnsureRootCA.
type InitResult struct {
	CA              *RootCA
	Created         bool
	Regenerated     bool
	BundleRefreshed bool
	SystemRootCount int
}

// ResolveConfigDir determines the MockForge CA configuration directory using:
// 1) explicit override (--config-dir), 2) MOCKFORGE_CONFIG_DIR env, 3) OS user config dir + mockforge.
func ResolveConfigDir(override string) (string, error) {
	if p := strings.TrimSpace(override); p != "" {
		return expandHome(p)
	}
	if env := strings.TrimSpace(os.Getenv("MOCKFORGE_CONFIG_DIR")); env != "" {
		return expandHome(env)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(base, "mockforge"), nil
}

func expandHome(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, p[2:]), nil
	}
	return filepath.Clean(p), nil
}

// EnsureRootCA creates, validates, or force-regenerates the local ECDSA P-256 Root CA
// and keeps the merged CA trust bundle up to date.
func EnsureRootCA(opts EnsureOptions) (*InitResult, error) {
	dir, err := ResolveConfigDir(opts.ConfigDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create config dir %q: %w", dir, err)
	}

	certPath := filepath.Join(dir, rootCertFileName)
	keyPath := filepath.Join(dir, rootKeyFileName)
	bundlePath := filepath.Join(dir, bundleFileName)

	certExists := fileExists(certPath)
	keyExists := fileExists(keyPath)

	var (
		root        *RootCA
		created     bool
		regenerated bool
	)

	if opts.Force || (!certExists && !keyExists) {
		root, err = generateAndWriteRootCA(dir, certPath, keyPath, bundlePath)
		if err != nil {
			return nil, err
		}
		if certExists || keyExists {
			regenerated = true
		} else {
			created = true
		}
	} else {
		root, err = LoadRootCA(dir)
		if err != nil {
			return nil, fmt.Errorf("existing Root CA in %q is invalid or incomplete (%w); re-run with --force to regenerate", dir, err)
		}
	}

	refreshed, rootCount, err := EnsureBundle(root, opts.SystemRootsPEM)
	if err != nil {
		return nil, err
	}

	return &InitResult{
		CA:              root,
		Created:         created,
		Regenerated:     regenerated,
		BundleRefreshed: refreshed,
		SystemRootCount: rootCount,
	}, nil
}

// LoadRootCA reads and validates ca.crt and ca.key from configDir.
func LoadRootCA(configDir string) (*RootCA, error) {
	dir, err := ResolveConfigDir(configDir)
	if err != nil {
		return nil, err
	}

	certPath := filepath.Join(dir, rootCertFileName)
	keyPath := filepath.Join(dir, rootKeyFileName)
	bundlePath := filepath.Join(dir, bundleFileName)

	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rootCertFileName, err)
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rootKeyFileName, err)
	}

	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil || certBlock.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("parse %s: invalid PEM certificate", rootCertFileName)
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", rootCertFileName, err)
	}
	if !cert.IsCA || !cert.BasicConstraintsValid {
		return nil, fmt.Errorf("%s is not a valid CA certificate", rootCertFileName)
	}
	now := time.Now().UTC()
	if now.After(cert.NotAfter) {
		return nil, fmt.Errorf("%s expired on %s", rootCertFileName, cert.NotAfter.Format(time.RFC3339))
	}

	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, fmt.Errorf("parse %s: invalid PEM private key", rootKeyFileName)
	}
	ecKey, err := parseECDSAPrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", rootKeyFileName, err)
	}
	if !ecKey.PublicKey.Equal(cert.PublicKey) {
		return nil, fmt.Errorf("%s does not match public key in %s", rootKeyFileName, rootCertFileName)
	}

	sum := sha256.Sum256(cert.Raw)
	return &RootCA{
		Cert:              cert,
		Key:               ecKey,
		CertPEM:           certPEM,
		FingerprintSHA256: hex.EncodeToString(sum[:]),
		Dir:               dir,
		CertPath:          certPath,
		KeyPath:           keyPath,
		BundlePath:        bundlePath,
	}, nil
}

func parseECDSAPrivateKey(der []byte) (*ecdsa.PrivateKey, error) {
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		ecKey, ok := k.(*ecdsa.PrivateKey)
		if !ok {
			return nil, errors.New("private key is not ECDSA")
		}
		return ecKey, nil
	}
	return x509.ParseECPrivateKey(der)
}

func generateAndWriteRootCA(dir, certPath, keyPath, bundlePath string) (*RootCA, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate ECDSA P-256 key: %w", err)
	}

	serial, err := randomSerial128()
	if err != nil {
		return nil, err
	}

	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("marshal public key: %w", err)
	}
	ski := sha256.Sum256(pubDER)

	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "MockForge Local Root CA",
			Organization: []string{"MockForge Dev"},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(10, 0, 0),
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		SubjectKeyId:          ski[:20],
	}

	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return nil, fmt.Errorf("create Root CA certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, fmt.Errorf("parse generated Root CA: %w", err)
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("marshal Root CA private key: %w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})

	if err := writeFileAtomic(keyPath, keyPEM, 0o600); err != nil {
		return nil, fmt.Errorf("write %s: %w", rootKeyFileName, err)
	}
	if err := writeFileAtomic(certPath, certPEM, 0o644); err != nil {
		return nil, fmt.Errorf("write %s: %w", rootCertFileName, err)
	}

	sum := sha256.Sum256(cert.Raw)
	return &RootCA{
		Cert:              cert,
		Key:               priv,
		CertPEM:           certPEM,
		FingerprintSHA256: hex.EncodeToString(sum[:]),
		Dir:               dir,
		CertPath:          certPath,
		KeyPath:           keyPath,
		BundlePath:        bundlePath,
	}, nil
}

func randomSerial128() (*big.Int, error) {
	buf := make([]byte, 16)
	for {
		if _, err := rand.Read(buf); err != nil {
			return nil, fmt.Errorf("generate serial number: %w", err)
		}
		// Clear top bit to keep ASN.1 integer positive.
		buf[0] &= 0x7f
		n := new(big.Int).SetBytes(buf)
		if n.Sign() > 0 {
			return n, nil
		}
	}
}

func writeFileAtomic(dst string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	cleanup = false
	return os.Chmod(dst, mode)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
