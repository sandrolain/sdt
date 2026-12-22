package contextteaching

import (
	"strings"
	"testing"
)

type viewEnv struct {
	claims map[string]string
	docs   map[string]string
}

func (e viewEnv) PageClaims(string) (map[string]string, bool) { return e.claims, e.claims != nil }

func (e viewEnv) CaseDoc(doc string) (string, bool) {
	content, ok := e.docs[doc]
	return content, ok
}

const viewCaseDoc = `---
kind: teaching
id: cases/ch01
---

## Cases

### clinic-booking

- mechanism preserved: two models of one word drift apart
- changed: names, numbers and setting
- span: refs/book.md@abc123:10-20
- decision: merge the calendars or keep two
- information: 40 bookings a day
- stop: before the manager answers
- data: 40 bookings, 6 conflicts
- expected: keep two models
`

const viewPackage = `---
kind: teaching
id: design/context
concept: design/context
status: active
matter: present
claims: {c-aaaaaaaa: 111111111111, c-bbbbbbbb: 222222222222}
---

## Matter

| id | kind | claim | span | datum |
|---|---|---|---|---|
| p1 | pitfall | c-aaaaaaaa | refs/book.md@abc123:3-4 | one model for every team |
| k1 | case | c-bbbbbbbb | refs/book.md@abc123:10-20 | case: cases/ch01#clinic-booking — shows: the split |
| k2 | case | | refs/book.md@abc123:30-31 | case: cases/ch01#absent — shows: nothing |

## Item seeds

| id | claim | type | prompt | expected | rubric | distractor | rooted_in |
|---|---|---|---|---|---|---|---|
| s1 | c-aaaaaaaa | diagnose | Why? | Because. | names the drift | one model | p1 |
| s2 | c-bbbbbbbb | apply | What now? | Split. | says split | | |
`

func resolveView(t *testing.T, pkg string, claims map[string]string) *View {
	t.Helper()
	v, err := Resolve(pkg, viewEnv{claims: claims, docs: map[string]string{"cases/ch01": viewCaseDoc}})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestResolveReadsRowsSeedsAndCases(t *testing.T) {
	v := resolveView(t, viewPackage, map[string]string{"c-aaaaaaaa": "111111111111", "c-bbbbbbbb": "222222222222"})
	if v.Concept != "design/context" || v.Matter != MatterPresent || len(v.Rows) != 3 || len(v.Seeds) != 2 {
		t.Fatalf("view = %+v", v)
	}
	if len(v.StaleClaims) != 0 || v.Rows[0].Stale || v.Seeds[0].Stale {
		t.Errorf("fresh package reported stale: %+v", v)
	}
	if len(v.Cases) != 2 {
		t.Fatalf("cases = %+v", v.Cases)
	}
	c := v.Cases[0]
	if c.Ref != "cases/ch01#clinic-booking" || c.Shows != "the split" || c.Decision == "" || c.Expected != "keep two models" || len(c.Digest) != 12 || c.Missing {
		t.Errorf("case = %+v", c)
	}
	if !v.Cases[1].Missing || v.Cases[1].Digest != "" {
		t.Errorf("dangling case = %+v", v.Cases[1])
	}
}

func TestResolveMarksStaleClaims(t *testing.T) {
	// One digest moved and one claim is gone.
	v := resolveView(t, viewPackage, map[string]string{"c-aaaaaaaa": "999999999999"})
	if len(v.StaleClaims) != 2 || !v.Rows[0].Stale || !v.Seeds[1].Stale || v.Rows[2].Stale {
		t.Errorf("view = %+v", v)
	}
}

func TestResolveMatterNoneAndRefusals(t *testing.T) {
	none := "---\nid: a/b\nconcept: a/b\nstatus: draft\nmatter: none\n---\n\n## Matter\n\n| id | kind | claim | span | datum |\n|---|---|---|---|---|\n"
	v := resolveView(t, none, nil)
	if v.Matter != MatterNone || len(v.Rows)+len(v.Seeds)+len(v.Cases) != 0 {
		t.Errorf("view = %+v", v)
	}
	for name, content := range map[string]string{"no frontmatter": "## Matter\n", "case document": viewCaseDoc} {
		if _, err := Resolve(content, viewEnv{}); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestCaseDigestMovesWithTheDatum(t *testing.T) {
	a := Case{Mechanism: "m", Data: "40 bookings", Expected: "x"}
	b := a
	b.Data = "41 bookings"
	if a.digest() == b.digest() {
		t.Error("digest did not move")
	}
}

func TestResolveCarriesCaseStatusOutsideTheDigest(t *testing.T) {
	active := resolveView(t, viewPackage, map[string]string{"c-aaaaaaaa": "111111111111", "c-bbbbbbbb": "222222222222"})
	draftDoc := strings.Replace(viewCaseDoc, "id: cases/ch01\n", "id: cases/ch01\nstatus: draft\n", 1)
	v, err := Resolve(viewPackage, viewEnv{
		claims: map[string]string{"c-aaaaaaaa": "111111111111", "c-bbbbbbbb": "222222222222"},
		docs:   map[string]string{"cases/ch01": draftDoc},
	})
	if err != nil {
		t.Fatal(err)
	}
	if v.Cases[0].Status != "draft" || active.Cases[0].Status != "" {
		t.Errorf("case status = %q, want draft", v.Cases[0].Status)
	}
	if v.Cases[0].Digest != active.Cases[0].Digest {
		t.Errorf("status moved the digest: %s vs %s", v.Cases[0].Digest, active.Cases[0].Digest)
	}
}

func TestResolveFlagsUnrecordedSeeds(t *testing.T) {
	v := resolveView(t, strings.Replace(viewPackage, "c-bbbbbbbb: 222222222222}", "}", 1), map[string]string{"c-aaaaaaaa": "111111111111", "c-bbbbbbbb": "222222222222"})
	if v.Seeds[0].Unrecorded || !v.Seeds[1].Unrecorded {
		t.Errorf("seeds = %+v", v.Seeds)
	}
}
