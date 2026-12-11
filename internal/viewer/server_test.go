package viewer

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testAddress = "127.0.0.1:12345"

func TestViewerServesAssetsWithPrivacyHeaders(t *testing.T) {
	serve := handler(testAddress)
	for _, test := range []struct{ path, contentType string }{
		{"/", "text/html; charset=utf-8"},
		{"/style.css", "text/css; charset=utf-8"},
		{"/app.mjs", "text/javascript; charset=utf-8"},
		{"/report.mjs", "text/javascript; charset=utf-8"},
		{"/example.json", "application/json"},
	} {
		t.Run(test.path, func(t *testing.T) {
			get := httptest.NewRecorder()
			url := "http://" + testAddress + test.path
			serve.ServeHTTP(get, httptest.NewRequest(http.MethodGet, url, nil))
			if get.Code != http.StatusOK || get.Body.Len() == 0 {
				t.Fatalf("GET %s = %d with %d bytes", test.path, get.Code, get.Body.Len())
			}
			expected := map[string]string{
				"Content-Type":            test.contentType,
				"Content-Length":          strconv.Itoa(get.Body.Len()),
				"Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
				"X-Content-Type-Options":  "nosniff",
				"X-Frame-Options":         "DENY",
				"Referrer-Policy":         "no-referrer",
				"Cache-Control":           "no-store",
			}
			for name, value := range expected {
				if got := get.Header().Get(name); got != value {
					t.Errorf("GET header %s = %q, want %q", name, got, value)
				}
			}
			head := httptest.NewRecorder()
			serve.ServeHTTP(head, httptest.NewRequest(http.MethodHead, url, nil))
			if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != expected["Content-Length"] {
				t.Fatalf("HEAD %s = %d with %d bytes and Content-Length %q", test.path, head.Code, head.Body.Len(), head.Header().Get("Content-Length"))
			}
		})
	}
}

func TestViewerRejectsNonlocalHostsAndUnexpectedRequests(t *testing.T) {
	for _, test := range []struct {
		name, address, method, target string
		status                        int
	}{
		{"another host", testAddress, http.MethodGet, "http://example.test/", http.StatusBadRequest},
		{"different port", testAddress, http.MethodGet, "http://127.0.0.1:12346/", http.StatusBadRequest},
		{"default port", "127.0.0.1:80", http.MethodGet, "http://127.0.0.1/", http.StatusOK},
		{"upload", testAddress, http.MethodPost, "http://" + testAddress + "/example.json", http.StatusMethodNotAllowed},
		{"unknown path", testAddress, http.MethodGet, "http://" + testAddress + "/reports/local.json", http.StatusNotFound},
		{"encoded path", testAddress, http.MethodGet, "http://" + testAddress + "/%2fexample.json", http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			res := httptest.NewRecorder()
			handler(test.address).ServeHTTP(res, httptest.NewRequest(test.method, test.target, nil))
			if res.Code != test.status {
				t.Fatalf("response = %d, want %d", res.Code, test.status)
			}
			if test.status == http.StatusMethodNotAllowed && res.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("Allow = %q, want GET, HEAD", res.Header().Get("Allow"))
			}
		})
	}
}

type addressWriter chan string

func (w addressWriter) Write(data []byte) (int, error) {
	w <- strings.TrimSpace(string(data))
	return len(data), nil
}

func TestViewerBindsLoopbackAndStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	addresses := make(addressWriter, 1)
	served := make(chan error, 1)
	go func() {
		served <- Serve(ctx, 0, addresses)
	}()
	var address string
	select {
	case address = <-addresses:
	case err := <-served:
		t.Fatalf("viewer exited before announcing its address: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("viewer did not announce its address")
	}
	if !strings.HasPrefix(address, "http://127.0.0.1:") || !strings.HasSuffix(address, "/") {
		t.Fatalf("viewer address is not a loopback URL: %q", address)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	resp, err := client.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("viewer response = %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("viewer did not terminate after cancellation")
	}
	endpoint := strings.TrimSuffix(strings.TrimPrefix(address, "http://"), "/")
	if connection, err := net.DialTimeout("tcp4", endpoint, time.Second); err == nil {
		connection.Close()
		t.Fatal("viewer port still accepts connections after cancellation")
	}
}
