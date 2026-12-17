package wire

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func render(t *testing.T, build func(*Response)) string {
	t.Helper()
	var buffer bytes.Buffer
	writer := bufio.NewWriter(&buffer)
	build(NewResponse(writer))
	return buffer.String()
}

func TestResponseHasStatusLineHeadersAndLength(t *testing.T) {
	text := render(t, func(r *Response) {
		r.Status(201).Header("X-Test", "yes").Text("hi")
		_ = r.Write(false)
	})
	if !strings.HasPrefix(text, "HTTP/1.1 201 Created\r\n") {
		t.Fatalf("status line missing: %q", text)
	}
	if !strings.Contains(text, "X-Test: yes\r\n") {
		t.Error("custom header missing")
	}
	if !strings.Contains(text, "Content-Length: 2\r\n") {
		t.Error("content-length missing")
	}
	if !strings.Contains(text, "Connection: keep-alive\r\n") {
		t.Error("keep-alive header missing")
	}
	if !strings.HasSuffix(text, "\r\n\r\nhi") {
		t.Errorf("body not after the blank line: %q", text)
	}
}

func TestCloseHeaderWhenAsked(t *testing.T) {
	text := render(t, func(r *Response) {
		r.Text("bye")
		_ = r.Write(true)
	})
	if !strings.Contains(text, "Connection: close\r\n") {
		t.Error("expected Connection: close")
	}
}

func TestDefaultContentType(t *testing.T) {
	text := render(t, func(r *Response) {
		r.Text("hi")
		_ = r.Write(false)
	})
	if !strings.Contains(text, "Content-Type: text/plain; charset=utf-8\r\n") {
		t.Error("default content type missing")
	}
}

func TestJSONSetsContentType(t *testing.T) {
	text := render(t, func(r *Response) {
		r.JSON(`{"a":1}`)
		_ = r.Write(false)
	})
	if !strings.Contains(text, "Content-Type: application/json") {
		t.Error("json content type missing")
	}
}

func TestEmptyBodyHasZeroLength(t *testing.T) {
	text := render(t, func(r *Response) {
		r.Status(204)
		_ = r.Write(false)
	})
	if !strings.Contains(text, "Content-Length: 0\r\n") {
		t.Error("expected Content-Length: 0")
	}
}

func TestStatusText(t *testing.T) {
	cases := map[int]string{200: "OK", 404: "Not Found", 405: "Method Not Allowed", 500: "Internal Server Error"}
	for code, want := range cases {
		if got := StatusText(code); got != want {
			t.Errorf("StatusText(%d) = %q, want %q", code, got, want)
		}
	}
}
