//go:build !wasm

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/contextteaching"
	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/materialbrief"
)

const proposeID = "architect/alpha.it"

const proposePage = "---\nkind: wiki\nid: architecture/alpha\ntitle: Alpha\n---\n\n## Claims\n\n1. {#claim-1} <!-- c-aaaaaaaa --> A boundary keeps one model.\n   - mechanism: two models in one place drift.\n"

func writeProposeProject(t *testing.T, matter string) {
	t.Helper()
	setupContextProject(t)
	writeLearningDoc(t, "context/wiki/architecture/alpha.md", proposePage)
	writeLearningDoc(t, "context/teaching/cases/unit.md", "---\nkind: teaching\nid: cases/unit\nstatus: active\nprivacy: none\n---\n\n## Cases\n\n### split\n\n- mechanism preserved: m\n- data: two teams share 3 tables\n- expected: split the model\n")
	rows := ""
	if matter == contextteaching.MatterPresent {
		rows = "| m1 | case | c-aaaaaaaa | " + teachingTestSpan + " | case: cases/unit#split — shows: a split |\n"
	}
	digest := contextteaching.ClaimDigests(documentBody(proposePage))["c-aaaaaaaa"]
	writeLearningDoc(t, "context/teaching/architecture/alpha.md", "---\nkind: teaching\nid: architecture/alpha\nconcept: architecture/alpha\nstatus: active\nprivacy: none\nmatter: "+matter+"\nclaims: {c-aaaaaaaa: "+digest+"}\n---\n\n## Matter\n\n| id | kind | claim | span | datum |\n|---|---|---|---|---|\n"+rows)
	writeLearningDoc(t, learnLessonPath("architecture/alpha"), "---\nkind: lesson\nid: architecture/alpha\nobjectives:\n  - decide where the boundary goes\n---\n\n## Prerequisites\n")
}

func TestProposedClaimReasonSkipsNotApplicableFields(t *testing.T) {
	cases := []struct {
		name, mechanism, counter, want string
	}{
		{"counter case fallback", "n/a — no mechanism applies", "the boundary fails under load", "the boundary fails under load"},
		{"no applicable reason", "n/a — none", "n/a — none", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			brief := materialbrief.Brief{}
			addProposedClaims(&brief, "architecture/alpha", []contextwiki.Claim{{
				ID: "c-aaaaaaaa", Text: "claim", Digest: "claim-digest",
				Mechanism: tc.mechanism, MechanismDigest: "mechanism-digest",
				CounterCase: tc.counter, CounterCaseDigest: "counter-digest",
			}})
			if got := len(brief.Explanations); tc.want == "" && got != 0 || tc.want != "" && (got != 1 || brief.Explanations[0].Reason != tc.want) {
				t.Fatalf("explanations = %+v, want reason %q", brief.Explanations, tc.want)
			}
			if tc.want == "" && strings.Join(proposedClaimsWithoutReason(brief), ", ") != "c-aaaaaaaa" {
				t.Fatalf("unexplained claims = %v", proposedClaimsWithoutReason(brief))
			}
		})
	}
}

func TestMaterialBriefProposePreviewsAndWrites(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterPresent)
	out := string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1"))
	for _, want := range []string{"title: Alpha", "decide where the boundary goes", "claim c-aaaaaaaa:", "kind: mechanism", "cases/unit#split", "two teams share 3 tables", "split the model", "decision-case"} {
		if !strings.Contains(out, want) {
			t.Errorf("preview misses %q:\n%s", want, out)
		}
	}
	briefPath := filepath.Join("context", "learning", "briefs", filepath.FromSlash(proposeID), "1.yaml")
	if _, err := os.Stat(briefPath); !os.IsNotExist(err) {
		t.Fatalf("preview wrote the brief: %v", err)
	}

	execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--write")
	if out := string(execute(t, materialBriefCheckCmd, nil, proposeID, "1")); !strings.Contains(out, "valid material brief") {
		t.Fatalf("check = %q", out)
	}
	writeCtxDoc(t, "context/renders/materials/architect/alpha.it.md", "# Alpha\n\n## Esercizio\n\nTwo teams share 3 tables. What do you do?\n")
	if out := string(execute(t, materialBriefExerciseCheckCmd, nil, proposeID, "1")); !strings.Contains(out, "rests on the data") {
		t.Fatalf("exercise-check = %q", out)
	}
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--write"))
	})

	// A reworded case makes the brief stale.
	writeLearningDoc(t, "context/teaching/cases/unit.md", "---\nkind: teaching\nid: cases/unit\n---\n\n## Cases\n\n### split\n\n- data: other\n- expected: other\n")
	shouldExitWithCode(t, 1, func() string { return string(execute(t, materialBriefCheckCmd, nil, proposeID, "1")) })
}

func TestMaterialBriefBindAProposedBrief(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterPresent)
	execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--write")
	writeCtxDoc(t, "context/renders/materials/architect/alpha.it.md", "# Alpha\n\n## Esercizio\n\nTwo teams share 9 tables.\n")
	if _, _, err := bindMaterialBrief(proposeID, "1"); err == nil || !strings.Contains(err.Error(), "goes beyond the data") {
		t.Fatalf("bind must gate the exercise, got %v", err)
	}
}

// A concept with no case yields a valid brief that says it rules out an exercise.
func TestMaterialBriefProposeWithoutCases(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterNone)
	out := string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1"))
	if !strings.Contains(out, "exercise_data: []") || strings.Contains(out, "kind: case") || !strings.Contains(out, "# "+proposeNoExerciseNote) {
		t.Errorf("preview:\n%s", out)
	}
	out = string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--write"))
	if !strings.Contains(out, "created material brief") || !strings.Contains(out, proposeNoExerciseNote) {
		t.Errorf("write:\n%s", out)
	}
}

func TestMaterialBriefProposeRefusals(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterPresent)
	for _, args := range [][2]string{{"architecture/none", proposeID}, {"../x", proposeID}, {"architecture/alpha", "../x"}} {
		if _, _, _, err := proposeMaterialBrief(".", args[0], args[1], "1"); err == nil {
			t.Errorf("%v must be refused", args)
		}
	}
	writeLearningDoc(t, "context/wiki/architecture/alpha.md", strings.Replace(proposePage, "one model", "one model only", 1))
	_, stale, _, err := proposeMaterialBrief(".", "architecture/alpha", proposeID, "1")
	if err != nil || len(stale) != 1 {
		t.Fatalf("stale = %v, %v", stale, err)
	}
	out := string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--format", "yaml"))
	if !strings.HasPrefix(out, "# stale claims: c-aaaaaaaa") {
		t.Errorf("preview:\n%s", out)
	}
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--write"))
	})
}

func draftTeachingDoc(t *testing.T, path string) {
	t.Helper()
	writeLearningDoc(t, path, strings.Replace(mustReadFile(t, path), "status: active", "status: draft", 1))
}

func TestMaterialBriefRefusesDraftPackage(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterPresent)
	draftTeachingDoc(t, "context/teaching/architecture/alpha.md")
	out := string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1"))
	if !strings.Contains(out, "# not active: architecture/alpha (draft)") {
		t.Errorf("preview:\n%s", out)
	}
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--write"))
	})
	briefPath := filepath.Join("context", "learning", "briefs", filepath.FromSlash(proposeID), "1.yaml")
	if _, err := os.Stat(briefPath); !os.IsNotExist(err) {
		t.Fatalf("a draft package wrote the brief: %v", err)
	}
}

func TestMaterialBriefRefusesDraftCase(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterPresent)
	draftTeachingDoc(t, "context/teaching/cases/unit.md")
	_, _, inactive, err := proposeMaterialBrief(".", "architecture/alpha", proposeID, "1")
	if err != nil || strings.Join(inactive, ",") != "cases/unit (draft)" {
		t.Fatalf("inactive = %v, %v", inactive, err)
	}
	if err := createProposedBrief(".", materialbrief.Brief{ID: proposeID, Revision: "1"}, nil, inactive); err == nil || !strings.Contains(err.Error(), "cases/unit (draft)") {
		t.Fatalf("err = %v", err)
	}
	out := string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--format", "json"))
	if strings.Contains(out, "# not active") || !strings.HasPrefix(out, "{") {
		t.Errorf("json preview must stay a pure brief:\n%s", out)
	}
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--write"))
	})
}

const proposeQuotedPage = proposePage + "\n## Quotations\n\n| claim | quote | author | span | why |\n|---|---|---|---|---|\n| c-aaaaaaaa | \"A boundary keeps one model.\" | Eric Evans | refs/book-aaaa1111.md@1a2b3c4d:10-20 | the wording is the rule |\n| c-bbbbbbbb | \"Not in scope.\" | Eric Evans | refs/book-aaaa1111.md@1a2b3c4d:21-22 | out of scope |\n| c-aaaaaaaa | unmarked | Eric Evans | refs/book-aaaa1111.md@1a2b3c4d:10-20 | malformed |\n"

func TestMaterialBriefProposeCarriesQuotations(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterPresent)
	writeLearningDoc(t, "context/wiki/architecture/alpha.md", proposeQuotedPage)
	out := string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1"))
	for _, want := range []string{"quotations:", `claim: "architecture/alpha#c-aaaaaaaa"`, "quote: A boundary keeps one model.", "author: Eric Evans", "span: refs/book-aaaa1111.md@1a2b3c4d:10-20"} {
		if !strings.Contains(out, want) {
			t.Errorf("preview misses %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"Not in scope.", "unmarked", "\"A boundary"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("preview must not carry %q:\n%s", unwanted, out)
		}
	}
}

func TestMaterialBriefProposeWithoutQuotationsHasNoKey(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterPresent)
	out := string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1"))
	if strings.Contains(out, "quotations") {
		t.Errorf("a page without the table must give no quotations key:\n%s", out)
	}
}

func TestMaterialBriefProposeRefusesQuotationWithoutAuthor(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterPresent)
	writeLearningDoc(t, "context/wiki/architecture/alpha.md", strings.Replace(proposeQuotedPage, "Eric Evans", "", 1))
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--write"))
	})
}

func TestMaterialBriefCheckReportsQuotationDrift(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterPresent)
	writeLearningDoc(t, "context/wiki/architecture/alpha.md", proposeQuotedPage)
	execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--write")
	if out := string(execute(t, materialBriefCheckCmd, nil, proposeID, "1")); !strings.Contains(out, "valid material brief") {
		t.Fatalf("check = %q", out)
	}
	writeLearningDoc(t, "context/wiki/architecture/alpha.md", strings.Replace(proposeQuotedPage, `"A boundary keeps one model." | Eric`, `"A boundary keeps one model here." | Eric`, 1))
	var out string
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, materialBriefCheckCmd, nil, proposeID, "1"))
		return out
	})
	if !strings.Contains(out, "quotation architecture/alpha#c-aaaaaaaa is no longer held identically by the page") {
		t.Errorf("check must report the reworded quotation only:\n%s", out)
	}
}

func TestMaterialBriefProposeReportsMissingReason(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterPresent)
	writeCtxDoc(t, "context/wiki/architecture/alpha.md", proposePage+"\n2. {#claim-2} <!-- c-bbbbbbbb --> Another claim.\n   - mechanism: n/a — no mechanism\n   - counter_case: n/a — no counter case\n")
	out := string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1"))
	if !strings.Contains(out, "# no reason for: c-bbbbbbbb (write one, or drop the claim)") || strings.Contains(out, "n/a") || strings.Contains(out, "# no reason for: c-aaaaaaaa") {
		t.Fatalf("preview = %s", out)
	}
}

func TestMaterialBriefProposeRefusesWriteWithoutReasons(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterPresent)
	page := strings.Replace(proposePage, "two models in one place drift.", "n/a — no mechanism\n   - counter_case: n/a — no counter case", 1)
	writeCtxDoc(t, "context/wiki/architecture/alpha.md", page)
	teachingPath := "context/teaching/architecture/alpha.md"
	oldDigest := contextteaching.ClaimDigests(documentBody(proposePage))["c-aaaaaaaa"]
	newDigest := contextteaching.ClaimDigests(documentBody(page))["c-aaaaaaaa"]
	writeCtxDoc(t, teachingPath, strings.Replace(mustReadFile(t, teachingPath), oldDigest, newDigest, 1))
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--write"))
	})
	briefPath := filepath.Join("context", "learning", "briefs", filepath.FromSlash(proposeID), "1.yaml")
	if _, err := os.Stat(briefPath); !os.IsNotExist(err) {
		t.Fatalf("brief exists or cannot be checked: %v", err)
	}
}
