package diffutil

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestUnifiedProducesChangedHunk(t *testing.T) {
	got := Unified("a", "b", []string{"one", "old", "three"}, []string{"one", "new", "three"}, 1)
	want := "--- a\n+++ b\n@@ -1,3 +1,3 @@\n one\n-old\n+new\n three\n"
	if got != want {
		t.Fatalf("Unified() = %q, want %q", got, want)
	}
}

// numbered returns count distinct lines, "<prefix>1" to "<prefix><count>".
func numbered(prefix string, count int) []string {
	lines := make([]string, count)
	for i := range lines {
		lines[i] = fmt.Sprintf("%s%d", prefix, i+1)
	}
	return lines
}

// applyUnified applies diff to oldLines as a strict patch tool would: hunks must
// be ordered and disjoint, and headers must match both the bodies and the files.
// It returns the patched lines and the hunk headers.
func applyUnified(t *testing.T, diff string, oldLines []string) ([]string, []string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(diff, "\n"), "\n")[2:]
	var patched, headers []string
	oldPos := 0
	for i := 0; i < len(lines); {
		header := lines[i]
		i++
		var oldStart, oldCount, newStart, newCount int
		if _, err := fmt.Sscanf(header, "@@ -%d,%d +%d,%d @@", &oldStart, &oldCount, &newStart, &newCount); err != nil {
			t.Fatalf("invalid hunk header %q: %v", header, err)
		}
		headers = append(headers, header)
		// An empty side names the line before the hunk, any other its first line.
		oldBefore, newBefore := oldStart, newStart
		if oldCount > 0 {
			oldBefore--
		}
		if newCount > 0 {
			newBefore--
		}
		if oldBefore < oldPos || oldBefore > len(oldLines) {
			t.Fatalf("hunk %q overlaps the previous one or is out of range\n%s", header, diff)
		}
		patched = append(patched, oldLines[oldPos:oldBefore]...)
		oldPos = oldBefore
		if len(patched) != newBefore {
			t.Fatalf("hunk %q starts at new line %d, want %d", header, newBefore+1, len(patched)+1)
		}
		for ; i < len(lines) && !strings.HasPrefix(lines[i], "@@ "); i++ {
			kind, text := lines[i][0], lines[i][1:]
			if kind != '+' {
				if oldPos >= len(oldLines) || oldLines[oldPos] != text {
					t.Fatalf("hunk %q does not match the old file at line %d: %q", header, oldPos+1, text)
				}
				oldPos++
			}
			if kind != '-' {
				patched = append(patched, text)
			}
		}
		if oldPos-oldBefore != oldCount || len(patched)-newBefore != newCount {
			t.Fatalf("hunk %q has %d old and %d new lines", header, oldPos-oldBefore, len(patched)-newBefore)
		}
	}
	return append(patched, oldLines[oldPos:]...), headers
}

func TestUnifiedGroupsHunks(t *testing.T) {
	base := numbered("line", 40)
	// replace returns base with the lines after `from`, up to `to`, replaced.
	replace := func(from, to int, lines ...string) []string {
		return slices.Concat(base[:from], lines, base[to:])
	}
	// twoEdits changes line 10 and the line after `gap` unchanged ones.
	twoEdits := func(gap int) []string {
		lines := slices.Clone(base)
		lines[9] = "first"
		lines[10+gap] = "second"
		return lines
	}

	tests := []struct {
		name     string
		oldLines []string
		newLines []string
		context  int
		headers  []string
		changes  int
	}{
		{"long insertion", base, replace(20, 20, numbered("new", 30)...), 3, []string{"@@ -18,6 +18,36 @@"}, 30},
		{"long deletion", base, replace(5, 35), 3, []string{"@@ -3,36 +3,6 @@"}, 30},
		{"long replacement", base, replace(10, 30, numbered("new", 25)...), 3, []string{"@@ -8,26 +8,31 @@"}, 45},
		{"near changes", base, twoEdits(6), 3, []string{"@@ -7,14 +7,14 @@"}, 4},
		{"distant changes", base, twoEdits(7), 3, []string{"@@ -7,7 +7,7 @@", "@@ -15,7 +15,7 @@"}, 4},
		{"distant changes after a long run", base, slices.Concat(base[:10], numbered("new", 12), base[10:17], []string{"second"}, base[18:]), 3, []string{"@@ -8,6 +8,18 @@", "@@ -15,7 +27,7 @@"}, 14},
		{"insertion at the start", base, replace(0, 0, numbered("new", 12)...), 3, []string{"@@ -1,3 +1,15 @@"}, 12},
		{"insertion at the end", base, replace(40, 40, numbered("new", 12)...), 3, []string{"@@ -38,3 +38,15 @@"}, 12},
		{"insertion without context", base, replace(20, 20, numbered("new", 12)...), 0, []string{"@@ -20,0 +21,12 @@"}, 12},
		{"deletion without context", base, replace(20, 32), 0, []string{"@@ -21,12 +20,0 @@"}, 12},
		{"insertion into an empty file", nil, numbered("new", 12), 3, []string{"@@ -0,0 +1,12 @@"}, 12},
		{"no change", base, base, 3, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diff := Unified("a", "b", tt.oldLines, tt.newLines, tt.context)
			changes := 0
			for _, line := range strings.Split(diff, "\n")[2:] {
				if strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") {
					changes++
				}
			}
			if changes != tt.changes {
				t.Errorf("diff has %d changed lines, want %d\n%s", changes, tt.changes, diff)
			}
			patched, headers := applyUnified(t, diff, tt.oldLines)
			if !reflect.DeepEqual(headers, tt.headers) {
				t.Errorf("headers = %q, want %q", headers, tt.headers)
			}
			if !slices.Equal(patched, tt.newLines) {
				t.Errorf("applying the diff gives %q, want %q", patched, tt.newLines)
			}
		})
	}
}
