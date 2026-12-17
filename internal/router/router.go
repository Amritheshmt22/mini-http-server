// Package router maps a method and path to a handler.
//
// Patterns are simple: static segments and ":name" parameters, matched segment
// by segment. That is enough for a real API and small enough to read in one
// sitting - and unlike a regex router, the matching cost does not depend on how
// clever the patterns are.
package router

import (
	"sort"
	"strings"

	"minihttp/internal/wire"
)

// Handler serves one request.
type Handler func(*wire.Request, *wire.Response)

type route struct {
	method   string
	segments []string
	handler  Handler
}

// Router holds the routes.
type Router struct {
	routes []route
}

// New builds an empty router.
func New() *Router { return &Router{} }

// Handle registers a handler for a method and pattern.
func (r *Router) Handle(method, pattern string, handler Handler) {
	r.routes = append(r.routes, route{
		method:   method,
		segments: splitPath(pattern),
		handler:  handler,
	})
}

// Match finds the handler for a request.
//
// It returns the handler and its path parameters, or a status to send when
// nothing matches: 404 when the path is unknown, 405 (with an Allow header)
// when the path exists but not for this method.
func (r *Router) Match(method, path string) (Handler, map[string]string, int, []string) {
	segments := splitPath(path)
	var allowed []string

	for _, candidate := range r.routes {
		params, ok := matchSegments(candidate.segments, segments)
		if !ok {
			continue
		}
		if candidate.method != method {
			allowed = append(allowed, candidate.method)
			continue
		}
		return candidate.handler, params, 0, nil
	}

	if len(allowed) > 0 {
		sort.Strings(allowed)
		return nil, nil, 405, allowed
	}
	return nil, nil, 404, nil
}

// splitPath splits on '/' and drops the leading empty segment.
func splitPath(path string) []string {
	path = strings.Trim(path, "/")
	if path == "" {
		return nil
	}
	return strings.Split(path, "/")
}

// matchSegments compares pattern segments to path segments, collecting params.
func matchSegments(pattern, path []string) (map[string]string, bool) {
	if len(pattern) != len(path) {
		return nil, false
	}
	params := map[string]string{}
	for i, want := range pattern {
		got := path[i]
		if strings.HasPrefix(want, ":") {
			if got == "" {
				return nil, false
			}
			params[want[1:]] = got
			continue
		}
		if want != got {
			return nil, false
		}
	}
	return params, true
}
