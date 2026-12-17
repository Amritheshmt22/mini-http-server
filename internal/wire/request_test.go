package wire

import (
	"bufio"
	"errors"
	"strings"
	"testing"
)

func read(t *testing.T, raw string) (*Request, error) {
	t.Helper()
	return ReadRequest(bufio.NewReader(strings.NewReader(raw)))
}

func TestParseSimpleGet(t *testing.T) {
	req, err := read(t, "GET /hello/world HTTP/1.1\r\nHost: example.com\r\n\r\n")
	if err != nil {
		t.Fatalf("ReadRequest: %v", err)
	}
	if req.Method != "GET" || req.Path != "/hello/world" || req.Version != "HTTP/1.1" {
		t.Fatalf("unexpected request: %+v", req)
	}
	if got := req.Header("host"); got != "example.com" {
		t.Fatalf("header lookup is not case-insensitive: %q", got)
	}
	if req.Close {
		t.Fatal("HTTP/1.1 defaults to keep-alive")
	}
}

func TestParseQuery(t *testing.T) {
	req, err := read(t, "GET /search?q=cats&page=2 HTTP/1.1\r\nHost: x\r\n\r\n")
	if err != nil {
		t.Fatalf("ReadRequest: %v", err)
	}
	if req.Path != "/search" || req.Query != "q=cats&page=2" {
		t.Fatalf("path=%q query=%q", req.Path, req.Query)
	}
	values := ParseQuery(req.Query)
	if values["q"] != "cats" || values["page"] != "2" {
		t.Fatalf("ParseQuery = %v", values)
	}
}

func TestBodyWithContentLength(t *testing.T) {
	req, err := read(t, "POST /echo HTTP/1.1\r\nHost: x\r\nContent-Length: 5\r\n\r\nhello")
	if err != nil {
		t.Fatalf("ReadRequest: %v", err)
	}
	if string(req.Body) != "hello" {
		t.Fatalf("body = %q", req.Body)
	}
}

func TestRepeatedHeadersAreJoined(t *testing.T) {
	req, err := read(t, "GET / HTTP/1.1\r\nHost: x\r\nX-Thing: one\r\nX-Thing: two\r\n\r\n")
	if err != nil {
		t.Fatalf("ReadRequest: %v", err)
	}
	if got := req.Header("X-Thing"); got != "one, two" {
		t.Fatalf("joined header = %q", got)
	}
}

func TestConnectionClose(t *testing.T) {
	req, err := read(t, "GET / HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
	if err != nil {
		t.Fatalf("ReadRequest: %v", err)
	}
	if !req.Close {
		t.Fatal("Connection: close should set Close")
	}
}

func TestHTTP10DefaultsToClose(t *testing.T) {
	req, err := read(t, "GET / HTTP/1.0\r\nHost: x\r\n\r\n")
	if err != nil {
		t.Fatalf("ReadRequest: %v", err)
	}
	if !req.Close {
		t.Fatal("HTTP/1.0 without keep-alive should close")
	}

	req, err = read(t, "GET / HTTP/1.0\r\nHost: x\r\nConnection: keep-alive\r\n\r\n")
	if err != nil {
		t.Fatalf("ReadRequest: %v", err)
	}
	if req.Close {
		t.Fatal("HTTP/1.0 with keep-alive should stay open")
	}
}

func TestMalformedRequests(t *testing.T) {
	cases := map[string]error{
		"GET\r\n\r\n":                                    ErrBadRequest,
		"get / HTTP/1.1\r\n\r\n":                         ErrBadRequest, // method must be capitals
		"GET / HTTP/2.0\r\n\r\n":                         ErrUnsupported,
		"GET / HTTP/1.1\r\nBrokenHeader\r\n\r\n":         ErrBadRequest,
		"POST / HTTP/1.1\r\nContent-Length: abc\r\n\r\n": ErrBadRequest,
	}
	for raw, want := range cases {
		if _, err := read(t, raw); !errors.Is(err, want) {
			t.Errorf("%q: err = %v, want %v", raw, err, want)
		}
	}
}

func TestChunkedIsRefusedNotHalfImplemented(t *testing.T) {
	_, err := read(t, "POST / HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestOversizedBodyRefused(t *testing.T) {
	raw := "POST / HTTP/1.1\r\nContent-Length: 99999999\r\n\r\n"
	if _, err := read(t, raw); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}
