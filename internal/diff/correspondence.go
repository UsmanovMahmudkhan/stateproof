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

type rowLane int

const (
	initialLane rowLane = iota
	baselineLane
	candidateLane
)

type comparedRow struct {
	key        string
	raw        json.RawMessage
	comparison json.RawMessage
	matched    map[string]bool
}

func compareCorrespondingRows(table string, initial, baseline, candidate database.TableState, columns map[string]workflow.GeneratedIDPair) ([]RowChange, error) {
	before, err := indexCorrespondingRows(initial, columns, initialLane)
	if err != nil {
		return nil, err
	}
	left, err := indexCorrespondingRows(baseline, columns, baselineLane)
	if err != nil {
		return nil, err
	}
	right, err := indexCorrespondingRows(candidate, columns, candidateLane)
	if err != nil {
		return nil, err
	}
	keys := map[string]struct{}{}
	for key := range left {
		keys[key] = struct{}{}
	}
	for key := range right {
		keys[key] = struct{}{}
	}
	columnOrder := slices.Sorted(maps.Keys(columns))
	var changes []RowChange
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		a, b := left[key], right[key]
		if bytes.Equal(a.comparison, b.comparison) {
			continue
		}
		displayKey := a.key
		if displayKey == "" {
			displayKey = b.key
		}
		change := rowChange(table, initial.KeyColumns, displayKey, before[key].raw, a.raw, b.raw)
		if a.raw != nil && b.raw != nil {
			if a.key != b.key {
				change.CandidateKey = json.RawMessage(b.key)
			}
			for _, column := range columnOrder {
				if a.matched[column] != b.matched[column] {
					change.IDCorrespondenceColumns = append(change.IDCorrespondenceColumns, column)
				}
			}
		}
		changes = append(changes, change)
	}
	return changes, nil
}

func indexCorrespondingRows(state database.TableState, rules map[string]workflow.GeneratedIDPair, lane rowLane) (map[string]comparedRow, error) {
	rows := make(map[string]comparedRow, len(state.Rows))
	columns := slices.Sorted(maps.Keys(rules))
	for rawKey, row := range state.Rows {
		var values map[string]json.RawMessage
		if err := json.Unmarshal(row, &values); err != nil {
			return nil, errors.New("invalid projected row")
		}
		result := comparedRow{key: rawKey, raw: row}
		for _, column := range columns {
			pair := rules[column]
			value, found := values[column]
			if !found {
				return nil, fmt.Errorf("projected row is missing column %s", column)
			}
			baselineID := bytes.Equal(value, pair.Baseline)
			candidateID := bytes.Equal(value, pair.Candidate)
			if lane == initialLane && (baselineID || candidateID) {
				return nil, fmt.Errorf("generated ID is present in the initial state of column %s", column)
			}
			if (lane == baselineLane && baselineID) || (lane == candidateLane && candidateID) {
				if result.matched == nil {
					result.matched = map[string]bool{}
				}
				result.matched[column] = true
				values[column] = json.RawMessage("[0]")
			} else {
				literal := append([]byte("[1,"), value...)
				values[column] = append(literal, ']')
			}
		}
		parts := make([]json.RawMessage, len(state.KeyColumns))
		for i, column := range state.KeyColumns {
			parts[i] = values[column]
		}
		key, err := json.Marshal(parts)
		if err != nil {
			return nil, errors.New("invalid primary key in row comparison")
		}
		if _, exists := rows[string(key)]; exists {
			return nil, errors.New("ambiguous primary key in row comparison")
		}
		if lane != initialLane {
			result.comparison, err = json.Marshal(values)
			if err != nil {
				return nil, errors.New("invalid row comparison")
			}
		}
		rows[string(key)] = result
	}
	return rows, nil
}
