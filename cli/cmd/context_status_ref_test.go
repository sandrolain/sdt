package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

// fixtureDoc writes a minimal frontmatter-bearing work file into the temp
// project. status="" skips the status line; kind analysis always gets updated.

func fixtureDoc(t *testing.T, path, kind, status, extra string) {
	t.Helper()
	content := "---\nkind: " + kind + "\nsummary: \"fixture\"\n"
	if status != "" {
		content += "status: " + status + "\n"
	}
	content += "created: \"2026-09-20T10:00:00Z\"\n"
	if kind == "analysis" {
		content += "updated: \"2026-09-20T10:00:00Z\"\n"
	}
	content += extra
	content += "---\n\n## Body fixture\n"
	writeTestFile(t, path, content)
}

func TestResolveContextDocPath(t *testing.T) {
	runInTempDir(t)
	fixtureDoc(t, "context/analysis/20260920-130000-backend.md", "analysis", "active", "")
	fixtureDoc(t, "context/decisions/0001-auth.md", "decision", "proposed", "")
	fixtureDoc(t, "context/tasks/20260920-100000-myplan-phase-1.md", "tasks", "pending", "")
	writeTestFile(t, "context/instructions/plan.md", "---\nkind: instructions\nsummary: fixture\n---\n\n## Body fixture\n")
	writeTestFile(t, "context/.tmp/scratch.txt", "tmp\n")

	cases := []struct {
		name, ref string
		kind      string
		path      string
	}{
		{"relative", "context/analysis/20260920-130000-backend.md", "analysis", "context/analysis/20260920-130000-backend.md"},
		{"no extension", "context/analysis/20260920-130000-backend", "analysis", "context/analysis/20260920-130000-backend.md"},
		{"decision number file", "context/decisions/0001-auth.md", "decision", "context/decisions/0001-auth.md"},
		{"tasks file", "context/tasks/20260920-100000-myplan-phase-1.md", "tasks", "context/tasks/20260920-100000-myplan-phase-1.md"},
		{"tmp without extension", "context/.tmp/scratch.txt", "tmp", "context/.tmp/scratch.txt"},
		{"instruction module", "context/instructions/plan.md", "instructions", "context/instructions/plan.md"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc, err := resolveContextDocPath(c.ref)
			if err != nil {
				t.Fatal(err)
			}
			if doc.Type.kind != c.kind {
				t.Errorf("type = %q, want %q", doc.Type.kind, c.kind)
			}
			if doc.Path != c.path {
				t.Errorf("path = %q, want %q", doc.Path, c.path)
			}
		})
	}

	t.Run("absolute path", func(t *testing.T) {
		abs, err := filepath.Abs("context/analysis/20260920-130000-backend.md")
		if err != nil {
			t.Fatal(err)
		}
		doc, err := resolveContextDocPath(abs)
		if err != nil {
			t.Fatal(err)
		}
		if doc.Path != "context/analysis/20260920-130000-backend.md" {
			t.Errorf("path = %q", doc.Path)
		}
	})

	for _, ref := range []string{"context/plan/nope.md", "../outside.md", "context/nonexistent/x.md"} {
		if _, err := resolveContextDocPath(ref); err == nil {
			t.Errorf("resolveContextDocPath(%q) must error", ref)
		}
	}
}

func TestResolveContextDocIdentity(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 9, 20, 15, 0, 0, 0, time.UTC))
	fixtureDoc(t, "context/analysis/20260920-130000-backend.md", "analysis", "active", "")
	fixtureDoc(t, "context/questions/20260920-100000-open-api.md", "questions", "active", "")
	fixtureDoc(t, "context/architecture/config.md", "architecture", "draft", "")
	fixtureDoc(t, "context/architecture/20260920-130000-config.md", "architecture", "draft", "")
	fixtureDoc(t, "context/decisions/0001-auth.md", "decision", "proposed", "")
	task := taskFileFor("1", "myplan")
	fixtureDoc(t, task, "tasks", "pending", "")

	t.Run("dated unique slug", func(t *testing.T) {
		doc, err := resolveContextDocIdentity(newTestCmd("--type", "analysis", "--slug", "backend"))
		if err != nil {
			t.Fatal(err)
		}
		if doc.Type.kind != ctxTypeAnalysis || doc.Path != "context/analysis/20260920-130000-backend.md" {
			t.Errorf("doc = %+v", doc)
		}
	})

	t.Run("dated id supplied as slug", func(t *testing.T) {
		doc, err := resolveContextDocIdentity(newTestCmd("--type", "analysis", "--slug", "20260920-130000-backend"))
		if err != nil {
			t.Fatal(err)
		}
		if doc.Type.kind != ctxTypeAnalysis || doc.Path != "context/analysis/20260920-130000-backend.md" {
			t.Errorf("doc = %+v", doc)
		}
	})

	t.Run("dated slug collision", func(t *testing.T) {
		// a second file matching *-backend.md makes the resolution ambiguous
		fixtureDoc(t, "context/analysis/20260920-120000-backend.md", "analysis", "active", "")
		if _, err := resolveContextDocIdentity(newTestCmd("--type", "analysis", "--slug", "backend")); err == nil {
			t.Error("ambiguous slug must error")
		}
		if _, err := resolveContextDocIdentity(newTestCmd("--type", "analysis", "--slug", "20260920-130000-backend")); err == nil {
			t.Error("dated id must not bypass an ambiguous slug")
		}
	})

	t.Run("timestamp-shaped slug on non-dated kind is preserved", func(t *testing.T) {
		doc, err := resolveContextDocIdentity(newTestCmd("--type", "architecture", "--slug", "20260920-130000-config"))
		if err != nil {
			t.Fatal(err)
		}
		if doc.Path != "context/architecture/20260920-130000-config.md" {
			t.Errorf("doc = %+v", doc)
		}
	})

	t.Run("no match", func(t *testing.T) {
		if _, err := resolveContextDocIdentity(newTestCmd("--type", "analysis", "--slug", "zzz")); err == nil {
			t.Error("missing slug must error")
		}
	})

	t.Run("bare", func(t *testing.T) {
		doc, err := resolveContextDocIdentity(newTestCmd("--type", "architecture", "--slug", "config"))
		if err != nil {
			t.Fatal(err)
		}
		if doc.Path != "context/architecture/config.md" {
			t.Errorf("path = %q", doc.Path)
		}
	})

	t.Run("decision number", func(t *testing.T) {
		doc, err := resolveContextDocIdentity(newTestCmd("--type", "decision", "--number", "0001", "--slug", "auth"))
		if err != nil {
			t.Fatal(err)
		}
		if doc.Path != "context/decisions/0001-auth.md" {
			t.Errorf("path = %q", doc.Path)
		}
		if _, err := resolveContextDocIdentity(newTestCmd("--type", "decision", "--slug", "auth")); err == nil {
			t.Error("decision without --number must error")
		}
	})

	t.Run("tasks phase plan", func(t *testing.T) {
		doc, err := resolveContextDocIdentity(newTestCmd("--type", "tasks", "--phase", "1", "--plan", "myplan"))
		if err != nil {
			t.Fatal(err)
		}
		if doc.Path != task {
			t.Errorf("path = %q, want %q", doc.Path, task)
		}
	})
}

// newTestCmd builds a cobra command with identity flags parsed from args, so
// resolveContextDocIdentity can be exercised without the status subcommands.
func newTestCmd(args ...string) *cobra.Command {
	c := &cobra.Command{Use: "probe"}
	c.Flags().String("type", "", "")
	c.Flags().String("slug", "", "")
	c.Flags().String("number", "", "")
	c.Flags().String("phase", "", "")
	c.Flags().String("stream", "", "")
	c.Flags().String("plan", "", "")
	if err := c.Flags().Parse(args); err != nil {
		panic(err)
	}
	return c
}

func TestStatusGet(t *testing.T) {
	runInTempDir(t)
	fixtureDoc(t, "context/analysis/20260920-130000-backend.md", "analysis", "active", "")

	out := strings.TrimSpace(string(execute(t, contextStatusGetCmd, nil, "context/analysis/20260920-130000-backend.md")))
	if out != "active" {
		t.Errorf("text status = %q, want active", out)
	}

	out = string(execute(t, contextStatusGetCmd, nil, "--type", "analysis", "--slug", "backend", "--format", "json"))
	var res ctxStatusResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if res.Status != "active" || res.Type != "analysis" || res.Path != "context/analysis/20260920-130000-backend.md" {
		t.Errorf("json result = %+v", res)
	}

	out = string(execute(t, contextStatusGetCmd, nil, "--type", "analysis", "--slug", "backend", "--format", "yaml"))
	if !strings.Contains(out, "status: active") {
		t.Errorf("yaml result missing status: %s", out)
	}
}

func TestStatusGetWorklogRejected(t *testing.T) {
	runInTempDir(t)
	fixtureDoc(t, "context/worklog/20260920-110000-x.md", "worklog", "", "")
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextStatusGetCmd, nil, "context/worklog/20260920-110000-x.md"))
	})
}

func TestStatusSet(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 9, 20, 16, 0, 0, 0, time.UTC))
	fixtureDoc(t, "context/analysis/20260920-130000-backend.md", "analysis", "active", "")

	out := string(execute(t, contextStatusSetCmd, nil, "context/analysis/20260920-130000-backend.md", "--status", "archived"))
	if strings.TrimSpace(out) != "ok" {
		t.Errorf("set output = %q", out)
	}
	data, err := os.ReadFile("context/analysis/20260920-130000-backend.md")
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if got := frontmatterField(content, "status"); got != "archived" {
		t.Errorf("status = %q, want archived", got)
	}
	if got := frontmatterField(content, "updated"); got != "2026-09-20T16:00:00Z" {
		t.Errorf("updated = %q, want refreshed timestamp", got)
	}
	if !strings.Contains(content, "## Body fixture") {
		t.Error("body must be preserved")
	}
}

// TestStatusSetSameValueIsNoOp guards F3: setting a status equal to the stored
// one (with `updated` already at the current second) must succeed, not raise
// "missing frontmatter".

func TestStatusSetSameValueIsNoOp(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 9, 20, 10, 0, 0, 0, time.UTC))
	writeTestFile(t, "context/analysis/20260920-130000-noop.md", `---
kind: analysis
uid: 01a0e43d-a000-7000-a000-00000000000d
summary: "noop"
status: active
created: "2026-09-20T10:00:00Z"
updated: 2026-09-20T10:00:00Z
---

## Body

x
`)
	out := string(execute(t, contextStatusSetCmd, nil, "context/analysis/20260920-130000-noop.md", "--status", "active"))
	if strings.TrimSpace(out) != "ok" {
		t.Errorf("same-value set output = %q", out)
	}
}

func TestStatusSetAddsMissingFields(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 9, 20, 17, 0, 0, 0, time.UTC))
	writeTestFile(t, "context/analysis/20260920-130000-legacy.md", "---\nkind: analysis\nsummary: \"legacy\"\ncreated: \"2026-09-20T10:00:00Z\"\n---\n\nLegacy body\n")

	execute(t, contextStatusSetCmd, nil, "context/analysis/20260920-130000-legacy.md", "--status", "draft")
	data, err := os.ReadFile("context/analysis/20260920-130000-legacy.md")
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if got := frontmatterField(content, "status"); got != "draft" {
		t.Errorf("status = %q, want draft", got)
	}
	if got := frontmatterField(content, "updated"); got != "2026-09-20T17:00:00Z" {
		t.Errorf("updated = %q, want added timestamp", got)
	}
	if !strings.Contains(content, "Legacy body") {
		t.Error("body must be preserved")
	}
}

func TestStatusSetVocabRejection(t *testing.T) {
	runInTempDir(t)
	fixtureDoc(t, "context/analysis/20260920-130000-backend.md", "analysis", "active", "")
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextStatusSetCmd, nil, "context/analysis/20260920-130000-backend.md", "--status", "bogus"))
	})
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextStatusSetCmd, nil, "--type", "analysis", "--slug", "nope", "--status", "archived"))
	})
	fixtureDoc(t, "context/questions/20260920-100000-open-api.md", "questions", "active", "")
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextStatusSetCmd, nil, "--type", "questions", "--slug", "open-api", "--status", "review"))
	})
}

func TestStatusSetWorklogRejected(t *testing.T) {
	runInTempDir(t)
	fixtureDoc(t, "context/worklog/20260920-110000-x.md", "worklog", "", "")
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextStatusSetCmd, nil, "context/worklog/20260920-110000-x.md", "--status", "archived"))
	})
}

func TestStatusSetDecisionContentGuard(t *testing.T) {
	runInTempDir(t)
	stubContextNow(t, time.Date(2026, 9, 20, 18, 0, 0, 0, time.UTC))
	fixtureDoc(t, "context/decisions/0001-auth.md", "decision", "proposed", "")

	execute(t, contextStatusSetCmd, nil, "context/decisions/0001-auth.md", "--status", "accepted")

	data, err := os.ReadFile("context/decisions/0001-auth.md")
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if got := frontmatterField(content, "status"); got != "accepted" {
		t.Errorf("decision status = %q, want accepted", got)
	}
	if got := frontmatterField(content, "updated"); got != "" {
		t.Errorf("decision must not gain an updated field, got %q", got)
	}
	if !strings.Contains(content, "## Body fixture") {
		t.Error("decision content must be unchanged apart from status")
	}
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextStatusSetCmd, nil, "context/decisions/0001-auth.md", "--status", "bogus"))
	})
}

// TestIdentityReferencesResolve is the O3 gate: a wiki page is reachable by its
// frontmatter id and by its file name at any depth, and a document by its uid.
// The resolver runs the identity steps only after the path steps fail.
func TestIdentityReferencesResolve(t *testing.T) {
	setupContextProject(t)
	writeTestFile(t, "context/wiki/architecture/anthology-saga.md",
		"---\nkind: wiki\nuid: "+testUIDv7(11)+"\nid: architecture/anthology-saga\nsummary: saga\nstatus: active\n---\nbody\n")
	writeTestFile(t, "context/wiki/sdt-dev-lifecycle.md",
		"---\nkind: wiki\nuid: "+testUIDv7(12)+"\nid: sdt-dev-lifecycle\nsummary: lifecycle\nstatus: active\n---\nbody\n")

	for _, tc := range []struct{ name, ref, want string }{
		{"wiki id", "architecture/anthology-saga", "context/wiki/architecture/anthology-saga.md"},
		{"bare wiki name", "anthology-saga", "context/wiki/architecture/anthology-saga.md"},
		{"top-level wiki id", "sdt-dev-lifecycle", "context/wiki/sdt-dev-lifecycle.md"},
		{"uid", testUIDv7(11), "context/wiki/architecture/anthology-saga.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := resolveContextDocPath(tc.ref)
			if err != nil {
				t.Fatalf("%q did not resolve: %v", tc.ref, err)
			}
			if doc.Path != tc.want || doc.Type.kind != ctxTypeWiki {
				t.Errorf("%q resolved to %+v, want %s (wiki)", tc.ref, doc, tc.want)
			}
		})
	}
}

// TestAmbiguousIdentityIsRefused proves the identity step guesses nothing: two
// pages sharing a file name are both named, as the bare-name step already does.
func TestAmbiguousIdentityIsRefused(t *testing.T) {
	setupContextProject(t)
	for _, sub := range []string{"architecture/shared", "patterns/shared"} {
		writeTestFile(t, "context/wiki/"+sub+".md",
			"---\nkind: wiki\nuid: "+testUIDv7(len(sub))+"\nid: "+sub+"\nsummary: shared\nstatus: active\n---\nbody\n")
	}
	_, err := resolveContextDocPath("shared")
	if err == nil {
		t.Fatal("an ambiguous wiki name resolved silently")
	}
	for _, part := range []string{"more than one", "context/wiki/architecture/shared.md", "context/wiki/patterns/shared.md"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("the refusal does not carry %q: %v", part, err)
		}
	}
}

// TestReferencePrecedence pins the declared order: a real path wins over a wiki
// id, a kind-directory name wins over a wiki file name, and a wiki id wins over
// a uid.
func TestReferencePrecedence(t *testing.T) {
	setupContextProject(t)
	// "architecture/anthology-saga" is both a real document path and a wiki id.
	fixtureDoc(t, "context/architecture/anthology-saga.md", "architecture", "draft", "")
	writeTestFile(t, "context/wiki/architecture/anthology-saga.md",
		"---\nkind: wiki\nuid: "+testUIDv7(13)+"\nid: architecture/anthology-saga\nsummary: saga\nstatus: active\n---\nbody\n")
	if doc, err := resolveContextDocPath("architecture/anthology-saga"); err != nil {
		t.Fatal(err)
	} else if doc.Path != "context/architecture/anthology-saga.md" || doc.Type.kind != ctxTypeArchitecture {
		t.Errorf("an existing path must beat a wiki id: %+v", doc)
	}

	// "x" is both a kind-directory file name and a wiki file name.
	writeTestFile(t, "context/plan/x.md", "---\nkind: plan\nsummary: x\nstatus: active\n---\nbody\n")
	writeTestFile(t, "context/wiki/deep/x.md",
		"---\nkind: wiki\nuid: "+testUIDv7(14)+"\nid: deep/x\nsummary: x\nstatus: active\n---\nbody\n")
	if doc, err := resolveContextDocPath("x"); err != nil {
		t.Fatal(err)
	} else if doc.Path != "context/plan/x.md" {
		t.Errorf("a kind-directory name must beat a wiki name: %+v", doc)
	}

	// The uuid names a wiki id and another document's uid.
	writeTestFile(t, "context/wiki/deep/id-page.md",
		"---\nkind: wiki\nuid: "+testUIDv7(15)+"\nid: "+testUIDv7(16)+"\nsummary: id page\nstatus: active\n---\nbody\n")
	writeTestFile(t, "context/notes/uid-page.md",
		"---\nkind: notes\nuid: "+testUIDv7(16)+"\nsummary: uid page\n---\nbody\n")
	if doc, err := resolveContextDocPath(testUIDv7(16)); err != nil {
		t.Fatal(err)
	} else if doc.Path != "context/wiki/deep/id-page.md" {
		t.Errorf("a wiki id must beat a uid: %+v", doc)
	}
}

// TestUnknownIdentityKeepsThePathError proves the fallback is additive: a typo
// reaches the same error the path step produced, with no new wording.
func TestUnknownIdentityKeepsThePathError(t *testing.T) {
	setupContextProject(t)
	fixtureDoc(t, "context/architecture/config.md", "architecture", "draft", "")
	_, err := resolveContextDocPath(testUIDv7(99))
	if err == nil || !strings.Contains(err.Error(), testUIDv7(99)) {
		t.Errorf("an unknown uid must keep the path error, naming the reference: %v", err)
	}
	if _, err := resolveContextDocPath("architecture/nope"); err == nil || !strings.Contains(err.Error(), "no such document") {
		t.Errorf("an unknown id must keep the path error: %v", err)
	}
	if _, err := resolveContextDocPath("not-a-uuid-and-not-an-id"); err == nil {
		t.Error("a plain unknown name must still error")
	}
}

// TestBareContextNameResolvesOrRefuses is the D2 gate: a file name without its
// directory resolves when exactly one kind holds it, and an ambiguous name is
// refused with the candidates instead of guessing.
func TestBareContextNameResolvesOrRefuses(t *testing.T) {
	setupContextProject(t)
	writeCtxDoc(t, "context/plan/20260101-000000-x.md", "---\nkind: plan\nsummary: x\nstatus: active\n---\nbody\n")

	doc, err := resolveContextDocPath("20260101-000000-x.md")
	if err != nil {
		t.Fatalf("a bare plan name did not resolve: %v", err)
	}
	if doc.Path != "context/plan/20260101-000000-x.md" {
		t.Errorf("resolved to %q", doc.Path)
	}

	writeCtxDoc(t, "context/analysis/20260101-000000-x.md", "---\nkind: analysis\nsummary: x\n---\nbody\n")
	if _, err := resolveContextDocPath("20260101-000000-x.md"); err == nil {
		t.Error("an ambiguous bare name resolved silently")
	} else if !strings.Contains(err.Error(), "more than one") || !strings.Contains(err.Error(), "context/plan/") {
		t.Errorf("the refusal does not name the candidates: %v", err)
	}
}
