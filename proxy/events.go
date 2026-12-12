package proxy

import (
	"time"

	"github.com/Rahul-8283/mockforge/store"
)

// Disposition classifies how the proxy handled a connection or request.
type Disposition string

const (
	DispositionPassthrough      Disposition = "PASSTHROUGH"
	DispositionForwarded        Disposition = "FORWARDED"
	DispositionRecorded         Disposition = "RECORDED"
	DispositionReplayed         Disposition = "REPLAYED"
	DispositionAISynth          Disposition = "AI-SYNTH"
	DispositionChaos            Disposition = "CHAOS"
	DispositionWebhookSent      Disposition = "WEBHOOK_SENT"
	DispositionWebhookDuplicate Disposition = "WEBHOOK_DUPLICATE"
	DispositionWebhookFailed    Disposition = "WEBHOOK_FAILED"
	DispositionError            Disposition = "ERROR"
)

// TrafficEvent captures structured telemetry for a handled connection or request.
type TrafficEvent struct {
	Timestamp       time.Time
	Protocol        string
	Host            string
	Method          string
	Path            string
	Status          int
	LatencyMS       int64
	Disposition     Disposition
	ErrorSummary    string
	Fingerprint     string
	ReqHeaders      map[string]string
	ReqBodyPreview  string
	RespHeaders     map[string]string
	RespBodyPreview string
	SSEChunks       []store.StreamChunk
}

// EventSink receives non-blocking proxy telemetry events.
type EventSink interface {
	Emit(TrafficEvent)
}

// EventSinkFunc adapts a function to EventSink.
type EventSinkFunc func(TrafficEvent)

// Emit invokes the underlying function.
func (f EventSinkFunc) Emit(ev TrafficEvent) {
	if f != nil {
		f(ev)
	}
}

type nopSink struct{}

func (nopSink) Emit(TrafficEvent) {}
