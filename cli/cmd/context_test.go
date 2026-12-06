package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
)

// stubContextNow pins contextNow to a fixed timestamp for deterministic paths
// and restores it when the test finishes.
func stubContextNow(t *testing.T, fixed time.Time) {
	t.Helper()
	orig := contextNow
	contextNow = func() time.Time { return fixed }
	t.Cleanup(func() { contextNow = orig })
}

func TestContextPath(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	out := execute(t, contextPathCmd, nil, "--type", "worklog", "--slug", "Review Deps!")
	want := filepath.Join("context", "worklog", "20260806-070000-review-deps.md")
	if got := strings.TrimSpace(string(out)); got != want {
		t.Errorf("expected %q, got %q", want, got)
	}

	out = execute(t, contextPathCmd, nil, "--type", "plan")
	want = filepath.Join("context", "plan", "20260806-070000.md")
	if got := strings.TrimSpace(string(out)); got != want {
		t.Errorf("expected %q, got %q", want, got)
	}

	out = execute(t, contextPathCmd, nil, "--type", "analysis", "--slug", "backend-choice")
	want = filepath.Join("context", "analysis", "20260806-070000-backend-choice.md")
	if got := strings.TrimSpace(string(out)); got != want {
		t.Errorf("expected %q, got %q", want, got)
	}

	out = execute(t, contextPathCmd, nil, "--type", "proposal", "--slug", "prompt-provenance")
	want = filepath.Join("context", "proposals", "20260806-070000-prompt-provenance.md")
	if got := strings.TrimSpace(string(out)); got != want {
		t.Errorf("expected %q, got %q", want, got)
	}

	out = execute(t, contextPathCmd, nil, "--type", "prompt", "--slug", "deepsearch")
	want = filepath.Join("context", "prompts", "20260806-070000-deepsearch.md")
	if got := strings.TrimSpace(string(out)); got != want {
		t.Errorf("expected %q, got %q", want, got)
	}
}

func TestContextPathJSON(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	out := execute(t, contextPathCmd, nil, "--type", "plan", "--format", "json")
	var res contextPathResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if res.Type != "plan" {
		t.Errorf("unexpected type: %s", res.Type)
	}
	if !strings.HasSuffix(res.Path, "plan/20260806-070000.md") {
		t.Errorf("unexpected path: %s", res.Path)
	}
}

func TestContextPathMissingType(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextPathCmd, nil))
	})
}

func TestContextPathUnknownType(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextPathCmd, nil, "--type", "bogus"))
	})
}

func TestContextNew(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	out := execute(t, contextNewCmd, nil, "--type", "worklog", "--slug", "review-deps", "--context", "reviewed deps", "--input", "reviewed all deps")
	path := strings.TrimSpace(string(out))
	want := filepath.Join("context", "worklog", "20260806-070000-review-deps.md")
	if path != want {
		t.Errorf("expected %q, got %q", want, path)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("expected worklog file created: %v", err)
	}
	content := string(data)
	for _, want := range []string{
		"kind: worklog",
		"created: 2026-08-06T07:00:00Z",
		"context: reviewed deps",
		"reviewed all deps",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("expected %q in file:\n%s", want, content)
		}
	}
}

func TestContextNewProposalAndPrompt(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextNewCmd, nil, "--type", "proposal", "--title", "prompt provenance")
	proposalPath := filepath.Join(dir, "context", "proposals", "20260806-070000-prompt-provenance.md")
	proposal, err := os.ReadFile(proposalPath)
	if err != nil {
		t.Fatalf("expected proposal file: %v", err)
	}
	for _, want := range []string{"kind: proposal", "title: prompt provenance", "status: draft", "## Proposed design", "## Decision outcome"} {
		if !strings.Contains(string(proposal), want) {
			t.Errorf("expected proposal content %q:\n%s", want, proposal)
		}
	}

	// Unknown/removed type names are rejected on creation.
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextNewCmd, nil, "--type", "rfc", "--title", "unknown attempt"))
	})

	execute(t, contextNewCmd, nil, "--type", "prompt", "--title", "deepsearch")
	promptPath := filepath.Join(dir, "context", "prompts", "20260806-070000-deepsearch.md")
	prompt, err := os.ReadFile(promptPath)
	if err != nil {
		t.Fatalf("expected prompt file: %v", err)
	}
	for _, want := range []string{"kind: prompt", "title: deepsearch", "## Prompt", "## Runs", "| Model/tool |"} {
		if !strings.Contains(string(prompt), want) {
			t.Errorf("expected prompt content %q:\n%s", want, prompt)
		}
	}
}

func TestContextNewResearch(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextNewCmd, nil, "--type", "research", "--title", "vector backends")
	researchPath := filepath.Join(dir, "context", "research", "20260806-070000-vector-backends.md")
	research, err := os.ReadFile(researchPath)
	if err != nil {
		t.Fatalf("expected research file: %v", err)
	}
	for _, want := range []string{
		"kind: research",
		"title: vector backends",
		"subject: ",
		"status: draft",
		"created: 2026-08-06T07:00:00Z",
		"updated: 2026-08-06T07:00:00Z",
		"## Subject",
		"## Findings",
		"## Evidence",
		"## Feeds",
	} {
		if !strings.Contains(string(research), want) {
			t.Errorf("expected research content %q:\n%s", want, research)
		}
	}

	out := execute(t, contextPathCmd, nil, "--type", "research", "--slug", "vector-backends")
	want := filepath.Join("context", "research", "20260806-070000-vector-backends.md")
	if got := strings.TrimSpace(string(out)); got != want {
		t.Errorf("context path research = %q, want %q", got, want)
	}
}

func TestContextNewPlan(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextNewCmd, nil, "--type", "plan", "--slug", "ship-memory")
	data, err := os.ReadFile(filepath.Join(dir, "context", "plan", "20260806-070000-ship-memory.md"))
	if err != nil {
		t.Fatalf("expected plan created: %v", err)
	}
	if !strings.Contains(string(data), "kind: plan") {
		t.Errorf("expected kind: plan:\n%s", data)
	}
	if got := string(data); !strings.Contains(got, "## Review\n\n### Findings\n") {
		t.Errorf("new plan must expose the empty Review and Findings scaffold:\n%s", got)
	}
}

func TestContextNewQuotesContextWithColon(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	out := execute(t, contextNewCmd, nil, "--type", "worklog", "--slug", "colon-context", "--context", "Delta here: nested maps", "--input", "body")
	path := strings.TrimSpace(string(out))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("expected worklog file created: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, `context: "Delta here: nested maps"`) {
		t.Errorf("expected quoted context to avoid invalid YAML:\n%s", content)
	}
	fmBlock := strings.TrimSpace(strings.SplitN(content, "---", 3)[1])
	var fm struct {
		Kind    string `yaml:"kind"`
		Created string `yaml:"created"`
		Context string `yaml:"context"`
		Project string `yaml:"project"`
	}
	if err := yaml.Unmarshal([]byte(fmBlock), &fm); err != nil {
		t.Fatalf("frontmatter must parse as YAML: %v\n%s", err, fmBlock)
	}
	if fm.Kind != "worklog" || fm.Context != "Delta here: nested maps" {
		t.Errorf("unexpected frontmatter values: %+v", fm)
	}
}

func TestContextNewAnalysis(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextNewCmd, nil, "--type", "analysis", "--slug", "backend-choice", "--input", "body")
	data, err := os.ReadFile(filepath.Join(dir, "context", "analysis", "20260806-070000-backend-choice.md"))
	if err != nil {
		t.Fatalf("expected analysis created: %v", err)
	}
	for _, want := range []string{"kind: analysis", "body"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("expected %q in file:\n%s", want, data)
		}
	}
}

func TestContextNewExistingNoForce(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextNewCmd, nil, "--type", "notes", "--slug", "x", "--input", "first")
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextNewCmd, nil, "--type", "notes", "--slug", "x", "--input", "second"))
	})
}

func TestContextNewForce(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextNewCmd, nil, "--type", "notes", "--slug", "x", "--input", "first")
	out := execute(t, contextNewCmd, nil, "--type", "notes", "--slug", "x", "--input", "second", "--force")
	if !strings.Contains(string(out), "notes/20260806-070000-x.md") {
		t.Errorf("unexpected output: %s", out)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "context", "notes", "20260806-070000-x.md"))
	if !strings.Contains(string(data), "second") {
		t.Errorf("expected overwritten content:\n%s", data)
	}
}

func TestContextNewJSON(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	out := execute(t, contextNewCmd, nil, "--type", "worklog", "--slug", "x", "--format", "json")
	var res contextNewResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if res.Type != "worklog" || res.Status != statusCreated || res.Created == "" {
		t.Errorf("unexpected result: %+v", res)
	}
}

func TestContextNewInvalidType(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextNewCmd, nil, "--type", "tasks"))
	})
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextNewCmd, nil, "--type", "bogus"))
	})
}

func TestContextNewTitleDerivesSlug(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	out := execute(t, contextNewCmd, nil, "--type", "worklog", "--title", "Review Deps!")
	path := strings.TrimSpace(string(out))
	want := filepath.Join("context", "worklog", "20260806-070000-review-deps.md")
	if path != want {
		t.Errorf("expected %q, got %q", want, path)
	}
	content := mustReadFile(t, path)
	if !strings.Contains(content, "summary: "+ctxSummaryPlaceholder) {
		t.Errorf("expected placeholder summary, got:\n%s", content)
	}
}

func TestContextNewSummaryFlag(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextNewCmd, nil, "--type", "notes", "--slug", "x",
		"--summary", "A real summary")
	content := mustReadFile(t, filepath.Join("context", "notes", "20260806-070000-x.md"))
	if !strings.Contains(content, "summary: A real summary") {
		t.Errorf("expected --summary value, got:\n%s", content)
	}
}

func TestContextNewFullFrontmatter(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	writeCtxDoc(t, filepath.Join("context", "plan", "20260912-000000-pipeline.md"),
		"---\nkind: plan\nsummary: p\nstatus: active\n---\nbody\n")

	cases := []struct {
		typ    string
		flags  []string
		want   []string
		forbid []string
	}{
		{typ: "plan", want: []string{"kind: plan", "status: active", "created: 2026-08-06T07:00:00Z", "updated: 2026-08-06T07:00:00Z"}, forbid: []string{"created_at:"}},
		{typ: "analysis", flags: []string{"--title", "Backend Choice", "--objective", "memory"}, want: []string{"kind: analysis", "title: Backend Choice", "objective: memory", "status: draft", "updated: 2026-08-06T07:00:00Z"}, forbid: []string{"created_at:"}},
		{typ: "worklog", want: []string{"kind: worklog", "updated: 2026-08-06T07:00:00Z"}, forbid: []string{"created_at:", "status:"}},
		{typ: "notes", want: []string{"kind: notes", "created: 2026-08-06T07:00:00Z"}, forbid: []string{"created_at:", "status:", "updated:"}},
		{typ: "questions", want: []string{"kind: questions", "status: active", "updated: 2026-08-06T07:00:00Z"}, forbid: []string{"created_at:"}},
	}
	for _, c := range cases {
		args := append([]string{"--type", c.typ, "--slug", "x"}, c.flags...)
		execute(t, contextNewCmd, nil, args...)
		path := filepath.Join(dir, "context", c.typ, "20260806-070000-x.md")
		content := mustReadFile(t, path)
		for _, w := range c.want {
			if !strings.Contains(content, w) {
				t.Errorf("[%s] expected %q in frontmatter:\n%s", c.typ, w, content)
			}
		}
		for _, f := range c.forbid {
			if strings.Contains(content, f) {
				t.Errorf("[%s] did not expect %q:\n%s", c.typ, f, content)
			}
		}
		if !strings.Contains(content, "summary: "+ctxSummaryPlaceholder) {
			t.Errorf("[%s] expected placeholder summary:\n%s", c.typ, content)
		}
	}
}

func TestContextNewObjectiveFlag(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextNewCmd, nil, "--type", "analysis", "--slug", "x",
		"--objective", "memory-backend")
	content := mustReadFile(t, filepath.Join("context", "analysis", "20260806-070000-x.md"))
	if !strings.Contains(content, "objective: memory-backend") {
		t.Errorf("expected objective line:\n%s", content)
	}
}

func TestContextNewObjectiveNotAnalysis(t *testing.T) {
	runInTempDir(t)
	// notes now accept --objective (dead-end grouping); a type that does not
	// support it must still be rejected.
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextNewCmd, nil, "--type", "questions", "--slug", "x", "--objective", "viewer"))
	})
}

func TestContextNewObjectiveBadSlug(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextNewCmd, nil, "--type", "analysis", "--slug", "x", "--objective", "Memory Backend"))
	})
}

func TestContextNewStatusOverride(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextNewCmd, nil, "--type", "analysis", "--slug", "todo", "--status", "draft")
	content := mustReadFile(t, filepath.Join("context", "analysis", "20260806-070000-todo.md"))
	if !strings.Contains(content, "status: draft") {
		t.Errorf("expected status: draft:\n%s", content)
	}
}

func TestContextNewStatusDefaultsWhenOmitted(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	// The analysis default is `draft`: an analysis is started, then concluded.
	execute(t, contextNewCmd, nil, "--type", "analysis", "--slug", "probe")
	content := mustReadFile(t, filepath.Join("context", "analysis", "20260806-070000-probe.md"))
	if !strings.Contains(content, "status: draft") {
		t.Errorf("expected default status: draft:\n%s", content)
	}
}

func TestContextNewStatusDecision(t *testing.T) {
	runInTempDir(t)

	execute(t, contextNewCmd, nil, "--type", "decision", "--title", "Auth choice", "--status", "accepted")
	content := mustReadFile(t, filepath.Join("context", "decisions", "0001-auth-choice.md"))
	if !strings.Contains(content, "status: accepted") {
		t.Errorf("expected status: accepted:\n%s", content)
	}
}

func TestContextNewStatusInvalid(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextNewCmd, nil, "--type", "analysis", "--slug", "x", "--status", "bogus"))
	})
}

func TestContextNewStatusNoVocabulary(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextNewCmd, nil, "--type", "notes", "--slug", "x", "--status", "active"))
	})
}

func TestContextNewPlanObjective(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextNewCmd, nil, "--type", "plan", "--slug", "ship-memory", "--objective", "memory-backend")
	content := mustReadFile(t, filepath.Join("context", "plan", "20260806-070000-ship-memory.md"))
	if !strings.Contains(content, "objective: memory-backend") {
		t.Errorf("expected objective line on plan:\n%s", content)
	}
}

func TestContextNewPlanObjectiveFromSource(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextNewCmd, nil, "--type", "analysis", "--slug", "choice", "--objective", "memory-backend")
	execute(t, contextNewCmd, nil, "--type", "plan", "--slug", "ship-memory",
		"--source", "analysis/20260806-070000-choice.md")
	content := mustReadFile(t, filepath.Join("context", "plan", "20260806-070000-ship-memory.md"))
	for _, want := range []string{
		"objective: memory-backend",
		"links:\n  - analysis/20260806-070000-choice.md",
		"sources:\n  - analysis/20260806-070000-choice.md",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("expected %q in plan:\n%s", want, content)
		}
	}
}

func TestContextNewSourceWritesReferences(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextNewCmd, nil, "--type", "plan", "--slug", "p",
		"--source", "analysis/a.md", "--source", "analysis/b.md", "--objective", "obj")
	content := mustReadFile(t, filepath.Join("context", "plan", "20260806-070000-p.md"))
	for _, want := range []string{
		"links:\n  - analysis/a.md\n  - analysis/b.md",
		"sources:\n  - analysis/a.md\n  - analysis/b.md",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("expected %q in plan:\n%s", want, content)
		}
	}
}

func TestContextNewArchitecture(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	out := execute(t, contextNewCmd, nil, "--type", "architecture", "--title", "Config Loading", "--input", "body")
	path := strings.TrimSpace(string(out))
	want := filepath.Join("context", "architecture", "config-loading.md")
	if path != want {
		t.Errorf("expected %q, got %q", want, path)
	}
	content := mustReadFile(t, path)
	for _, w := range []string{
		"kind: architecture",
		"component: config-loading",
		"status: draft",
		"created: 2026-08-06T07:00:00Z",
		"updated: 2026-08-06T07:00:00Z",
	} {
		if !strings.Contains(content, w) {
			t.Errorf("expected %q in file:\n%s", w, content)
		}
	}
}

func TestContextNewArchitectureRequiresSlug(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextNewCmd, nil, "--type", "architecture"))
	})
}

func TestNextDecisionNumber(t *testing.T) {
	dir := runInTempDir(t)
	dec := filepath.Join(dir, "context", "decisions")

	// Empty / missing dir → 0001
	n, err := nextDecisionNumber()
	if err != nil {
		t.Fatal(err)
	}
	if n != "0001" {
		t.Errorf("empty dir: got %q, want 0001", n)
	}

	os.MkdirAll(dec, 0o750)
	writeCtxDoc(t, filepath.Join(dec, "0002-auth.md"), "---\nkind: decision\nsummary: s\n---\n")
	writeCtxDoc(t, filepath.Join(dec, "0004-temp.md"), "---\nkind: decision\nsummary: s\n---\n")
	writeCtxDoc(t, filepath.Join(dec, "README.md"), "not a decision\n")

	n, err = nextDecisionNumber()
	if err != nil {
		t.Fatal(err)
	}
	if n != "0005" {
		t.Errorf("max=4 → got %q, want 0005", n)
	}
}

func TestContextNewDecision(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	out := execute(t, contextNewCmd, nil, "--type", "decision", "--title", "Auth choice", "--summary", "Use JWT for auth")
	path := strings.TrimSpace(string(out))
	want := filepath.Join("context", "decisions", "0001-auth-choice.md")
	if path != want {
		t.Errorf("expected %q, got %q", want, path)
	}
	content := mustReadFile(t, path)
	for _, w := range []string{
		"kind: decision",
		"number: 0001",
		"title: Auth choice",
		"summary: Use JWT for auth",
		"status: proposed",
		"created: 2026-08-06T07:00:00Z",
		"links:",
	} {
		if !strings.Contains(content, w) {
			t.Errorf("expected %q in file:\n%s", w, content)
		}
	}
}

func TestContextNewDecisionAutoNumber(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	writeCtxDoc(t, filepath.Join("context", "decisions", "0003-legacy.md"), "---\nkind: decision\nsummary: l\n---\n")

	out := execute(t, contextNewCmd, nil, "--type", "decision", "--title", "Second", "--slug", "second-choice")
	path := strings.TrimSpace(string(out))
	want := filepath.Join("context", "decisions", "0004-second-choice.md")
	if path != want {
		t.Errorf("expected %q, got %q", want, path)
	}
	if num := mustReadFile(t, path); !strings.Contains(num, "number: 0004") {
		t.Errorf("expected number 0004:\n%s", num)
	}
}

func TestContextNewDecisionNumberOverride(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	out := execute(t, contextNewCmd, nil, "--type", "decision", "--title", "M", "--slug", "m", "--number", "0007")
	path := strings.TrimSpace(string(out))
	if !strings.HasSuffix(path, "0007-m.md") {
		t.Errorf("expected 0007-m.md, got %q", path)
	}
}

func TestContextNewDecisionRequiresSlug(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextNewCmd, nil, "--type", "decision"))
	})
}

func TestContextNewDecisionBadNumber(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextNewCmd, nil, "--type", "decision", "--title", "X", "--slug", "x", "--number", "7"))
	})
}

func TestContextPathDecision(t *testing.T) {
	runInTempDir(t)
	out := execute(t, contextPathCmd, nil, "--type", "decision", "--number", "0009", "--slug", "choice")
	path := strings.TrimSpace(string(out))
	want := filepath.Join("context", "decisions", "0009-choice.md")
	if path != want {
		t.Errorf("expected %q, got %q", want, path)
	}
}

func TestContextPathDecisionRequiresNumber(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextPathCmd, nil, "--type", "decision", "--slug", "x"))
	})
}

func TestContextPathDecisionBadNumber(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextPathCmd, nil, "--type", "decision", "--number", "42", "--slug", "x"))
	})
}

func TestContextNewLintClean(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	for _, typ := range []string{"plan", "analysis", "worklog", "notes", "questions", "architecture"} {
		execute(t, contextNewCmd, nil, "--type", typ, "--title", "Lint Clean "+typ,
			"--summary", "bootstrap check")
	}
	out := execute(t, contextLintCmd, nil, "--limit", "0")
	for _, it := range lintIssues(t) {
		if it.Priority == ctxLintCritical {
			t.Errorf("lint CRITICAL on bootstrapped files:\n%s", out)
			break
		}
	}
}

func TestContextNewEditNoEditor(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextNewCmd, nil, "--type", "notes", "--slug", "x", "--edit"))
	})
}

func TestContextList(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	out := execute(t, contextListCmd, nil, "--type", "worklog")
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("expected empty list, got %q", out)
	}

	execute(t, contextNewCmd, nil, "--type", "worklog", "--slug", "a")
	execute(t, contextNewCmd, nil, "--type", "worklog", "--slug", "b")
	out = execute(t, contextListCmd, nil, "--type", "worklog")
	lines := strings.Fields(string(out))
	if len(lines) != 2 {
		t.Fatalf("expected 2 files, got %q", out)
	}
	wantA := filepath.Join("context", "worklog", "20260806-070000-a.md")
	if lines[0] != wantA {
		t.Errorf("expected %q, got %q", wantA, lines[0])
	}
}

func TestContextListJSON(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	execute(t, contextNewCmd, nil, "--type", "plan", "--slug", "a")
	execute(t, contextNewCmd, nil, "--type", "plan", "--slug", "b")

	out := execute(t, contextListCmd, nil, "--type", "plan", "--format", "json")
	var files []string
	if err := json.Unmarshal(out, &files); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if len(files) != 2 {
		t.Fatalf("expected 2 files, got %d", len(files))
	}
	if filepath.Base(files[0]) != "20260806-070000-a.md" {
		t.Errorf("unexpected first file: %s", files[0])
	}
}

func TestSanitizeSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Review Deps!":   "review-deps",
		"  ship-Memory ": "ship-memory",
		"a--b__c":        "a--b-c",
		"---":            "",
		"2026-08-06":     "2026-08-06",
	} {
		if got := sanitizeSlug(in); got != want {
			t.Errorf("sanitizeSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseTaskItems(t *testing.T) {
	content := "---\nkind: tasks\n---\n\n- [ ] step one\n- [x] step two\n- [~] step three\n- [!] step four\n- [ ] step five\n"
	items := parseTaskItems(content)
	if len(items) != 5 {
		t.Fatalf("expected 5 items, got %d", len(items))
	}
	for i, want := range []string{taskStatusTodo, taskStatusDone, taskStatusWip, taskStatusBlocked, taskStatusTodo} {
		if items[i].Status != want {
			t.Errorf("item %d status = %q, want %q", i, items[i].Status, want)
		}
		if items[i].Line != i+1 {
			t.Errorf("item %d line = %d, want %d", i, items[i].Line, i+1)
		}
	}
	if items[3].Text != "step four" {
		t.Errorf("unexpected text: %q", items[3].Text)
	}
}

func TestUpdateTaskStatus(t *testing.T) {
	content := "- [ ] one\n- [ ] two\n"
	got, err := updateChecklistItem(content, "2", taskStatusDone, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "- [x] two") {
		t.Errorf("expected done marker:\n%s", got)
	}

	got, err = updateChecklistItem(content, "1", taskStatusBlock, "no dep")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "- [!] one (blocked: no dep)") {
		t.Errorf("expected blocked marker with reason:\n%s", got)
	}

	if _, err := updateChecklistItem(content, "c5", taskStatusDone, ""); err == nil {
		t.Error("expected error for out of range id")
	}
}

func TestFrontmatterField(t *testing.T) {
	if got := frontmatterField("---\nobjective: ship feature\n---\n", "objective"); got != "ship feature" {
		t.Errorf("unexpected objective: %q", got)
	}
	if got := frontmatterField("no frontmatter\n", "objective"); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
	if got := frontmatterField("---\nstatus completed\n---\nstatus in body\n", "status"); got != "completed" {
		t.Errorf("malformed frontmatter status = %q, want completed", got)
	}
}

func TestSetTaskFileStatusRepairsMalformedFrontmatterOnly(t *testing.T) {
	content := "---\nkind: tasks\nstatus completed\nupdated: 2026-01-01T00:00:00Z\n---\nstatus in body\n"
	got := setTaskFileStatus(content, taskFileStatusArchived)
	if want := "status: archived"; !strings.Contains(got, want) {
		t.Fatalf("status update did not repair malformed frontmatter: %s", got)
	}
	if frontmatterField(got, "status") != taskFileStatusArchived {
		t.Fatalf("frontmatter status = %q, want %q", frontmatterField(got, "status"), taskFileStatusArchived)
	}
	if !strings.HasSuffix(got, "---\nstatus in body\n") {
		t.Fatalf("status update changed body prose: %q", got)
	}
}

func TestContextTaskLifecycle(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	tasks := func() string {
		return filepath.Join(dir, "context", "tasks", "20260806-070000-custom.md")
	}

	// No plan can be resolved → error.
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextTaskListCmd, nil))
	})

	// No active plan and no --plan → error.
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextTaskListCmd, nil, "--phase", "1"))
	})

	out := execute(t, contextTaskAddCmd, nil, "build feature", "--phase", "1", "--plan", "custom")
	if strings.TrimSpace(string(out)) != "c1" {
		t.Errorf("expected id c1, got %q", out)
	}

	execute(t, contextTaskAddCmd, nil, "test feature", "--phase", "1", "--plan", "custom")
	execute(t, contextTaskAddCmd, nil, "release feature", "--phase", "1", "--plan", "custom")

	out = execute(t, contextTaskListCmd, nil, "--phase", "1", "--plan", "custom", "--format", "json")
	var items []taskItem
	if err := json.Unmarshal(out, &items); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if len(items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(items))
	}

	execute(t, contextTaskDoneCmd, nil, "1", "--phase", "1", "--plan", "custom")
	execute(t, contextTaskBlockCmd, nil, "3", "--phase", "1", "--plan", "custom", "--reason", "ci broken")
	execute(t, contextTaskWipCmd, nil, "2", "--phase", "1", "--plan", "custom")

	items = parseTaskItems(mustReadFile(t, tasks()))
	want := []string{taskStatusDone, taskStatusWip, taskStatusBlocked}
	for i, w := range want {
		if items[i].Status != w {
			t.Errorf("item %d status = %q, want %q", i, items[i].Status, w)
		}
	}
	if !strings.Contains(mustReadFile(t, tasks()), "blocked: ci broken") {
		t.Error("expected block reason in task file")
	}
}

// ambiguousTaskFile writes a whole-plan task file whose two phases reuse the
// same anchors, and returns its path.
func ambiguousTaskFile(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "context", "tasks", "20260101-000000-custom.md")
	writeTestFile(t, p, `---
kind: tasks
uid: 01a0e43d-a000-7000-a000-000000000003
summary: "duplicate anchors"
status: pending
created: 2026-01-01T00:00:00Z
updated: 2026-01-01T00:00:00Z
project: p
---

## Phase 1

- [ ] a1 <!-- c1 -->

## Phase 2

- [ ] b1 <!-- c1 -->
`)
	return p
}

// TestTaskListAnnotatesAmbiguousIDs: a repeated anchor id is surfaced in the
// list output instead of looking like a unique id.
func TestTaskListAnnotatesAmbiguousIDs(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	ambiguousTaskFile(t, dir)

	out := string(execute(t, contextTaskListCmd, nil, "--plan", "custom"))
	if !strings.Contains(out, "c1 (ambiguous)") {
		t.Errorf("list should annotate the ambiguous id:\n%s", out)
	}
}

// TestTaskDoneRefusesAmbiguousIDAcrossPhases is the regression for the reported
// symptom: `task done <id> --phase <n>` must not mutate another phase's item.
func TestTaskDoneRefusesAmbiguousIDAcrossPhases(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	p := ambiguousTaskFile(t, dir)
	before := mustReadFile(t, p)

	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextTaskDoneCmd, nil, "c1", "--phase", "2", "--plan", "custom"))
	})
	if after := mustReadFile(t, p); after != before {
		t.Errorf("an ambiguous `done` must not write:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestTaskFileFor(t *testing.T) {
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	cases := []struct{ phase, plan, want string }{
		{"1", "20260911-062956-plan-sample-pipeline.md", "20260806-070000-plan-sample-pipeline.md"},
		{"1A", "20260911-062956-plan-sample-pipeline.md", "20260806-070000-plan-sample-pipeline.md"},
		{"2", "20260912-000000-pipeline.md", "20260806-070000-pipeline.md"},
		{"1", "custom", "20260806-070000-custom.md"},
		{"", "custom", "20260806-070000-custom.md"},
	}
	for _, c := range cases {
		got := taskFileFor(c.phase, c.plan)
		want := filepath.Join("context", "tasks", c.want)
		if got != want {
			t.Errorf("taskFileFor(%q, %q) = %q, want %q", c.phase, c.plan, got, want)
		}
	}
}

func TestContextTaskFileStatusTransitions(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	file := func() string {
		return filepath.Join(dir, "context", "tasks", "20260806-070000-custom.md")
	}
	status := func() string {
		return frontmatterField(mustReadFile(t, file()), "status")
	}

	execute(t, contextTaskAddCmd, nil, "one", "--phase", "1", "--plan", "custom")
	execute(t, contextTaskAddCmd, nil, "two", "--phase", "1", "--plan", "custom")
	execute(t, contextTaskAddCmd, nil, "three", "--phase", "1", "--plan", "custom")
	if got := status(); got != taskFileStatusPending {
		t.Fatalf("create status = %q, want %q", got, taskFileStatusPending)
	}

	execute(t, contextTaskWipCmd, nil, "1", "--phase", "1", "--plan", "custom")
	if got := status(); got != taskFileStatusInProgress {
		t.Fatalf("wip status = %q, want %q", got, taskFileStatusInProgress)
	}
	execute(t, contextTaskDoneCmd, nil, "1", "--phase", "1", "--plan", "custom")
	if got := status(); got != taskFileStatusInProgress {
		t.Fatalf("done-while-open status = %q, want %q", got, taskFileStatusInProgress)
	}
	execute(t, contextTaskDoneCmd, nil, "2", "--phase", "1", "--plan", "custom")
	execute(t, contextTaskDoneCmd, nil, "3", "--phase", "1", "--plan", "custom")
	if got := status(); got != taskFileStatusCompleted {
		t.Fatalf("done-all status = %q, want %q", got, taskFileStatusCompleted)
	}
}

func TestTaskSlugFromPlan(t *testing.T) {
	for in, want := range map[string]string{
		"20260911-062956-plan-sample-pipeline.md": "plan-sample-pipeline",
		"20260912-000000-pipeline.md":             "pipeline",
		"custom":                                  "custom",
		"custom.md":                               "custom",
		"context/plan/20260911-062956-plan-sample-pipeline.md": "plan-sample-pipeline",
		"plan/20260912-000000-pipeline.md":                     "pipeline",
	} {
		if got := taskSlugFromPlan(in); got != want {
			t.Errorf("taskSlugFromPlan(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTaskFileForResolution(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2029, 1, 1, 0, 0, 0, 0, time.UTC))
	existing := filepath.Join("context", "tasks", "20290101-000000-x-phase-1.md")
	writeCtxDoc(t, existing, "---\nkind: tasks\nsummary: t\n---\n")
	// Existing file wins over a now-based name (keeps creation-time prefix).
	if got := taskFileFor("1", "x"); got != existing {
		t.Errorf("expected existing phase file, got %q", got)
	}
	// Alphanumeric phase and real plan slug both resolve.
	other := filepath.Join("context", "tasks", "20260806-070000-plan-sample-pipeline-phase-2b.md")
	writeCtxDoc(t, other, "---\nkind: tasks\nsummary: t\n---\n")
	if got := taskFileFor("2B", "20260911-062956-plan-sample-pipeline.md"); got != other {
		t.Errorf("expected resolved alphanumeric phase file, got %q", got)
	}
}

func TestContextPathTasks(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	out := execute(t, contextPathCmd, nil, "--type", "tasks", "--phase", "2",
		"--plan", "20260911-062956-plan-sample-pipeline.md")
	got := strings.TrimSpace(string(out))
	want := filepath.Join("context", "tasks", "20260806-070000-plan-sample-pipeline.md")
	if got != want {
		t.Errorf("expected %q, got %q", want, got)
	}
}

func TestContextPathTasksNoPhaseWholePlan(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	out := execute(t, contextPathCmd, nil, "--type", "tasks", "--plan", "custom")
	got := strings.TrimSpace(string(out))
	want := filepath.Join("context", "tasks", "20260806-070000-custom.md")
	if got != want {
		t.Errorf("expected whole-plan path %q, got %q", want, got)
	}
}

func TestContextPathTasksStream(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	out := execute(t, contextPathCmd, nil, "--type", "tasks", "--stream", "backend", "--plan", "custom")
	got := strings.TrimSpace(string(out))
	want := filepath.Join("context", "tasks", "20260806-070000-custom-backend.md")
	if got != want {
		t.Errorf("expected stream path %q, got %q", want, got)
	}
}

func TestContextTaskAddAutoPlan(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	writeCtxDoc(t, filepath.Join("context", "plan", "20260912-000000-pipeline.md"),
		"---\nkind: plan\nsummary: p\nstatus: active\n---\nbody\n")

	execute(t, contextTaskAddCmd, nil, "cd", "--phase", "1")
	file := filepath.Join(dir, "context", "tasks", "20260806-070000-pipeline.md")
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("expected auto-plan task file: %v", err)
	}
	content := mustReadFile(t, file)
	if !strings.Contains(content, "links:\n  - plan/20260912-000000-pipeline.md") {
		t.Errorf("expected auto plan link:\n%s", content)
	}
}

func TestContextTaskInvalidID(t *testing.T) {
	runInTempDir(t)
	execute(t, contextTaskAddCmd, nil, "step", "--phase", "1", "--plan", "custom")
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextTaskDoneCmd, nil, "abc", "--phase", "1", "--plan", "custom"))
	})
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextTaskDoneCmd, nil, "9", "--phase", "1", "--plan", "custom"))
	})
}

func TestContextTaskAddEmpty(t *testing.T) {
	runInTempDir(t)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextTaskAddCmd, nil, "   "))
	})
}

func TestContextTaskAddFrontmatterConvention(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	// An active plan exists → generated checklist must link it (links+sources).
	// The uid is what the CLI stamps on creation and what the typed parent
	// relation resolves, so a plan without one is not a state `sdt context new`
	// can produce.
	writeCtxDoc(t, filepath.Join("context", "plan", "20260912-000000-pipeline.md"),
		"---\nkind: plan\nuid: 01a0e43d-a762-7bb6-a5e1-745dc26fd167\nanalysis_id: 01a0fae3-c14a-754f-bc67-e7b861b7f884\nsummary: p\nstatus: active\n---\nbody\n")
	execute(t, contextTaskAddCmd, nil, "step one", "--phase", "demo",
		"--summary", "Demo checklist")

	content := mustReadFile(t, filepath.Join(dir, "context", "tasks", "20260806-070000-pipeline.md"))
	for _, want := range []string{
		"kind: tasks",
		"summary: Demo checklist",
		"status: pending",
		"created: 2026-08-06T07:00:00Z",
		"updated: 2026-08-06T07:00:00Z",
		"links:\n  - plan/20260912-000000-pipeline.md",
		"sources:\n  - plan/20260912-000000-pipeline.md",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("expected %q in generated task frontmatter:\n%s", want, content)
		}
	}
	for _, forbid := range []string{"objective:", "created_at:", "phase: demo", "phases: ["} {
		if strings.Contains(content, forbid) {
			t.Errorf("did not expect %q in generated whole-plan task frontmatter:\n%s", forbid, content)
		}
	}

	// Default summary derives from the phase when --summary is omitted; a
	// standalone slug with no plan file gets no links/sources.
	execute(t, contextTaskAddCmd, nil, "step two", "--phase", "other", "--plan", "standalone")
	other := mustReadFile(t, filepath.Join(dir, "context", "tasks", "20260806-070000-standalone.md"))
	if !strings.Contains(other, "summary: Task checklist for phase other") {
		t.Errorf("expected derived default summary, got:\n%s", other)
	}

	// lint must not flag the CLI-generated plan-linked checklist.
	out := execute(t, contextLintCmd, nil)
	if strings.Contains(string(out), "context/tasks/20260806-070000-pipeline.md") {
		t.Errorf("lint flagged CLI-generated task file:\n%s", out)
	}
}

func TestBuildTaskFrontmatterPhasesList(t *testing.T) {
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	got := buildTaskFrontmatter("proj", "split checklist", "", []string{"1", "2"})
	if !strings.Contains(got, "phases: [1, 2]") {
		t.Errorf("expected phases list in frontmatter:\n%s", got)
	}
	if strings.Contains(got, "\nphase:") {
		t.Errorf("split file must not carry a scalar phase:\n%s", got)
	}
}

func TestContextTaskPhaseSections(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	file := func() string {
		return filepath.Join(dir, "context", "tasks", "20260806-070000-custom.md")
	}

	execute(t, contextTaskAddCmd, nil, "phase one a", "--phase", "1", "--plan", "custom")
	execute(t, contextTaskAddCmd, nil, "phase two b", "--phase", "2", "--plan", "custom")
	execute(t, contextTaskAddCmd, nil, "phase one c", "--phase", "1", "--plan", "custom")
	execute(t, contextTaskAddCmd, nil, "flat item", "--plan", "custom")

	content := mustReadFile(t, file())
	i1 := strings.Index(content, "## Phase 1")
	i2 := strings.Index(content, "## Phase 2")
	ia := strings.Index(content, "phase one a")
	ic := strings.Index(content, "phase one c")
	ib := strings.Index(content, "phase two b")
	flat := strings.Index(content, "flat item")
	ordered := flat < i1 && i1 < ia && ia < ic && ic < i2 && i2 < ib
	if i1 < 0 || i2 < 0 || !ordered {
		t.Fatalf("phase sections out of order:\n%s", content)
	}

	list := func(phase string) []taskItem {
		out := execute(t, contextTaskListCmd, nil, "--phase", phase, "--plan", "custom", "--format", "json")
		var items []taskItem
		if err := json.Unmarshal(out, &items); err != nil {
			t.Fatalf("invalid JSON (%s): %v\n%s", phase, err, out)
		}
		return items
	}
	if got := len(list("1")); got != 2 {
		t.Errorf("phase 1 list = %d items, want 2", got)
	}
	if got := list("2"); len(got) != 1 || got[0].Text != "phase two b" {
		t.Errorf("phase 2 list = %+v, want [phase two b]", got)
	}
	if got := len(list("")); got != 4 {
		t.Errorf("whole-file list = %d items, want 4", got)
	}

	// A verb addresses an item by id across sections.
	bID := list("2")[0].ID
	execute(t, contextTaskDoneCmd, nil, bID, "--phase", "2", "--plan", "custom")
	if got := list("2")[0].Status; got != taskStatusDone {
		t.Errorf("phase 2 item status = %q, want %q", got, taskStatusDone)
	}

	// Review writes the file-level block.
	execute(t, contextTaskReviewCmd, nil, "--phase", "1", "--plan", "custom",
		"--input", "phase sections reviewed (CONFIRMED)")
	if !strings.Contains(mustReadFile(t, file()), "## Review") {
		t.Errorf("expected file-level ## Review block:\n%s", mustReadFile(t, file()))
	}
}

func TestContextTaskStreamFile(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))
	// A legacy phase file already exists for the same plan.
	writeCtxDoc(t, "context/tasks/20260806-070000-custom-phase-1.md",
		"---\nkind: tasks\nsummary: legacy\nphase: 1\nstatus: pending\n---\n\n- [ ] legacy item\n")

	execute(t, contextTaskAddCmd, nil, "stream step", "--stream", "backend", "--phase", "1", "--plan", "custom")
	streamFile := filepath.Join(dir, "context", "tasks", "20260806-070000-custom-backend.md")
	if _, err := os.Stat(streamFile); err != nil {
		t.Fatalf("expected stream file: %v", err)
	}
	if !strings.Contains(mustReadFile(t, streamFile), "stream step") {
		t.Errorf("stream file missing item:\n%s", mustReadFile(t, streamFile))
	}

	// Precedence: the named stream wins over the legacy phase file.
	out := execute(t, contextTaskListCmd, nil, "--stream", "backend", "--phase", "1", "--plan", "custom", "--format", "json")
	if !strings.Contains(string(out), "stream step") || strings.Contains(string(out), "legacy item") {
		t.Errorf("expected the stream file to win over the phase file:\n%s", out)
	}
}

func TestTaskCoverageFor(t *testing.T) {
	sections := taskCoverageFor("---\nkind: tasks\nphases: [1, 2]\n---\n\n- [ ] step\n",
		"context/tasks/20260101-000000-custom.md")
	if !sections.usesSections || !sections.covers["1"] || !sections.covers["2"] {
		t.Errorf("phases list coverage = %+v, want sections covering 1 and 2", sections)
	}

	legacy := taskCoverageFor("---\nkind: tasks\nphase: 3\n---\n",
		"context/tasks/20260101-000000-custom-phase-3.md")
	if legacy.usesSections || !legacy.covers["3"] {
		t.Errorf("legacy coverage = %+v, want phase 3 without sections", legacy)
	}
}

func TestContextTaskAddWritesNoPhaseOrObjective(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 8, 6, 7, 0, 0, 0, time.UTC))

	execute(t, contextTaskAddCmd, nil, "step", "--phase", "3a", "--plan", "custom")
	content := mustReadFile(t, filepath.Join("context", "tasks", "20260806-070000-custom.md"))
	if strings.Contains(content, "phase:") {
		t.Errorf("whole-plan file must not carry a scalar phase:\n%s", content)
	}
	if strings.Contains(content, "objective:") {
		t.Errorf("task file must not carry objective (inherited from the plan):\n%s", content)
	}
}

func TestAgentBlockReferencesContextCommands(t *testing.T) {
	block := agentBlockInstructions("", "")
	for _, want := range []string{
		"sdt context reindex",
		"sdt context lint",
		"sdt context task",
		"task file exists only to split",
		"context/essentials.md",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("expected %q in agent block", want)
		}
	}
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
