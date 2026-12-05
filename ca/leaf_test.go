package ca

import (
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeHost(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "API.OpenAI.COM.", want: "api.openai.com"},
		{in: "api.openai.com:443", want: "api.openai.com"},
		{in: "127.0.0.1:8443", want: "127.0.0.1"},
		{in: "[::1]:443", want: "::1"},
		{in: "[::1]", want: "::1"},
		{in: "::1", want: "::1"},
		{in: "", wantErr: true},
		{in: "   ", wantErr: true},
		{in: ".:443", wantErr: true},
		{in: "bad host.com", wantErr: true},
		{in: "bad/host.com", wantErr: true},
		{in: "bad:host:443", wantErr: true},
	}

	for _, tc := range tests {
		got, err := NormalizeHost(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("NormalizeHost(%q) expected error, got %q", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeHost(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeHost(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLeafMinterProfileSANAndVerify(t *testing.T) {
	rootRes, err := EnsureRootCA(EnsureOptions{
		ConfigDir:      t.TempDir(),
		SystemRootsPEM: generateFixtureRootPEM(t, "Fixture System Root"),
	})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	minter, err := NewLeafMinter(rootRes.CA, LeafMinterOptions{})
	if err != nil {
		t.Fatalf("NewLeafMinter failed: %v", err)
	}

	pool := x509.NewCertPool()
	pool.AddCert(rootRes.CA.Cert)

	// Domain SNI case.
	domainCert, err := minter.GetCertificate(&tls.ClientHelloInfo{ServerName: "API.Razorpay.COM."}, "")
	if err != nil {
		t.Fatalf("GetCertificate(domain) failed: %v", err)
	}
	leaf := domainCert.Leaf
	if leaf.IsCA {
		t.Fatal("leaf cert must not be a CA")
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "api.razorpay.com" {
		t.Errorf("unexpected DNSNames: %v", leaf.DNSNames)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots:     pool,
		DNSName:   "api.razorpay.com",
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		t.Fatalf("domain leaf failed verification against Root CA: %v", err)
	}

	// Empty SNI falling back to CONNECT IP literal.
	ipCert, err := minter.GetCertificate(&tls.ClientHelloInfo{ServerName: ""}, "127.0.0.1:8443")
	if err != nil {
		t.Fatalf("GetCertificate(IP fallback) failed: %v", err)
	}
	if len(ipCert.Leaf.IPAddresses) != 1 || !ipCert.Leaf.IPAddresses[0].Equal(net.ParseIP("127.0.0.1")) {
		t.Errorf("expected IP SAN 127.0.0.1, got %v", ipCert.Leaf.IPAddresses)
	}
	if _, err := ipCert.Leaf.Verify(x509.VerifyOptions{
		Roots:     pool,
		DNSName:   "127.0.0.1",
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		t.Fatalf("IPv4 leaf failed verification against Root CA: %v", err)
	}

	// Empty SNI falling back to IPv6 literal.
	ipv6Cert, err := minter.GetCertificate(&tls.ClientHelloInfo{ServerName: ""}, "[::1]:8443")
	if err != nil {
		t.Fatalf("GetCertificate(IPv6 fallback) failed: %v", err)
	}
	if len(ipv6Cert.Leaf.IPAddresses) != 1 || !ipv6Cert.Leaf.IPAddresses[0].Equal(net.ParseIP("::1")) {
		t.Errorf("expected IPv6 SAN ::1, got %v", ipv6Cert.Leaf.IPAddresses)
	}
	if _, err := ipv6Cert.Leaf.Verify(x509.VerifyOptions{
		Roots:     pool,
		DNSName:   "::1",
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		t.Fatalf("IPv6 leaf failed verification against Root CA: %v", err)
	}
}

func TestLeafMinterLRUCacheHitExpiryAndEviction(t *testing.T) {
	rootRes, err := EnsureRootCA(EnsureOptions{
		ConfigDir:      t.TempDir(),
		SystemRootsPEM: generateFixtureRootPEM(t, "Fixture System Root"),
	})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	var nowUnix atomic.Int64
	baseNow := time.Now().UTC()
	nowUnix.Store(baseNow.Unix())

	minter, err := NewLeafMinter(rootRes.CA, LeafMinterOptions{
		CacheCapacity: 2,
		LeafTTL:       24 * time.Hour,
		RefreshWindow: 1 * time.Hour,
		Now:           func() time.Time { return time.Unix(nowUnix.Load(), 0).UTC() },
	})
	if err != nil {
		t.Fatalf("NewLeafMinter failed: %v", err)
	}

	c1, err := minter.GetCertificate(&tls.ClientHelloInfo{ServerName: "a.example.com"}, "")
	if err != nil {
		t.Fatalf("first mint failed: %v", err)
	}
	c2, err := minter.GetCertificate(&tls.ClientHelloInfo{ServerName: "A.EXAMPLE.COM."}, "")
	if err != nil {
		t.Fatalf("cached lookup failed: %v", err)
	}
	if c1 != c2 {
		t.Fatal("expected exact cached *tls.Certificate pointer on cache hit")
	}
	if minter.MintCount() != 1 {
		t.Fatalf("expected MintCount=1 after cache hit, got %d", minter.MintCount())
	}

	// Advance clock to within 30m of expiry (< 1h refresh window) -> triggers re-mint.
	nowUnix.Store(baseNow.Add(23*time.Hour + 30*time.Minute).Unix())
	c3, err := minter.GetCertificate(&tls.ClientHelloInfo{ServerName: "a.example.com"}, "")
	if err != nil {
		t.Fatalf("near-expiry refresh failed: %v", err)
	}
	if c3 == c1 || minter.MintCount() != 2 {
		t.Fatalf("expected refreshed certificate and MintCount=2, got MintCount=%d", minter.MintCount())
	}

	// Fill capacity=2 with b and c, evicting a.
	if _, err := minter.GetCertificate(&tls.ClientHelloInfo{ServerName: "b.example.com"}, ""); err != nil {
		t.Fatalf("mint b failed: %v", err)
	}
	if _, err := minter.GetCertificate(&tls.ClientHelloInfo{ServerName: "c.example.com"}, ""); err != nil {
		t.Fatalf("mint c failed: %v", err)
	}
	if _, err := minter.GetCertificate(&tls.ClientHelloInfo{ServerName: "a.example.com"}, ""); err != nil {
		t.Fatalf("re-mint evicted a failed: %v", err)
	}
	if minter.MintCount() != 5 {
		t.Fatalf("expected MintCount=5 after LRU eviction, got %d", minter.MintCount())
	}
}

func TestLeafMinterSingleflightCoalescing(t *testing.T) {
	rootRes, err := EnsureRootCA(EnsureOptions{
		ConfigDir:      t.TempDir(),
		SystemRootsPEM: generateFixtureRootPEM(t, "Fixture System Root"),
	})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	minter, err := NewLeafMinter(rootRes.CA, LeafMinterOptions{})
	if err != nil {
		t.Fatalf("NewLeafMinter failed: %v", err)
	}

	const workers = 50
	certs := make([]*tls.Certificate, workers)
	errs := make([]error, workers)

	var ready sync.WaitGroup
	ready.Add(workers)
	start := make(chan struct{})

	var done sync.WaitGroup
	done.Add(workers)
	for i := range workers {
		go func(idx int) {
			defer done.Done()
			ready.Done()
			<-start
			certs[idx], errs[idx] = minter.GetCertificate(&tls.ClientHelloInfo{ServerName: "burst.api.openai.com"}, "")
		}(i)
	}

	ready.Wait()
	close(start)
	done.Wait()

	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if certs[i] != certs[0] {
			t.Fatalf("worker %d received distinct cert instance from singleflight group", i)
		}
	}
	if minter.MintCount() != 1 {
		t.Fatalf("expected exactly 1 signing operation under concurrent cold burst, got %d", minter.MintCount())
	}
}

func TestLeafMinterSharedKeyMode(t *testing.T) {
	rootRes, err := EnsureRootCA(EnsureOptions{
		ConfigDir:      t.TempDir(),
		SystemRootsPEM: generateFixtureRootPEM(t, "Fixture System Root"),
	})
	if err != nil {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}

	minter, err := NewLeafMinter(rootRes.CA, LeafMinterOptions{SharedLeafKey: true})
	if err != nil {
		t.Fatalf("NewLeafMinter failed: %v", err)
	}

	c1, err := minter.GetCertificateFunc("one.example.com")(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatalf("GetCertificateFunc(one) failed: %v", err)
	}
	c2, err := minter.GetCertificateFunc("two.example.com")(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatalf("GetCertificateFunc(two) failed: %v", err)
	}

	k1 := c1.PrivateKey.(*ecdsa.PrivateKey)
	k2 := c2.PrivateKey.(*ecdsa.PrivateKey)
	if !k1.Equal(k2) {
		t.Fatal("expected shared leaf private key when SharedLeafKey=true")
	}
}

func BenchmarkWarmLeafCacheHit(b *testing.B) {
	rootRes, err := EnsureRootCA(EnsureOptions{
		ConfigDir:      b.TempDir(),
		SystemRootsPEM: []byte{},
	})
	if err != nil {
		b.Fatalf("EnsureRootCA failed: %v", err)
	}
	minter, err := NewLeafMinter(rootRes.CA, LeafMinterOptions{})
	if err != nil {
		b.Fatalf("NewLeafMinter failed: %v", err)
	}
	hello := &tls.ClientHelloInfo{ServerName: "warm.api.openai.com"}
	if _, err := minter.GetCertificate(hello, ""); err != nil {
		b.Fatalf("warm-up mint failed: %v", err)
	}

	for b.Loop() {
		if _, err := minter.GetCertificate(hello, ""); err != nil {
			b.Fatalf("GetCertificate failed: %v", err)
		}
	}
}

func BenchmarkColdLeafMint(b *testing.B) {
	rootRes, err := EnsureRootCA(EnsureOptions{
		ConfigDir:      b.TempDir(),
		SystemRootsPEM: []byte{},
	})
	if err != nil {
		b.Fatalf("EnsureRootCA failed: %v", err)
	}
	minter, err := NewLeafMinter(rootRes.CA, LeafMinterOptions{CacheCapacity: 64})
	if err != nil {
		b.Fatalf("NewLeafMinter failed: %v", err)
	}

	i := 0
	for b.Loop() {
		hello := &tls.ClientHelloInfo{ServerName: fmt.Sprintf("cold-%d.api.openai.com", i)}
		i++
		if _, err := minter.GetCertificate(hello, ""); err != nil {
			b.Fatalf("GetCertificate failed: %v", err)
		}
	}
}
