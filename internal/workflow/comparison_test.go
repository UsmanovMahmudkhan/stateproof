package workflow

import (
	"encoding/json"
	"strings"
	"testing"
)

func orderPolicy() *ComparisonPolicy {
	return &ComparisonPolicy{Version: 1, GeneratedIDs: []GeneratedIDRule{{
		Output: "orderId", HTTPReferences: []HTTPReference{{StepID: "find", Pointer: "/id"}},
	}}}
}

func comparisonRecording() Recording {
	return Recording{Version: DependentVersion, Steps: []Step{
		{Request: Request{ID: "create", Outputs: bindingMap[Output]{"orderId": {Pointer: "/id", Type: "string"}}}},
		{Request: Request{ID: "find"}},
		{Request: Request{ID: "other"}},
	}}
}

func observations(first, second string) []Observation {
	return []Observation{{Status: 201, Body: json.RawMessage(first)}, {Status: 200, Body: json.RawMessage(second)}, {Status: 200}}
}

func TestPostgresColumnsUseTheResolvedHTTPPair(t *testing.T) {
	recording := comparisonRecording()
	projected := []Table{{Schema: "public", Name: "orders", Columns: []string{"id", "parent_id"}}}
	policy := orderPolicy()
	withoutPostgres, err := policy.Compile(recording, projected)
	if err != nil {
		t.Fatal(err)
	}
	policy.GeneratedIDs[0].PostgresColumns = []PostgreSQLColumn{
		{Schema: "public", Table: "orders", Column: "id"},
		{Schema: "public", Table: "orders", Column: "parent_id"},
	}
	compiled, err := policy.Compile(recording, projected)
	if err != nil || compiled.SHA256 == withoutPostgres.SHA256 {
		t.Fatalf("digest did not incorporate PostgreSQL selectors: %v", err)
	}
	base := observations(`{"id":"base"}`, `{"id":"base"}`)
	cand := observations(`{"id":"cand"}`, `{"id":"cand"}`)
	result, err := compiled.Compare(base, cand)
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"id", "parent_id"} {
		pair := result.PostgreSQLIDs["public.orders"][col]
		if string(pair.Baseline) != `"base"` || string(pair.Candidate) != `"cand"` {
			t.Fatalf("unexpected pair for %s: %+v", col, pair)
		}
	}
	same, err := compiled.Compare(base, base)
	if err != nil || len(same.PostgreSQLIDs) != 0 {
		t.Fatalf("equal IDs should keep exact comparison: %+v, %v", same, err)
	}
}

func TestPostgresSelectorsRequireUniqueProjectedSafeColumns(t *testing.T) {
	recording := comparisonRecording()
	recording.RedactFields = []string{"external_value"}
	tables := []Table{{Schema: "public", Name: "orders", Columns: []string{"id", "external_value"}}}
	valid := PostgreSQLColumn{Schema: "public", Table: "orders", Column: "id"}
	for _, tc := range []struct {
		name      string
		selectors []PostgreSQLColumn
	}{
		{"duplicate", []PostgreSQLColumn{valid, valid}},
		{"outside projection", []PostgreSQLColumn{{Schema: "public", Table: "orders", Column: "unobserved"}}},
		{"sensitive", []PostgreSQLColumn{{Schema: "public", Table: "orders", Column: "external_value"}}},
		{"invalid identifier", []PostgreSQLColumn{{Schema: "public", Table: "orders", Column: "order.id"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := orderPolicy()
			policy.GeneratedIDs[0].PostgresColumns = tc.selectors
			if _, err := policy.Compile(recording, tables); err == nil {
				t.Fatal("accepted invalid PostgreSQL column selector")
			}
		})
	}
}

func TestGeneratedIDComparisonPreservesRawBodiesAndScope(t *testing.T) {
	policy, err := orderPolicy().Compile(comparisonRecording(), nil)
	if err != nil {
		t.Fatal(err)
	}
	left := observations(`{"id":"base","amount":1250}`, `{"id":"base","amount":1250}`)
	right := observations(`{"id":"candidate","amount":1250}`, `{"id":"candidate","amount":1250}`)
	result, err := policy.Compare(left, right)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Equivalent[0] || !result.Equivalent[1] || len(result.Equivalent) != 2 || len(result.GeneratedIDMatches) != 2 {
		t.Fatalf("wrong comparison result: %+v", result)
	}
	match := result.GeneratedIDMatches[1]
	if match.StepID != "find" || match.Pointer != "/id" || match.Output != "orderId" ||
		string(match.Baseline) != `"base"` || string(match.Candidate) != `"candidate"` {
		t.Fatalf("wrong match evidence: %+v", match)
	}
	if string(left[0].Body) != `{"id":"base","amount":1250}` || string(right[1].Body) != `{"id":"candidate","amount":1250}` {
		t.Fatal("comparison changed the raw observations")
	}
	samePolicy, err := orderPolicy().Compile(comparisonRecording(), nil)
	if err != nil || samePolicy.SHA256 != policy.SHA256 || len(policy.SHA256) != 64 {
		t.Fatalf("policy fingerprint is unstable: %v", err)
	}
}

func TestGeneratedIDComparisonPreservesRegression(t *testing.T) {
	policy, err := orderPolicy().Compile(comparisonRecording(), nil)
	if err != nil {
		t.Fatal(err)
	}
	left := observations(`{"id":"base","amount":1250}`, `{"id":"base","amount":1250}`)
	for _, tc := range []struct {
		name, body, wantActual string
		status                 int
	}{
		{"business field changed", `{"id":"candidate","amount":2500}`, "", 200},
		{"status changed", `{"id":"candidate","amount":1250}`, "", 202},
		{"raw match points to wrong order", `{"id":"base","amount":1250}`, `"base"`, 200},
		{"removed reference", `{"amount":1250}`, "", 200},
		{"reference type changed", `{"id":{"value":"candidate"},"amount":1250}`, `{"value":"candidate"}`, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			right := observations(`{"id":"candidate","amount":1250}`, tc.body)
			right[1].Status = tc.status
			result, err := policy.Compare(left, right)
			if err != nil {
				t.Fatal(err)
			}
			if !result.Equivalent[0] || result.Equivalent[1] {
				t.Fatalf("comparison suppressed a regression: %+v", result)
			}
			if tc.name == "business field changed" || tc.name == "status changed" {
				if len(result.ReferenceMismatches) != 0 {
					t.Fatalf("reported a reference mismatch: %+v", result)
				}
				return
			}
			if len(result.ReferenceMismatches) != 1 ||
				string(result.ReferenceMismatches[0].Expected) != `"candidate"` ||
				string(result.ReferenceMismatches[0].Actual) != tc.wantActual {
				t.Fatalf("wrong mismatch evidence: %+v", result)
			}
		})
	}
}

func TestGeneratedIDComparisonRejectsUnreliableMapping(t *testing.T) {
	recording := comparisonRecording()
	recording.Steps[0].Request.Outputs["secondId"] = Output{Type: "string", Pointer: "/second"}
	policy := orderPolicy()
	policy.GeneratedIDs = append(policy.GeneratedIDs, GeneratedIDRule{Output: "secondId"})
	compiled, err := policy.Compile(recording, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ left, right, want string }{
		{`{"id":"one","second":"one"}`, `{"id":"two","second":"three"}`, "not one-to-one"},
		{`{"id":"one","second":"three"}`, `{"id":"two","second":"two"}`, "not one-to-one"},
		{`{"id":"one","second":"four"}`, `{"id":"two","second":"[REDACTED]"}`, "invalid generated ID"},
		{`{"id":"one","second":"four"}`, `{"id":"two","second":"three"}`, "baseline reference"},
	} {
		_, err := compiled.Compare(observations(tc.left, `{"id":"wrong"}`), observations(tc.right, `{"id":"two"}`))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("wanted error containing %q, got %v", tc.want, err)
		}
	}
}

func TestComparisonPolicyRejectsInvalidSelectors(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*ComparisonPolicy, *Recording)
	}{
		{"wrong policy version", func(p *ComparisonPolicy, _ *Recording) { p.Version = 2 }},
		{"legacy recording", func(_ *ComparisonPolicy, r *Recording) { r.Version = Version }},
		{"undeclared output", func(p *ComparisonPolicy, _ *Recording) { p.GeneratedIDs[0].Output = "unknown" }},
		{"duplicate rule", func(p *ComparisonPolicy, _ *Recording) { p.GeneratedIDs = append(p.GeneratedIDs, p.GeneratedIDs[0]) }},
		{"producer step reference", func(p *ComparisonPolicy, _ *Recording) { p.GeneratedIDs[0].HTTPReferences[0].StepID = "create" }},
		{"unknown step", func(p *ComparisonPolicy, _ *Recording) { p.GeneratedIDs[0].HTTPReferences[0].StepID = "unknown" }},
		{"secret key", func(p *ComparisonPolicy, _ *Recording) { p.GeneratedIDs[0].HTTPReferences[0].Pointer = "/sessionToken" }},
		{"custom redaction", func(_ *ComparisonPolicy, r *Recording) { r.RedactFields = []string{"id"} }},
		{"duplicate reference", func(p *ComparisonPolicy, _ *Recording) {
			p.GeneratedIDs[0].HTTPReferences = append(p.GeneratedIDs[0].HTTPReferences, HTTPReference{StepID: "find", Pointer: "/id"})
		}},
		{"overlapping reference", func(p *ComparisonPolicy, _ *Recording) {
			p.GeneratedIDs[0].HTTPReferences = append(p.GeneratedIDs[0].HTTPReferences, HTTPReference{StepID: "find", Pointer: "/id/value"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy, recording := orderPolicy(), comparisonRecording()
			tc.edit(policy, &recording)
			if _, err := policy.Compile(recording, nil); err == nil {
				t.Fatal("accepted an invalid comparison policy")
			}
		})
	}
}

func TestGeneratedIDComparisonUsesExactIntegerIdentity(t *testing.T) {
	recording := comparisonRecording()
	recording.Steps[0].Request.Outputs["orderId"] = Output{Pointer: "/id", Type: "number"}
	config := orderPolicy()
	policy, err := config.Compile(recording, nil)
	if err != nil {
		t.Fatal(err)
	}
	left := observations(`{"id":9007199254740993}`, `{"id":9007199254740993}`)
	right := observations(`{"id":9007199254740995}`, `{"id":9007199254740995}`)
	got, err := policy.Compare(left, right)
	if err != nil || !got.Equivalent[1] || string(got.GeneratedIDMatches[1].Baseline) != "9007199254740993" {
		t.Fatalf("integer identity changed: %+v, %v", got, err)
	}
	for _, representation := range []string{"1.0", "1e0", "-0"} {
		right[0].Body = json.RawMessage(`{"id":` + representation + `}`)
		if _, err := policy.Compare(left, right); err == nil {
			t.Fatalf("accepted noncanonical numeric ID %q", representation)
		}
	}
	recording.Steps[0].Request.Outputs["orderId"] = Output{Pointer: "/anotherId", Type: "number"}
	other, err := config.Compile(recording, nil)
	if err != nil || other.SHA256 == policy.SHA256 {
		t.Fatalf("resolved producer is missing from policy fingerprint: %v", err)
	}
}

func TestGeneratedIDComparisonDistinguishesMissingRootFromNull(t *testing.T) {
	config := orderPolicy()
	config.GeneratedIDs[0].HTTPReferences[0].Pointer = ""
	policy, err := config.Compile(comparisonRecording(), nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := policy.Compare(observations(`{"id":"a"}`, `"a"`), observations(`{"id":"b"}`, ""))
	if err != nil || result.Equivalent[1] || len(result.ReferenceMismatches) != 1 || result.ReferenceMismatches[0].Actual != nil {
		t.Fatalf("missing response root was not reported accurately: %+v, %v", result, err)
	}
}
