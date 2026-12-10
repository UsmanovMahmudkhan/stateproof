package replay

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"stateproof/internal/capture"
	"stateproof/internal/diff"
	"stateproof/internal/workflow"
)

func TestRecordedAndReplayedResponsesUseSameSafeRepresentation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.RawQuery != "status=queued%2Bready" {
			t.Errorf("query changed in transit: %s", req.URL.RawQuery)
		}
		w.Header().Set("Set-Cookie", "session=synthetic")
		w.Header().Set(capture.FailureHeader, "1")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte("{\"ok\":true,\"accessToken\":\"demo\"}"))
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: newTransport()}
	proxy, stop, err := capture.Listen(target, client.Transport)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	request := workflow.Request{ID: "step", Method: http.MethodGet, Path: "/?status=queued%2Bready"}
	recorded, err := send(context.Background(), client, proxy, request, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := send(context.Background(), client, upstream.URL, request, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !diff.SameHTTP(recorded, replayed) || string(recorded.Body) != "{\"accessToken\":\"[REDACTED]\",\"ok\":true}" {
		t.Fatalf("unexpected response: %s", recorded.Body)
	}
}

func TestDependentReplayUsesObservedIDsAndStopsOnInvalidBinding(t *testing.T) {
	for _, tc := range []struct{ name, body, path, failure string }{
		{"baseline", `{"id":"base-1"}`, "/orders/base-1", ""},
		{"candidate", `{"id":"candidate-9"}`, "/orders/candidate-9", ""},
		{"missing response field", `{"other":1}`, "", `output id at "/id" is missing`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requested []string
			var mu sync.Mutex
			app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				mu.Lock()
				requested = append(requested, req.URL.EscapedPath())
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.body)
			}))
			defer app.Close()
			var script workflow.Script
			data := []byte(`{"version":2,"requests":[{"id":"create","method":"POST","path":"/orders","outputs":{"id":{"pointer":"/id","type":"string"}}},{"id":"lookup","method":"GET","path":"/orders/{{id}}"}]}`)
			if err := workflow.Decode(data, &script); err != nil {
				t.Fatal(err)
			}
			transport := newTransport()
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport}
			result := execute(context.Background(), client, app.URL, Job{Version: script.Version, Mode: "verify", Requests: script.Requests})
			mu.Lock()
			defer mu.Unlock()
			if tc.failure != "" {
				if !strings.Contains(result.Failure, tc.failure) || len(requested) != 1 {
					t.Fatalf("result = %+v, requests = %v", result, requested)
				}
				return
			}
			if result.Failure != "" || len(result.Observations) != 2 || !slices.Equal(requested, []string{"/orders", tc.path}) {
				t.Fatalf("result = %+v, requests = %v", result, requested)
			}
		})
	}
}

func TestLegacyJobUsesVersionOneValidation(t *testing.T) {
	var job Job
	if err := workflow.Decode([]byte(`{"mode":"record","port":8080,"readyPath":"/health","requests":[]}`), &job); err != nil {
		t.Fatal(err)
	}
	result := Run(context.Background(), job)
	if !strings.Contains(result.Failure, "workflow must contain") {
		t.Fatalf("failure = %q, want version one request validation", result.Failure)
	}
}
