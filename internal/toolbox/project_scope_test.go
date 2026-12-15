package toolbox

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/usage"
)

func TestOperationalCommandsRequireNearestValidProject(t *testing.T) {
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })

	outside := t.TempDir()
	if err := os.Chdir(outside); err != nil {
		t.Fatal(err)
	}
	if err := runScopeCommand(t, "sha256", "--input", "x"); err == nil {
		t.Fatal("operational command succeeded without a project")
	}
	if err := runScopeCommand(t, "version"); err != nil {
		t.Fatalf("version should work without a project: %v", err)
	}

	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, ".sdt.yaml"), []byte("project: root\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(project, "nested")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(nested); err != nil {
		t.Fatal(err)
	}
	if err := runScopeCommand(t, "sha256", "--input", "x"); err != nil {
		t.Fatalf("nested project invocation failed: %v", err)
	}

	if err := os.WriteFile(filepath.Join(project, ".sdt.yaml"), []byte("project: [invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runScopeCommand(t, "sha256", "--input", "x"); err == nil {
		t.Fatal("operational command accepted malformed project configuration")
	}
}

func TestUtilityInvocationUsesSharedProjectUsageLog(t *testing.T) {
	t.Setenv(usage.EnvOff, "")
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	config := "project: utility-test\ngroup: utility-test\nusage:\n  enabled: true\n  arguments: true\n  memory: false\n"
	if err := os.WriteFile(filepath.Join(root, ".sdt.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })

	originalArgs := os.Args
	os.Args = []string{"sdtx", "sha256", "--input", "x", "--quiet"}
	t.Cleanup(func() { os.Args = originalArgs })
	if err := runScopeCommand(t, "sha256", "--input", "x", "--quiet"); err != nil {
		t.Fatal(err)
	}
	finish(true, 0, "done")
	entries, err := usage.Read(root, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Executable != "sdtx" || entries[0].Cmd != "sha256" || entries[0].Out == 0 || entries[0].RSSBytes != nil || len(entries[0].Argv) != 3 || entries[0].Argv[0] != "--input" {
		t.Fatalf("usage entries = %+v", entries)
	}
}

func runScopeCommand(t *testing.T, args ...string) error {
	t.Helper()
	resetCmdFlags(rootCmd)
	rootCmd.SetArgs(args)
	rootCmd.SetOut(new(bytes.Buffer))
	rootCmd.SetErr(new(bytes.Buffer))
	err := rootCmd.Execute()
	rootCmd.SetOut(nil)
	rootCmd.SetErr(nil)
	return err
}
