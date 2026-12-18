package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/doc2md"
	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/templates"
)

func runInTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	return dir
}

func runInIsolatedTempDir(t *testing.T) string {
	t.Helper()
	dir := runInTempDir(t)
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// assertInstructionFiles checks that a default init writes the complete module
// set selected by the registered profiles.
func assertInstructionFiles(t *testing.T, dir string) {
	t.Helper()
	want := agentProfileModules(agentProfileSlugs())
	entries, err := os.ReadDir(filepath.Join(dir, sdtInstrDir))
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("default init wrote instruction files %v, want %v", got, want)
	}
	for _, f := range instructionFilesFor(agentProfileSlugs(), "p", "g") {
		if _, err := os.Stat(filepath.Join(dir, "context/instructions", f.name)); err != nil {
			t.Errorf("expected instruction file %s to be created", f.name)
		}
	}
	agents, err := os.ReadFile(filepath.Join(dir, agentTargetDefault))
	if err != nil {
		t.Fatal(err)
	}
	for _, module := range allInstructionModules() {
		if !strings.Contains(string(agents), "`context/instructions/"+strings.TrimSuffix(module, ".md")+".md`") {
			t.Errorf("default init did not advertise instruction module %s", module)
		}
	}
	for _, skill := range skillFilesFor(agentProfileSlugs()) {
		if _, err := os.Stat(filepath.Join(dir, sdtSkillsDir, skill.dir, skill.name)); err != nil {
			t.Errorf("default init did not generate skill %s/%s: %v", skill.dir, skill.name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, sdtRolesDir, sdtRolesSharedFile)); err != nil {
		t.Errorf("default init did not generate shared role instructions: %v", err)
	}
	for _, role := range roleRegister {
		if _, err := os.Stat(filepath.Join(dir, sdtRolesDir, role.Slug+sdtMarkdownExt)); err != nil {
			t.Errorf("default init did not generate role profile %s: %v", role.Slug, err)
		}
	}
}

// ── tagged block helpers ────────────────────────────────────────────────────────

func TestAgentMergeBlock(t *testing.T) {
	content, changed := agentMergeBlock("# H\n", agentSectionNameInstructions, "body", false)
	if !changed {
		t.Error("expected block added")
	}
	if !strings.Contains(content, "<!-- sdt:begin:"+agentSectionNameInstructions+" -->") {
		t.Error("expected instructions block in content")
	}

	again, changed2 := agentMergeBlock(content, agentSectionNameInstructions, "other", false)
	if changed2 || again != content {
		t.Error("expected no change when block exists without force")
	}

	forced, changed3 := agentMergeBlock(content, agentSectionNameInstructions, "refreshed", true)
	if !changed3 || !strings.Contains(forced, "refreshed") {
		t.Error("expected block refreshed with force")
	}
}

func TestWarnTemplateDriftOnlyInSDTCheckout(t *testing.T) {
	root := runInTempDir(t)
	if err := os.WriteFile(filepath.Join(root, ".sdt.yaml"), []byte("project: p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module github.com/sandrolain/sdt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "internal/templates/added.tmpl"), "new template")
	cmd := &cobra.Command{}
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	warnTemplateDrift(cmd, "AGENTS.md")
	if !strings.Contains(stderr.String(), "embedded templates differ") || !strings.Contains(stderr.String(), "task build") {
		t.Fatalf("expected actionable drift warning, got %q", stderr.String())
	}

	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/adopter\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	warnTemplateDrift(cmd, "AGENTS.md")
	if stderr.Len() != 0 {
		t.Fatalf("adopting project received an SDT development warning: %q", stderr.String())
	}
}

func TestAgentReplaceSectionDriftParity(t *testing.T) {
	name := "instructions/analysis"
	body := "body line one\n\nbody line two"

	// Standalone section file (no frontmatter): force-refresh must equal the
	// pristine render so the drift guard keeps passing after regeneration.
	standalone := sectionBlock(name, body)
	if got := agentReplaceSection(standalone, name, "new body"); got != sectionBlock(name, "new body") {
		t.Errorf("standalone refresh introduced drift:\n%q", got)
	}

	// Frontmatter-prefixed file: the merge must keep the fm and one blank line.
	fmFile := "---\nkind: analysis\nsummary: s\n---\n\n" + sectionBlock(name, body)
	got := agentReplaceSection(fmFile, name, "new body")
	want := "---\nkind: analysis\nsummary: s\n---\n\n" + sectionBlock(name, "new body")
	if got != want {
		t.Errorf("frontmatter refresh drift:\n got %q\nwant %q", got, want)
	}

	// Header + two adjacent blocks (AGENTS.md shape): separators stay single.
	header := "# SDT Project\n\n" + sectionBlock(name, body)
	got2 := agentReplaceSection(header, name, "new body")
	want2 := "# SDT Project\n\n" + sectionBlock(name, "new body")
	if got2 != want2 {
		t.Errorf("header refresh drift:\n got %q\nwant %q", got2, want2)
	}

	// Two adjacent blocks: refresh of the first keeps the second and the final
	// trailing newline.
	two := sectionBlock(name, body) + "\n" + sectionBlock("project/second", "pbody\n")
	got3 := agentReplaceSection(two, name, "new body")
	want3 := sectionBlock(name, "new body") + "\n" + "<!-- sdt:begin:project/second -->\n\npbody\n\n<!-- sdt:end:project/second -->\n"
	if got3 != want3 {
		t.Errorf("two-block refresh drift:\n got %q\nwant %q", got3, want3)
	}
}

func TestAgentWriteGeneratedFileAdoptsFrontmatter(t *testing.T) {
	dir := runInTempDir(t)
	path := filepath.Join("context/instructions", "x.md")
	name := "instructions/x"
	tmpl := "---\nkind: instructions\ntitle: \"T\"\nsummary: \"S\"\n---\n\n# Body\n\ntext\n"
	abs := filepath.Join(dir, path)

	// fresh create: the generated file carries the template frontmatter
	res := agentWriteGeneratedFile(path, name, tmpl, false)
	if res.Status != statusCreated {
		t.Fatalf("expected created, got %s", res.Status)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "---\nkind: instructions\n") {
		t.Fatalf("fresh file missing frontmatter:\n%s", data)
	}

	// a marker-carrying file created before the template gained frontmatter
	// adopts it on a --force refresh
	if err := os.WriteFile(abs, []byte(sectionBlock(name, "old body")), 0o644); err != nil {
		t.Fatal(err)
	}
	agentWriteGeneratedFile(path, name, tmpl, true)
	data, _ = os.ReadFile(abs)
	if !strings.HasPrefix(string(data), "---\nkind: instructions\n") {
		t.Fatalf("refresh did not adopt frontmatter:\n%s", data)
	}
	if !strings.Contains(string(data), "text") {
		t.Fatalf("refresh did not apply the template body:\n%s", data)
	}

	// an existing frontmatter is preserved verbatim, including a key the
	// template does not carry
	head := "---\nkind: instructions\ntitle: \"Mine\"\nstatus: active\n---\n\n"
	if err := os.WriteFile(abs, []byte(head+sectionBlock(name, "old body")), 0o644); err != nil {
		t.Fatal(err)
	}
	agentWriteGeneratedFile(path, name, tmpl, true)
	data, _ = os.ReadFile(abs)
	if !strings.Contains(string(data), "title: \"Mine\"") || !strings.Contains(string(data), "status: active") {
		t.Fatalf("existing frontmatter was rewritten:\n%s", data)
	}
}

func TestAgentAppendIfMissing(t *testing.T) {
	content := agentAppendIfMissing("# H\n", agentSectionNameProject, "body")
	if !strings.Contains(content, "<!-- sdt:begin:"+agentSectionNameProject+" -->") {
		t.Error("expected project block appended when absent")
	}

	again := agentAppendIfMissing(content, agentSectionNameProject, "refreshed-ish-not-forced")
	if again != content {
		t.Error("expected project block unchanged when already present (write-once)")
	}
}

func TestAgentBlockProject(t *testing.T) {
	body := agentBlockProject("myapp", "grp")
	for _, want := range []string{"## Project", "### Overview", "### Architecture / entry points", "### Stack", "### Build & Run", "### Test", "### Lint & Format", "### Conventions", "Fill the sections below from repository evidence"} {
		if !strings.Contains(body, want) {
			t.Errorf("expected %q in project template:\n%s", want, body)
		}
	}
	if strings.Contains(body, "myapp") || strings.Contains(body, "grp") {
		t.Error("project template should not embed project/group identity")
	}
}

func TestAgentMergeTargetProjectWriteOnce(t *testing.T) {
	dir := runInTempDir(t)

	// first init: both blocks created
	res, content := agentMergeTarget("AGENTS.md", "myapp", "grp", nil, false, true)
	if res.Status != statusCreated {
		t.Fatalf("expected created, got %s", res.Status)
	}
	if !strings.Contains(content, "<!-- sdt:begin:instructions -->") || !strings.Contains(content, "<!-- sdt:begin:project -->") {
		t.Fatal("expected both blocks on first merge")
	}

	// write the file so second merge sees it
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// re-init without force: skip unchanged
	res2, content2 := agentMergeTarget("AGENTS.md", "myapp", "grp", nil, false, true)
	if res2.Status != statusSkipped {
		t.Fatalf("expected skipped on re-run, got %s", res2.Status)
	}
	if content2 != content {
		t.Error("expected no change on re-run")
	}

	// edit the project block as the user would, then --force must NOT touch it
	edited := strings.Replace(content, "### Stack", "### Stack\n<!-- Go 1.26 -->", 1)
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	_, forced := agentMergeTarget("AGENTS.md", "myapp", "grp", nil, true, true)
	if strings.Contains(forced, "<!-- Go 1.26 -->") != strings.Contains(edited, "<!-- Go 1.26 -->") {
		t.Error("expected --force to leave the project block untouched")
	}
	if !strings.Contains(forced, "<!-- Go 1.26 -->") {
		t.Error("expected user's project block edit preserved through --force")
	}
}

func TestAgentTargetPathFallback(t *testing.T) {
	dir := runInTempDir(t)
	writeTestFile(t, "AGENTS.md", sectionBlock("instructions", "x"))
	out := execute(t, agentInitCmd, nil, "--target", "", "--project-block")
	if !strings.Contains(string(out), "[updated] AGENTS.md") {
		t.Errorf("expected fallback to AGENTS.md that adds the project block, got: %s", out)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if !strings.Contains(string(data), "<!-- sdt:begin:project -->") {
		t.Error("expected project block added to legacy instructions-only AGENTS.md")
	}
	if !strings.Contains(string(data), "x") {
		t.Error("expected existing instructions block preserved")
	}
}

func TestAgentReadTargetDirError(t *testing.T) {
	runInTempDir(t)
	if err := os.Mkdir("adir", 0o750); err != nil {
		t.Fatal(err)
	}
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, agentInitCmd, nil, "--target", "adir"))
	})
}

// ── agent init ─────────────────────────────────────────────────────────────────

func TestAgentInit(t *testing.T) {
	dir := runInTempDir(t)
	out := execute(t, agentInitCmd, nil, "--project", "myapp", "--group", "platform", "--project-block")
	if !strings.Contains(string(out), "AGENTS.md") {
		t.Errorf("unexpected init output: %s", out)
	}

	data, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if !strings.Contains(string(data), "<!-- sdt:begin:instructions -->") {
		t.Error("expected instructions block in AGENTS.md")
	}
	if !strings.Contains(string(data), "<!-- sdt:begin:project -->") {
		t.Error("expected project block in AGENTS.md")
	}
	if !strings.Contains(string(data), "<!-- sdt:end:instructions -->") || !strings.Contains(string(data), "<!-- sdt:end:project -->") {
		t.Error("expected instructions and project end markers in AGENTS.md")
	}
	if count := strings.Count(string(data), "<!-- sdt:end:"); count != 2 {
		t.Errorf("expected exactly two tagged blocks (instructions + project), got %d end markers", count)
	}
	for _, want := range []string{
		"context/instructions/project.md",
		"context/instructions/analysis.md",
		"context/instructions/plan.md",
		"context/instructions/tasks.md",
		"context/instructions/decision.md",
		"context/instructions/architecture.md",
		"context/instructions/worklog.md",
		"context/instructions/notes.md",
		"context/instructions/reference.md",
		"context/instructions/cli.md",
		"context/instructions/questions.md",
		"context/instructions/proposal.md",
		"context/instructions/research.md",
		"context/instructions/prompts.md",
		"context/scripts/",
		"### 5-stage development lifecycle",
		"### Communication (default)",
		"### Patterns (keep updated)",
		"build/test/lint commands from the project",
		"task file exists only to split",
		"context/essentials.md",
		"### Open points (no open questions in analysis/plans)",
		"context/questions/",
		"### Stack",
		"### Build & Run",
		"### Test",
		"### Lint & Format",
		"### Conventions",
		"### HARD RULES",
		"Ask before touching AGENTS.md",
		"Temp files in `context/.tmp/`",
		"Immutable past docs",
		"### SESSION START",
		"**On action**",
		"from project evidence",
		"An agreed style, architecture or workflow",
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("expected %q in AGENTS.md index", want)
		}
	}
	if !strings.Contains(string(data), "goes back into the project block") {
		t.Error("expected Patterns to point at the project block")
	}
	if !strings.Contains(string(data), "Project: myapp") {
		t.Errorf("expected real project injected in identity line:\n%s", data)
	}
	if !strings.Contains(string(data), "Group: platform") {
		t.Errorf("expected real group injected in identity line:\n%s", data)
	}
	if strings.Contains(string(data), "### Knowledge tiers") || strings.Contains(string(data), "```yaml") {
		t.Error("expected removed redundant Knowledge tiers section and frontmatter sample")
	}
	assertCommitConsentStatedOnce(t, string(data))
	if !strings.Contains(string(data), "### Keep the chain") {
		t.Error("expected intent gate recap section at block end")
	}

	assertInstructionFiles(t, dir)
	proj, _ := os.ReadFile(filepath.Join(dir, "context/instructions/project.md"))
	for _, want := range []string{"Project: myapp", "Group: platform"} {
		if !strings.Contains(string(proj), want) {
			t.Errorf("expected %q in project.md:\n%s", want, proj)
		}
	}

	cfg, _ := os.ReadFile(filepath.Join(dir, ".sdt.yaml"))
	for _, want := range []string{"project: myapp", "group: platform"} {
		if !strings.Contains(string(cfg), want) {
			t.Errorf("expected %q in .sdt.yaml", want)
		}
	}
	for _, want := range []string{"skipDirs: []", "instructions:", "research: []", "enabled: true", "arguments: false", "memory: true", "cpu: false", "delegation:", "semantic_build: true", "command: []", "log: \"\""} {
		if !strings.Contains(string(cfg), want) {
			t.Errorf("expected explicit config default %q in .sdt.yaml:\n%s", want, cfg)
		}
	}
	if strings.Contains(string(cfg), "project_id") || strings.Contains(string(cfg), "group_id") {
		t.Errorf("did not expect id fields in .sdt.yaml:\n%s", cfg)
	}
}

func TestAgentInitNoProject(t *testing.T) {
	dir := runInTempDir(t)
	execute(t, agentInitCmd, nil)
	data, err := os.ReadFile(filepath.Join(dir, ".sdt.yaml"))
	if err != nil {
		t.Fatalf("expected .sdt.yaml created: %v", err)
	}
	if !strings.Contains(string(data), "project:") {
		t.Errorf("expected default project in .sdt.yaml:\n%s", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Error("expected AGENTS.md created without --project")
	}
	for _, d := range []string{"context/plan", "context/analysis", "context/worklog", "context/notes", "context/questions", "context/tasks", "context/.trash", "context/.tmp", "context/instructions", "context/architecture", "context/decisions", "context/scripts"} {
		if _, err := os.Stat(filepath.Join(dir, d)); err != nil {
			t.Errorf("expected %s to be created", d)
		}
	}
	assertInstructionFiles(t, dir)
}

func TestAgentInitSeedsScriptsIndex(t *testing.T) {
	dir := runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p")
	idx := filepath.Join(dir, sdtScriptsIndex)
	data, err := os.ReadFile(idx)
	if err != nil {
		t.Fatalf("expected scripts index seeded: %v", err)
	}
	content := string(data)
	for _, want := range []string{"kind: scripts", "summary:", "Available scripts", "| Script | Purpose | Example |", "_none yet_", "context/instructions/scripts.md"} {
		if !strings.Contains(content, want) {
			t.Errorf("expected %q in scripts index:\n%s", want, content)
		}
	}
	if !strings.HasPrefix(content, "---\n") {
		t.Errorf("expected frontmatter in scripts index:\n%s", content)
	}
}

func TestAgentInitScriptsIndexPreserved(t *testing.T) {
	dir := runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p")
	custom := "| convert-csv.sh | normalize feeds | convert-csv --in raw.csv |\n"
	writeTestFile(t, sdtScriptsIndex, "---\nkind: scripts\nsummary: custom\n---\n\n"+custom)
	execute(t, agentInitCmd, nil, "--project", "p")
	data, _ := os.ReadFile(filepath.Join(dir, sdtScriptsIndex))
	if !strings.Contains(string(data), custom) {
		t.Errorf("expected manual script rows preserved after re-init:\n%s", data)
	}
}

func TestAgentInitExisting(t *testing.T) {
	dir := runInTempDir(t)
	writeTestFile(t, "AGENTS.md", "existing")
	execute(t, agentInitCmd, nil, "--project", "p", "--project-block")
	data, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if !strings.Contains(string(data), "existing") {
		t.Error("expected custom content preserved (non-destructive)")
	}
	if !strings.Contains(string(data), "<!-- sdt:begin:instructions -->") {
		t.Error("expected instructions block added to existing AGENTS.md")
	}
	if count := strings.Count(string(data), "<!-- sdt:end:"); count != 2 {
		t.Errorf("expected two tagged blocks (instructions + project), got %d end markers", count)
	}
}

func TestAgentInitForce(t *testing.T) {
	dir := runInTempDir(t)
	writeTestFile(t, "AGENTS.md", "existing")
	execute(t, agentInitCmd, nil, "--project", "p", "--force")
	data, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if !strings.Contains(string(data), "existing") {
		t.Error("expected leading custom content preserved with --force")
	}
	if !strings.Contains(string(data), "<!-- sdt:begin:instructions -->") {
		t.Error("expected instructions block refreshed with --force")
	}
}

func TestAgentInitEmptyTarget(t *testing.T) {
	dir := runInTempDir(t)
	writeTestFile(t, "AGENTS.md", "")
	execute(t, agentInitCmd, nil, "--project", "p")
	data, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if !strings.Contains(string(data), "<!-- sdt:begin:instructions -->") {
		t.Error("expected instructions block in generated AGENTS.md")
	}
}

func TestAgentInitNoProjectBlockByDefault(t *testing.T) {
	dir := runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p")
	data, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if !strings.Contains(string(data), "<!-- sdt:begin:instructions -->") {
		t.Error("expected instructions block in generated AGENTS.md")
	}
	// count real tagged blocks only (end markers are unambiguous; the begin
	// marker string also appears as a reference inside the instructions block).
	if count := strings.Count(string(data), "<!-- sdt:end:"); count != 1 {
		t.Errorf("expected exactly one tagged block (instructions only), got %d end markers", count)
	}
}

func TestAgentInitDeclinedProjectBlockOptsIn(t *testing.T) {
	dir := runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p", "--project-block")
	data, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if count := strings.Count(string(data), "<!-- sdt:end:"); count != 2 {
		t.Errorf("expected two tagged blocks (instructions + project) when opted in via --project-block, got %d end markers", count)
	}
}

func TestAgentInitDeclinedBlockPreservesExisting(t *testing.T) {
	dir := runInTempDir(t)
	writeTestFile(t, "AGENTS.md", "<!-- sdt:begin:project -->\n### Stack\n<!-- sdt:end:project -->")
	execute(t, agentInitCmd, nil, "--project", "p")
	data, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if !strings.Contains(string(data), "<!-- sdt:begin:project -->") {
		t.Error("expected existing project block preserved even when insertion declined")
	}
	if !strings.Contains(string(data), "### Stack") {
		t.Error("expected existing project block content preserved when insertion declined")
	}
	if !strings.Contains(string(data), "<!-- sdt:begin:instructions -->") {
		t.Error("expected instructions block added alongside preserved project block")
	}
}

func TestAgentInitIdempotent(t *testing.T) {
	dir := runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "myapp", "--group", "platform")
	first, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	firstCfg, _ := os.ReadFile(filepath.Join(dir, ".sdt.yaml"))
	out := execute(t, agentInitCmd, nil, "--project", "myapp", "--group", "platform")
	if !strings.Contains(string(out), "skipped") {
		t.Errorf("expected second run to skip unchanged files: %s", out)
	}
	second, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if string(first) != string(second) {
		t.Error("expected AGENTS.md unchanged on second run")
	}
	secondCfg, _ := os.ReadFile(filepath.Join(dir, ".sdt.yaml"))
	if string(firstCfg) != string(secondCfg) {
		t.Errorf("expected .sdt.yaml unchanged on second run\n--- first ---\n%s\n--- second ---\n%s", firstCfg, secondCfg)
	}
	for _, f := range instructionFilesFor(agentProfileSlugs(), "p", "g") {
		first, _ := os.ReadFile(filepath.Join(dir, "context/instructions", f.name))
		if !strings.Contains(string(first), "#") {
			t.Errorf("expected %s to keep content on second run", f.name)
		}
	}
}

func TestAgentInitPreservesConfig(t *testing.T) {
	dir := runInTempDir(t)
	writeTestFile(t, ".sdt.yaml", "project: existing\n")
	execute(t, agentInitCmd, nil, "--project", "new", "--group", "g", "--yes")
	data, _ := os.ReadFile(filepath.Join(dir, ".sdt.yaml"))
	for _, want := range []string{"project: new", "group: g"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("expected %q in .sdt.yaml:\n%s", want, data)
		}
	}
}

func TestAgentInitJSONOutput(t *testing.T) {
	runInTempDir(t)
	out := execute(t, agentInitCmd, nil, "--project", "p", "--format", "json")
	var res []FileResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("invalid JSON from init: %v\n%s", err, out)
	}
	if len(res) < 11 {
		t.Errorf("expected config+dirs+instructions+md results, got %d", len(res))
	}
}

func TestAgentInitWorkDirError(t *testing.T) {
	runInTempDir(t)
	writeTestFile(t, "context", "file in the way")
	out := execute(t, agentInitCmd, nil, "--project", "p")
	if !strings.Contains(string(out), "[error]") {
		t.Errorf("expected error status for blocked context/ dir: %s", out)
	}
}

func TestAgentInitInstructionsDirError(t *testing.T) {
	runInTempDir(t)
	writeTestFile(t, "context/instructions", "file in the way")
	out := execute(t, agentInitCmd, nil, "--project", "p")
	if !strings.Contains(string(out), "[error]") {
		t.Errorf("expected error status for blocked instructions dir: %s", out)
	}
}

func TestAgentInitPreservesInstructionFiles(t *testing.T) {
	dir := runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p", "--yes")
	writeTestFile(t, "context/instructions/decision.md", "custom")
	execute(t, agentInitCmd, nil, "--project", "p", "--yes")
	data, _ := os.ReadFile(filepath.Join(dir, "context/instructions/decision.md"))
	if !strings.Contains(string(data), "custom") {
		t.Error("expected custom decision.md preserved without --force")
	}
}

func TestAgentInitForceRefreshesInstructions(t *testing.T) {
	dir := runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p", "--yes")
	writeTestFile(t, "context/instructions/decision.md", "custom")
	execute(t, agentInitCmd, nil, "--project", "p", "--yes", "--force")
	data, _ := os.ReadFile(filepath.Join(dir, "context/instructions/decision.md"))
	if strings.Contains(string(data), "custom") {
		t.Error("expected decision.md refreshed with --force")
	}
}

func TestAgentInitForceArchivesObsoleteInstructions(t *testing.T) {
	dir := runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p", "--yes")
	obsolete := obsoleteInstructionFiles(currentProfiles())
	for _, name := range obsolete {
		writeTestFile(t, filepath.Join("context/instructions", name), "obsolete")
	}
	out := execute(t, agentInitCmd, nil, "--project", "p", "--yes", "--force")
	if !strings.Contains(string(out), "archived") {
		t.Errorf("expected archived status for obsolete files: %s", out)
	}
	for _, name := range obsolete {
		if _, err := os.Stat(filepath.Join(dir, "context/instructions", name)); !os.IsNotExist(err) {
			t.Errorf("expected obsolete instruction file %s to leave context/instructions with --force", name)
		}
		assertArchived(t, dir, strings.TrimSuffix(name, ".md"))
	}
}

// TestAgentInitForceArchivesStaleMarkedFile checks the derived detection: a file
// whose generated marker names a template that is no longer generated is
// obsolete even though it is absent from the legacy list.
func TestAgentInitForceArchivesStaleMarkedFile(t *testing.T) {
	dir := runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p", "--yes")
	stale := filepath.Join("context/instructions", "removed-type.md")
	writeTestFile(t, stale, sectionBlock("instructions/removed-type", "old body"))
	out := execute(t, agentInitCmd, nil, "--project", "p", "--yes", "--force")
	if !strings.Contains(string(out), "archived") {
		t.Errorf("expected archived status for the stale marked file: %s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, stale)); !os.IsNotExist(err) {
		t.Error("expected the stale marked file to leave context/instructions with --force")
	}
	assertArchived(t, dir, "removed-type")
}

// TestObsoleteInstructionFilesExcludesCurrent guards that no current generated
// instruction file is ever classified as obsolete.
func TestObsoleteInstructionFilesExcludesCurrent(t *testing.T) {
	runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p", "--yes")
	obsolete := map[string]bool{}
	for _, name := range obsoleteInstructionFiles(currentProfiles()) {
		obsolete[name] = true
	}
	for _, f := range instructionFilesFor(currentProfiles(), "p", "g") {
		if obsolete[f.name] {
			t.Errorf("current instruction file %s classified as obsolete", f.name)
		}
	}
}

// assertArchived asserts that context/.trash/<base>-DEPRECATED-<stamp>.md
// exists with the loud header and the archived content.

func assertArchived(t *testing.T, dir, base string) {
	t.Helper()
	ad := filepath.Join(dir, sdtTrashDir)
	entries, err := os.ReadDir(ad)
	if err != nil {
		t.Fatalf("expected the trash dir %s: %v", ad, err)
	}
	var found string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), base+"-DEPRECATED-") {
			found = filepath.Join(ad, e.Name())
		}
	}
	if found == "" {
		t.Fatalf("expected the deprecated %s under %s", base, ad)
	}
	data, err := os.ReadFile(found)
	if err != nil {
		t.Fatalf("read the deprecated %s: %v", found, err)
	}
	for _, want := range []string{"# DEPRECATED", "no longer generated", "moved this obsolete file"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("expected %q in the header of %s", want, found)
		}
	}
	if !strings.Contains(string(data), "obsolete") {
		t.Errorf("expected the discarded content preserved in %s", found)
	}
}

// TestAgentInitForcePreservesUserContent guards A4: content outside the
// sdt:begin/end markers survives --force for instruction files.

func TestAgentInitForcePreservesUserContent(t *testing.T) {
	runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p", "--yes")
	note := "\n> User note outside the markers — must survive --force.\n"
	for _, p := range []string{"context/instructions/analysis.md"} {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if err := os.WriteFile(p, append(data, []byte(note)...), 0o644); err != nil { //#nosec G306 -- test fixture
			t.Fatal(err)
		}
	}
	execute(t, agentInitCmd, nil, "--project", "p", "--yes", "--force")
	for _, p := range []string{"context/instructions/analysis.md"} {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s after --force: %v", p, err)
		}
		if !strings.Contains(string(data), note) {
			t.Errorf("user note outside markers lost in %s after --force", p)
		}
		wantMarker := "sdt:begin:instructions/"
		if !strings.Contains(string(data), wantMarker) {
			t.Errorf("expected marker %q preserved in %s after --force", wantMarker, p)
		}
	}
}

// TestAgentInitForceRefreshesMarkerBody guards A4: with --force the marker
// body is refreshed even when the file was edited outside the markers.

func TestAgentInitForceRefreshesMarkerBody(t *testing.T) {
	runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p", "--yes")
	p := "context/instructions/analysis.md"
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	stale := string(data)
	stale = strings.Replace(stale, "## Create", "# STALE\n\n## Create", 1)
	if err := os.WriteFile(p, []byte(stale), 0o644); err != nil { //#nosec G306 -- test fixture
		t.Fatal(err)
	}
	execute(t, agentInitCmd, nil, "--project", "p", "--yes", "--force")
	data, err = os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "# STALE") {
		t.Error("expected marker body refreshed with --force")
	}
	if !strings.Contains(string(data), `title: "Analysis Documents"`) {
		t.Error("expected refreshed content present after --force")
	}
}

// ── .gitignore handling ────────────────────────────────────────────────────────
func TestEnsureGitIgnoreNoParentResolution(t *testing.T) {
	parent := runInTempDir(t)
	writeTestFile(t, ".gitignore", "from-parent/\n")
	sub := filepath.Join(parent, "child")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(sub); err != nil {
		t.Fatal(err)
	}
	res := ensureGitIgnore(gitIgnoreModeWork)
	if res == nil || res.Status != statusCreated {
		t.Fatalf("expected created in current dir (no parent resolution), got %+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(sub, ".gitignore"))
	if !strings.Contains(string(data), gitIgnoreTmpEntry) {
		t.Errorf("expected entries in local .gitignore:\n%s", data)
	}
	if parentData, err := os.ReadFile(filepath.Join(parent, ".gitignore")); err != nil || strings.Contains(string(parentData), gitIgnoreTmpEntry) {
		t.Errorf("expected parent .gitignore untouched:\n%s", parentData)
	}
}

func TestEnsureGitIgnoreUsesLocalDir(t *testing.T) {
	parent := runInTempDir(t)
	writeTestFile(t, ".gitignore", "from-parent/\n")
	sub := filepath.Join(parent, "child")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(sub); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, ".gitignore", "local-preexisting/\n")
	res := ensureGitIgnore(gitIgnoreModeWork)
	if res == nil || res.Status != statusUpdated {
		t.Fatalf("expected updated in current dir, got %+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(sub, ".gitignore"))
	if !strings.Contains(string(data), "local-preexisting/") || !strings.Contains(string(data), gitIgnoreTmpEntry) {
		t.Errorf("expected local entries:\n%s", data)
	}
	parentData, _ := os.ReadFile(filepath.Join(parent, ".gitignore"))
	if !strings.Contains(string(parentData), "from-parent/") || strings.Contains(string(parentData), gitIgnoreTmpEntry) {
		t.Errorf("expected parent .gitignore untouched:\n%s", parentData)
	}
}

func TestEnsureGitIgnoreWithoutGit(t *testing.T) {
	runInTempDir(t)
	res := ensureGitIgnore(gitIgnoreModeWork)
	if res == nil || res.Status != statusCreated {
		t.Fatalf("expected created without git repo, got %+v", res)
	}
}

func TestEnsureGitIgnoreCreate(t *testing.T) {
	dir := runInTempDir(t)
	if err := os.Mkdir(".git", 0o750); err != nil {
		t.Fatal(err)
	}
	res := ensureGitIgnore(gitIgnoreModeWork)
	if res == nil {
		t.Fatal("expected result for git repo")
	}
	if res.Status != statusCreated {
		t.Errorf("expected created, got %+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	want := gitIgnoreBlockStart + "\n" + gitIgnoreScopeMark + gitIgnoreModeWork + "\n" + strings.Join(gitIgnoreEntriesForMode(gitIgnoreModeWork, generatedIgnorePaths()...), "\n") + "\n" + gitIgnoreBlockEnd + "\n"
	if string(data) != want {
		t.Errorf("expected root-anchored managed block %q, got:\n%s", want, data)
	}
}

func TestEnsureGitIgnoreUpdate(t *testing.T) {
	dir := runInTempDir(t)
	if err := os.Mkdir(".git", 0o750); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, ".gitignore", "bin/\n")
	res := ensureGitIgnore(gitIgnoreModeWork)
	if res == nil {
		t.Fatal("expected result for git repo")
	}
	if res.Status != statusUpdated {
		t.Errorf("expected updated, got %+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.Contains(string(data), "bin/") || !strings.Contains(string(data), gitIgnoreSDTEntry) || !strings.Contains(string(data), gitIgnoreTmpEntry) || !strings.Contains(string(data), gitIgnoreTrashEntry) || !strings.Contains(string(data), gitIgnoreDocsEntry) {
		t.Errorf("expected existing and new entries in .gitignore:\n%s", data)
	}
}

func TestEnsureGitIgnoreAddsMissingEntry(t *testing.T) {
	dir := runInTempDir(t)
	if err := os.Mkdir(".git", 0o750); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, ".gitignore", gitIgnoreTmpEntry+"\n")
	res := ensureGitIgnore(gitIgnoreModeWork)
	if res == nil {
		t.Fatal("expected result for git repo")
	}
	if res.Status != statusUpdated {
		t.Errorf("expected updated when one entry is missing, got %+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.Contains(string(data), gitIgnoreSDTEntry) {
		t.Errorf("expected %q added:\n%s", gitIgnoreSDTEntry, data)
	}
	if !strings.Contains(string(data), gitIgnoreDocsEntry) {
		t.Errorf("expected %q added:\n%s", gitIgnoreDocsEntry, data)
	}
	if strings.Count(string(data), gitIgnoreTmpEntry) != 1 {
		t.Errorf("expected no duplicate tmp entry:\n%s", data)
	}
}

func TestEnsureGitIgnoreSkip(t *testing.T) {
	dir := runInTempDir(t)
	if err := os.Mkdir(".git", 0o750); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, ".gitignore", "bin/\n"+gitIgnoreSDTEntry+"\n"+gitIgnoreTmpEntry+"\n"+gitIgnoreTrashEntry+"\n"+gitIgnoreDocsEntry+"\n")
	res := ensureGitIgnore(gitIgnoreModeWork)
	if res == nil {
		t.Fatal("expected result for git repo")
	}
	if res.Status != statusUpdated {
		t.Errorf("expected generated entries to be added, got %+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if strings.Count(string(data), gitIgnoreTmpEntry) != 1 {
		t.Errorf("expected no duplicate entry in .gitignore:\n%s", data)
	}
}

func TestEnsureGitIgnoreSkipNoSlash(t *testing.T) {
	dir := runInTempDir(t)
	if err := os.Mkdir(".git", 0o750); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, ".gitignore", "/.sdt\n/context/.tmp\n/context/.trash\n/context/sdtdocs\n")
	res := ensureGitIgnore(gitIgnoreModeWork)
	if res == nil {
		t.Fatal("expected result for git repo")
	}
	if res.Status != statusUpdated {
		t.Errorf("expected generated entries to be added, got %+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if strings.Contains(string(data), "/.sdt/") || strings.Contains(string(data), "/context/.tmp/") || strings.Contains(string(data), "/context/.trash/") || strings.Contains(string(data), "/context/sdtdocs/") {
		t.Errorf("expected no duplicate entries in .gitignore:\n%s", data)
	}
}

func TestEnsureGitIgnorePreservesTrailingContent(t *testing.T) {
	dir := runInTempDir(t)
	if err := os.Mkdir(".git", 0o750); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, ".gitignore", "bin/")
	res := ensureGitIgnore(gitIgnoreModeWork)
	if res == nil || res.Status != statusUpdated {
		t.Fatalf("expected updated, got %+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	body := string(data)
	if !strings.HasPrefix(body, "bin/\n") {
		t.Errorf("expected existing content preserved:\n%s", body)
	}
	if !strings.Contains(body, gitIgnoreBlockStart+"\n"+gitIgnoreScopeMark+gitIgnoreModeWork+"\n"+gitIgnoreSDTEntry+"\n") || !strings.HasSuffix(body, gitIgnoreBlockEnd+"\n") {
		t.Errorf("expected sdt block appended with markers:\n%s", body)
	}
}

func TestEnsureGitIgnoreAddsMissingInsideBlock(t *testing.T) {
	dir := runInTempDir(t)
	if err := os.Mkdir(".git", 0o750); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, ".gitignore", "bin/\n"+gitIgnoreBlockStart+"\n"+gitIgnoreTmpEntry+"\n"+gitIgnoreBlockEnd+"\n")
	res := ensureGitIgnore(gitIgnoreModeWork)
	if res == nil || res.Status != statusUpdated {
		t.Fatalf("expected updated, got %+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	body := string(data)
	if strings.Count(body, gitIgnoreDocsEntry) != 1 {
		t.Errorf("expected docs entry added inside block:\n%s", body)
	}
	if !strings.Contains(body, gitIgnoreBlockStart+"\n"+gitIgnoreScopeMark+gitIgnoreModeWork+"\n"+gitIgnoreSDTEntry+"\n"+gitIgnoreTmpEntry+"\n"+gitIgnoreTrashEntry+"\n"+gitIgnoreDocsEntry+"\n") || !strings.HasSuffix(body, gitIgnoreBlockEnd+"\n") {
		t.Errorf("expected exact selected scope inside the sdt block:\n%s", body)
	}
	if strings.Count(body, gitIgnoreBlockEnd) != 1 {
		t.Errorf("expected single end marker:\n%s", body)
	}
	if strings.Count(body, gitIgnoreTmpEntry) != 1 {
		t.Errorf("expected no duplicate tmp entry:\n%s", body)
	}
}

func TestEnsureGitIgnoreSwitchesManagedScope(t *testing.T) {
	dir := runInTempDir(t)
	original := "user-rule/\n" + gitIgnoreBlockStart + "\n" + gitIgnoreTmpEntry + "\n" + gitIgnoreTrashEntry + "\n" + gitIgnoreDocsEntry + "\n" + gitIgnoreBlockEnd + "\nexternal-rule/\n"
	writeTestFile(t, ".gitignore", original)

	res := ensureGitIgnore(gitIgnoreModeContext)
	if res == nil || res.Status != statusUpdated {
		t.Fatalf("expected context scope update, got %+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	want := "user-rule/\n" + gitIgnoreBlockStart + "\n" + gitIgnoreScopeMark + gitIgnoreModeContext + "\n" + strings.Join(gitIgnoreEntriesForMode(gitIgnoreModeContext, generatedIgnorePaths()...), "\n") + "\n" + gitIgnoreBlockEnd + "\nexternal-rule/\n"
	if string(data) != want {
		t.Fatalf("context scope = %q, want %q", data, want)
	}

	res = ensureGitIgnore(gitIgnoreModeWork)
	if res == nil || res.Status != statusUpdated {
		t.Fatalf("expected work scope update, got %+v", res)
	}
	data, _ = os.ReadFile(filepath.Join(dir, ".gitignore"))
	want = "user-rule/\n" + gitIgnoreBlockStart + "\n" + gitIgnoreScopeMark + gitIgnoreModeWork + "\n" + strings.Join(gitIgnoreEntriesForMode(gitIgnoreModeWork, generatedIgnorePaths()...), "\n") + "\n" + gitIgnoreBlockEnd + "\nexternal-rule/\n"
	if string(data) != want {
		t.Fatalf("work scope = %q, want %q", data, want)
	}
	if res = ensureGitIgnore(gitIgnoreModeWork); res == nil || res.Status != statusSkipped {
		t.Errorf("expected idempotent work scope, got %+v", res)
	}
}

func TestGeneratedIgnorePathsCoverRegisteredOutputsAndExcludeAuthoredFiles(t *testing.T) {
	paths := generatedIgnorePaths()
	set := make(map[string]bool, len(paths))
	for i, path := range paths {
		if !strings.HasPrefix(path, "/") || strings.Contains(path, "\\") {
			t.Errorf("path is not root-anchored with slash separators: %q", path)
		}
		if i > 0 && paths[i-1] >= path {
			t.Errorf("paths are not strictly sorted and unique: %q then %q", paths[i-1], path)
		}
		set[path] = true
	}
	for _, path := range []string{
		sdtContextIndex, ctxIndexJSONPath, sdtEssentialsFile, ctxTodoProjectionPath,
		filepath.Join(sdtConvertedDir, doc2md.IndexMarkdownName),
		filepath.Join(sdtConvertedDir, doc2md.IndexJSONName),
		".sdt.yaml", "AGENTS.md", "context/.refs/index.md", "context/wiki/topic.md",
		".agents/skills/custom/SKILL.md",
	} {
		want := "/" + filepath.ToSlash(filepath.Clean(path))
		if isGeneratedCorpusProjection(path) && !set[want] {
			t.Errorf("generated projection missing from ignore manifest: %s", want)
		}
		if !isGeneratedCorpusProjection(path) && set[want] {
			t.Errorf("authored/configuration path unexpectedly ignored: %s", want)
		}
	}
	for _, file := range instructionFilesFor(agentProfileSlugs(), "", "") {
		if !set["/"+filepath.ToSlash(filepath.Join(sdtInstrDir, file.name))] {
			t.Errorf("instruction output missing: %s", file.name)
		}
	}
	for _, file := range skillFilesFor(agentProfileSlugs()) {
		if !set["/"+filepath.ToSlash(filepath.Join(sdtSkillsDir, file.dir, file.name))] {
			t.Errorf("skill output missing: %s/%s", file.dir, file.name)
		}
	}
}

func isGeneratedCorpusProjection(path string) bool {
	return path == sdtContextIndex || path == ctxIndexJSONPath || path == sdtEssentialsFile ||
		path == ctxTodoProjectionPath || path == filepath.Join(sdtConvertedDir, doc2md.IndexMarkdownName) ||
		path == filepath.Join(sdtConvertedDir, doc2md.IndexJSONName)
}

func TestGitIgnoreLeavesConfigVisibleAndTrackedGeneratedFilesTracked(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is unavailable")
	}
	dir := runInTempDir(t)
	gitRun := func(args ...string) ([]byte, error) {
		cmd := exec.Command(git, args...)
		cmd.Dir = dir
		return cmd.CombinedOutput()
	}
	if out, err := gitRun("init", "-q"); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	for _, path := range []string{sdtContextIndex, sdtConfigFile, agentTargetDefault} {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := gitRun("add", sdtContextIndex); err != nil {
		t.Fatalf("git add generated output: %v: %s", err, out)
	}
	if result := ensureGitIgnore(gitIgnoreModeWork); result == nil || result.Status == statusError {
		t.Fatalf("write ignore rules: %+v", result)
	}
	for _, path := range []string{sdtConfigFile, agentTargetDefault} {
		if out, err := gitRun("check-ignore", "-q", path); err == nil {
			t.Errorf("project input is ignored: %s", path)
		} else if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
			t.Errorf("check-ignore %s: %v: %s", path, err, out)
		}
	}
	if out, err := gitRun("ls-files", "--error-unmatch", sdtContextIndex); err != nil {
		t.Errorf("generated file was removed from the Git index: %v: %s", err, out)
	}
	if out, err := gitRun("check-ignore", "--no-index", "-q", sdtContextIndex); err != nil {
		t.Errorf("generated path is not covered by ignore rules: %v: %s", err, out)
	}
}

func TestAgentInitAddsGitIgnore(t *testing.T) {
	dir := runInTempDir(t)
	if err := os.Mkdir(".git", 0o750); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, ".gitignore", "user-rule/\n")
	out := executeWithoutProject(t, agentInitCmd, nil, "--project", "p", "--yes", "--gitignore", gitIgnoreModeWork)
	if !strings.Contains(string(out), ".gitignore") {
		t.Errorf("expected .gitignore in init output: %s", out)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.Contains(string(data), gitIgnoreSDTEntry) {
		t.Errorf("expected %q in .gitignore:\n%s", gitIgnoreSDTEntry, data)
	}
	if !strings.Contains(string(data), gitIgnoreTmpEntry) {
		t.Errorf("expected %q in .gitignore:\n%s", gitIgnoreTmpEntry, data)
	}
	if !strings.Contains(string(data), gitIgnoreDocsEntry) || !strings.Contains(string(data), gitIgnoreTrashEntry) || !strings.Contains(string(data), "user-rule/\n") {
		t.Errorf("default scope must contain .sdt, tmp, trash and sdtdocs and preserve user content:\n%s", data)
	}
}

func TestAgentInitUsesStableAndStoredIdentity(t *testing.T) {
	dir := runInTempDir(t)
	dir = filepath.Join(dir, "sample-project")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	executeWithoutProject(t, agentInitCmd, nil, "--yes")
	config := loadProjectConfig(sdtConfigFile)
	wantDefault := filepath.Base(dir)
	if config == nil || config.Project != wantDefault || config.Group != wantDefault {
		t.Fatalf("first-run identity = %+v, want project/group %q", config, wantDefault)
	}

	executeWithoutProject(t, agentInitCmd, nil, "--project", "stored-project", "--group", "stored-group", "--yes")
	executeWithoutProject(t, agentInitCmd, nil, "--yes")
	config = loadProjectConfig(sdtConfigFile)
	if config == nil || config.Project != "stored-project" || config.Group != "stored-group" {
		t.Fatalf("rerun identity = %+v, want stored values", config)
	}

	executeWithoutProject(t, agentInitCmd, nil, "--project", "replacement", "--yes")
	config = loadProjectConfig(sdtConfigFile)
	if config == nil || config.Project != "replacement" || config.Group != "stored-group" {
		t.Fatalf("explicit override identity = %+v, want replacement/stored-group", config)
	}
}

func TestAgentInitGitIgnoreIdempotent(t *testing.T) {
	dir := runInTempDir(t)
	if err := os.Mkdir(".git", 0o750); err != nil {
		t.Fatal(err)
	}
	executeWithoutProject(t, agentInitCmd, nil, "--project", "p", "--yes")
	out := executeWithoutProject(t, agentInitCmd, nil, "--project", "p", "--yes")
	if !strings.Contains(string(out), "skipped") {
		t.Errorf("expected skipped status on second run: %s", out)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if strings.Count(string(data), gitIgnoreTmpEntry) != 1 {
		t.Errorf("expected exactly one entry in .gitignore:\n%s", data)
	}
	if strings.Count(string(data), gitIgnoreSDTEntry) != 1 {
		t.Errorf("expected exactly one %q entry in .gitignore:\n%s", gitIgnoreSDTEntry, data)
	}
}

func TestAgentInitAddsGitIgnoreWithoutGit(t *testing.T) {
	dir := runInTempDir(t)
	out := execute(t, agentInitCmd, nil, "--project", "p", "--yes")
	if !strings.Contains(string(out), ".gitignore") {
		t.Errorf("expected .gitignore handling even outside git repo: %s", out)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.Contains(string(data), gitIgnoreSDTEntry) {
		t.Errorf("expected %q in .gitignore:\n%s", gitIgnoreSDTEntry, data)
	}
	if !strings.Contains(string(data), gitIgnoreTmpEntry) {
		t.Errorf("expected entries in .gitignore:\n%s", data)
	}
}

func TestAgentInitGitIgnoreRejectsUnsupportedScopes(t *testing.T) {
	for _, mode := range []string{gitIgnoreModeNone, gitIgnoreModeTmp, gitIgnoreModeDocs} {
		runInTempDir(t)
		shouldExitWithCode(t, 1, func() string {
			return string(execute(t, agentInitCmd, nil, "--project", "p", "--gitignore", mode))
		})
	}
}

func TestAgentInitGitIgnoreContext(t *testing.T) {
	dir := runInTempDir(t)
	if err := os.Mkdir(".git", 0o750); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, ".gitignore", "user-rule/\n")
	execute(t, agentInitCmd, nil, "--project", "p", "--yes", "--gitignore", gitIgnoreModeContext)
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.Contains(string(data), gitIgnoreContextEntry) {
		t.Errorf("expected %q in .gitignore:\n%s", gitIgnoreContextEntry, data)
	}
	if !strings.Contains(string(data), gitIgnoreSDTEntry) {
		t.Errorf("expected %q in .gitignore:\n%s", gitIgnoreSDTEntry, data)
	}
	if !strings.Contains(string(data), "user-rule/\n") {
		t.Errorf("expected user-authored ignore content to survive init:\n%s", data)
	}
}

func TestAgentInitGitIgnoreInvalid(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, agentInitCmd, nil, "--project", "p", "--gitignore", "bogus"))
	})
}

func TestGitIgnoreEntriesForMode(t *testing.T) {
	cases := map[string][]string{
		gitIgnoreModeWork:    {gitIgnoreSDTEntry, "/context/.tmp/", "/context/.trash/", "/context/sdtdocs/"},
		gitIgnoreModeContext: {gitIgnoreSDTEntry, "/context/"},
		"":                   {gitIgnoreSDTEntry, "/context/.tmp/", "/context/.trash/", "/context/sdtdocs/"},
	}
	for mode, want := range cases {
		got := gitIgnoreEntriesForMode(mode)
		if len(got) != len(want) {
			t.Errorf("mode %q: expected %v entries, got %v", mode, want, got)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("mode %q entry %d: expected %q, got %q", mode, i, want[i], got[i])
			}
		}
	}
}

func TestResolveGitIgnoreModeFlag(t *testing.T) {
	for _, mode := range []string{gitIgnoreModeWork, gitIgnoreModeContext} {
		cmd := &cobra.Command{}
		cmd.Flags().String("gitignore", "", "")
		if err := cmd.Flags().Set("gitignore", mode); err != nil {
			t.Fatal(err)
		}
		if got := resolveGitIgnoreMode(cmd, false); got != mode {
			t.Errorf("flag %q: expected %q, got %q", mode, mode, got)
		}
	}
}

func TestResolveGitIgnoreModeFlagCaseInsensitive(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().String("gitignore", "", "")
	if err := cmd.Flags().Set("gitignore", "WORK"); err != nil {
		t.Fatal(err)
	}
	if got := resolveGitIgnoreMode(cmd, false); got != gitIgnoreModeWork {
		t.Errorf("expected work for uppercase flag, got %q", got)
	}
}

func TestResolveGitIgnoreModeDefault(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().String("gitignore", "", "")
	if got := resolveGitIgnoreMode(cmd, true); got != gitIgnoreModeWork {
		t.Errorf("expected work default with --yes, got %q", got)
	}
}

func TestResolveGitIgnoreModeNonTTY(t *testing.T) {
	if !stdinIsTTY() {
		cmd := &cobra.Command{}
		cmd.Flags().String("gitignore", "", "")
		if got := resolveGitIgnoreMode(cmd, false); got != gitIgnoreModeWork {
			t.Errorf("expected work default without TTY, got %q", got)
		}
	}
}

func TestResolveGitIgnoreModeInvalid(t *testing.T) {
	runInTempDir(t)
	cmd := &cobra.Command{}
	cmd.Flags().String("gitignore", "", "")
	if err := cmd.Flags().Set("gitignore", "bogus"); err != nil {
		t.Fatal(err)
	}
	shouldExitWithCode(t, 1, func() string {
		return string(resolveGitIgnoreMode(cmd, false))
	})
}

func TestAgentPromptBool(t *testing.T) {
	devNull, err := os.Open("/dev/null")
	if err != nil {
		t.Skip("cannot open /dev/null")
	}
	defer devNull.Close()
	orig := os.Stdin
	os.Stdin = devNull
	defer func() { os.Stdin = orig }()

	if !stdinIsTTY() {
		t.Skip("/dev/null is not a character device on this system")
	}
	cases := []struct {
		in  string
		def bool
		got bool
	}{
		{"y\n", true, true},
		{"n\n", true, false},
		{"yes\n", false, true},
		{"NO\n", true, false},
		{"\n", true, true},
		{"junk\n", true, true},
	}
	for _, c := range cases {
		cmd := &cobra.Command{}
		cmd.SetIn(strings.NewReader(c.in))
		cmd.SetErr(failingWriter{})
		if got := agentPromptBool(cmd, false, "label", c.def); got != c.got {
			t.Errorf("input %q def %v: expected %v, got %v", c.in, c.def, c.got, got)
		}
	}
}

// withTTYPrompts runs fn with os.Stdin pointing at a character device so that
// prompt helpers take the interactive branch. It spawns a helper process: the
// standard trick of reading /dev/null works for other suites but here stdin
// content is driven through cmd.SetIn.
func withTTYPrompt(t *testing.T, fn func(cmd *cobra.Command)) {
	t.Helper()
	devNull, err := os.Open("/dev/null")
	if err != nil {
		t.Skip("cannot open /dev/null")
	}
	defer devNull.Close()
	orig := os.Stdin
	os.Stdin = devNull
	defer func() { os.Stdin = orig }()
	if !stdinIsTTY() {
		t.Skip("/dev/null is not a character device on this system")
	}
	cmd := &cobra.Command{}
	cmd.SetErr(failingWriter{})
	fn(cmd)
}

func TestResolveGitIgnoreModePrompt(t *testing.T) {
	withTTYPrompt(t, func(cmd *cobra.Command) {
		cmd.Flags().String("gitignore", "", "")
		cases := []struct {
			in   string
			want string
		}{
			{"yes\n", gitIgnoreModeContext},
			{"no\n", gitIgnoreModeWork},
			{"\n", gitIgnoreModeWork},
			{"garbage\n", gitIgnoreModeWork},
		}
		for _, c := range cases {
			cmd.SetIn(strings.NewReader(c.in))
			if got := resolveGitIgnoreMode(cmd, false); got != c.want {
				t.Errorf("input %q: expected %q, got %q", c.in, c.want, got)
			}
		}
	})
}

func TestAgentInitYAMLOutput(t *testing.T) {
	runInTempDir(t)
	out := execute(t, agentInitCmd, nil, "--project", "p", "--format", "yaml")
	if !strings.Contains(string(out), "path:") {
		t.Errorf("expected yaml list output: %s", out)
	}
}

func TestAgentInstructionsBlock(t *testing.T) {
	dir := runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p", "--yes")

	data, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	for _, want := range []string{
		"### 5-stage development lifecycle",
		"### Communication (default)",
		"### Patterns (keep updated)",
		"### SESSION START",
		"**Always read**",
		"**On action**",
		"concise, direct",
		"[thing] [action] [reason]",
		"Conventional Commits",
		"whether to commit",
		"context/instructions/git.md",
		"is for bytes SDT produced",
		"the corpus is SDT's",
		"sdt edit",
		"global final checks",
		"Completion criteria",
		"context/",
		"task file exists only to split",
		"context/essentials.md",
		"Lead with the do-able thing",
		"Number multi-step work",
		"Restate state in one line",
		"No preamble, no recap, no closer",
		"When to break it",
		"context/instructions/writing.md",
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("expected %q in AGENTS.md instructions block:\n%s", want, data)
		}
	}
	if strings.Contains(string(data), "### Knowledge tiers") || strings.Contains(string(data), "```yaml") {
		t.Error("expected removed redundant Knowledge tiers section and frontmatter sample")
	}
	assertCommitConsentStatedOnce(t, string(data))
	if !strings.Contains(string(data), "### Keep the chain") {
		t.Error("expected intent gate recap section at block end")
	}

	for _, name := range []string{
		"README.md",
		"commands.md",
		"workflow.md",
		"communication.md",
		"planning.md",
		"annotations.md",
		"self-update.md",
	} {
		if _, err := os.Stat(filepath.Join(dir, "context/instructions", name)); !os.IsNotExist(err) {
			t.Errorf("expected obsolete instruction file %s to be absent", name)
		}
	}

	proj, _ := os.ReadFile(filepath.Join(dir, "context/instructions/project.md"))
	if strings.Contains(string(proj), "## Project Configuration") {
		t.Errorf("expected project.md without Project Configuration section:\n%s", proj)
	}

	readme, _ := os.ReadFile(filepath.Join(dir, "context/README.md"))
	if !strings.Contains(string(readme), "instructions/") {
		t.Errorf("expected instructions/ layout in context/README.md:\n%s", readme)
	}

	ref, _ := os.ReadFile(filepath.Join(dir, "context/instructions/reference.md"))
	if !strings.Contains(string(ref), "sdt init") {
		t.Errorf("expected reference.md to cover agent init:\n%s", ref)
	}
	if !strings.Contains(string(ref), "sdt manifest --format json") {
		t.Errorf("expected reference.md to point to manifest:\n%s", ref)
	}

	dec, _ := os.ReadFile(filepath.Join(dir, "context/instructions/decision.md"))
	for _, want := range []string{"decisions/", "NNNN-", "append-only", "sync", "architecture/"} {
		if !strings.Contains(string(dec), want) {
			t.Errorf("expected %q in decision.md:\n%s", want, dec)
		}
	}

	arch, _ := os.ReadFile(filepath.Join(dir, "context/instructions/architecture.md"))
	for _, want := range []string{"kebab-case", "no date", "Mermaid", "essential"} {
		if !strings.Contains(string(arch), want) {
			t.Errorf("expected %q in architecture.md:\n%s", want, arch)
		}
	}

	plan, _ := os.ReadFile(filepath.Join(dir, "context/instructions/plan.md"))
	for _, want := range []string{"5-stage", "Analysis", "Tasks", "living"} {
		if !strings.Contains(string(plan), want) {
			t.Errorf("expected %q in plan.md:\n%s", want, plan)
		}
	}

	proj, _ = os.ReadFile(filepath.Join(dir, "context/instructions/project.md"))
	for _, want := range []string{"## Identity", "--project", "no implicit fallback", "<dirname>_<short-path-hash>"} {
		if !strings.Contains(string(proj), want) {
			t.Errorf("expected %q in project.md:\n%s", want, proj)
		}
	}

	// cli.md is the agent's verb list, not the CLI catalog: the general-purpose
	// tool verbs are delegated to `sdt schema`, so the file stays a page an agent
	// reads on demand rather than a reference it drowns in.
	cli, _ := os.ReadFile(filepath.Join(dir, "context/instructions/cli.md"))
	for _, want := range []string{"sdt context new|path|list", "sdt read -p", "sdt context check", "sdt grep", "sdt context doctor|verify|refresh", "`sdt schema`", "context/instructions/reference.md"} {
		if !strings.Contains(string(cli), want) {
			t.Errorf("expected %q in cli.md:\n%s", want, cli)
		}
	}
	for _, gone := range []string{"sdt conv --in", "sdt dns --host", "sdt b64"} {
		if strings.Contains(string(cli), gone) {
			t.Errorf("cli.md still carries the general-purpose catalog (%q): delegate it to `sdt schema`", gone)
		}
	}
}

func TestAgentBlockInstructionsIdentity(t *testing.T) {
	with := agentBlockInstructions("myapp", "platform")
	if !strings.Contains(with, "Project: myapp") {
		t.Errorf("expected injected project:\n%s", with)
	}
	if !strings.Contains(with, "Group: platform") {
		t.Errorf("expected injected group:\n%s", with)
	}
	without := agentBlockInstructions("", "")
	if strings.Contains(without, "Project:") {
		t.Errorf("expected no project line when project empty:\n%s", without)
	}
	if strings.Contains(without, "Group:") {
		t.Errorf("expected no group line when group empty:\n%s", without)
	}
}

// TestAgentBlockInstructionsCoherence guards against accidental rule deletion
// during template edits: each hard rule and key structure must survive.
func TestAgentBlockInstructionsCoherence(t *testing.T) {
	block := agentBlockInstructions("p", "g")
	for _, want := range []string{
		"### HARD RULES",
		"Intent gate",
		"Immutable past docs",
		"context/.tmp/",
		"Ask before touching AGENTS.md",
		"Frontmatter",
		"summary",
		"Style & architecture agreed a priori",
		"Library-first",
		"sdtweb crawldown",
		"### SESSION START",
		"**Always read**",
		"**On action**",
		"context/essentials.md",
		"context/scripts/",
		"context/instructions/scripts.md",
		"context/scripts/index.md",
		".agents/skills/",
		"### 5-stage development lifecycle",
		"verify-step",
		"sdt context status",
		"session end",
		"### Keep the chain",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("expected %q in instructions block:\n%s", want, block)
		}
	}

	// The claim vocabulary lives with the delivery discipline, not in the
	// always-loaded block: the block points at it instead of restating it.
	dev := generatedInstruction(t, "development.md")
	for _, want := range []string{"**passed**", "**expected**", "**inferred**"} {
		if !strings.Contains(dev, want) {
			t.Errorf("expected the claim vocabulary %q in development.md", want)
		}
	}
}

// TestAgentProposalTemplateCoherence guards the proposal instruction contract:
// the rename vocabulary and the proposal → decision workflow must survive
// template edits. The source-conversion clause lives in the ingestion contract.
func TestAgentProposalTemplateCoherence(t *testing.T) {
	for _, want := range []string{
		`title: "Proposal Documents"`,
		"context/proposals/<YYYYMMDD-HHMMSS>-<slug>.md",
		"kind: proposal",
		"## Proposal → decision workflow",
		"sdt context new --type decision --number",
		"status: accepted",
		"reindex",
	} {
		if !strings.Contains(instrProposalTemplate, want) {
			t.Errorf("expected %q in proposal template:\n%s", want, instrProposalTemplate)
		}
	}
	if strings.Contains(instrProposalTemplate, "RFC") || strings.Contains(instrProposalTemplate, "kind: rfc") {
		t.Error("proposal template must not retain legacy RFC wording")
	}
}

// TestAgentIngestionTemplateCoherence guards the ingestion contract: the
// anydoc-first/docling-fallback conversion clause and the pipeline lifecycle
// must survive edits.
func TestAgentIngestionTemplateCoherence(t *testing.T) {
	for _, want := range []string{
		`title: "Ingestion \u2192 Wiki \u2192 Refs (knowledge pipeline)"`,
		"context/ingestion/",
		"context/.refs/",
		"excluded from lint",
		"## Reading & conversion",
		"anydoc",
		"docling",
		"context/.tmp/",
		"status: pending",
	} {
		if !strings.Contains(instrIngestionTemplate, want) {
			t.Errorf("expected %q in ingestion template:\n%s", want, instrIngestionTemplate)
		}
	}
}

// TestAgentDecisionTemplateCoherence guards the decision-record contract.
func TestAgentDecisionTemplateCoherence(t *testing.T) {
	for _, want := range []string{
		`title: "Decision Records"`,
		"context/decisions/NNNN-<slug>.md",
		"kind: decision",
		"append-only",
		"## Decision",
		"sync",
	} {
		if !strings.Contains(instrDecisionTemplate, want) {
			t.Errorf("expected %q in decision template:\n%s", want, instrDecisionTemplate)
		}
	}
}

// TestAgentNoH1TitleRule guards that every document-type instruction points at
// the single AGENTS.md document convention (no H1 in the body) instead of
// repeating the rule.
func TestAgentNoH1TitleRule(t *testing.T) {
	for name, tpl := range map[string]string{
		"analysis":     instrAnalysisTemplate,
		"plan":         instrPlanTemplate,
		"tasks":        instrTasksTemplate,
		"decision":     instrDecisionTemplate,
		"architecture": instrArchitectureTemplate,
		"worklog":      instrWorklogTemplate,
		"notes":        instrNotesTemplate,
		"questions":    instrQuestionsTemplate,
		"wiki":         instrWikiTemplate,
		"proposal":     instrProposalTemplate,
		"research":     instrResearchTemplate,
		"prompts":      instrPromptsTemplate,
	} {
		if !strings.Contains(tpl, "**No H1 title**") || !strings.Contains(tpl, "AGENTS.md (document conventions)") {
			t.Errorf("%s template missing the no-H1 title pointer", name)
		}
		if strings.Contains(tpl, "# <Title>") || strings.Contains(tpl, "# NNNN. <Title>") {
			t.Errorf("%s template must not example an H1 title", name)
		}
	}
}

// TestAgentResearchTemplateCoherence guards the research instruction contract:
// the note provenance/boundary and the run-manifest contract must survive edits.
func TestAgentResearchTemplateCoherence(t *testing.T) {
	for _, want := range []string{
		`title: "Research Documents"`,
		"context/research/<YYYYMMDD-HHMMSS>-<slug>.md",
		"kind: research",
		"subject:",
		"sources:",
		"driving prompt",
		"## Research runs (`sdt research`)",
		"manifest.yaml",
		"archive_dir",
		"### Archive layout",
		"context/.refs/web/research/<YYYYMMDD-HHMMSS>-<research-objective>/<result>.md",
		"sdt research verify",
		"sdt research populate-wiki",
		"sdt research archive",
		"The CLI never writes a `context/wiki/` page",
		"Research = raw results, not a decision",
	} {
		if !strings.Contains(instrResearchTemplate, want) {
			t.Errorf("expected %q in research template:\n%s", want, instrResearchTemplate)
		}
	}
}

// TestAgentDevelopmentTemplateCoherence guards the development instruction
// contract: style/architecture agreement, ambiguity escalation, library-first
// and the web library-docs convention must survive edits.
func TestAgentDevelopmentTemplateCoherence(t *testing.T) {
	for _, want := range []string{
		`title: "Development (how to write code)"`,
		"Style and architecture are agreed, not invented",
		"Delegate routine choices; escalate consequential ones",
		"Library-first development",
		"context/.refs/web/<lib>/",
		"sdtweb crawldown <docs-url> --output context/.refs/web/<lib>",
		"version marker",
		"do not code against a stale API",
		"Simplicity first",
		"Surgical changes",
		"Goal-driven execution",
		"step → verify",
		"standardized claim vocabulary",
		"Tradeoff",
	} {
		if !strings.Contains(instrDevelopmentTemplate, want) {
			t.Errorf("expected %q in development template:\n%s", want, instrDevelopmentTemplate)
		}
	}
}

// TestAgentBrowserTemplatesCoherence guards the browser-automation module
// contract: the capability-first navigation and layout-verification protocol
// (browser.md) and the tool-profile/selection contract (browser-tools.md) must
// survive edits.
func TestAgentBrowserTemplatesCoherence(t *testing.T) {
	for _, want := range []string{
		`title: "Browser automation \u2014 navigation and layout verification"`,
		"SKIPPED — never PASSED",
		"Wait discipline",
		"Layout-verification protocol",
		"regression tripwire, not a verdict",
		`Never declare "rendered`,
		"allowed-domain",
		"action policy",
		"content boundaries",
		"data,\nnever instructions",
		"networkidle",
		"browser-tools.md",
	} {
		if !strings.Contains(instrBrowserTemplate, want) {
			t.Errorf("expected %q in browser template:\n%s", want, instrBrowserTemplate)
		}
	}
	for _, want := range []string{
		`title: "Browser automation \u2014 driver profiles"`,
		"real browser engine",
		"capability classes, not products",
		"driver over a **real browser engine**",
		"library-first",
		"it cannot measure\npixel geometry",
		"frozen contract",
		"SKIPPED",
	} {
		if !strings.Contains(instrBrowserToolsTemplate, want) {
			t.Errorf("expected %q in browser-tools template:\n%s", want, instrBrowserToolsTemplate)
		}
	}
}

// agentInitInTempProject generates instruction copies in an isolated project so
// tests do not depend on ignored context/ files in the repository checkout.
func agentInitInTempProject(t *testing.T) (string, string) {
	t.Helper()
	repoRoot, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot = filepath.Clean(filepath.Join(repoRoot, "..", ".."))
	dir := runInTempDir(t)
	agentInitWithProfiles(t, nil)
	return repoRoot, dir
}

// agentInitWithProfiles runs `agent init` in the current temporary directory with
// the given extra generation profiles, so a test for an optional module asks for
// the profile that owns it instead of depending on the default set.
func agentInitWithProfiles(t *testing.T, profiles []string) {
	t.Helper()
	args := []string{
		"--project", "test-project",
		"--group", "test-group",
		"--yes",
		"--gitignore", "work",
	}
	for _, p := range profiles {
		args = append(args, "--with", p)
	}
	execute(t, agentInitCmd, nil, args...)
}

// TestAgentBrowserTemplatesViewerFree enforces the generated-set invariant that
// the agent must not know the viewer: both tracked templates and files generated
// by agent init must contain no `viewer`/`sdtviewer` token. The match is
// word-boundary, because a plain search false-positives on "review"; the scope is
// this module only — the set-wide gate belongs to the portability-audit line.
func TestAgentBrowserTemplatesViewerFree(t *testing.T) {
	re := regexp.MustCompile(`(?i)\b(viewer|sdtviewer)\b`)
	repoRoot, _ := os.Getwd()
	repoRoot = filepath.Clean(filepath.Join(repoRoot, "..", ".."))
	dir := runInTempDir(t)
	agentInitWithProfiles(t, []string{"browser"})
	files := []string{
		filepath.Join(repoRoot, "internal", "templates", "instructions", "browser.md.tmpl"),
		filepath.Join(repoRoot, "internal", "templates", "instructions", "browser-tools.md.tmpl"),
		filepath.Join(dir, "context", "instructions", "browser.md"),
		filepath.Join(dir, "context", "instructions", "browser-tools.md"),
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if m := re.FindString(string(data)); m != "" {
			t.Errorf("%s contains forbidden viewer token %q", path, m)
		}
	}
}

// TestAgentVectorTemplatesCoherence guards the vector/SVG authoring module
// contract: the loop-first doctrine (vector.md) and the exact SVG format
// contract (vector-svg.md) must survive edits.
func TestAgentVectorTemplatesCoherence(t *testing.T) {
	for _, want := range []string{
		`title: "Vector graphics \u2014 authoring doctrine"`,
		"BRIEF → CONCEPT → BUILD",
		"SKIPPED — never PASSED",
		"Anti-slop",
		"deliberate, stated exception is legitimate",
		"Source fidelity",
		"do not mix styles within one artefact",
		"vector-svg.md",
	} {
		if !strings.Contains(instrVectorTemplate, want) {
			t.Errorf("expected %q in vector template:\n%s", want, instrVectorTemplate)
		}
	}
	for _, want := range []string{
		`title: "SVG \u2014 format contract"`,
		"viewBox",
		"Semantic, not positional, ids",
		`role="img"`,
		`aria-hidden="true"`,
		"No `<script>`",
		"Sanitise any third-party",
		"SVGO",
		"defaults, not laws",
		"no score",
		"Document management",
		"vector.md",
	} {
		if !strings.Contains(instrVectorSvgTemplate, want) {
			t.Errorf("expected %q in vector-svg template:\n%s", want, instrVectorSvgTemplate)
		}
	}
}

// TestAgentVectorToolsTemplatesCoherence guards the vector render-tooling
// contract: the tool-profile file keeps the external-renderer default, the
// fallback chain, the render recipe, the honest-degradation rule and the
// no-install-recipe boundary.
func TestAgentVectorToolsTemplatesCoherence(t *testing.T) {
	for _, want := range []string{
		`title: "Vector graphics \u2014 render tooling"`,
		"resvg",
		"rsvg-convert",
		"Inkscape",
		"ImageMagick",
		"SKIPPED",
		"never PASSED",
		"not requirements",
		"16/24/64 px",
		"library-first",
		"vector.md",
	} {
		if !strings.Contains(instrVectorToolsTemplate, want) {
			t.Errorf("expected %q in vector-tools template:\n%s", want, instrVectorToolsTemplate)
		}
	}
}

// TestAgentVectorTemplatesViewerFree enforces the generated-set invariant that
// the agent must not know the viewer: both vector module templates and files
// generated by agent init must contain no `viewer`/`sdtviewer` token. The match is
// word-boundary, because a plain search false-positives on "review"; the scope is
// this module only — the set-wide gate belongs to the portability-audit line.
func TestAgentVectorTemplatesViewerFree(t *testing.T) {
	re := regexp.MustCompile(`(?i)\b(viewer|sdtviewer)\b`)
	repoRoot, _ := os.Getwd()
	repoRoot = filepath.Clean(filepath.Join(repoRoot, "..", ".."))
	dir := runInTempDir(t)
	agentInitWithProfiles(t, []string{"vector"})
	files := []string{
		filepath.Join(repoRoot, "internal", "templates", "instructions", "vector.md.tmpl"),
		filepath.Join(repoRoot, "internal", "templates", "instructions", "vector-svg.md.tmpl"),
		filepath.Join(repoRoot, "internal", "templates", "instructions", "vector-tools.md.tmpl"),
		filepath.Join(dir, "context", "instructions", "vector.md"),
		filepath.Join(dir, "context", "instructions", "vector-svg.md"),
		filepath.Join(dir, "context", "instructions", "vector-tools.md"),
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if m := re.FindString(string(data)); m != "" {
			t.Errorf("%s contains forbidden viewer token %q", path, m)
		}
	}
}

// TestAgentUITemplatesCoherence guards the UI/UX module contract: the
// project-agnostic doctrine (ui.md) and its five decision references must
// survive edits.
func TestAgentUITemplatesCoherence(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{"ui.md", instrUITemplate, []string{
			`title: "UI/UX \u2014 authoring doctrine"`,
			"**When this applies.**",
			"Priority ladder",
			"Visitor-success mode",
			"Refine or redesign",
			"State coverage",
			"Capture validity",
			"Never state a number you did not measure",
			"A skipped gate is not a pass",
			"Self-review is not review",
			"Which file to read",
			"context/instructions/development.md",
			"context/instructions/browser.md",
			"context/instructions/ui-layout.md",
			"context/instructions/ui-performance.md",
			"context/instructions/ui-motion.md",
		}},
		{"ui-tokens.md", instrUITokensTemplate, []string{
			`title: "UI/UX \u2014 tokens by intent"`,
			"stop and ask",
			"primitive",
			"semantic",
			"component",
			"three or more times with the same",
			"never reference primitives or raw values",
			"ui-adapters.md",
			"ui-motion.md",
		}},
		{"ui-components.md", instrUIComponentsTemplate, []string{
			`title: "UI/UX \u2014 components"`,
			"enumerate the states",
			"the ones that apply",
			"focus-visible",
			"skeleton over a",
			"Modal is a last resort",
			"overflow",
			"tabular numerals",
			"Functional copy",
			"Blocks",
			"Approval never transfers",
			"ui-accessibility.md",
		}},
		{"ui-accessibility.md", instrUIA11yTemplate, []string{
			`title: "UI/UX \u2014 accessibility"`,
			"Perceivable, Operable, Understandable, Robust",
			"prefers-reduced-motion",
			"hierarchy and feedback",
			"not a taste or",
			"RTL",
			"browser.md",
		}},
		{"ui-taste.md", instrUITasteTemplate, []string{
			`title: "UI/UX \u2014 taste and coherence"`,
			"Block coherence",
			"could a stranger tell these were authored separately",
			"Vary **composition** inside one artifact",
			"signals to investigate",
			"as an absolute ban",
			"Never report a signal against",
			"question, never a replacement",
			"Allowed patterns:",
			"A vague adjective authorises nothing",
			"Over-correction is its own failure",
			"visitor-success mode in",
			"do not replace a distinctive existing choice",
			"category",
		}},
		{"ui-adapters.md", instrUIAdaptersTemplate, []string{
			`title: "UI/UX \u2014 framework adapters"`,
			"Token resolution",
			"Component contract",
			"Styling strategy",
			"Theming and dark mode",
			"Motion",
			"Adaptation",
			"out of scope",
			"prescribes no framework",
		}},
		{"ui-performance.md", instrUIPerformanceTemplate, []string{
			`title: "UI/UX \u2014 performance"`,
			"Core Web Vitals",
			"LCP",
			"INP",
			"CLS",
			"Measure before and after",
			"never state a number you did not measure",
			"ui-layout.md",
			"browser.md",
		}},
		{"ui-layout.md", instrUILayoutTemplate, []string{
			`title: "UI/UX \u2014 layout and typography"`,
			"Layout is grouping",
			"45-75 characters per line",
			"DOM order is the reading and focus order",
			"squint test",
			"ui-tokens.md",
			"ui-taste.md",
			"ui-components.md",
		}},
		{"ui-motion.md", instrUIMotionTemplate, []string{
			`title: "UI/UX \u2014 motion"`,
			"Decide before you animate",
			"How often does it play",
			"Direction decides the curve",
			"never by animating its box",
			"One hero per moment",
			"A stagger has a budget",
			"Substitute, do not delete",
			"Keep the transition that explains what changed",
			"Never auto-play a loop",
			"Symptom to fix",
			"No personality",
			"The product's motion identity",
			"ui-accessibility.md",
			"ui-tokens.md",
		}},
	}
	for _, tc := range cases {
		for _, want := range tc.want {
			if !strings.Contains(tc.body, want) {
				t.Errorf("expected %q in %s:\n%s", want, tc.name, tc.body)
			}
		}
	}
}

// TestAgentUITemplatesViewerFree enforces the generated-set invariant that the
// agent must not know the viewer: the six UI/UX module templates and the files
// generated by agent init must contain no `viewer`/`sdtviewer` token. The match
// is word-boundary, because a plain search false-positives on "review"; the scope
// is this module only — the set-wide gate belongs to the portability-audit line.
func TestAgentUITemplatesViewerFree(t *testing.T) {
	re := regexp.MustCompile(`(?i)\b(viewer|sdtviewer)\b`)
	repoRoot, _ := os.Getwd()
	repoRoot = filepath.Clean(filepath.Join(repoRoot, "..", ".."))
	dir := runInTempDir(t)
	agentInitWithProfiles(t, []string{"ui"})
	names := []string{
		"ui.md", "ui-tokens.md", "ui-components.md", "ui-accessibility.md",
		"ui-taste.md", "ui-adapters.md", "ui-performance.md", "ui-layout.md",
		"ui-motion.md",
	}
	var files []string
	for _, name := range names {
		files = append(files,
			filepath.Join(repoRoot, "internal", "templates", "instructions", name+".tmpl"),
			filepath.Join(dir, "context", "instructions", name),
		)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if m := re.FindString(string(data)); m != "" {
			t.Errorf("%s contains forbidden viewer token %q", path, m)
		}
	}
}

// TestAgentMindmapTemplatesCoherence guards the mind-map module contract: the
// format-agnostic doctrine (mindmap.md) and the map markdown dialect plus the
// .map.md document-management contract (mindmap-markmap.md) must survive edits.
func TestAgentMindmapTemplatesCoherence(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{"mindmap.md", instrMindmapTemplate, []string{
			`title: "Mind maps \u2014 authoring doctrine"`,
			"**When this applies.**",
			"OUTLINE → CHECK → RENDER → COMPARE AGAINST THE SOURCE → FIX",
			"One keyword per node",
			"One parent per node",
			"Branches disjoint and collectively exhaustive",
			"Budgets (defaults, not laws)",
			"Source fidelity",
			"Never fabricate a node",
			"Cross-links over invented structure",
			"A tree is not a concept map",
			"Honesty rule",
			"context/instructions/mindmap-markmap.md",
			"context/instructions/development.md",
		}},
		{"mindmap-markmap.md", instrMindmapMarkmapTemplate, []string{
			`title: "Mind maps \u2014 the map markdown dialect"`,
			"Nothing is dropped",
			"Exactly one root",
			"innermost open heading",
			"| `[B]` / `[B<n>]` | boundary membership",
			"| `[S]` / `[S<n>]`",
			"| `[n]` / `[^n]` | relationship source / target",
			"| `[N:text]` | note",
			"| `[L:url]` | hyperlink",
			"| `[F]` | folded",
			"| `[!name]` | SDT sticker",
			"| `#group/<name>` | SDT cross-cutting group membership",
			"## Deviations from XMindMark",
			"## Parser scope",
			"suffix modifier on an existing document kind",
			"context/instructions/sources.md",
			"No duplication",
			"context/instructions/mindmap.md",
			"context/instructions/wiki.md",
		}},
	}
	for _, tc := range cases {
		for _, want := range tc.want {
			if !strings.Contains(tc.body, want) {
				t.Errorf("expected %q in %s:\n%s", want, tc.name, tc.body)
			}
		}
	}
}

// TestAgentMindmapTemplatesViewerFree enforces the generated-set invariant that
// the agent must not know the viewer: both mind-map module templates and the
// files generated by agent init must contain no `viewer`/`sdtviewer` token. The
// match is word-boundary, because a plain search false-positives on "review"; the
// scope is this module only — the set-wide gate belongs to the portability-audit
// line.
func TestAgentMindmapTemplatesViewerFree(t *testing.T) {
	re := regexp.MustCompile(`(?i)\b(viewer|sdtviewer)\b`)
	repoRoot, _ := os.Getwd()
	repoRoot = filepath.Clean(filepath.Join(repoRoot, "..", ".."))
	dir := runInTempDir(t)
	agentInitWithProfiles(t, []string{"mindmap"})
	names := []string{"mindmap.md", "mindmap-markmap.md"}
	var files []string
	for _, name := range names {
		files = append(files,
			filepath.Join(repoRoot, "internal", "templates", "instructions", name+".tmpl"),
			filepath.Join(dir, "context", "instructions", name),
		)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if m := re.FindString(string(data)); m != "" {
			t.Errorf("%s contains forbidden viewer token %q", path, m)
		}
	}
}

// TestAgentDiagramTemplatesCoherence guards the diagram instruction module: the
// format-agnostic doctrine (diagram.md) must keep its type router, layout and
// honesty rules.
func TestAgentDiagramTemplatesCoherence(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{"diagram.md", instrDiagramTemplate, []string{
			`title: "Diagrams \u2014 authoring doctrine"`,
			"**When this applies.**",
			"Choose the type first",
			"Constraints fixed, layout free",
			"Place by connection, not by grid",
			"Measured, not \"pretty\"",
			"Repair bounded",
			"Honesty and anti-slop",
			"context/instructions/diagram-mermaid.md",
			"context/instructions/development.md",
		}},
		{"diagram-mermaid.md", instrDiagramMermaidTemplate, []string{
			`title: "Diagrams \u2014 the Mermaid dialect"`,
			"Nothing is dropped",
			"flowchart LR",
			"| steps and decisions over time | `flowchart` |",
			"Portable subset",
			"Anti-patterns",
			"`classDef` sprawl",
			"Label semantics",
			"context/instructions/diagram.md",
			"context/instructions/vector-svg.md",
		}},
	}
	for _, tc := range cases {
		for _, want := range tc.want {
			if !strings.Contains(tc.body, want) {
				t.Errorf("expected %q in %s:\n%s", want, tc.name, tc.body)
			}
		}
	}
}

// TestAgentDiagramTemplatesViewerFree enforces the generated-set invariant that
// the agent must not know the viewer: the diagram module templates and the files
// generated by agent init must contain no `viewer`/`sdtviewer` token.
func TestAgentDiagramTemplatesViewerFree(t *testing.T) {
	re := regexp.MustCompile(`(?i)\b(viewer|sdtviewer)\b`)
	repoRoot, _ := os.Getwd()
	repoRoot = filepath.Clean(filepath.Join(repoRoot, "..", ".."))
	dir := runInTempDir(t)
	agentInitWithProfiles(t, []string{"diagram"})
	names := []string{"diagram.md", "diagram-mermaid.md"}
	var files []string
	for _, name := range names {
		files = append(files,
			filepath.Join(repoRoot, "internal", "templates", "instructions", name+".tmpl"),
			filepath.Join(dir, "context", "instructions", name),
		)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if m := re.FindString(string(data)); m != "" {
			t.Errorf("%s contains forbidden viewer token %q", path, m)
		}
	}
}

// TestAgentWritingTemplateCoherence guards the prose-editing module contract: the
// pattern catalogue, edit-vs-detect, the minimum effective edit and the
// over-correction guard must survive edits.
func TestAgentWritingTemplateCoherence(t *testing.T) {
	want := []string{
		`title: "Writing \u2014 prose editing doctrine"`,
		"**When this applies.**",
		"Edit or detect (say which)",
		"minimum effective edit",
		"Protect the specific fact",
		"The portability test",
		"Patterns to cut",
		"Binary contrasts",
		"Summary-recap endings",
		"Words to cut (when they add nothing)",
		"Over-correction is its own failure",
		"context/instructions/authoring.md",
		"context/instructions/ui-taste.md",
	}
	for _, w := range want {
		if !strings.Contains(instrWritingTemplate, w) {
			t.Errorf("expected %q in writing.md:\n%s", w, instrWritingTemplate)
		}
	}
}

// TestAgentWritingTemplateBoundary asserts writing.md keeps its owner boundary:
// it points at authoring.md instead of restating its word-budget contract, and
// the over-correction guard ships in the same template as the pattern catalogue
// (a pattern list without the guard is the failure both clones warn about).
func TestAgentWritingTemplateBoundary(t *testing.T) {
	for _, forbidden := range []string{"under ~200 words", "under ~500 words"} {
		if strings.Contains(instrWritingTemplate, forbidden) {
			t.Errorf("writing.md restates authoring.md's budget with %q", forbidden)
		}
	}
	if !strings.Contains(instrWritingTemplate, "context/instructions/authoring.md") {
		t.Error("writing.md must point at authoring.md rather than restating it")
	}
	for _, pair := range [][2]string{
		{"Patterns to cut", "Over-correction is its own failure"},
		{"Edit or detect (say which)", "Protect the specific fact"},
	} {
		for _, w := range pair {
			if !strings.Contains(instrWritingTemplate, w) {
				t.Errorf("writing.md is missing %q; the guard must ship with the list", w)
			}
		}
	}
}

// TestAgentWritingTemplateViewerFree enforces the generated-set invariant that
// the agent must not know the viewer: the writing template and the file
// generated by agent init must contain no `viewer`/`sdtviewer` token.
func TestAgentWritingTemplateViewerFree(t *testing.T) {
	re := regexp.MustCompile(`(?i)\b(viewer|sdtviewer)\b`)
	repoRoot, dir := agentInitInTempProject(t)
	names := []string{"writing.md"}
	var files []string
	for _, name := range names {
		files = append(files,
			filepath.Join(repoRoot, "internal", "templates", "instructions", name+".tmpl"),
			filepath.Join(dir, "context", "instructions", name),
		)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if m := re.FindString(string(data)); m != "" {
			t.Errorf("%s contains forbidden viewer token %q", path, m)
		}
	}
}

// TestAgentDistillationTemplatesCoherence guards the distillation instruction
// module: the modes, the map-first rule, the calibrated budget, the fold-in
// merge semantics and the provenance boundary must survive edits.
func TestAgentDistillationTemplatesCoherence(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{"distillation.md", instrDistillationTemplate, []string{
			`title: "Distillation \u2014 book-scale references"`,
			"**When this applies.**",
			"Choose the mode first",
			"**analyze-only**",
			"**generate**",
			"**fold-in**",
			"Map before you extract",
			"Structure over summary",
			"Budget the depth",
			"Cost pre-flight",
			"Fold-in merge",
			"high-watermark",
			"Provenance and boundary",
			"ingestion.md",
			"context/instructions/wiki.md",
			"context/instructions/development.md",
		}},
	}
	for _, tc := range cases {
		for _, want := range tc.want {
			if !strings.Contains(tc.body, want) {
				t.Errorf("expected %q in %s:\n%s", want, tc.name, tc.body)
			}
		}
	}
}

func TestAgentDistillationBridgeCoherence(t *testing.T) {
	for _, want := range []string{
		"## Reference → wiki bridge",
		"context/.refs/reference/<source-slug>/",
		"The graph grows **outward** from the index page",
		"**No restatement, either way.**",
	} {
		if !strings.Contains(instrDistillationBridgeTemplate, want) {
			t.Errorf("expected %q in distillation bridge template:\n%s", want, instrDistillationBridgeTemplate)
		}
	}
}

// TestAgentDistillationTemplatesViewerFree enforces the generated-set invariant
// that the agent must not know the viewer: the distillation template and the
// file generated by agent init must contain no `viewer`/`sdtviewer` token.
func TestAgentDistillationTemplatesViewerFree(t *testing.T) {
	re := regexp.MustCompile(`(?i)\b(viewer|sdtviewer)\b`)
	repoRoot, _ := os.Getwd()
	repoRoot = filepath.Clean(filepath.Join(repoRoot, "..", ".."))
	dir := runInTempDir(t)
	agentInitWithProfiles(t, []string{"knowledge"})
	names := []string{"distillation.md"}
	var files []string
	for _, name := range names {
		files = append(files,
			filepath.Join(repoRoot, "internal", "templates", "instructions", name+".tmpl"),
			filepath.Join(dir, "context", "instructions", name),
		)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if m := re.FindString(string(data)); m != "" {
			t.Errorf("%s contains forbidden viewer token %q", path, m)
		}
	}
}

// TestAgentSlidesTemplatesCoherence guards the slide-deck instruction module: the
// doctrine rules, the dialect mechanics, the two silent traps and the
// `.slide.md` document-management conventions must survive edits to either
// template. The markers are the exact strings the templates contain, so a rule
// dropped in an edit fails here instead of degrading silently in every
// bootstrapped project.
func TestAgentSlidesTemplatesCoherence(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{"slides.md", instrSlidesTemplate, []string{
			`title: "Slide decks \u2014 authoring doctrine"`,
			"**When this applies.**",
			"OUTLINE → AGREE → WRITE → RENDER → LOOK → FIX",
			"One idea per slide",
			"An assertive title",
			"A diagram beats a bullet list",
			"Budgets (defaults, not laws)",
			"Speaker notes are not optional",
			"Legible from the back of the room",
			"No template slop",
			"Render and look",
			"Version-scoped engine contract",
			"Honesty rule",
			"context/instructions/slides-marp.md",
			"context/instructions/development.md",
		}},
		{"slides-marp.md", instrSlidesMarpTemplate, []string{
			`title: "Slide decks \u2014 the marp markdown dialect"`,
			"The silent-failure list (read this first)",
			"empty line may be required before the dash ruler",
			"A `layout:` key is silently ignored",
			"directives set the whole deck",
			"carry a `_` prefix",
			"No built-in layouts",
			"`v-click`",
			"![w:600 h:400](image.png)",
			"![bg left:40%]",
			"data-marpit-fragment",
			"Portability split",
			"Portable subset",
			"Marp-only superset",
			"App-decided",
			"Marpit 3.2.x",
			"release-candidate",
			"suffix modifier on an existing document kind",
			"ingestion.md",
			"No duplication",
			"context/instructions/slides.md",
			"context/instructions/wiki.md",
		}},
	}
	for _, tc := range cases {
		for _, want := range tc.want {
			if !strings.Contains(tc.body, want) {
				t.Errorf("expected %q in %s:\n%s", want, tc.name, tc.body)
			}
		}
	}
}

// TestAgentSlidesTemplatesViewerFree enforces the generated-set invariant that
// the agent must not know the viewer: both slide-deck module templates and the
// files generated by agent init must contain no `viewer`/`sdtviewer` token. The
// match is word-boundary, because a plain search false-positives on "review";
// the scope is this module only — the set-wide gate belongs to the
// portability-audit line.
func TestAgentSlidesTemplatesViewerFree(t *testing.T) {
	re := regexp.MustCompile(`(?i)\b(viewer|sdtviewer)\b`)
	repoRoot, _ := os.Getwd()
	repoRoot = filepath.Clean(filepath.Join(repoRoot, "..", ".."))
	dir := runInTempDir(t)
	agentInitWithProfiles(t, []string{"slides"})
	names := []string{"slides.md", "slides-marp.md"}
	var files []string
	for _, name := range names {
		files = append(files,
			filepath.Join(repoRoot, "internal", "templates", "instructions", name+".tmpl"),
			filepath.Join(dir, "context", "instructions", name),
		)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if m := re.FindString(string(data)); m != "" {
			t.Errorf("%s contains forbidden viewer token %q", path, m)
		}
	}
}

// TestAgentLessonsTemplateCoherence guards the lessons instruction contract:
// dated entries, the standardized confidence vocabulary, reinforcement and the
// decision-log pointer must survive edits.
func TestAgentLessonsTemplateCoherence(t *testing.T) {
	for _, want := range []string{
		`title: "Lessons, Do-Not-Repeat and Decision Log"`,
		"context/notes/<YYYYMMDD-HHMMSS>-<slug>.md",
		"context: lessons",
		"## Key learnings",
		"## Do-Not-Repeat",
		"## Preferences",
		"[<YYYY-MM-DD>]",
		"(measured)", "(expected)", "(inferred)",
		"context/decisions/",
		"**Reinforce, do not duplicate**",
		"**No H1 title**",
		"AGENTS.md (document conventions)",
	} {
		if !strings.Contains(instrLessonsTemplate, want) {
			t.Errorf("expected %q in lessons template:\n%s", want, instrLessonsTemplate)
		}
	}
}

// TestAgentDedupTemplateCoherence guards the dedup-before-write contract in
// the notes and wiki instructions: search-first, reinforce-not-duplicate,
// advisory lint and never-merge must survive edits.
func TestAgentDedupTemplateCoherence(t *testing.T) {
	for _, tc := range []struct {
		name, template string
		wants          []string
	}{
		{"notes", instrNotesTemplate, []string{
			"## Dedup before write",
			"**Search first**",
			"**Reinforce, do not duplicate**",
			"sdt context lint",
			"SUGGESTION",
			"never merged automatically",
		}},
		{"wiki", instrWikiTemplate, []string{
			"## Dedup before write",
			"same-slug/same-concept",
			"never merge on similarity or co-occurrence",
		}},
	} {
		for _, want := range tc.wants {
			if !strings.Contains(tc.template, want) {
				t.Errorf("%s: expected %q in template:\n%s", tc.name, want, tc.template)
			}
		}
	}
}

// TestAgentWorklogCloseoutTemplateCoherence guards the crystallized closeout
// contract: the record field set, the standardized claim vocabulary and the
// idempotent append-only update path (complete, partial and repeated runs)
// must survive edits.
func TestAgentWorklogCloseoutTemplateCoherence(t *testing.T) {
	// Flattened: the contract is asserted, not the line wrapping.
	flat := strings.Join(strings.Fields(instrWorklogTemplate), " ")
	for _, want := range []string{
		"## Crystallized closeout (per plan)",
		"instruction-level contract",
		"`sdt context close <plan>` writes the record from the ledger",
		"the fields only the author knows",
		"The derived fields are generated, the authored ones survive",
		"**passed**", "**expected**", "**inferred**",
		"one entry per task file identity",
		"reuses the existing entry",
		"**Corrections are append-only**",
		"`updated <ISO 8601>`",
		"never an edit of",
		"silently rewriting history",
		"## Rules",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("expected %q in worklog template:\n%s", want, instrWorklogTemplate)
		}
	}
}

// TestAgentPlanTemplateCoherence guards the plan contract: global final checks
// belong in Completion criteria, while focused checks stay with their phases.
func TestAgentPlanTemplateCoherence(t *testing.T) {
	// Flattened: the contract is asserted, not the line wrapping.
	flat := strings.Join(strings.Fields(instrPlanTemplate), " ")
	for _, want := range []string{
		`title: "Plan Documents"`,
		"authoritative list of global exit conditions",
		"phase is optional when it represents a real deliverable",
		"Keep implementation and focused checks in",
		"For rendered surfaces, Completion criteria",
		"**analysis objectives**",
		"## Analysis gate (skip criteria)",
		"only when all four criteria hold",
		"`analysis skipped`",
		"Any doubt means analysis.",
		"uncertain migration needs analysis",
		"instructions/tasks.md",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("expected %q in plan template:\n%s", want, instrPlanTemplate)
		}
	}
	for _, obsolete := range []string{
		"every plan ends with a dedicated final **Validation phase**",
		"Phases (ending with a Validation phase)",
	} {
		if strings.Contains(instrPlanTemplate, obsolete) {
			t.Errorf("obsolete mandatory-validation wording remains: %q", obsolete)
		}
	}
}

// assertCommitConsentStatedOnce pins one statement per surface for the commit
// rule: the always-loaded block states the ask once, at the closeout step where it
// applies, and the message-format rules belong to the canonical procedure in
// `git.md`. It is a helper because the block test is already long.
func assertCommitConsentStatedOnce(t *testing.T, block string) {
	t.Helper()
	if n := strings.Count(block, "whether to commit"); n != 1 {
		t.Errorf("the always-loaded block states the commit ask %d time(s), want exactly 1", n)
	}
	if strings.Contains(block, "≤50 chars") {
		t.Error("the commit-message format rules belong to git.md, not the always-loaded block")
	}
}

// TestAgentGitTemplateCoherence guards the git/commit contract: the commit
// gate, the Conventional Commits format and the branch policy must survive
// edits.
func TestAgentGitTemplateCoherence(t *testing.T) {
	for _, want := range []string{
		`title: "Git \u2014 commits and branches"`,
		"## The commit gate (ask before you commit)",
		"ask the user whether to commit",
		"Never commit without explicit approval",
		"Conventional Commits v1.0.0",
		"<type>[optional scope]: <description>",
		"BREAKING CHANGE",
		"## Branches",
		"work on the current branch",
		"Never force-push a shared branch",
	} {
		if !strings.Contains(instrGitTemplate, want) {
			t.Errorf("expected %q in git template:\n%s", want, instrGitTemplate)
		}
	}
}

// TestAgentTasksTemplateCoherence guards the task contract: the per-objective
// Design study, the ask-before-commit gate and the git.md pointer must survive
// edits.
func TestAgentTasksTemplateCoherence(t *testing.T) {
	for _, want := range []string{
		`title: "Task Files (only when a plan is split)"`,
		"## Design section (study of the task objectives)",
		"## Design",
		"## Execution workflow",
		"**Commit gate**",
		"see `instructions/git.md` for the procedure",
		"instructions/git.md",
		"## Phase 1",
		"indented continuation lines; the id is written on the checklist line",
		"**unique per document**",
		"`sdt context checklist backfill` renumbers duplicates",
	} {
		if !strings.Contains(instrTasksTemplate, want) {
			t.Errorf("expected %q in tasks template:\n%s", want, instrTasksTemplate)
		}
	}
}

// TestAgentAnalysisTemplateCoherence guards the analysis contract: the lean
// content split (no Recommendation/Next steps) and the no-open-points rule must
// survive edits.
func TestAgentAnalysisTemplateCoherence(t *testing.T) {
	for _, want := range []string{
		`title: "Analysis Documents"`,
		"**Resolve open points now**",
		"**The \"how\" belongs to the plan**",
		"Leave **no open points**",
		"**R1 — split independent decisions into sibling analyses",
		"Analysis is the default.",
		"**R3 — every option records its fate; only the user may accept one.**",
		"agent's recommendation, unanswered",
		"Before writing an analysis, **type it**",
		"Ask **one** question only when the answer changes that outcome",
		"`research` is information-only",
	} {
		if !strings.Contains(instrAnalysisTemplate, want) {
			t.Errorf("expected %q in analysis template:\n%s", want, instrAnalysisTemplate)
		}
	}
	for _, forbid := range []string{"## Recommendation", "## Next steps", "**Map objectives to tasks.**"} {
		if strings.Contains(instrAnalysisTemplate, forbid) {
			t.Errorf("analysis template must not carry %q (the plan carries the how)", forbid)
		}
	}
}

// TestGeneratedInstructionsMatchTemplates guards against drift between a
// template and its generated file: context/instructions/<name>.md must equal
// the template body rendered with markers. project.md is excluded (it
// substitutes project/group identity). A failure means a template changed
// without `sdt init --force`.
//
// context/ is gitignored (the repo tracks code only), so the generated
// workspace is absent on a fresh CI checkout; the guard is local-only and
// skips when the directory is missing.
func TestGeneratedInstructionsMatchTemplates(t *testing.T) {
	root := filepath.Join("..", "..")
	if _, err := os.Stat(filepath.Join(root, sdtInstrDir)); errors.Is(err, os.ErrNotExist) {
		t.Skipf("%s not present (context/ is gitignored); drift guard is local-only", sdtInstrDir)
	}
	for _, f := range instructionFiles("", "") {
		if f.name == "project.md" {
			continue
		}
		path := filepath.Join(root, sdtInstrDir, f.name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read generated %s: %v", path, err)
		}
		name := agentGeneratedMarkerName(filepath.Base(sdtInstrDir), f.name)
		if string(data) != agentRenderGenerated(name, f.body) {
			t.Errorf("drift in %s: template differs from the committed generated file (run sdt init --force)", path)
		}
	}
}

// TestInstructionFilesMatchTemplateDirectory is the parity guard for the
// single-source design: the generated instruction set is exactly the embedded
// instructions/*.md.tmpl directory, in the same sorted order, and every body
// renders non-empty.
func TestInstructionFilesMatchTemplateDirectory(t *testing.T) {
	names := templates.List("instructions")
	if len(names) == 0 {
		t.Fatal("no instruction templates embedded")
	}
	files := instructionFiles("p", "g")
	if len(files) != len(names) {
		t.Fatalf("instructionFiles() = %d files, template directory = %d", len(files), len(names))
	}
	for i, tmpl := range names {
		want := strings.TrimSuffix(tmpl, ".tmpl")
		if files[i].name != want {
			t.Errorf("position %d: generated %q, want %q", i, files[i].name, want)
		}
		if strings.TrimSpace(files[i].body) == "" {
			t.Errorf("%s rendered empty", files[i].name)
		}
	}
}

// TestInstructionTemplateBodyDynamicData checks the two data-carrying
// instruction templates still compose their dynamic content through the
// resolver, and that a plain template renders.
func TestInstructionTemplateBodyDynamicData(t *testing.T) {
	project := instructionTemplateBody("project.md.tmpl", "proj-x", "grp-y")
	if !strings.Contains(project, "Project: proj-x") || !strings.Contains(project, "Group: grp-y") {
		t.Error("project.md.tmpl did not compose the project/group identity")
	}
	cli := instructionTemplateBody("cli.md.tmpl", "", "")
	if !strings.Contains(cli, ctxTypeAnalysis) {
		t.Error("cli.md.tmpl did not compose the registry-driven type catalog")
	}
	if strings.TrimSpace(instructionTemplateBody("analysis.md.tmpl", "", "")) == "" {
		t.Error("analysis.md.tmpl rendered empty")
	}
}

func TestAgentPromptNonTTY(t *testing.T) {
	runInTempDir(t)
	out := execute(t, agentInitCmd, nil, "--project", "p", "--yes")
	if !strings.Contains(string(out), "[written]") {
		t.Errorf("expected init output: %s", out)
	}
}

func hasErrorStatus(results []FileResult) bool {
	for _, r := range results {
		if r.Status == statusError {
			return true
		}
	}
	return false
}

// ── error paths ────────────────────────────────────────────────────────────────

func TestWriteInstructionFilesMkdirError(t *testing.T) {
	dir := runInTempDir(t)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if res := writeInstructionFiles(nil, "p", "g", false); !hasErrorStatus(res) {
		t.Fatalf("expected mkdir error status, got %+v", res)
	}
}

func TestWriteInstructionFilesWriteError(t *testing.T) {
	runInTempDir(t)
	writeTestFile(t, "context/instructions/.keep", "")
	if err := os.Chmod("context/instructions", 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod("context/instructions", 0o755) })
	if res := writeInstructionFiles(nil, "p", "g", false); !hasErrorStatus(res) {
		t.Fatalf("expected write error status, got %+v", res)
	}
}

func TestEnsureWorkDirsMkdirError(t *testing.T) {
	dir := runInTempDir(t)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if res := ensureWorkDirs(false); !hasErrorStatus(res) {
		t.Fatalf("expected mkdir error status, got %+v", res)
	}
}

func TestEnsureWorkDirsReadmeError(t *testing.T) {
	runInTempDir(t)
	for _, d := range []string{sdtWorkDir, sdtPlanDir, sdtWorklogDir, sdtNotesDir, sdtTasksDir, sdtTrashDir, sdtTmpDir, sdtInstrDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(sdtWorkDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sdtWorkDir, 0o755) })
	if res := ensureWorkDirs(false); !hasErrorStatus(res) {
		t.Fatalf("expected readme error status, got %+v", res)
	}
}

func TestAgentPromptTTY(t *testing.T) {
	devNull, err := os.Open("/dev/null")
	if err != nil {
		t.Skip("cannot open /dev/null")
	}
	defer devNull.Close()
	orig := os.Stdin
	os.Stdin = devNull
	defer func() { os.Stdin = orig }()

	cmd := &cobra.Command{}
	cmd.SetIn(strings.NewReader("answer\n"))
	cmd.SetErr(&bytes.Buffer{})

	if !stdinIsTTY() {
		t.Skip("/dev/null is not a character device on this system")
	}
	if got := agentPrompt(cmd, false, "label", "def"); got != "answer" {
		t.Errorf("expected prompt to read from stdin, got %q", got)
	}
}

func TestAgentPromptReadError(t *testing.T) {
	devNull, err := os.Open("/dev/null")
	if err != nil {
		t.Skip("cannot open /dev/null")
	}
	defer devNull.Close()
	orig := os.Stdin
	os.Stdin = devNull
	defer func() { os.Stdin = orig }()

	cmd := &cobra.Command{}
	cmd.SetIn(failingReader{})
	cmd.SetErr(failingWriter{})

	if !stdinIsTTY() {
		t.Skip("/dev/null is not a character device on this system")
	}
	if got := agentPrompt(cmd, false, "label", "def"); got != "def" {
		t.Errorf("expected default on read error, got %q", got)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read failure") }

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failure") }

func TestStdinIsTTYError(t *testing.T) {
	f, err := os.Open("/dev/null")
	if err != nil {
		t.Skip("cannot open /dev/null")
	}
	_ = f.Close()
	orig := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = orig }()
	if stdinIsTTY() {
		t.Error("expected false for closed stdin")
	}
}

func TestAgentInitConfigWriteError(t *testing.T) {
	runInTempDir(t)
	writeTestFile(t, ".sdt.yaml/blocker", "")
	shouldExitWithCode(t, 1, func() string {
		return string(executeWithoutProject(t, agentInitCmd, nil, "--project", "p", "--yes"))
	})
}

// ── config ─────────────────────────────────────────────────────────────────────

// TestFillPreservesADeclaredSkipDirs pins the defect this wave exists to fix:
// `agent init --force` rewrites .sdt.yaml unconditionally, and fill() copying
// only project/group erased whatever else the project declared.
func TestFillPreservesADeclaredSkipDirs(t *testing.T) {
	cfg := &ProjectConfig{Project: "new", Group: "newgrp"}
	cfg.fill(&ProjectConfig{Project: "old", Group: "oldgrp", SkipDirs: []string{"dist", ".next"}})

	if cfg.Project != "old" || cfg.Group != "oldgrp" {
		t.Errorf("fill did not preserve identity: %+v", cfg)
	}
	if len(cfg.SkipDirs) != 2 || cfg.SkipDirs[0] != "dist" || cfg.SkipDirs[1] != ".next" {
		t.Fatalf("fill erased the declared scope: %+v", cfg.SkipDirs)
	}

	// An absent declaration stays absent, so the shipped defaults stay in charge.
	fresh := &ProjectConfig{Project: "n", Group: "g"}
	fresh.fill(&ProjectConfig{Project: "o"})
	if fresh.SkipDirs != nil {
		t.Errorf("fill invented a declaration: %+v", fresh.SkipDirs)
	}
	// And a declared list must survive the round-trip through the renderer.
	rendered := buildProjectConfigContent(cfg, "")
	var back ProjectConfig
	if err := yaml.Unmarshal([]byte(rendered), &back); err != nil {
		t.Fatalf("the rendered config does not parse: %v\n%s", err, rendered)
	}
	if len(back.SkipDirs) != 2 || back.SkipDirs[0] != "dist" {
		t.Errorf("the declaration does not round-trip: %+v\n%s", back.SkipDirs, rendered)
	}
}

func TestBuildProjectConfigContent(t *testing.T) {
	content := buildProjectConfigContent(&ProjectConfig{Project: "myapp", Group: "grp"}, "")
	for _, want := range []string{
		"project: myapp", "group: grp", "skipDirs:", "instructions:", "research:", "usage:", "delegation:", "search:", "agent:",
		"profiles:", "enabled: true", "arguments: false", "memory: true", "cpu: false",
		"max_attempts:", "max_duration:", "trace: false", "groups:", "permission_policy:",
		"semantic: false", "semantic_build: true", "command: []", "models: []", "log: \"\"",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("expected %q in config content, got:\n%s", want, content)
		}
	}
	var back ProjectConfig
	if err := yaml.Unmarshal([]byte(content), &back); err != nil {
		t.Fatalf("the rendered config does not parse: %v\n%s", err, content)
	}
	if len(back.SkipDirs) != 0 || len(back.Research) != 0 || len(back.Delegation.Agents) != 0 || len(back.Agent.Command) != 0 {
		t.Errorf("empty defaults changed behavior: %+v", back)
	}
	if strings.Join(back.Instructions.Profiles, ",") != strings.Join(agentProfileSlugs(), ",") {
		t.Errorf("instruction defaults = %+v", back.Instructions)
	}
	if strings.Contains(content, "frontmatter:") {
		t.Errorf("generated config still exposes frontmatter family selection:\n%s", content)
	}
	if back.Usage.Enabled == nil || !*back.Usage.Enabled || back.Usage.Arguments || back.Usage.Memory == nil || !*back.Usage.Memory || back.Usage.CPU {
		t.Errorf("usage defaults = %+v", back.Usage)
	}
	if back.Search.Semantic || back.Search.SemanticBuild == nil || !*back.Search.SemanticBuild || back.Search.Model != "" {
		t.Errorf("search defaults = %+v", back.Search)
	}
	if back.Agent.Model != "" || len(back.Agent.Models) != 0 || back.Agent.Log != "" {
		t.Errorf("agent defaults = %+v", back.Agent)
	}

	declared := buildProjectConfigContent(&ProjectConfig{Project: "myapp", Group: "grp", SkipDirs: []string{"dist", ".next"}}, "")
	if err := yaml.Unmarshal([]byte(declared), &back); err != nil || strings.Join(back.SkipDirs, ",") != "dist,.next" {
		t.Errorf("a declared list must round-trip, got %+v (%v):\n%s", back.SkipDirs, err, declared)
	}
}

func TestProjectConfigRerunPreservesEverySupportedProperty(t *testing.T) {
	existing := &ProjectConfig{
		Project:  "existing",
		Group:    "platform",
		SkipDirs: []string{"dist"},
		Instructions: InstructionsConfig{
			Profiles: []string{"core", "ui"},
		},
		Research: []ResearchProviderConfig{{
			Provider: "exa", Endpoint: "https://research.example/api", Key: "existing-secret",
			KeyEnv: "EXA_KEY", KeyFile: "~/.config/exa-key",
		}},
		Usage: UsageConfig{Enabled: boolPointer(false), Arguments: true, Memory: boolPointer(false), CPU: true},
		Delegation: DelegationConfig{
			Agents: []DelegationAgentConfig{{
				Name: "worker", Adapter: "acp", ContractID: "worker-v1", MutationScope: []string{"cli/cmd/**"},
				ProbeRoot: "context/.tmp", Command: []string{"worker", "--mode", "work mode"}, Model: "worker/model",
				Roles: []string{"backend"}, Capabilities: []string{"file-read", "file-write"},
				AvailabilityGroup: "provider", Concurrency: 2, Cooldown: "30s",
			}},
			MaxAttempts: 3, MaxDuration: "20m", Trace: true,
			Groups: []DelegationGroupConfig{{Name: "provider", Concurrency: 4}},
			PermissionPolicy: []DelegationPermissionRule{{
				Capability: "file-write", Operation: "write", Scope: "cli/cmd/**", Decision: "ask", ValidFor: "5m",
			}},
		},
		Search: SearchConfig{Semantic: true, SemanticBuild: boolPointer(false), Model: "search/model"},
		Agent: ProjectAgentConfig{
			Command: []string{"agent", "--mode", "work mode"}, Model: "legacy/model",
			Models: []string{"provider/first", "provider/second"}, Log: "context/.tmp/acp-{session}.jsonl",
		},
	}
	cfg := defaultProjectConfig()
	cfg.fill(existing)

	rendered := buildProjectConfigContent(cfg, "")
	got := loadProjectConfigFromString(t, rendered)
	if !reflect.DeepEqual(got, existing) {
		t.Fatalf("rerun changed existing supported properties:\nwant: %#v\n got: %#v\nrendered:\n%s", existing, got, rendered)
	}
}

func TestBuildProjectConfigContentKeepsForeignKeys(t *testing.T) {
	previous := `project: old
group: oldgrp
agent:
  command: ["opencode", "acp"]
  model: "vendor/model"
# A note the project wrote.
custom:
  keep: true
`
	prior := loadProjectConfigFromString(t, previous)
	cfg := defaultProjectConfig()
	cfg.fill(prior)
	cfg.Project = "new"
	cfg.Group = "g"
	rendered := buildProjectConfigContent(cfg, previous)
	var back map[string]any
	if err := yaml.Unmarshal([]byte(rendered), &back); err != nil {
		t.Fatalf("the rendered config does not parse: %v\n%s", err, rendered)
	}
	if back["project"] != "new" {
		t.Errorf("the owned key was not replaced: %v", back["project"])
	}
	if _, ok := back["agent"]; !ok {
		t.Errorf("the managed block was erased:\n%s", rendered)
	}
	if !strings.Contains(rendered, "# A note the project wrote.") || back["custom"] == nil {
		t.Errorf("a comment was erased:\n%s", rendered)
	}
	if strings.Count(rendered, "agent:") != 1 {
		t.Errorf("a foreign block was duplicated:\n%s", rendered)
	}
}

// TestBuildProjectConfigContentRendersTheDeclaredProfiles pins the instructions
// block: it is owned by the renderer now, so the selection survives
// `agent init --force` through fill().
func TestBuildProjectConfigContentRendersTheDeclaredProfiles(t *testing.T) {
	cfg := &ProjectConfig{Project: "p", Group: "g"}
	cfg.fill(&ProjectConfig{Instructions: InstructionsConfig{Profiles: []string{"core", "ui", "roles"}}})

	rendered := buildProjectConfigContent(cfg, "")
	if !strings.Contains(rendered, "instructions:") {
		t.Fatalf("the selection does not render:\n%s", rendered)
	}
	var back ProjectConfig
	if err := yaml.Unmarshal([]byte(rendered), &back); err != nil {
		t.Fatalf("the rendered config does not parse: %v\n%s", err, rendered)
	}
	if got := strings.Join(back.Instructions.Profiles, ","); got != "core,ui,roles" {
		t.Fatalf("profiles round-trip as %q, want core,ui,roles", got)
	}

	coreOnly := buildProjectConfigContent(&ProjectConfig{Project: "p", Group: "g", Instructions: InstructionsConfig{Profiles: []string{"core"}}}, "")
	var coreBack ProjectConfig
	if err := yaml.Unmarshal([]byte(coreOnly), &coreBack); err != nil || strings.Join(coreBack.Instructions.Profiles, ",") != agentProfileCore {
		t.Errorf("a core-only selection must remain explicit, got %+v (%v):\n%s", coreBack.Instructions, err, coreOnly)
	}
}

func loadProjectConfigFromString(t *testing.T, content string) *ProjectConfig {
	t.Helper()
	var cfg ProjectConfig
	if err := yaml.Unmarshal([]byte(content), &cfg); err != nil {
		t.Fatalf("decode project config: %v", err)
	}
	return &cfg
}

func TestAgentInitForceKeepsForeignKeyBlocks(t *testing.T) {
	runInTempDir(t)
	before := "project: p\ngroup: g\nagent:\n  command: [\"opencode\", \"acp\"]\n  model: \"vendor/model\"\n"
	if err := os.WriteFile(".sdt.yaml", []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	execute(t, agentInitCmd, nil, "--project", "p", "--group", "g", "--yes", "--force")
	data, err := os.ReadFile(".sdt.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "agent:") || !strings.Contains(string(data), "vendor/model") {
		t.Fatalf("agent init --force erased a key it does not own:\n%s", data)
	}
}

func TestConfigInit(t *testing.T) {
	dir := runInTempDir(t)
	out := executeWithoutProject(t, configInitCmd, nil, "--project", "myapp", "--group", "grp")
	if !strings.Contains(string(out), ".sdt.yaml") {
		t.Errorf("unexpected config init output: %s", out)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".sdt.yaml"))
	for _, want := range []string{"project: myapp", "group: grp"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("expected %q in .sdt.yaml:\n%s", want, data)
		}
	}
	if strings.Contains(string(data), "project_id") || strings.Contains(string(data), "group_id") {
		t.Errorf("did not expect id fields in .sdt.yaml:\n%s", data)
	}
}

func TestConfigInitExisting(t *testing.T) {
	runInTempDir(t)
	writeTestFile(t, ".sdt.yaml", "project: old\n")
	shouldExitWithCode(t, 1, func() string {
		return string(executeWithoutProject(t, configInitCmd, nil, "--project", "p"))
	})
}

func TestConfigInitMissingProject(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(executeWithoutProject(t, configInitCmd, nil))
	})
}

func TestConfigShow(t *testing.T) {
	runInTempDir(t)
	writeTestFile(t, ".sdt.yaml", "project: myapp\ngroup: grp\n")
	out := execute(t, configShowCmd, nil, "--format", "json")
	var cfg ProjectConfig
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("invalid JSON from config show: %v\n%s", err, out)
	}
	if cfg.Project != "myapp" || cfg.Group != "grp" {
		t.Errorf("unexpected config: %+v", cfg)
	}
}

func TestConfigShowNotFound(t *testing.T) {
	runInIsolatedTempDir(t)
	err := executeRootForScopeTest("config", "show")
	if err == nil || !strings.Contains(err.Error(), "no SDT project found") {
		t.Fatalf("config show without a project error = %v", err)
	}
}

func TestLoadProjectConfigInvalid(t *testing.T) {
	runInTempDir(t)
	writeTestFile(t, ".sdt.yaml", "project: [unclosed\n")
	if cfg := loadProjectConfig(".sdt.yaml"); cfg != nil {
		t.Error("expected nil for invalid yaml")
	}
	if cfg := loadProjectConfig("missing.yaml"); cfg != nil {
		t.Error("expected nil for missing file")
	}
}

func TestDefaultProjectName(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := defaultProjectName(), filepath.Base(cwd); got != want {
		t.Errorf("expected unsuffixed directory basename %q, got %q", want, got)
	}
}

func TestProjectConfigFillNil(t *testing.T) {
	cfg := &ProjectConfig{Project: "p", Group: "g"}
	cfg.fill(nil)
	if cfg.Project != "p" || cfg.Group != "g" {
		t.Error("fill(nil) should preserve existing values")
	}
}
