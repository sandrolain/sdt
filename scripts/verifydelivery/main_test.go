package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChecksForFullCIGroups(t *testing.T) {
	cases := map[string][]string{
		"test":     {"format", "modules", "entry-metadata", "delivery-tool-test", "vet", "test", "coverage"},
		"build":    {"build"},
		"lint":     {"lint"},
		"web":      {"web"},
		"vuln":     {"govulncheck"},
		"security": {"govulncheck", "gosec", "trivy"},
	}
	for group, want := range cases {
		t.Run(group, func(t *testing.T) {
			checks := checksForGroup(group)
			got := make([]string, len(checks))
			for i, check := range checks {
				got[i] = check.Name
			}
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("checks = %v, want %v", got, want)
			}
		})
	}
	if checksForGroup("unknown") != nil {
		t.Fatal("unknown group was accepted")
	}
}

func TestCommandForEveryFullCICheck(t *testing.T) {
	for _, check := range fullChecks {
		if _, err := commandFor(Check{Name: check.name}); err != nil {
			t.Errorf("command for %s: %v", check.name, err)
		}
	}
	if _, err := commandFor(Check{Name: "unknown"}); err == nil {
		t.Fatal("unknown check was accepted")
	}

	args, err := commandFor(Check{Name: "trivy"})
	if err != nil {
		t.Fatal(err)
	}
	for i, arg := range args {
		if arg == "--skip-dirs" && i+1 < len(args) && args[i+1] == ".sdt" {
			return
		}
	}
	t.Fatalf("Trivy command does not exclude generated .sdt state: %v", args)
}

func TestRunAtRequiresAFullNamedCIGroup(t *testing.T) {
	for _, args := range [][]string{{}, {"--full"}, {"--group", "test"}} {
		if err := runAt(args, nil, nil, t.TempDir()); err == nil {
			t.Errorf("runAt(%v) unexpectedly succeeded", args)
		}
	}
}

func TestRunAtRejectsInvalidSelection(t *testing.T) {
	cases := [][]string{
		{"--full", "--group", "test", "extra"},
		{"--full", "--group", "test", "--format", "yaml"},
		{"--full", "--group", "unknown"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			before, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.Chdir(before) }()
			if err := runAt(args, io.Discard, io.Discard, t.TempDir()); err == nil {
				t.Fatalf("runAt(%v) unexpectedly succeeded", args)
			}
		})
	}
}

func TestFinishResult(t *testing.T) {
	started := time.Now().Add(-time.Millisecond)
	result := Result{Status: "passed"}
	finishResult(&result, started, nil)
	if result.Status != "passed" || result.ElapsedMS < 1 {
		t.Fatalf("successful result = %+v", result)
	}

	result = Result{}
	finishResult(&result, started, errors.New("failed to start"))
	if result.Status != "failed" || result.ExitCode != 1 || result.Error != "failed to start" {
		t.Fatalf("start failure result = %+v", result)
	}

	result = Result{}
	command := exec.Command(os.Args[0], "-test.run=^TestExitHelperProcess$")
	command.Env = append(os.Environ(), "SDT_VERIFY_EXIT_HELPER=1")
	processErr := command.Run()
	finishResult(&result, started, processErr)
	if result.Status != "failed" || result.ExitCode != 7 {
		t.Fatalf("process failure result = %+v", result)
	}
}

func TestExitHelperProcess(t *testing.T) {
	if os.Getenv("SDT_VERIFY_EXIT_HELPER") == "1" {
		os.Exit(7)
	}
}

func TestTailBufferKeepsOnlyItsLimit(t *testing.T) {
	buffer := &tailBuffer{limit: 4}
	n, err := buffer.Write([]byte("abcdef"))
	if err != nil || n != 6 || string(buffer.Bytes()) != "cdef" || buffer.Len() != 4 {
		t.Fatalf("buffer = %q, n = %d, err = %v", buffer.Bytes(), n, err)
	}
}

func TestPersistFailureOutput(t *testing.T) {
	root := t.TempDir()
	if got := persistFailureOutput(root, nil); got != "" {
		t.Fatalf("empty output path = %q", got)
	}
	path := persistFailureOutput(root, []byte("diagnostic"))
	if path == "" {
		t.Fatal("failure output path is empty")
	}
	fullPath := filepath.Join(root, filepath.FromSlash(path))
	content, err := os.ReadFile(fullPath)
	if err != nil || string(content) != "diagnostic" {
		t.Fatalf("persisted content = %q, err = %v", content, err)
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("persisted file mode = %v", info.Mode().Perm())
	}
}

func TestExecuteCheckCapturesSuccessAndFailure(t *testing.T) {
	root, err := filepath.Abs(filepath.Join(".", "../.."))
	if err != nil {
		t.Fatal(err)
	}
	passed := executeCheck(root, Check{Name: "entry-metadata", Reason: "test"})
	if passed.Status != "passed" || passed.ExitCode != 0 {
		t.Fatalf("passing check = %+v", passed)
	}
	failed := executeCheck(root, Check{Name: "unsupported", Reason: "test"})
	if failed.Status != "failed" || failed.ExitCode != 1 || failed.Error == "" {
		t.Fatalf("failing check = %+v", failed)
	}
}

func TestReportWriters(t *testing.T) {
	var jsonOutput bytes.Buffer
	if err := writeJSON(&jsonOutput, map[string]string{"outcome": "passed"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(jsonOutput.String(), `"outcome": "passed"`) {
		t.Fatalf("JSON output = %q", jsonOutput.String())
	}

	var textOutput bytes.Buffer
	writeResultText(&textOutput, ciReport{
		Plan:    Selection{Group: "test"},
		Results: []Result{{Name: "format", Status: "passed", ElapsedMS: 2}},
		Outcome: "passed",
	})
	if got := textOutput.String(); !strings.Contains(got, "format: passed") || !strings.Contains(got, "CI group: PASSED") {
		t.Fatalf("text output = %q", got)
	}

	textOutput.Reset()
	writeResultText(&textOutput, ciReport{
		Plan:    Selection{Group: "security"},
		Results: []Result{{Name: "gosec", Status: "failed", Error: "finding", FailureOutput: "context/.tmp/failure.log"}},
		Outcome: "failed",
	})
	if got := textOutput.String(); !strings.Contains(got, "finding") || !strings.Contains(got, "CI group: FAILED") {
		t.Fatalf("failure text output = %q", got)
	}
}
