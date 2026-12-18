package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/sandrolain/sdt/internal/contextwiki"
)

const matterCaseDoc = `---
kind: teaching
id: cases/ch01
---

## Cases

### clinic-booking

- mechanism preserved: two models of one word drift apart
- decision: merge the calendars or keep two
`

func matterPackage(digest string) string {
	return "---\nkind: teaching\nid: architecture/x\nconcept: architecture/x\nstatus: draft\nmatter: present\nclaims: {c-aaaaaaaa: " + digest + "}\n---\n\n" +
		"## Matter\n\n| id | kind | claim | span | datum |\n|---|---|---|---|---|\n" +
		"| k1 | case | c-aaaaaaaa | refs/book.md@abc123:10-20 | case: cases/ch01#clinic-booking — shows: the split |\n\n" +
		"## Item seeds\n\n| id | claim | type | prompt | expected | rubric | distractor | rooted_in |\n|---|---|---|---|---|---|---|---|\n" +
		"| s1 | c-aaaaaaaa | apply | What now? | Split. | says split | | |\n"
}

func matterBundle(t *testing.T) learnLessonBundle {
	t.Helper()
	page := bundlePage()
	bld := &contextwiki.Builder{Pages: []*contextwiki.Page{page}, ByID: map[string]*contextwiki.Page{page.ID: page}}
	b, err := learnBundleOf(bld, page)
	if err != nil {
		t.Fatalf("learnBundleOf: %v", err)
	}
	return b
}

func TestLearnBundleCarriesMatter(t *testing.T) {
	writeLesson(t, checkLessonBody)
	writeLearningDoc(t, "context/wiki/architecture/x.md", "## Claims\n\n1. a {#claim-1} <!-- c-aaaaaaaa --> (refs/spec.md@a:1)\n")
	writeLearningDoc(t, "context/teaching/architecture/x.md", matterPackage("000000000000"))
	writeLearningDoc(t, "context/teaching/cases/ch01.md", matterCaseDoc)

	b := matterBundle(t)
	if b.Matter == nil || len(b.Matter.Rows) != 1 || len(b.Matter.Seeds) != 1 || len(b.Matter.Cases) != 1 {
		t.Fatalf("matter = %+v", b.Matter)
	}
	if !b.Matter.Rows[0].Stale || b.Matter.Cases[0].Decision == "" {
		t.Errorf("want a stale row and the case fields: %+v", b.Matter)
	}
	out, err := json.Marshal(b)
	if err != nil || !strings.Contains(string(out), `"matter":{"concept":"architecture/x"`) {
		t.Errorf("json: %v %s", err, out)
	}
	y, err := yaml.Marshal(b)
	if err != nil || !strings.Contains(string(y), "matter:\n  concept: architecture/x") {
		t.Errorf("yaml: %v %s", err, y)
	}
	text := b.text()
	for _, want := range []string{"matter: present", "stale claims: c-aaaaaaaa", "[k1] case", "seed s1", "case cases/ch01#clinic-booking"} {
		if !strings.Contains(text, want) {
			t.Errorf("text misses %q:\n%s", want, text)
		}
	}
}

func TestLearnBundleMatterAbsentOrUnreadable(t *testing.T) {
	writeLesson(t, checkLessonBody)
	if b := matterBundle(t); b.Matter != nil {
		t.Errorf("no package, got %+v", b.Matter)
	}
	writeLearningDoc(t, "context/teaching/architecture/x.md", "no frontmatter\n")
	b := matterBundle(t)
	if b.Matter != nil || !strings.Contains(strings.Join(b.Missing, "\n"), "teaching package") {
		t.Errorf("want a missing entry, got %+v %v", b.Matter, b.Missing)
	}
}
