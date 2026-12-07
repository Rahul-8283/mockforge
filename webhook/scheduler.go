package webhook

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/state"
)

const (
	defaultWorkers        = 4
	defaultQueueSize      = 256
	defaultRequestTimeout = 5 * time.Second
)

// EventRule configures async webhook dispatch and chaos modifiers for a lifecycle event.
type EventRule struct {
	Event            string `yaml:"event" json:"event"`
	Provider         string `yaml:"provider" json:"provider"`
	Path             string `yaml:"path" json:"path"`
	HeaderName       string `yaml:"header_name,omitempty" json:"header_name,omitempty"`
	DelayMS          int    `yaml:"delay_ms,omitempty" json:"delay_ms,omitempty"`
	JitterMS         int    `yaml:"jitter_ms,omitempty" json:"jitter_ms,omitempty"`
	Duplicate        bool   `yaml:"duplicate,omitempty" json:"duplicate,omitempty"`
	DuplicateCount   int    `yaml:"duplicate_count,omitempty" json:"duplicate_count,omitempty"`
	DuplicateDelayMS int    `yaml:"duplicate_delay_ms,omitempty" json:"duplicate_delay_ms,omitempty"`
	PayloadTemplate  []byte `yaml:"-" json:"-"`
}

// Options configures the asynchronous webhook scheduler.
type Options struct {
	TargetBaseURL  string
	Secrets        map[string]string
	Rules          []EventRule
	Workers        int
	RequestTimeout time.Duration
	EventSink      proxy.EventSink
}

type deliveryJob struct {
	rule        EventRule
	targetURL   string
	contentType string
	rawBody     []byte
	formParams  url.Values
	sigHeader   string
	sigValue    string
	isDuplicate bool
}

// Scheduler dispatches signed local webhook callbacks asynchronously via a bounded worker pool.
type Scheduler struct {
	baseURL string
	secrets map[string]string
	rules   map[string][]EventRule
	client  *http.Client
	sink    proxy.EventSink

	ctx    context.Context
	cancel context.CancelFunc

	jobs chan deliveryJob
	wg   sync.WaitGroup

	mu     sync.Mutex
	closed bool
	timers map[*time.Timer]struct{}
}

// NewScheduler creates and starts a bounded async webhook worker pool linked to rootCtx.
func NewScheduler(rootCtx context.Context, opts Options) *Scheduler {
	if rootCtx == nil {
		rootCtx = context.Background()
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = defaultWorkers
	}
	timeout := opts.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	sink := opts.EventSink
	if sink == nil {
		sink = proxy.EventSinkFunc(nil)
	}

	rulesByEvent := make(map[string][]EventRule)
	for _, r := range opts.Rules {
		key := strings.TrimSpace(r.Event)
		if key == "" {
			continue
		}
		rulesByEvent[key] = append(rulesByEvent[key], r)
	}

	ctx, cancel := context.WithCancel(rootCtx)
	s := &Scheduler{
		baseURL: strings.TrimRight(strings.TrimSpace(opts.TargetBaseURL), "/"),
		secrets: opts.Secrets,
		rules:   rulesByEvent,
		client: &http.Client{
			Timeout: timeout,
			// Explicitly disable proxy env lookup so local webhook callbacks never loop through MockForge.
			Transport: &http.Transport{
				Proxy: nil,
			},
		},
		sink:   sink,
		ctx:    ctx,
		cancel: cancel,
		jobs:   make(chan deliveryJob, defaultQueueSize),
		timers: make(map[*time.Timer]struct{}),
	}

	for i := 0; i < workers; i++ {
		s.wg.Add(1)
		go s.worker()
	}
	return s
}

// Schedule enqueues async webhook deliveries (plus configured chaos delays/duplicates) for event.
func (s *Scheduler) Schedule(event string, entity *state.Entity) {
	if s == nil || s.baseURL == "" || event == "" {
		return
	}
	rules := s.rules[event]
	if len(rules) == 0 {
		return
	}

	for _, rule := range rules {
		s.scheduleRule(rule, event, entity)
	}
}

func (s *Scheduler) scheduleRule(rule EventRule, event string, entity *state.Entity) {
	targetURL := joinTargetURL(s.baseURL, rule.Path)
	rawBody, contentType, formParams := buildHydratedPayload(rule, event, entity)
	secret := s.secrets[strings.ToLower(strings.TrimSpace(rule.Provider))]

	baseDelay := time.Duration(max(0, rule.DelayMS)) * time.Millisecond
	if rule.JitterMS > 0 {
		baseDelay += time.Duration(cryptoRandIntn(rule.JitterMS+1)) * time.Millisecond
	}

	extraDupes := 0
	if rule.Duplicate {
		extraDupes = 1
	}
	if rule.DuplicateCount > 0 {
		extraDupes = rule.DuplicateCount
	}
	dupGap := time.Duration(max(0, rule.DuplicateDelayMS)) * time.Millisecond

	// Compute signature once if duplicates are requested so duplicate deliveries carry identical signatures.
	var cachedSigHdr, cachedSigVal string
	if extraDupes > 0 && secret != "" {
		cachedSigHdr, cachedSigVal, _ = Sign(SignOptions{
			Provider:   rule.Provider,
			Secret:     secret,
			HeaderName: rule.HeaderName,
			TargetURL:  targetURL,
			RawBody:    rawBody,
			FormParams: formParams,
			Timestamp:  time.Now().UTC(),
		})
	}

	s.enqueueDelayed(baseDelay, deliveryJob{
		rule:        rule,
		targetURL:   targetURL,
		contentType: contentType,
		rawBody:     rawBody,
		formParams:  formParams,
		sigHeader:   cachedSigHdr,
		sigValue:    cachedSigVal,
		isDuplicate: false,
	})

	for d := 1; d <= extraDupes; d++ {
		dupDelay := baseDelay + time.Duration(d)*dupGap
		s.enqueueDelayed(dupDelay, deliveryJob{
			rule:        rule,
			targetURL:   targetURL,
			contentType: contentType,
			rawBody:     rawBody,
			formParams:  formParams,
			sigHeader:   cachedSigHdr,
			sigValue:    cachedSigVal,
			isDuplicate: true,
		})
	}
}

func (s *Scheduler) enqueueDelayed(delay time.Duration, job deliveryJob) {
	if delay <= 0 {
		s.enqueueNow(job)
		return
	}

	s.mu.Lock()
	if s.closed || s.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		s.mu.Lock()
		delete(s.timers, timer)
		closed := s.closed
		s.mu.Unlock()
		if !closed {
			s.enqueueNow(job)
		}
	})
	s.timers[timer] = struct{}{}
	s.mu.Unlock()
}

func (s *Scheduler) enqueueNow(job deliveryJob) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.ctx.Err() != nil {
		return
	}

	select {
	case s.jobs <- job:
	default:
		// Drop rather than stalling the proxy if queue is saturated.
		s.emitEvent(job, 0, 0, proxy.DispositionWebhookFailed, "webhook queue full")
	}
}

func (s *Scheduler) worker() {
	defer s.wg.Done()
	for job := range s.jobs {
		if s.ctx.Err() != nil {
			return
		}
		s.deliver(job)
	}
}

func (s *Scheduler) deliver(job deliveryJob) {
	start := time.Now()
	sigHdr, sigVal := job.sigHeader, job.sigValue
	if sigHdr == "" {
		secret := s.secrets[strings.ToLower(strings.TrimSpace(job.rule.Provider))]
		if secret != "" {
			var err error
			sigHdr, sigVal, err = Sign(SignOptions{
				Provider:   job.rule.Provider,
				Secret:     secret,
				HeaderName: job.rule.HeaderName,
				TargetURL:  job.targetURL,
				RawBody:    job.rawBody,
				FormParams: job.formParams,
				Timestamp:  time.Now().UTC(),
			})
			if err != nil {
				s.emitEvent(job, 0, time.Since(start).Milliseconds(), proxy.DispositionWebhookFailed, err.Error())
				return
			}
		}
	}

	req, err := http.NewRequestWithContext(s.ctx, http.MethodPost, job.targetURL, bytes.NewReader(job.rawBody))
	if err != nil {
		s.emitEvent(job, 0, time.Since(start).Milliseconds(), proxy.DispositionWebhookFailed, err.Error())
		return
	}
	req.Header.Set("Content-Type", job.contentType)
	if sigHdr != "" {
		req.Header.Set(sigHdr, sigVal)
	}

	resp, err := s.client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		s.emitEvent(job, 0, latency, proxy.DispositionWebhookFailed, err.Error())
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		s.emitEvent(job, resp.StatusCode, latency, proxy.DispositionWebhookFailed, fmt.Sprintf("HTTP %d", resp.StatusCode))
		return
	}

	disp := proxy.DispositionWebhookSent
	if job.isDuplicate {
		disp = proxy.DispositionWebhookDuplicate
	}
	s.emitEvent(job, resp.StatusCode, latency, disp, "")
}

func (s *Scheduler) emitEvent(job deliveryJob, status int, latencyMS int64, disp proxy.Disposition, errSummary string) {
	host := ""
	path := job.rule.Path
	if u, err := url.Parse(job.targetURL); err == nil {
		host = u.Host
		path = u.Path
	}
	s.sink.Emit(proxy.TrafficEvent{
		Timestamp:    time.Now().UTC(),
		Protocol:     "WEBHOOK",
		Host:         host,
		Method:       http.MethodPost,
		Path:         path,
		Status:       status,
		LatencyMS:    latencyMS,
		Disposition:  disp,
		ErrorSummary: errSummary,
	})
}

// Shutdown stops all pending timers, drains active workers up to ctx, and cancels remaining work on timeout.
func (s *Scheduler) Shutdown(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		for timer := range s.timers {
			timer.Stop()
			delete(s.timers, timer)
		}
		close(s.jobs)
	}
	s.mu.Unlock()

	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		s.cancel()
		s.client.CloseIdleConnections()
		return nil
	case <-ctx.Done():
		s.cancel()
		<-done
		s.client.CloseIdleConnections()
		return ctx.Err()
	}
}

func buildHydratedPayload(rule EventRule, event string, entity *state.Entity) (rawBody []byte, contentType string, formParams url.Values) {
	if strings.EqualFold(rule.Provider, ProviderTwilio) {
		vals := url.Values{}
		vals.Set("EventType", event)
		if entity != nil {
			vals.Set("MessageSid", entity.ID)
			vals.Set("MessageStatus", entity.Status)
		}
		encoded := vals.Encode()
		return []byte(encoded), "application/x-www-form-urlencoded", vals
	}

	if len(rule.PayloadTemplate) > 0 && entity != nil {
		hydrated := state.HydrateResponseJSON(rule.PayloadTemplate, entity)
		return hydrated, "application/json", nil
	}

	var evtID [6]byte
	_, _ = rand.Read(evtID[:])
	payload := map[string]any{
		"id":         "evt_" + hex.EncodeToString(evtID[:]),
		"event":      event,
		"created_at": time.Now().UTC().Unix(),
	}
	if entity != nil {
		payload["payload"] = map[string]any{
			"entity": entity.ToJSONMap(),
		}
	}
	b, _ := json.Marshal(payload)
	return b, "application/json", nil
}

func joinTargetURL(base, path string) string {
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	if path == "" {
		return base
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return base + path
}

func cryptoRandIntn(n int) int {
	if n <= 1 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}
