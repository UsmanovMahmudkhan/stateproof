package workflow

import (
	"strings"
	"testing"
)

func TestJSONPreservesNumbersAndRedactsNestedFields(t *testing.T) {
	input := []byte("{\"values\":[9007199254740993, {\"Client-Secret\":\"demo-secret\", \"tax_id\":\"dummy\"}], \"a\":true}")
	got, err := PrepareJSON(input, []string{"taxId"}, true)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"a\":true,\"values\":[9007199254740993,{\"Client-Secret\":\"[REDACTED]\",\"tax_id\":\"[REDACTED]\"}]}"
	if string(got) != want {
		t.Fatalf("JSON = %s, want %s", got, want)
	}
	if _, err := PrepareJSON(input, nil, false); err == nil {
		t.Fatal("sensitive request was accepted")
	}
	if _, err := PrepareJSON([]byte("{\"a\":1,\"a\":2}"), nil, false); err == nil {
		t.Fatal("ambiguous JSON was accepted")
	}
}

func TestTargetsAndHeaders(t *testing.T) {
	for _, path := range []string{
		"http://external.example/refund", "//external.example/refund", "/%2fexternal.example/refund",
		"/a%0ab", "/a\\b", "/a?access_token=dummy", "/a?proxY-authorIzation=dummy", "/a#fragment",
	} {
		if err := ValidatePath(path, nil); err == nil {
			t.Errorf("accepted unsafe path %q", path)
		}
	}
	request := Request{ID: "demo", Method: "POST", Path: "/refunds?limit=2"}
	if err := request.Validate(nil); err != nil {
		t.Fatal(err)
	}
	for _, headers := range []map[string]string{
		{"Authorization": "Bearer dummy"},
		{"Accept": "application/json\r\nHost: external.example"},
		{"Accept": "application/json", "accept": "application/json"},
	} {
		request.Headers = headers
		if err := request.Validate(nil); err == nil {
			t.Fatalf("accepted unsafe headers %v", headers)
		}
	}
}

func TestDocumentBounds(t *testing.T) {
	for _, input := range []string{"{} {}", "{\"unknown\":true}"} {
		var script Script
		if err := Decode([]byte(input), &script); err == nil {
			t.Errorf("accepted invalid script %q", input)
		}
	}
	if _, err := PrepareJSON([]byte(strings.Repeat(" ", MaxMessageBytes+1)), nil, false); err == nil {
		t.Fatal("accepted oversized JSON")
	}
}
