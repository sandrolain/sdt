package contextpaths

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"
)

func TestCanonicalPathsMatchWebMirror(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "lib", "contextPaths.ts"))
	if err != nil {
		t.Fatal(err)
	}
	matches := regexp.MustCompile(`"(context(?:/[A-Za-z0-9._-]+)+|context)"`).FindAllSubmatch(data, -1)
	got := make([]string, 0, len(matches))
	for _, match := range matches {
		got = append(got, string(match[1]))
	}
	want := All()
	sort.Strings(got)
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("web context path count = %d, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("web context paths = %v, want %v", got, want)
		}
	}
}
