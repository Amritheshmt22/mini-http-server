// Command httpserver runs the hand-written HTTP/1.1 server.
//
//	go run ./cmd/httpserver -addr :8080 -dir ./public
//
// Routes:
//
//	GET  /                static file, falling back to public/index.html
//	GET  /hello/:name     JSON greeting
//	GET  /time            JSON with the server's time
//	POST /echo            echoes the request body back
//	GET  /stats           request count and uptime
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"minihttp/internal/router"
	"minihttp/internal/server"
	"minihttp/internal/wire"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on")
	dir := flag.String("dir", "public", "directory for static files")
	flag.Parse()

	logger := log.New(os.Stdout, "", log.LstdFlags)
	started := time.Now()

	routes := router.New()
	routes.Handle("GET", "/hello/:name", func(req *wire.Request, resp *wire.Response) {
		payload, _ := json.Marshal(map[string]string{
			"hello": req.Params["name"],
			"query": req.Query,
		})
		resp.JSON(string(payload))
	})
	routes.Handle("GET", "/time", func(req *wire.Request, resp *wire.Response) {
		payload, _ := json.Marshal(map[string]string{
			"now":    time.Now().Format(time.RFC3339),
			"uptime": time.Since(started).Round(time.Second).String(),
		})
		resp.JSON(string(payload))
	})
	routes.Handle("POST", "/echo", func(req *wire.Request, resp *wire.Response) {
		resp.Header("Content-Type", req.Header("Content-Type"))
		resp.Header("X-Body-Bytes", strconv.Itoa(len(req.Body)))
		resp.Body(req.Body)
	})

	var srv *server.Server
	routes.Handle("GET", "/stats", func(req *wire.Request, resp *wire.Response) {
		payload, _ := json.Marshal(map[string]any{
			"requests": srv.Requests(),
			"uptime":   time.Since(started).Round(time.Second).String(),
			"version":  req.Version,
		})
		resp.JSON(string(payload))
	})

	srv = server.New(server.Config{
		Router:    routes,
		Logger:    logger,
		StaticDir: *dir,
	})

	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "httpserver: %v\n", err)
		os.Exit(1)
	}
	logger.Printf("listening on http://%s (static files from %s)", listener.Addr(), *dir)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		logger.Printf("shutting down")
		srv.Shutdown()
		_ = listener.Close()
	}()

	if err := srv.Serve(listener); err != nil {
		logger.Printf("serve: %v", err)
		os.Exit(1)
	}
	logger.Printf("stopped after %d requests", srv.Requests())
}
