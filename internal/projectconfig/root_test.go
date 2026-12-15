package projectconfig

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFindRootNearestAndCanonical(t *testing.T) {
	parent := t.TempDir()
	writeConfig(t, parent, "project: parent\n")
	child := filepath.Join(parent, "nested")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := FindRoot(child)
	if err != nil {
		t.Fatal(err)
	}
	want, err := CanonicalRoot(parent)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("FindRoot() = %q, want %q", got, want)
	}
	writeConfig(t, child, "project: child\n")
	childRoot, err := CanonicalRoot(child)
	if err != nil {
		t.Fatal(err)
	}
	got, err = FindRoot(child)
	if err != nil {
		t.Fatal(err)
	}
	if got != childRoot {
		t.Fatalf("FindRoot() = %q, want nearest root %q", got, childRoot)
	}

	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(child, alias); err != nil {
		t.Fatal(err)
	}
	got, err = FindRoot(alias)
	if err != nil {
		t.Fatal(err)
	}
	if got != childRoot {
		t.Fatalf("FindRoot(alias) = %q, want canonical root %q", got, childRoot)
	}
}

func TestFindRootHonorsGitBoundaryAndMissingConfig(t *testing.T) {
	parent := t.TempDir()
	writeConfig(t, parent, "project: parent\n")
	nested := filepath.Join(parent, "nested")
	if err := os.MkdirAll(filepath.Join(nested, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := FindRoot(nested); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindRoot() error = %v, want ErrNotFound", err)
	}
	if _, err := FindRoot(t.TempDir()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindRoot() without config error = %v, want ErrNotFound", err)
	}
}

func TestFindRootKeepsSiblingProjectsDistinctWithSameID(t *testing.T) {
	parent := t.TempDir()
	left := filepath.Join(parent, "left")
	right := filepath.Join(parent, "right")
	for _, root := range []string{left, right} {
		if err := os.Mkdir(root, 0o700); err != nil {
			t.Fatal(err)
		}
		writeConfig(t, root, "project: shared-id\n")
	}
	leftRoot, err := FindRoot(left)
	if err != nil {
		t.Fatal(err)
	}
	rightRoot, err := FindRoot(right)
	if err != nil {
		t.Fatal(err)
	}
	if leftRoot == rightRoot {
		t.Fatalf("sibling roots collapsed to %q", leftRoot)
	}
}

func TestLoadRejectsMalformedConfiguration(t *testing.T) {
	root := t.TempDir()
	writeConfig(t, root, "project: [unterminated\n")
	var config struct {
		Project string `yaml:"project"`
	}
	if err := Load(root, &config); err == nil {
		t.Fatal("Load() accepted malformed project configuration")
	}
}

func TestLoadAndExemptPaths(t *testing.T) {
	root := t.TempDir()
	writeConfig(t, root, "project: sample\ngroup: sample\n")
	var config map[string]any
	if err := Load(root, &config); err != nil {
		t.Fatal(err)
	}
	if config["project"] != "sample" {
		t.Fatalf("Load config = %#v", config)
	}
	if err := Load(filepath.Join(root, "missing"), &config); err == nil {
		t.Fatal("Load accepted a missing root")
	}
	if !IsExempt("schema", "init", "schema") || IsExempt("context", "init", "schema") {
		t.Fatal("IsExempt returned an incorrect result")
	}
}

func TestResolveRootRequiresReadableProjectConfig(t *testing.T) {
	valid := t.TempDir()
	writeConfig(t, valid, "project: sample\ngroup: sample\n")
	got, err := ResolveRoot(valid)
	if err != nil {
		t.Fatal(err)
	}
	if got == "" {
		t.Fatal("ResolveRoot() returned an empty root")
	}

	invalid := t.TempDir()
	writeConfig(t, invalid, "project: [unterminated\n")
	if _, err := ResolveRoot(invalid); err == nil {
		t.Fatal("ResolveRoot() accepted malformed project configuration")
	}
	if _, err := ResolveRoot(t.TempDir()); err == nil {
		t.Fatal("ResolveRoot() accepted a missing project")
	}
}

func writeConfig(t *testing.T, root, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, Filename), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
