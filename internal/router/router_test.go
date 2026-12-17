package router

import (
	"testing"

	"minihttp/internal/wire"
)

func noop(*wire.Request, *wire.Response) {}

func TestStaticRoute(t *testing.T) {
	r := New()
	r.Handle("GET", "/time", noop)
	handler, params, status, _ := r.Match("GET", "/time")
	if handler == nil || status != 0 || len(params) != 0 {
		t.Fatalf("handler=%v status=%d params=%v", handler, status, params)
	}
}

func TestPathParameters(t *testing.T) {
	r := New()
	r.Handle("GET", "/hello/:name", noop)
	handler, params, _, _ := r.Match("GET", "/hello/amrit")
	if handler == nil {
		t.Fatal("expected a match")
	}
	if params["name"] != "amrit" {
		t.Fatalf("params = %v", params)
	}
}

func TestMultipleParameters(t *testing.T) {
	r := New()
	r.Handle("GET", "/users/:id/posts/:post", noop)
	_, params, _, _ := r.Match("GET", "/users/7/posts/42")
	if params["id"] != "7" || params["post"] != "42" {
		t.Fatalf("params = %v", params)
	}
}

func TestUnknownPathIs404(t *testing.T) {
	r := New()
	r.Handle("GET", "/time", noop)
	_, _, status, _ := r.Match("GET", "/nope")
	if status != 404 {
		t.Fatalf("status = %d, want 404", status)
	}
}

func TestWrongMethodIs405WithAllow(t *testing.T) {
	r := New()
	r.Handle("GET", "/echo", noop)
	r.Handle("POST", "/echo", noop)
	_, _, status, allowed := r.Match("DELETE", "/echo")
	if status != 405 {
		t.Fatalf("status = %d, want 405", status)
	}
	if len(allowed) != 2 {
		t.Fatalf("allowed = %v", allowed)
	}
}

func TestRootPath(t *testing.T) {
	r := New()
	r.Handle("GET", "/", noop)
	if handler, _, _, _ := r.Match("GET", "/"); handler == nil {
		t.Fatal("root route should match /")
	}
}

func TestTrailingSlashIgnored(t *testing.T) {
	r := New()
	r.Handle("GET", "/time", noop)
	if handler, _, _, _ := r.Match("GET", "/time/"); handler == nil {
		t.Fatal("trailing slash should still match")
	}
}

func TestSegmentCountMatters(t *testing.T) {
	r := New()
	r.Handle("GET", "/a/b", noop)
	if _, _, status, _ := r.Match("GET", "/a"); status != 404 {
		t.Fatal("shorter path must not match")
	}
}
