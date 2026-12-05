package ca

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
)

// EnsureBundle verifies that root.BundlePath exists and contains both system roots
// and the current Root CA certificate. If missing or stale, it regenerates the bundle.
func EnsureBundle(root *RootCA, systemRootsOverride []byte) (refreshed bool, systemRootCount int, err error) {
	if root == nil || root.Cert == nil {
		return false, 0, errors.New("root CA must not be nil")
	}

	sysPEM := systemRootsOverride
	if len(sysPEM) == 0 {
		sysPEM, err = loadSystemRootsPEM()
		if err != nil {
			return false, 0, fmt.Errorf("load system root certificates: %w", err)
		}
	}

	sysBlocks := extractCertBlocks(sysPEM)
	systemRootCount = len(sysBlocks)

	fresh, _ := IsBundleFresh(root.BundlePath, root.Cert, len(sysBlocks) > 0)
	if fresh {
		return false, systemRootCount, nil
	}

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# MockForge Merged CA Bundle\n")
	fmt.Fprintf(&buf, "# MockForge-CA-SHA256: %s\n\n", root.FingerprintSHA256)

	for _, b := range sysBlocks {
		if bytes.Equal(b.Bytes, root.Cert.Raw) {
			continue
		}
		_ = pem.Encode(&buf, b)
	}
	_ = pem.Encode(&buf, &pem.Block{Type: "CERTIFICATE", Bytes: root.Cert.Raw})

	if err := writeFileAtomic(root.BundlePath, buf.Bytes(), 0o644); err != nil {
		return false, 0, fmt.Errorf("write %s: %w", bundleFileName, err)
	}
	return true, systemRootCount, nil
}

// IsBundleFresh reports whether bundlePath exists, parses cleanly, contains caCert's
// exact SHA-256 fingerprint, and includes additional root certs when requireSystemRoots is true.
func IsBundleFresh(bundlePath string, caCert *x509.Certificate, requireSystemRoots bool) (bool, error) {
	if caCert == nil {
		return false, errors.New("CA certificate is nil")
	}
	raw, err := os.ReadFile(bundlePath)
	if err != nil {
		return false, err
	}

	blocks := extractCertBlocks(raw)
	if len(blocks) == 0 {
		return false, nil
	}
	if requireSystemRoots && len(blocks) < 2 {
		return false, nil
	}

	want := sha256.Sum256(caCert.Raw)
	wantHex := hex.EncodeToString(want[:])
	for _, b := range blocks {
		got := sha256.Sum256(b.Bytes)
		if hex.EncodeToString(got[:]) == wantHex {
			return true, nil
		}
	}
	return false, nil
}

func extractCertBlocks(pemData []byte) []*pem.Block {
	var blocks []*pem.Block
	rest := pemData
	for {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		if blk.Type == "CERTIFICATE" && len(blk.Bytes) > 0 {
			blocks = append(blocks, &pem.Block{
				Type:  "CERTIFICATE",
				Bytes: blk.Bytes,
			})
		}
	}
	return blocks
}

// BundleCertCount returns the number of X.509 CERTIFICATE blocks in bundlePath.
func BundleCertCount(bundlePath string) (int, error) {
	raw, err := os.ReadFile(bundlePath)
	if err != nil {
		return 0, err
	}
	return len(extractCertBlocks(raw)), nil
}
