package cmd

import (
	"strings"
	"testing"
)

func TestHeadingOnlySpans(t *testing.T) {
	source := strings.Split("# Title\n\n## Section\n\nThe text that argues.\n\n### Next\n", "\n")
	read := func(ref string) ([]string, bool) { return source, ref == "refs/x.md" }
	cases := []struct {
		name, body string
		want       []string
	}{
		{"heading and blank", "claim (refs/x.md@abcdef12:3-4)", []string{"refs/x.md:3-4"}},
		{"single heading line", "claim (refs/x.md@abcdef12:1)", []string{"refs/x.md:1"}},
		{"reaches the text", "claim (refs/x.md@abcdef12:3-5)", nil},
		{"no range", "claim (refs/x.md@abcdef12)", nil},
		{"past the end", "claim (refs/x.md@abcdef12:90-91)", nil},
		{"unreadable", "claim (refs/y.md@abcdef12:3-4)", nil},
		{"inline code", "`(refs/x.md@abcdef12:3-4)`", nil},
		{"repeated once", "a (refs/x.md@abcdef12:3) b (refs/x.md@abcdef12:3)", []string{"refs/x.md:3"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := headingOnlySpans(tc.body, read)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
