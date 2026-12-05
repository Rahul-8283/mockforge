package proxy

import "testing"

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
