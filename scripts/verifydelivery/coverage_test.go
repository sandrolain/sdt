package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExecuteCheckReportsUnknownCheck(t *testing.T) {
	result := executeCheck(t.TempDir(), Check{Name: "unknown"})
	if result.Status != "failed" || result.ExitCode != 1 || !strings.Contains(result.Error, "unknown full check") {
		t.Fatalf("result = %+v", result)
	}
}

func TestFinishResultClassifiesExecutionErrors(t *testing.T) {
	started := time.Now()
	result := Result{Name: "test"}
	finishResult(&result, started, errors.New("missing command"))
	if result.Status != "failed" || result.ExitCode != 1 || result.FailureOutput != "" {
		t.Fatalf("result = %+v", result)
	}
}

func TestTailBufferKeepsOnlyItsTail(t *testing.T) {
	buffer := tailBuffer{limit: 5}
	_, _ = buffer.Write([]byte("123"))
	_, _ = buffer.Write([]byte("4567"))
	if string(buffer.Bytes()) != "34567" || buffer.Len() != 5 {
		t.Fatalf("tail = %q, len=%d", buffer.Bytes(), buffer.Len())
	}
}

func TestPersistFailureOutputWritesPrivateLog(t *testing.T) {
	root := t.TempDir()
	path := persistFailureOutput(root, []byte("failure output"))
	if path == "" {
		t.Fatal("failure output path is empty")
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil || string(data) != "failure output" {
		t.Fatalf("log=%q err=%v", data, err)
	}
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%v err=%v", info.Mode().Perm(), err)
	}
}

func TestWriteResultTextReportsCIGroup(t *testing.T) {
	var out bytes.Buffer
	writeResultText(&out, ciReport{Plan: Selection{Group: "test"}, Outcome: "passed"})
	if !strings.Contains(out.String(), "group: test") || !strings.Contains(out.String(), "CI group: PASSED") {
		t.Fatalf("result output = %q", out.String())
	}
}
