package app

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/proxy"
)

func TestConsoleSinkLogLevelsAndFields(t *testing.T) {
	ts := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)

	passthrough := proxy.TrafficEvent{
		Timestamp:   ts,
		Protocol:    "TCP",
		Host:        "example.com",
		Method:      "CONNECT",
		Disposition: proxy.DispositionPassthrough,
	}
	forwarded := proxy.TrafficEvent{
		Timestamp:   ts,
		Protocol:    "HTTP/1.1",
		Host:        "api.openai.com",
		Method:      "POST",
		Path:        "/v1/chat/completions",
		Status:      200,
		LatencyMS:   12,
		Disposition: proxy.DispositionForwarded,
	}
	errEv := proxy.TrafficEvent{
		Timestamp:    ts,
		Protocol:     "h2",
		Host:         "api.razorpay.com",
		Method:       "POST",
		Path:         "/v1/orders",
		Status:       502,
		LatencyMS:    5,
		Disposition:  proxy.DispositionError,
		ErrorSummary: "dial failed",
	}

	// Info level: logs FORWARDED and ERROR, skips PASSTHROUGH.
	var infoBuf bytes.Buffer
	infoSink := newConsoleSink(&infoBuf, "info")
	infoSink.Emit(passthrough)
	infoSink.Emit(forwarded)
	infoSink.Emit(errEv)

	infoOut := infoBuf.String()
	if strings.Contains(infoOut, "PASSTHROUGH") {
		t.Fatalf("info level should not log PASSTHROUGH, got:\n%s", infoOut)
	}
	for _, want := range []string{"disposition=FORWARDED", "protocol=HTTP/1.1", "method=POST", "host=api.openai.com", "path=/v1/chat/completions", "status=200", "latency_ms=12", "disposition=ERROR"} {
		if !strings.Contains(infoOut, want) {
			t.Errorf("expected %q in info log output:\n%s", want, infoOut)
		}
	}

	// Error level: logs only ERROR.
	var errBuf bytes.Buffer
	errSink := newConsoleSink(&errBuf, "error")
	errSink.Emit(passthrough)
	errSink.Emit(forwarded)
	errSink.Emit(errEv)
	if strings.Contains(errBuf.String(), "FORWARDED") || !strings.Contains(errBuf.String(), "disposition=ERROR") {
		t.Fatalf("error level should only log ERROR events, got:\n%s", errBuf.String())
	}

	// Debug level (--verbose): logs all dispositions in structured key=value format.
	var dbgBuf bytes.Buffer
	dbgSink := newConsoleSink(&dbgBuf, "debug")
	dbgSink.Emit(passthrough)
	dbgSink.Emit(forwarded)
	dbgOut := dbgBuf.String()
	if !strings.Contains(dbgOut, "level=debug disposition=PASSTHROUGH") || !strings.Contains(dbgOut, "level=debug disposition=FORWARDED") {
		t.Fatalf("expected structured debug logs for all dispositions, got:\n%s", dbgOut)
	}
}

func TestConsoleSinkRedactsSensitiveQueryAndBearerInLogs(t *testing.T) {
	var buf bytes.Buffer
	sink := newConsoleSink(&buf, "debug")

	sink.Emit(proxy.TrafficEvent{
		Protocol:     "HTTP/1.1",
		Host:         "api.example.com",
		Method:       "GET",
		Path:         "/v1/items?api_key=sk_live_secret999",
		Status:       502,
		LatencyMS:    4,
		Disposition:  proxy.DispositionError,
		ErrorSummary: `Get "https://api.example.com/v1/items?token=secret123": Bearer super_secret_jwt`,
	})

	out := buf.String()
	for _, secret := range []string{"sk_live_secret999", "secret123", "super_secret_jwt"} {
		if strings.Contains(out, secret) {
			t.Fatalf("sensitive value %q leaked into log output:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "path=/v1/items") {
		t.Fatalf("expected sanitized path without query string, got:\n%s", out)
	}
}
