package diff

import (
	"encoding/json"
	"strings"
	"testing"

	"stateproof/internal/database"
	"stateproof/internal/workflow"
)

func TestCorrespondingCompositeKeysKeepRawEvidence(t *testing.T) {
	seed := state(row(`[9,10]`, `{"account":9,"cents":0,"payment":10}`))
	left := state(
		row(`[9,10]`, `{"account":9,"cents":100,"payment":10}`),
		row(`[1,9007199254740993]`, `{"account":1,"cents":300,"payment":9007199254740993}`),
	)
	right := state(
		row(`[9,10]`, `{"account":9,"cents":100,"payment":10}`),
		row(`[1,9007199254740994]`, `{"account":1,"cents":300,"payment":9007199254740994}`),
	)
	pairs := map[string]map[string]workflow.GeneratedIDPair{
		"public.payments": {
			"payment": {Baseline: json.RawMessage("9007199254740993"), Candidate: json.RawMessage("9007199254740994")},
		},
	}
	changes, err := Rows(seed, left, right, pairs)
	if err != nil || len(changes) != 0 {
		t.Fatalf("equivalent rows yielded %v, %v", changes, err)
	}

	updated := json.RawMessage(`{"account":1,"cents":600,"payment":9007199254740994}`)
	right["public.payments"].Rows[`[1,9007199254740994]`] = updated
	changes, err = Rows(seed, left, right, pairs)
	if err != nil || len(changes) != 1 {
		t.Fatalf("amount change yielded %v, %v", changes, err)
	}
	change := changes[0]
	if string(change.Key) != `[1,9007199254740993]` || string(change.CandidateKey) != `[1,9007199254740994]` ||
		string(change.Candidate) != string(updated) || change.Before != nil ||
		change.BaselineOperation != "insert" || change.CandidateOperation != "insert" {
		t.Fatalf("incorrect raw evidence: %+v", change)
	}
}

func TestPostgresReferenceComparisonChecksEachLane(t *testing.T) {
	before := state()
	base := state(row(`[1,2]`, `{"account":1,"payment":2,"reference":"base"}`))
	pairs := map[string]map[string]workflow.GeneratedIDPair{
		"public.payments": {
			"reference": {Baseline: json.RawMessage(`"base"`), Candidate: json.RawMessage(`"cand"`)},
		},
	}
	for _, tc := range []struct {
		name  string
		value string
		agree bool
	}{
		{"mapped", `"cand"`, true},
		{"same raw value", `"base"`, false},
		{"token-shaped array", `[0]`, false},
		{"JSON null", `null`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			right := state(row(`[1,2]`, `{"account":1,"payment":2,"reference":`+tc.value+`}`))
			changes, err := Rows(before, base, right, pairs)
			if err != nil || (len(changes) == 0) != tc.agree {
				t.Fatalf("unexpected reference comparison: %v, %v", changes, err)
			}
			if !tc.agree {
				columns := changes[0].IDCorrespondenceColumns
				if len(columns) != 1 || columns[0] != "reference" {
					t.Fatalf("missing correspondence evidence: %+v", changes[0])
				}
			}
		})
	}
}

func TestPostgresCorrespondenceCannotReinterpretInitialRows(t *testing.T) {
	pairs := map[string]map[string]workflow.GeneratedIDPair{
		"public.payments": {
			"payment": {Baseline: json.RawMessage("2"), Candidate: json.RawMessage("3")},
		},
	}
	for _, seed := range []database.State{
		state(row(`[1,2]`, `{"account":1,"payment":2}`)),
		state(row(`[1,3]`, `{"account":1,"payment":3}`)),
	} {
		changes, err := Rows(seed, seed, seed, pairs)
		if err == nil || !strings.Contains(err.Error(), "initial state of column payment") || len(changes) != 0 {
			t.Fatalf("initial state collision yielded %v, %v", changes, err)
		}
	}
}
