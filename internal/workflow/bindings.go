package workflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxOutputsPerStep = 16
	maxBodyBindings   = 32
	maxBindingBytes   = 1024
)

type Output struct {
	Pointer string `json:"pointer"`
	Type    string `json:"type"`
}

type bindingMap[T any] map[string]T

func (b *bindingMap[T]) UnmarshalJSON(data []byte) error {
	if *b != nil {
		return errors.New("duplicate binding field")
	}
	value, err := decodeJSONValue(data)
	if err != nil {
		return err
	}
	if _, ok := value.(map[string]any); !ok {
		return errors.New("binding field must be a JSON object")
	}
	return Decode(data, (*map[string]T)(b))
}

type Bindings map[string]any

func (b Bindings) declare(outputs bindingMap[Output], redact []string) error {
	if len(outputs) > maxOutputsPerStep {
		return errors.New("too many outputs")
	}
	for _, name := range slices.Sorted(maps.Keys(outputs)) {
		output := outputs[name]
		if !identifier.MatchString(name) || Sensitive(name, redact) {
			return errors.New("invalid or sensitive output name")
		}
		if _, exists := b[name]; exists {
			return fmt.Errorf("duplicate output %s", name)
		}
		if _, err := parsePointer(output.Pointer, redact); err != nil {
			return fmt.Errorf("output %s: %w", name, err)
		}
		switch output.Type {
		case "string":
			b[name] = "binding"
		case "number":
			b[name] = json.Number("1")
		case "boolean":
			b[name] = true
		default:
			return fmt.Errorf("output %s requires type string, number, or boolean", name)
		}
	}
	return nil
}

func (b Bindings) Capture(request Request, body json.RawMessage, redact []string) error {
	if len(request.Outputs) == 0 {
		return nil
	}
	root, err := decodeJSONValue(body)
	if err != nil {
		return errors.New("outputs require a JSON response body")
	}
	for _, name := range slices.Sorted(maps.Keys(request.Outputs)) {
		output := request.Outputs[name]
		tokens, err := parsePointer(output.Pointer, redact)
		if err != nil {
			return fmt.Errorf("output %s: %w", name, err)
		}
		value, found := getValue(root, tokens)
		if !found {
			return fmt.Errorf("output %s at %q is missing", name, output.Pointer)
		}
		if !output.matches(value) || value == "[REDACTED]" {
			return fmt.Errorf("output %s at %q is redacted or has the wrong type", name, output.Pointer)
		}
		data, err := json.Marshal(value)
		if err != nil || len(data) > maxBindingBytes {
			return fmt.Errorf("output %s at %q is too large to bind", name, output.Pointer)
		}
		b[name] = value
	}
	return nil
}

func (o Output) matches(value any) bool {
	switch value.(type) {
	case string:
		return o.Type == "string"
	case json.Number:
		return o.Type == "number"
	case bool:
		return o.Type == "boolean"
	default:
		return false
	}
}

func (b Bindings) Render(request Request, redact []string) (Request, error) {
	path, err := b.renderPath(request.Path)
	if err != nil {
		return Request{}, err
	}
	request.Path = path
	if len(request.BodyBindings) != 0 {
		request.Body, err = b.renderBody(request, redact)
		if err != nil {
			return Request{}, err
		}
	}
	if err := request.Validate(redact); err != nil {
		return Request{}, err
	}
	return request, nil
}

func (b Bindings) renderPath(target string) (string, error) {
	if !strings.ContainsAny(target, "{}") {
		return target, nil
	}
	path, query, hasQuery := strings.Cut(target, "?")
	if strings.ContainsAny(query, "{}") {
		return "", errors.New("path bindings cannot appear in a query")
	}
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if !strings.ContainsAny(segment, "{}") {
			continue
		}
		name, ok := strings.CutPrefix(segment, "{{")
		name, end := strings.CutSuffix(name, "}}")
		if !ok || !end || !identifier.MatchString(name) {
			return "", errors.New("path binding must occupy a complete segment")
		}
		value, exists := b[name]
		if !exists {
			return "", fmt.Errorf("path binding %s requires an output from an earlier step", name)
		}
		part, ok := value.(string)
		if !ok || part == "" || part == "." || part == ".." || strings.ContainsAny(part, "/\\%") ||
			strings.IndexFunc(part, unicode.IsControl) >= 0 {
			return "", fmt.Errorf("path binding %s requires a safe nonempty string segment", name)
		}
		segments[i] = url.PathEscape(part)
	}
	path = strings.Join(segments, "/")
	if hasQuery {
		path += "?" + query
	}
	return path, nil
}

func (b Bindings) renderBody(request Request, redact []string) (json.RawMessage, error) {
	if len(request.BodyBindings) > maxBodyBindings {
		return nil, errors.New("too many body bindings")
	}
	root, err := decodeJSONValue(request.Body)
	if err != nil {
		return nil, fmt.Errorf("body bindings require a JSON body: %w", err)
	}
	if err := sanitize(root, redact, false); err != nil {
		return nil, err
	}
	for _, pointer := range slices.Sorted(maps.Keys(request.BodyBindings)) {
		tokens, err := parsePointer(pointer, redact)
		if err != nil {
			return nil, fmt.Errorf("body binding: %w", err)
		}
		for prefix := pointer; strings.Contains(prefix, "/"); {
			prefix = prefix[:strings.LastIndexByte(prefix, '/')]
			if _, exists := request.BodyBindings[prefix]; exists {
				return nil, errors.New("overlapping body binding destinations")
			}
		}
		name := request.BodyBindings[pointer]
		if !identifier.MatchString(name) {
			return nil, errors.New("invalid body binding name")
		}
		value, exists := b[name]
		if !exists {
			return nil, fmt.Errorf("body binding %s requires an output from an earlier step", name)
		}
		if !setValue(&root, tokens, value) {
			return nil, fmt.Errorf("body binding %s targets a missing JSON value at %q", name, pointer)
		}
	}
	return json.Marshal(root)
}

var pointerUnescape = strings.NewReplacer("~1", "/", "~0", "~")

func parsePointer(pointer string, redact []string) ([]string, error) {
	if pointer == "" {
		return nil, nil
	}
	if len(pointer) > maxBindingBytes || pointer[0] != '/' || strings.IndexFunc(pointer, unicode.IsControl) >= 0 {
		return nil, errors.New("invalid JSON Pointer")
	}
	tokens := strings.Split(pointer[1:], "/")
	for i, token := range tokens {
		for at := 0; at < len(token); at++ {
			if token[at] != '~' {
				continue
			}
			at++
			if at == len(token) || (token[at] != '0' && token[at] != '1') {
				return nil, errors.New("invalid JSON Pointer escape")
			}
		}
		tokens[i] = pointerUnescape.Replace(token)
		if Sensitive(tokens[i], redact) {
			return nil, errors.New("JSON Pointer refers to a sensitive field")
		}
	}
	return tokens, nil
}

func getValue(root any, tokens []string) (any, bool) {
	for _, token := range tokens {
		switch node := root.(type) {
		case map[string]any:
			child, ok := node[token]
			if !ok {
				return nil, false
			}
			root = child
		case []any:
			index, ok := arrayIndex(token, len(node))
			if !ok {
				return nil, false
			}
			root = node[index]
		default:
			return nil, false
		}
	}
	return root, true
}

func setValue(root *any, tokens []string, value any) bool {
	if len(tokens) == 0 {
		*root = value
		return true
	}
	parent, ok := getValue(*root, tokens[:len(tokens)-1])
	if !ok {
		return false
	}
	last := tokens[len(tokens)-1]
	switch node := parent.(type) {
	case map[string]any:
		if _, exists := node[last]; exists {
			node[last] = value
			return true
		}
	case []any:
		if index, ok := arrayIndex(last, len(node)); ok {
			node[index] = value
			return true
		}
	}
	return false
}

func arrayIndex(token string, size int) (int, bool) {
	index, err := strconv.Atoi(token)
	return index, err == nil && index >= 0 && index < size && strconv.Itoa(index) == token
}
