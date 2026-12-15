package agentcli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/usage"
)

func TestOperationalCommandsRequireProjectButVersionDoesNot(t *testing.T) {
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })
	outside := t.TempDir()
	if err := os.Chdir(outside); err != nil {
		t.Fatal(err)
	}

	root := NewRootCmd()
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	root.SetArgs([]string{"task", "list"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "no SDT project found") {
		t.Fatalf("task list outside a project error = %v", err)
	}

	root = NewRootCmd()
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	root.SetArgs([]string{"version"})
	if err := root.Execute(); err != nil {
		t.Fatalf("version outside a project: %v", err)
	}

	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, ".sdt.yaml"), []byte("project: sample\ngroup: sample\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(project, "nested")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(nested); err != nil {
		t.Fatal(err)
	}
	root = NewRootCmd()
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	root.SetArgs([]string{"task", "list"})
	if err := root.Execute(); err != nil && strings.Contains(err.Error(), "no SDT project found") {
		t.Fatalf("nested project invocation failed scope resolution: %v", err)
	}
}

func TestAgentInvocationUsesSharedProjectUsageLog(t *testing.T) {
	t.Setenv(usage.EnvOff, "")
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rootDir := t.TempDir()
	config := "project: agent-test\ngroup: agent-test\nusage:\n  enabled: true\n  memory: false\n"
	if err := os.WriteFile(filepath.Join(rootDir, ".sdt.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(rootDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })

	root := NewRootCmd()
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	root.SetArgs([]string{"version"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	finish(true, 0, "done")
	entries, err := usage.Read(rootDir, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Executable != "sdtagent" || entries[0].Cmd != "version" || entries[0].RSSBytes != nil {
		t.Fatalf("usage entries = %+v", entries)
	}
}
