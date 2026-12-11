package delegation

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadArtifactConfinesPathsAndSymlinks(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.Create(Task{ID: "task-1"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(store.Root(), "tasks", "task-1", "artifacts")
	if err := os.WriteFile(filepath.Join(dir, "brief.md"), []byte("brief"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := store.ReadArtifact("task-1", "brief.md")
	if err != nil || string(got) != "brief" {
		t.Fatalf("%q, %v", got, err)
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape.md")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{{"task-1", "escape.md"}, {"../outside", "brief.md"}, {"task-1", "../brief.md"}, {"task-1", outside}, {"task-1", "."}} {
		if _, err := store.ReadArtifact(tc[0], tc[1]); err == nil {
			t.Fatalf("accepted %v", tc)
		}
	}
}

func TestReadArtifactResolvesRecordedNameToConfinedPath(t *testing.T) {
	store := NewStore(t.TempDir())
	artifactPath := filepath.Join(store.Root(), "tasks", "task-1", "artifacts", "brief.md")
	if err := store.Create(Task{ID: "task-1", Artifacts: []Artifact{{Name: "brief", Path: artifactPath}}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(artifactPath, []byte("retained brief"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := store.ReadArtifact("task-1", "brief")
	if err != nil || string(got) != "retained brief" {
		t.Fatalf("recorded artifact name = %q, %v", got, err)
	}

	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("task-1", "artifact_path_changed", "", func(task *Task) error {
		task.Artifacts = append(task.Artifacts, Artifact{Name: "outside", Path: outside})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadArtifact("task-1", "outside"); err == nil {
		t.Fatal("read artifact metadata that points outside the task artifact directory")
	}
}
