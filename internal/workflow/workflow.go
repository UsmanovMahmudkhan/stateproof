package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	Version          = 1
	DependentVersion = 2
	MaxMessageBytes  = 1 << 20
	MaxFileBytes     = 16 << 20
	MaxSteps         = 100
)

var (
	identifier = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,62}$")
	stepID     = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$")
	imageRef   = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,511}$")
	imageID    = regexp.MustCompile("^sha256:[a-f0-9]{64}$")
	snapshotID = regexp.MustCompile("^[a-f0-9]{64}$")
)

type Config struct {
	BaselineImage  string            `json:"baselineImage"`
	CandidateImage string            `json:"candidateImage"`
	Port           int               `json:"port"`
	ReadyPath      string            `json:"readyPath"`
	Tables         []Table           `json:"tables"`
	RedactFields   []string          `json:"redactFields,omitempty"`
	Comparison     *ComparisonPolicy `json:"comparison,omitempty"`
}

type Table struct {
	Schema  string   `json:"schema"`
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
}

func (t Table) NameParts() string { return t.Schema + "." + t.Name }

type Request struct {
	ID           string             `json:"id"`
	Method       string             `json:"method"`
	Path         string             `json:"path"`
	Headers      map[string]string  `json:"headers,omitempty"`
	Body         json.RawMessage    `json:"body,omitempty"`
	Outputs      bindingMap[Output] `json:"outputs,omitempty"`
	BodyBindings bindingMap[string] `json:"bodyBindings,omitempty"`
}

type Script struct {
	Version  int       `json:"version"`
	Requests []Request `json:"requests"`
}

type Observation struct {
	Status      int             `json:"status"`
	ContentType string          `json:"contentType,omitempty"`
	Body        json.RawMessage `json:"body,omitempty"`
	StartedAt   time.Time       `json:"startedAt"`
	DurationMS  int64           `json:"durationMs"`
}

type Step struct {
	Request  Request     `json:"request"`
	Response Observation `json:"response"`
}

type Recording struct {
	Version         int      `json:"version"`
	BaselineImageID string   `json:"baselineImageId"`
	SnapshotSHA256  string   `json:"snapshotSha256"`
	RedactFields    []string `json:"redactFields,omitempty"`
	Steps           []Step   `json:"steps"`
}

func (r Recording) Requests() []Request {
	requests := make([]Request, len(r.Steps))
	for i, step := range r.Steps {
		requests[i] = step.Request
	}
	return requests
}

func (c Config) Validate() error {
	if !imageRef.MatchString(c.BaselineImage) || !imageRef.MatchString(c.CandidateImage) {
		return errors.New("baselineImage and candidateImage must be local Docker image references")
	}
	if c.Port < 1024 || c.Port > 65535 {
		return errors.New("port must be between 1024 and 65535")
	}
	if err := ValidatePath(c.ReadyPath, c.RedactFields); err != nil {
		return fmt.Errorf("readyPath: %w", err)
	}
	if len(c.Tables) == 0 || len(c.Tables) > 32 {
		return errors.New("configure between 1 and 32 tables")
	}
	if len(c.RedactFields) > 64 {
		return errors.New("configure at most 64 additional redactFields")
	}
	for _, name := range c.RedactFields {
		if len(name) > 128 || normalizedName(name) == "" {
			return errors.New("invalid redactFields entry")
		}
	}
	tables := map[string]bool{}
	for _, table := range c.Tables {
		if !Identifier(table.Schema) || !Identifier(table.Name) || tables[table.NameParts()] {
			return errors.New("invalid or duplicate schema-qualified table")
		}
		tables[table.NameParts()] = true
		if len(table.Columns) == 0 || len(table.Columns) > 64 {
			return fmt.Errorf("table %s must specify between 1 and 64 columns", table.NameParts())
		}
		columns := map[string]bool{}
		for _, column := range table.Columns {
			if !Identifier(column) || Sensitive(column, c.RedactFields) || columns[column] {
				return fmt.Errorf("invalid, sensitive, or duplicate column in %s", table.NameParts())
			}
			columns[column] = true
		}
	}
	return nil
}

func Identifier(s string) bool { return identifier.MatchString(s) }
func ImageID(s string) bool    { return imageID.MatchString(s) }

func (s Script) Validate(extra []string) error {
	return ValidateRequests(s.Version, s.Requests, extra)
}

func (r Recording) Validate() error {
	if (r.Version != Version && r.Version != DependentVersion) || !ImageID(r.BaselineImageID) || !snapshotID.MatchString(r.SnapshotSHA256) {
		return errors.New("invalid recording version, image ID, or snapshot checksum")
	}
	for i, step := range r.Steps {
		response := step.Response
		if response.Status < 100 || response.Status > 599 || response.StartedAt.IsZero() || response.DurationMS < 0 {
			return fmt.Errorf("invalid recorded response at step %d", i+1)
		}
		if _, err := PrepareJSON(response.Body, r.RedactFields, true); err != nil {
			return fmt.Errorf("invalid recorded response at step %d: %w", i+1, err)
		}
	}
	return ValidateRequests(r.Version, r.Requests(), r.RedactFields)
}

func ValidateRequests(version int, requests []Request, extra []string) error {
	if version != Version && version != DependentVersion {
		return errors.New("unsupported workflow version")
	}
	if len(requests) == 0 || len(requests) > MaxSteps {
		return fmt.Errorf("a workflow must contain between 1 and %d requests", MaxSteps)
	}
	ids := map[string]bool{}
	bindings := Bindings{}
	for i, request := range requests {
		if !stepID.MatchString(request.ID) || ids[request.ID] {
			return fmt.Errorf("invalid or duplicate ID at step %d", i+1)
		}
		ids[request.ID] = true
		if version == DependentVersion {
			if _, err := bindings.Render(request, extra); err != nil {
				return fmt.Errorf("step %s: %w", request.ID, err)
			}
			if err := bindings.declare(request.Outputs, extra); err != nil {
				return fmt.Errorf("step %s: %w", request.ID, err)
			}
			continue
		}
		if len(request.Outputs) != 0 || len(request.BodyBindings) != 0 {
			return fmt.Errorf("step %s: bindings require workflow version 2", request.ID)
		}
		if err := request.Validate(extra); err != nil {
			return fmt.Errorf("step %s: %w", request.ID, err)
		}
	}
	return nil
}

func (r Request) Validate(extra []string) error {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
	default:
		return errors.New("unsupported HTTP method")
	}
	if err := ValidatePath(r.Path, extra); err != nil {
		return err
	}
	headers := map[string]bool{}
	for name, value := range r.Headers {
		name = http.CanonicalHeaderKey(name)
		if (name != "Accept" && name != "Content-Type") || headers[name] || len(value) > 256 ||
			strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return errors.New("only one safe Accept and Content-Type header each is supported")
		}
		headers[name] = true
		if name == "Content-Type" && !IsJSON(value) {
			return errors.New("request Content-Type must be JSON")
		}
	}
	_, err := PrepareJSON(r.Body, extra, false)
	return err
}

func ValidatePath(path string, extra []string) error {
	if len(path) == 0 || len(path) > 2048 || path[0] != '/' || strings.HasPrefix(path, "//") ||
		strings.ContainsAny(path, "\\#") || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return errors.New("HTTP target must be an origin-relative path")
	}
	parsed, err := url.ParseRequestURI(path)
	if err != nil || parsed.Host != "" || parsed.Scheme != "" || strings.HasPrefix(parsed.Path, "//") ||
		strings.Contains(parsed.Path, "\\") || strings.IndexFunc(parsed.Path, unicode.IsControl) >= 0 {
		return errors.New("invalid HTTP target")
	}
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return errors.New("invalid query string")
	}
	for key := range query {
		if Sensitive(key, extra) {
			return errors.New("sensitive query parameters cannot be recorded")
		}
	}
	return nil
}

func IsJSON(contentType string) bool {
	media, _, err := mime.ParseMediaType(contentType)
	return err == nil && (media == "application/json" || strings.HasSuffix(media, "+json"))
}

func normalizedName(name string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, name)
}

func Sensitive(name string, extra []string) bool {
	name = normalizedName(name)
	switch name {
	case "auth", "authorization", "cookie", "setcookie", "proxyauthorization",
		"apikey", "credential", "credentials", "cardnumber", "creditcard", "cvv", "ssn", "privatekey":
		return true
	}
	if name == "pwd" || strings.HasSuffix(name, "password") ||
		strings.HasSuffix(name, "secret") || strings.HasSuffix(name, "token") {
		return true
	}
	for _, field := range extra {
		if name == normalizedName(field) {
			return true
		}
	}
	return false
}

func PrepareJSON(body []byte, extra []string, redact bool) (json.RawMessage, error) {
	if len(body) == 0 {
		return nil, nil
	}
	value, err := decodeJSONValue(body)
	if err != nil {
		return nil, err
	}
	if err := sanitize(value, extra, redact); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func decodeJSONValue(body []byte) (any, error) {
	if len(body) > MaxMessageBytes {
		return nil, errors.New("JSON body exceeds 1 MiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	value, err := readValue(decoder, 0)
	if err != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected a single JSON value with unique object keys and at most 128 levels")
	}
	return value, nil
}

func readValue(decoder *json.Decoder, depth int) (any, error) {
	if depth > 128 {
		return nil, errors.New("JSON nesting limit exceeded")
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('['):
		items := []any{}
		for decoder.More() {
			item, err := readValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		_, err := decoder.Token()
		return items, err
	case json.Delim('{'):
		object := map[string]any{}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			name := key.(string)
			if _, exists := object[name]; exists {
				return nil, errors.New("duplicate JSON key")
			}
			value, err := readValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			object[name] = value
		}
		_, err := decoder.Token()
		return object, err
	default:
		return token, nil
	}
}

func sanitize(value any, extra []string, redact bool) error {
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			if err := sanitize(item, extra, redact); err != nil {
				return err
			}
		}
	case map[string]any:
		for key, item := range value {
			if Sensitive(key, extra) {
				if !redact {
					return errors.New("JSON contains a sensitive field")
				}
				value[key] = "[REDACTED]"
				continue
			}
			if err := sanitize(item, extra, redact); err != nil {
				return err
			}
		}
	}
	return nil
}

func Decode(data []byte, target any) error {
	if len(data) > MaxFileBytes {
		return errors.New("JSON document exceeds 16 MiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decodeOne(decoder, target); err != nil {
		return errors.New("invalid JSON or unsupported document fields")
	}
	return nil
}

func decodeOne(decoder *json.Decoder, target any) error {
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("expected exactly one JSON value")
	}
	return nil
}

func Load(path string, target any) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxFileBytes+1))
	if err != nil {
		return err
	}
	return Decode(data, target)
}
