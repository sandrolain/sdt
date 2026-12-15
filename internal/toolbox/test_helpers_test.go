package toolbox

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

var expectedExit *int

func resetCmdFlags(cmd *cobra.Command) {
	reset := func(f *pflag.Flag) {
		if !f.Changed {
			return
		}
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
	root := c.Root()
	resetCmdFlags(root)
	progressReporter = nil
	root.SetIn(bytes.NewReader(in))
	out := new(bytes.Buffer)
	root.SetOut(out)
	root.SetArgs(append(getUseArray(c), args...))
	previousExit := exitProcess
	if expectedExit == nil {
		exitProcess = func(code int) { t.Fatalf("command exited with %d", code) }
	}
	t.Cleanup(func() {
		exitProcess = previousExit
		root.SetIn(nil)
		root.SetOut(nil)
	})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func ensureTestProject(t *testing.T) {
	t.Helper()
	if _, err := projectconfig.FindRoot(""); err == nil {
		return
	} else if err != projectconfig.ErrNotFound {
		t.Fatalf("find test project: %v", err)
	}
	path := filepath.Join(mustGetwd(t), projectconfig.Filename)
	if err := os.WriteFile(path, []byte("project: test\ngroup: test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Errorf("remove test project config: %v", err)
		}
	})
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func runInTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	return dir
}

func contextTempDir(t *testing.T) string {
	t.Helper()
	if err := os.MkdirAll("context/.tmp", 0o750); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("context/.tmp", "toolbox-test-")
	if err != nil {
		t.Fatal(err)
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove test directory: %v", err)
		}
	})
	return dir
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func shouldExitWithCode(t *testing.T, code int, fn func() string) {
	t.Helper()
	exited := -1
	previous := exitProcess
	expectedExit = &exited
	exitProcess = func(got int) { exited = got }
	defer func() {
		exitProcess = previous
		expectedExit = nil
	}()
	fn()
	if exited != code {
		t.Fatalf("expected exit code %d, got %d", code, exited)
	}
}

func captureCmdErr(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := new(bytes.Buffer)
	previous := rootCmd.ErrOrStderr()
	rootCmd.SetErr(buf)
	t.Cleanup(func() { rootCmd.SetErr(previous) })
	return buf
}

func captureCmdIn(t *testing.T, data []byte) {
	t.Helper()
	previous := rootCmd.InOrStdin()
	rootCmd.SetIn(bytes.NewReader(data))
	t.Cleanup(func() { rootCmd.SetIn(previous) })
}
