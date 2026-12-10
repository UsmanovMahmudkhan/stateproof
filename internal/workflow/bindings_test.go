package workflow

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBindingsExtractTypedValuesAndRenderWithoutChangingTemplate(t *testing.T) {
	producer := Request{Outputs: bindingMap[Output]{
		"orderId": {Pointer: "/results/0/a~1b~0c", Type: "string"},
		"count":   {Pointer: "/count", Type: "number"},
		"ready":   {Pointer: "/ready", Type: "boolean"},
	}}
	request := Request{
		ID: "lookup", Method: "POST", Path: "/orders/{{orderId}}?view=summary",
		Body:         json.RawMessage(`{"data":[null,null],"id":null}`),
		BodyBindings: bindingMap[string]{"/id": "orderId", "/data/0": "count", "/data/1": "ready"},
	}
	bindings := Bindings{}
	if err := bindings.Capture(producer, json.RawMessage(`{"results":[{"a/b~c":"A ?#+"}],"count":9007199254740993,"ready":true}`), nil); err != nil {
		t.Fatal(err)
	}
	got, err := bindings.Render(request, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "/orders/A%20%3F%23+?view=summary"; got.Path != want {
		t.Errorf("path = %q, want %q", got.Path, want)
	}
	if want := `{"data":[9007199254740993,true],"id":"A ?#+"}`; string(got.Body) != want {
		t.Errorf("body = %s, want %s", got.Body, want)
	}
	if request.Path != "/orders/{{orderId}}?view=summary" || string(request.Body) != `{"data":[null,null],"id":null}` {
		t.Fatal("render changed the stored request template")
	}
}

func TestValidateVersionedBindingsBeforeReplay(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func([]Request)
		want   string
	}{
		{"forward reference", func(req []Request) { req[0].Path = "/orders/{{id}}" }, "earlier step"},
		{"undeclared reference", func(req []Request) { req[1].Path = "/orders/{{unknown}}" }, "earlier step"},
		{"duplicate output", func(req []Request) {
			req[1].Outputs = bindingMap[Output]{"id": {Pointer: "/id", Type: "string"}}
		}, "duplicate output"},
		{"partial path", func(req []Request) { req[1].Path = "/orders/o-{{id}}" }, "complete segment"},
		{"query substitution", func(req []Request) { req[1].Path = "/orders?value={{id}}" }, "query"},
		{"pointer escape", func(req []Request) {
			req[0].Outputs["id"] = Output{Pointer: "/id~2", Type: "string"}
		}, "JSON Pointer escape"},
		{"redacted pointer", func(req []Request) {
			req[0].Outputs["id"] = Output{Pointer: "/customer~1token/id", Type: "string"}
		}, "sensitive field"},
		{"unsafe output name", func(req []Request) {
			req[0].Outputs["apiKey"] = Output{Pointer: "/id", Type: "string"}
		}, "sensitive output name"},
		{"unsupported value", func(req []Request) { req[0].Outputs["id"] = Output{Pointer: "/id", Type: "object"} }, "requires type"},
		{"number in path", func(req []Request) { req[0].Outputs["id"] = Output{Pointer: "/id", Type: "number"} }, "string segment"},
		{"missing body target", func(req []Request) {
			req[1].Body = json.RawMessage(`{"id":null}`)
			req[1].BodyBindings = bindingMap[string]{"/other": "id"}
		}, "missing JSON value"},
		{"overlapping body targets", func(req []Request) {
			req[1].Body = json.RawMessage(`{"item":{"id":null}}`)
			req[1].BodyBindings = bindingMap[string]{"/item": "id", "/item/id": "id"}
		}, "overlapping"},
	} {
		t.Run(test.name, func(t *testing.T) {
			requests := bindingRequests()
			test.change(requests)
			if err := ValidateRequests(DependentVersion, requests, nil); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
	if err := ValidateRequests(DependentVersion, bindingRequests(), nil); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRequests(Version, bindingRequests(), nil); err == nil || !strings.Contains(err.Error(), "version 2") {
		t.Fatalf("version 1 accepted bindings: %v", err)
	}
	legacy := []Request{{ID: "static", Method: "GET", Path: "/orders/{{literal}}"}}
	if err := ValidateRequests(Version, legacy, nil); err != nil {
		t.Fatalf("version 1 interpreted literal braces as a binding: %v", err)
	}
}

func TestBindingsRejectUnsafeRuntimeValues(t *testing.T) {
	requests := bindingRequests()
	for _, body := range []string{`{}`, `{"id":4}`, `{"id":null}`, `{"id":"[REDACTED]"}`, `{"id":"` + strings.Repeat("a", maxBindingBytes) + `"}`} {
		if err := (Bindings{}).Capture(requests[0], json.RawMessage(body), nil); err == nil {
			t.Fatalf("accepted invalid output from %q", body)
		}
	}
	for _, value := range []string{"", ".", "..", "a/b", `a\b`, "%2f", "a\nb"} {
		if _, err := (Bindings{"id": value}).Render(requests[1], nil); err == nil {
			t.Errorf("accepted unsafe path value %q", value)
		}
	}
}

func TestDecodeRejectsDuplicateBindingKeys(t *testing.T) {
	for _, input := range []string{
		`{"id":"create","method":"POST","path":"/orders","outputs":{"id":{"pointer":"/id","type":"string"},"id":{"pointer":"/other","type":"string"}}}`,
		`{"id":"create","method":"POST","path":"/orders","outputs":{"id":{"pointer":"/id","type":"string"}},"outputs":{"other":{"pointer":"/other","type":"string"}}}`,
		`{"id":"lookup","method":"GET","path":"/orders","bodyBindings":{"/id":"id","/id":"other"}}`,
		`{"id":"create","method":"POST","path":"/orders","outputs":null,"outputs":{"id":{"pointer":"/id","type":"string"}}}`,
	} {
		var request Request
		if err := Decode([]byte(input), &request); err == nil {
			t.Errorf("accepted duplicate binding keys in %s", input)
		}
	}
}

func bindingRequests() []Request {
	return []Request{
		{ID: "create", Method: "POST", Path: "/orders", Outputs: bindingMap[Output]{"id": {Pointer: "/id", Type: "string"}}},
		{ID: "lookup", Method: "GET", Path: "/orders/{{id}}"},
	}
}
