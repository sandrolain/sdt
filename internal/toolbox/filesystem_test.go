package toolbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestFilesystemCommandsOperateInsideProject(t *testing.T) {
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".sdt.yaml"), []byte("project: fs-test\ngroup: fs-test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })

	path := filepath.Join(root, "sample.txt")
	write, _, _ := rootCmd.Find([]string{"write"})
	if out := string(execute(t, write, []byte("first\nsecond\n"), "-p", path)); !strings.Contains(out, path) {
		t.Fatalf("write output = %q", out)
	}
	read, _, _ := rootCmd.Find([]string{"read"})
	if out := string(execute(t, read, nil, "-p", path, "--numbered")); out != "1: first\n2: second\n" {
		t.Fatalf("read output = %q", out)
	}
	edit, _, _ := rootCmd.Find([]string{"edit"})
	if err := executeErr(t, edit, nil, "-p", path, "--old", "first", "--new", "updated"); err != nil {
		t.Fatalf("edit: %v", err)
	}
	grep, _, _ := rootCmd.Find([]string{"grep"})
	if out := string(execute(t, grep, nil, "updated", "--path", path)); !strings.Contains(out, "updated") {
		t.Fatalf("grep output = %q", out)
	}
	find, _, _ := rootCmd.Find([]string{"find"})
	if out := string(execute(t, find, nil, "sample.txt", "--dir", root)); !strings.Contains(out, "sample.txt") {
		t.Fatalf("find output = %q", out)
	}
	ls, _, _ := rootCmd.Find([]string{"ls"})
	if out := string(execute(t, ls, nil, "--dir", root)); !strings.Contains(out, "sample.txt") {
		t.Fatalf("ls output = %q", out)
	}
}

func TestEditSupportsRegexAndChecksumGuardedRanges(t *testing.T) {
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".sdt.yaml"), []byte("project: edit-test\ngroup: edit-test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })
	path := filepath.Join(root, "guarded.txt")
	if err := os.WriteFile(path, []byte("id=42\nother\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	edit, _, _ := rootCmd.Find([]string{"edit"})
	if err := executeErr(t, edit, nil, "-p", path, "--regex", "--old", `([0-9]+)`, "--new", `n-$1`); err != nil {
		t.Fatal(err)
	}
	block := "id=n-42\n"
	hash := sha256.Sum256([]byte(block))
	if err := executeErr(t, edit, nil, "-p", path, "--lines", "1:1", "--new", "updated", "--expect", hex.EncodeToString(hash[:])[:12]); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "updated\nother\n" {
		t.Fatalf("edited content = %q, %v", got, err)
	}
}

func executeErr(t *testing.T, c *cobra.Command, in []byte, args ...string) error {
	t.Helper()
	ensureTestProject(t)
	root := c.Root()
	resetCmdFlags(root)
	root.SetIn(bytes.NewReader(in))
	root.SetOut(io.Discard)
	root.SetArgs(append(getUseArray(c), args...))
	t.Cleanup(func() { root.SetIn(nil); root.SetOut(nil) })
	return root.Execute()
}
