package cmd

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/logging"
	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// captureLogs redirects the shared logger to a buffer for the duration of the
// test and returns it, so assertions can read what the commands logged. The
// previous default logger is restored on cleanup.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	previous := slog.Default()
	buf := new(bytes.Buffer)
	logging.Setup(logging.Options{Writer: buf, NoColor: true})
	t.Cleanup(func() { slog.SetDefault(previous) })
	return buf
}

func TestProjectScopeRequiresValidNearestProject(t *testing.T) {
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })

	outside := t.TempDir()
	if err := os.Chdir(outside); err != nil {
		t.Fatal(err)
	}
	if err := executeRootForScopeTest("config", "show"); err == nil || !strings.Contains(err.Error(), "no SDT project found") {
		t.Fatalf("config show outside a project error = %v", err)
	}
	if err := executeRootForScopeTest("version"); err != nil {
		t.Fatalf("version outside a project: %v", err)
	}
	if err := executeRootForScopeTest("--help"); err != nil {
		t.Fatalf("help outside a project: %v", err)
	}

	project := t.TempDir()
	configPath := filepath.Join(project, sdtConfigFile)
	if err := os.WriteFile(configPath, []byte("project: sample\ngroup: sample\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(project, "nested")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{project, nested} {
		if err := os.Chdir(dir); err != nil {
			t.Fatal(err)
		}
		if err := executeRootForScopeTest("config", "show"); err != nil {
			t.Fatalf("config show at %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(configPath, []byte("project: [invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := executeRootForScopeTest("config", "show"); err == nil || !strings.Contains(err.Error(), "invalid SDT project configuration") {
		t.Fatalf("config show with malformed project configuration error = %v", err)
	}
}

func executeRootForScopeTest(args ...string) error {
	resetCmdFlags(rootCmd)
	rootCmd.SetArgs(args)
	rootCmd.SetOut(new(bytes.Buffer))
	rootCmd.SetErr(new(bytes.Buffer))
	err := rootCmd.Execute()
	rootCmd.SetOut(nil)
	rootCmd.SetErr(nil)
	return err
}

func TestProjectWorkingDirectoryRestoredPerInvocation(t *testing.T) {
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, sdtConfigFile), []byte("project: test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(project, "nested")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	assertDirectory := func(want string) {
		t.Helper()
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		if cwd != want {
			t.Fatalf("working directory = %q, want %q", cwd, want)
		}
	}
	root := &cobra.Command{
		Use:                "sdt",
		PersistentPreRunE:  rootCmd.PersistentPreRunE,
		PersistentPostRunE: rootCmd.PersistentPostRunE,
	}
	root.AddCommand(&cobra.Command{Use: "research", Run: func(_ *cobra.Command, _ []string) {
		assertDirectory(project)
	}})
	root.SetArgs([]string{"research"})
	for _, dir := range []string{nested, project} {
		t.Chdir(dir)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		assertDirectory(dir)
	}
}

// resetCmdFlags recursively resets all flag values to their defaults so that
// shared cobra.Command instances don't accumulate state between Execute() calls.
func resetCmdFlags(cmd *cobra.Command) {
	reset := func(f *pflag.Flag) {
		if !f.Changed {
			return
		}
		// StringArray/StringSlice values append on Set, so restoring the
		// "[]" DefValue would inject a literal entry; replace them instead.
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			_ = sv.Replace(nil)
		} else {
			_ = f.Value.Set(f.DefValue)
		}
		f.Changed = false
	}
	cmd.Flags().VisitAll(reset)
	cmd.PersistentFlags().VisitAll(reset)
	for _, sub := range cmd.Commands() {
		resetCmdFlags(sub)
	}
}

func execute(t *testing.T, c *cobra.Command, in []byte, args ...string) []byte {
	t.Helper()
	ensureTestProject(t)
	return executeRaw(t, c, in, args...)
}

func executeWithoutProject(t *testing.T, c *cobra.Command, in []byte, args ...string) []byte {
	t.Helper()
	return executeRaw(t, c, in, args...)
}

func executeRaw(t *testing.T, c *cobra.Command, in []byte, args ...string) []byte {
	t.Helper()

	uses := getUseArray(c)
	args = append(uses, args...)

	rc := c.Root()

	// Reset all flag state to avoid accumulation between Execute() calls.
	resetCmdFlags(rc)

	inr := bytes.NewReader(in)
	rc.SetIn(inr)

	origOut := rootCmd.OutOrStdout()

	buf := new(bytes.Buffer)
	rc.SetOut(buf)
	rc.SetArgs(args)

	err := rc.Execute()
	rc.SetIn(nil)
	rootCmd.SetOut(origOut)

	if err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func executeStandalone(t *testing.T, root *cobra.Command, in []byte, args ...string) ([]byte, error) {
	t.Helper()
	ensureTestProject(t)
	resetCmdFlags(root)
	root.SetIn(bytes.NewReader(in))
	buf := new(bytes.Buffer)
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs(args)
	err := root.Execute()
	return buf.Bytes(), err
}

func ensureTestProject(t *testing.T) {
	t.Helper()
	if _, err := projectconfig.FindRoot(""); err == nil {
		return
	} else if err != projectconfig.ErrNotFound {
		t.Fatalf("find test project: %v", err)
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, projectconfig.Filename)
	if err := os.WriteFile(path, []byte("project: test\ngroup: test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Errorf("remove test project config: %v", err)
		}
	})
}

func shouldExitWithCode(t *testing.T, code int, fn func() string) {
	exited := -1
	origExit := exit
	exit = func(exitCode int) {
		exited = exitCode
	}
	fn()
	exit = origExit
	if code != exited {
		t.Fatalf("expected exit code %v, got %v", code, exited)
	}
}
