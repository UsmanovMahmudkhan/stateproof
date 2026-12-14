package workflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
)

const maxIDSelectors = 128

var idInteger = regexp.MustCompile(`^(0|-?[1-9][0-9]*)$`)

type ComparisonPolicy struct {
	Version      int               `json:"version"`
	GeneratedIDs []GeneratedIDRule `json:"generatedIDs"`
}

type GeneratedIDRule struct {
	Output          string             `json:"output"`
	HTTPReferences  []HTTPReference    `json:"httpReferences,omitempty"`
	PostgresColumns []PostgreSQLColumn `json:"postgresColumns,omitempty"`
}

type HTTPReference struct {
	StepID  string `json:"stepId"`
	Pointer string `json:"pointer"`
}

type PostgreSQLColumn struct {
	Schema string `json:"schema"`
	Table  string `json:"table"`
	Column string `json:"column"`
}

type HTTPComparison struct {
	SHA256          string
	selectors       [][]idSelector
	postgresOutputs map[string]map[string]string
}

type idSelector struct {
	name    string
	stepID  string
	pointer string
	tokens  []string
	kind    string
}

type GeneratedIDMatch struct {
	StepID    string          `json:"stepId"`
	Pointer   string          `json:"pointer"`
	Output    string          `json:"output"`
	Baseline  json.RawMessage `json:"baseline"`
	Candidate json.RawMessage `json:"candidate"`
}

type IDReferenceMismatch struct {
	StepID   string          `json:"stepId"`
	Pointer  string          `json:"pointer"`
	Output   string          `json:"output"`
	Expected json.RawMessage `json:"expected"`
	Actual   json.RawMessage `json:"actual,omitempty"`
}

type HTTPComparisonResult struct {
	Equivalent          map[int]bool
	GeneratedIDMatches  []GeneratedIDMatch
	ReferenceMismatches []IDReferenceMismatch
	PostgreSQLIDs       map[string]map[string]GeneratedIDPair
}

type GeneratedIDPair struct {
	Baseline  json.RawMessage
	Candidate json.RawMessage
}

func (p *ComparisonPolicy) Compile(recording Recording, tables []Table) (*HTTPComparison, error) {
	if p == nil {
		return nil, nil
	}
	if p.Version != 1 {
		return nil, errors.New("unsupported comparison policy version")
	}
	if recording.Version != DependentVersion {
		return nil, errors.New("generated ID comparison requires a version 2 recording")
	}
	if len(p.GeneratedIDs) == 0 || len(p.GeneratedIDs) > maxIDSelectors {
		return nil, errors.New("comparison policy requires between 1 and 128 generated ID rules")
	}

	type declaration struct {
		index  int
		output Output
	}
	type producerIdentity struct {
		StepID  string `json:"stepId"`
		Pointer string `json:"pointer"`
		Type    string `json:"type"`
	}
	outputs := map[string]declaration{}
	steps := map[string]int{}
	for i, step := range recording.Steps {
		steps[step.Request.ID] = i
		for name, output := range step.Request.Outputs {
			outputs[name] = declaration{index: i, output: output}
		}
	}

	c := &HTTPComparison{
		selectors:       make([][]idSelector, len(recording.Steps)),
		postgresOutputs: map[string]map[string]string{},
	}
	projections := map[string][]string{}
	for _, table := range tables {
		projections[table.NameParts()] = table.Columns
	}
	used := map[string]bool{}
	count := 0
	producers := make([]producerIdentity, 0, len(p.GeneratedIDs))
	for _, rule := range p.GeneratedIDs {
		decl, found := outputs[rule.Output]
		if !found {
			return nil, errors.New("comparison rule refers to an undeclared output")
		}
		if used[rule.Output] || (decl.output.Type != "string" && decl.output.Type != "number") {
			return nil, fmt.Errorf("output %s must be a unique string or number rule", rule.Output)
		}
		used[rule.Output] = true
		count += len(rule.HTTPReferences) + len(rule.PostgresColumns) + 1
		if count > maxIDSelectors {
			return nil, errors.New("comparison policy exceeds 128 selectors")
		}
		producer := HTTPReference{StepID: recording.Steps[decl.index].Request.ID, Pointer: decl.output.Pointer}
		producers = append(producers, producerIdentity{StepID: producer.StepID, Pointer: producer.Pointer, Type: decl.output.Type})
		if err := c.add(decl.index, rule.Output, producer, decl.output.Type, recording.RedactFields); err != nil {
			return nil, err
		}
		for _, ref := range rule.HTTPReferences {
			index, found := steps[ref.StepID]
			if !found || index <= decl.index {
				return nil, fmt.Errorf("reference for output %s must name a later step", rule.Output)
			}
			if err := c.add(index, rule.Output, ref, "", recording.RedactFields); err != nil {
				return nil, err
			}
		}
		if err := c.addPostgresColumns(rule, projections, recording.RedactFields); err != nil {
			return nil, err
		}
	}
	data, err := json.Marshal(struct {
		Policy    *ComparisonPolicy  `json:"policy"`
		Producers []producerIdentity `json:"producers"`
	}{Policy: p, Producers: producers})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	c.SHA256 = hex.EncodeToString(sum[:])
	return c, nil
}

func (c *HTTPComparison) addPostgresColumns(rule GeneratedIDRule, projections map[string][]string, redact []string) error {
	for _, ref := range rule.PostgresColumns {
		if !Identifier(ref.Schema) || !Identifier(ref.Table) || !Identifier(ref.Column) {
			return fmt.Errorf("invalid PostgreSQL column selector for output %s", rule.Output)
		}
		table := ref.Schema + "." + ref.Table
		if Sensitive(ref.Column, redact) || !slices.Contains(projections[table], ref.Column) {
			return fmt.Errorf("PostgreSQL column selector for output %s must name a projected non-sensitive column", rule.Output)
		}
		if c.postgresOutputs[table] == nil {
			c.postgresOutputs[table] = map[string]string{}
		}
		if _, exists := c.postgresOutputs[table][ref.Column]; exists {
			return fmt.Errorf("duplicate PostgreSQL column selector for %s.%s", table, ref.Column)
		}
		c.postgresOutputs[table][ref.Column] = rule.Output
	}
	return nil
}

func (c *HTTPComparison) add(index int, name string, ref HTTPReference, kind string, redact []string) error {
	tokens, err := parsePointer(ref.Pointer, redact)
	if err != nil {
		return fmt.Errorf("comparison selector for output %s: %w", name, err)
	}
	for _, prior := range c.selectors[index] {
		n := min(len(tokens), len(prior.tokens))
		if slices.Equal(tokens[:n], prior.tokens[:n]) {
			return fmt.Errorf("duplicate or overlapping comparison selectors at step %s", ref.StepID)
		}
	}
	c.selectors[index] = append(c.selectors[index], idSelector{
		name: name, stepID: ref.StepID, pointer: ref.Pointer, tokens: tokens, kind: kind,
	})
	return nil
}

type idPair struct {
	left  any
	right any
}

type correspondence struct {
	outputs map[string]idPair
	left    map[any]any
	right   map[any]any
}

func (m correspondence) add(name string, pair idPair) bool {
	if other, found := m.left[pair.left]; found && other != pair.right {
		return false
	}
	if other, found := m.right[pair.right]; found && other != pair.left {
		return false
	}
	m.outputs[name] = pair
	m.left[pair.left] = pair.right
	m.right[pair.right] = pair.left
	return true
}

func (c *HTTPComparison) Compare(baseline, candidate []Observation) (HTTPComparisonResult, error) {
	var result HTTPComparisonResult
	if c == nil {
		return result, nil
	}
	if len(c.selectors) != len(baseline) || len(baseline) != len(candidate) {
		return result, errors.New("comparison policy requires observations for every step")
	}
	result.Equivalent = map[int]bool{}
	mapping := correspondence{outputs: map[string]idPair{}, left: map[any]any{}, right: map[any]any{}}
	for i, selectors := range c.selectors {
		if len(selectors) == 0 {
			continue
		}
		equivalent, err := result.compareStep(baseline[i], candidate[i], selectors, mapping)
		if err != nil {
			return HTTPComparisonResult{}, err
		}
		result.Equivalent[i] = equivalent
	}
	result.PostgreSQLIDs = c.postgresIDs(mapping)
	return result, nil
}

func (c *HTTPComparison) postgresIDs(mapping correspondence) map[string]map[string]GeneratedIDPair {
	pairs := map[string]map[string]GeneratedIDPair{}
	for table, columns := range c.postgresOutputs {
		for column, output := range columns {
			pair := mapping.outputs[output]
			if pair.left == pair.right {
				continue
			}
			if pairs[table] == nil {
				pairs[table] = map[string]GeneratedIDPair{}
			}
			pairs[table][column] = GeneratedIDPair{Baseline: evidenceJSON(pair.left), Candidate: evidenceJSON(pair.right)}
		}
	}
	return pairs
}

func (r *HTTPComparisonResult) compareStep(baseline, candidate Observation, selectors []idSelector, mapping correspondence) (bool, error) {
	left, err := decodeJSONValue(baseline.Body)
	if err != nil {
		return false, fmt.Errorf("comparison requires a baseline JSON body at step %s", selectors[0].stepID)
	}
	var right any
	if len(candidate.Body) != 0 {
		right, err = decodeJSONValue(candidate.Body)
		if err != nil {
			return false, fmt.Errorf("comparison requires a valid candidate JSON body at step %s", selectors[0].stepID)
		}
	}
	mismatches := len(r.ReferenceMismatches)
	for _, selector := range selectors {
		a, foundA := getValue(left, selector.tokens)
		b, foundB := getValue(right, selector.tokens)
		foundB = foundB && len(candidate.Body) != 0
		if selector.kind != "" {
			if !foundA || !foundB || !validID(selector.kind, a) || !validID(selector.kind, b) {
				return false, fmt.Errorf("invalid generated ID for output %s at step %s", selector.name, selector.stepID)
			}
			if !mapping.add(selector.name, idPair{left: a, right: b}) {
				return false, fmt.Errorf("generated ID mapping for output %s is not one-to-one at step %s", selector.name, selector.stepID)
			}
		} else {
			pair := mapping.outputs[selector.name]
			if !foundA || a != pair.left {
				return false, fmt.Errorf("baseline reference for output %s does not match at step %s", selector.name, selector.stepID)
			}
			if !foundB || b != pair.right {
				mismatch := IDReferenceMismatch{
					StepID: selector.stepID, Pointer: selector.pointer, Output: selector.name,
					Expected: evidenceJSON(pair.right),
				}
				if foundB {
					mismatch.Actual = evidenceJSON(b)
				}
				r.ReferenceMismatches = append(r.ReferenceMismatches, mismatch)
				continue
			}
		}

		if a != b {
			r.GeneratedIDMatches = append(r.GeneratedIDMatches, GeneratedIDMatch{
				StepID: selector.stepID, Pointer: selector.pointer, Output: selector.name,
				Baseline: evidenceJSON(a), Candidate: evidenceJSON(b),
			})
		}
		setValue(&left, selector.tokens, nil)
		setValue(&right, selector.tokens, nil)
	}
	if mismatches != len(r.ReferenceMismatches) || baseline.Status != candidate.Status {
		return false, nil
	}
	leftJSON, err := json.Marshal(left)
	if err != nil {
		return false, err
	}
	rightJSON, err := json.Marshal(right)
	if err != nil {
		return false, err
	}
	return bytes.Equal(leftJSON, rightJSON), nil
}

func validID(kind string, value any) bool {
	if !(Output{Type: kind}).matches(value) || value == "" || value == "[REDACTED]" {
		return false
	}
	if number, ok := value.(json.Number); ok && !idInteger.MatchString(number.String()) {
		return false
	}
	return len(evidenceJSON(value)) <= maxBindingBytes
}

func evidenceJSON(value any) json.RawMessage {
	data, _ := json.Marshal(value)
	return data
}
