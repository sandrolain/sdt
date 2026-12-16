package materialbrief

import (
	"strings"
	"testing"
)

const revisionThreeBrief = `schema_version: "1"
id: software-architect/subdomain.it
revision: "3"
title: Il subdominio
outcome: Classificare un'area di attività.
content_scope:
  - "claim c-4b67mngu: il core differenzia"
  - "claim c-anvok9wq: il generico è già risolto"
forms:
  - conceptual-explanation
length:
  min_words: 300
  max_words: 800
sources:
  - kind: claim
    ref: architecture/subdomain#c-4b67mngu
    version: 49f0468d7e25
  - kind: claim
    ref: architecture/subdomain#c-anvok9wq
    version: 77301f69165a
  - kind: mechanism
    ref: architecture/subdomain#c-4b67mngu
    version: aaaaaaaaaaaa
  - kind: counter_case
    ref: architecture/subdomain#c-anvok9wq
    version: bbbbbbbbbbbb
  - kind: case
    ref: practice/subdomain-distillation#exercise-1
    version: cccccccccccc
overrides: []
teaching_examples:
  - description: Una società di spedizioni.
    faithful_to: un'attività che non differenzia è generica.
explanations:
  - claim: architecture/subdomain#c-4b67mngu
    reason: il mercato paga la differenza.
exercise_data:
  - exercise: calcolo dei tempi di consegna
    source: practice/subdomain-distillation#exercise-1
    data:
      - costruirlo in casa costa circa 40.000 euro l'anno
      - un servizio di tracciamento pronto costa 3.000 euro l'anno
    expected: subdominio generico, da acquistare
`

func decodeThree(t *testing.T, mutate func(string) string) error {
	t.Helper()
	_, err := Decode([]byte(mutate(revisionThreeBrief)), "software-architect/subdomain.it", "3")
	return err
}

func TestRevisionThreeReachesAMechanismOrCounterCaseForEveryScopeClaim(t *testing.T) {
	if err := decodeThree(t, func(s string) string { return s }); err != nil {
		t.Fatalf("a complete revision 3 must decode: %v", err)
	}
	err := decodeThree(t, func(s string) string {
		return strings.Replace(s, "  - kind: counter_case\n    ref: architecture/subdomain#c-anvok9wq\n    version: bbbbbbbbbbbb\n", "", 1)
	})
	if err == nil || !strings.Contains(err.Error(), "c-anvok9wq has no mechanism or counter_case source") {
		t.Fatalf("a scope claim without a mechanism source must be refused, got %v", err)
	}
}

func TestRevisionThreeRequiresACaseSourceForEveryExercise(t *testing.T) {
	err := decodeThree(t, func(s string) string {
		return strings.Replace(s, "    source: practice/subdomain-distillation#exercise-1\n", "", 1)
	})
	if err == nil || !strings.Contains(err.Error(), "must name the case it draws on") {
		t.Fatalf("an exercise without a source must be refused, got %v", err)
	}
	err = decodeThree(t, func(s string) string {
		return strings.Replace(s, "    source: practice/subdomain-distillation#exercise-1\n", "    source: practice/other#case-9\n", 1)
	})
	if err == nil || !strings.Contains(err.Error(), "is not a case source of the brief") {
		t.Fatalf("a source that is not declared as a case must be refused, got %v", err)
	}
}

// Revisions 1 and 2 are immutable once cited: the new rule must not reach back to them.
func TestRevisionTwoIsNotHeldToTheMechanismRule(t *testing.T) {
	err := decodeThree(t, func(s string) string {
		s = strings.Replace(s, `revision: "3"`, `revision: "2"`, 1)
		s = strings.Replace(s, "  - kind: mechanism\n    ref: architecture/subdomain#c-4b67mngu\n    version: aaaaaaaaaaaa\n", "", 1)
		return strings.Replace(s, "    source: practice/subdomain-distillation#exercise-1\n", "", 1)
	})
	if err != nil && !strings.Contains(err.Error(), "does not match requested revision") {
		t.Fatalf("revision 2 must stay valid without mechanism sources: %v", err)
	}
}

func TestScopeClaimIDsReadsOnlyClaimLines(t *testing.T) {
	b := Brief{ContentScope: []string{"claim c-4b67mngu: x", "una riga libera", "claim c-anvok9wq: y"}}
	got := b.ScopeClaimIDs()
	if len(got) != 2 || got[0] != "c-4b67mngu" || got[1] != "c-anvok9wq" {
		t.Fatalf("ScopeClaimIDs = %v", got)
	}
}

func exerciseBrief() Brief {
	return Brief{ExerciseData: []ExerciseData{{
		Exercise: "calcolo dei tempi di consegna",
		Data:     []string{"costruirlo in casa costa circa 40.000 euro l'anno", "un servizio pronto costa 3.000 euro l'anno"},
		Expected: "subdominio generico, da acquistare",
	}}}
}

func TestExerciseFindingsAcceptsAPromptThatUsesOnlyTheBriefData(t *testing.T) {
	prompt := "1. Costruirlo in casa costa 40.000 euro l'anno.\n2. Un servizio pronto costa 3.000 euro l'anno.\nClassifica il calcolo."
	if got := exerciseBrief().ExerciseFindings(prompt); len(got) != 0 {
		t.Fatalf("unexpected findings: %v", got)
	}
}

func TestExerciseFindingsFlagsAnswerAndForeignNumbers(t *testing.T) {
	prompt := "Costruirlo costa 55.000 euro l'anno. Risposta: subdominio generico, da acquistare."
	got := strings.Join(exerciseBrief().ExerciseFindings(prompt), "\n")
	if !strings.Contains(got, "contains the expected answer") {
		t.Errorf("the leaked answer must be reported:\n%s", got)
	}
	if !strings.Contains(got, "number 55000") {
		t.Errorf("the foreign number must be reported:\n%s", got)
	}
	if strings.Contains(got, "number 1 ") {
		t.Errorf("list markers are not numbers:\n%s", got)
	}
}

func TestExerciseFindingsNeedsExerciseData(t *testing.T) {
	if got := (Brief{}).ExerciseFindings("anything"); len(got) != 1 {
		t.Fatalf("a brief without exercise_data must say so, got %v", got)
	}
}

const practiceNote = `---
kind: practice
---
## Cases

### A case
text

## Exercise data

### calcolo dei tempi di consegna {#exercise-1}

- data: costruirlo in casa costa circa 40.000 euro l'anno
- data: un servizio di tracciamento pronto costa 3.000 euro l'anno
- expected: subdominio generico, da acquistare
`

func briefWithCaseVersion(t *testing.T, version string) Brief {
	t.Helper()
	b, err := Decode([]byte(strings.Replace(revisionThreeBrief, "version: cccccccccccc", "version: "+version, 1)), "software-architect/subdomain.it", "3")
	if err != nil {
		t.Fatal(err)
	}
	b.ExerciseData[0].Data = []string{"costruirlo in casa costa circa 40.000 euro l'anno", "un servizio di tracciamento pronto costa 3.000 euro l'anno"}
	b.ExerciseData[0].Expected = "subdominio generico, da acquistare"
	return b
}

func lookupsFor(note string) Lookups {
	return Lookups{
		Claim: func(page, id string) (ClaimFields, bool) {
			switch id {
			case "c-4b67mngu":
				return ClaimFields{Digest: "49f0468d7e25", MechanismDigest: "aaaaaaaaaaaa"}, true
			case "c-anvok9wq":
				return ClaimFields{Digest: "77301f69165a", CounterCaseDigest: "bbbbbbbbbbbb"}, true
			}
			return ClaimFields{}, false
		},
		Practice: func(string) (string, error) { return note, nil },
	}
}

func TestParseExerciseCasesReadsDataAndExpected(t *testing.T) {
	cases := ParseExerciseCases(practiceNote)
	if len(cases) != 1 || cases[0].ID != "exercise-1" || len(cases[0].Data) != 2 || !strings.HasPrefix(cases[0].Expected, "subdominio") {
		t.Fatalf("cases = %+v", cases)
	}
	if len(ParseExerciseCases("## Cases\n\n### A case\n")) != 0 {
		t.Fatal("a note with no Exercise data section has no cases")
	}
}

func TestVerifySourcesAcceptsALiveBrief(t *testing.T) {
	digest := ParseExerciseCases(practiceNote)[0].Digest()
	if got := briefWithCaseVersion(t, digest).VerifySources(lookupsFor(practiceNote)); len(got) != 0 {
		t.Fatalf("a brief pinned to live sources must pass, got %v", got)
	}
}

func TestVerifySourcesReportsStaleFieldsAndCases(t *testing.T) {
	digest := ParseExerciseCases(practiceNote)[0].Digest()
	b := briefWithCaseVersion(t, digest)
	l := lookupsFor(practiceNote)
	l.Claim = func(page, id string) (ClaimFields, bool) {
		if id == "c-4b67mngu" {
			return ClaimFields{Digest: "49f0468d7e25", MechanismDigest: "zzzzzzzzzzzz"}, true // field reworded
		}
		return ClaimFields{}, false // claim gone
	}
	got := strings.Join(b.VerifySources(l), "\n")
	for _, want := range []string{"mechanism source architecture/subdomain#c-4b67mngu is stale", "no longer resolves to a claim"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in:\n%s", want, got)
		}
	}
	stale := briefWithCaseVersion(t, "000000000000").VerifySources(lookupsFor(practiceNote))
	if !strings.Contains(strings.Join(stale, "\n"), "case practice/subdomain-distillation#exercise-1 is stale") {
		t.Errorf("a case pinned to another version must be reported, got %v", stale)
	}
}

func TestVerifySourcesDetectsDataThatDriftedFromTheCase(t *testing.T) {
	b := briefWithCaseVersion(t, ParseExerciseCases(practiceNote)[0].Digest())
	b.ExerciseData[0].Expected = "subdominio core"
	got := strings.Join(b.VerifySources(lookupsFor(practiceNote)), "\n")
	if !strings.Contains(got, "differ from the recorded case") {
		t.Fatalf("drifted expected answer must be reported, got:\n%s", got)
	}
}

func TestVerifySourcesSkipsEarlierRevisions(t *testing.T) {
	b := Brief{Revision: "2", Sources: []Source{{Kind: SourceClaim, Ref: "a#c-aaaaaaaa", Version: "x"}}}
	if got := b.VerifySources(Lookups{}); got != nil {
		t.Fatalf("revision 2 is not verified against the corpus, got %v", got)
	}
}
