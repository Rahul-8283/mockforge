//go:build !windows

package ca

import (
	"fmt"
	"os"
)

var unixCertBundlePaths = []string{
	"/etc/ssl/cert.pem",                  // macOS / FreeBSD / Alpine
	"/etc/ssl/certs/ca-certificates.crt", // Debian / Ubuntu
	"/etc/pki/tls/certs/ca-bundle.crt",   // RHEL / Fedora / CentOS
	"/etc/ssl/ca-bundle.pem",             // openSUSE
}

func loadSystemRootsPEM() ([]byte, error) {
	for _, p := range unixCertBundlePaths {
		data, err := os.ReadFile(p)
		if err == nil && len(extractCertBlocks(data)) > 0 {
			return data, nil
		}
	}
	return nil, fmt.Errorf("no system root CA bundle found in standard paths (%v)", unixCertBundlePaths)
}
