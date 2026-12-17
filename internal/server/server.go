// Package server accepts connections and drives the request/response loop.
//
// One goroutine per connection, each looping until the client closes, asks for
// close, or goes idle too long. That is the whole concurrency model: the
// handler for one connection never blocks another, and there is no shared state
// except the connection set used for shutdown.
package server

import (
	"bufio"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"minihttp/internal/router"
	"minihttp/internal/wire"
)

// Config is what the server needs to run.
type Config struct {
	Router      *router.Router
	Logger      *log.Logger
	StaticDir   string
	ReadTimeout time.Duration
	IdleTimeout time.Duration
	// MaxRequestsPerConn stops a client from holding a connection forever.
	MaxRequestsPerConn int
}

// Server is a running HTTP server.
type Server struct {
	cfg   Config
	mu    sync.Mutex
	conns map[net.Conn]struct{}
	wg    sync.WaitGroup

	requests int64
	muStats  sync.Mutex
}

// New builds a server from a config, filling in sensible defaults.
func New(cfg Config) *Server {
	if cfg.Logger == nil {
		cfg.Logger = log.New(os.Stdout, "", log.LstdFlags)
	}
	if cfg.ReadTimeout <= 0 {
		cfg.ReadTimeout = 10 * time.Second
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = 30 * time.Second
	}
	if cfg.MaxRequestsPerConn <= 0 {
		cfg.MaxRequestsPerConn = 1000
	}
	return &Server{cfg: cfg, conns: map[net.Conn]struct{}{}}
}

// Serve accepts connections until the listener is closed.
func (s *Server) Serve(listener net.Listener) error {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}

		s.mu.Lock()
		s.conns[conn] = struct{}{}
		s.mu.Unlock()

		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.conns, conn)
				s.mu.Unlock()
				_ = conn.Close()
			}()
			s.handleConn(conn)
		}()
	}
}

// Shutdown closes every live connection and waits for the handlers to finish.
func (s *Server) Shutdown() {
	s.mu.Lock()
	for conn := range s.conns {
		_ = conn.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// Requests reports how many requests have been served.
func (s *Server) Requests() int64 {
	s.muStats.Lock()
	defer s.muStats.Unlock()
	return s.requests
}

func (s *Server) countRequest() {
	s.muStats.Lock()
	s.requests++
	s.muStats.Unlock()
}

// handleConn is the per-connection loop: read, dispatch, write, repeat.
func (s *Server) handleConn(conn net.Conn) {
	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	remote := conn.RemoteAddr().String()

	for served := 0; served < s.cfg.MaxRequestsPerConn; served++ {
		// The first request gets the read timeout; later ones get the shorter
		// idle timeout, because a client that is done should not hold a socket.
		timeout := s.cfg.ReadTimeout
		if served > 0 {
			timeout = s.cfg.IdleTimeout
		}
		_ = conn.SetReadDeadline(time.Now().Add(timeout))

		request, err := wire.ReadRequest(reader)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return // client went away: not an error worth logging
			}
			status := 400
			switch {
			case errors.Is(err, wire.ErrTooLarge):
				status = 413
			case errors.Is(err, wire.ErrUnsupported):
				status = 505
			case errors.Is(err, io.ErrUnexpectedEOF):
				return
			}
			s.cfg.Logger.Printf("%s -> %d (%v)", remote, status, err)
			_ = wire.WriteError(writer, status, wire.StatusText(status))
			return
		}

		started := time.Now()
		response := wire.NewResponse(writer)
		closeAfter := request.Close

		handler, params, status, allowed := s.cfg.Router.Match(request.Method, request.Path)
		switch {
		case handler != nil:
			request.Params = params
			handler(request, response)
		case status == 405:
			response.Status(405).Header("Allow", strings.Join(allowed, ", ")).
				Text("method not allowed; allowed: " + strings.Join(allowed, ", ") + "\n")
			closeAfter = true
		default:
			if !s.serveStatic(request, response) {
				response.Status(404).Text("404 page not found: " + request.Path + "\n")
			}
		}

		if err := response.Write(closeAfter); err != nil {
			s.cfg.Logger.Printf("%s -> write error: %v", remote, err)
			return
		}
		s.countRequest()
		s.cfg.Logger.Printf("%s %s %s -> %d (%s)",
			remote, request.Method, request.Target, response.Code(),
			time.Since(started).Round(time.Microsecond))
		if closeAfter {
			return
		}
	}
}

// serveStatic serves a file from the static directory, or reports false so the
// caller can send a 404.
func (s *Server) serveStatic(request *wire.Request, response *wire.Response) bool {
	if s.cfg.StaticDir == "" || (request.Method != "GET" && request.Method != "HEAD") {
		return false
	}

	// Clean first, then refuse anything that tries to climb out of the root.
	cleaned := filepath.Clean("/" + request.Path)
	full := filepath.Join(s.cfg.StaticDir, cleaned)
	root, err := filepath.Abs(s.cfg.StaticDir)
	if err != nil {
		return false
	}
	absolute, err := filepath.Abs(full)
	if err != nil || !strings.HasPrefix(absolute, root) {
		response.Status(403).Text("forbidden\n")
		return true
	}

	info, err := os.Stat(absolute)
	if err != nil {
		return false
	}
	if info.IsDir() {
		absolute = filepath.Join(absolute, "index.html")
		if _, err := os.Stat(absolute); err != nil {
			return false
		}
	}

	data, err := os.ReadFile(absolute)
	if err != nil {
		return false
	}
	response.Header("Content-Type", contentType(absolute)).Body(data)
	return true
}

// contentType is the small map of types this server actually serves.
func contentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "application/javascript; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".png":
		return "image/png"
	case ".txt", ".md":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}
