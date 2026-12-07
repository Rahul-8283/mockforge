package matcher

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
)

// CandidateRecord represents a stored cassette summary used for replay miss diagnostics.
type CandidateRecord struct {
	Fingerprint   string
	Host          string
	Method        string
	RouteTemplate string
	Path          string
	Query         string
	Headers       map[string]string
	Body          []byte
	ContentType   string
}

// CandidateLookup queries stored cassettes sharing (host, method, route_template).
type CandidateLookup interface {
	FindCandidates(ctx context.Context, host, method, routeTemplate string) ([]CandidateRecord, error)
}

// MissDiagnostic explains why a replay lookup missed, including the closest route match if any.
type MissDiagnostic struct {
	Fingerprint      string   `json:"fingerprint"`
	Host             string   `json:"host"`
	Method           string   `json:"method"`
	RouteTemplate    string   `json:"route_template"`
	CandidateCount   int      `json:"candidate_count"`
	ClosestCassette  string   `json:"closest_cassette,omitempty"`
	Diffs            []string `json:"diffs,omitempty"`
	Summary          string   `json:"summary"`
}

// Format renders a human-readable diagnostic message suitable for 502 Bad Gateway responses.
func (d *MissDiagnostic) Format() string {
	if d == nil {
		return "replay miss: no diagnostic available"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "replay miss for %s %s%s (fingerprint %s)\n", d.Method, d.Host, d.RouteTemplate, d.Fingerprint)
	if d.CandidateCount == 0 {
		b.WriteString("no recorded cassettes share (host, method, route_template)")
		return b.String()
	}
	fmt.Fprintf(&b, "matching route found (%d candidate(s); closest: %s)\n", d.CandidateCount, d.ClosestCassette)
	for _, diff := range d.Diffs {
		fmt.Fprintf(&b, "  - %s\n", diff)
	}
	return strings.TrimRight(b.String(), "\n")
}

// DiagnoseMiss queries lookup for cassettes matching (host, method, route_template) and computes field diffs.
func (c *Canonicalizer) DiagnoseMiss(ctx context.Context, req CanonicalRequest, lookup CandidateLookup) (*MissDiagnostic, error) {
	diag := &MissDiagnostic{
		Fingerprint:   req.Fingerprint,
		Host:          req.Host,
		Method:        req.Method,
		RouteTemplate: req.RouteTemplate,
	}
	if lookup == nil {
		diag.Summary = diag.Format()
		return diag, nil
	}

	candidates, err := lookup.FindCandidates(ctx, req.Host, req.Method, req.RouteTemplate)
	if err != nil {
		return nil, err
	}
	diag.CandidateCount = len(candidates)
	if len(candidates) == 0 {
		diag.Summary = diag.Format()
		return diag, nil
	}

	var bestCandidate CandidateRecord
	var bestDiffs []string
	for i, cand := range candidates {
		diffs := c.diffCandidate(req, cand)
		if i == 0 || len(diffs) < len(bestDiffs) {
			bestCandidate = cand
			bestDiffs = diffs
		}
	}

	diag.ClosestCassette = bestCandidate.Fingerprint
	diag.Diffs = bestDiffs
	diag.Summary = diag.Format()
	return diag, nil
}

func (c *Canonicalizer) diffCandidate(req CanonicalRequest, cand CandidateRecord) []string {
	var diffs []string

	// Compare query parameters.
	reqQuery := make(map[string][]string, len(req.Query))
	for _, qp := range req.Query {
		reqQuery[qp.Key] = qp.Values
	}
	candQuery := make(map[string][]string)
	for _, qp := range c.canonicalizeQuery(cand.Query) {
		candQuery[qp.Key] = qp.Values
	}
	diffs = append(diffs, diffStringSliceMaps("query", reqQuery, candQuery)...)

	// Compare semantic headers.
	reqHeaders := make(map[string][]string)
	for _, h := range req.Headers {
		reqHeaders[h.Name] = append(reqHeaders[h.Name], h.Value)
	}
	candHeaders := make(map[string][]string)
	for k, v := range cand.Headers {
		lower := strings.ToLower(strings.TrimSpace(k))
		if _, isHop := hopByHopHeaders[lower]; isHop {
			continue
		}
		if _, ignored := c.ignoreHeaders[lower]; ignored {
			continue
		}
		candHeaders[lower] = append(candHeaders[lower], strings.TrimSpace(v))
	}
	for k := range candHeaders {
		sort.Strings(candHeaders[k])
	}
	diffs = append(diffs, diffStringSliceMaps("header", reqHeaders, candHeaders)...)

	// Compare bodies.
	candBodyType, candBody := c.canonicalizeBody(cand.ContentType, cand.Body)
	if req.BodyType == "json" && candBodyType == "json" {
		diffs = append(diffs, diffJSONBytes(req.CanonicalBody, candBody)...)
	} else if !bytes.Equal(req.CanonicalBody, candBody) {
		diffs = append(diffs, fmt.Sprintf("body (%s vs recorded %s) differs", req.BodyType, candBodyType))
	}

	if len(diffs) == 0 {
		diffs = append(diffs, "request differs in normalized framing")
	}
	return diffs
}

func diffStringSliceMaps(prefix string, got, recorded map[string][]string) []string {
	keySet := make(map[string]struct{}, len(got)+len(recorded))
	for k := range got {
		keySet[k] = struct{}{}
	}
	for k := range recorded {
		keySet[k] = struct{}{}
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var diffs []string
	for _, k := range keys {
		gv, gOK := got[k]
		rv, rOK := recorded[k]
		switch {
		case gOK && !rOK:
			diffs = append(diffs, fmt.Sprintf("%s.%s: %q vs recorded <absent>", prefix, k, strings.Join(gv, ",")))
		case !gOK && rOK:
			diffs = append(diffs, fmt.Sprintf("%s.%s: <absent> vs recorded %q", prefix, k, strings.Join(rv, ",")))
		case !slices.Equal(gv, rv):
			diffs = append(diffs, fmt.Sprintf("%s.%s: %q vs recorded %q", prefix, k, strings.Join(gv, ","), strings.Join(rv, ",")))
		}
	}
	return diffs
}

func diffJSONBytes(gotRaw, recRaw []byte) []string {
	var gotVal, recVal any
	decGot := json.NewDecoder(bytes.NewReader(gotRaw))
	decGot.UseNumber()
	if err := decGot.Decode(&gotVal); err != nil {
		return []string{"json body differs"}
	}
	decRec := json.NewDecoder(bytes.NewReader(recRaw))
	decRec.UseNumber()
	if err := decRec.Decode(&recVal); err != nil {
		return []string{"json body differs"}
	}
	var diffs []string
	diffJSONValues("json", gotVal, recVal, &diffs)
	return diffs
}

func diffJSONValues(path string, got, rec any, diffs *[]string) {
	gotMap, gotIsMap := got.(map[string]any)
	recMap, recIsMap := rec.(map[string]any)
	if gotIsMap && recIsMap {
		keySet := make(map[string]struct{}, len(gotMap)+len(recMap))
		for k := range gotMap {
			keySet[k] = struct{}{}
		}
		for k := range recMap {
			keySet[k] = struct{}{}
		}
		keys := make([]string, 0, len(keySet))
		for k := range keySet {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			gv, gOK := gotMap[k]
			rv, rOK := recMap[k]
			subPath := path + "." + k
			switch {
			case gOK && !rOK:
				*diffs = append(*diffs, fmt.Sprintf("%s: %s vs recorded <absent>", subPath, formatJSONScalar(gv)))
			case !gOK && rOK:
				*diffs = append(*diffs, fmt.Sprintf("%s: <absent> vs recorded %s", subPath, formatJSONScalar(rv)))
			default:
				diffJSONValues(subPath, gv, rv, diffs)
			}
		}
		return
	}

	if formatJSONScalar(got) != formatJSONScalar(rec) {
		*diffs = append(*diffs, fmt.Sprintf("%s: %s vs recorded %s", path, formatJSONScalar(got), formatJSONScalar(rec)))
	}
}

func formatJSONScalar(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}

// EncodeQueryString formats canonical query parameters into a normalized query string.
func EncodeQueryString(params []QueryParam) string {
	if len(params) == 0 {
		return ""
	}
	vals := make(url.Values, len(params))
	for _, p := range params {
		vals[p.Key] = slices.Clone(p.Values)
	}
	return encodeSortedValues(vals)
}
