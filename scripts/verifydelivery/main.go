package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type checkSpec struct {
	name  string
	group string
}

var fullChecks = []checkSpec{
	{name: "format", group: "test"},
	{name: "modules", group: "test"},
	{name: "entry-metadata", group: "test"},
	{name: "delivery-tool-test", group: "test"},
	{name: "build", group: "build"},
	{name: "vet", group: "test"},
	{name: "lint", group: "lint"},
	{name: "test", group: "test"},
	{name: "coverage", group: "test"},
	{name: "web", group: "web"},
	{name: "govulncheck", group: "security"},
	{name: "gosec", group: "security"},
	{name: "trivy", group: "security"},
}

type Selection struct {
	Mode           string  `json:"mode"`
	Group          string  `json:"group"`
	SelectedChecks []Check `json:"selected_checks"`
}

type ciReport struct {
	Schema  int       `json:"schema"`
	Plan    Selection `json:"selection"`
	Results []Result  `json:"results"`
	Passed  *bool     `json:"passed,omitempty"`
	Outcome string    `json:"outcome"`
}

type Result struct {
	Name          string `json:"name"`
	Status        string `json:"status"`
	Reason        string `json:"reason"`
	ElapsedMS     int64  `json:"elapsed_ms"`
	ExitCode      int    `json:"exit_code"`
	Error         string `json:"error,omitempty"`
	FailureOutput string `json:"failure_output,omitempty"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "verification:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	workingDir, err := os.Getwd()
	if err != nil {
		return err
	}
	return runAt(args, os.Stdout, os.Stderr, workingDir)
}

func runAt(args []string, stdout, stderr io.Writer, workingDir string) error {
	flags := flag.NewFlagSet("verify-ci", flag.ContinueOnError)
	flags.SetOutput(stderr)
	full := flags.Bool("full", false, "run the complete declared CI group")
	group := flags.String("group", "", "required CI group: test, build, lint, web, vuln, or security")
	format := flags.String("format", "json", "report format: json or text")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	if !*full || *group == "" {
		return errors.New("a full named CI group is required")
	}
	if *format != "json" && *format != "text" {
		return fmt.Errorf("unsupported format %q", *format)
	}
	root := workingDir
	if actualRoot, err := gitOutput(root, "rev-parse", "--show-toplevel"); err == nil {
		root = strings.TrimSpace(actualRoot)
	}
	if err := os.Chdir(root); err != nil {
		return err
	}
	selection := Selection{Mode: "full-group", Group: *group, SelectedChecks: checksForGroup(*group)}
	if selection.SelectedChecks == nil {
		return fmt.Errorf("unknown full CI group %q", *group)
	}
	report := ciReport{Schema: 1, Plan: selection, Outcome: "running"}
	passed := true
	for _, check := range selection.SelectedChecks {
		fmt.Fprintf(stderr, "running: %s — %s\n", check.Name, check.Reason)
		result := executeCheck(root, check)
		report.Results = append(report.Results, result)
		fmt.Fprintf(stderr, "%s: %s (%d ms)\n", result.Status, result.Name, result.ElapsedMS)
		if result.Status == "failed" {
			passed = false
		}
	}
	report.Passed = &passed
	report.Outcome = "passed"
	if !passed {
		report.Outcome = "failed"
	}
	if *format == "json" {
		_ = writeJSON(stdout, report)
	} else {
		writeResultText(stdout, report)
	}
	if !passed {
		return errors.New("one or more checks in the CI group failed")
	}
	return nil
}

func checksForGroup(group string) []Check {
	valid := false
	checks := []Check{}
	for _, spec := range fullChecks {
		if spec.group == group || (group == "vuln" && spec.name == "govulncheck") {
			valid = true
			checks = append(checks, Check{Name: spec.name, Status: "selected", Reason: "required by explicit full CI group " + group})
		}
	}
	if !valid {
		return nil
	}
	return checks
}

func executeCheck(root string, check Check) Result {
	result := Result{Name: check.Name, Status: "passed", Reason: check.Reason}
	started := time.Now()
	args, err := commandFor(check)
	if err == nil {
		cmd := exec.CommandContext(context.Background(), args[0], args[1:]...) // #nosec G204 -- commandFor returns a fixed allowlist; no shell parses its arguments.
		cmd.Dir = root
		capture := &tailBuffer{limit: 64 * 1024}
		tee := io.MultiWriter(os.Stderr, capture)
		cmd.Stdout = tee
		cmd.Stderr = tee
		err = cmd.Run()
		if err != nil && capture.Len() > 0 {
			result.FailureOutput = persistFailureOutput(root, capture.Bytes())
		}
	}
	finishResult(&result, started, err)
	return result
}

func finishResult(result *Result, started time.Time, err error) {
	result.ElapsedMS = time.Since(started).Milliseconds()
	if err == nil {
		return
	}
	result.Status = "failed"
	result.Error = err.Error()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode = exitErr.ExitCode()
	} else {
		result.ExitCode = 1
	}
}

type tailBuffer struct {
	data  []byte
	limit int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if len(b.data) > b.limit {
		b.data = append([]byte(nil), b.data[len(b.data)-b.limit:]...)
	}
	return len(p), nil
}
func (b *tailBuffer) Bytes() []byte { return b.data }
func (b *tailBuffer) Len() int      { return len(b.data) }

func persistFailureOutput(root string, output []byte) string {
	if len(output) == 0 {
		return ""
	}
	dir := filepath.Join(root, "context", ".tmp")
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	file, err := os.CreateTemp(dir, "verify-delivery-failure-*.log")
	if err != nil {
		return ""
	}
	defer file.Close()
	if file.Chmod(0o600) != nil {
		_ = os.Remove(file.Name())
		return ""
	}
	if _, err := file.Write(output); err != nil {
		_ = os.Remove(file.Name())
		return ""
	}
	relative, err := filepath.Rel(root, file.Name())
	if err != nil {
		return ""
	}
	return filepath.ToSlash(relative)
}

func commandFor(check Check) ([]string, error) {
	switch check.Name {
	case "format":
		return []string{"sh", "scripts/verify.sh", "fmt"}, nil
	case "modules":
		return []string{"sh", "scripts/verify.sh", "modules"}, nil
	case "entry-metadata":
		return []string{"sh", "scripts/verify.sh", "entry-metadata"}, nil
	case "delivery-tool-test":
		return []string{"sh", "scripts/verify.sh", "delivery-tool-test"}, nil
	case "build":
		return []string{"sh", "scripts/verify.sh", "build"}, nil
	case "vet":
		return []string{"sh", "scripts/verify.sh", "vet"}, nil
	case "lint":
		return []string{"sh", "scripts/verify.sh", "lint"}, nil
	case "test":
		return []string{"sh", "scripts/verify.sh", "test"}, nil
	case "coverage":
		return []string{"sh", "scripts/verify.sh", "coverage"}, nil
	case "web":
		return []string{"sh", "-c", "cd web && bun run lint && bun run fmt:check && bun run test && bun run build"}, nil
	case "govulncheck":
		return []string{"sh", "scripts/verify.sh", "vuln"}, nil
	case "gosec":
		return []string{"sh", "-c", "gosec -quiet -severity medium -exclude-dir=context ./cli/... ./internal/... ./viewer/... && (cd scripts/verifydelivery && gosec -quiet -severity medium .)"}, nil
	case "trivy":
		return []string{"trivy", "fs", "--scanners", "vuln,secret,misconfig", "--severity", "CRITICAL,HIGH", "--exit-code", "1", "--skip-version-check", "--no-progress", "--skip-dirs", "node_modules", "--skip-dirs", "context", "--skip-dirs", "bin", "--skip-dirs", ".sdt", "."}, nil
	default:
		return nil, fmt.Errorf("unknown full check %q", check.Name)
	}
}

func writeJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func writeResultText(out io.Writer, report ciReport) {
	fmt.Fprintf(out, "group: %s\n", report.Plan.Group)
	for _, result := range report.Results {
		fmt.Fprintf(out, "%s: %s (%d ms)", result.Name, result.Status, result.ElapsedMS)
		if result.Error != "" {
			fmt.Fprintf(out, " — %s", result.Error)
		}
		if result.FailureOutput != "" {
			fmt.Fprintf(out, " (output: %s)", result.FailureOutput)
		}
		fmt.Fprintln(out)
	}
	if report.Outcome == "failed" {
		fmt.Fprintln(out, "CI group: FAILED")
	} else {
		fmt.Fprintln(out, "CI group: PASSED")
	}
}

func gitOutput(root string, args ...string) (string, error) {
	output, err := gitBytes(root, args...)
	return string(output), err
}

func gitBytes(root string, args ...string) ([]byte, error) {
	return commandOutput(root, "git", args...)
}

func commandOutput(root, command string, args ...string) ([]byte, error) {
	cmd := exec.Command(command, args...) // #nosec G204 -- callers pass only the fixed git/go executables.
	cmd.Dir = root
	output, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("%s %s: %s", command, strings.Join(args, " "), strings.TrimSpace(string(exitErr.Stderr)))
		}
		return nil, err
	}
	return output, nil
}
