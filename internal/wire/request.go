// Package wire implements HTTP/1.1 on the wire: parsing requests and writing
// responses. It exists because the interesting part of a server is the bytes,
// not a framework call - and because doing it by hand makes the protocol's
// sharp edges visible (line endings, header case, framing, keep-alive).
package wire

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Limits that keep a hostile client from making the server allocate without
// bound. Real servers have many more; these are the three that matter most.
const (
	MaxRequestLine = 8 << 10  // 8 KiB for "GET /path HTTP/1.1"
	MaxHeaderBytes = 64 << 10 // 64 KiB of headers
	MaxBodyBytes   = 1 << 20  // 1 MiB body
	MaxHeaderCount = 100
)

// Errors callers may want to distinguish.
var (
	ErrBadRequest    = errors.New("malformed request")
	ErrTooLarge      = errors.New("request too large")
	ErrUnsupported   = errors.New("unsupported HTTP version")
	ErrHeaderMissing = errors.New("missing header terminator")
)

// Request is a parsed request.
type Request struct {
	Method  string
	Target  string            // the raw request target, e.g. "/a/b?x=1"
	Path    string            // the path part, without the query
	Query   string            // everything after '?'
	Version string            // "HTTP/1.1"
	Headers map[string]string // canonical keys, joined values
	Body    []byte
	Close   bool              // the client asked for the connection to close
	Params  map[string]string // path parameters filled in by the router
}

// Header looks a header up case-insensitively.
func (r *Request) Header(name string) string {
	return r.Headers[canonicalHeader(name)]
}

// ReadRequest parses one request from the reader.
//
// The framing rules that matter:
//   - the request line is METHOD SP TARGET SP VERSION CRLF;
//   - headers are Name: Value CRLF lines, ended by a bare CRLF;
//   - the body length comes from Content-Length (chunked bodies are refused
//     with 501 rather than half-implemented);
//   - HTTP/1.0 closes the connection unless it sends Connection: keep-alive,
//     and HTTP/1.1 keeps it open unless it sends Connection: close.
func ReadRequest(reader *bufio.Reader) (*Request, error) {
	line, err := readLine(reader, MaxRequestLine)
	if err != nil {
		return nil, err
	}
	parts := strings.Fields(line)
	if len(parts) != 3 {
		return nil, fmt.Errorf("%w: request line %q", ErrBadRequest, line)
	}
	method, target, version := parts[0], parts[1], parts[2]

	if !strings.HasPrefix(version, "HTTP/1.") {
		return nil, fmt.Errorf("%w: %q", ErrUnsupported, version)
	}
	if !validMethod(method) {
		return nil, fmt.Errorf("%w: method %q", ErrBadRequest, method)
	}

	headers := map[string]string{}
	total := 0
	count := 0
	for {
		line, err := readLine(reader, MaxHeaderBytes)
		if err != nil {
			return nil, err
		}
		if line == "" {
			break
		}
		total += len(line)
		count++
		if total > MaxHeaderBytes || count > MaxHeaderCount {
			return nil, ErrTooLarge
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("%w: header %q", ErrBadRequest, line)
		}
		key := canonicalHeader(name)
		value = strings.TrimSpace(value)
		if existing, seen := headers[key]; seen {
			headers[key] = existing + ", " + value // repeated headers join, as the spec allows
			continue
		}
		headers[key] = value
	}

	request := &Request{
		Method:  method,
		Target:  target,
		Version: version,
		Headers: headers,
	}

	if idx := strings.IndexByte(target, '?'); idx >= 0 {
		request.Path = target[:idx]
		request.Query = target[idx+1:]
	} else {
		request.Path = target
	}
	if request.Path == "" {
		request.Path = "/"
	}

	if strings.EqualFold(headers["Transfer-Encoding"], "chunked") {
		return nil, fmt.Errorf("%w: chunked bodies", ErrUnsupported)
	}

	if raw, ok := headers["Content-Length"]; ok {
		length, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || length < 0 {
			return nil, fmt.Errorf("%w: content-length %q", ErrBadRequest, raw)
		}
		if length > MaxBodyBytes {
			return nil, ErrTooLarge
		}
		if length > 0 {
			body := make([]byte, length)
			if _, err := io.ReadFull(reader, body); err != nil {
				return nil, fmt.Errorf("%w: body: %v", ErrBadRequest, err)
			}
			request.Body = body
		}
	}

	connection := strings.ToLower(headers["Connection"])
	switch {
	case strings.Contains(connection, "close"):
		request.Close = true
	case version == "HTTP/1.0" && !strings.Contains(connection, "keep-alive"):
		request.Close = true
	}
	return request, nil
}

// readLine reads one CRLF-terminated line and returns it without the ending.
func readLine(reader *bufio.Reader, limit int) (string, error) {
	var builder strings.Builder
	for {
		chunk, isPrefix, err := reader.ReadLine()
		if err != nil {
			if err == io.EOF && builder.Len() > 0 {
				return "", io.ErrUnexpectedEOF
			}
			return "", err
		}
		builder.Write(chunk)
		if builder.Len() > limit {
			return "", ErrTooLarge
		}
		if !isPrefix {
			return builder.String(), nil
		}
	}
}

// validMethod keeps the method a token: letters only, which covers the
// standard verbs and rejects anything that would confuse the parser.
func validMethod(method string) bool {
	if method == "" || len(method) > 20 {
		return false
	}
	for _, ch := range method {
		if !(ch >= 'A' && ch <= 'Z') {
			return false
		}
	}
	return true
}

// canonicalHeader turns "content-length" or "CONTENT-LENGTH" into "Content-Length".
func canonicalHeader(name string) string {
	name = strings.TrimSpace(name)
	parts := strings.Split(strings.ToLower(name), "-")
	for i, part := range parts {
		if part == "" {
			continue
		}
		parts[i] = strings.ToUpper(part[:1]) + part[1:]
	}
	return strings.Join(parts, "-")
}
