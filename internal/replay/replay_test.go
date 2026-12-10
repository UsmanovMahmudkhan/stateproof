package replay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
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
