package matcher

import (
	"slices"
	"strings"
)

type segmentKind int

const (
	segWildcard segmentKind = 1
	segParam    segmentKind = 2
	segLiteral  segmentKind = 3
)

type routeSegment struct {
	raw  string
	name string
	kind segmentKind
}

type compiledRoute struct {
	template     string
	segments     []routeSegment
	literalCount int
	paramCount   int
	hasWildcard  bool
}

// RouteMatch holds the result of matching a request path against configured route templates.
type RouteMatch struct {
	Template string
	Params   map[string]string
	Matched  bool
}

// RouteMatcher evaluates request paths against route templates using priority segment matching.
// Exact literal segments outrank :param variables, which outrank * wildcards.
type RouteMatcher struct {
	routes []compiledRoute
}

// NewRouteMatcher compiles a slice of route templates into a deterministic priority matcher.
func NewRouteMatcher(templates []string) *RouteMatcher {
	routes := make([]compiledRoute, 0, len(templates))
	for _, raw := range templates {
		norm := NormalizePath(raw)
		if norm == "" {
			continue
		}
		segs := splitPathSegments(norm)
		compiled := compiledRoute{
			template: norm,
			segments: make([]routeSegment, 0, len(segs)),
		}
		for _, s := range segs {
			switch {
			case strings.HasPrefix(s, "*"):
				compiled.segments = append(compiled.segments, routeSegment{
					raw:  s,
					name: strings.TrimPrefix(s, "*"),
					kind: segWildcard,
				})
				compiled.hasWildcard = true
			case strings.HasPrefix(s, ":") && len(s) > 1:
				compiled.segments = append(compiled.segments, routeSegment{
					raw:  s,
					name: strings.TrimPrefix(s, ":"),
					kind: segParam,
				})
				compiled.paramCount++
			default:
				compiled.segments = append(compiled.segments, routeSegment{
					raw:  s,
					kind: segLiteral,
				})
				compiled.literalCount++
			}
		}
		routes = append(routes, compiled)
	}

	slices.SortStableFunc(routes, compareRoutes)
	return &RouteMatcher{routes: routes}
}

// Match resolves rawPath against compiled templates, falling back to the normalized raw path.
func (m *RouteMatcher) Match(rawPath string) RouteMatch {
	norm := NormalizePath(rawPath)
	if m == nil || len(m.routes) == 0 {
		return RouteMatch{Template: norm}
	}

	pathSegs := splitPathSegments(norm)
	for _, route := range m.routes {
		if params, ok := matchRoute(route, pathSegs); ok {
			return RouteMatch{
				Template: route.template,
				Params:   params,
				Matched:  true,
			}
		}
	}

	return RouteMatch{Template: norm}
}

// NormalizePath ensures a leading slash, collapses duplicate slashes, and trims trailing slashes (except "/").
func NormalizePath(rawPath string) string {
	if rawPath == "" {
		return "/"
	}
	parts := strings.Split(rawPath, "/")
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		clean = append(clean, p)
	}
	if len(clean) == 0 {
		return "/"
	}
	return "/" + strings.Join(clean, "/")
}

func splitPathSegments(normPath string) []string {
	if normPath == "/" || normPath == "" {
		return nil
	}
	return strings.Split(strings.TrimPrefix(normPath, "/"), "/")
}

func matchRoute(route compiledRoute, pathSegs []string) (map[string]string, bool) {
	if !route.hasWildcard && len(route.segments) != len(pathSegs) {
		return nil, false
	}
	if route.hasWildcard && len(pathSegs) < len(route.segments)-1 {
		return nil, false
	}

	var params map[string]string
	for i, seg := range route.segments {
		switch seg.kind {
		case segWildcard:
			if seg.name != "" {
				if params == nil {
					params = make(map[string]string)
				}
				params[seg.name] = strings.Join(pathSegs[i:], "/")
			}
			return params, true
		case segParam:
			if i >= len(pathSegs) || pathSegs[i] == "" {
				return nil, false
			}
			if params == nil {
				params = make(map[string]string)
			}
			params[seg.name] = pathSegs[i]
		case segLiteral:
			if i >= len(pathSegs) || pathSegs[i] != seg.raw {
				return nil, false
			}
		}
	}

	if len(pathSegs) != len(route.segments) {
		return nil, false
	}
	return params, true
}

func compareRoutes(a, b compiledRoute) int {
	minLen := min(len(a.segments), len(b.segments))
	for i := 0; i < minLen; i++ {
		if a.segments[i].kind != b.segments[i].kind {
			// Higher segmentKind wins (literal > param > wildcard).
			if a.segments[i].kind > b.segments[i].kind {
				return -1
			}
			return 1
		}
	}
	if a.hasWildcard != b.hasWildcard {
		if !a.hasWildcard {
			return -1
		}
		return 1
	}
	if a.literalCount != b.literalCount {
		if a.literalCount > b.literalCount {
			return -1
		}
		return 1
	}
	if len(a.segments) != len(b.segments) {
		if len(a.segments) > len(b.segments) {
			return -1
		}
		return 1
	}
	return strings.Compare(a.template, b.template)
}
