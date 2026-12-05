package proxy

import (
	"net/http"
	"testing"
)

func TestAllowlistMatching(t *testing.T) {
	al := NewAllowlist([]string{"api.openai.com", "*.razorpay.com"})

	cases := []struct {
		host string
		want bool
	}{
		{host: "api.openai.com", want: true},
		{host: "API.OPENAI.COM:443", want: true},
		{host: "api.openai.com.", want: true},
		{host: "chat.openai.com", want: false},
		{host: "api.razorpay.com", want: true},
		{host: "v1.api.razorpay.com:443", want: true},
		{host: "razorpay.com", want: false},
		{host: "evilrazorpay.com", want: false},
		{host: "", want: false},
	}

	for _, tc := range cases {
		if got := al.Allows(tc.host); got != tc.want {
			t.Errorf("Allows(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}

	empty := NewAllowlist(nil)
	if empty.Allows("api.openai.com") {
		t.Fatal("empty allowlist must default to passthrough-all")
	}
}

func TestSplitAuthority(t *testing.T) {
	h, p, err := SplitAuthority("[::1]:443", "")
	if err != nil || h != "::1" || p != "443" {
		t.Fatalf("SplitAuthority([::1]:443) = (%q, %q, %v)", h, p, err)
	}

	h, p, err = SplitAuthority("API.OpenAI.com", "80")
	if err != nil || h != "api.openai.com" || p != "80" {
		t.Fatalf("SplitAuthority(API.OpenAI.com) = (%q, %q, %v)", h, p, err)
	}

	if _, _, err := SplitAuthority("", ""); err == nil {
		t.Fatal("expected error for empty authority")
	}
}

func TestCopyHeadersWithoutHopByHop(t *testing.T) {
	src := http.Header{
		"Authorization":       []string{"Bearer secret"},
		"X-Custom-Header":     []string{"value1", "value2"},
		"Proxy-Connection":    []string{"keep-alive"},
		"Proxy-Authorization": []string{"Basic abc"},
		"Connection":          []string{"keep-alive, X-Hop-Token"},
		"X-Hop-Token":         []string{"drop-me"},
		"Keep-Alive":          []string{"timeout=5"},
		"Te":                  []string{"trailers"},
		"Trailers":            []string{"X-Checksum"},
		"Upgrade":             []string{"websocket"},
	}

	dst := make(http.Header)
	copyHeadersWithoutHopByHop(dst, src)

	for _, drop := range []string{"Proxy-Connection", "Proxy-Authorization", "Connection", "X-Hop-Token", "Keep-Alive", "Te", "Trailers", "Upgrade"} {
		if dst.Get(drop) != "" {
			t.Errorf("expected hop-by-hop header %q to be stripped, got %q", drop, dst.Get(drop))
		}
	}
	if dst.Get("Authorization") != "Bearer secret" {
		t.Errorf("expected Authorization preserved, got %q", dst.Get("Authorization"))
	}
	if vals := dst.Values("X-Custom-Header"); len(vals) != 2 || vals[0] != "value1" || vals[1] != "value2" {
		t.Errorf("expected X-Custom-Header multi-values preserved, got %v", vals)
	}
}
