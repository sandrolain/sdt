package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/contextteaching"
)

const promotePage = "---\nkind: wiki\nid: architecture/x\n---\n\n## Claims\n\n1. a {#claim-1} <!-- c-aaaaaaaa -->\n2. b {#claim-2} <!-- c-bbbbbbbb -->\n"

const promoteHeader = "| id | objective | type | prompt | expected | rubric | distractor | claim | grading | provenance | frozen | hash | key_hash |\n|---|---|---|---|---|---|---|---|---|---|---|---|---|\n"

// writePromoteProject writes a page, a package with one promotable seed and
// three that are not, and returns the bank path.
func writePromoteProject(t *testing.T, bankRows string) string {
	t.Helper()
	runInIsolatedTempDir(t)
	writeLearningDoc(t, "context/wiki/architecture/x.md", promotePage)
	digests := contextteaching.ClaimDigests(documentBody(promotePage))
	writeLearningDoc(t, "context/teaching/architecture/x.md",
		"---\nkind: teaching\nid: architecture/x\nconcept: architecture/x\nstatus: active\nprivacy: none\nmatter: present\nclaims: {c-aaaaaaaa: "+digests["c-aaaaaaaa"]+", c-bbbbbbbb: \"000000000000\"}\n---\n\n"+
			"## Item seeds\n\n| id | claim | type | prompt | expected | rubric | distractor | rooted_in |\n|---|---|---|---|---|---|---|---|\n"+
			"| s1 | c-aaaaaaaa | apply | What now? | Split. | says split | Merge. | counter_case |\n"+
			"| s2 | c-bbbbbbbb | recall | Name it. | It. | names it | Other. | counter_case |\n"+
			"| s3 | c-cccccccc | recall | Name it. | It. | names it | Other. | counter_case |\n"+
			"| s4 | c-aaaaaaaa | recall | Name it. | It. | names it | | |\n")
	return writeLearningDoc(t, learnAssessmentPath("architecture/x"), "---\nkind: assessment\nid: architecture/x.assessment\n---\n\n## Items\n\n"+promoteHeader+bankRows)
}

func promote(t *testing.T, write bool) teachingPromoteReport {
	t.Helper()
	r, err := teachingPromote("architecture/x", write)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTeachingPromotePreviewsByDefault(t *testing.T) {
	bank := writePromoteProject(t, "")
	before := mustReadFile(t, bank)
	r := promote(t, false)
	if strings.Join(r.Added, ",") != "s1" || r.Written || len(r.Skipped) != 3 {
		t.Fatalf("report = %+v", r)
	}
	text := r.text()
	for _, want := range []string{"s2: stale", "s3: the page holds no claim", "s4: no distractor"} {
		if !strings.Contains(text, want) {
			t.Errorf("text misses %q:\n%s", want, text)
		}
	}
	if mustReadFile(t, bank) != before {
		t.Error("preview changed the bank")
	}
}

func TestTeachingPromoteWritesOnceAndNeverRewrites(t *testing.T) {
	bank := writePromoteProject(t, "| old | 1 | recall | q | a | r | d | architecture/x#c-aaaaaaaa | auto | material | 2026-01-01 | h | k |\n")
	if r := promote(t, true); !r.Written {
		t.Fatalf("report = %+v", r)
	}
	items, ok := learnAssessmentItems("architecture/x")
	if !ok || len(items) != 2 || items[0].ID != "old" || items[0].KeyHash != "k" {
		t.Fatalf("items = %+v", items)
	}
	got := items[1]
	if got.ID != "s1" || got.Claim != "architecture/x#c-aaaaaaaa" || got.Hash == "" || got.KeyHash != learnItemKeyDigest(got) || got.Provenance != "ai_generated" {
		t.Errorf("item = %+v", got)
	}
	after := mustReadFile(t, bank)
	// Objective and frozen are the author's to set.
	if !strings.Contains(after, "| s1 |  | apply |") || !strings.Contains(after, "| auto | ai_generated |  |") {
		t.Errorf("row:\n%s", after)
	}
	if r := promote(t, true); r.Written || len(r.Added) != 0 || mustReadFile(t, bank) != after {
		t.Errorf("second run = %+v", r)
	}
}

func TestTeachingPromoteRefusals(t *testing.T) {
	bank := writePromoteProject(t, "")
	if _, err := teachingPromote("architecture/none", false); err == nil {
		t.Error("a concept with no page or package must be refused")
	}
	writeLearningDoc(t, bank, "## Items\n\n| id | prompt |\n|---|---|\n")
	if _, err := teachingPromote("architecture/x", true); err == nil {
		t.Error("a table without the digest columns must be refused")
	}
	if err := os.Remove(bank); err != nil {
		t.Fatal(err)
	}
	if r := promote(t, false); len(r.Added) != 1 {
		t.Errorf("preview needs no bank: %+v", r)
	}
	if _, err := teachingPromote("architecture/x", true); err == nil {
		t.Error("writing without a bank must be refused")
	}
}

func TestTeachingPromoteCommand(t *testing.T) {
	writePromoteProject(t, "")
	out := string(execute(t, contextTeachingPromoteCmd, nil, "architecture/x", "--format", "json"))
	if !strings.Contains(out, `"added": [`) {
		t.Errorf("json:\n%s", out)
	}
}

func TestTeachingPromoteRefusesDraftWrite(t *testing.T) {
	bank := writePromoteProject(t, "")
	pkg := "context/teaching/architecture/x.md"
	writeLearningDoc(t, pkg, strings.Replace(mustReadFile(t, pkg), "status: active", "status: draft", 1))
	before := mustReadFile(t, bank)
	_, err := teachingPromote("architecture/x", true)
	if err == nil || !strings.Contains(err.Error(), "architecture/x") || !strings.Contains(err.Error(), "draft") {
		t.Fatalf("err = %v", err)
	}
	if mustReadFile(t, bank) != before {
		t.Error("a draft package wrote the bank")
	}
}

func TestTeachingPromotePreviewsDraft(t *testing.T) {
	writePromoteProject(t, "")
	pkg := "context/teaching/architecture/x.md"
	writeLearningDoc(t, pkg, strings.Replace(mustReadFile(t, pkg), "status: active", "status: draft", 1))
	r := promote(t, false)
	if r.Status != "draft" || strings.Join(r.Added, ",") != "s1" {
		t.Fatalf("report = %+v", r)
	}
	if text := r.text(); !strings.Contains(text, "--write needs an active package") {
		t.Errorf("text misses the status line:\n%s", text)
	}
	out := string(execute(t, contextTeachingPromoteCmd, nil, "architecture/x", "--format", "json"))
	if !strings.Contains(out, `"status": "draft"`) {
		t.Errorf("json:\n%s", out)
	}
}

func TestTeachingPromoteSkipsUnrecordedClaim(t *testing.T) {
	writePromoteProject(t, "")
	pkg := "context/teaching/architecture/x.md"
	digest := contextteaching.ClaimDigests(documentBody(promotePage))["c-aaaaaaaa"]
	writeLearningDoc(t, pkg, strings.Replace(mustReadFile(t, pkg), "c-aaaaaaaa: "+digest+", ", "", 1))
	r := promote(t, false)
	if len(r.Added) != 0 {
		t.Fatalf("report = %+v", r)
	}
	want := "sdt context teaching claims architecture/x --write"
	for _, s := range r.Skipped {
		if s.ID == "s1" && !strings.Contains(s.Reason, want) {
			t.Errorf("s1 reason = %q, want it to name %q", s.Reason, want)
		}
	}
}
