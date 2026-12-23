package materialbrief

import (
	"strings"
	"testing"
)

const caseBrief = `schema_version: "2"
id: software-architect/subdomain.it
revision: "1"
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
    ref: cases/subdomain#distillation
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
    source: cases/subdomain#distillation
    data:
      - costruirlo in casa costa circa 40.000 euro l'anno
      - un servizio di tracciamento pronto costa 3.000 euro l'anno
    expected: subdominio generico, da acquistare
`

func decodeCase(t *testing.T, mutate func(string) string) error {
	t.Helper()
	_, err := Decode([]byte(mutate(caseBrief)), "software-architect/subdomain.it", "1")
	return err
}

func TestBriefReachesAMechanismOrCounterCaseForEveryScopeClaim(t *testing.T) {
	if err := decodeCase(t, func(s string) string { return s }); err != nil {
		t.Fatalf("a complete brief must decode: %v", err)
	}
	err := decodeCase(t, func(s string) string {
		return strings.Replace(s, "  - kind: counter_case\n    ref: architecture/subdomain#c-anvok9wq\n    version: bbbbbbbbbbbb\n", "", 1)
	})
	if err == nil || !strings.Contains(err.Error(), "c-anvok9wq has no mechanism or counter_case source") {
		t.Fatalf("a scope claim without a mechanism source must be refused, got %v", err)
	}
}

func TestBriefRequiresACaseSourceForEveryExercise(t *testing.T) {
	err := decodeCase(t, func(s string) string {
		return strings.Replace(s, "    source: cases/subdomain#distillation\n", "", 1)
	})
	if err == nil || !strings.Contains(err.Error(), "must name the case it draws on") {
		t.Fatalf("an exercise without a source must be refused, got %v", err)
	}
	err = decodeCase(t, func(s string) string {
		return strings.Replace(s, "    source: cases/subdomain#distillation\n", "    source: cases/other#nine\n", 1)
	})
	if err == nil || !strings.Contains(err.Error(), "is not a case source of the brief") {
		t.Fatalf("a source that is not declared as a case must be refused, got %v", err)
	}
}

// A concept whose source gave no case has no case source to cite: its exercise is
// invented, and it names no source.
func TestBriefAllowsAnInventedExerciseOnlyWithoutCases(t *testing.T) {
	err := decodeCase(t, func(s string) string {
		s = strings.Replace(s, "  - kind: case\n    ref: cases/subdomain#distillation\n    version: cccccccccccc\n", "", 1)
		return strings.Replace(s, "    source: cases/subdomain#distillation\n", "", 1)
	})
	if err != nil {
		t.Fatalf("an invented exercise in a brief with no case must decode: %v", err)
	}
}

func TestBriefRequiresTeachingBasisAtEveryRevision(t *testing.T) {
	for _, field := range []string{"explanations:"} {
		err := decodeCase(t, func(s string) string {
			i := strings.Index(s, field)
			if field == "explanations:" {
				return s[:i] + s[strings.Index(s, "exercise_data:"):]
			}
			return s[:i]
		})
		if err == nil || !strings.Contains(err.Error(), "requires "+strings.TrimSuffix(field, ":")) {
			t.Errorf("%s err = %v", field, err)
		}
	}
}

func TestBriefAllowsMissingExerciseData(t *testing.T) {
	withoutData := strings.Replace(caseBrief, "exercise_data:\n  - exercise: calcolo dei tempi di consegna\n    source: cases/subdomain#distillation\n    data:\n      - costruirlo in casa costa circa 40.000 euro l'anno\n      - un servizio di tracciamento pronto costa 3.000 euro l'anno\n    expected: subdominio generico, da acquistare\n", "", 1)
	for _, text := range []string{withoutData, strings.Replace(withoutData, "explanations:", "exercise_data: []\nexplanations:", 1)} {
		brief, err := Decode([]byte(text), "", "")
		if err != nil || len(brief.ExerciseData) != 0 {
			t.Fatalf("brief without or with empty exercise_data = (%+v, %v)", brief.ExerciseData, err)
		}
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

const (
	liveData     = "costruirlo in casa costa circa 40.000 euro l'anno"
	liveExpected = "subdominio generico, da acquistare"
)

func briefWithCaseVersion(t *testing.T, version string) Brief {
	t.Helper()
	b, err := Decode([]byte(strings.Replace(caseBrief, "version: cccccccccccc", "version: "+version, 1)), "software-architect/subdomain.it", "1")
	if err != nil {
		t.Fatal(err)
	}
	b.ExerciseData[0].Data = []string{liveData}
	b.ExerciseData[0].Expected = liveExpected
	return b
}

func lookups() Lookups {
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
		Case: func(ref string) (CaseFields, bool) {
			if ref != "cases/subdomain#distillation" {
				return CaseFields{}, false
			}
			return CaseFields{Digest: "cccccccccccc", Data: liveData, Expected: liveExpected}, true
		},
	}
}

func TestVerifySourcesAcceptsALiveBrief(t *testing.T) {
	if got := briefWithCaseVersion(t, "cccccccccccc").VerifySources(lookups()); len(got) != 0 {
		t.Fatalf("a brief pinned to live sources must pass, got %v", got)
	}
}

func TestVerifySourcesReportsStaleFieldsAndCases(t *testing.T) {
	b := briefWithCaseVersion(t, "cccccccccccc")
	l := lookups()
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
	stale := strings.Join(briefWithCaseVersion(t, "000000000000").VerifySources(lookups()), "\n")
	if !strings.Contains(stale, "case source cases/subdomain#distillation is stale") {
		t.Errorf("a case pinned to another version must be reported, got %v", stale)
	}
	l = lookups()
	l.Case = func(string) (CaseFields, bool) { return CaseFields{}, false }
	if got := strings.Join(b.VerifySources(l), "\n"); !strings.Contains(got, "no longer resolves to a case") {
		t.Errorf("a gone case must be reported, got %v", got)
	}
}

func TestVerifySourcesDetectsDataThatDriftedFromTheCase(t *testing.T) {
	b := briefWithCaseVersion(t, "cccccccccccc")
	b.ExerciseData[0].Expected = "subdominio core"
	got := strings.Join(b.VerifySources(lookups()), "\n")
	if !strings.Contains(got, "differ from the recorded case") {
		t.Fatalf("drifted expected answer must be reported, got:\n%s", got)
	}
}

const quotationsBlock = "quotations:\n  - claim: architecture/subdomain#c-4b67mngu\n    quote: il core differenzia\n    author: Eric Evans\n    span: refs/x@abc1234:1-2\n"

func TestBriefQuotationsNameAClaimSourceAndAnAuthor(t *testing.T) {
	withQuotation := func(s string) string {
		return strings.Replace(s, "explanations:\n", quotationsBlock+"explanations:\n", 1)
	}
	if err := decodeCase(t, withQuotation); err != nil {
		t.Fatalf("a quotation of a claim source must decode: %v", err)
	}
	err := decodeCase(t, func(s string) string {
		return strings.Replace(withQuotation(s), "author: Eric Evans", "author: \"\"", 1)
	})
	if err == nil || !strings.Contains(err.Error(), "quotations[0] must state claim, quote, author and span") {
		t.Fatalf("a quotation without an author must be refused, got %v", err)
	}
	err = decodeCase(t, func(s string) string {
		return strings.Replace(withQuotation(s), "claim: architecture/subdomain#c-4b67mngu", "claim: architecture/subdomain#c-zzzzzzzz", 1)
	})
	if err == nil || !strings.Contains(err.Error(), "quotations[0] claim") {
		t.Fatalf("a quotation of a claim outside the brief must be refused, got %v", err)
	}
}

func TestVerifySourcesReportsChangedAndRemovedQuotations(t *testing.T) {
	b := briefWithCaseVersion(t, "cccccccccccc")
	b.Quotations = []Quotation{{Claim: "architecture/subdomain#c-4b67mngu", Quote: "il core differenzia", Author: "Eric Evans", Span: "refs/x@abc1234:1-2"}}
	l := lookups()
	l.Quotations = func(string) []Quotation { return b.Quotations }
	if got := b.VerifySources(l); len(got) != 0 {
		t.Fatalf("an identical quotation must pass, got %v", got)
	}
	l.Quotations = func(string) []Quotation {
		return []Quotation{{Claim: "architecture/subdomain#c-4b67mngu", Quote: "il core differenzia molto", Author: "Eric Evans", Span: "refs/x@abc1234:1-2"}}
	}
	want := "quotation architecture/subdomain#c-4b67mngu is no longer held identically by the page"
	if got := strings.Join(b.VerifySources(l), "\n"); !strings.Contains(got, want) {
		t.Fatalf("a reworded quotation must be reported, got %v", got)
	}
	l.Quotations = func(string) []Quotation { return nil }
	if got := strings.Join(b.VerifySources(l), "\n"); !strings.Contains(got, want) {
		t.Fatalf("a removed quotation must be reported, got %v", got)
	}
	l.Quotations = nil
	if got := b.VerifySources(l); len(got) != 0 {
		t.Fatalf("a nil quotation lookup cannot check, got %v", got)
	}
}

func TestOldBriefWithoutQuotationsStillVerifies(t *testing.T) {
	l := lookups()
	l.Quotations = func(string) []Quotation {
		return []Quotation{{Claim: "architecture/subdomain#c-4b67mngu", Quote: "x", Author: "a", Span: "s"}}
	}
	if got := briefWithCaseVersion(t, "cccccccccccc").VerifySources(l); len(got) != 0 {
		t.Fatalf("a brief without quotations must verify, got %v", got)
	}
}
