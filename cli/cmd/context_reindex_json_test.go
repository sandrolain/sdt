package cmd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestBuildIndexJSONValid(t *testing.T) {
	runInTempDir(t)
	writeContextDoc(t, "analysis/x.md", "---\nkind: analysis\nstatus: active\ntitle: T\nobjective: obj-a\ntopics: [cli, docs]\ncategories: [new-feature]\nsummary: S\n---\nbody\n")
	writeContextDoc(t, "plan/y.md", "---\nkind: plan\nstatus: active\nobjective: obj-a\nsummary: P\n---\nbody\n")

	out, err := buildIndexJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !gjson.Valid(out) {
		t.Fatalf("invalid JSON:\n%s", out)
	}

	got := gjson.Get(out, `documents.#(objective=="obj-a")#.path`).Array()
	if len(got) != 2 {
		t.Errorf("objective query = %v, want 2 docs", got)
	}
	topics := gjson.Get(out, `documents.#(path=="analysis/x.md").topics`).Array()
	if len(topics) != 2 || topics[0].String() != "cli" {
		t.Errorf("topics = %v", topics)
	}
	cats := gjson.Get(out, `documents.#(path=="analysis/x.md").categories`).Array()
	if len(cats) != 1 || cats[0].String() != "new-feature" {
		t.Errorf("categories = %v", cats)
	}
}

func TestReindexLintReportsBothStages(t *testing.T) {
	runInTempDir(t)
	writeContextDoc(t, "analysis/x.md", "---\nkind: analysis\nstatus: active\nsummary: S\n---\nbody\n")
	out := string(execute(t, contextReindexCmd, nil, "--lint", "--format", "json"))
	var report ctxReindexLintReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode combined report: %v\n%s", err, out)
	}
	if report.ReindexStatus != "passed" || report.LintStatus != "passed" {
		t.Fatalf("combined result = %#v", report)
	}
}

func TestReindexLintSupportsYAML(t *testing.T) {
	runInTempDir(t)
	out := string(execute(t, contextReindexCmd, nil, "--lint", "--format", "yaml"))
	if !strings.Contains(out, "reindex_status: passed") || !strings.Contains(out, "lint_status: passed") {
		t.Fatalf("YAML combined report = %s", out)
	}
}

func TestReindexLintTextUsesOneAggregateSummary(t *testing.T) {
	runInTempDir(t)
	writeContextDoc(t, "proposals/bad.md", "---\nkind: proposal\nsummary: Missing required title and dates\n---\nbody\n")
	var out string
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, contextReindexCmd, nil, "--lint"))
		return out
	})
	if got := strings.Count(out, "[summary]"); got != 1 {
		t.Fatalf("wanted one aggregate lint summary, got %d:\n%s", got, out)
	}
	if !strings.Contains(out, "6 total") {
		t.Fatalf("expected all lint findings in aggregate summary:\n%s", out)
	}
}

func TestReindexLintTextSummarizesEmptyFindings(t *testing.T) {
	runInTempDir(t)
	out := string(execute(t, contextReindexCmd, nil, "--lint"))
	if got := strings.Count(out, "[summary]"); got != 1 || !strings.Contains(out, "0 total") {
		t.Fatalf("empty lint report should include one zero-count summary:\n%s", out)
	}
}

func TestReindexLintSkipsLintWhenReindexFails(t *testing.T) {
	runInTempDir(t)
	if err := os.MkdirAll(sdtContextIndex, 0o755); err != nil {
		t.Fatal(err)
	}
	var out string
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, contextReindexCmd, nil, "--lint", "--format", "json"))
		return out
	})
	var report ctxReindexLintReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode combined report: %v\n%s", err, out)
	}
	if report.ReindexStatus != "failed" || report.LintStatus != "skipped" {
		t.Fatalf("failed reindex result = %#v", report)
	}
}

func TestReindexLintReportsLintFailure(t *testing.T) {
	runInTempDir(t)
	writeContextDoc(t, "proposals/bad.md", "---\nkind: proposal\nsummary: Missing required title and dates\n---\nbody\n")
	var out string
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, contextReindexCmd, nil, "--lint", "--format", "json"))
		return out
	})
	var report ctxReindexLintReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode combined report: %v\n%s", err, out)
	}
	if report.ReindexStatus != "passed" || report.LintStatus != "failed" || len(report.Findings) == 0 {
		t.Fatalf("failed lint result = %#v", report)
	}
}

func TestContextEditReindexLintAfterWriteAndSkipsDryRun(t *testing.T) {
	path := editProbeFixture(t)
	dry := string(execute(t, contextEditCmd, nil, path, "--input", "## Phase 1\nnew\n", "--dry-run", "--reindex-lint"))
	if !strings.Contains(dry, "+new") || strings.Contains(dry, "reindex_status") {
		t.Fatalf("dry-run validation should be skipped: %s", dry)
	}
	if !strings.Contains(readDoc(t, path), "old work") {
		t.Fatal("dry-run changed the document")
	}

	// A real write runs validation and records both stages in structured output.
	out := string(execute(t, contextEditCmd, nil, path, "--input", "## Phase 1\nnew\n", "--reindex-lint", "--format", "json"))
	if !strings.Contains(out, `"validation"`) || !strings.Contains(out, `"lint_status": "passed"`) {
		t.Fatalf("missing post-write validation report: %s", out)
	}
	if !strings.Contains(readDoc(t, path), "new") {
		t.Fatal("successful edit was not preserved")
	}
}

func TestContextEditReindexLintSkipsUnchangedAndRejectedRevision(t *testing.T) {
	path := editProbeFixture(t)
	unchanged := string(execute(t, contextEditCmd, nil, path, "--input", "## Phase 1\nold work\n\n## Phase 2\nmore\n", "--reindex-lint"))
	if !strings.Contains(unchanged, "no change") || strings.Contains(unchanged, "reindex_status") {
		t.Fatalf("unchanged edit should skip validation: %s", unchanged)
	}
	before := readDoc(t, path)
	var rejected string
	shouldExitWithCode(t, 1, func() string {
		rejected = string(execute(t, contextEditCmd, nil, path, "--input", "## Phase 1\nproposal\n", "--reindex-lint", "--expect-sha256", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
		return rejected
	})
	if strings.Contains(rejected, "reindex_status") || readDoc(t, path) != before {
		t.Fatalf("rejected revision ran validation or changed the document: %s", rejected)
	}
}

func TestContextEditReindexLintPreservesWriteWhenLintFails(t *testing.T) {
	path := editProbeFixture(t)
	writeContextDoc(t, "proposals/bad.md", "---\nkind: proposal\nsummary: Missing required title and dates\n---\nbody\n")
	var out string
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, contextEditCmd, nil, path, "--input", "## Phase 1\nwritten\n", "--reindex-lint", "--format", "json"))
		return out
	})
	var result contextEditResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode edit result: %v\n%s", err, out)
	}
	if result.Validation == nil || result.Validation.ReindexStatus != "passed" || result.Validation.LintStatus != "failed" {
		t.Fatalf("missing lint failure report: %#v", result)
	}
	if !strings.Contains(readDoc(t, path), "written") {
		t.Fatal("post-write lint failure rolled back the document")
	}
}

func TestContextNewReindexLintPreservesWrittenDocumentOnFailure(t *testing.T) {
	runInTempDir(t)
	if err := os.MkdirAll(sdtContextIndex, 0o755); err != nil {
		t.Fatal(err)
	}
	var out string
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, contextNewCmd, nil, "--type", "worklog", "--slug", "post-write", "--reindex-lint", "--format", "json"))
		return out
	})
	var result contextNewResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode new result: %v\n%s", err, out)
	}
	if result.Validation == nil || result.Validation.ReindexStatus != "failed" || result.Validation.LintStatus != "skipped" {
		t.Fatalf("missing post-write failure details: %#v", result)
	}
	if _, err := os.Stat(result.Path); err != nil {
		t.Fatalf("new document was not preserved: %v", err)
	}
}

func TestContextNewReindexLintAfterWrite(t *testing.T) {
	runInTempDir(t)
	out := string(execute(t, contextNewCmd, nil, "--type", "worklog", "--slug", "validated", "--reindex-lint", "--format", "json"))
	var result contextNewResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode new result: %v\n%s", err, out)
	}
	if result.Validation == nil || result.Validation.ReindexStatus != "passed" || result.Validation.LintStatus != "passed" {
		t.Fatalf("missing successful post-write validation: %#v", result)
	}
	if _, err := os.Stat(result.Path); err != nil {
		t.Fatalf("new document missing after validation: %v", err)
	}
}

func TestReindexWritesBothAndLeavesMarkdownIdentical(t *testing.T) {
	runInTempDir(t)
	writeContextDoc(t, "analysis/x.md", "---\nkind: analysis\nstatus: active\nsummary: S\n---\nbody\n")

	mdBefore, err := buildIndex()
	if err != nil {
		t.Fatal(err)
	}
	execute(t, contextReindexCmd, nil)

	md, err := os.ReadFile(sdtContextIndex)
	if err != nil {
		t.Fatal(err)
	}
	if string(md) != mdBefore {
		t.Error("context/index.md changed beyond the JSON addition")
	}
	if _, err := os.Stat(ctxIndexJSONPath); err != nil {
		t.Fatalf("context/index.json not written: %v", err)
	}
}

func TestReindexJSONIfChangedGuard(t *testing.T) {
	runInTempDir(t)
	writeContextDoc(t, "analysis/x.md", "---\nkind: analysis\nstatus: active\nsummary: S\n---\nbody\n")

	first := string(execute(t, contextReindexCmd, nil, "--format", "json"))
	if !strings.Contains(first, `"json": "created"`) {
		t.Errorf("first reindex = %s", first)
	}
	second := string(execute(t, contextReindexCmd, nil, "--format", "json"))
	if !strings.Contains(second, `"json": "unchanged"`) {
		t.Errorf("second reindex = %s", second)
	}
}

func TestReindexJSONSchema(t *testing.T) {
	runInTempDir(t)
	writeContextDoc(t, "analysis/x.md", "---\nkind: analysis\nstatus: draft\ntitle: T\nobjective: o\ntopics: [a]\ncategories: [research]\nsummary: S\n---\nbody\n")
	execute(t, contextReindexCmd, nil)

	data, err := os.ReadFile(ctxIndexJSONPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(data, &struct {
		Documents []json.RawMessage `json:"documents"`
	}{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"path": "analysis/x.md"`) {
		t.Errorf("schema missing path:\n%s", data)
	}
	for _, field := range []string{`"kind": "analysis"`, `"status": "draft"`, `"title": "T"`, `"objective": "o"`, `"summary": "S"`, `"topics"`, `"categories"`} {
		if !strings.Contains(string(data), field) {
			t.Errorf("schema missing %s", field)
		}
	}
	_ = doc
}

func TestReindexJSONSortsByPath(t *testing.T) {
	runInTempDir(t)
	writeContextDoc(t, "analysis/b.md", "---\nkind: analysis\nstatus: active\nsummary: B\n---\nbody\n")
	writeContextDoc(t, "analysis/a.md", "---\nkind: analysis\nstatus: active\nsummary: A\n---\nbody\n")

	out, err := buildIndexJSON()
	if err != nil {
		t.Fatal(err)
	}
	ia := strings.Index(out, `"analysis/a.md"`)
	ib := strings.Index(out, `"analysis/b.md"`)
	if ia < 0 || ib < 0 || ia > ib {
		t.Errorf("documents not sorted by path:\n%s", out)
	}
}

func TestReindexIncludesMultipleDocuments(t *testing.T) {
	runInTempDir(t)
	writeContextDoc(t, "analysis/x.md", "---\nkind: analysis\nstatus: active\nsummary: S\n---\nbody\n")
	writeContextDoc(t, "plan/y.md", "---\nkind: plan\nstatus: active\nsummary: P\n---\nbody\n")

	out, err := buildIndexJSON()
	if err != nil {
		t.Fatal(err)
	}
	if n := gjson.Get(out, "documents.#").Int(); n != 2 {
		t.Errorf("documents = %d, want 2", n)
	}
}
