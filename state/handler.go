package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// RequestInput describes an incoming HTTP request to be evaluated by the stateful tracker.
type RequestInput struct {
	Method        string
	RawPath       string
	RawQuery      string
	RouteTemplate string
	RouteParams   map[string]string
	Body          []byte
}

// HandleResult contains the outcome of evaluating a request against the state Registry.
type HandleResult struct {
	Handled    bool
	StatusCode int
	Body       []byte
	Headers    map[string]string
	Entity     *Entity
	Event      string
}

// HandleRequest evaluates req against registered ResourceConfigs and performs entity
// creation, retrieval, listing, or state transition when matched.
// When templateBody is provided (from a recorded cassette), live entity fields hydrate it.
func (r *Registry) HandleRequest(req RequestInput, templateBody []byte) HandleResult {
	if r == nil {
		return HandleResult{}
	}

	method := strings.ToUpper(strings.TrimSpace(req.Method))
	normPath := normalizePath(req.RawPath)

	r.mu.RLock()
	configs := make([]ResourceConfig, 0, len(r.buckets))
	for _, b := range r.buckets {
		configs = append(configs, b.cfg)
	}
	r.mu.RUnlock()

	for _, rc := range configs {
		collPath := normalizePath(rc.CollectionPath)
		itemTpl := normalizePath(rc.ItemTemplate)

		// 1. Collection endpoints: POST /v1/<resource> and GET /v1/<resource>
		if collPath != "" && normPath == collPath {
			switch method {
			case http.MethodPost:
				attrs := decodeJSONAttributes(req.Body)
				ent, err := r.Create(rc.Name, attrs)
				if err != nil {
					return errorResult(http.StatusInternalServerError, "internal_error", err.Error())
				}
				return HandleResult{
					Handled:    true,
					StatusCode: http.StatusOK,
					Body:       HydrateResponseJSON(templateBody, ent),
					Headers:    map[string]string{"Content-Type": "application/json"},
					Entity:     ent,
				}
			case http.MethodGet:
				limit, startingAfter := parsePaginationQuery(req.RawQuery)
				page, err := r.List(rc.Name, limit, startingAfter)
				if err != nil {
					if errors.Is(err, ErrNotFound) {
						return errorResult(http.StatusNotFound, "resource_not_found", err.Error())
					}
					return errorResult(http.StatusBadRequest, "invalid_request_error", err.Error())
				}
				return HandleResult{
					Handled:    true,
					StatusCode: http.StatusOK,
					Body:       marshalListPage(page),
					Headers:    map[string]string{"Content-Type": "application/json"},
				}
			}
		}

		// 2. Item read: GET /v1/<resource>/:id
		if itemTpl != "" && method == http.MethodGet {
			if id, ok := matchItemID(itemTpl, rc.IDParam, normPath, req.RouteParams); ok {
				ent, found := r.Get(rc.Name, id)
				if !found {
					if rc.Strict {
						return errorResult(http.StatusNotFound, "resource_not_found",
							fmt.Sprintf("%s %q does not exist", singularize(rc.Name), id))
					}
					return HandleResult{Handled: false}
				}
				return HandleResult{
					Handled:    true,
					StatusCode: http.StatusOK,
					Body:       HydrateResponseJSON(templateBody, ent),
					Headers:    map[string]string{"Content-Type": "application/json"},
					Entity:     ent,
				}
			}
		}

		// 3. Item transition: POST /v1/<resource>/:id/<action>
		if itemTpl != "" && method == http.MethodPost {
			if id, action, ok := matchItemAction(itemTpl, normPath); ok {
				attrs := decodeJSONAttributes(req.Body)
				ent, event, err := r.Transition(rc.Name, id, action, attrs)
				if err != nil {
					switch {
					case errors.Is(err, ErrNotFound):
						if rc.Strict {
							return errorResult(http.StatusNotFound, "resource_not_found", err.Error())
						}
						return HandleResult{Handled: false}
					case errors.Is(err, ErrInvalidTransition):
						return errorResult(http.StatusBadRequest, "invalid_state_transition", err.Error())
					default:
						return errorResult(http.StatusBadRequest, "invalid_request_error", err.Error())
					}
				}
				return HandleResult{
					Handled:    true,
					StatusCode: http.StatusOK,
					Body:       HydrateResponseJSON(templateBody, ent),
					Headers:    map[string]string{"Content-Type": "application/json"},
					Entity:     ent,
					Event:      event,
				}
			}
		}
	}

	return HandleResult{}
}

// HydrateResponseJSON merges live entity ID, status, timestamps, and attributes into templateBody.
func HydrateResponseJSON(templateBody []byte, ent *Entity) []byte {
	if ent == nil {
		return templateBody
	}
	base := ent.ToJSONMap()

	trimmed := bytes.TrimSpace(templateBody)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		var tmplMap map[string]any
		if err := dec.Decode(&tmplMap); err == nil && tmplMap != nil {
			for k, v := range base {
				tmplMap[k] = v
			}
			if encoded, err := json.Marshal(tmplMap); err == nil {
				return encoded
			}
		}
	}

	encoded, _ := json.Marshal(base)
	return encoded
}

func decodeJSONAttributes(body []byte) map[string]any {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil
	}
	return m
}

func parsePaginationQuery(rawQuery string) (int, string) {
	if rawQuery == "" {
		return defaultListLimit, ""
	}
	vals, err := url.ParseQuery(rawQuery)
	if err != nil {
		return defaultListLimit, ""
	}
	limit := defaultListLimit
	if rawLim := vals.Get("limit"); rawLim != "" {
		if n, convErr := strconv.Atoi(rawLim); convErr == nil && n > 0 {
			limit = n
		}
	}
	return limit, vals.Get("starting_after")
}

func marshalListPage(page ListPage) []byte {
	data := make([]map[string]any, 0, len(page.Items))
	for _, ent := range page.Items {
		data = append(data, ent.ToJSONMap())
	}
	payload := map[string]any{
		"object":   "list",
		"data":     data,
		"has_more": page.HasMore,
	}
	if page.NextCursor != "" {
		payload["next_cursor"] = page.NextCursor
	}
	b, _ := json.Marshal(payload)
	return b
}

func errorResult(status int, code, message string) HandleResult {
	payload := map[string]any{
		"error": map[string]any{
			"type":    "invalid_request_error",
			"code":    code,
			"message": message,
		},
	}
	b, _ := json.Marshal(payload)
	return HandleResult{
		Handled:    true,
		StatusCode: status,
		Body:       b,
		Headers:    map[string]string{"Content-Type": "application/json"},
	}
}

func matchItemID(itemTpl, idParam, normPath string, routeParams map[string]string) (string, bool) {
	tplSegs := splitSegs(itemTpl)
	pathSegs := splitSegs(normPath)
	if len(tplSegs) == 0 || len(tplSegs) != len(pathSegs) {
		return "", false
	}

	var matchedID string
	for i, tSeg := range tplSegs {
		if strings.HasPrefix(tSeg, ":") {
			paramName := strings.TrimPrefix(tSeg, ":")
			if idParam == "" || paramName == idParam {
				matchedID = pathSegs[i]
			}
			continue
		}
		if tSeg != pathSegs[i] {
			return "", false
		}
	}
	if matchedID == "" && idParam != "" && routeParams != nil {
		matchedID = routeParams[idParam]
	}
	return matchedID, matchedID != ""
}

func matchItemAction(itemTpl, normPath string) (id string, action string, ok bool) {
	tplSegs := splitSegs(itemTpl)
	pathSegs := splitSegs(normPath)
	if len(tplSegs) == 0 || len(pathSegs) != len(tplSegs)+1 {
		return "", "", false
	}
	for i, tSeg := range tplSegs {
		if strings.HasPrefix(tSeg, ":") {
			id = pathSegs[i]
			continue
		}
		if tSeg != pathSegs[i] {
			return "", "", false
		}
	}
	action = pathSegs[len(pathSegs)-1]
	if id == "" || action == "" {
		return "", "", false
	}
	return id, action, true
}

func normalizePath(p string) string {
	if p == "" {
		return ""
	}
	parts := splitSegs(p)
	if len(parts) == 0 {
		return "/"
	}
	return "/" + strings.Join(parts, "/")
}

func splitSegs(p string) []string {
	raw := strings.Split(p, "/")
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
