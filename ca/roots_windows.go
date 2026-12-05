//go:build windows

package ca

import (
	"bytes"
	"encoding/pem"
	"fmt"
	"syscall"
	"unsafe"
)

func loadSystemRootsPEM() ([]byte, error) {
	storeName, err := syscall.UTF16PtrFromString("ROOT")
	if err != nil {
		return nil, err
	}
	store, err := syscall.CertOpenSystemStore(0, storeName)
	if err != nil {
		return nil, fmt.Errorf("open Windows ROOT cert store: %w", err)
	}
	defer syscall.CertCloseStore(store, 0)

	var buf bytes.Buffer
	var prev *syscall.CertContext
	for {
		cur, err := syscall.CertEnumCertificatesInStore(store, prev)
		if err != nil {
			break
		}
		prev = cur
		der := append([]byte(nil), unsafe.Slice(cur.EncodedCert, cur.Length)...)
		_ = pem.Encode(&buf, &pem.Block{
			Type:  "CERTIFICATE",
			Bytes: der,
		})
	}
	if buf.Len() == 0 {
		return nil, fmt.Errorf("no root certificates found in Windows ROOT store")
	}
	return buf.Bytes(), nil
}
