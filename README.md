# mini-http-server

An HTTP/1.1 server written from the socket up, in Go, without using `net/http`
for the server side. It parses the request line, the headers and the body itself,
frames the response itself, keeps connections alive, and serves static files.
33 tests, all passing under `-race`.

```
$ ./httpserver -addr 127.0.0.1:18081 -dir public
2026/12/17 08:53:23 listening on http://127.0.0.1:18081 (static files from public)

$ curl -si http://127.0.0.1:18081/hello/amrit
HTTP/1.1 200 OK
Date: Thu, 17 Dec 2026 03:23:24 UTC
Content-Type: application/json; charset=utf-8
Content-Length: 28
Connection: keep-alive

{"hello":"amrit","query":""}

$ curl -si -X POST -d "hello=world" http://127.0.0.1:18081/echo
HTTP/1.1 200 OK
Content-Type: application/x-www-form-urlencoded
X-Body-Bytes: 11
Content-Length: 11

hello=world

$ curl -si -X DELETE http://127.0.0.1:18081/echo
HTTP/1.1 405 Method Not Allowed
Allow: POST
Content-Length: 34
```

Keep-alive, from curl's own verbose output on two URLs:

```
* Connected to 127.0.0.1 port 18081 (#0)
< HTTP/1.1 200 OK
* Re-using existing connection! (#0) with host 127.0.0.1
```

and the server log shows the same client port serving both requests:

```
08:53:24 127.0.0.1:58432 GET /hello/one -> 200 (32µs)
08:53:24 127.0.0.1:58432 GET /time -> 200 (18µs)
```

## What it does

- **Parses HTTP/1.1 requests by hand**: request line, headers (case-insensitive,
  repeated headers joined), query string, and a body framed by `Content-Length`.
- **Writes correct responses**: status line, `Date`, `Content-Length`,
  `Connection`, and the body after the blank line.
- **Keep-alive**: one connection serves many requests until the client asks to
  close, sends `HTTP/1.0` without keep-alive, or goes idle too long.
- **A small router**: static segments and `:name` parameters, with a 404 for an
  unknown path and a 405 plus an `Allow` header when the path exists but not for
  that method.
- **Static files** with content types, `index.html` for directories, and path
  traversal blocked.
- **Limits that keep a hostile client from allocating without bound**: 8 KiB
  request line, 64 KiB of headers, 100 headers, 1 MiB body.
- **Graceful shutdown** on SIGINT/SIGTERM, closing live connections.

Routes in the demo binary: `GET /hello/:name`, `GET /time`, `POST /echo`,
`GET /stats`, plus static files from `public/`.

## How it works

```
listener.Accept()
      │  one goroutine per connection
      ▼
  ReadRequest(reader)  ── request line ─ headers ─ body (Content-Length)
      │
      ▼
  router.Match(method, path) ──▶ handler(req, resp)  (or 404 / 405 + Allow)
      │
      ▼
  resp.Write(closeAfter)  ── status line ─ Date ─ Content-Length ─ Connection ─ body
      │
      └──▶ loop again unless the connection should close
```

**The framing is the whole protocol.** A client knows where a request ends
because of `Content-Length` (or a chunked terminator); a client knows where a
response ends for the same reason. Get `Content-Length` wrong and a kept-alive
connection is unusable from that point on, because the next request starts
mid-body. That is why the body is read with `io.ReadFull` for exactly the
declared length, and why the response writes the length before the body.

**Keep-alive is a loop, not a feature.** HTTP/1.1 keeps the connection open by
default; HTTP/1.0 closes unless the client asks otherwise; either can override
with `Connection`. The server's loop reads one request per iteration and stops
when `req.Close` is set - that is the entire implementation, and the test that
sends two requests on one socket is the one that proves it.

**Chunked encoding is refused, not half-implemented.** A `Transfer-Encoding:
chunked` request gets 501. Half-supported framing is worse than none: a client
would send a body the server does not fully read and the next request would be
parsed from the middle of it.

**Timeouts are per phase.** The first request on a connection gets a 10 second
read timeout; later requests get a 30 second idle timeout, because a client that
is done should not hold a socket open forever. `MaxRequestsPerConn` caps how
long one client can stay.

**Path traversal is blocked by resolving, then checking.** The path is cleaned
(`filepath.Clean`), joined to the root, and the result is compared against the
absolute root: anything that resolves outside is refused. `..%2f` is not special
cased because it is not decoded as a separator - it stays a literal segment that
does not exist.

## Key files

| File | What is inside |
| --- | --- |
| `internal/wire/request.go` | `ReadRequest`: request line, headers, `Content-Length` body, keep-alive rules, limits, errors. |
| `internal/wire/response.go` | `Response`: status, headers, `Content-Length`, body; `WriteError`; status text; query parsing. |
| `internal/router/router.go` | `Handle`/`Match` with `:param` segments, 404 and 405 + `Allow`. |
| `internal/server/server.go` | Accept loop, per-connection loop, timeouts, static files, access log, `Shutdown`. |
| `cmd/httpserver/main.go` | Flags, routes, signals, graceful stop. |
| `public/index.html` | A small page served as a static file. |
| `internal/wire/*_test.go` | 16 tests: parsing, framing, malformed requests, response rendering. |
| `internal/router/router_test.go` | 8 tests: params, 404, 405, trailing slash, segment counts. |
| `internal/server/server_test.go` | 9 integration tests over real TCP sockets, including keep-alive and traversal. |

## How to run

Needs Go 1.22 or newer. No dependencies.

```bash
go test ./...
go test -race ./...
go build -o httpserver ./cmd/httpserver
./httpserver -addr 127.0.0.1:8080 -dir public

curl -si http://127.0.0.1:8080/hello/amrit
curl -si -X POST -d "hello=world" http://127.0.0.1:8080/echo
curl -si http://127.0.0.1:8080/nope            # 404
curl -si -X DELETE http://127.0.0.1:8080/echo  # 405 + Allow
curl -s  http://127.0.0.1:8080/stats
```

## What I learned

- **HTTP is a framing protocol first and a request/response protocol second.**
  Everything that goes wrong in a hand-written server goes wrong at the boundary
  between two messages: a body read one byte short, a length written after the
  body, a chunked body half-consumed.
- **Keep-alive turns every small bug into a connection-level bug.** With one
  request per connection, a mis-framed response is invisible; with keep-alive,
  the next request is parsed from the wrong offset and the failure shows up one
  request later than its cause.
- **Refusing a feature is a design decision worth making explicitly.** Returning
  501 for chunked bodies is honest; accepting them and reading the wrong number
  of bytes is not.
- **Limits are part of correctness for anything that reads from the network.**
  Without a header cap, one client can make the server allocate until it dies.
- **The standard client is the best test.** A `net/http` client and curl both
  accept the responses, which is stronger evidence than asserting on my own
  strings - and `curl -v` printed "Re-using existing connection", which is
  exactly the keep-alive proof I wanted.

## Limits and next steps

- No TLS, no HTTP/2, no WebSockets, no chunked transfer encoding.
- No range requests, no compression, no caching headers beyond what a handler
  sets.
- One goroutine per connection: fine for thousands, not for tens of thousands
  (an event loop or a worker pool would be the next step).
- The router matches segments linearly; a trie would matter only with hundreds
  of routes.
- No request body streaming: the whole body is read into memory (capped at
  1 MiB).
- Next steps: chunked decoding, `Range` support for static files, a middleware
  chain (logging is currently inline), and HTTP/1.1 pipelining tests.

## AI assistance

Built with an AI pair programmer (Instinct) writing code, tests and this README
alongside me. The design decisions, the debugging (a test that reused a
connection the server had already closed) and running the suite and the live
curl checks were done in the same session. Treat it as AI-assisted work, not
purely hand-written code.
