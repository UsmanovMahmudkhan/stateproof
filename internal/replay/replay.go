package replay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"stateproof/internal/capture"
	"stateproof/internal/workflow"
)

const requestTimeout = 5 * time.Second

type Job struct {
	Version      int                `json:"version,omitempty"`
	Mode         string             `json:"mode"`
	Port         int                `json:"port"`
	ReadyPath    string             `json:"readyPath"`
	Requests     []workflow.Request `json:"requests"`
	RedactFields []string           `json:"redactFields,omitempty"`
}

type Result struct {
	Observations []workflow.Observation `json:"observations"`
	Failure      string                 `json:"failure,omitempty"`
}

func Run(ctx context.Context, job Job) Result {
	if (job.Mode != "record" && job.Mode != "verify") || job.Port < 1024 || job.Port > 65535 {
		return Result{Failure: "invalid runner job"}
	}
	if err := workflow.ValidatePath(job.ReadyPath, job.RedactFields); err != nil {
		return Result{Failure: "invalid readiness path"}
	}
	version := job.Version
	if version == 0 {
		version = workflow.Version
	}
	if err := workflow.ValidateRequests(version, job.Requests, job.RedactFields); err != nil {
		return Result{Failure: err.Error()}
	}
	target := &url.URL{Scheme: "http", Host: net.JoinHostPort("app", strconv.Itoa(job.Port))}
	transport := newTransport()
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if err := waitReady(ctx, client, target.String()+job.ReadyPath); err != nil {
		return Result{Failure: err.Error()}
	}
	origin := target.String()
	if job.Mode == "record" {
		proxyURL, closeProxy, err := capture.Listen(target, transport)
		if err != nil {
			return Result{Failure: "could not start recording proxy"}
		}
		defer closeProxy()
		origin = proxyURL
	}
	return execute(ctx, client, origin, job)
}

func newTransport() *http.Transport {
	return &http.Transport{
		DialContext:        (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		DisableKeepAlives:  true,
		DisableCompression: true,
	}
}

func waitReady(ctx context.Context, client *http.Client, target string) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		probeCtx, stopProbe := context.WithTimeout(ctx, time.Second)
		req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, target, nil)
		if err != nil {
			stopProbe()
			return errors.New("could not build readiness probe")
		}
		res, err := client.Do(req)
		if err == nil {
			res.Body.Close()
			if res.StatusCode >= 200 && res.StatusCode < 300 {
				stopProbe()
				return nil
			}
		}
		stopProbe()
		select {
		case <-ctx.Done():
			return errors.New("application readiness deadline exceeded")
		case <-ticker.C:
		}
	}
}

func execute(ctx context.Context, client *http.Client, origin string, job Job) Result {
	result := Result{Observations: make([]workflow.Observation, 0, len(job.Requests))}
	var observedBytes int
	bindings := workflow.Bindings{}
	for _, request := range job.Requests {
		observation, err := executeStep(ctx, client, origin, job, request, bindings)
		if err != nil {
			result.Failure = fmt.Sprintf("step %s: %v", request.ID, err)
			break
		}
		observedBytes += len(observation.Body)
		if observedBytes > workflow.MaxFileBytes/2 {
			result.Failure = "combined response bodies exceed 8 MiB"
			break
		}
		result.Observations = append(result.Observations, observation)
	}
	return result
}

func executeStep(ctx context.Context, client *http.Client, origin string, job Job, request workflow.Request, bindings workflow.Bindings) (workflow.Observation, error) {
	if job.Version == workflow.DependentVersion {
		rendered, err := bindings.Render(request, job.RedactFields)
		if err != nil {
			return workflow.Observation{}, err
		}
		request = rendered
	}
	observation, err := send(ctx, client, origin, request, job.RedactFields, job.Mode == "record")
	if err != nil {
		return workflow.Observation{}, err
	}
	if job.Version == workflow.DependentVersion {
		if err := bindings.Capture(request, observation.Body, job.RedactFields); err != nil {
			return workflow.Observation{}, err
		}
	}
	return observation, nil
}

func send(ctx context.Context, client *http.Client, origin string, request workflow.Request, redact []string, recording bool) (workflow.Observation, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, request.Method, origin+request.Path, bytes.NewReader(request.Body))
	if err != nil {
		return workflow.Observation{}, errors.New("could not build HTTP request")
	}
	for key, value := range request.Headers {
		req.Header.Set(key, value)
	}
	if len(request.Body) != 0 && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		return workflow.Observation{}, errors.New("HTTP transport failed or timed out")
	}
	defer res.Body.Close()
	if recording && res.Header.Get(capture.FailureHeader) != "" {
		return workflow.Observation{}, errors.New("recording proxy could not reach the application")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, workflow.MaxMessageBytes+1))
	if err != nil {
		return workflow.Observation{}, errors.New("could not read HTTP response")
	}
	contentType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if len(body) != 0 && !workflow.IsJSON(contentType) {
		return workflow.Observation{}, errors.New("nonempty response must have a JSON content type")
	}
	normalized, err := workflow.PrepareJSON(body, redact, true)
	if err != nil {
		return workflow.Observation{}, err
	}
	if !workflow.IsJSON(contentType) {
		contentType = ""
	}
	return workflow.Observation{
		Status: res.StatusCode, ContentType: strings.ToLower(contentType),
		Body: json.RawMessage(normalized), StartedAt: start.UTC(), DurationMS: time.Since(start).Milliseconds(),
	}, nil
}
