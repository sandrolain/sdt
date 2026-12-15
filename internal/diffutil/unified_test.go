package diffutil

import "testing"

func TestUnifiedProducesChangedHunk(t *testing.T) {
	got := Unified("a", "b", []string{"one", "old", "three"}, []string{"one", "new", "three"}, 1)
	want := "--- a\n+++ b\n@@ -1,3 +1,3 @@\n one\n-old\n+new\n three\n"
	if got != want {
		t.Fatalf("Unified() = %q, want %q", got, want)
	}
}
