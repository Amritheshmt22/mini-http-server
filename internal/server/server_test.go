package server

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"minihttp/internal/router"
	"minihttp/internal/wire"
)

// start runs a server on a random port and returns its address.
func start(t *testing.T) (string, *Server) {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>hi</h1>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}

	routes := router.New()
	routes.Handle("GET", "/hello/:name", func(req *wire.Request, resp *wire.Response) {
		resp.JSON(`{"hello":"` + req.Params["name"] + `"}`)
	})
	routes.Handle("POST", "/echo", func(req *wire.Request, resp *wire.Response) {
		resp.Body(req.Body)
	})
	routes.Handle("GET", "/echo", func(req *wire.Request, resp *wire.Response) {
		resp.Text("GET echo\n")
	})

	srv := New(Config{
		Router:      routes,
		Logger:      log.New(io.Discard, "", 0),
		StaticDir:   dir,
		ReadTimeout: 2 * time.Second,
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() {
		srv.Shutdown()
		_ = listener.Close()
	})
	return listener.Addr().String(), srv
}

// send writes a raw request and reads the response.
func send(t *testing.T, conn net.Conn, raw string) *http.Response {
	t.Helper()
	if _, err := conn.Write([]byte(raw)); err != nil {
		t.Fatalf("write: %v", err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return resp
}

func TestGetRoute(t *testing.T) {
	addr, _ := start(t)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	resp := send(t, conn, "GET /hello/amrit HTTP/1.1\r\nHost: test\r\nConnection: close\r\n\r\n")
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), `"hello":"amrit"`) {
		t.Fatalf("body = %q", body)
	}
	if resp.Header.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Errorf("content type = %q", resp.Header.Get("Content-Type"))
	}
}

func TestKeepAliveServesTwoRequestsOnOneConnection(t *testing.T) {
	addr, _ := start(t)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	first := send(t, conn, "GET /hello/one HTTP/1.1\r\nHost: test\r\n\r\n")
	io.Copy(io.Discard, first.Body)
	first.Body.Close()
	if first.StatusCode != 200 {
		t.Fatalf("first status = %d", first.StatusCode)
	}

	// The same connection must still work: that is what keep-alive means.
	second := send(t, conn, "GET /hello/two HTTP/1.1\r\nHost: test\r\nConnection: close\r\n\r\n")
	defer second.Body.Close()
	body, _ := io.ReadAll(second.Body)
	if !strings.Contains(string(body), `"hello":"two"`) {
		t.Fatalf("second body = %q", body)
	}
}

func TestPostBodyIsRead(t *testing.T) {
	addr, _ := start(t)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	payload := "hello=world"
	request := fmt.Sprintf("POST /echo HTTP/1.1\r\nHost: test\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		len(payload), payload)
	resp := send(t, conn, request)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != payload {
		t.Fatalf("echoed body = %q, want %q", body, payload)
	}
}

func TestUnknownPathIs404(t *testing.T) {
	addr, _ := start(t)
	conn, _ := net.Dial("tcp", addr)
	defer conn.Close()
	resp := send(t, conn, "GET /nope HTTP/1.1\r\nHost: test\r\nConnection: close\r\n\r\n")
	defer resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestWrongMethodIs405WithAllowHeader(t *testing.T) {
	addr, _ := start(t)
	conn, _ := net.Dial("tcp", addr)
	defer conn.Close()
	resp := send(t, conn, "DELETE /echo HTTP/1.1\r\nHost: test\r\nConnection: close\r\n\r\n")
	defer resp.Body.Close()
	if resp.StatusCode != 405 {
		t.Fatalf("status = %d, want 405", resp.StatusCode)
	}
	allow := resp.Header.Get("Allow")
	if !strings.Contains(allow, "GET") || !strings.Contains(allow, "POST") {
		t.Fatalf("Allow = %q", allow)
	}
}

func TestStaticFileIsServed(t *testing.T) {
	addr, _ := start(t)
	conn, _ := net.Dial("tcp", addr)
	defer conn.Close()
	resp := send(t, conn, "GET /index.html HTTP/1.1\r\nHost: test\r\nConnection: close\r\n\r\n")
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "<h1>hi</h1>") {
		t.Fatalf("status = %d body = %q", resp.StatusCode, body)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Errorf("content type = %q", resp.Header.Get("Content-Type"))
	}
}

func TestPathTraversalIsBlocked(t *testing.T) {
	addr, _ := start(t)

	// One connection per request: each of these asks the server to close, so
	// reusing a connection would just read EOF from the first one.
	for _, path := range []string{"/../../etc/passwd", "/..%2f..%2fetc/passwd", "/../go.mod"} {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		resp := send(t, conn, "GET "+path+" HTTP/1.1\r\nHost: test\r\nConnection: close\r\n\r\n")
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		conn.Close()
		if strings.Contains(string(body), "root:") || strings.Contains(string(body), "module minihttp") {
			t.Fatalf("path traversal leaked a file for %q: %q", path, body)
		}
	}
}

func TestStandardClientWorks(t *testing.T) {
	addr, _ := start(t)
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + addr + "/hello/client")
	if err != nil {
		t.Fatalf("client GET: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "client") {
		t.Fatalf("status = %d body = %q", resp.StatusCode, body)
	}
}

func TestMalformedRequestGets400(t *testing.T) {
	addr, _ := start(t)
	conn, _ := net.Dial("tcp", addr)
	defer conn.Close()
	resp := send(t, conn, "NOTAREQUEST\r\n\r\n")
	defer resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

func TestRequestsAreCounted(t *testing.T) {
	addr, srv := start(t)
	conn, _ := net.Dial("tcp", addr)
	defer conn.Close()
	for i := 0; i < 3; i++ {
		resp := send(t, conn, "GET /hello/x HTTP/1.1\r\nHost: test\r\n\r\n")
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	if got := srv.Requests(); got < 3 {
		t.Fatalf("Requests() = %d, want at least 3", got)
	}
}
