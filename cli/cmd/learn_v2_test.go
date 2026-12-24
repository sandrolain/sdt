package cmd

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/learn"
)

const learnV2Page = `---
kind: wiki
id: architecture/v2
title: V2 concept
type: concept
status: active
summary: a concept with a graded lesson
---
## Summary

V2.

## Claims

1. {#claim-1} <!-- c-11111111 --> it is named (refs/v2.md@abcd1234:1-2)
2. {#claim-2} <!-- c-22222222 --> it is applied (refs/v2.md@abcd1234:3-4)

## Notes

Notes.
`

const learnV2LessonFM = `---
kind: lesson
id: architecture/v2
concept: architecture/v2
title: V2 — lesson
objectives:
  - "name it"
  - "apply it"
difficulty: intermediate
minutes: 10
summary: "graded lesson"
status: draft
created: 2026-10-01T00:00:00Z
updated: 2026-10-02T00:00:00Z
project: p
links:
  - wiki/architecture/v2.md

sources:
  - wiki/architecture/v2.md
---

## Prerequisites

## Worked example

` + "`source_span`" + `: refs/v2.md@abcd1234:1-2

`

const learnV2LessonOptional = learnV2LessonFM + `## Assess

| id | objective | type | prompt | expected | rubric | distractor | claim | grading | provenance | frozen |
|---|---|---|---|---|---|---|---|---|---|---|
| v-1 | 1 | recall | name it | alpha; beta | both | gamma | architecture/v2#c-11111111 | exact | material | 2026-10-01 |
| v-2 | 2 | apply | apply it | 2/4 = 50% | the ratio | 2 per day | architecture/v2#c-22222222 | numeric | material | 2026-10-01 |
| v-3 | 1 | transfer | apply it here | names the window and the zero days | names both | the raw count | architecture/v2#c-22222222 | keywords | ai_generated | 2026-10-01 |
| v-4 | 2 | transfer | explain it | any defensible answer | explains how the measured portion relates to the full reporting window | a guess | architecture/v2#c-22222222 | manual | unknown | 2026-10-01 |

## Transfer

Another case.
`

const learnV2LessonBase = learnV2LessonFM + `## Assess

| id | objective | type | prompt | expected | rubric | distractor | claim |
|---|---|---|---|---|---|---|---|
| v-1 | 1 | recall | name it | alpha; beta | both | gamma | architecture/v2#c-11111111 |
| v-2 | 2 | apply | apply it | 2/4 = 50% | the ratio | 2 per day | architecture/v2#c-22222222 |
| v-3 | 1 | transfer | apply it here | names the window and the zero days | names both | the raw count | architecture/v2#c-22222222 |

## Transfer

Another case.
`

// learnV2Fixture writes the v2 page and its graded lesson into the temp corpus.
func learnV2Fixture(t *testing.T) {
	t.Helper()
	writeLearnPage(t, "architecture/v2.md", learnV2Page)
	learnV2Lesson(t, learnV2LessonOptional)
}

// learnV2Lesson writes a lesson body for the v2 page.
func learnV2Lesson(t *testing.T, body string) {
	t.Helper()
	lessonBody, items := splitAssessSection(body)
	writeLearningDoc(t, learnLessonPath("architecture/v2"), lessonBody)
	if items != "" {
		writeAssessmentFor(t, "architecture/v2", items)
	}
}

// loadV2Bundle composes the v2 lesson from the temp corpus.
func loadV2Bundle(t *testing.T) learnLessonBundle {
	t.Helper()
	bld, _, err := contextwiki.LoadWiki(sdtWikiDir)
	if err != nil {
		t.Fatalf("load wiki: %v", err)
	}
	page := bld.Resolve("architecture/v2")
	if page == nil {
		t.Fatal("v2 page not found")
	}
	bundle, bundleErr := learnBundleOf(bld, page)
	if bundleErr != nil {
		t.Fatalf("learnBundleOf: %v", bundleErr)
	}
	return bundle
}

// TestLearnLessonReadsOptionalColumns proves the three optional columns are read
// by name and that a lesson without them takes the documented defaults.
func TestLearnLessonReadsOptionalColumns(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	b := loadV2Bundle(t)
	if len(b.Items) != 4 {
		t.Fatalf("items = %d, want 4", len(b.Items))
	}
	first := b.Items[0]
	if first.Grading != "exact" || first.Provenance != "material" || first.Frozen != "2026-10-01" {
		t.Errorf("optional columns lost: %+v", first)
	}
	if b.Items[3].Grading != "manual" || b.Items[3].Provenance != "unknown" {
		t.Errorf("the manual item lost its rule: %+v", b.Items[3])
	}

	// The base table still parses, with every optional value at its default.
	learnV2Lesson(t, learnV2LessonBase)
	b = loadV2Bundle(t)
	if len(b.Items) != 3 {
		t.Fatalf("base items = %d, want 3", len(b.Items))
	}
	for _, it := range b.Items {
		if it.Grading != learn.RuleAuto || it.Provenance != "unknown" {
			t.Errorf("defaults not applied: %+v", it)
		}
		if it.Frozen != "2026-10-28" {
			t.Errorf("freeze must fall back to the assessment document's created date, got %q", it.Frozen)
		}
	}
}

// TestLearnLessonLintAcceptsOptionalColumns proves the lint accepts the three
// trailing columns and refuses any other, which the parser would ignore.
func TestLearnLessonLintAcceptsOptionalColumns(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	_, items := splitAssessSection(learnV2LessonOptional)
	items = strings.Replace(items, "alpha; beta", "alpha, beta", 1) // one answer of two parts, not two alternatives
	bank := "## Items\n\n" + freezeTable(items) + "\n"
	if issues := lintAssessment("assessment.md", bank, ctxTypeAssessment); len(issues) != 0 {
		t.Fatalf("an assessment with the optional columns produced findings: %+v", issues)
	}
	unknown := strings.Replace(bank,
		"| claim | grading | provenance | frozen |",
		"| claim | grading | provenance | notes |", 1)
	issues := lintAssessment("assessment.md", unknown, ctxTypeAssessment)
	joined := ""
	for _, i := range issues {
		joined += i.Message + "\n"
	}
	if !strings.Contains(joined, "not an optional trailing column") {
		t.Errorf("an unknown column must be refused, got:\n%s", joined)
	}
}

func TestLearnAssessmentParsesChoiceInteractionColumns(t *testing.T) {
	content := `## Items

| id | objective | type | prompt | expected | rubric | distractor | claim | grading | provenance | frozen | hash | key_hash | interaction | options | scoring | explanation_prompt |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| item-1 | 1 | recall | Pick one | ["yes"] | selects the correct option | no | architecture/x#c-11111111 | exact | material | 2026-10-01 | digest |  | single-choice | [{"id":"yes","text":"Yes"},{"id":"no","text":"No"}] |  |  |
`
	items := learnAssessmentItemsOf(content)
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}
	item := items[0]
	if item.Interaction != "single-choice" || item.Scoring != "exact-set" || len(item.ChoiceOptions) != 2 || item.ChoiceOptions[0].ID != "yes" {
		t.Fatalf("choice columns were not parsed: %+v", item)
	}
	if item.KeyDigest == learn.KeyDigest(item.Expected, item.Rubric, item.Grading, item.Distractor) {
		t.Fatal("choice key digest did not include the interaction fields")
	}
	if issues := lintChoiceFields("assessment.md", item.ID, item.Interaction, item.Options, item.Expected, "", ""); len(issues) != 0 {
		t.Fatalf("valid single-choice item produced findings: %+v", issues)
	}
}

func TestLearnQuizChoiceOptionsRemainKeyFreeByDefault(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	items := `| id | objective | type | prompt | expected | rubric | distractor | claim | interaction | options | scoring |
|---|---|---|---|---|---|---|---|---|---|---|
| choice-1 | 1 | recall | Pick one | ["yes"] | selects yes | no | architecture/v2#c-11111111 | single-choice | [{"id":"yes","text":"Yes"},{"id":"no","text":"No"}] | exact-set |
`
	writeAssessmentFor(t, "architecture/v2", items)
	zeroHint := learnQuizItemsFor("architecture/v2", false)
	if len(zeroHint) != 1 || zeroHint[0].Interaction != "single-choice" || len(zeroHint[0].Options) != 2 || zeroHint[0].Expected != "" {
		t.Fatalf("zero-hint choice item is incomplete or leaked its key: %+v", zeroHint)
	}
	keyed := learnQuizItemsFor("architecture/v2", true)
	if len(keyed) != 1 || keyed[0].Expected != `["yes"]` {
		t.Fatalf("explicit key did not include the expected option ids: %+v", keyed)
	}

	plainJSON := string(execute(t, learnQuizCmd, nil, "architecture/v2", "--format", "json"))
	for _, secret := range []string{`"expected"`, `"rubric"`, `"distractor"`, `["yes"]`, "selects yes", "gamma"} {
		if strings.Contains(plainJSON, secret) {
			t.Errorf("zero-hint JSON leaked %q:\n%s", secret, plainJSON)
		}
	}
	plainText := string(execute(t, learnQuizCmd, nil, "architecture/v2"))
	for _, want := range []string{"item choice-1 [recall] Pick one", "option yes: Yes", "option no: No", `JSON array of option ids, e.g. ["<option-id>"]`} {
		if !strings.Contains(plainText, want) {
			t.Errorf("quiz text is missing %q:\n%s", want, plainText)
		}
	}
	for _, secret := range []string{"selects yes", "[\"yes\"]", "expected:", "rubric:", "distractor:", "gamma"} {
		if strings.Contains(plainText, secret) {
			t.Errorf("zero-hint text leaked %q:\n%s", secret, plainText)
		}
	}
}

func TestLearnExportQTIExcludesLearnerResponses(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	items := `| id | objective | type | prompt | expected | rubric | distractor | claim | interaction | options | scoring |
|---|---|---|---|---|---|---|---|---|---|---|
| choice-1 | 1 | recall | Pick one | ["yes"] | selects yes | no | architecture/v2#c-11111111 | single-choice | [{"id":"yes","text":"Yes"},{"id":"no","text":"No"}] | exact-set |
`
	writeAssessmentFor(t, "architecture/v2", items)
	privateResponse := "private learner response"
	execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "choice-1",
		"--grade", "correct", "--response", `["yes"]`)
	archive := execute(t, learnExportQTICmd, nil, "architecture/v2")
	if len(archive) == 0 || strings.Contains(string(archive), privateResponse) {
		t.Fatal("QTI export was empty or contained learner response data")
	}
}

func TestLearnExportQTISupportedOnlyKeepsQTIItemsInMixedBank(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	items := `| id | objective | type | prompt | expected | rubric | distractor | claim | interaction | options | scoring |
|---|---|---|---|---|---|---|---|---|---|---|
| recall-1 | 1 | recall | Name it | the name | exact phrase | wrong | architecture/v2#c-11111111 |  |  |  |
| choice-1 | 2 | apply | Pick one | ["yes"] | selects yes | no | architecture/v2#c-22222222 | single-choice | [{"id":"yes","text":"Yes"},{"id":"no","text":"No"}] | exact-set |
`
	writeAssessmentFor(t, "architecture/v2", items)
	archive := execute(t, learnExportQTICmd, nil, "architecture/v2", "--supported-only")
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, file := range reader.File {
		paths = append(paths, file.Name)
	}
	if strings.Contains(strings.Join(paths, " "), "recall-1") || !strings.Contains(strings.Join(paths, " "), "choice-1") {
		t.Fatalf("supported-only package paths = %v", paths)
	}
}

func TestLintChoiceFieldsRejectsInvalidBindings(t *testing.T) {
	options := `[{"id":"yes","text":"Yes"},{"id":"no","text":"No"}]`
	cases := []struct {
		name, interaction, options, expected, scoring, explanation string
	}{
		{"duplicate option id", "single-choice", `[{"id":"yes","text":"Yes"},{"id":"yes","text":"No"}]`, `["yes"]`, "exact-set", ""},
		{"unknown answer id", "single-choice", options, `["missing"]`, "exact-set", ""},
		{"partial credit on single choice", "single-choice", options, `["yes"]`, "partial-credit", ""},
		{"missing explanation prompt", "choice-explanation", options, `["yes"]`, "exact-set", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if issues := lintChoiceFields("assessment.md", "item-1", tc.interaction, tc.options, tc.expected, tc.scoring, tc.explanation); len(issues) == 0 {
				t.Fatal("invalid choice item produced no findings")
			}
		})
	}
}

// TestLearnValidateRejectsBadOptionalValues covers the value half of the contract:
// an unknown grading rule, an unknown provenance and a freeze after the update.
func TestLearnValidateRejectsBadOptionalValues(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"grading", strings.Replace(learnV2LessonOptional, "| exact | material |", "| fuzzy | material |", 1), "grading \"fuzzy\""},
		{"provenance", strings.Replace(learnV2LessonOptional, "| exact | material |", "| exact | synthetic |", 1), "provenance \"synthetic\""},
		{"frozen after update", strings.Replace(learnV2LessonOptional, "| material | 2026-10-01 |", "| material | 2026-10-09 |", 1), "after the document was last updated"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runInTempDir(t)
			learnV2Fixture(t)
			learnV2Lesson(t, tc.body)
			bld, _, err := contextwiki.LoadWiki(sdtWikiDir)
			if err != nil {
				t.Fatal(err)
			}
			issues, _ := learnValidateAll(bld)
			joined := strings.Join(issues, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Errorf("findings do not mention %q:\n%s", tc.want, joined)
			}
		})
	}
}

// TestLearnAnswerExitCodes proves the grader's contract: 0 for a correct answer, 1
// for an incorrect one, 4 for an ungradable item or one not in the corpus.
func TestLearnAnswerExitCodes(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)

	var report learnAnswerReport
	out := execute(t, learnAnswerCmd, nil,
		"--concept", "architecture/v2", "--item", "v-1", "--answer", "Beta.", "--format", "json")
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatalf("answer json: %v", err)
	}
	if report.Grade != learn.GradeCorrect || report.Rule != learn.RuleExact {
		t.Errorf("verdict = %+v", report)
	}
	if report.Expected != "alpha; beta" || report.Rubric != "both" {
		t.Errorf("the verdict must carry the frozen key and rubric: %+v", report)
	}

	// A correct answer leaves the command normally, which is exit 0: the grader
	// only calls exit for a non-zero verdict.
	out = execute(t, learnAnswerCmd, nil,
		"--concept", "architecture/v2", "--item", "v-2", "--answer", "50%")
	if !strings.Contains(string(out), learn.GradeCorrect) {
		t.Errorf("a correct answer must report %q, got:\n%s", learn.GradeCorrect, out)
	}
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, learnAnswerCmd, nil,
			"--concept", "architecture/v2", "--item", "v-1", "--answer", "gamma"))
	})
	shouldExitWithCode(t, 4, func() string {
		return string(execute(t, learnAnswerCmd, nil,
			"--concept", "architecture/v2", "--item", "v-4", "--answer", "a defensible answer"))
	})
	shouldExitWithCode(t, 4, func() string {
		return string(execute(t, learnAnswerCmd, nil,
			"--concept", "architecture/v2", "--item", "v-99", "--answer", "x"))
	})
}

// TestLearnAnswerIsReadOnly proves grading writes no learner state.
func TestLearnAnswerIsReadOnly(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	execute(t, learnAnswerCmd, nil, "--concept", "architecture/v2", "--item", "v-1", "--answer", "alpha")
	if _, err := os.Stat(learn.Path(".")); !os.IsNotExist(err) {
		t.Errorf("grading wrote learner state: %v", err)
	}
}

func TestManualRubricAttemptRetainsParaphraseAndEvaluator(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	response := "The measure describes the proportion of the reporting window that meets the condition."

	var graded string
	shouldExitWithCode(t, 4, func() string {
		graded = string(execute(t, learnAnswerCmd, nil,
			"--concept", "architecture/v2", "--item", "v-4", "--answer", response, "--format", "json"))
		return graded
	})
	var report learnAnswerReport
	if err := json.Unmarshal([]byte(graded), &report); err != nil {
		t.Fatalf("decode manual verdict: %v", err)
	}
	if report.Grade != learn.GradeUngradable || report.Rule != learn.RuleManual || report.Rubric == "" {
		t.Fatalf("manual rubric must not masquerade as deterministic grading: %+v", report)
	}
	// The paraphrase explains the measured portion in relation to the reporting
	// window, matching the rubric. The deterministic grader itself returned ungradable.
	execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "v-4",
		"--grade", "correct", "--response", response)
	attempt := loadRecorded(t).Concepts[0].LastAttempt
	if attempt == nil || attempt.Evaluator != "manual" || attempt.Rule != learn.RuleManual || attempt.Response != response || attempt.Basis != learn.BasisInferred {
		t.Fatalf("manual attempt provenance was not preserved: %+v", attempt)
	}
}

func TestDurableEvidenceRejectsAnAttemptAgainstAnOldKey(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	b := loadV2Bundle(t)
	retrieval, transfer := b.Items[0], b.Items[2]
	meta := learningMetadataForConcept("architecture/v2")
	objectiveHash := learnObjectiveHash(meta.Objectives, retrieval.Objective)
	old := learn.Attempt{Item: retrieval.ID, Type: retrieval.Type, Grade: learn.GradeCorrect,
		KeyHash: "old-key", ClaimHash: retrieval.Hash, ObjectiveHash: objectiveHash}
	current := learn.Attempt{Item: transfer.ID, Type: transfer.Type, Grade: learn.GradeCorrect,
		KeyHash: transfer.KeyDigest, ClaimHash: transfer.Hash, ObjectiveHash: objectiveHash}
	if learnHasDistinctRetrievalAndTransfer("architecture/v2", []learn.Attempt{old}, current) {
		t.Fatal("an attempt bound to an old key must not establish current durable evidence")
	}
	old.KeyHash = retrieval.KeyDigest
	if !learnHasDistinctRetrievalAndTransfer("architecture/v2", []learn.Attempt{old}, current) {
		t.Fatal("a current retrieval/transfer pair on one objective should establish durable evidence")
	}
}

// TestLearnQuizKeyIsOptIn proves the default manifest stays key-free and that
// --with-key is the only way the frozen key enters it.
func TestLearnQuizKeyIsOptIn(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)

	var plain learnQuizManifest
	if err := json.Unmarshal(execute(t, learnQuizCmd, nil, "architecture/v2", "--format", "json"), &plain); err != nil {
		t.Fatalf("quiz json: %v", err)
	}
	if plain.Keyed || len(plain.Concepts) != 1 {
		t.Fatalf("default manifest = %+v", plain)
	}
	for _, it := range plain.Concepts[0].Items {
		if it.Expected != "" || it.Rubric != "" {
			t.Errorf("the default manifest ships a key: %+v", it)
		}
	}

	var keyed learnQuizManifest
	if err := json.Unmarshal(execute(t, learnQuizCmd, nil,
		"architecture/v2", "--with-key", "--format", "json"), &keyed); err != nil {
		t.Fatalf("keyed quiz json: %v", err)
	}
	if !keyed.Keyed || keyed.Concepts[0].Items[0].Expected != "alpha; beta" {
		t.Errorf("--with-key must carry the key: %+v", keyed)
	}
	keyedJSON := string(execute(t, learnQuizCmd, nil,
		"architecture/v2", "--with-key", "--format", "json"))
	for _, want := range []string{"alpha; beta", "both", `"expected"`, `"rubric"`} {
		if !strings.Contains(keyedJSON, want) {
			t.Errorf("--with-key JSON is missing %q:\n%s", want, keyedJSON)
		}
	}
	if got := keyed.Concepts[0].Items[0].Frozen; got != "2026-10-01" {
		t.Errorf("the keyed item must carry its freeze date, got %q", got)
	}
	if err := learnQuizValidate(keyed); err != nil {
		t.Errorf("a keyed manifest must validate: %v", err)
	}
	// A key smuggled into a manifest that claims no key is refused.
	plain.Concepts[0].Items[0].Expected = "alpha; beta"
	if err := learnQuizValidate(plain); err == nil {
		t.Error("a key in a manifest that claims no key must be refused")
	}
}

// TestLearnRecordGradeTransition covers the state machine: the ceiling, the
// reason-coded date, the stored attempt and the explicit-date override.
func TestLearnRecordGradeTransition(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	now := time.Date(2026, 10, 13, 9, 0, 0, 0, time.UTC)
	stubContextNow(t, now)

	// A first correct answer never reaches solid, and schedules independently.
	execute(t, learnRecordCmd, nil,
		"--concept", "architecture/v2", "--item", "v-1", "--grade", "correct", "--hint", "0", "--response", "alpha")
	c := loadRecorded(t).Concepts[0]
	if c.LastAssessed.Understanding != learn.UnderstandingPartial {
		t.Errorf("a first answer must be capped at partial, got %q", c.LastAssessed.Understanding)
	}
	if c.NextReview != "2026-10-20" || c.ScheduleReason != learn.ReasonIndependentSuccess {
		t.Errorf("schedule = %q/%q", c.NextReview, c.ScheduleReason)
	}
	if c.LastAttempt == nil || c.LastAttempt.Grade != learn.GradeCorrect ||
		c.LastAttempt.Item != "v-1" || c.LastAttempt.Hint != 0 {
		t.Errorf("the attempt was not stored: %+v", c.LastAttempt)
	}
	if c.LastAttempt.Response != "alpha" || c.LastAttempt.Evaluator != "deterministic" || c.LastAttempt.Rule != learn.RuleExact {
		t.Errorf("response and grading provenance were not stored: %+v", c.LastAttempt)
	}
	if c.LastAssessed.Basis != learn.BasisInferred || c.LastAttempt.Basis != learn.BasisInferred {
		t.Errorf("an unclaimed basis must stay inferred (the weaker claim), got %+v", c.LastAssessed)
	}
	if c.LastAssessed.At != now.Format(learn.TimeLayout) {
		t.Errorf("the assessment must be stamped, got %q", c.LastAssessed.At)
	}

	// Repeating the same item is more evidence of exposure, not independent mastery.
	execute(t, learnRecordCmd, nil,
		"--concept", "architecture/v2", "--item", "v-1", "--grade", "correct", "--hint", "0")
	c = loadRecorded(t).Concepts[0]
	if c.LastAssessed.Understanding != learn.UnderstandingPartial || c.ScheduleReason != learn.ReasonIndependentSuccess {
		t.Errorf("repeating one item must not create durable evidence: level=%q schedule=%q", c.LastAssessed.Understanding, c.ScheduleReason)
	}

	// A distinct transfer on the same objective completes the evidence pair.
	execute(t, learnRecordCmd, nil,
		"--concept", "architecture/v2", "--item", "v-3", "--grade", "correct", "--hint", "0", "--response", "names the window and the zero days")
	c = loadRecorded(t).Concepts[0]
	if c.LastAssessed.Understanding != learn.UnderstandingSolid {
		t.Errorf("a second demonstration may reach solid, got %q; attempts=%+v", c.LastAssessed.Understanding, c.Attempts)
	}
	if c.NextReview != "2026-11-12" || c.ScheduleReason != learn.ReasonDurableSuccess {
		t.Errorf("durable schedule = %q/%q", c.NextReview, c.ScheduleReason)
	}

	// A correct answer that needed a hint is capped at partial.
	execute(t, learnRecordCmd, nil,
		"--concept", "architecture/v2", "--item", "v-1", "--grade", "correct", "--hint", "2")
	c = loadRecorded(t).Concepts[0]
	if c.LastAssessed.Understanding != learn.UnderstandingPartial || c.HintLevel != 2 {
		t.Errorf("the hint ceiling did not apply: %+v", c.LastAssessed)
	}
	if c.NextReview != "2026-10-16" || c.ScheduleReason != learn.ReasonCorrectButHesitant {
		t.Errorf("hesitant schedule = %q/%q", c.NextReview, c.ScheduleReason)
	}

}

func TestLearnRecordFailureAndExplicitReviewOverride(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	stubContextNow(t, time.Date(2026, 10, 13, 9, 0, 0, 0, time.UTC))
	execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "v-1", "--grade", "incorrect")
	c := loadRecorded(t).Concepts[0]
	if c.LastAssessed.Understanding != learn.UnderstandingWeak || c.NextReview != "2026-10-14" || c.ScheduleReason != learn.ReasonFailure {
		t.Fatalf("failure state = %+v", c)
	}

	// A current retrieval/transfer pair earns a durable interval.
	execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "v-1", "--grade", "correct")
	execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "v-3", "--grade", "correct")
	c = loadRecorded(t).Concepts[0]
	if c.ScheduleReason != learn.ReasonDurableSuccess {
		t.Fatalf("retrieval/transfer evidence should be durable: %q", c.ScheduleReason)
	}

	execute(t, learnRecordCmd, nil,
		"--concept", "architecture/v2", "--item", "v-1", "--grade", "correct", "--next-review", "2026-12-01")
	c = loadRecorded(t).Concepts[0]
	if c.NextReview != "2026-12-01" || c.ScheduleReason != "" {
		t.Errorf("explicit date = %q/%q", c.NextReview, c.ScheduleReason)
	}
}

// TestLearnRecordGradeRefusals proves the guarded inputs: an ungradable answer
// writes nothing, and the conflicting or incomplete calls are refused.
func TestLearnRecordGradeRefusals(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	stubContextNow(t, time.Date(2026, 10, 13, 9, 0, 0, 0, time.UTC))

	shouldExitWithCode(t, 4, func() string {
		return string(execute(t, learnRecordCmd, nil,
			"--concept", "architecture/v2", "--item", "v-4", "--grade", "ungradable"))
	})
	if _, err := os.Stat(learn.Path(".")); !os.IsNotExist(err) {
		t.Fatalf("an ungradable answer must write nothing, got %v", err)
	}

	for _, args := range [][]string{
		{"--concept", "architecture/v2", "--item", "v-1"},
		{"--concept", "architecture/v2", "--grade", "correct"},
		{"--concept", "architecture/v2", "--grade", "mastered", "--item", "v-1"},
		{"--concept", "architecture/v2", "--grade", "correct", "--item", "v-99"},
		{"--concept", "architecture/v2", "--grade", "correct", "--item", "v-1", "--hint", "-1"},
	} {
		shouldExitWithCode(t, 1, func() string {
			return string(execute(t, learnRecordCmd, nil, args...))
		})
	}
	if _, err := os.Stat(learn.Path(".")); !os.IsNotExist(err) {
		t.Errorf("a refused record must leave no state, got %v", err)
	}
}

func TestLearnRecordGradesTrackVerdictAndRefuseContradictions(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	stubContextNow(t, time.Date(2026, 10, 13, 9, 0, 0, 0, time.UTC))

	// An agreeing answer carries the grader's rule and may claim observed provenance.
	execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "v-1",
		"--grade", "correct", "--response", "alpha", "--basis", "observed")
	attempt := loadRecorded(t).Concepts[0].LastAttempt
	if attempt == nil || attempt.Evaluator != "deterministic" || attempt.Rule != learn.RuleExact || attempt.Basis != learn.BasisObserved {
		t.Fatalf("matching answer provenance = %+v", attempt)
	}

	// A contradiction must be rejected before the existing state bytes can change.
	path := learn.Path(".")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "v-1",
			"--grade", "correct", "--response", "gamma"))
	})
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("contradictory call changed state bytes: err=%v", err)
	}

	// No response is a manual judgement even for a deterministic item.
	execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "v-2", "--grade", "correct")
	attempt = loadRecorded(t).Concepts[0].LastAttempt
	if attempt.Evaluator != "manual" || attempt.Rule != learn.RuleManual || attempt.Basis != learn.BasisInferred {
		t.Fatalf("grade without a response must be inferred/manual: %+v", attempt)
	}

	// A response outside the deterministic rule can still be rubric-judged.
	rubricResponse := "The measure describes the reporting window."
	execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "v-4",
		"--grade", "partially_correct", "--response", rubricResponse)
	attempt = loadRecorded(t).Concepts[0].LastAttempt
	if attempt.Evaluator != "manual" || attempt.Rule != learn.RuleManual || attempt.Basis != learn.BasisInferred {
		t.Fatalf("rubric judgement provenance = %+v", attempt)
	}

	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "v-3",
			"--grade", "correct", "--response", "not the required keywords", "--basis", "observed"))
	})
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "v-4",
			"--grade", "correct", "--response", "rubric judgement", "--basis", "observed"))
	})
}

func TestLearnRecordChoiceVerdictAndLearnAnswerHint(t *testing.T) {
	runInTempDir(t)
	learnV2Fixture(t)
	items := `| id | objective | type | prompt | expected | rubric | distractor | claim | interaction | options | scoring |
|---|---|---|---|---|---|---|---|---|---|---|
| choice-1 | 1 | recall | Pick one | ["yes"] | selects yes | no | architecture/v2#c-11111111 | single-choice | [{"id":"yes","text":"Yes"},{"id":"no","text":"No"}] | exact-set |
`
	writeAssessmentFor(t, "architecture/v2", items)
	execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "choice-1",
		"--grade", "correct", "--response", `["yes"]`)
	attempt := loadRecorded(t).Concepts[0].LastAttempt
	if attempt.Evaluator != "deterministic" || attempt.Rule != learn.ScoringExactSet {
		t.Fatalf("matching choice provenance = %+v", attempt)
	}
	path := learn.Path(".")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, learnRecordCmd, nil, "--concept", "architecture/v2", "--item", "choice-1",
			"--grade", "correct", "--response", `["no"]`))
	})
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("contradictory choice call changed state bytes: err=%v", err)
	}

	var output string
	shouldExitWithCode(t, 4, func() string {
		output = string(execute(t, learnAnswerCmd, nil, "--concept", "architecture/v2", "--item", "choice-1", "--answer", `["missing"]`, "--format", "text"))
		return output
	})
	if strings.Contains(output, "Judge it against the rubric") {
		t.Fatalf("a malformed choice answer is not a rubric judgement: %s", output)
	}

	// The fixture's own bank holds the free-text item a rubric decides.
	learnV2Fixture(t)
	shouldExitWithCode(t, 4, func() string {
		output = string(execute(t, learnAnswerCmd, nil, "--concept", "architecture/v2", "--item", "v-4", "--answer", "a paraphrase", "--format", "text"))
		return output
	})
	if !strings.Contains(output, "Judge it against the rubric, then run: sdt learn record --concept architecture/v2 --item v-4 --grade <grade> --response <answer>") {
		t.Fatalf("ungradable answer hint missing: %s", output)
	}
}

// TestLearnStatusSeparatesCoverageAndMastery proves the two facts stay two lines
// and are counted from different sets.
func TestLearnStatusSeparatesCoverageAndMastery(t *testing.T) {
	runInTempDir(t)
	learnWikiFixture(t)
	learnV2Fixture(t)
	now := time.Date(2026, 10, 13, 9, 0, 0, 0, time.UTC)
	stubContextNow(t, now)
	execute(t, learnRecordCmd, nil,
		"--concept", "architecture/v2", "--item", "v-1", "--grade", "partially_correct")
	if err := learn.Save(".", &learn.State{
		Version: learn.Version,
		Concepts: append(loadRecorded(t).Concepts, learn.Concept{
			ID: "backend-auth", Wiki: "backend/auth",
		}),
	}); err != nil {
		t.Fatal(err)
	}

	var report learnStatusReport
	if err := json.Unmarshal(execute(t, learnStatusCmd, nil, "--format", "json"), &report); err != nil {
		t.Fatalf("status json: %v", err)
	}
	if report.Pages != 3 {
		t.Fatalf("pages = %d, want 3", report.Pages)
	}
	if report.Coverage.Assessed != 1 || report.Coverage.Covered != 1 || report.Coverage.Unseen != 1 {
		t.Errorf("coverage = %+v", report.Coverage)
	}
	if report.Mastery.Partial != 1 || report.Mastery.Unknown != 1 || report.Mastery.Solid != 0 {
		t.Errorf("mastery = %+v", report.Mastery)
	}
	out := string(execute(t, learnStatusCmd, nil))
	for _, want := range []string{
		"coverage: 1 assessed, 1 covered, 1 unseen of 3 page(s)",
		"mastery: 0 solid, 1 partial, 0 weak, 1 unknown",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status missing %q, got:\n%s", want, out)
		}
	}
}

// TestLearnResumeCapsNextActions proves the ranking: due first, at most two, each
// with a why, and a blocked prerequisite outranks a new page.
func TestLearnResumeCapsNextActions(t *testing.T) {
	runInTempDir(t)
	learnWikiFixture(t)
	learnV2Fixture(t)
	now := time.Date(2026, 10, 13, 9, 0, 0, 0, time.UTC)
	stubContextNow(t, now)

	st := &learn.State{
		Version: learn.Version,
		Concepts: []learn.Concept{
			{ID: "architecture-v2", Wiki: "architecture/v2",
				LastAssessed: &learn.Assessment{At: "2026-10-01T09:00:00Z",
					Basis: learn.BasisObserved, Understanding: learn.UnderstandingWeak},
				NextReview:     now.AddDate(0, 0, -1).Format(learn.DateLayout),
				ScheduleReason: learn.ReasonFailure},
			{ID: "backend-auth", Wiki: "backend/auth", Prerequisites: []string{"backend-registry"},
				LastAssessed: &learn.Assessment{At: "2026-10-01T09:00:00Z",
					Basis: learn.BasisObserved, Understanding: learn.UnderstandingPartial},
				NextReview: now.AddDate(0, 0, 5).Format(learn.DateLayout)},
		},
	}
	if err := learn.Save(".", st); err != nil {
		t.Fatal(err)
	}

	var report learnResumeReport
	if err := json.Unmarshal(execute(t, learnResumeCmd, nil, "--format", "json"), &report); err != nil {
		t.Fatalf("resume json: %v", err)
	}
	if len(report.Actions) != learnMaxActions {
		t.Fatalf("actions = %+v, want %d", report.Actions, learnMaxActions)
	}
	if report.Actions[0].Concept != "architecture-v2" || report.Actions[0].Action != "review" {
		t.Errorf("the due concept must come first, got %+v", report.Actions[0])
	}
	if !strings.HasPrefix(report.Actions[0].Why, "due ") {
		t.Errorf("the action must say why, got %+v", report.Actions[0])
	}
	if report.Actions[1].Concept != "backend-auth" || report.Actions[1].Action != "revisit" {
		t.Errorf("the weak concept must come second, got %+v", report.Actions[1])
	}

	out := string(execute(t, learnResumeCmd, nil))
	_, actions, found := strings.Cut(out, "next:\n")
	if !found {
		t.Fatalf("resume must print a next block, got:\n%s", out)
	}
	if got := strings.Count("\n"+actions, "\n  "); got != learnMaxActions {
		t.Errorf("resume must print exactly %d action(s), got %d:\n%s", learnMaxActions, got, out)
	}
}

// TestLearnReviewShowsScheduleReason proves the queue explains its date.
func TestLearnReviewShowsScheduleReason(t *testing.T) {
	runInTempDir(t)
	learnWikiFixture(t)
	now := time.Date(2026, 10, 13, 9, 0, 0, 0, time.UTC)
	stubContextNow(t, now)
	if err := learn.Save(".", &learn.State{
		Version: learn.Version,
		Concepts: []learn.Concept{{
			ID: "backend-auth", Wiki: "backend/auth",
			LastAssessed: &learn.Assessment{At: "2026-10-01T09:00:00Z",
				Basis: learn.BasisObserved, Understanding: learn.UnderstandingWeak},
			NextReview:     now.AddDate(0, 0, -1).Format(learn.DateLayout),
			ScheduleReason: learn.ReasonFailure,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	out := string(execute(t, learnReviewCmd, nil))
	if !strings.Contains(out, learn.ReasonFailure) || !strings.Contains(out, "-1d") {
		t.Errorf("review must show the reason and the distance, got:\n%s", out)
	}
}

// TestLearnEvalRunsCases proves the harness: a passing case exits 0, a failing one
// exits 1, and the schedule half is checked when a case asks for it.
func TestLearnEvalRunsCases(t *testing.T) {
	runInTempDir(t)
	dir := filepath.Join(sdtLearningDir, "evals")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	passing := `- name: exact-ok
  rule: exact
  item_type: recall
  expected: "alpha; beta"
  answer: "Beta."
  grade: correct
- name: schedule-ok
  rule: exact
  item_type: recall
  expected: "alpha"
  answer: "lead"
  grade: incorrect
  prior_reason: durable_success
  want_reason: failure
  want_days: 1
`
	if err := os.WriteFile(filepath.Join(dir, "cases.yaml"), []byte(passing), 0o600); err != nil {
		t.Fatal(err)
	}
	out := string(execute(t, learnEvalCmd, nil))
	if !strings.Contains(out, "2 case(s), 0 failed") {
		t.Errorf("a passing set must report zero failures, got:\n%s", out)
	}

	failing := strings.Replace(passing, "grade: correct", "grade: incorrect", 1)
	if err := os.WriteFile(filepath.Join(dir, "cases.yaml"), []byte(failing), 0o600); err != nil {
		t.Fatal(err)
	}
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, learnEvalCmd, nil))
	})
}

// TestLearnEvalWithoutCasesIsHonest proves a project with no eval directory reports
// zero cases rather than a false green.
func TestLearnEvalWithoutCasesIsHonest(t *testing.T) {
	runInTempDir(t)
	out := string(execute(t, learnEvalCmd, nil))
	if !strings.Contains(out, "no eval cases") {
		t.Errorf("an empty harness must say so, got:\n%s", out)
	}
}
