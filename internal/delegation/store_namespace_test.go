package delegation

import (
	"path/filepath"
	"testing"
)

func TestNewOrchestrationStoreKeepsFirstReleaseStateSeparate(t *testing.T) {
	root := t.TempDir()
	legacy := NewStore(root)
	current := NewOrchestrationStore(root)
	if legacy.Root() == current.Root() {
		t.Fatalf("new orchestration state reused legacy path %q", legacy.Root())
	}
	want := filepath.Join(root, ".sdt", "agent")
	if current.Root() != want {
		t.Fatalf("orchestration state root = %q, want %q", current.Root(), want)
	}
}
