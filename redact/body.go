package redact

import (
	"bytes"
	"mime"
	"strings"
)

// ScrubBody redacts secrets from request or response payloads based on Content-Type.
func (s *Scrubber) ScrubBody(contentType string, body []byte) []byte {
	if len(body) == 0 {
		return nil
	}

	mediaType := ""
	if contentType != "" {
		if mt, _, err := mime.ParseMediaType(contentType); err == nil {
			mediaType = strings.ToLower(mt)
		}
	}

	switch {
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		if scrubbed, ok := s.scrubJSONBytes(body); ok {
			return scrubbed
		}
		return []byte(s.ScrubText(string(body)))

	case mediaType == "application/x-www-form-urlencoded":
		return []byte(s.ScrubQuery(string(body)))

	case strings.HasPrefix(mediaType, "text/") || mediaType == "application/xml" || strings.HasSuffix(mediaType, "+xml"):
		return []byte(s.ScrubText(string(body)))

	default:
		return bytes.Clone(body)
	}
}

// ScrubSSEChunk scrubs an individual Server-Sent Events chunk (data: lines and metadata).
// Each data: payload passes through Pass 2, Pass 3 (when JSON), and Pass 4.
func (s *Scrubber) ScrubSSEChunk(chunk []byte) []byte {
	if len(chunk) == 0 {
		return nil
	}

	raw := string(chunk)
	lines := strings.SplitAfter(raw, "\n")
	var out strings.Builder
	out.Grow(len(raw))

	for _, line := range lines {
		if line == "" {
			continue
		}
		ending := ""
		core := line
		if strings.HasSuffix(core, "\r\n") {
			core = strings.TrimSuffix(core, "\r\n")
			ending = "\r\n"
		} else if strings.HasSuffix(core, "\n") {
			core = strings.TrimSuffix(core, "\n")
			ending = "\n"
		}

		out.WriteString(s.scrubSSELine(core))
		out.WriteString(ending)
	}

	return []byte(out.String())
}

func (s *Scrubber) scrubSSELine(line string) string {
	if line == "" {
		return ""
	}
	if strings.HasPrefix(line, "data:") {
		rest := strings.TrimPrefix(line, "data:")
		spacePrefix := ""
		if strings.HasPrefix(rest, " ") {
			spacePrefix = " "
			rest = strings.TrimPrefix(rest, " ")
		}
		trimmed := strings.TrimSpace(rest)
		if trimmed == "" || trimmed == "[DONE]" {
			return line
		}
		if (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && len(trimmed) > 1 {
			if scrubbed, ok := s.scrubJSONBytes([]byte(trimmed)); ok {
				return "data:" + spacePrefix + string(scrubbed)
			}
		}
		return "data:" + spacePrefix + s.ScrubText(rest)
	}
	if idx := strings.IndexByte(line, ':'); idx >= 0 {
		field := line[:idx+1]
		val := line[idx+1:]
		return field + s.ScrubText(val)
	}
	return s.ScrubText(line)
}
