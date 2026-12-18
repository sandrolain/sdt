package frontmatter

import (
	"strings"
	"testing"
)

// A block value of one entry has no newline, and must still nest under its key.
func TestSetNestsASingleLineBlockValue(t *testing.T) {
	doc := "---\nclaims: {}\nstatus: draft\n---\nbody\n"
	b, err := Parse(doc)
	if err != nil {
		t.Fatal(err)
	}
	got, err := b.Set("claims", `  c-aaaaaaaa: "1"`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "claims:\n  c-aaaaaaaa: \"1\"\nstatus: draft") {
		t.Errorf("got:\n%s", got)
	}
}
