package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContextMigrateDirsReportsAbsentRootsWithoutCreatingThem(t *testing.T) {
	runInTempDir(t)
	plan, err := planContextDirsMigration(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.entries) != 3 {
		t.Fatalf("entries = %d, want all three roots", len(plan.entries))
	}
	for _, entry := range plan.entries {
		if entry.State != contextDirsStateAbsent {
			t.Errorf("%s state = %q, want absent", entry.Legacy, entry.State)
		}
	}
	if err := applyContextDirsMigration(plan); err != nil {
		t.Fatal(err)
	}
	for _, entry := range plan.entries {
		for _, path := range []string{entry.Legacy, entry.Hidden} {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Errorf("absent migration state created %s: %v", path, err)
			}
		}
	}
}

func TestContextMigrateDirsPreviewAndApplyPreserveBytes(t *testing.T) {
	setupContextProject(t)
	for _, path := range []string{sdtTmpDir, sdtTrashDir, sdtRefsDir} {
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
	}
	fixtures := map[string]string{
		"context/tmp/research/run-1/manifest.yaml": "run_id: run-1\narchive_dir: refs/web/research/example\n",
		"context/trash/notes/old.md":               "discarded\n",
		"context/refs/converted/source.md":         "captured source\n",
	}
	for path, content := range fixtures {
		writeTestFile(t, path, content)
	}

	preview := string(execute(t, contextMigrateDirsCmd, nil))
	if !strings.Contains(preview, "would move: context/tmp → context/.tmp") ||
		!strings.Contains(preview, "dry-run") {
		t.Fatalf("preview output = %q", preview)
	}
	if _, err := os.Stat("context/.tmp"); !os.IsNotExist(err) {
		t.Fatalf("preview created the destination: %v", err)
	}
	for path := range fixtures {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("preview changed legacy path %s: %v", path, err)
		}
	}

	out := string(execute(t, contextMigrateDirsCmd, nil, "--apply"))
	if !strings.Contains(out, "migration applied") {
		t.Fatalf("apply output = %q", out)
	}
	for oldPath, content := range fixtures {
		rel := strings.TrimPrefix(oldPath, "context/")
		parts := strings.SplitN(rel, "/", 2)
		newPath := filepath.Join("context", "."+parts[0], filepath.FromSlash(parts[1]))
		if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
			t.Errorf("legacy path remains %s: %v", oldPath, err)
		}
		got, err := os.ReadFile(newPath)
		if err != nil {
			t.Fatalf("read migrated path %s: %v", newPath, err)
		}
		if string(got) != content {
			t.Errorf("bytes changed at %s: got %q, want %q", newPath, got, content)
		}
	}

	repeat := string(execute(t, contextMigrateDirsCmd, nil, "--apply"))
	if !strings.Contains(repeat, "already migrated") {
		t.Fatalf("repeat apply output = %q", repeat)
	}
}

func TestContextMigrateDirsConflictPreventsEveryMove(t *testing.T) {
	runInTempDir(t)
	writeTestFile(t, "context/tmp/scratch.md", "scratch\n")
	writeTestFile(t, "context/refs/old.md", "old\n")
	writeTestFile(t, "context/.refs/new.md", "new\n")

	plan, err := planContextDirsMigration(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.conflicts) != 1 || !strings.Contains(plan.conflicts[0], "context/refs and context/.refs") {
		t.Fatalf("conflicts = %v", plan.conflicts)
	}
	if err := applyContextDirsMigration(plan); err == nil {
		t.Fatal("apply with a conflict succeeded")
	}
	if _, err := os.Stat("context/tmp/scratch.md"); err != nil {
		t.Fatalf("unrelated root moved despite preflight conflict: %v", err)
	}
	if _, err := os.Stat("context/.tmp"); !os.IsNotExist(err) {
		t.Fatalf("preflight conflict created context/.tmp: %v", err)
	}
}

func TestContextMigrateDirsRejectsSymlinkRoot(t *testing.T) {
	runInTempDir(t)
	outside := t.TempDir()
	if err := os.MkdirAll("context", 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, "context/tmp"); err != nil {
		t.Fatal(err)
	}
	plan, err := planContextDirsMigration(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.conflicts) != 1 || !strings.Contains(plan.conflicts[0], "not a real directory") {
		t.Fatalf("conflicts = %v", plan.conflicts)
	}
}

func TestContextMigrateDirsRejectsSymlinkDestination(t *testing.T) {
	runInTempDir(t)
	outside := t.TempDir()
	writeTestFile(t, "context/tmp/scratch.md", "scratch\n")
	if err := os.MkdirAll("context", 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, "context/.tmp"); err != nil {
		t.Fatal(err)
	}

	plan, err := planContextDirsMigration(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.conflicts) != 1 || !strings.Contains(plan.conflicts[0], "both exist") {
		t.Fatalf("conflicts = %v", plan.conflicts)
	}
	if err := applyContextDirsMigration(plan); err == nil {
		t.Fatal("apply with a symlink destination succeeded")
	}
	if _, err := os.Stat("context/tmp/scratch.md"); err != nil {
		t.Fatalf("legacy root moved despite symlink destination: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "scratch.md")); !os.IsNotExist(err) {
		t.Fatalf("migration wrote through symlink destination: %v", err)
	}
}

func TestContextMigrateDirsRollsBackOnRenameFailure(t *testing.T) {
	runInTempDir(t)
	for _, path := range []string{"context/tmp/a", "context/trash/b"} {
		writeTestFile(t, path, path)
	}
	plan, err := planContextDirsMigration(".")
	if err != nil {
		t.Fatal(err)
	}
	originalRename := contextDirsRename
	t.Cleanup(func() { contextDirsRename = originalRename })
	failed := false
	contextDirsRename = func(oldPath, newPath string) error {
		if !failed && strings.HasSuffix(oldPath, filepath.Join("context", "trash")) {
			failed = true
			return errors.New("injected rename failure")
		}
		return os.Rename(oldPath, newPath)
	}
	err = applyContextDirsMigration(plan)
	if err == nil || !strings.Contains(err.Error(), "prior moves rolled back") {
		t.Fatalf("migration error = %v, want rollback report", err)
	}
	if _, err := os.Stat("context/tmp/a"); err != nil {
		t.Fatalf("first root was not restored: %v", err)
	}
	if _, err := os.Stat("context/.tmp"); !os.IsNotExist(err) {
		t.Fatalf("hidden root remains after rollback: %v", err)
	}
	if _, err := os.Stat("context/trash/b"); err != nil {
		t.Fatalf("failed root changed: %v", err)
	}
}
