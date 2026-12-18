//go:build !wasm

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/contextteaching"
)

const proposeID = "architect/alpha.it"

const proposePage = "---\nkind: wiki\nid: architecture/alpha\ntitle: Alpha\n---\n\n## Claims\n\n1. {#claim-1} <!-- c-aaaaaaaa --> A boundary keeps one model.\n   - mechanism: two models in one place drift.\n"

func writeProposeProject(t *testing.T, matter string) {
	t.Helper()
	setupContextProject(t)
	writeLearningDoc(t, "context/wiki/architecture/alpha.md", proposePage)
	writeLearningDoc(t, "context/teaching/cases/unit.md", "---\nkind: teaching\nid: cases/unit\n---\n\n## Cases\n\n### split\n\n- mechanism preserved: m\n- data: two teams share 3 tables\n- expected: split the model\n")
	rows := ""
	if matter == contextteaching.MatterPresent {
		rows = "| m1 | case | c-aaaaaaaa | " + teachingTestSpan + " | case: cases/unit#split — shows: a split |\n"
	}
	digest := contextteaching.ClaimDigests(documentBody(proposePage))["c-aaaaaaaa"]
	writeLearningDoc(t, "context/teaching/architecture/alpha.md", "---\nkind: teaching\nid: architecture/alpha\nconcept: architecture/alpha\nmatter: "+matter+"\nclaims: {c-aaaaaaaa: "+digest+"}\n---\n\n## Matter\n\n| id | kind | claim | span | datum |\n|---|---|---|---|---|\n"+rows)
	writeLearningDoc(t, learnLessonPath("architecture/alpha"), "---\nkind: lesson\nid: architecture/alpha\nobjectives:\n  - decide where the boundary goes\n---\n\n## Prerequisites\n")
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
	if err := bindMaterialBrief(proposeID, "1"); err == nil || !strings.Contains(err.Error(), "goes beyond the data") {
		t.Fatalf("bind must gate the exercise, got %v", err)
	}
}

// A concept with no case yields a proposal the writer completes by hand.
func TestMaterialBriefProposeWithoutCases(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterNone)
	out := string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1"))
	if !strings.Contains(out, "exercise_data: []") || strings.Contains(out, "kind: case") {
		t.Errorf("preview:\n%s", out)
	}
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, materialBriefProposeCmd, nil, "architecture/alpha", proposeID, "1", "--write"))
	})
}

func TestMaterialBriefProposeRefusals(t *testing.T) {
	writeProposeProject(t, contextteaching.MatterPresent)
	for _, args := range [][2]string{{"architecture/none", proposeID}, {"../x", proposeID}, {"architecture/alpha", "../x"}} {
		if _, _, err := proposeMaterialBrief(".", args[0], args[1], "1"); err == nil {
			t.Errorf("%v must be refused", args)
		}
	}
	writeLearningDoc(t, "context/wiki/architecture/alpha.md", strings.Replace(proposePage, "one model", "one model only", 1))
	_, stale, err := proposeMaterialBrief(".", "architecture/alpha", proposeID, "1")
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
