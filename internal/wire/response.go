package wire

import (
	"bufio"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// Response writes one response.
//
// The order matters: the status line, then headers, then a blank line, then the
// body. Content-Length is written before the body because a client cannot know
// where the body ends otherwise, and a connection that stays open would then be
// unusable for the next request.
type Response struct {
	writer      *bufio.Writer
	status      int
	headers     [][2]string
	body        []byte
	headersSent bool
}

// NewResponse prepares a response on the connection's writer.
func NewResponse(writer *bufio.Writer) *Response {
	return &Response{writer: writer, status: 200}
}

// Code reports the status that was set, for access logging.
func (r *Response) Code() int { return r.status }

// Status sets the status code.
func (r *Response) Status(code int) *Response {
	r.status = code
	return r
}

// Header adds a header. Repeated calls with the same name add repeated headers.
func (r *Response) Header(name, value string) *Response {
	r.headers = append(r.headers, [2]string{canonicalHeader(name), value})
	return r
}

// Body appends bytes to the response body.
func (r *Response) Body(data []byte) *Response {
	r.body = append(r.body, data...)
	return r
}

// Text is Body for a string.
func (r *Response) Text(text string) *Response {
	return r.Body([]byte(text))
}

// JSON writes a JSON body with the right content type.
func (r *Response) JSON(payload string) *Response {
	r.Header("Content-Type", "application/json; charset=utf-8")
	return r.Text(payload)
}

// Write sends the response. closeAfter decides whether the connection may be
// reused, which the server knows from the request.
func (r *Response) Write(closeAfter bool) error {
	if r.headersSent {
		return fmt.Errorf("response already written")
	}
	r.headersSent = true

	fmt.Fprintf(r.writer, "HTTP/1.1 %d %s\r\n", r.status, StatusText(r.status))
	r.writer.WriteString("Date: " + time.Now().UTC().Format(time.RFC1123) + "\r\n")

	hasContentType := false
	for _, header := range r.headers {
		if header[0] == "Content-Type" {
			hasContentType = true
		}
		fmt.Fprintf(r.writer, "%s: %s\r\n", header[0], header[1])
	}
	if !hasContentType && len(r.body) > 0 {
		r.writer.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	}
	r.writer.WriteString("Content-Length: " + strconv.Itoa(len(r.body)) + "\r\n")
	if closeAfter {
		r.writer.WriteString("Connection: close\r\n")
	} else {
		r.writer.WriteString("Connection: keep-alive\r\n")
	}
	r.writer.WriteString("\r\n")

	if len(r.body) > 0 {
		if _, err := r.writer.Write(r.body); err != nil {
			return err
		}
	}
	return r.writer.Flush()
}

// WriteError is the short path for an error response: a status, a plain text
// body and the connection closed.
func WriteError(writer *bufio.Writer, status int, message string) error {
	return NewResponse(writer).Status(status).Text(message + "\n").Write(true)
}

// StatusText maps a status code to its reason phrase.
func StatusText(code int) string {
	switch code {
	case 200:
		return "OK"
	case 201:
		return "Created"
	case 204:
		return "No Content"
	case 301:
		return "Moved Permanently"
	case 304:
		return "Not Modified"
	case 400:
		return "Bad Request"
	case 403:
		return "Forbidden"
	case 404:
		return "Not Found"
	case 405:
		return "Method Not Allowed"
	case 408:
		return "Request Timeout"
	case 413:
		return "Payload Too Large"
	case 431:
		return "Request Header Fields Too Large"
	case 500:
		return "Internal Server Error"
	case 501:
		return "Not Implemented"
	case 505:
		return "HTTP Version Not Supported"
	default:
		return "Status"
	}
}

// SetDeadline is a small helper so the server can apply one timeout policy in
// one place.
func SetDeadline(conn net.Conn, timeout time.Duration) {
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
}

// ParseQuery splits a query string into a map, ignoring malformed pairs.
func ParseQuery(query string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(query, "&") {
		if pair == "" {
			continue
		}
		name, value, _ := strings.Cut(pair, "=")
		out[name] = value
	}
	return out
}
