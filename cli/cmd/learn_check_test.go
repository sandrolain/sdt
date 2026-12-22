package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/contextwiki"
)

// lessonFixture writes a concept page and (optionally) its lesson into a temp
// context/ tree and returns the page as the builder would hand it over.
func lessonFixture(t *testing.T, pageFM, lessonBody string, withLesson bool) *contextwiki.Page {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	if err := os.MkdirAll(filepath.Join(sdtLearningDir, "architecture"), 0o750); err != nil {
		t.Fatal(err)
	}
	noObjectives := strings.Contains(pageFM, "test_no_objectives: true")
	pageFM = strings.Replace(pageFM, "test_no_objectives: true\n", "", 1)
	fm := "---\n" + pageFM + "---\n\n## Summary\n\nx\n"
	if withLesson {
		lessonBody, items := splitAssessSection(lessonBody)
		metadata := "objectives:\n  - \"name the parts\"\n  - \"apply the rule\"\ndifficulty: intermediate\nminutes: 10\n"
		if noObjectives {
			metadata = ""
		}
		lesson := "---\nkind: lesson\nid: architecture/x\n" + metadata + "---\n\n" + lessonBody
		writeLearningDoc(t, learnLessonPath("architecture/x"), lesson)
		if items != "" {
			writeAssessmentFor(t, "architecture/x", items)
		}
	}
	return &contextwiki.Page{
		ID:          "architecture/x",
		Title:       "X",
		Status:      ctxWikiStatusActive,
		ClaimCount:  ctxLessonMinClaims,
		Frontmatter: fm,
		Body:        "## Claims\n\n1. {#claim-1} <!-- c-aaaaaaaa --> a\n2. {#claim-2} <!-- c-bbbbbbbb --> b\n",
	}
}

const checkPageFM = "kind: wiki\nid: architecture/x\n"

const checkLessonBody = `## Prerequisites

## Worked example

` + "`source_span`" + `: refs/x.md@5772ca09:1-2

## Assess

| id | objective | type | prompt | expected | rubric | distractor | claim | hash |
|---|---|---|---|---|---|---|---|---|
| a-1 | 1 | recall | name the parts | the parts | all parts | one part | architecture/x#c-aaaaaaaa | ca978112ca1b |
| a-2 | 2 | transfer | apply the answer here | the answer | matches | the wrong rule | architecture/x#c-bbbbbbbb | 3e23e8160039 |

## Transfer

A case the page did not cover: apply the rule to a queue nobody described.
`

// TestReadinessTeachesAShapedConcept is the green case: an active page, four
// claims, a learning block and a lesson whose objectives are covered.
func TestReadinessTeachesAShapedConcept(t *testing.T) {
	p := lessonFixture(t, checkPageFM, checkLessonBody, true)
	e := learnReadinessOf(p)
	if e.Verdict != learnVerdictTeachable {
		t.Fatalf("verdict = %q (%v), want teachable", e.Verdict, e.Reasons)
	}
	if e.Items != 2 || e.Objectives != 2 {
		t.Errorf("items=%d objectives=%d, want 2 and 2", e.Items, e.Objectives)
	}
}

// TestReadinessRulesEachRefuse covers the six rules one at a time, so a refusal
// always names what the content is missing.
func TestReadinessRulesEachRefuse(t *testing.T) {
	cases := []struct {
		name    string
		fm      string
		claims  int
		status  string
		lesson  bool
		body    string
		wantSub string
	}{
		{"not active", checkPageFM, 4, ctxWikiStatusDraft, true, checkLessonBody, "page status"},
		{"too few claims", checkPageFM, 3, ctxWikiStatusActive, true, checkLessonBody, "fewer than the 4"},
		{"maturity wip", checkPageFM + "maturity: wip\n", 4, ctxWikiStatusActive, true, checkLessonBody, "maturity is `wip`"},
		{"no objectives", checkPageFM + "test_no_objectives: true\n", 4, ctxWikiStatusActive, true, checkLessonBody, "lesson carries no objectives"},
		{"no lesson", checkPageFM, 4, ctxWikiStatusActive, false, "", "no lesson for this concept"},
		{"objective without item", checkPageFM, 4, ctxWikiStatusActive, true,
			strings.Replace(checkLessonBody, "| a-2 | 2 |", "| a-2 | 1 |", 1), "have no item"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := lessonFixture(t, tc.fm, tc.body, tc.lesson)
			p.ClaimCount = tc.claims
			p.Status = tc.status
			e := learnReadinessOf(p)
			if e.Verdict != learnVerdictRefused {
				t.Fatalf("verdict = %q, want refused", e.Verdict)
			}
			joined := strings.Join(e.Reasons, "\n")
			if !strings.Contains(joined, tc.wantSub) {
				t.Errorf("reasons do not mention %q:\n%s", tc.wantSub, joined)
			}
		})
	}
}

// TestStampNeverGates proves the rule the plan carries: a missing verified_at
// changes nothing about teachability, it only changes the note.
func TestStampNeverGates(t *testing.T) {
	p := lessonFixture(t, checkPageFM, checkLessonBody, true)
	e := learnReadinessOf(p)
	if e.Verdict != learnVerdictTeachable {
		t.Fatalf("an unstamped page was refused: %v", e.Reasons)
	}
	if e.Stamp != learnStampUnverified {
		t.Errorf("stamp = %q, want %q", e.Stamp, learnStampUnverified)
	}
	if got := stampedOnly([]learnCheckEntry{e}); len(got) != 0 {
		t.Errorf("--verified-only kept an unstamped concept: %+v", got)
	}

	p.Frontmatter = strings.Replace(p.Frontmatter, "kind: wiki\n", "kind: wiki\nverified_at: 2026-10-28T00:00:00Z\n", 1)
	e = learnReadinessOf(p)
	if e.Stamp != learnStampVerified {
		t.Fatalf("stamp = %q, want %q", e.Stamp, learnStampVerified)
	}
	if got := stampedOnly([]learnCheckEntry{e}); len(got) != 1 {
		t.Errorf("--verified-only dropped a stamped concept")
	}
}

// TestStampedOnlyKeepsTheVerdict proves the filter never launders a refusal.
func TestStampedOnlyKeepsTheVerdict(t *testing.T) {
	in := []learnCheckEntry{
		{Concept: "a/b", Verdict: learnVerdictRefused, Stamp: learnStampVerified},
		{Concept: "c/d", Verdict: learnVerdictTeachable, Stamp: learnStampUnverified},
	}
	got := stampedOnly(in)
	if len(got) != 1 || got[0].Concept != "a/b" || got[0].Verdict != learnVerdictRefused {
		t.Errorf("filter changed a verdict: %+v", got)
	}
}

// TestUncoveredObjectives reads the objective index out of the item rows.
func TestUncoveredObjectives(t *testing.T) {
	if got := learnUncoveredObjectives(3, []string{"1", "3"}); len(got) != 1 || got[0] != 2 {
		t.Errorf("uncovered = %v, want [2]", got)
	}
	if got := learnUncoveredObjectives(0, nil); len(got) != 0 {
		t.Errorf("a page with no objectives reported %v", got)
	}
}

func TestLearnCheckLexicalNotes(t *testing.T) {
	for _, tc := range []struct {
		name, expected string
		wantNote       bool
	}{
		{"unshared", "zebras", true},
		{"shared", "answer", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupContextProject(t)
			writeCtxDoc(t, "context/wiki/architecture/x.md", "---\n"+checkPageFM+"title: X\nstatus: active\n---\n\n## Claims\n\n1. {#claim-1} <!-- c-aaaaaaaa --> a\n2. {#claim-2} <!-- c-bbbbbbbb --> b\n3. {#claim-3} <!-- c-cccccccc --> c\n4. {#claim-4} <!-- c-dddddddd --> d\n")
			body := strings.Replace(checkLessonBody, "| the answer | matches", "| "+tc.expected+" | matches", 1)
			lesson, items := splitAssessSection(body)
			writeLearningDoc(t, learnLessonPath("architecture/x"), "---\nkind: lesson\nid: architecture/x\nobjectives:\n  - name the parts\n  - apply the rule\n---\n\n"+lesson)
			writeAssessmentFor(t, "architecture/x", items)
			out := string(execute(t, learnCheckCmd, nil, "architecture/x"))
			if !strings.Contains(out, "teachable") || strings.Contains(out, "note: ") != tc.wantNote {
				t.Fatalf("text = %s", out)
			}
			out = string(execute(t, learnCheckCmd, nil, "architecture/x", "--format", "json"))
			var entries []map[string]any
			if err := json.Unmarshal([]byte(out), &entries); err != nil || len(entries) != 1 {
				t.Fatalf("json = %s: %v", out, err)
			}
			entry := entries[0]
			if entry["verdict"] != "teachable" || entry["reasons"] != nil || (entry["notes"] != nil) != tc.wantNote {
				t.Fatalf("entry = %v", entry)
			}
			if tc.wantNote && len(entry["notes"].([]any)) == 0 {
				t.Fatal("empty notes")
			}
		})
	}
}
