//go:build !wasm

package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/contextteaching"
	"github.com/sandrolain/sdt/internal/materialbrief"
	"github.com/sandrolain/sdt/internal/metacomp"
)

const profileFixture = `schema_version: "1"
id: software-architect
revision: "1"
title: Software architects
prior_knowledge: [software design]
terminology_familiarity: []
register: Direct and technically precise
example_contexts: [product teams]
accessibility_needs: []
`

const briefFixture = `schema_version: "2"
id: software-architect/architecture/four-key-metrics.it
revision: "1"
title: Four key metrics for a delivery decision
profile:
  id: software-architect
  revision: "1"
outcome: Choose a reporting window and explain its effect on a decision.
content_scope: [four metrics and their reporting windows]
forms: [conceptual-explanation]
length:
  min_words: 500
  max_words: 900
sources:
  - kind: claim
    ref: architecture/four-key-metrics#c-1
    version: 6e03516d0162
  - kind: objective
    ref: architecture/four-key-metrics#objective-1
    version: sha256:abc
overrides: []
teaching_examples: []
explanations:
  - claim: architecture/four-key-metrics#c-1
    reason: the window sets the noise.
exercise_data:
  - exercise: window choice
    data: [seven deployments in a week]
    expected: the weekly window
`

func TestMaterialVersionedProfileAndBriefCommands(t *testing.T) {
	root := setupContextProject(t)
	profileOut := string(execute(t, materialProfileCreateCmd, []byte(profileFixture), "software-architect", "1"))
	if !strings.Contains(profileOut, "created recipient profile software-architect@1") {
		t.Fatalf("profile create output = %q", profileOut)
	}
	profilePath := filepath.Join(root, "context", "learning", "profiles", "software-architect", "1.yaml")
	if _, err := os.Stat(profilePath); err != nil {
		t.Fatalf("profile file missing: %v", err)
	}
	profileBefore, err := os.ReadFile(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	shouldExitWithCode(t, 1, func() string {
		_ = execute(t, materialProfileCreateCmd, []byte(strings.Replace(profileFixture, "Software architects", "Changed profile", 1)), "software-architect", "1")
		return ""
	})
	profileAfter, err := os.ReadFile(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(profileBefore, profileAfter) {
		t.Fatal("creating an existing profile revision changed its bytes")
	}
	if out := string(execute(t, materialProfileCheckCmd, nil, "software-architect", "1")); !strings.Contains(out, "valid recipient profile software-architect@1") {
		t.Fatalf("profile check output = %q", out)
	}
	// `check` resolves every claim source against the live page.
	page := "---\nkind: wiki\n---\n\n## Claims\n\n1. {#claim-1} <!-- c-aaaaaaaa --> Four metrics.\n"
	writeLearningDoc(t, "context/wiki/architecture/four-key-metrics.md", page)
	fixture := strings.NewReplacer("#c-1\n    version: 6e03516d0162", "#c-aaaaaaaa\n    version: "+contextteaching.ClaimDigests(documentBody(page))["c-aaaaaaaa"]).Replace(briefFixture)
	briefOut := string(execute(t, materialBriefCreateCmd, []byte(fixture), "software-architect/architecture/four-key-metrics.it", "1"))
	if !strings.Contains(briefOut, "created material brief software-architect/architecture/four-key-metrics.it@1") {
		t.Fatalf("brief create output = %q", briefOut)
	}
	briefPath := filepath.Join(root, "context", "learning", "briefs", "software-architect", "architecture", "four-key-metrics.it", "1.yaml")
	if _, err := os.Stat(briefPath); err != nil {
		t.Fatalf("brief file missing: %v", err)
	}
	if out := string(execute(t, materialBriefCheckCmd, nil, "software-architect/architecture/four-key-metrics.it", "1")); !strings.Contains(out, "valid material brief software-architect/architecture/four-key-metrics.it@1") {
		t.Fatalf("brief check output = %q", out)
	}
}

func TestMaterialBriefBindPreservesReviewCompanion(t *testing.T) {
	f := setupBindFixture(t)
	root := sdtProjectRoot()
	headerLine := f.header
	header, err := parseMaterialHeader(headerLine)
	if err != nil {
		t.Fatal(err)
	}
	guideRel := bindGuide
	guide := filepath.Join(root, filepath.FromSlash(guideRel))
	guideBytes, err := os.ReadFile(guide)
	if err != nil {
		t.Fatal(err)
	}
	doc := metacomp.New(filepath.ToSlash(guideRel), metacomp.Digest(guideBytes))
	doc["material"] = map[string]any{
		"concept": header.Concept, "syllabus": header.Syllabus, "lang": header.Lang,
		"classification": header.Classification,
		"artifacts":      map[string]any{"guide": map[string]any{"claims": headerClaims(header)}},
	}
	doc["review"] = map[string]any{"cycle": map[string]any{"critic": "critic note", "reader": "reader note"}}
	encoded, err := metacomp.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	writeCtxDoc(t, guideRel+metacomp.CompanionSuffix, string(encoded))
	briefID := bindID
	if out := f.bind("1"); !strings.Contains(out, "bound material "+briefID+" to brief revision 1") {
		t.Fatalf("bind output = %q", out)
	}
	updated, _, err := metacomp.ReadTarget(root, filepath.ToSlash(guideRel))
	if err != nil {
		t.Fatal(err)
	}
	material := metadataMap(updated["material"])
	brief := metadataMap(material["brief"])
	if metadataString(brief["id"]) != briefID || metadataString(brief["revision"]) != "1" {
		t.Fatalf("brief binding = %#v", brief)
	}
	review := metadataMap(updated["review"])
	cycle := metadataMap(review["cycle"])
	if metadataString(cycle["critic"]) != "critic note" || metadataString(cycle["reader"]) != "reader note" {
		t.Fatalf("review record changed: %#v", review)
	}
}

const (
	bindID        = "architect/architecture/alpha.it"
	bindGuide     = "context/renders/materials/architect/architecture/alpha.it.md"
	bindDeck      = "context/renders/materials/architect/architecture/alpha.it.slide.md"
	bindCompanion = bindGuide + metacomp.CompanionSuffix
	bindLedger    = "context/renders/materials/architect/architecture/alpha.it.ledger.json"
	bindResetLine = "review verdicts reset: critic and reader must run again"
)

type bindFixture struct {
	t      *testing.T
	header string
	brief  string
}

func setupBindFixture(t *testing.T) bindFixture {
	t.Helper()
	setupContextProject(t)
	writeMaterialPage(t, "architecture/alpha")
	digests := liveDigests(t, "architecture/alpha")
	header := materialHeaderLine("architecture/alpha", [][2]string{{"c-aaaaaaaa", digests["c-aaaaaaaa"]}})
	writeCtxDoc(t, bindGuide, header+"\n\n# Alpha\n")
	brief := strings.NewReplacer(
		"id: software-architect/architecture/four-key-metrics.it", "id: "+bindID,
		"profile:\n  id: software-architect\n  revision: \"1\"\n", "",
		"title: Four key metrics for a delivery decision", "title: Alpha guide",
	).Replace(briefFixture)
	execute(t, materialBriefCreateCmd, []byte(brief), bindID, "1")
	return bindFixture{t: t, header: header, brief: brief}
}

func TestEditedBoundGuideIsReportedLocally(t *testing.T) {
	f := setupBindFixture(t)
	f.bind("1")
	guide := filepath.Join(sdtProjectRoot(), filepath.FromSlash(bindGuide))
	content, err := os.ReadFile(guide)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(guide, append(content, []byte("\nEdited after binding.\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	guideRef, err := resolveMaterialFile("architecture/alpha", "", "it")
	if err != nil || guideRef.MetadataErr == nil {
		t.Fatalf("edited guide resolution = (%+v, %v)", guideRef, err)
	}
	cause := projectRelativeText(guideRef.MetadataErr.Error())
	if strings.Contains(cause, sdtProjectRoot()) {
		t.Fatalf("cause carries a local path: %q", cause)
	}
	problem := materialMetadataProblem(guideRef)
	if problem == nil || !strings.Contains(problem.Error(), cause) || !strings.Contains(problem.Error(), "run sdt material brief bind") {
		t.Fatalf("metadata problem = %v", problem)
	}
	row, ok := materialStatusRowFor(guideRef, filepath.Join(sdtProjectRoot(), "context/renders/materials"), "architecture/alpha", "", "it", nil, nil, nil)
	if !ok || row.Freshness != renderStale || row.Review != taskFileStatusPending || !strings.Contains(row.CurrencyDetail, cause) || row.Detail != cause {
		t.Fatalf("status row = (%+v, %t)", row, ok)
	}
	if got := packageMaterialReadinessReason(row); !strings.Contains(got, cause) {
		t.Fatalf("readiness reason %q omits cause %q", got, cause)
	}
	if err := setMaterialArtifactPrivacy(bindID, materialArtifactGuide, "none", ""); err == nil || !strings.Contains(err.Error(), "run sdt material brief bind") {
		t.Fatalf("privacy error = %v", err)
	}
	companionBefore := bindRead(t, bindCompanion)
	if materialMetadataProblem(guideRef) == nil {
		t.Fatal("review accepted invalid metadata")
	}
	if !bytes.Equal(companionBefore, bindRead(t, bindCompanion)) {
		t.Fatal("companion changed after refused review")
	}
	writeMaterialPage(t, "architecture/beta")
	secondHeader := materialHeaderLine("architecture/beta", [][2]string{{"c-aaaaaaaa", liveDigests(t, "architecture/beta")["c-aaaaaaaa"]}})
	secondPath := "context/renders/materials/architect/architecture/beta.it.md"
	writeCtxDoc(t, secondPath, secondHeader+"\n\n# Alpha copy\n")
	secondRef, err := resolveMaterialFile("architecture/beta", "", "it")
	if err != nil || secondRef.MetadataErr != nil {
		t.Fatalf("second guide resolution = (%+v, %v)", secondRef, err)
	}
	learned, err := learnMaterialOf("architecture/alpha")
	if err != nil || learned == nil {
		t.Fatalf("learnMaterialOf = (%+v, %v)", learned, err)
	}
}

func (f bindFixture) bind(revision string) string {
	f.t.Helper()
	return string(execute(f.t, materialBriefBindCmd, nil, bindID, revision))
}

func bindRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (f bindFixture) metadata() metacomp.Document {
	f.t.Helper()
	first, _, _ := strings.Cut(string(bindRead(f.t, bindGuide)), "\n")
	header, err := parseMaterialHeader(first)
	if err != nil {
		f.t.Fatal(err)
	}
	doc, found, err := readMaterialMetadata(bindGuide, header)
	if !found || err != nil {
		f.t.Fatalf("metadata found=%t err=%v", found, err)
	}
	return doc
}

func bindCycle(doc metacomp.Document) map[string]any {
	return metadataMap(metadataMap(doc["review"])["cycle"])
}

func (f bindFixture) recordReviews() {
	f.t.Helper()
	for _, role := range []string{materialRoleCritic, materialRoleReader} {
		execute(f.t, materialReviewCmd, nil, "architecture/alpha", "--role", role, "--verdict", role+" passed", "--by", "reviewer", "--model", "model")
	}
	cycle := bindCycle(f.metadata())
	for _, role := range []string{materialRoleCritic, materialRoleReader} {
		if cycle[role] != role+" passed" || cycle[role+"_by"] != "reviewer" || cycle[role+"_model"] != "model" || metadataString(cycle[role+"_at"]) == "" {
			f.t.Fatalf("missing recorded review: %#v", cycle)
		}
	}
}

func assertBindPending(t *testing.T, doc metacomp.Document) {
	t.Helper()
	cycle := bindCycle(doc)
	for _, role := range []string{materialRoleCritic, materialRoleReader} {
		if cycle[role] != materialReviewPending {
			t.Fatalf("pending review missing: %#v", cycle)
		}
		for _, suffix := range []string{"_by", "_model", "_at"} {
			if _, ok := cycle[role+suffix]; ok {
				t.Fatalf("retained review provenance: %#v", cycle)
			}
		}
	}
	if _, ok := cycle["critic_override"]; ok {
		t.Fatalf("retained override: %#v", cycle)
	}
}

func (f bindFixture) assertReset(revision string) metacomp.Document {
	f.t.Helper()
	if out := f.bind(revision); !strings.Contains(out, bindResetLine) {
		f.t.Fatalf("missing reset: %q", out)
	}
	doc := f.metadata()
	assertBindPending(f.t, doc)
	return doc
}

func TestMaterialBriefBindCreatesCompanion(t *testing.T) {
	f := setupBindFixture(t)
	if out := f.bind("1"); !strings.Contains(out, "created") || !strings.Contains(out, "bound material "+bindID+" to brief revision 1") {
		t.Fatalf("bind output = %q", out)
	}
	assertBindPending(t, f.metadata())
}

func TestMaterialBriefBindCreatesCompanionWithDeck(t *testing.T) {
	f := setupBindFixture(t)
	writeCtxDoc(t, bindDeck, f.header+"\n# Slide\n")
	if out := f.bind("1"); !strings.Contains(out, "created") {
		t.Fatalf("bind output = %q", out)
	}
	doc := f.metadata()
	assertBindPending(t, doc)
	if digest, ok := relatedDeckDigest(doc); !ok || digest != metacomp.Digest(bindRead(t, bindDeck)) {
		t.Fatal("deck digest missing")
	}
}

func TestMaterialBriefBindUnchanged(t *testing.T) {
	f := setupBindFixture(t)
	f.bind("1")
	f.recordReviews()
	before := bindRead(t, bindCompanion)
	if out := f.bind("1"); strings.Contains(out, bindResetLine) {
		t.Fatalf("unexpected reset: %s", out)
	}
	if !bytes.Equal(before, bindRead(t, bindCompanion)) {
		t.Fatal("unchanged bind modified companion")
	}
}

func (f bindFixture) editGuide() {
	f.t.Helper()
	header := materialHeaderLine("architecture/alpha", [][2]string{{"c-aaaaaaaa", "bbbbbbbbbbbb"}})
	writeCtxDoc(f.t, bindGuide, header+"\n# Updated guide\n")
}

func TestMaterialBriefBindGuideEdit(t *testing.T) {
	f := setupBindFixture(t)
	f.bind("1")
	f.recordReviews()
	execute(t, materialPrivacySetCmd, nil, bindID, "guide", "real", "--basis", "public examples")
	doc := f.metadata()
	bindCycle(doc)["critic_override"] = map[string]any{"reason": "accepted"}
	doc["future"] = "keep"
	encoded, err := metacomp.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	writeCtxDoc(t, bindCompanion, string(encoded))
	f.editGuide()
	updated := f.assertReset("1")
	guide := metadataMap(metadataMap(metadataMap(updated["material"])["artifacts"])["guide"])
	if !metadataClaimsMatch(guide["claims"], map[string]string{"c-aaaaaaaa": "bbbbbbbbbbbb"}) || metadataMap(updated["target"])["sha256"] != metacomp.Digest(bindRead(t, bindGuide)) {
		t.Fatal("guide digest or claims not refreshed")
	}
	if guide["privacy"] != "real" || metadataMap(guide["privacy_clearance"])["basis"] != "public examples" || updated["future"] != "keep" {
		t.Fatalf("metadata lost: %#v", updated)
	}
}

func TestMaterialBriefBindDeckTransitions(t *testing.T) {
	for _, name := range []string{"added", "changed", "removed"} {
		t.Run(name, func(t *testing.T) {
			f := setupBindFixture(t)
			if name != "added" {
				writeCtxDoc(t, bindDeck, f.header+"\n# Original deck\n")
			}
			f.bind("1")
			f.recordReviews()
			if name == "removed" {
				if err := os.Remove(bindDeck); err != nil {
					t.Fatal(err)
				}
			} else {
				writeCtxDoc(t, bindDeck, f.header+"\n# "+name+"\n")
			}
			doc := f.assertReset("1")
			digest, present := relatedDeckDigest(doc)
			if name == "removed" {
				if present || metadataMap(metadataMap(doc["material"])["artifacts"])[materialArtifactDeck] != nil {
					t.Fatal("removed deck retained")
				}
			} else if !present || digest != metacomp.Digest(bindRead(t, bindDeck)) {
				t.Fatal("deck digest not refreshed")
			}
		})
	}
}

func TestMaterialBriefBindNewRevision(t *testing.T) {
	f := setupBindFixture(t)
	f.bind("1")
	f.recordReviews()
	execute(t, materialBriefCreateCmd, []byte(strings.Replace(f.brief, "revision: \"1\"", "revision: \"2\"", 1)), bindID, "2")
	doc := f.assertReset("2")
	if metadataMap(metadataMap(doc["material"])["brief"])["revision"] != "2" {
		t.Fatal("brief revision not refreshed")
	}
}

func (f bindFixture) assertRefused() {
	f.t.Helper()
	before := bindRead(f.t, bindCompanion)
	shouldExitWithCode(f.t, 1, func() string { return f.bind("1") })
	if !bytes.Equal(before, bindRead(f.t, bindCompanion)) {
		f.t.Fatal("refused bind modified companion")
	}
}

func TestMaterialBriefBindRefusesOtherConceptDeck(t *testing.T) {
	f := setupBindFixture(t)
	f.bind("1")
	writeCtxDoc(t, bindDeck, strings.Replace(f.header, "architecture/alpha", "architecture/other", 1)+"\n# Deck\n")
	f.assertRefused()
}

func TestMaterialBriefBindRefusesEscapingCompanion(t *testing.T) {
	f := setupBindFixture(t)
	f.bind("1")
	outside := filepath.Join(t.TempDir(), "outside.meta.yaml")
	before := bindRead(t, bindCompanion)
	writeCtxDoc(t, outside, string(before))
	if err := os.Remove(bindCompanion); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, bindCompanion); err != nil {
		t.Fatal(err)
	}
	f.assertRefused()
	if target, err := os.Readlink(bindCompanion); err != nil || target != outside {
		t.Fatalf("symlink changed: %q %v", target, err)
	}
	if !bytes.Equal(before, bindRead(t, outside)) {
		t.Fatal("outside file changed")
	}
}

func TestMaterialBriefBindRefusesOtherTarget(t *testing.T) {
	f := setupBindFixture(t)
	f.bind("1")
	doc := f.metadata()
	metadataMap(doc["target"])["path"] = "context/other.md"
	writeCtxDoc(t, "context/other.md", string(bindRead(t, bindGuide)))
	encoded, err := metacomp.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	writeCtxDoc(t, bindCompanion, string(encoded))
	f.assertRefused()
}

func TestMaterialBriefBindMigratedLedger(t *testing.T) {
	f := setupBindFixture(t)
	header, err := parseMaterialHeader(f.header)
	if err != nil {
		t.Fatal(err)
	}
	legacy := fmt.Sprintf(`{"concept":"architecture/alpha","syllabus":"syllabi/architect","lang":"it","files":["alpha.it.md"],"claims":[{"id":"c-aaaaaaaa","digest":%q}],"cycle":{"critic":"passed","reader":"passed"}}`, header.Claims["c-aaaaaaaa"])
	writeCtxDoc(t, bindLedger, legacy)
	execute(t, contextMetadataMigrateCmd, nil, "--apply")
	f.bind("1")
	f.recordReviews()
	f.editGuide()
	f.assertReset("1")
	if out := string(execute(t, contextMetadataMigrateCmd, nil)); !strings.Contains(out, "already valid") {
		t.Fatalf("migration output: %q", out)
	}
	if string(bindRead(t, bindLedger)) != legacy {
		t.Fatal("legacy ledger changed")
	}
}

func TestMaterialBriefBindRefusesLegacyOnly(t *testing.T) {
	setupBindFixture(t)
	root := sdtProjectRoot()
	guideRel := bindGuide
	writeCtxDoc(t, bindLedger, "{}\n")
	briefID := bindID
	if _, _, err := bindMaterialBrief(briefID, "1"); err == nil || !strings.Contains(err.Error(), "sdt context metadata migrate") {
		t.Fatalf("legacy-only bind error = %v", err)
	}
	if _, err := os.Stat(materialMetadataPathOf(filepath.Join(root, filepath.FromSlash(guideRel)))); !os.IsNotExist(err) {
		t.Fatalf("bind wrote companion despite legacy refusal: %v", err)
	}
}

func refreshFixture(deckOld, deckFresh any) (metacomp.Document, metacomp.Document) {
	old := metacomp.Document{"target": map[string]any{"path": "guide.md", "sha256": "same"}, "material": map[string]any{
		"artifacts": map[string]any{"guide": map[string]any{"claims": []any{}}, "deck": map[string]any{"claims": []any{}}},
		"brief":     map[string]any{"id": "m", "revision": "1"},
	}, "related_artifacts": []any{}}
	fresh := metacomp.Document{"target": map[string]any{"path": "guide.md", "sha256": "same"}, "material": map[string]any{
		"concept": "c", "syllabus": "s", "lang": "it", "classification": "x",
		"artifacts": map[string]any{"guide": map[string]any{"claims": []any{}}, "deck": map[string]any{"claims": []any{}}},
		"brief":     map[string]any{"id": "m", "revision": "1"},
	}, "related_artifacts": []any{}}
	if deckOld != nil {
		old["related_artifacts"] = []any{map[string]any{"role": "slide_deck", "sha256": deckOld}}
	}
	if deckFresh != nil {
		fresh["related_artifacts"] = []any{map[string]any{"role": "slide_deck", "sha256": deckFresh}}
	}
	return old, fresh
}

func TestRefreshBoundMaterialDeckDigestResetsReview(t *testing.T) {
	for _, tc := range []struct {
		name       string
		old, fresh any
	}{
		{"added", nil, "a"}, {"changed", "a", "b"}, {"removed", "a", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old, fresh := refreshFixture(tc.old, tc.fresh)
			old["review"] = map[string]any{"cycle": map[string]any{"critic": "done", "reader": "done"}}
			reset, err := refreshBoundMaterial(old, fresh, tc.fresh != nil, "m", "1")
			if err != nil || !reset {
				t.Fatalf("reset=%t err=%v", reset, err)
			}
		})
	}
}

func TestRefreshBoundMaterialMissingExtensionDoesNotMutate(t *testing.T) {
	doc := metacomp.Document{"keep": "value"}
	before, _ := metacomp.Encode(doc)
	_, fresh := refreshFixture(nil, nil)
	if _, err := refreshBoundMaterial(doc, fresh, false, "m", "1"); err == nil || err.Error() != "material m companion has no material extension" {
		t.Fatalf("error=%v", err)
	}
	after, _ := metacomp.Encode(doc)
	if !bytes.Equal(before, after) {
		t.Fatal("refused refresh changed companion")
	}
}

const exerciseBriefFixture = `schema_version: "2"
id: architect/alpha.it
revision: "3"
title: Alpha guide
outcome: Classify an activity.
content_scope:
  - "claim c-aaaaaaaa: the first claim"
forms: [conceptual-explanation]
length:
  min_words: 100
  max_words: 300
sources:
  - kind: claim
    ref: architecture/alpha#c-aaaaaaaa
    version: 6e03516d0162
  - kind: mechanism
    ref: architecture/alpha#c-aaaaaaaa
    version: 111111111111
  - kind: case
    ref: cases/alpha#times
    version: 222222222222
overrides: []
teaching_examples: []
explanations:
  - claim: architecture/alpha#c-aaaaaaaa
    reason: because of the mechanism.
exercise_data:
  - exercise: delivery times
    source: cases/alpha#times
    data:
      - building it costs about 40.000 euros a year
    expected: generic subdomain
`

func TestMaterialBriefExerciseCheckReadsTheGuideSection(t *testing.T) {
	setupContextProject(t)
	execute(t, materialBriefCreateCmd, []byte(exerciseBriefFixture), "architect/alpha.it", "3")
	guideRel := "context/renders/materials/architect/alpha.it.md"

	writeCtxDoc(t, guideRel, "# Alpha\n\n## Esercizio\n\nBuilding it costs 40.000 euros a year. Classify it.\n\n## Soluzione\n\nGeneric subdomain.\n")
	out := string(execute(t, materialBriefExerciseCheckCmd, nil, "architect/alpha.it", "3"))
	if !strings.Contains(out, "rests on the data of brief 3") {
		t.Fatalf("a faithful exercise must pass, got %q", out)
	}

	// The answer is in the exercise and a number the brief never recorded appears: both are findings.
	writeCtxDoc(t, guideRel, "# Alpha\n\n## Esercizio\n\nBuilding it costs 90.000 euros a year, so it is a generic subdomain.\n\n## Soluzione\n\nGeneric subdomain.\n")
	shouldExitWithCode(t, 1, func() string {
		_ = execute(t, materialBriefExerciseCheckCmd, nil, "architect/alpha.it", "3")
		return ""
	})
}

func TestBindExerciseDataAndSectionCombinations(t *testing.T) {
	for _, tt := range []struct {
		name, data, section string
		wantError           string
	}{
		{"data with section", "present", "present", ""},
		{"data without section", "present", "absent", ""},
		{"no data without section", "absent", "absent", ""},
		{"no data with section", "absent", "present", "brief carries no exercise data for it"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := setupBindFixture(t)
			f.bind("1")
			revision := "1"
			if tt.data == "absent" {
				revision = "2"
				noData := strings.Replace(f.brief[:strings.Index(f.brief, "exercise_data:")], `revision: "1"`, `revision: "2"`, 1)
				execute(t, materialBriefCreateCmd, []byte(noData), bindID, revision)
			}
			guide := f.header + "\n\n# Alpha\n"
			if tt.section == "present" {
				guide += "\n## Esercizio\n\nChoose a reporting window.\n"
			}
			writeCtxDoc(t, bindGuide, guide)
			before := []byte(nil)
			if tt.name == "no data with section" {
				before = bindRead(t, bindCompanion)
			}
			_, _, err := bindMaterialBrief(bindID, revision)
			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("bind refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("bind error = %v, want %q", err, tt.wantError)
			}
			if !bytes.Equal(before, bindRead(t, bindCompanion)) {
				t.Fatal("refused bind changed companion bytes")
			}
		})
	}
}

func TestMaterialBriefExerciseCheckReportsMissingData(t *testing.T) {
	setupContextProject(t)
	noData := strings.TrimSuffix(exerciseBriefFixture, "exercise_data:\n  - exercise: delivery times\n    source: cases/alpha#times\n    data:\n      - building it costs about 40.000 euros a year\n    expected: generic subdomain\n")
	execute(t, materialBriefCreateCmd, []byte(noData), "architect/alpha.it", "3")
	writeCtxDoc(t, "context/renders/materials/architect/alpha.it.md", "# Alpha\n\n## Esercizio\n\nClassify this activity.\n")
	findings, err := materialExerciseFindings("architect/alpha.it", "3", materialbrief.ExerciseSection)
	if err != nil || len(findings) != 1 || findings[0] != "the brief carries no exercise data for it" {
		t.Fatalf("exercise-check findings = (%v, %v)", findings, err)
	}
	shouldExitWithCode(t, 1, func() string {
		_ = execute(t, materialBriefExerciseCheckCmd, nil, "architect/alpha.it", "3")
		return ""
	})
}

// TestMaterialExerciseBlock: delivery refuses a guide whose exercise holds the
// expected answer or a figure the brief's data does not give.
func TestMaterialExerciseBlock(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) materialFile {
		p := filepath.Join(dir, "guide.md")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return materialFile{Path: p}
	}
	brief := materialbrief.Brief{Revision: "3", ExerciseData: []materialbrief.ExerciseData{{
		Exercise: "costi", Data: []string{"costruirlo costa 40.000 euro l'anno"}, Expected: "subdominio generico",
	}}}
	clean := write("## Esercizio\n\nSe costruirlo costa 40.000 euro l'anno, che tipo di subdominio è?\n")
	if got := materialExerciseBlock(brief, clean); got != "" {
		t.Fatalf("an exercise on the brief data must pass, got %q", got)
	}
	leak := write("## Esercizio\n\nCostruirlo costa 40.000 euro: è un subdominio generico?\n")
	if got := materialExerciseBlock(brief, leak); !strings.Contains(got, "exercise goes beyond the brief data") {
		t.Fatalf("the expected answer in the prompt must block, got %q", got)
	}
	invented := write("## Esercizio\n\nCostruirlo costa 55.000 euro l'anno: che tipo è?\n")
	if got := materialExerciseBlock(brief, invented); got == "" {
		t.Fatal("a figure outside the data must block")
	}
	if got := materialExerciseBlock(brief, write("## Altro\n\ntesto\n")); !strings.Contains(got, "no Esercizio section") {
		t.Fatalf("a guide with no exercise section must block, got %q", got)
	}
}

func TestWikiRenderCheckEditedBoundGuide(t *testing.T) {
	f := setupBindFixture(t)
	writeCtxDoc(t, bindGuide, f.header+"\n\n"+materialBody())
	f.bind("1")
	execute(t, contextWikiRenderCmd, nil, "--check")
	writeCtxDoc(t, bindGuide, f.header+"\n\n"+materialBody()+"\nEdited.\n")

	var output []byte
	shouldExitWithCode(t, 1, func() string {
		output = execute(t, contextWikiRenderCmd, nil, "--check", "--format", "json")
		return string(output)
	})
	rows := renderRows(t, output)
	if len(rows) != 1 || rows[0].Path != bindGuide || rows[0].Status != renderStale ||
		!strings.Contains(rows[0].Detail, "sdt material brief bind") {
		t.Fatalf("edited guide should name bind: %+v", rows)
	}
	if err := os.Remove(bindCompanion); err != nil {
		t.Fatal(err)
	}
	execute(t, contextWikiRenderCmd, nil, "--check")
	if row := materialStatus(t); row.Status != renderFresh {
		t.Fatalf("guide without companion should remain fresh: %+v", row)
	}
}

func TestMaterialReviewRefusesEditedBoundGuide(t *testing.T) {
	f := setupBindFixture(t)
	f.bind("1")
	writeCtxDoc(t, bindGuide, f.header+"\n\nEdited.\n")
	before := bindRead(t, bindCompanion)
	logs := captureLogs(t)
	previousErr := rootCmd.ErrOrStderr()
	rootCmd.SetErr(logs)
	t.Cleanup(func() { rootCmd.SetErr(previousErr) })
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, materialReviewCmd, nil, "architecture/alpha", "--verdict", "pronta"))
	})
	if !strings.Contains(logs.String(), "sdt material brief bind") {
		t.Fatalf("review refusal should name bind: %s", logs)
	}
	if !strings.Contains(logs.String(), "sha256 mismatch") {
		t.Fatalf("review refusal should name the cause: %s", logs)
	}
	if !bytes.Equal(before, bindRead(t, bindCompanion)) {
		t.Fatal("refused review changed companion")
	}
}

func TestMaterialReviewWithoutCompanionOrLedgerNamesBind(t *testing.T) {
	setupBindFixture(t)
	logs := captureLogs(t)
	previousErr := rootCmd.ErrOrStderr()
	rootCmd.SetErr(logs)
	t.Cleanup(func() { rootCmd.SetErr(previousErr) })
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, materialReviewCmd, nil, "architecture/alpha", "--verdict", "pronta"))
	})
	if !strings.Contains(logs.String(), "sdt material brief bind") {
		t.Fatalf("review refusal should name bind: %s", logs)
	}
}
