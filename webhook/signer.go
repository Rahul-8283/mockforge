package webhook

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Supported webhook signature provider formats.
const (
	ProviderRazorpay = "razorpay"
	ProviderStripe   = "stripe"
	ProviderTwilio   = "twilio"
	ProviderGeneric  = "generic"

	DefaultGenericHeader = "X-Webhook-Signature"
)

// SignOptions configures cryptographic signing for an already-serialized webhook payload.
type SignOptions struct {
	Provider   string
	Secret     string
	HeaderName string     // Optional header name override for generic provider.
	TargetURL  string     // Full webhook URL (required by Twilio signature spec).
	RawBody    []byte     // Exact serialized payload bytes to sign.
	FormParams url.Values // Optional pre-parsed form parameters for Twilio.
	Timestamp  time.Time  // Wall-clock dispatch timestamp (used by Stripe t=<unix>,v1=...).
}

// Sign computes the provider-accurate signature header name and value for an already-hydrated payload.
func Sign(opts SignOptions) (headerName string, headerValue string, err error) {
	provider := strings.ToLower(strings.TrimSpace(opts.Provider))
	if provider == "" {
		provider = ProviderGeneric
	}
	if opts.Secret == "" {
		return "", "", fmt.Errorf("webhook secret for provider %q is empty", provider)
	}

	now := opts.Timestamp
	if now.IsZero() {
		now = time.Now().UTC()
	}

	switch provider {
	case ProviderRazorpay:
		mac := hmac.New(sha256.New, []byte(opts.Secret))
		mac.Write(opts.RawBody)
		return "X-Razorpay-Signature", hex.EncodeToString(mac.Sum(nil)), nil

	case ProviderStripe:
		ts := strconv.FormatInt(now.UTC().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(opts.Secret))
		mac.Write([]byte(ts))
		mac.Write([]byte("."))
		mac.Write(opts.RawBody)
		sig := hex.EncodeToString(mac.Sum(nil))
		return "Stripe-Signature", fmt.Sprintf("t=%s,v1=%s", ts, sig), nil

	case ProviderTwilio:
		params := opts.FormParams
		if params == nil && len(opts.RawBody) > 0 {
			if parsed, parseErr := url.ParseQuery(string(opts.RawBody)); parseErr == nil {
				params = parsed
			}
		}
		var canonical strings.Builder
		canonical.WriteString(opts.TargetURL)
		if len(params) > 0 {
			keys := make([]string, 0, len(params))
			for k := range params {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				vals := params[k]
				if len(vals) == 0 {
					canonical.WriteString(k)
					continue
				}
				for _, v := range vals {
					canonical.WriteString(k)
					canonical.WriteString(v)
				}
			}
		}
		mac := hmac.New(sha1.New, []byte(opts.Secret))
		mac.Write([]byte(canonical.String()))
		return "X-Twilio-Signature", base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil

	case ProviderGeneric:
		hdr := strings.TrimSpace(opts.HeaderName)
		if hdr == "" {
			hdr = DefaultGenericHeader
		}
		mac := hmac.New(sha256.New, []byte(opts.Secret))
		mac.Write(opts.RawBody)
		return hdr, hex.EncodeToString(mac.Sum(nil)), nil

	default:
		return "", "", fmt.Errorf("unsupported webhook provider %q", opts.Provider)
	}
}
