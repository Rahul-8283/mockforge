package ca

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
	"golang.org/x/sync/singleflight"
)

const (
	defaultLeafCacheCapacity = 1024
	defaultLeafTTL           = 24 * time.Hour
	defaultLeafRefreshWindow = 1 * time.Hour
)

// LeafMinterOptions configures dynamic SNI leaf certificate minting and caching.
type LeafMinterOptions struct {
	CacheCapacity int
	LeafTTL       time.Duration
	RefreshWindow time.Duration
	SharedLeafKey bool
	Now           func() time.Time
}

type cachedLeaf struct {
	cert     *tls.Certificate
	notAfter time.Time
}

// LeafMinter dynamically signs short-lived ECDSA leaf certificates for allowlisted SNI
// hostnames and caches them in a bounded LRU cache with singleflight miss coalescing.
type LeafMinter struct {
	root          *RootCA
	cache         *lru.Cache[string, *cachedLeaf]
	group         singleflight.Group
	leafTTL       time.Duration
	refreshWindow time.Duration
	sharedKey     *ecdsa.PrivateKey
	now           func() time.Time
	mintCount     atomic.Int64
}

// NewLeafMinter initializes a thread-safe SNI leaf certificate minter backed by root.
func NewLeafMinter(root *RootCA, opts LeafMinterOptions) (*LeafMinter, error) {
	if root == nil || root.Cert == nil || root.Key == nil {
		return nil, errors.New("valid RootCA is required for LeafMinter")
	}

	capSize := opts.CacheCapacity
	if capSize <= 0 {
		capSize = defaultLeafCacheCapacity
	}
	ttl := opts.LeafTTL
	if ttl <= 0 {
		ttl = defaultLeafTTL
	}
	refresh := opts.RefreshWindow
	if refresh <= 0 {
		refresh = defaultLeafRefreshWindow
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	cache, err := lru.New[string, *cachedLeaf](capSize)
	if err != nil {
		return nil, fmt.Errorf("create leaf cert LRU cache: %w", err)
	}

	var sharedKey *ecdsa.PrivateKey
	if opts.SharedLeafKey {
		sharedKey, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("generate shared session leaf key: %w", err)
		}
	}

	return &LeafMinter{
		root:          root,
		cache:         cache,
		leafTTL:       ttl,
		refreshWindow: refresh,
		sharedKey:     sharedKey,
		now:           nowFn,
	}, nil
}

// MintCount returns the total number of leaf certificate signing operations performed.
func (m *LeafMinter) MintCount() int64 {
	return m.mintCount.Load()
}

// GetCertificateFunc returns a tls.Config.GetCertificate callback that uses fallbackHost
// if the client's ClientHello omits an SNI ServerName.
func (m *LeafMinter) GetCertificateFunc(fallbackHost string) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		return m.GetCertificate(hello, fallbackHost)
	}
}

// GetCertificate returns a cached or freshly minted leaf certificate matching ClientHello SNI,
// falling back to fallbackHost when SNI is absent.
func (m *LeafMinter) GetCertificate(hello *tls.ClientHelloInfo, fallbackHost string) (*tls.Certificate, error) {
	rawHost := ""
	if hello != nil {
		rawHost = hello.ServerName
	}
	if strings.TrimSpace(rawHost) == "" {
		rawHost = fallbackHost
	}

	host, err := NormalizeHost(rawHost)
	if err != nil {
		return nil, err
	}

	now := m.now().UTC()
	if entry, ok := m.cache.Get(host); ok {
		if entry.notAfter.Sub(now) > m.refreshWindow {
			return entry.cert, nil
		}
		m.cache.Remove(host)
	}

	v, err, _ := m.group.Do(host, func() (any, error) {
		nowInner := m.now().UTC()
		if entry, ok := m.cache.Get(host); ok {
			if entry.notAfter.Sub(nowInner) > m.refreshWindow {
				return entry.cert, nil
			}
		}

		cert, notAfter, err := m.mintLeaf(host, nowInner)
		if err != nil {
			return nil, err
		}
		m.cache.Add(host, &cachedLeaf{
			cert:     cert,
			notAfter: notAfter,
		})
		m.mintCount.Add(1)
		return cert, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*tls.Certificate), nil
}

func (m *LeafMinter) mintLeaf(host string, now time.Time) (*tls.Certificate, time.Time, error) {
	leafKey := m.sharedKey
	if leafKey == nil {
		var err error
		leafKey, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, time.Time{}, fmt.Errorf("generate ECDSA P-256 leaf key: %w", err)
		}
	}

	serial, err := randomSerial128()
	if err != nil {
		return nil, time.Time{}, err
	}

	pubDER, err := x509.MarshalPKIXPublicKey(&leafKey.PublicKey)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("marshal leaf public key: %w", err)
	}
	ski := sha256.Sum256(pubDER)

	notAfter := now.Add(m.leafTTL)
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   host,
			Organization: []string{"MockForge Leaf"},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              notAfter,
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		SubjectKeyId:          ski[:20],
	}

	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{host}
	}

	leafDER, err := x509.CreateCertificate(rand.Reader, tmpl, m.root.Cert, &leafKey.PublicKey, m.root.Key)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("sign leaf certificate for %q: %w", host, err)
	}
	parsedLeaf, err := x509.ParseCertificate(leafDER)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("parse minted leaf certificate: %w", err)
	}

	tlsCert := &tls.Certificate{
		Certificate: [][]byte{leafDER, m.root.Cert.Raw},
		PrivateKey:  leafKey,
		Leaf:        parsedLeaf,
	}
	return tlsCert, notAfter, nil
}

// NormalizeHost cleans an SNI or CONNECT authority by stripping ports/brackets,
// lowercasing, removing trailing dots, and rejecting empty or malformed hosts.
func NormalizeHost(raw string) (string, error) {
	h := strings.TrimSpace(raw)
	if h == "" {
		return "", errors.New("empty hostname")
	}

	// Unwrap bracketed IPv6 without port (e.g. "[::1]") or split host:port.
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	} else if net.ParseIP(h) == nil {
		if splitHost, _, err := net.SplitHostPort(h); err == nil {
			h = splitHost
		} else if strings.Contains(h, ":") {
			return "", fmt.Errorf("invalid host %q", raw)
		}
	}

	h = strings.ToLower(strings.TrimRight(strings.TrimSpace(h), "."))
	if h == "" {
		return "", fmt.Errorf("invalid host %q", raw)
	}
	if strings.ContainsAny(h, " \t\r\n/\\") {
		return "", fmt.Errorf("invalid characters in host %q", raw)
	}
	return h, nil
}
