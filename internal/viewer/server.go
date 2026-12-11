package viewer

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"
)

//go:embed assets/*
var assets embed.FS

const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

type asset struct {
	name        string
	contentType string
}

var routes = map[string]asset{
	"/":             {"index.html", "text/html; charset=utf-8"},
	"/style.css":    {"style.css", "text/css; charset=utf-8"},
	"/app.mjs":      {"app.mjs", "text/javascript; charset=utf-8"},
	"/report.mjs":   {"report.mjs", "text/javascript; charset=utf-8"},
	"/example.json": {"example.json", "application/json"},
}

func Serve(ctx context.Context, port int, output io.Writer) error {
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	defer listener.Close()
	address := listener.Addr().String()
	if _, err := fmt.Fprintf(output, "http://%s/\n", address); err != nil {
		return err
	}

	server := &http.Server{
		Handler:           handler(address),
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 * 1024,
	}
	served := make(chan error, 1)
	go func() {
		served <- server.Serve(listener)
	}()

	select {
	case err = <-served:
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			return errors.Join(err, server.Close())
		}
		err = <-served
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func handler(address string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := w.Header()
		headers.Set("Content-Security-Policy", contentSecurityPolicy)
		headers.Set("X-Content-Type-Options", "nosniff")
		headers.Set("X-Frame-Options", "DENY")
		headers.Set("Referrer-Policy", "no-referrer")
		headers.Set("Cache-Control", "no-store")

		hostAllowed := r.Host == address || (address == "127.0.0.1:80" && r.Host == "127.0.0.1")
		if !hostAllowed {
			http.Error(w, "Invalid viewer host", http.StatusBadRequest)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			headers.Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		file, ok := routes[r.URL.EscapedPath()]
		if !ok {
			http.NotFound(w, r)
			return
		}
		body, err := assets.ReadFile("assets/" + file.name)
		if err != nil {
			http.Error(w, "Viewer asset unavailable", http.StatusInternalServerError)
			return
		}
		headers.Set("Content-Type", file.contentType)
		headers.Set("Content-Length", strconv.Itoa(len(body)))
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write(body)
	})
}
