package cmd

import (
	"strings"
	"testing"
)

const casesDoc = `---
kind: teaching
id: cases/ch01
---

## Cases

### first

- mechanism preserved: m
- span: refs/book.md@abcdef01:1-2

### second

- mechanism preserved: m
- span: refs/book.md@abcdef01:3-4
`

// writeCasesPackage writes a package of architecture/x whose case rows point at
// the given case ids of cases/ch01.
func writeCasesPackage(t *testing.T, ids ...string) {
	t.Helper()
	rows := ""
	for _, id := range ids {
		rows += "| " + id + " | case | | refs/book.md@abcdef01:1-2 | case: cases/ch01#" + id + " — shows: it |\n"
	}
	writeLearningDoc(t, "context/teaching/architecture/x.md", "---\nkind: teaching\nid: architecture/x\nconcept: architecture/x\nmatter: present\n---\n\n## Matter\n\n| id | kind | claim | span | datum |\n|---|---|---|---|---|\n"+rows)
	writeLearningDoc(t, "context/teaching/cases/ch01.md", casesDoc)
}

func caseLintMessages(t *testing.T, worked, transfer string) string {
	t.Helper()
	body := "---\nkind: lesson\nid: architecture/x\n---\n\n## Prerequisites\n\n## Worked example\n\n" + worked + "\n\n## Transfer\n\n" + transfer + "\n"
	var out []string
	for _, i := range lintLessonCases(learnLessonPath("architecture/x"), body, ctxTypeLesson) {
		out = append(out, i.Message)
	}
	return strings.Join(out, "\n")
}

func TestLintLessonCases(t *testing.T) {
	const first, second = "case: cases/ch01#first", "- case: `cases/ch01#second`"
	const invented = "invented: the mechanism it keeps"
	cases := []struct {
		name             string
		ids              []string
		worked, transfer string
		want             string
	}{
		{"two cases", []string{"first", "second"}, first, second, ""},
		{"same case twice", []string{"first", "second"}, first, first, "same case"},
		{"not a case of the package", []string{"first"}, second, invented, "not a case of"},
		{"dangling", []string{"gone"}, "case: cases/ch01#gone", invented, "does not resolve"},
		{"nothing said", []string{"first"}, "Some prose.", invented, "cites no case"},
		{"invented beside an unused case", []string{"first", "second"}, first, invented, "unused case"},
		{"one case, transfer invented", []string{"first"}, first, invented, ""},
		{"no case, both invented", nil, invented, invented, ""},
		{"two citations", []string{"first", "second"}, first + "\n" + second, invented, "more than one"},
		{"scaffold", []string{"first"}, "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runInIsolatedTempDir(t)
			writeCasesPackage(t, tc.ids...)
			got := caseLintMessages(t, tc.worked, tc.transfer)
			if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLintLessonCasesWithoutPackage(t *testing.T) {
	runInIsolatedTempDir(t)
	if got := caseLintMessages(t, "`source_span`: refs/x.md@5772ca09:1-2", "A case."); got != "" {
		t.Errorf("a concept with no package is not judged: %q", got)
	}
}

func TestLearnBundleTakesTheSpanFromTheCase(t *testing.T) {
	writeLesson(t, "## Worked example\n\ncase: cases/ch01#second\n")
	writeCasesPackage(t, "second")
	if got := matterBundle(t).Example.SourceSpan; got != "refs/book.md@abcdef01:3-4" {
		t.Errorf("source span = %q", got)
	}
}

// The package informs the lesson; it never changes whether a concept is teachable.
func TestReadinessIgnoresThePackage(t *testing.T) {
	page := lessonFixture(t, checkPageFM, checkLessonBody, true)
	before := learnReadinessOf(page)
	writeCasesPackage(t, "first", "second")
	after := learnReadinessOf(page)
	if before.Verdict != after.Verdict || strings.Join(before.Reasons, "|") != strings.Join(after.Reasons, "|") {
		t.Errorf("before %+v after %+v", before, after)
	}
}
