package diff

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"stateproof/internal/database"
	"stateproof/internal/workflow"
)

func TestRowsDistinguishMutationsAndSuppressSharedChanges(t *testing.T) {
	before := state(row("[1,2]", "{\"cents\":0}"), row("[3,4]", "{\"cents\":0}"))
	baseline := state(row("[1,2]", "{\"cents\":300}"), row("[7,8]", "{\"cents\":500}"))
	candidate := state(row("[1,2]", "{\"cents\":600}"), row("[3,4]", "{\"cents\":0}"),
		row("[5,6]", "{\"cents\":null}"), row("[7,8]", "{\"cents\":500}"))
	changes, err := Rows(before, baseline, candidate, nil)
	if err != nil {
		t.Fatal(err)
	}
	var pairs []string
	for _, change := range changes {
		pairs = append(pairs, string(change.Key)+":"+change.BaselineOperation+"/"+change.CandidateOperation)
	}
	if want := []string{"[1,2]:update/update", "[3,4]:delete/unchanged", "[5,6]:unchanged/insert"}; !slices.Equal(pairs, want) {
		t.Fatalf("change pairs = %v, want %v", pairs, want)
	}
}

func TestHTTPStatusAndArrayOrderAreObservable(t *testing.T) {
	baseline := workflow.Observation{Status: 200, Body: json.RawMessage("[1,2]")}
	for _, candidate := range []workflow.Observation{
		{Status: 201, Body: json.RawMessage("[1,2]")},
		{Status: 200, Body: json.RawMessage("[2,1]")},
		{Status: 200, Body: json.RawMessage("null")},
	} {
		if SameHTTP(baseline, candidate) {
			t.Fatalf("discarded HTTP difference: %+v", candidate)
		}
	}
}

func FuzzRowOrder(f *testing.F) {
	f.Add("before", "after")
	f.Fuzz(func(t *testing.T, first, second string) {
		left, err := json.Marshal(first)
		if err != nil {
			t.Fatal(err)
		}
		right, err := json.Marshal(second)
		if err != nil {
			t.Fatal(err)
		}
		a, b := row("[1,1]", string(left)), row("[1,2]", string(right))
		before := state()
		rows1, err := Rows(before, state(a, b), state(), nil)
		if err != nil {
			t.Fatal(err)
		}
		rows2, err := Rows(before, state(b, a), state(), nil)
		if err != nil || !reflect.DeepEqual(rows1, rows2) {
			t.Fatalf("diff depends on insertion order")
		}
	})
}

type keyedRow struct{ key, body string }

func row(key, body string) keyedRow { return keyedRow{key, body} }

func state(values ...keyedRow) database.State {
	rows := make(map[string]json.RawMessage, len(values))
	for _, value := range values {
		rows[value.key] = json.RawMessage(value.body)
	}
	return database.State{"public.payments": {KeyColumns: []string{"account", "payment"}, Rows: rows}}
}
