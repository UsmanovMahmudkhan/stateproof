package verification

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"stateproof/internal/database"
	"stateproof/internal/diff"
	"stateproof/internal/replay"
	"stateproof/internal/sandbox"
	"stateproof/internal/snapshot"
	"stateproof/internal/workflow"
)

type Outcome string

const (
	Equivalent Outcome = "equivalent"
	Regression Outcome = "regression"
	Incomplete Outcome = "incomplete"
)

type ComparisonEvidence struct {
	SHA256              string                         `json:"sha256"`
	GeneratedIDMatches  []workflow.GeneratedIDMatch    `json:"generatedIDMatches,omitempty"`
	ReferenceMismatches []workflow.IDReferenceMismatch `json:"referenceMismatches,omitempty"`
}

type Report struct {
	Version          int                 `json:"version"`
	Outcome          Outcome             `json:"outcome"`
	SnapshotSHA256   string              `json:"snapshotSha256,omitempty"`
	BaselineImageID  string              `json:"baselineImageId,omitempty"`
	CandidateImageID string              `json:"candidateImageId,omitempty"`
	EquivalentStart  bool                `json:"equivalentInitialState"`
	ComparedSteps    int                 `json:"comparedSteps"`
	HTTPDifferences  []diff.HTTPChange   `json:"httpDifferences"`
	RowDifferences   []diff.RowChange    `json:"databaseDifferences"`
	Comparison       *ComparisonEvidence `json:"comparison,omitempty"`
	Failure          string              `json:"failure,omitempty"`
}

func NewReport() Report {
	return Report{
		Version: workflow.Version, Outcome: Incomplete,
		HTTPDifferences: []diff.HTTPChange{}, RowDifferences: []diff.RowChange{},
	}
}

func (report Report) ExitCode() int {
	switch report.Outcome {
	case Equivalent:
		return 0
	case Regression:
		return 1
	default:
		return 2
	}
}

func Record(ctx context.Context, cfg workflow.Config, script workflow.Script, archive []byte, snapshotSHA string) (workflow.Recording, error) {
	id, err := sandbox.ImageID(ctx, cfg.BaselineImage)
	if err != nil {
		return workflow.Recording{}, err
	}
	if err := checkRunner(ctx); err != nil {
		return workflow.Recording{}, err
	}
	result, err := runLane(ctx, cfg, id, "record", archive, script.Version, script.Requests, nil)
	if err != nil {
		return workflow.Recording{}, err
	}
	recording := workflow.Recording{
		Version: script.Version, BaselineImageID: id, SnapshotSHA256: snapshotSHA,
		RedactFields: cfg.RedactFields, Steps: make([]workflow.Step, len(script.Requests)),
	}
	for i, request := range script.Requests {
		recording.Steps[i] = workflow.Step{Request: request, Response: result.observations[i]}
	}
	return recording, nil
}

func Verify(ctx context.Context, cfg workflow.Config, recording workflow.Recording, archive []byte, snapshotSHA string) (report Report) {
	report = NewReport()
	report.SnapshotSHA256 = snapshotSHA
	if err := verify(ctx, cfg, recording, archive, &report); err != nil {
		report.Failure = singleLine(err.Error())
		report.Outcome = Incomplete
	}
	return report
}

func verify(ctx context.Context, cfg workflow.Config, recording workflow.Recording, archive []byte, report *Report) error {
	if recording.SnapshotSHA256 != report.SnapshotSHA256 {
		return errors.New("snapshot checksum differs from the recording")
	}
	if !slices.Equal(cfg.RedactFields, recording.RedactFields) {
		return errors.New("redactFields differ from the recording")
	}
	comparison, err := cfg.Comparison.Compile(recording, cfg.Tables)
	if err != nil {
		return fmt.Errorf("invalid comparison policy: %w", err)
	}
	if comparison != nil {
		report.Comparison = &ComparisonEvidence{SHA256: comparison.SHA256}
	}
	baselineID, err := sandbox.ImageID(ctx, cfg.BaselineImage)
	if err != nil {
		return err
	}
	report.BaselineImageID = baselineID
	if baselineID != recording.BaselineImageID {
		return errors.New("baseline image ID differs from the recording")
	}
	candidateID, err := sandbox.ImageID(ctx, cfg.CandidateImage)
	if err != nil {
		return err
	}
	report.CandidateImageID = candidateID
	if err := checkRunner(ctx); err != nil {
		return err
	}
	requests := recording.Requests()
	baseline, err := runLane(ctx, cfg, baselineID, "verify", archive, recording.Version, requests, nil)
	if err != nil {
		return fmt.Errorf("baseline: %w", err)
	}
	expected := make([]workflow.Observation, len(recording.Steps))
	for i, step := range recording.Steps {
		expected[i] = step.Response
		expected[i].Body, err = workflow.PrepareJSON(expected[i].Body, cfg.RedactFields, true)
		if err != nil {
			return fmt.Errorf("invalid recorded HTTP response for step %s", requests[i].ID)
		}
	}
	reproduction, err := comparison.Compare(expected, baseline.observations)
	if err != nil {
		return fmt.Errorf("baseline reproduction: %w", err)
	}
	if changes := diff.HTTP(requests, expected, baseline.observations, reproduction.Equivalent); len(changes) != 0 {
		return fmt.Errorf("baseline did not reproduce recorded HTTP response for step %s", changes[0].StepID)
	}
	candidate, err := runLane(ctx, cfg, candidateID, "verify", archive, recording.Version, requests, baseline.initial)
	report.EquivalentStart = candidate.checkedInitial
	if err != nil {
		return fmt.Errorf("candidate: %w", err)
	}
	httpComparison, err := comparison.Compare(baseline.observations, candidate.observations)
	if err != nil {
		return fmt.Errorf("HTTP comparison: %w", err)
	}
	if report.Comparison != nil {
		report.Comparison.GeneratedIDMatches = httpComparison.GeneratedIDMatches
		report.Comparison.ReferenceMismatches = httpComparison.ReferenceMismatches
	}
	report.ComparedSteps = len(requests)
	report.HTTPDifferences = diff.HTTP(requests, baseline.observations, candidate.observations, httpComparison.Equivalent)
	report.RowDifferences, err = diff.Rows(baseline.initial, baseline.final, candidate.final, httpComparison.PostgreSQLIDs)
	if err != nil {
		report.RowDifferences = []diff.RowChange{}
		return err
	}
	report.Outcome = Equivalent
	if len(report.HTTPDifferences)+len(report.RowDifferences) > 0 {
		report.Outcome = Regression
	}
	return nil
}

func checkRunner(ctx context.Context) error {
	if _, err := sandbox.ImageID(ctx, sandbox.RunnerImage); err != nil {
		return fmt.Errorf("%w (build the StateProof runner first)", err)
	}
	return nil
}

type laneResult struct {
	initial        database.State
	final          database.State
	observations   []workflow.Observation
	checkedInitial bool
}

func runLane(ctx context.Context, cfg workflow.Config, image, mode string, archive []byte, version int, requests []workflow.Request, expected database.State) (result laneResult, err error) {
	ctx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	lane, err := sandbox.New(image, cfg.Port)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, lane.Close()) }()
	if err := lane.PrepareDatabase(ctx); err != nil {
		return result, err
	}
	if err := snapshot.Restore(ctx, lane, bytes.NewReader(archive)); err != nil {
		return result, err
	}
	result.initial, err = database.Read(ctx, lane, cfg.Tables, cfg.RedactFields)
	if err != nil {
		return result, err
	}
	if expected != nil {
		if !diff.SameState(expected, result.initial) {
			return result, errors.New("restored databases have different initial state")
		}
		result.checkedInitial = true
	}
	if err := lane.StartApp(ctx); err != nil {
		return result, err
	}
	job := replay.Job{Mode: mode, Port: cfg.Port, ReadyPath: cfg.ReadyPath, Requests: requests, RedactFields: cfg.RedactFields}
	if version != workflow.Version {
		job.Version = version
	}
	result.observations, err = runHTTP(ctx, lane, job)
	if err != nil || mode == "record" {
		return result, err
	}
	result.final, err = database.Read(ctx, lane, cfg.Tables, cfg.RedactFields)
	return result, err
}

func runHTTP(ctx context.Context, lane *sandbox.Lane, job replay.Job) ([]workflow.Observation, error) {
	data, err := json.Marshal(job)
	if err != nil {
		return nil, err
	}
	if len(data) > workflow.MaxFileBytes {
		return nil, errors.New("runner job exceeds 16 MiB")
	}
	output, err := lane.Run(ctx, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var result replay.Result
	if err := workflow.Decode(output, &result); err != nil {
		return nil, errors.New("runner returned invalid output")
	}
	if result.Failure != "" {
		return nil, errors.New(result.Failure)
	}
	if len(result.Observations) != len(job.Requests) {
		return nil, errors.New("runner returned an incomplete workflow")
	}
	return result.Observations, nil
}

func singleLine(message string) string {
	return strings.ReplaceAll(message, "\n", " | ")
}
