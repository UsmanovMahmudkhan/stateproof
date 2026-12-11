package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"stateproof/internal/replay"
	"stateproof/internal/snapshot"
	"stateproof/internal/storage"
	"stateproof/internal/verification"
	"stateproof/internal/viewer"
	"stateproof/internal/workflow"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	code, err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Fprintln(stdout, "Usage: stateproof <snapshot|record|verify|view> [flags]")
		if len(args) == 0 {
			return 2, nil
		}
		return 0, nil
	}
	if args[0] == "view" {
		return runViewer(ctx, args[1:], stdout, stderr)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if args[0] == "_runner" {
		return runWorker(ctx, os.Stdin, stdout)
	}

	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	options := commandOptions{output: flags.String("out", "", "output artifact path")}
	switch args[0] {
	case "snapshot":
		options.seed = flags.String("seed", "", "trusted synthetic PostgreSQL seed SQL")
	case "record", "verify":
		options.config = flags.String("config", "", "application configuration JSON")
		options.snapshot = flags.String("snapshot", "", "StateProof PostgreSQL archive")
		if args[0] == "record" {
			options.script = flags.String("script", "", "ordered request script JSON")
		} else {
			options.recording = flags.String("workflow", "", "recorded workflow JSON")
		}
	default:
		return 2, fmt.Errorf("unknown command %q", args[0])
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, nil
		}
		return 2, nil
	}
	if flags.NArg() != 0 || *options.output == "" {
		return 2, errors.New("provide --out and the required input flags")
	}
	switch args[0] {
	case "snapshot":
		if err := validatePaths(*options.output, *options.seed); err != nil {
			return 2, err
		}
		if err := snapshot.Create(ctx, *options.seed, *options.output); err != nil {
			return 2, err
		}
		fmt.Fprintf(stdout, "Created PostgreSQL snapshot %s\n", *options.output)
		return 0, nil
	case "record":
		return record(ctx, options, stdout)
	default:
		return verify(ctx, options, stdout)
	}
}

func runViewer(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	flags := flag.NewFlagSet("view", flag.ContinueOnError)
	flags.SetOutput(stderr)
	port := flags.Int("port", 0, "loopback port (0 chooses a free port)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, nil
		}
		return 2, nil
	}
	if flags.NArg() != 0 || *port < 0 || *port > 65535 {
		return 2, errors.New("view accepts only --port between 0 and 65535")
	}
	if err := viewer.Serve(ctx, *port, stdout); err != nil {
		return 2, fmt.Errorf("serve report viewer: %w", err)
	}
	return 0, nil
}

type commandOptions struct {
	output, seed, config, snapshot, script, recording *string
}

func readInputs(configPath, snapshotPath string) (workflow.Config, []byte, string, error) {
	var config workflow.Config
	if err := workflow.Load(configPath, &config); err != nil {
		return config, nil, "", fmt.Errorf("load configuration: %w", err)
	}
	if err := config.Validate(); err != nil {
		return config, nil, "", fmt.Errorf("validate configuration: %w", err)
	}
	data, sum, err := snapshot.Open(snapshotPath)
	if err != nil {
		return config, nil, "", fmt.Errorf("open snapshot: %w", err)
	}
	return config, data, sum, nil
}

func record(ctx context.Context, options commandOptions, stdout io.Writer) (int, error) {
	if err := validatePaths(*options.output, *options.config, *options.snapshot, *options.script); err != nil {
		return 2, err
	}
	config, archive, checksum, err := readInputs(*options.config, *options.snapshot)
	if err != nil {
		return 2, err
	}
	var script workflow.Script
	if err := workflow.Load(*options.script, &script); err != nil {
		return 2, fmt.Errorf("load script: %w", err)
	}
	if err := script.Validate(config.RedactFields); err != nil {
		return 2, err
	}
	for i := range script.Requests {
		script.Requests[i].Body, err = workflow.PrepareJSON(script.Requests[i].Body, config.RedactFields, false)
		if err != nil {
			return 2, err
		}
	}
	recording, err := verification.Record(ctx, config, script, archive, checksum)
	if err != nil {
		return 2, err
	}
	if err := writeJSON(*options.output, recording, workflow.MaxFileBytes); err != nil {
		return 2, err
	}
	fmt.Fprintf(stdout, "Recorded %d HTTP steps to %s\n", len(recording.Steps), *options.output)
	return 0, nil
}

func verify(ctx context.Context, options commandOptions, stdout io.Writer) (int, error) {
	if err := validatePaths(*options.output, *options.config, *options.snapshot, *options.recording); err != nil {
		return 2, err
	}
	report := buildReport(ctx, options)
	if err := writeJSON(*options.output, report, 0); err != nil {
		return 2, err
	}
	fmt.Fprintf(stdout, "StateProof %s | %d HTTP steps compared | HTTP differences %d | database differences %d\n",
		report.Outcome, report.ComparedSteps, len(report.HTTPDifferences), len(report.RowDifferences))
	if report.Failure != "" {
		fmt.Fprintln(stdout, report.Failure)
	}
	fmt.Fprintf(stdout, "Report %s\n", *options.output)
	return report.ExitCode(), nil
}

func buildReport(ctx context.Context, options commandOptions) verification.Report {
	config, archive, checksum, err := readInputs(*options.config, *options.snapshot)
	report := verification.NewReport()
	if err != nil {
		report.Failure = err.Error()
		return report
	}
	report.SnapshotSHA256 = checksum
	var recording workflow.Recording
	if err := workflow.Load(*options.recording, &recording); err != nil {
		report.Failure = fmt.Sprintf("load recording: %v", err)
		return report
	}
	if err := recording.Validate(); err != nil {
		report.Failure = fmt.Sprintf("validate recording: %v", err)
		return report
	}
	return verification.Verify(ctx, config, recording, archive, checksum)
}

func writeJSON(path string, value any, limit int) error {
	return storage.WriteFile(path, func(file *os.File) error {
		if limit == 0 {
			return json.NewEncoder(file).Encode(value)
		}
		var buffer bytes.Buffer
		if err := json.NewEncoder(&buffer).Encode(value); err != nil {
			return err
		}
		if buffer.Len() > limit {
			return errors.New("artifact exceeds the supported size")
		}
		_, err := buffer.WriteTo(file)
		return err
	})
}

func validatePaths(output string, inputs ...string) error {
	outPath, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	outInfo, _ := os.Stat(outPath)
	for _, input := range inputs {
		if input == "" {
			return errors.New("provide all required input flags (see --help)")
		}
		inPath, err := filepath.Abs(input)
		if err != nil {
			return err
		}
		inInfo, _ := os.Stat(inPath)
		if outPath == inPath || (outInfo != nil && inInfo != nil && os.SameFile(outInfo, inInfo)) {
			return errors.New("output path must be distinct from every input")
		}
	}
	return nil
}

func runWorker(ctx context.Context, input io.Reader, output io.Writer) (int, error) {
	data, err := io.ReadAll(io.LimitReader(input, workflow.MaxFileBytes+1))
	if err != nil {
		return 2, errors.New("could not read runner job")
	}
	var job replay.Job
	if err := workflow.Decode(data, &job); err != nil {
		return 2, errors.New("invalid runner job")
	}
	if err := json.NewEncoder(output).Encode(replay.Run(ctx, job)); err != nil {
		return 2, err
	}
	return 0, nil
}
