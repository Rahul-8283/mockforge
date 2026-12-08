package app

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Rahul-8283/mockforge/proxy"
)

var (
	bearerTokenPattern = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]+`)
	urlQueryPattern    = regexp.MustCompile(`\?[^\s"']*`)
)

// newConsoleSink returns a thread-safe, privacy-preserving EventSink that writes
// structured proxy logs to w (typically stderr) without exposing headers or bodies.
func newConsoleSink(w io.Writer, logLevel string) proxy.EventSink {
	if w == nil {
		w = io.Discard
	}
	level := normalizeLogLevel(logLevel)
	var mu sync.Mutex

	return proxy.EventSinkFunc(func(ev proxy.TrafficEvent) {
		if !shouldLogEvent(level, ev) {
			return
		}

		ts := ev.Timestamp
		if ts.IsZero() {
			ts = time.Now().UTC()
		}
		path := sanitizeLogPath(ev.Path)

		mu.Lock()
		defer mu.Unlock()

		if level == "debug" {
			if ev.ErrorSummary != "" {
				_, _ = fmt.Fprintf(w, "time=%s level=debug disposition=%s protocol=%s method=%s host=%s path=%s status=%d latency_ms=%d err=%q\n",
					ts.Format(time.RFC3339), ev.Disposition, ev.Protocol, ev.Method, ev.Host, path, ev.Status, ev.LatencyMS, sanitizeLogError(ev.ErrorSummary))
				return
			}
			_, _ = fmt.Fprintf(w, "time=%s level=debug disposition=%s protocol=%s method=%s host=%s path=%s status=%d latency_ms=%d\n",
				ts.Format(time.RFC3339), ev.Disposition, ev.Protocol, ev.Method, ev.Host, path, ev.Status, ev.LatencyMS)
			return
		}

		if ev.ErrorSummary != "" {
			_, _ = fmt.Fprintf(w, "[mockforge] disposition=%s protocol=%s method=%s host=%s path=%s status=%d latency_ms=%d err=%q\n",
				ev.Disposition, ev.Protocol, ev.Method, ev.Host, path, ev.Status, ev.LatencyMS, sanitizeLogError(ev.ErrorSummary))
			return
		}
		_, _ = fmt.Fprintf(w, "[mockforge] disposition=%s protocol=%s method=%s host=%s path=%s status=%d latency_ms=%d\n",
			ev.Disposition, ev.Protocol, ev.Method, ev.Host, path, ev.Status, ev.LatencyMS)
	})
}

func normalizeLogLevel(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug", "info", "warn", "error":
		return strings.ToLower(strings.TrimSpace(level))
	default:
		return "info"
	}
}

func shouldLogEvent(level string, ev proxy.TrafficEvent) bool {
	disp := ev.Disposition
	switch level {
	case "debug":
		return true
	case "info":
		return disp == proxy.DispositionForwarded ||
			disp == proxy.DispositionRecorded ||
			disp == proxy.DispositionReplayed ||
			disp == proxy.DispositionAISynth ||
			disp == proxy.DispositionChaos ||
			disp == proxy.DispositionWebhookSent ||
			disp == proxy.DispositionWebhookDuplicate ||
			disp == proxy.DispositionWebhookFailed ||
			disp == proxy.DispositionError
	case "warn":
		return disp == proxy.DispositionError || disp == proxy.DispositionWebhookFailed || ev.ErrorSummary != ""
	case "error":
		return disp == proxy.DispositionError
	default:
		return disp == proxy.DispositionForwarded ||
			disp == proxy.DispositionRecorded ||
			disp == proxy.DispositionReplayed ||
			disp == proxy.DispositionAISynth ||
			disp == proxy.DispositionChaos ||
			disp == proxy.DispositionWebhookSent ||
			disp == proxy.DispositionWebhookDuplicate ||
			disp == proxy.DispositionWebhookFailed ||
			disp == proxy.DispositionError
	}
}

func sanitizeLogPath(rawPath string) string {
	if rawPath == "" {
		return "/"
	}
	if idx := strings.IndexByte(rawPath, '?'); idx >= 0 {
		rawPath = rawPath[:idx]
	}
	if rawPath == "" {
		return "/"
	}
	return rawPath
}

func sanitizeLogError(msg string) string {
	cleaned := bearerTokenPattern.ReplaceAllString(msg, "Bearer [REDACTED]")
	cleaned = urlQueryPattern.ReplaceAllString(cleaned, "?[REDACTED]")
	return cleaned
}
