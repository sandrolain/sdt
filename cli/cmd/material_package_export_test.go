//go:build !wasm

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/materialpackage"
	"github.com/sandrolain/sdt/internal/metacomp"
)

func TestPackageLinkedAssetsCopiesAndRewritesRelativeAsset(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "context/assets"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "context/assets/chart.svg"), []byte("<svg/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	assetMetadata := metacomp.New("context/assets/chart.svg", metacomp.Digest([]byte("<svg/>")))
	assetMetadata["privacy"] = materialpackage.PrivacyNone
	assetMetadataBytes, err := metacomp.Encode(assetMetadata)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "context/assets/chart.svg.meta.yaml"), assetMetadataBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	var artifacts []materialpackage.InputArtifact
	data, err := packageLinkedAssets(root, "context/learning/lesson.md", "courses/lessons/lesson.md", []byte("![chart](../assets/chart.svg)"), map[string]string{}, map[string]bool{}, &artifacts)
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts) != 1 || artifacts[0].Type != "asset" || string(artifacts[0].Data) != "<svg/>" {
		t.Fatalf("unexpected asset artifacts: %#v", artifacts)
	}
	if strings.Contains(string(data), "../assets/chart.svg") || !strings.Contains(string(data), "../../assets/") {
		t.Fatalf("asset link was not rewritten relative to its exported document: %s", data)
	}
}

func TestPackageLinkedAssetsRejectsMissingAndPrivateAssets(t *testing.T) {
	root := t.TempDir()
	for _, link := range []string{"missing.png", "context/.refs/source.png", "/tmp/private.png"} {
		t.Run(link, func(t *testing.T) {
			_, err := packageLinkedAssets(root, "context/learning/lesson.md", "courses/lessons/lesson.md", []byte("![image]("+link+")"), map[string]string{}, map[string]bool{}, &[]materialpackage.InputArtifact{})
			if err == nil {
				t.Fatalf("expected unsafe or missing asset %q to fail", link)
			}
		})
	}
	_, err := packageLinkedAssets(root, "context/learning/lesson.md", "courses/lessons/lesson.md", []byte("![](missing.png)"), map[string]string{}, map[string]bool{}, &[]materialpackage.InputArtifact{})
	if err == nil || !strings.Contains(err.Error(), "accessible description") {
		t.Fatalf("image without an accessible description should be refused, got %v", err)
	}
}

func TestRelativeMaterialPath(t *testing.T) {
	root := t.TempDir()
	writer := &syllabusPackageWriter{root: root}
	inside, err := writer.relativeMaterialPath(filepath.Join(root, "context", "learning", "guide.md"))
	if err != nil || inside != "context/learning/guide.md" {
		t.Fatalf("inside path = %q, %v", inside, err)
	}
	if _, err := writer.relativeMaterialPath(filepath.Join(root, "..", "outside.md")); err == nil {
		t.Fatal("expected outside path to be refused")
	}
}

func TestPackageMarkdownRemovesSourceSpanAuthoringLine(t *testing.T) {
	data := []byte("---\nkind: lesson\ntitle: Example\nsummary: Portable\nproject: private\n---\n\nBody text.\n\n`source_span`: refs/converted/source.md@abc:1-2\n- case: `cases/ch01#first`\n")
	got, err := packageMarkdown(data, "lesson", []string{"title", "summary"}, "", nil, "courses/lessons/example.md", map[string]packageMember{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "refs/") || strings.Contains(string(got), "cases/") || strings.Contains(string(got), "source_span") || strings.Contains(string(got), "project:") {
		t.Fatalf("package retained private or authoring content: %s", got)
	}
}

func TestPackageMaterialDiagramsRenderWithPinnedPele(t *testing.T) {
	root := projectRoot(t)
	if _, err := os.Stat(filepath.Join(root, "web", "node_modules", "pele", "package.json")); err != nil {
		t.Skipf("pinned Pele is not installed: %v", err)
	}
	if _, err := findMaterialDiagramRuntime(); err != nil {
		t.Skip(err)
	}
	source := []byte("A simple flow:\n\n```mermaid\nflowchart LR\n A --> B\n```\n")
	got, artifacts, err := packageMaterialDiagrams(root, "course/topic.it", "materials/topic.it.md", source, map[string]string{"source": "v1"})
	if err != nil {
		t.Fatalf("render Mermaid: %v", err)
	}
	if strings.Contains(string(got), "```mermaid") || !strings.Contains(string(got), "![A simple flow](../assets/diagrams/course/topic.it/diagram-1.svg)") {
		t.Fatalf("rendered Markdown does not reference the accessible SVG: %s", got)
	}
	if len(artifacts) != 1 || artifacts[0].Type != "diagram-svg" || !strings.Contains(string(artifacts[0].Data), "<svg") {
		t.Fatalf("unexpected rendered artifacts: %#v", artifacts)
	}
	for i := range artifacts {
		artifacts[i].Privacy = materialpackage.PrivacyNone
	}
	items := append([]materialpackage.InputArtifact{{ID: "material:course/topic.it", Type: "guide", Privacy: materialpackage.PrivacyNone, Path: "materials/topic.it.md", Data: got}}, artifacts...)
	archive, err := materialpackage.Build(packageTargetPersonal, items, nil, "# Course\n", time.Now())
	if err != nil {
		t.Fatalf("build disconnected diagram package: %v", err)
	}
	manifest, err := materialpackage.Validate(archive)
	if err != nil {
		t.Fatalf("validate disconnected diagram package: %v", err)
	}
	if len(manifest.Artifacts) != 2 {
		t.Fatalf("manifest does not bind the guide and rendered SVG: %#v", manifest.Artifacts)
	}
}

func TestPackageMaterialDiagramsRejectsMissingCaptionAndMalformedSource(t *testing.T) {
	root := projectRoot(t)
	noCaption := []byte("```mermaid\nflowchart LR\n A --> B\n```\n")
	if _, _, err := packageMaterialDiagrams(root, "course/topic.it", "materials/topic.it.md", noCaption, nil); err == nil || !strings.Contains(err.Error(), "accessible caption") {
		t.Fatalf("diagram without caption should be rejected: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "web", "node_modules", "pele", "package.json")); err != nil {
		t.Skipf("pinned Pele is not installed: %v", err)
	}
	if _, err := findMaterialDiagramRuntime(); err != nil {
		t.Skip(err)
	}
	malformed := []byte("A broken flow:\n\n```mermaid\nthis is not a diagram\n```\n")
	if _, _, err := packageMaterialDiagrams(root, "course/topic.it", "materials/topic.it.md", malformed, nil); err == nil || !strings.Contains(err.Error(), "failed to parse/render") {
		t.Fatalf("malformed Mermaid source should not be accepted as rendered: %v", err)
	}
}

func TestMaterialDiagramRuntimeReportsMissingRuntime(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := findMaterialDiagramRuntime(); err == nil || !strings.Contains(err.Error(), "rendering skipped") {
		t.Fatalf("missing runtime should be an explicit skipped result, got %v", err)
	}
}

func TestBuildSyllabusPackageRequiresClearedTarget(t *testing.T) {
	for target, want := range map[string]string{"": "--target is required", "public": "not cleared"} {
		t.Run(target, func(t *testing.T) {
			_, _, err := buildSyllabusPackage("syllabi/example", target, false, nil)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("target %q should be refused with %q, got %v", target, want, err)
			}
		})
	}
}

func TestPackageExcludesMaterialWithoutBoundBrief(t *testing.T) {
	writer := &syllabusPackageWriter{root: t.TempDir()}
	if writer.resolveMaterialBrief(materialFile{}, "course/topic.it") {
		t.Fatal("material without an exact brief binding must not enter the package")
	}
	if len(writer.exclusions) != 2 || writer.exclusions[0].ID != "material:course/topic.it" || writer.exclusions[1].ID != "brief:course/topic.it" {
		t.Fatalf("missing brief should report both the material and its missing binding: %#v", writer.exclusions)
	}
}

func TestPackageMaterialReadinessNamesBlockingDimensions(t *testing.T) {
	base := materialStatusRow{
		Freshness: renderFresh, Review: materialReviewRecorded,
		Classification: packageTargetPersonal, Deck: renderStale,
	}
	if reason := packageMaterialReadinessReason(base); reason != "" {
		t.Fatalf("guide-only export must ignore an unavailable deck: %s", reason)
	}
	base.Freshness = "stale"
	base.Review = "pending"
	base.Classification = "external"
	got := packageMaterialReadinessReason(base)
	for _, want := range []string{"freshness stale", "review pending", "classification external"} {
		if !strings.Contains(got, want) {
			t.Errorf("readiness reason %q is missing from %q", want, got)
		}
	}
}

func TestPackageDeckIsOptionalButStaleDeckIsReported(t *testing.T) {
	root := t.TempDir()
	writer := &syllabusPackageWriter{root: root}
	ref := materialFile{Path: filepath.Join(root, "guide.md"), Header: materialHeader{Lang: "it"}}
	if err := writer.addDeck(ref, "course/topic.it", materialStatusRow{Deck: renderFresh}); err != nil {
		t.Fatalf("an absent unplanned deck should not block a guide: %v", err)
	}
	if len(writer.exclusions) != 0 {
		t.Fatalf("absent deck should not add a blocking exclusion: %#v", writer.exclusions)
	}
	if err := os.WriteFile(strings.TrimSuffix(ref.Path, sdtMarkdownExt)+".slide"+sdtMarkdownExt, []byte("deck"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writer.addDeck(ref, "course/topic.it", materialStatusRow{Deck: renderStale}); err != nil {
		t.Fatal(err)
	}
	if len(writer.exclusions) != 1 || writer.exclusions[0].ID != "deck:course/topic.it" {
		t.Fatalf("stale deck should have a specific exclusion: %#v", writer.exclusions)
	}
}

func TestReadSyllabusMembersNamesDanglingLesson(t *testing.T) {
	setupContextProject(t)
	writeCourseConcept(t, "architecture/alpha")
	writeCourseLevel(t, learnCourseTheme, "themes/first", []string{"architecture/alpha", "architecture/missing"})
	writeCourseLevel(t, learnCourseSyllabus, "syllabi/architect", []string{"themes/first"})
	_, _, _, err := readSyllabusMembers("syllabi/architect", loadLearnWiki(rootCmd))
	if err == nil || !strings.Contains(err.Error(), "architecture/missing") {
		t.Fatalf("dangling lesson should be named: %v", err)
	}
}

func setupPackageExportFixture(t *testing.T) bindFixture {
	t.Helper()
	f := setupBindFixture(t)
	writeCourseConcept(t, "architecture/alpha")
	theme := writeCourseLevel(t, learnCourseTheme, "themes/first", []string{"architecture/alpha"})
	syllabus := writeCourseLevel(t, learnCourseSyllabus, "syllabi/architect", []string{"themes/first"})
	for _, path := range []string{theme, syllabus, learnLessonPath("architecture/alpha"), learnAssessmentPath("architecture/alpha")} {
		writeCtxDoc(t, path, strings.Replace(mustReadFile(t, path), "kind:", "privacy: none\nkind:", 1))
	}
	pairs := [][2]string{{"c-aaaaaaaa", liveDigests(t, "architecture/alpha")["c-aaaaaaaa"]}}
	f.header = strings.Replace(materialHeaderLine("architecture/alpha", pairs), "classification=undeclared", "classification=personal", 1)
	guide := proseGuide(pairs, "") + "\n<!-- objective=1 -->\n<!-- objective=2 -->\n\n## Esercizio\n\nSeven deployments in a week. Choose a window.\n"
	writeCtxDoc(t, bindGuide, f.header+"\n\n"+guide)
	writeCtxDoc(t, bindDeck, f.header+"\n---\nmarp: true\n---\n\n# Alpha\n\n![Chart](chart.svg)\n")
	asset := filepath.Join(filepath.Dir(bindDeck), "chart.svg")
	writeCtxDoc(t, asset, "<svg xmlns=\"http://www.w3.org/2000/svg\"/>")
	execute(t, materialPrivacyAssetCmd, nil, filepath.ToSlash(asset), materialpackage.PrivacyNone)
	f.bind("1")
	for _, role := range []string{materialArtifactGuide, materialArtifactDeck} {
		execute(t, materialPrivacySetCmd, nil, bindID, role, materialpackage.PrivacyNone)
	}
	return f
}

func reviewPackageGuide(t *testing.T) {
	t.Helper()
	for _, role := range []string{materialRoleCritic, materialRoleReader} {
		execute(t, materialReviewCmd, nil, "architecture/alpha", "--role", role, "--verdict", "pronta")
	}
}

func exportPackageManifest(t *testing.T) materialpackage.Manifest {
	t.Helper()
	var archive []byte
	// Exclusions are reported with exit 3, including private authoring sidecars.
	shouldExitWithCode(t, 3, func() string {
		archive = execute(t, materialPackageExportCmd, nil, "syllabi/architect", "--target", packageTargetPersonal, "--include-decks")
		return ""
	})
	manifest, err := materialpackage.Validate(archive)
	if err != nil {
		t.Fatalf("export did not produce a valid archive: %v", err)
	}
	// A shared package never tells where the project lives on this machine.
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, exclusion := range manifest.Exclusions {
		if strings.Contains(exclusion.Reason, root) || strings.Contains(exclusion.Reason, filepath.Base(root)) {
			t.Fatalf("exclusion reason carries a local path: %q", exclusion.Reason)
		}
	}
	return manifest
}

func assertPackageGuide(t *testing.T, manifest materialpackage.Manifest, excludedReason string) {
	t.Helper()
	for _, artifact := range manifest.Artifacts {
		if artifact.ID == "material:"+bindID {
			if excludedReason != "" {
				t.Fatalf("guide included despite %q", excludedReason)
			}
			return
		}
	}
	for _, exclusion := range manifest.Exclusions {
		if exclusion.ID == "material:"+bindID && excludedReason != "" && strings.Contains(exclusion.Reason, excludedReason) {
			return
		}
	}
	t.Fatalf("expected guide inclusion or exclusion %q: %+v", excludedReason, manifest.Exclusions)
}

func TestSyllabusPackageExportBoundGuideLifecycle(t *testing.T) {
	f := setupPackageExportFixture(t)
	reviewPackageGuide(t)
	manifest := exportPackageManifest(t)
	assertPackageGuide(t, manifest, "")
	paths := map[string]bool{}
	for _, artifact := range manifest.Artifacts {
		paths[artifact.Path] = true
	}
	assetPath := "assets/" + strings.TrimPrefix(packageDigest(bindRead(t, filepath.Join(filepath.Dir(bindDeck), "chart.svg"))), "sha256:")[:12] + "/chart.svg"
	for _, path := range []string{"materials/" + bindID + ".md", "materials/" + bindID + ".slide.md", assetPath} {
		if !paths[path] {
			t.Fatalf("archive missing %s: %+v", path, manifest)
		}
	}

	writeCtxDoc(t, bindGuide, string(bindRead(t, bindGuide))+"\nEdited after review.\n")
	assertPackageGuide(t, exportPackageManifest(t), "sdt material brief bind")
	f.bind("1")
	assertPackageGuide(t, exportPackageManifest(t), "review pending")
	reviewPackageGuide(t)
	assertPackageGuide(t, exportPackageManifest(t), "")

	// A missing brief is reported from an operating-system error, which names a path.
	if err := os.Remove(filepath.FromSlash("context/learning/briefs/" + bindID + "/1.yaml")); err != nil {
		t.Fatal(err)
	}
	assertPackageGuide(t, exportPackageManifest(t), "bound brief is unavailable")
}

func TestPackageMaterialBriefWithoutExerciseData(t *testing.T) {
	f := setupPackageExportFixture(t)
	noData := strings.Replace(f.brief[:strings.Index(f.brief, "exercise_data:")], `revision: "1"`, `revision: "2"`, 1)
	execute(t, materialBriefCreateCmd, []byte(noData), bindID, "2")
	guide := f.header + "\n\n# Alpha guide\n"
	writeCtxDoc(t, bindGuide, guide)
	if _, _, err := bindMaterialBrief(bindID, "2"); err != nil {
		t.Fatalf("bind guide with no exercise section and no exercise data: %v", err)
	}
	ref, err := resolveMaterialFile("architecture/alpha", "", "it")
	if err != nil {
		t.Fatal(err)
	}
	writer := &syllabusPackageWriter{root: sdtProjectRoot()}
	if !writer.resolveMaterialBrief(ref, bindID) {
		t.Fatalf("guide without an exercise section should export: %#v", writer.exclusions)
	}

	writeCtxDoc(t, bindGuide, guide+"\n## Esercizio\n\nChoose a reporting window.\n")
	writer = &syllabusPackageWriter{root: sdtProjectRoot()}
	if writer.resolveMaterialBrief(ref, bindID) {
		t.Fatal("guide with an exercise section but no brief exercise data exported")
	}
	if len(writer.exclusions) != 1 || !strings.Contains(writer.exclusions[0].Reason, "brief carries no exercise data for it") {
		t.Fatalf("missing exercise data exclusion = %#v", writer.exclusions)
	}
}

// Any exclusion reason can come from an operating-system error with an absolute path:
// the archive must not carry it.
func TestPackageBuildDropsLocalPathsFromReasons(t *testing.T) {
	setupContextProject(t)
	root, err := filepath.Abs(sdtProjectRoot())
	if err != nil {
		t.Fatal(err)
	}
	writer := &syllabusPackageWriter{
		root:      root,
		artifacts: []materialpackage.InputArtifact{{ID: "theme:a", Type: "theme", Path: "courses/a.md", Data: []byte("a"), Privacy: materialpackage.PrivacyNone}},
		exclusions: []materialpackage.Exclusion{
			{ID: "material:a", Reason: "open " + filepath.Join(root, "context", "a.md") + ": no such file"},
		},
	}
	_, manifest, err := writer.build(packageTargetPersonal)
	if err != nil {
		t.Fatal(err)
	}
	if got := manifest.Exclusions[0].Reason; got != "open context/a.md: no such file" {
		t.Fatalf("reason = %q", got)
	}
}
