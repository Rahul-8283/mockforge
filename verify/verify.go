package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/store"
)

// RouteVerdict classifies the outcome of verifying a single route sample.
type RouteVerdict string

const (
	VerdictClean   RouteVerdict = "CLEAN"
	VerdictDrift   RouteVerdict = "DRIFT"
	VerdictSkipped RouteVerdict = "SKIPPED"
	VerdictError   RouteVerdict = "ERROR"
)

// Options configures a live API schema drift verification run.
type Options struct {
	Store            *store.Store
	Config           config.VerifyConfig
	HostFilter       string
	AllowMutating    bool
	Strict           bool
	Scheme           string            // Defaults to "https".
	BaseURLOverrides map[string]string // Optional host -> base URL overrides (useful in tests).
	HTTPClient       *http.Client
	LookupEnv        func(string) string
	Now              func() time.Time
}

// RouteResult captures the baseline, live probe result, and drift findings for a sampled route.
type RouteResult struct {
	Host           string       `json:"host"`
	Method         string       `json:"method"`
	RouteTemplate  string       `json:"route_template"`
	Fingerprint    string       `json:"fingerprint"`
	BaselineStatus int          `json:"baseline_status"`
	LiveStatus     int          `json:"live_status,omitempty"`
	Verdict        RouteVerdict `json:"verdict"`
	Breaking       bool         `json:"breaking"`
	Findings       []Finding    `json:"findings,omitempty"`
	Message        string       `json:"message,omitempty"`
}

// Report summarizes a complete `mockforge verify` execution.
type Report struct {
	RunAt         string        `json:"run_at"`
	HostFilter    string        `json:"host_filter,omitempty"`
	Strict        bool          `json:"strict"`
	AllowMutating bool          `json:"allow_mutating"`
	TotalRoutes   int           `json:"total_routes"`
	CleanCount    int           `json:"clean_count"`
	DriftCount    int           `json:"drift_count"`
	BreakingCount int           `json:"breaking_count"`
	SkippedCount  int           `json:"skipped_count"`
	ErrorCount    int           `json:"error_count"`
	Passed        bool          `json:"passed"`
	Routes        []RouteResult `json:"routes"`
}

// Run executes controlled live API verification against recorded cassettes and logs
// an audit record in SQLite `verify_runs`.
func Run(ctx context.Context, opts Options) (*Report, error) {
	if opts.Store == nil {
		return nil, errors.New("verify requires a non-nil store.Store")
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	lookupEnv := opts.LookupEnv
	if lookupEnv == nil {
		lookupEnv = os.Getenv
	}
	scheme := strings.ToLower(strings.TrimSpace(opts.Scheme))
	if scheme == "" {
		scheme = "https"
	}
	cli := opts.HTTPClient
	if cli == nil {
		cli = &http.Client{
			Timeout: 20 * time.Second,
			Transport: &http.Transport{
				Proxy: nil, // Bypass ambient MockForge MITM proxy when probing upstream directly.
			},
		}
	}

	cassettes, err := opts.Store.ListCassettes(ctx)
	if err != nil {
		return nil, fmt.Errorf("list cassettes for verify: %w", err)
	}

	samples := selectSamples(cassettes, opts.HostFilter, opts.Config.SamplePerRoute)

	report := &Report{
		RunAt:         nowFn().UTC().Format(time.RFC3339),
		HostFilter:    strings.TrimSpace(opts.HostFilter),
		Strict:        opts.Strict,
		AllowMutating: opts.AllowMutating,
		TotalRoutes:   len(samples),
		Routes:        make([]RouteResult, 0, len(samples)),
	}

	for _, c := range samples {
		res := verifySingleSample(ctx, c, opts, cli, scheme, lookupEnv)
		report.Routes = append(report.Routes, res)
		switch res.Verdict {
		case VerdictClean:
			report.CleanCount++
		case VerdictDrift:
			report.DriftCount++
			if res.Breaking {
				report.BreakingCount++
			}
		case VerdictSkipped:
			report.SkippedCount++
		case VerdictError:
			report.ErrorCount++
		}
	}

	report.Passed = !opts.Strict || (report.BreakingCount == 0 && report.ErrorCount == 0)

	summaryBytes, err := json.Marshal(report)
	if err == nil {
		_, _ = opts.Store.SaveVerifyRun(ctx, store.VerifyRunRecord{
			RunAt:       report.RunAt,
			HostFilter:  report.HostFilter,
			TotalRoutes: report.TotalRoutes,
			CleanCount:  report.CleanCount,
			DriftCount:  report.DriftCount,
			ErrorCount:  report.ErrorCount,
			Strict:      report.Strict,
			Passed:      report.Passed,
			SummaryJSON: string(summaryBytes),
		})
	}

	return report, nil
}

type routeKey struct {
	host     string
	method   string
	template string
}

func selectSamples(cassettes []*store.Cassette, hostFilter string, samplePerRoute int) []*store.Cassette {
	if samplePerRoute <= 0 {
		samplePerRoute = 1
	}
	hostFilter = strings.ToLower(strings.TrimSpace(hostFilter))

	grouped := make(map[routeKey][]*store.Cassette)
	for _, c := range cassettes {
		if c == nil || c.Response.Streaming {
			continue
		}
		host := strings.ToLower(strings.TrimSpace(c.Host))
		if hostFilter != "" && host != hostFilter {
			continue
		}
		k := routeKey{
			host:     host,
			method:   strings.ToUpper(strings.TrimSpace(c.Request.Method)),
			template: c.RouteTemplate,
		}
		grouped[k] = append(grouped[k], c)
	}

	keys := make([]routeKey, 0, len(grouped))
	for k := range grouped {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].host != keys[j].host {
			return keys[i].host < keys[j].host
		}
		if keys[i].method != keys[j].method {
			return keys[i].method < keys[j].method
		}
		return keys[i].template < keys[j].template
	})

	selected := make([]*store.Cassette, 0, len(keys))
	for _, k := range keys {
		list := grouped[k]
		sort.Slice(list, func(i, j int) bool {
			return list[i].Fingerprint < list[j].Fingerprint
		})
		limit := min(samplePerRoute, len(list))
		selected = append(selected, list[:limit]...)
	}
	return selected
}

func verifySingleSample(
	ctx context.Context,
	c *store.Cassette,
	opts Options,
	cli *http.Client,
	scheme string,
	lookupEnv func(string) string,
) RouteResult {
	method := strings.ToUpper(strings.TrimSpace(c.Request.Method))
	res := RouteResult{
		Host:           c.Host,
		Method:         method,
		RouteTemplate:  c.RouteTemplate,
		Fingerprint:    c.Fingerprint,
		BaselineStatus: c.Response.Status,
	}

	if !opts.AllowMutating && !isSafeRoute(method, c.RouteTemplate, opts.Config.SafeRoutes) {
		res.Verdict = VerdictSkipped
		res.Message = fmt.Sprintf("skipped mutating %s route (pass --allow-mutating to verify live)", method)
		return res
	}

	rehydrated, err := RehydrateRequest(c, opts.Config, lookupEnv)
	if err != nil {
		res.Verdict = VerdictError
		res.Breaking = opts.Strict
		res.Message = err.Error()
		return res
	}

	targetURL := buildTargetURL(scheme, c.Host, c.Request.Path, rehydrated.Query, opts.BaseURLOverrides)
	reqBody, err := store.DecodePayload(c.Request.Body, c.Request.BodyEncoding)
	if err != nil {
		res.Verdict = VerdictError
		res.Breaking = true
		res.Message = fmt.Sprintf("decode recorded request body: %v", err)
		return res
	}

	var bodyReader io.Reader
	if len(reqBody) > 0 && method != http.MethodGet && method != http.MethodHead {
		bodyReader = bytes.NewReader(reqBody)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		res.Verdict = VerdictError
		res.Breaking = true
		res.Message = fmt.Sprintf("build live request: %v", err)
		return res
	}
	for k, v := range rehydrated.Headers {
		lower := strings.ToLower(strings.TrimSpace(k))
		if lower == "content-length" || lower == "host" || lower == "accept-encoding" || lower == "connection" {
			continue
		}
		httpReq.Header.Set(k, v)
	}

	httpResp, err := cli.Do(httpReq)
	if err != nil {
		res.Verdict = VerdictError
		res.Breaking = true
		res.Message = fmt.Sprintf("live request failed: %v", err)
		return res
	}
	liveBody, readErr := io.ReadAll(httpResp.Body)
	_ = httpResp.Body.Close()
	if readErr != nil {
		res.Verdict = VerdictError
		res.Breaking = true
		res.Message = fmt.Sprintf("read live response: %v", readErr)
		return res
	}
	res.LiveStatus = httpResp.StatusCode

	var findings []Finding
	if httpResp.StatusCode != c.Response.Status {
		findings = append(findings, Finding{
			Kind:         DriftStatusChanged,
			Path:         "$status",
			ExpectedType: fmt.Sprintf("%d", c.Response.Status),
			ActualType:   fmt.Sprintf("%d", httpResp.StatusCode),
			Message:      fmt.Sprintf("HTTP status changed from %d to %d", c.Response.Status, httpResp.StatusCode),
			Breaking:     true,
		})
	}

	baseBody, err := store.DecodePayload(c.Response.Body, c.Response.BodyEncoding)
	if err != nil {
		res.Verdict = VerdictError
		res.Breaking = true
		res.Message = fmt.Sprintf("decode baseline response body: %v", err)
		return res
	}

	if len(bytes.TrimSpace(baseBody)) > 0 {
		baseAST, baseErr := BuildASTFromJSON(baseBody)
		if baseErr == nil {
			if rec, found, schErr := opts.Store.GetSchemaRecord(ctx, c.Host, method, c.RouteTemplate, store.SchemaKindResponse); schErr == nil && found {
				baseAST = MergeSchemaOptionality(baseAST, []byte(rec.SchemaJSON))
			}

			liveAST, liveErr := BuildASTFromJSON(liveBody)
			if liveErr != nil {
				findings = append(findings, Finding{
					Kind:       DriftNonJSONResponse,
					Path:       "$",
					ActualType: strings.TrimSpace(httpResp.Header.Get("Content-Type")),
					Message:    fmt.Sprintf("live endpoint returned non-JSON response (%v)", liveErr),
					Breaking:   true,
				})
			} else {
				findings = append(findings, DiffAST(baseAST, liveAST, opts.Config)...)
			}
		}
	}

	if len(findings) == 0 {
		res.Verdict = VerdictClean
		return res
	}

	res.Verdict = VerdictDrift
	res.Findings = findings
	for _, f := range findings {
		if f.Breaking {
			res.Breaking = true
			break
		}
	}
	res.Message = summarizeFindings(findings)
	return res
}

func isSafeRoute(method, routeTemplate string, configuredSafe []string) bool {
	if method == http.MethodGet || method == http.MethodHead {
		return true
	}
	full := method + " " + routeTemplate
	for _, rule := range configuredSafe {
		trimmed := strings.TrimSpace(rule)
		if trimmed == "" {
			continue
		}
		if strings.EqualFold(trimmed, full) || trimmed == routeTemplate {
			return true
		}
	}
	return false
}

func buildTargetURL(scheme, host, rawPath, rawQuery string, overrides map[string]string) string {
	path := rawPath
	if path == "" || !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if len(overrides) > 0 {
		for k, base := range overrides {
			if strings.EqualFold(strings.TrimSpace(k), strings.TrimSpace(host)) {
				u := strings.TrimRight(base, "/") + path
				if rawQuery != "" {
					u += "?" + rawQuery
				}
				return u
			}
		}
	}
	u := scheme + "://" + host + path
	if rawQuery != "" {
		u += "?" + rawQuery
	}
	return u
}

func summarizeFindings(findings []Finding) string {
	parts := make([]string, 0, len(findings))
	for _, f := range findings {
		parts = append(parts, fmt.Sprintf("%s(%s)", f.Kind, f.Path))
	}
	return strings.Join(parts, ", ")
}

// FormatText writes a readable terminal summary table of the verification report.
func FormatText(w io.Writer, rep *Report) error {
	if rep == nil {
		return errors.New("verify report is nil")
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "VERDICT\tHOST\tROUTE\tSTATUS\tDETAILS")
	for _, r := range rep.Routes {
		statusCell := fmt.Sprintf("%d", r.BaselineStatus)
		if r.LiveStatus != 0 {
			statusCell = fmt.Sprintf("%d->%d", r.BaselineStatus, r.LiveStatus)
		}
		route := strings.TrimSpace(r.Method + " " + r.RouteTemplate)
		details := r.Message
		if details == "" && r.Verdict == VerdictClean {
			details = "ok"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Verdict, r.Host, route, statusCell, details)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(
		w,
		"\nSummary: total=%d clean=%d drift=%d breaking=%d skipped=%d errors=%d passed=%v\n",
		rep.TotalRoutes, rep.CleanCount, rep.DriftCount, rep.BreakingCount, rep.SkippedCount, rep.ErrorCount, rep.Passed,
	)
	return err
}

// FormatJSON writes the structured verification report as indented JSON.
func FormatJSON(w io.Writer, rep *Report) error {
	if rep == nil {
		return errors.New("verify report is nil")
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}
