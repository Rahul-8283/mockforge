package proxy

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Rahul-8283/mockforge/chaos"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/matcher"
	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/state"
	"github.com/Rahul-8283/mockforge/store"
	"github.com/Rahul-8283/mockforge/synth"
)

// WebhookScheduler schedules asynchronous local webhook callbacks for lifecycle events.
type WebhookScheduler interface {
	Schedule(event string, entity *state.Entity)
}

// ResponseSynthesizer generates schema-validated synthetic cassettes on cache misses.
type ResponseSynthesizer interface {
	Synthesize(ctx context.Context, req synth.SynthesisRequest) (*store.Cassette, error)
}

// ReRecordController tracks fingerprints armed for a single one-shot upstream re-record bypass.
type ReRecordController struct {
	mu      sync.Mutex
	pending map[string]struct{}
}

// NewReRecordController creates a thread-safe ReRecordController.
func NewReRecordController() *ReRecordController {
	return &ReRecordController{pending: make(map[string]struct{})}
}

// MarkNext arms fingerprint so the very next matching request bypasses replay cache and re-records upstream.
func (r *ReRecordController) MarkNext(fingerprint string) {
	if r == nil || fingerprint == "" {
		return
	}
	r.mu.Lock()
	r.pending[fingerprint] = struct{}{}
	r.mu.Unlock()
}

// Consume checks and clears a pending one-shot re-record flag for fingerprint.
func (r *ReRecordController) Consume(fingerprint string) bool {
	if r == nil || fingerprint == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.pending[fingerprint]; ok {
		delete(r.pending, fingerprint)
		return true
	}
	return false
}

// PipelineOptions configures the record, scrub, replay, state, webhook, chaos, and synthesis middleware.
type PipelineOptions struct {
	Mode                 config.Mode
	FastStream           bool
	Strict               bool
	OfflineSynthFallback bool
	Canonicalizer        *matcher.Canonicalizer
	Scrubber             *redact.Scrubber
	Store                *store.Store
	State                *state.Registry
	Webhooks             WebhookScheduler
	Chaos                *chaos.Engine
	Synthesizer          ResponseSynthesizer
	ReRecord             *ReRecordController
	EventSink            EventSink
}

// NewRecordReplayInterceptor returns an Options.Interceptor middleware that performs
// semantic fingerprinting, in-memory secret scrubbing, cassette persistence, and timed offline replay.
func NewRecordReplayInterceptor(opts PipelineOptions) func(next http.Handler) http.Handler {
	mode := opts.Mode
	if mode == "" {
		mode = config.ModeAuto
	}
	canon := opts.Canonicalizer
	if canon == nil {
		canon = matcher.NewCanonicalizer(matcher.Options{})
	}
	scrubber := opts.Scrubber
	if scrubber == nil {
		scrubber = redact.New()
	}
	sink := opts.EventSink
	if sink == nil {
		sink = nopSink{}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if opts.Store == nil {
				next.ServeHTTP(w, r)
				return
			}

			start := time.Now()
			reqBody, err := readAndRestoreBody(r)
			if err != nil {
				http.Error(w, "failed to read request body", http.StatusBadRequest)
				return
			}

			cr := canon.Canonicalize(r, reqBody)
			reRecordHit := opts.ReRecord != nil && opts.ReRecord.Consume(cr.Fingerprint)

			if !reRecordHit && (mode == config.ModeReplay || mode == config.ModeAuto) {
				cassette, found, err := opts.Store.Get(r.Context(), cr.Fingerprint)
				if err != nil {
					http.Error(w, "cassette store lookup failed", http.StatusBadGateway)
					sink.Emit(TrafficEvent{
						Timestamp:    time.Now().UTC(),
						Protocol:     r.Proto,
						Host:         cr.Host,
						Method:       cr.Method,
						Path:         cr.RawPath,
						Status:       http.StatusBadGateway,
						LatencyMS:    time.Since(start).Milliseconds(),
						Disposition:  DispositionError,
						ErrorSummary: err.Error(),
					})
					return
				}
				if found || opts.State != nil {
					var rawQuery string
					if r.URL != nil {
						rawQuery = r.URL.RawQuery
					}

					var dec chaos.Decision
					if opts.Chaos != nil && (found || mode == config.ModeReplay) {
						dec = opts.Chaos.EvaluatePreResponse(r.Context(), cr.Method, cr.Host, cr.RawPath, cr.RouteTemplate)
						if dec.Aborted {
							return
						}
						if dec.InjectStatus != 0 {
							chaos.WriteStatusFault(w, dec)
							sink.Emit(TrafficEvent{
								Timestamp:    time.Now().UTC(),
								Protocol:     r.Proto,
								Host:         cr.Host,
								Method:       cr.Method,
								Path:         cr.RawPath,
								Status:       dec.InjectStatus,
								LatencyMS:    time.Since(start).Milliseconds(),
								Disposition:  DispositionChaos,
								ErrorSummary: "chaos rule " + dec.Rule.Name,
								Fingerprint:  cr.Fingerprint,
							})
							return
						}
					}

					if opts.State != nil {
						var templateBody []byte
						if found && !cassette.Response.Streaming {
							templateBody, _ = store.DecodePayload(cassette.Response.Body, cassette.Response.BodyEncoding)
						}
						stateRes := opts.State.HandleRequest(state.RequestInput{
							Method:        cr.Method,
							RawPath:       cr.RawPath,
							RawQuery:      rawQuery,
							RouteTemplate: cr.RouteTemplate,
							RouteParams:   cr.RouteParams,
							Body:          reqBody,
						}, templateBody)
						if stateRes.Handled {
							if stateRes.Event != "" && opts.Webhooks != nil && stateRes.StatusCode >= 200 && stateRes.StatusCode < 300 {
								opts.Webhooks.Schedule(stateRes.Event, stateRes.Entity)
							}
							status, disp := writeStateResponse(w, r, stateRes, dec)
							sink.Emit(TrafficEvent{
								Timestamp:       time.Now().UTC(),
								Protocol:        r.Proto,
								Host:            cr.Host,
								Method:          cr.Method,
								Path:            cr.RawPath,
								Status:          status,
								LatencyMS:       time.Since(start).Milliseconds(),
								Disposition:     disp,
								Fingerprint:     cr.Fingerprint,
								RespHeaders:     cloneStringMap(stateRes.Headers),
								RespBodyPreview: truncatePreview(string(stateRes.Body), maxEventPreviewBytes),
							})
							return
						}
					}

					if found {
						status, disp := serveReplay(w, r, cassette, opts.FastStream, dec)
						sink.Emit(cassetteTrafficEvent(r.Proto, cr, status, time.Since(start).Milliseconds(), disp, cassette))
						return
					}
				}
				if mode == config.ModeReplay {
					if opts.Synthesizer != nil && !opts.Strict {
						serveSynthesizedMiss(w, r, cr, reqBody, opts, sink, start)
						return
					}
					serveReplayMiss(w, r, canon, cr, opts.Store, sink, opts.Strict, start)
					return
				}
				if mode == config.ModeAuto && opts.OfflineSynthFallback && opts.Synthesizer != nil && !opts.Strict {
					serveSynthesizedMiss(w, r, cr, reqBody, opts, sink, start)
					return
				}
			}

			// ModeRecord or ModeAuto cache miss: forward upstream and capture response.
			cw := newCaptureResponseWriter(w, opts.Store.MaxCaptureBytes())
			next.ServeHTTP(cw, r)

			if cw.overflowed {
				sink.Emit(TrafficEvent{
					Timestamp:    time.Now().UTC(),
					Protocol:     r.Proto,
					Host:         cr.Host,
					Method:       cr.Method,
					Path:         cr.RawPath,
					Status:       cw.status,
					LatencyMS:    time.Since(start).Milliseconds(),
					Disposition:  DispositionForwarded,
					ErrorSummary: "response exceeded max_capture_bytes; cassette capture skipped",
				})
				return
			}
			if cw.aborted || cw.status == 0 {
				return
			}
			// Preserve existing valid cassettes if a TUI one-shot re-record fails because upstream is offline.
			if reRecordHit && cw.status == http.StatusBadGateway && strings.TrimSpace(cw.bodyBuf.String()) == "upstream request failed" {
				return
			}

			cassette, err := buildScrubbedCassette(r, cr, reqBody, cw, scrubber)
			if err != nil {
				return
			}
			saveCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := opts.Store.Save(saveCtx, cassette); err != nil {
				sink.Emit(TrafficEvent{
					Timestamp:    time.Now().UTC(),
					Protocol:     r.Proto,
					Host:         cr.Host,
					Method:       cr.Method,
					Path:         cr.RawPath,
					Status:       cw.status,
					LatencyMS:    time.Since(start).Milliseconds(),
					Disposition:  DispositionError,
					ErrorSummary: "save cassette: " + err.Error(),
				})
				return
			}

			sink.Emit(cassetteTrafficEvent(r.Proto, cr, cw.status, time.Since(start).Milliseconds(), DispositionRecorded, cassette))
		})
	}
}

func readAndRestoreBody(r *http.Request) ([]byte, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil
	}
	body, err := io.ReadAll(r.Body)
	_ = r.Body.Close()
	if err != nil {
		return nil, err
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(body)), nil
	}
	return body, nil
}

func writeStateResponse(w http.ResponseWriter, r *http.Request, res state.HandleResult, dec chaos.Decision) (int, Disposition) {
	if dec.TCPResetMidBody {
		chaos.ServeMidBodyTCPReset(w, r, res.StatusCode, res.Headers, res.Body)
		return res.StatusCode, DispositionChaos
	}

	body := res.Body
	disp := DispositionReplayed
	if dec.MalformedJSON {
		body = chaos.CorruptJSON(body)
		disp = DispositionChaos
	}

	for k, v := range res.Headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(res.StatusCode)
	if len(body) > 0 {
		_, _ = w.Write(body)
	}
	return res.StatusCode, disp
}

func serveReplay(w http.ResponseWriter, r *http.Request, c *store.Cassette, fastStream bool, dec chaos.Decision) (int, Disposition) {
	status := c.Response.Status
	if status == 0 {
		status = http.StatusOK
	}

	for k, v := range c.Response.Headers {
		lower := strings.ToLower(strings.TrimSpace(k))
		if lower == "content-length" || lower == "content-encoding" || lower == "transfer-encoding" {
			continue
		}
		if _, isHop := hopByHopHeaders[lower]; isHop {
			continue
		}
		w.Header().Set(k, v)
	}

	if c.Response.Streaming {
		w.WriteHeader(status)
		flusher, canFlush := w.(http.Flusher)
		if canFlush {
			flusher.Flush()
		}
		for idx, chunk := range c.Response.Chunks {
			if !fastStream && chunk.DeltaMS > 0 {
				timer := time.NewTimer(time.Duration(chunk.DeltaMS) * time.Millisecond)
				select {
				case <-timer.C:
				case <-r.Context().Done():
					timer.Stop()
					return status, DispositionReplayed
				}
			}
			if _, err := w.Write([]byte(chunk.Data)); err != nil {
				return status, DispositionReplayed
			}
			if canFlush {
				flusher.Flush()
			}
			if dec.SSEDropAtChunk > 0 && idx+1 >= dec.SSEDropAtChunk && idx+1 < len(c.Response.Chunks) {
				chaos.AbortConnection(w, r)
				return status, DispositionChaos
			}
		}
		return status, DispositionReplayed
	}

	bodyBytes, err := store.DecodePayload(c.Response.Body, c.Response.BodyEncoding)
	if err != nil {
		http.Error(w, "corrupt cassette response payload", http.StatusBadGateway)
		return http.StatusBadGateway, DispositionError
	}
	if dec.TCPResetMidBody {
		chaos.ServeMidBodyTCPReset(w, r, status, nil, bodyBytes)
		return status, DispositionChaos
	}

	disp := DispositionReplayed
	if dec.MalformedJSON {
		bodyBytes = chaos.CorruptJSON(bodyBytes)
		disp = DispositionChaos
	}

	w.Header().Set("Content-Length", strconv.Itoa(len(bodyBytes)))
	w.WriteHeader(status)
	if len(bodyBytes) > 0 {
		_, _ = w.Write(bodyBytes)
	}
	return status, disp
}

func serveReplayMiss(
	w http.ResponseWriter,
	r *http.Request,
	canon *matcher.Canonicalizer,
	cr matcher.CanonicalRequest,
	st *store.Store,
	sink EventSink,
	strict bool,
	start time.Time,
) {
	diag, err := canon.DiagnoseMiss(r.Context(), cr, st)
	msg := ""
	if err != nil {
		msg = "replay miss (diagnostic error: " + err.Error() + ")"
	} else {
		msg = diag.Format()
	}

	errSummary := "replay cache miss"
	if strict {
		w.Header().Set("X-MockForge-Replay-Strict", "true")
		msg = "[strict] " + msg
		errSummary = "strict replay cache miss"
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusBadGateway)
	_, _ = io.WriteString(w, msg+"\n")

	sink.Emit(TrafficEvent{
		Timestamp:    time.Now().UTC(),
		Protocol:     r.Proto,
		Host:         cr.Host,
		Method:       cr.Method,
		Path:         cr.RawPath,
		Status:       http.StatusBadGateway,
		LatencyMS:    time.Since(start).Milliseconds(),
		Disposition:  DispositionError,
		ErrorSummary: errSummary,
	})
}

type capturedChunk struct {
	deltaMS int64
	data    []byte
}

type captureResponseWriter struct {
	w          http.ResponseWriter
	flusher    http.Flusher
	maxBytes   int64
	status     int
	streaming  bool
	aborted    bool
	overflowed bool

	headers     http.Header
	bodyBuf     bytes.Buffer
	chunks      []capturedChunk
	lastWriteAt time.Time
}

func newCaptureResponseWriter(w http.ResponseWriter, maxBytes int64) *captureResponseWriter {
	if maxBytes <= 0 {
		maxBytes = store.DefaultMaxCaptureBytes
	}
	flusher, _ := w.(http.Flusher)
	return &captureResponseWriter{
		w:        w,
		flusher:  flusher,
		maxBytes: maxBytes,
	}
}

func (cw *captureResponseWriter) Header() http.Header {
	return cw.w.Header()
}

func (cw *captureResponseWriter) Unwrap() http.ResponseWriter {
	return cw.w
}

func (cw *captureResponseWriter) MarkStreamAborted(_ error) {
	cw.aborted = true
}

func (cw *captureResponseWriter) WriteHeader(statusCode int) {
	if cw.status != 0 {
		return
	}
	cw.status = statusCode
	cw.headers = cw.w.Header().Clone()
	cw.streaming = isStreamingHeader(cw.headers)
	cw.lastWriteAt = time.Now()
	cw.w.WriteHeader(statusCode)
}

func (cw *captureResponseWriter) Write(p []byte) (int, error) {
	if cw.status == 0 {
		cw.WriteHeader(http.StatusOK)
	}
	n, err := cw.w.Write(p)
	if err != nil {
		cw.aborted = true
	}
	if n > 0 && !cw.aborted && !cw.overflowed {
		if cw.streaming {
			now := time.Now()
			delta := now.Sub(cw.lastWriteAt).Milliseconds()
			if delta < 0 {
				delta = 0
			}
			cw.lastWriteAt = now
			cw.chunks = append(cw.chunks, capturedChunk{
				deltaMS: delta,
				data:    bytes.Clone(p[:n]),
			})
		} else {
			if int64(cw.bodyBuf.Len()+n) > cw.maxBytes {
				cw.overflowed = true
				cw.bodyBuf.Reset()
			} else {
				cw.bodyBuf.Write(p[:n])
			}
		}
	}
	return n, err
}

func (cw *captureResponseWriter) Flush() {
	if cw.flusher != nil {
		cw.flusher.Flush()
	}
}

func isStreamingHeader(h http.Header) bool {
	ct := h.Get("Content-Type")
	if ct == "" {
		return false
	}
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mt = strings.ToLower(strings.TrimSpace(ct))
	} else {
		mt = strings.ToLower(mt)
	}
	return mt == "text/event-stream" || mt == "application/x-ndjson"
}

func buildScrubbedCassette(
	r *http.Request,
	cr matcher.CanonicalRequest,
	reqBody []byte,
	cw *captureResponseWriter,
	scrubber *redact.Scrubber,
) (*store.Cassette, error) {
	scrubbedReqHeaders := flattenHeader(scrubber.ScrubHeaders(r.Header))
	reqCT := r.Header.Get("Content-Type")
	scrubbedReqBody := scrubber.ScrubBody(reqCT, reqBody)
	reqBodyStr, reqBodyEnc := store.EncodePayload(reqCT, scrubbedReqBody)

	rawQuery := ""
	if r.URL != nil {
		rawQuery = scrubber.ScrubQuery(r.URL.RawQuery)
	}

	rawRespHeaders := flattenHeader(cw.headers)
	respEncoding := headerValueCI(rawRespHeaders, "Content-Encoding")
	respCT := headerValueCI(rawRespHeaders, "Content-Type")
	cleanRespHeaders := store.StripStaleEncodingHeaders(rawRespHeaders)
	scrubbedRespHeaders := scrubber.ScrubHeaderMap(cleanRespHeaders)

	respRecord := store.RecordedResponse{
		Status:    cw.status,
		Headers:   scrubbedRespHeaders,
		Streaming: cw.streaming,
	}

	if cw.streaming {
		chunks := make([]store.StreamChunk, 0, len(cw.chunks))
		for _, ch := range cw.chunks {
			scrubbedChunk := scrubber.ScrubSSEChunk(ch.data)
			chunks = append(chunks, store.StreamChunk{
				DeltaMS: ch.deltaMS,
				Data:    string(scrubbedChunk),
			})
		}
		respRecord.Chunks = chunks
	} else {
		plainBody, err := store.DecompressBody(respEncoding, cw.bodyBuf.Bytes())
		if err != nil {
			return nil, err
		}
		scrubbedRespBody := scrubber.ScrubBody(respCT, plainBody)
		bodyStr, bodyEnc := store.EncodePayload(respCT, scrubbedRespBody)
		respRecord.Body = bodyStr
		respRecord.BodyEncoding = bodyEnc
	}

	return &store.Cassette{
		Version:       1,
		Fingerprint:   cr.Fingerprint,
		Host:          cr.Host,
		RouteTemplate: cr.RouteTemplate,
		Source:        "recorded",
		Scrubbed:      true,
		RecordedAt:    time.Now().UTC().Format(time.RFC3339),
		Request: store.RecordedRequest{
			Method:       cr.Method,
			Path:         cr.RawPath,
			Query:        rawQuery,
			Headers:      scrubbedReqHeaders,
			Body:         reqBodyStr,
			BodyEncoding: reqBodyEnc,
		},
		Response: respRecord,
	}, nil
}

func flattenHeader(h http.Header) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, vals := range h {
		if len(vals) > 0 {
			out[k] = strings.Join(vals, ", ")
		}
	}
	return out
}

func headerValueCI(h map[string]string, name string) string {
	for k, v := range h {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

func serveSynthesizedMiss(
	w http.ResponseWriter,
	r *http.Request,
	cr matcher.CanonicalRequest,
	reqBody []byte,
	opts PipelineOptions,
	sink EventSink,
	start time.Time,
) {
	rawQuery := ""
	if r.URL != nil {
		rawQuery = r.URL.RawQuery
	}
	synthCassette, synthErr := opts.Synthesizer.Synthesize(r.Context(), synth.SynthesisRequest{
		Canonical:  cr,
		RawHeaders: r.Header,
		RawQuery:   rawQuery,
		RawBody:    reqBody,
	})
	if synthErr != nil {
		http.Error(w, "synthesis failed: "+synthErr.Error(), http.StatusBadGateway)
		sink.Emit(TrafficEvent{
			Timestamp:    time.Now().UTC(),
			Protocol:     r.Proto,
			Host:         cr.Host,
			Method:       cr.Method,
			Path:         cr.RawPath,
			Status:       http.StatusBadGateway,
			LatencyMS:    time.Since(start).Milliseconds(),
			Disposition:  DispositionError,
			ErrorSummary: "synthesis failed: " + synthErr.Error(),
		})
		return
	}
	status, _ := serveReplay(w, r, synthCassette, opts.FastStream, chaos.Decision{})
	sink.Emit(cassetteTrafficEvent(r.Proto, cr, status, time.Since(start).Milliseconds(), DispositionAISynth, synthCassette))
}

const maxEventPreviewBytes = 4096

func cassetteTrafficEvent(
	proto string,
	cr matcher.CanonicalRequest,
	status int,
	latencyMS int64,
	disp Disposition,
	c *store.Cassette,
) TrafficEvent {
	ev := TrafficEvent{
		Timestamp:   time.Now().UTC(),
		Protocol:    proto,
		Host:        cr.Host,
		Method:      cr.Method,
		Path:        cr.RawPath,
		Status:      status,
		LatencyMS:   latencyMS,
		Disposition: disp,
		Fingerprint: cr.Fingerprint,
	}
	if c == nil {
		return ev
	}
	ev.ReqHeaders = cloneStringMap(c.Request.Headers)
	ev.ReqBodyPreview = truncatePreview(c.Request.Body, maxEventPreviewBytes)
	ev.RespHeaders = cloneStringMap(c.Response.Headers)
	ev.RespBodyPreview = truncatePreview(c.Response.Body, maxEventPreviewBytes)
	if len(c.Response.Chunks) > 0 {
		ev.SSEChunks = append([]store.StreamChunk(nil), c.Response.Chunks...)
	}
	return ev
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func truncatePreview(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "\n... [truncated]"
}
