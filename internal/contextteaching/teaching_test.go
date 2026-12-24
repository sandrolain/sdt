package contextteaching

import (
	"strings"
	"testing"
)

type fakeEnv struct {
	pages map[string]map[string]string
	cases map[string][]string
}

func (f fakeEnv) PageClaims(c string) (map[string]string, bool) {
	v, ok := f.pages[c]
	return v, ok
}

func (f fakeEnv) CaseDoc(c string) (string, bool) {
	ids, ok := f.cases[c]
	body := "---\nid: " + c + "\n---\n\n## Cases\n"
	for _, id := range ids {
		body += "\n### " + id + "\n"
	}
	return body, ok
}

const goodSpan = "refs/converted/book-aaaa1111.md@1a2b3c4d:100-140"

func env() fakeEnv {
	return fakeEnv{
		pages: map[string]map[string]string{"architecture/aggregate": {"c-aaaaaaaa": "d1", "c-bbbbbbbb": "d2"}},
		cases: map[string][]string{"cases/ddd-ch04": {"clinic-split"}},
	}
}

func pkg(front, matterRows, seedRows string) string {
	return "---\nkind: teaching\nid: architecture/aggregate\nconcept: architecture/aggregate\nstatus: active\nprivacy: none\nmatter: present\nclaims: {c-aaaaaaaa: d1, c-bbbbbbbb: d2}\n" + front + "---\n\n## Matter\n\n| id | kind | claim | span | datum |\n|---|---|---|---|---|\n" + matterRows + "\n## Item seeds\n\n| id | claim | type | prompt | expected | rubric | distractor | rooted_in |\n|---|---|---|---|---|---|---|---|\n" + seedRows
}

const goodMatter = "| m1 | pitfall | c-aaaaaaaa | " + goodSpan + " | widening the boundary to hide a conflict |\n" +
	"| m2 | case | c-bbbbbbbb | " + goodSpan + " | case: cases/ddd-ch04#clinic-split — shows: a split by language |\n"
const goodSeed = "| s1 | c-aaaaaaaa | recall | name the rule | one root | all of it | two roots | m1 |\n"

func messages(issues []Issue) string {
	var b strings.Builder
	for _, i := range issues {
		b.WriteString(string(i.Severity) + ": " + i.Message + "\n")
	}
	return b.String()
}

func check(t *testing.T, content string) []Issue {
	t.Helper()
	d, err := Parse(content)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return Check(d, env())
}

func TestValidPackageHasNoFindings(t *testing.T) {
	if got := warnings(check(t, pkg("", goodMatter, goodSeed))); len(got) != 0 {
		t.Fatalf("a valid package should pass:\n%s", messages(got))
	}
}

func TestPackageDefects(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"unknown matter kind", pkg("", strings.Replace(goodMatter, "pitfall", "story", 1), goodSeed), "outside the vocabulary"},
		{"span is a quotation", pkg("", strings.Replace(goodMatter, goodSpan, "the author says things", 1), goodSeed), "not a `refs/"},
		{"empty datum", pkg("", "| m1 | pitfall | c-aaaaaaaa | "+goodSpan+" |  |\n", ""), "no datum"},
		{"duplicate matter id", pkg("", goodMatter+goodMatter, ""), "appears twice"},
		{"bad claim id", pkg("", strings.Replace(goodMatter, "c-aaaaaaaa", "claim-1", 1), ""), "not a claim id"},
		{"case ref malformed", pkg("", "| m1 | case | c-aaaaaaaa | "+goodSpan+" | a case |\n", ""), "must read `case:"},
		{"case doc missing", pkg("", "| m1 | case | c-aaaaaaaa | "+goodSpan+" | case: cases/none#x — shows: y |\n", ""), "does not exist"},
		{"case id missing", pkg("", "| m1 | case | c-aaaaaaaa | "+goodSpan+" | case: cases/ddd-ch04#nope — shows: y |\n", ""), "does not hold"},
		{"seed on unknown claim", pkg("", goodMatter, strings.Replace(goodSeed, "c-aaaaaaaa", "c-cccccccc", 1)), "does not hold"},
		{"seed bad type", pkg("", goodMatter, strings.Replace(goodSeed, "recall", "guess", 1)), "not one of"},
		{"seed expected equals distractor", pkg("", goodMatter, "| s1 | c-aaaaaaaa | recall | q | same | r | Same | m1 |\n"), "as the distractor"},
		{"seed rooted nowhere", pkg("", goodMatter, strings.Replace(goodSeed, "| m1 |", "| m9 |", 1)), "neither a matter row"},
		{"seed without prompt", pkg("", goodMatter, "| s1 | c-aaaaaaaa | recall |  | x | r | y | m1 |\n"), "prompt and an expected"},
		{"stale digest", strings.Replace(pkg("", goodMatter, goodSeed), "c-aaaaaaaa: d1", "c-aaaaaaaa: old", 1), "stale"},
		{"claim gone from page", strings.Replace(pkg("", goodMatter, goodSeed), "c-bbbbbbbb: d2}", "c-bbbbbbbb: d2, c-dddddddd: x}", 1), "no longer holds"},
		{"claims key malformed", strings.Replace(pkg("", goodMatter, goodSeed), "claims: {", "claims: {oops: x, ", 1), "not a claim id"},
		{"concept differs from id", strings.Replace(pkg("", goodMatter, goodSeed), "concept: architecture/aggregate", "concept: architecture/other", 1), "must equal its `id`"},
		{"matter none with rows", strings.Replace(pkg("", goodMatter, ""), "matter: present", "matter: none", 1), "`matter: none`"},
		{"matter value unknown", strings.Replace(pkg("", goodMatter, ""), "matter: present", "matter: maybe", 1), "`matter` must be"},
		{"active without privacy", strings.Replace(pkg("", goodMatter, ""), "privacy: none\n", "", 1), "declares no `privacy`"},
		{"personal without clearance", strings.Replace(pkg("", goodMatter, ""), "privacy: none", "privacy: personal", 1), "privacy_clearance"},
		{"active empty matter", pkg("", "", ""), "has no matter row"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := messages(check(t, c.content))
			if !strings.Contains(got, c.want) {
				t.Errorf("want a finding containing %q, got:\n%s", c.want, got)
			}
		})
	}
}

func TestMatterNoneWithNoRowsIsValid(t *testing.T) {
	c := strings.Replace(pkg("", "", ""), "matter: present", "matter: none", 1)
	if got := warnings(check(t, c)); len(got) != 0 {
		t.Fatalf("matter none with an empty table is valid:\n%s", messages(got))
	}
}

func TestDraftPackageToleratesWhatActiveRefuses(t *testing.T) {
	c := strings.Replace(pkg("", "", ""), "status: active", "status: draft", 1)
	c = strings.Replace(c, "privacy: none\n", "", 1)
	if got := check(t, c); len(got) != 0 {
		t.Fatalf("a draft may be empty and undeclared:\n%s", messages(got))
	}
}

func TestMissingSectionsAndColumns(t *testing.T) {
	noMatter := "---\nkind: teaching\nid: architecture/aggregate\nconcept: architecture/aggregate\nstatus: draft\nmatter: present\n---\n\nbody\n"
	if got := messages(check(t, noMatter)); !strings.Contains(got, "no `## Matter` section") {
		t.Errorf("missing section not reported:\n%s", got)
	}
	noTable := strings.Replace(pkg("", "", ""), "| id | kind | claim | span | datum |\n|---|---|---|---|---|\n", "", 1)
	if got := messages(check(t, noTable)); !strings.Contains(got, "has no table") {
		t.Errorf("missing table not reported:\n%s", got)
	}
	badCols := strings.Replace(pkg("", goodMatter, ""), "| id | kind | claim | span | datum |", "| id | kind | span | datum |", 1)
	if got := messages(check(t, badCols)); !strings.Contains(got, "columns are") {
		t.Errorf("wrong columns not reported:\n%s", got)
	}
	short := pkg("", "| m1 | pitfall |\n", "")
	if got := messages(check(t, short)); !strings.Contains(got, "cell(s)") {
		t.Errorf("short row not reported:\n%s", got)
	}
	badSeedCols := strings.Replace(pkg("", goodMatter, goodSeed), "| rooted_in |", "| root |", 1)
	if got := messages(check(t, badSeedCols)); !strings.Contains(got, "Item seeds") {
		t.Errorf("wrong seed columns not reported:\n%s", got)
	}
}

func TestActivePackageNeedsItsPage(t *testing.T) {
	d, err := Parse(pkg("", goodMatter, goodSeed))
	if err != nil {
		t.Fatal(err)
	}
	got := messages(Check(d, fakeEnv{}))
	if !strings.Contains(got, "wiki page does not exist") {
		t.Errorf("missing page not reported:\n%s", got)
	}
}

func caseDoc(status, body string) string {
	return "---\nkind: teaching\nid: cases/ddd-ch04\nstatus: " + status + "\nprivacy: none\n---\n\n## Cases\n\n" + body
}

const goodCase = "### clinic-split\n\n- mechanism preserved: conflicting models cannot share one language\n- changed: names, numbers and setting\n- span: " + goodSpan + "\n- decision: split or keep one model\n- information: two teams, two rule sets\n- stop: one model, two teams\n"

func TestCaseDocument(t *testing.T) {
	if got := check(t, caseDoc("active", goodCase)); len(got) != 0 {
		t.Fatalf("a valid case document should pass:\n%s", messages(got))
	}
	ids := CaseIDs(caseDoc("active", goodCase))
	if !ids["clinic-split"] || len(ids) != 1 {
		t.Errorf("CaseIDs = %v", ids)
	}
	defects := []struct{ name, body, want string }{
		{"missing field", strings.Replace(goodCase, "- stop: one model, two teams\n", "", 1), "no `stop`"},
		{"span not a locator", strings.Replace(goodCase, goodSpan, "page 12", 1), "not a `refs/"},
		{"one axis changed", strings.Replace(goodCase, "names, numbers and setting", "names", 1), "at least two"},
		{"id not a slug", strings.Replace(goodCase, "clinic-split", "Clinic Split", 1), "not a slug"},
		{"data without expected", goodCase + "- data: 12 slots\n", "only one of"},
		{"duplicate case", goodCase + "\n" + goodCase, "appears twice"},
	}
	for _, c := range defects {
		t.Run(c.name, func(t *testing.T) {
			if got := messages(check(t, caseDoc("active", c.body))); !strings.Contains(got, c.want) {
				t.Errorf("want %q, got:\n%s", c.want, got)
			}
		})
	}
	if got := messages(check(t, caseDoc("active", ""))); !strings.Contains(got, "holds no case") {
		t.Errorf("empty active case document not reported:\n%s", got)
	}
	if got := check(t, caseDoc("draft", "")); len(got) != 0 {
		t.Errorf("an empty draft case document is fine:\n%s", messages(got))
	}
	exercise := goodCase + "- data: 12 slots, 3 rooms\n- expected: 4 slots per room\n"
	if got := check(t, caseDoc("active", exercise)); len(got) != 0 {
		t.Errorf("an exercise with data and expected passes:\n%s", messages(got))
	}
	noSection := "---\nkind: teaching\nid: cases/x\nstatus: draft\n---\n\ntext\n"
	if got := messages(check(t, noSection)); !strings.Contains(got, "no `## Cases`") {
		t.Errorf("missing Cases section not reported:\n%s", got)
	}
}

func TestParseErrors(t *testing.T) {
	for name, c := range map[string]string{
		"no frontmatter": "text",
		"unterminated":   "---\nkind: x\n",
		"bad yaml":       "---\nid: [unclosed\n---\n",
	} {
		if _, err := Parse(c); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if got := CaseIDs("nope"); len(got) != 0 {
		t.Errorf("CaseIDs of a bad document = %v", got)
	}
}

func TestClaimDigests(t *testing.T) {
	body := "## Claims\n\n1. {#claim-1} <!-- c-aaaaaaaa --> A claim. (refs/x.md@1a2b3c4d:1-2)\n2. {#claim-2} An unstamped claim.\n"
	got := ClaimDigests(body)
	if len(got) != 1 || got["c-aaaaaaaa"] == "" {
		t.Errorf("ClaimDigests = %v, want only the stamped claim", got)
	}
}

func TestMatterRows(t *testing.T) {
	doc := "---\nid: a\n---\n\n## Matter\n\n| id | kind | claim | span | datum |\n|---|---|---|---|---|\n| m1 | case |  | refs/x.md@abcdef:1-2 | d |\n| short |\n"
	rows := MatterRows(doc)
	if len(rows) != 1 || rows[0] != (MatterRow{Kind: "case", Span: "refs/x.md@abcdef:1-2"}) {
		t.Errorf("rows = %+v", rows)
	}
	for _, other := range []string{"no frontmatter", "---\nid: cases/u\n---\n", "---\nid: a\n---\n\n## Matter\n\n| x |\n"} {
		if got := MatterRows(other); got != nil {
			t.Errorf("MatterRows(%q) = %+v, want nil", other, got)
		}
	}
}

func TestSeedWithoutDistractorNeedsNoRoot(t *testing.T) {
	doc := func(distractor string) *Doc {
		d, err := Parse("---\nid: a\nconcept: a\nstatus: draft\nmatter: none\n---\n\n## Matter\n\n| id | kind | claim | span | datum |\n|---|---|---|---|---|\n\n## Item seeds\n\n| id | claim | type | prompt | expected | rubric | distractor | rooted_in |\n|---|---|---|---|---|---|---|---|\n| s1 | c-aaaaaaaa | recall | p | e | r | " + distractor + " |  |\n")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if issues := Check(doc(""), nil); len(issues) != 0 {
		t.Errorf("an empty distractor and root raised %v", issues)
	}
	if issues := Check(doc("wrong model"), nil); len(issues) != 1 {
		t.Errorf("a distractor with no root raised %v", issues)
	}
}

func TestActivePackageNamesUnseededClaims(t *testing.T) {
	c := pkg("", goodMatter, "")
	d, err := Parse(c)
	if err != nil {
		t.Fatal(err)
	}
	var got []Issue
	for _, i := range Check(d, env()) {
		if strings.Contains(i.Message, "no item seed for claim") {
			got = append(got, i)
		}
	}
	if len(got) != 1 || got[0].Severity != Suggestion {
		t.Fatalf("want one suggestion, got %v", got)
	}
	draft := strings.Replace(c, "status: active", "status: draft", 1)
	if m := messages(check(t, draft)); strings.Contains(m, "no item seed") {
		t.Errorf("a draft is not judged: %s", m)
	}
}

func warnings(all []Issue) []Issue {
	var out []Issue
	for _, i := range all {
		if i.Severity == Warning {
			out = append(out, i)
		}
	}
	return out
}

func TestActivePackageNamesUnrecordedClaims(t *testing.T) {
	// c-bbbbbbbb is on the page and used by a case row, but the map does not record it.
	c := strings.Replace(pkg("", goodMatter, goodSeed), "claims: {c-aaaaaaaa: d1, c-bbbbbbbb: d2}", "claims: {c-aaaaaaaa: d1}", 1)
	want := "c-bbbbbbbb used by the package are not recorded in `claims`: run `sdt context teaching claims architecture/aggregate --write`"
	if got := messages(check(t, c)); !strings.Contains(got, want) {
		t.Errorf("want %q, got:\n%s", want, got)
	}
	draft := strings.Replace(c, "status: active", "status: draft", 1)
	if got := messages(check(t, draft)); strings.Contains(got, "not recorded") {
		t.Errorf("a draft is not judged: %s", got)
	}
	// A claim the page does not hold is reported as missing, not as unrecorded.
	ghost := strings.Replace(c, "| m2 | case | c-bbbbbbbb", "| m2 | case | c-cccccccc", 1)
	if got := messages(check(t, ghost)); strings.Contains(got, "not recorded") {
		t.Errorf("a claim the page lacks is reported elsewhere: %s", got)
	}
}

func TestSeedKeyWithAlternativesIsNamedOnce(t *testing.T) {
	seeds := strings.Replace(goodSeed, "| one root |", "| one root; one lock |", 1) +
		"| s2 | c-bbbbbbbb | recall | name both | the root; the parts | both | neither | m1 |\n" +
		"| s3 | c-bbbbbbbb | recall | name it | the root; | it | the parts | m1 |\n"
	var got []Issue
	for _, i := range check(t, pkg("", goodMatter, seeds)) {
		if strings.Contains(i.Message, "separates alternatives") {
			got = append(got, i)
		}
	}
	if len(got) != 1 || got[0].Severity != Suggestion || !strings.Contains(got[0].Message, "seed(s) s1, s2 has") {
		t.Fatalf("want one suggestion naming s1 and s2, got %v", got)
	}
}
