package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoRecursivePatternsSkipHiddenContextRoots(t *testing.T) {
	tmpRoot, err := filepath.Abs(filepath.Join("..", "..", sdtTmpDir))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tmpRoot, 0o750); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(tmpRoot, "go-discovery-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove Go discovery fixture: %v", err)
		}
	})
	writeFixture := func(path, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture("go.mod", "module example.test/hidden-context\n\ngo 1.27\n")
	writeFixture("main.go", "package main\nfunc main() {}\n")
	for _, dir := range []string{".tmp", ".trash", ".refs"} {
		writeFixture("context/"+dir+"/probe/probe.go", "package probe\nfunc Value() int { return 1 }\n")
	}

	runGo := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}

	if got := runGo("list", "./..."); got != "example.test/hidden-context" {
		t.Fatalf("go list ./... = %q, want only the module root", got)
	}
	for _, command := range [][]string{{"build", "./..."}, {"test", "./..."}, {"vet", "./..."}} {
		runGo(command...)
	}
	for _, dir := range []string{".tmp", ".trash", ".refs"} {
		got := runGo("list", "./context/"+dir+"/probe")
		want := "example.test/hidden-context/context/" + dir + "/probe"
		if got != want {
			t.Errorf("explicit go list for context/%s = %q, want %q", dir, got, want)
		}
	}
}
