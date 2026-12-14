package diff

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"stateproof/internal/database"
	"stateproof/internal/workflow"
)

type HTTPChange struct {
	StepID    string               `json:"stepId"`
	Baseline  workflow.Observation `json:"baseline"`
	Candidate workflow.Observation `json:"candidate"`
}

type RowChange struct {
	Table                   string          `json:"table"`
	KeyColumns              []string        `json:"keyColumns"`
	Key                     json.RawMessage `json:"key"`
	CandidateKey            json.RawMessage `json:"candidateKey,omitempty"`
	Before                  json.RawMessage `json:"before"`
	Baseline                json.RawMessage `json:"baseline"`
	Candidate               json.RawMessage `json:"candidate"`
	BaselineOperation       string          `json:"baselineOperation"`
	CandidateOperation      string          `json:"candidateOperation"`
	IDCorrespondenceColumns []string        `json:"idCorrespondenceColumns,omitempty"`
}

func SameHTTP(a, b workflow.Observation) bool {
	return a.Status == b.Status && bytes.Equal(a.Body, b.Body)
}

func HTTP(requests []workflow.Request, baseline, candidate []workflow.Observation, equivalent map[int]bool) []HTTPChange {
	changes := []HTTPChange{}
	for i, response := range baseline {
		same, compared := equivalent[i]
		if !compared {
			same = SameHTTP(response, candidate[i])
		}
		if !same {
			changes = append(changes, HTTPChange{StepID: requests[i].ID, Baseline: response, Candidate: candidate[i]})
		}
	}
	return changes
}

func SameState(a, b database.State) bool {
	return maps.EqualFunc(a, b, func(left, right database.TableState) bool {
		return slices.Equal(left.KeyColumns, right.KeyColumns) &&
			maps.EqualFunc(left.Rows, right.Rows, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) })
	})
}

func Rows(before, baseline, candidate database.State, generatedIDs map[string]map[string]workflow.GeneratedIDPair) ([]RowChange, error) {
	if len(before) != len(baseline) || len(before) != len(candidate) {
		return nil, errors.New("observed table set changed during replay")
	}
	changes := []RowChange{}
	for _, name := range slices.Sorted(maps.Keys(before)) {
		seed := before[name]
		base, foundBase := baseline[name]
		cand, foundCand := candidate[name]
		if !foundBase || !foundCand || !slices.Equal(seed.KeyColumns, base.KeyColumns) ||
			!slices.Equal(seed.KeyColumns, cand.KeyColumns) {
			return nil, fmt.Errorf("observed primary key for %s changed during replay", name)
		}
		if columns := generatedIDs[name]; len(columns) != 0 {
			matched, err := compareCorrespondingRows(name, seed, base, cand, columns)
			if err != nil {
				return nil, fmt.Errorf("PostgreSQL comparison for %s: %w", name, err)
			}
			changes = append(changes, matched...)
			continue
		}
		keys := map[string]struct{}{}
		for key := range base.Rows {
			keys[key] = struct{}{}
		}
		for key := range cand.Rows {
			keys[key] = struct{}{}
		}
		for _, key := range slices.Sorted(maps.Keys(keys)) {
			left, right := base.Rows[key], cand.Rows[key]
			if bytes.Equal(left, right) {
				continue
			}
			changes = append(changes, rowChange(name, seed.KeyColumns, key, seed.Rows[key], left, right))
		}
	}
	return changes, nil
}

func rowChange(table string, columns []string, key string, initial, baseline, candidate json.RawMessage) RowChange {
	return RowChange{
		Table: table, KeyColumns: columns, Key: json.RawMessage(key), Before: initial,
		Baseline: baseline, Candidate: candidate,
		BaselineOperation: operation(initial, baseline), CandidateOperation: operation(initial, candidate),
	}
}

func operation(before, after json.RawMessage) string {
	switch {
	case bytes.Equal(before, after):
		return "unchanged"
	case before == nil:
		return "insert"
	case after == nil:
		return "delete"
	default:
		return "update"
	}
}
