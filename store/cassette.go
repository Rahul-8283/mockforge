package store

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const (
	// FormatYAML is the default human-readable Git-committable cassette format.
	FormatYAML = "yaml"
	// FormatJSON is the alternative JSON cassette format.
	FormatJSON = "json"
	// DefaultMaxCaptureBytes caps recorded non-streaming payloads (10 MiB).
	DefaultMaxCaptureBytes int64 = 10 * 1024 * 1024
)

// Cassette represents a complete, scrubbed HTTP/SSE interaction artifact on disk.
type Cassette struct {
	Version       int              `yaml:"version" json:"version"`
	Fingerprint   string           `yaml:"fingerprint" json:"fingerprint"`
	Host          string           `yaml:"host" json:"host"`
	RouteTemplate string           `yaml:"route_template" json:"route_template"`
	Source        string           `yaml:"source" json:"source"`
	Scrubbed      bool             `yaml:"scrubbed" json:"scrubbed"`
	RecordedAt    string           `yaml:"recorded_at" json:"recorded_at"`
	Request       RecordedRequest  `yaml:"request" json:"request"`
	Response      RecordedResponse `yaml:"response" json:"response"`
}

// RecordedRequest stores the normalized, scrubbed request metadata and body.
type RecordedRequest struct {
	Method       string            `yaml:"method" json:"method"`
	Path         string            `yaml:"path" json:"path"`
	Query        string            `yaml:"query,omitempty" json:"query,omitempty"`
	Headers      map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	Body         string            `yaml:"body,omitempty" json:"body,omitempty"`
	BodyEncoding string            `yaml:"body_encoding,omitempty" json:"body_encoding,omitempty"`
}

// RecordedResponse stores the scrubbed response status, headers, and body or SSE chunks.
type RecordedResponse struct {
	Status       int               `yaml:"status" json:"status"`
	Headers      map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	Streaming    bool              `yaml:"streaming" json:"streaming"`
	Body         string            `yaml:"body,omitempty" json:"body,omitempty"`
	BodyEncoding string            `yaml:"body_encoding,omitempty" json:"body_encoding,omitempty"`
	Chunks       []StreamChunk     `yaml:"chunks,omitempty" json:"chunks,omitempty"`
}

// StreamChunk stores a single captured SSE/streaming chunk with inter-chunk timing.
type StreamChunk struct {
	DeltaMS int64  `yaml:"delta_ms" json:"delta_ms"`
	Data    string `yaml:"data" json:"data"`
}

// NormalizeFormat normalizes storage format names to "yaml" or "json".
func NormalizeFormat(format string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", FormatYAML, "yml":
		return FormatYAML, nil
	case FormatJSON:
		return FormatJSON, nil
	default:
		return "", fmt.Errorf("unsupported storage format %q (expected yaml or json)", format)
	}
}

// MarshalCassette serializes a Cassette into YAML or indented JSON bytes.
func MarshalCassette(c *Cassette, format string) ([]byte, error) {
	norm, err := NormalizeFormat(format)
	if err != nil {
		return nil, err
	}
	if norm == FormatJSON {
		data, err := json.MarshalIndent(c, "", "  ")
		if err != nil {
			return nil, err
		}
		return append(data, '\n'), nil
	}
	return yaml.Marshal(c)
}

// UnmarshalCassette parses a Cassette from YAML or JSON bytes.
func UnmarshalCassette(data []byte, formatHint string) (*Cassette, error) {
	var c Cassette
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty cassette file")
	}
	if formatHint == FormatJSON || trimmed[0] == '{' {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		if err := dec.Decode(&c); err != nil {
			return nil, fmt.Errorf("decode JSON cassette: %w", err)
		}
		return &c, nil
	}
	if err := yaml.Unmarshal(trimmed, &c); err != nil {
		return nil, fmt.Errorf("decode YAML cassette: %w", err)
	}
	return &c, nil
}

// CassetteRelPath computes the deterministic relative path under cassettes/:
// <host>/<METHOD>_<route_slug>_<short_hash>.<ext>
func CassetteRelPath(host, method, routeTemplate, fingerprint, format string) string {
	normFmt, err := NormalizeFormat(format)
	if err != nil {
		normFmt = FormatYAML
	}

	safeHost := sanitizeFilenamePart(strings.ToLower(strings.TrimSpace(host)))
	if safeHost == "" {
		safeHost = "unknown-host"
	}
	safeMethod := strings.ToUpper(sanitizeFilenamePart(method))
	if safeMethod == "" {
		safeMethod = "REQ"
	}
	slug := sanitizeRouteSlug(routeTemplate)
	shortHash := fingerprint
	if len(shortHash) > 12 {
		shortHash = shortHash[:12]
	}
	if shortHash == "" {
		shortHash = "nofp"
	}

	filename := fmt.Sprintf("%s_%s_%s.%s", safeMethod, slug, shortHash, normFmt)
	return filepath.Join(safeHost, filename)
}

func sanitizeRouteSlug(route string) string {
	trimmed := strings.Trim(route, "/")
	if trimmed == "" {
		return "root"
	}
	var b strings.Builder
	lastUnderscore := false
	for _, r := range trimmed {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.':
			b.WriteRune(r)
			lastUnderscore = false
		default:
			if !lastUnderscore {
				b.WriteByte('_')
				lastUnderscore = true
			}
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "root"
	}
	if len(out) > 64 {
		out = strings.Trim(out[:64], "_")
	}
	return out
}

func sanitizeFilenamePart(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

// DecompressBody transparently decompresses gzip or deflate payloads for readable storage.
func DecompressBody(contentEncoding string, raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	enc := strings.ToLower(strings.TrimSpace(contentEncoding))
	switch enc {
	case "", "identity":
		return raw, nil
	case "gzip", "x-gzip":
		gr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("open gzip reader: %w", err)
		}
		defer gr.Close()
		out, err := io.ReadAll(gr)
		if err != nil {
			return nil, fmt.Errorf("read gzip body: %w", err)
		}
		return out, nil
	case "deflate":
		zr, err := zlib.NewReader(bytes.NewReader(raw))
		if err == nil {
			defer zr.Close()
			out, readErr := io.ReadAll(zr)
			if readErr == nil {
				return out, nil
			}
		}
		fr := flate.NewReader(bytes.NewReader(raw))
		defer fr.Close()
		out, err := io.ReadAll(fr)
		if err != nil {
			return nil, fmt.Errorf("read deflate body: %w", err)
		}
		return out, nil
	default:
		return raw, nil
	}
}

// IsBinaryContent reports whether a payload should be stored base64-encoded.
func IsBinaryContent(contentType string, data []byte) bool {
	if len(data) == 0 {
		return false
	}
	if contentType != "" {
		if mt, _, err := mime.ParseMediaType(contentType); err == nil {
			mt = strings.ToLower(mt)
			if strings.HasPrefix(mt, "image/") ||
				strings.HasPrefix(mt, "audio/") ||
				strings.HasPrefix(mt, "video/") ||
				strings.HasPrefix(mt, "font/") ||
				mt == "application/octet-stream" ||
				mt == "application/pdf" ||
				mt == "application/zip" {
				return true
			}
		}
	}
	if !utf8.Valid(data) {
		return true
	}
	return bytes.IndexByte(data, 0) >= 0
}

// EncodePayload encodes raw bytes as UTF-8 text or base64 for binary payloads.
func EncodePayload(contentType string, raw []byte) (body string, encoding string) {
	if len(raw) == 0 {
		return "", ""
	}
	if IsBinaryContent(contentType, raw) {
		return base64.StdEncoding.EncodeToString(raw), "base64"
	}
	return string(raw), ""
}

// DecodePayload decodes a stored cassette body back to raw bytes.
func DecodePayload(body, encoding string) ([]byte, error) {
	if body == "" {
		return nil, nil
	}
	if strings.EqualFold(strings.TrimSpace(encoding), "base64") {
		return base64.StdEncoding.DecodeString(body)
	}
	return []byte(body), nil
}

// StripStaleEncodingHeaders removes Content-Encoding and Content-Length headers from recorded responses.
func StripStaleEncodingHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for k, v := range headers {
		lower := strings.ToLower(strings.TrimSpace(k))
		if lower == "content-encoding" || lower == "content-length" {
			continue
		}
		out[k] = v
	}
	return out
}
