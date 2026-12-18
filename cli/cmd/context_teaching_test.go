package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/contextteaching"
)

// TestTeachingTypeRegistered pins the kind's shape: one kind, a directory of its
// own, the subpath scheme with no suffix, so a package and a shared case document
// differ by path alone. It has no instruction template until the module that
// owns it exists.
func TestTeachingTypeRegistered(t *testing.T) {
	typ, ok := ctxTypeLookup(ctxTypeTeaching)
	if !ok {
		t.Fatal("teaching type is not registered")
	}
	if typ.dir != sdtTeachingDir || typ.scheme != ctxSchemeSubpath || typ.suffix != "" {
		t.Errorf("teaching type = %+v, want dir %q, subpath scheme, no suffix", typ, sdtTeachingDir)
	}
	if typ.tier != ctxTierOperational || !typ.statusRow {
		t.Errorf("teaching is walked by the corpus lint like practice, so it needs the operational tier and a status row, got tier %q statusRow %v", typ.tier, typ.statusRow)
	}
	if !typ.newSupported || !typ.pathSupported || !typ.listSupported {
		t.Errorf("teaching must support new, path and list: %+v", typ)
	}
	if !typ.templateAllowed || typ.templateFile != "teaching.md" {
		t.Errorf("teaching serves its instruction module as its template: %+v", typ)
	}
	if got, ok := ctxTypeForDir(sdtTeachingDir); !ok || got.kind != ctxTypeTeaching {
		t.Errorf("directory %q should resolve to teaching, got %+v", sdtTeachingDir, got)
	}
	if !ctxStatusInVocab(typ, "draft") || !ctxStatusInVocab(typ, "active") || !ctxStatusInVocab(typ, statusArchived) {
		t.Errorf("teaching statuses = %v, want draft, active and archived", typ.statuses)
	}
}

// TestTeachingFrontmatterScaffold covers the two paths: a package names its
// concept and the claim digests it was extracted against; a shared case document
// serves no single concept and carries neither field.
func TestTeachingFrontmatterScaffold(t *testing.T) {
	pkg := contextFrontmatter(ctxTypeTeaching, "Aggregate", "summary", "", "probe", "", "2026-12-17T00:00:00Z", "", "architecture/aggregate", "", "", "", "", nil, nil, nil)
	for _, want := range []string{"kind: teaching", "id: architecture/aggregate", "concept: architecture/aggregate", "matter: present", "claims: {}", "status: draft", "title: Aggregate"} {
		if !strings.Contains(pkg, want) {
			t.Errorf("package scaffold lacks %q:\n%s", want, pkg)
		}
	}
	cases := contextFrontmatter(ctxTypeTeaching, "Chapter four", "summary", "", "probe", "", "2026-12-17T00:00:00Z", "", "cases/ddd-ch04", "", "", "", "", nil, nil, nil)
	if !strings.Contains(cases, "id: cases/ddd-ch04") {
		t.Errorf("case document scaffold lacks its id:\n%s", cases)
	}
	for _, unwanted := range []string{"concept:", "matter:", "claims:"} {
		if strings.Contains(cases, unwanted) {
			t.Errorf("a case document must not carry %q:\n%s", unwanted, cases)
		}
	}
}

// TestTeachingDefaultBodies pins the two scaffolds the schema of the next phase
// builds on: the package tables and the case document heading.
func TestTeachingDefaultBodies(t *testing.T) {
	body := contextDefaultBody(ctxTypeTeaching)
	for _, want := range []string{"## Matter", "| id | kind | claim | span | datum |", "## Item seeds", "| rooted_in |"} {
		if !strings.Contains(body, want) {
			t.Errorf("package body lacks %q:\n%s", want, body)
		}
	}
}

// TestContextNewTeachingPaths runs the command for both paths and proves each
// lands under context/teaching with the right shape.
func TestContextNewTeachingPaths(t *testing.T) {
	dir := runInTempDir(t)
	for _, c := range []struct{ slug, rel, wantBody, absentBody string }{
		{"architecture/aggregate", "architecture/aggregate.md", "## Matter", "## Cases"},
		{"cases/ddd-ch04", "cases/ddd-ch04.md", "## Cases", "## Matter"},
	} {
		execute(t, contextNewCmd, nil, "--type", "teaching", "--slug", c.slug, "--title", c.slug)
		got := mustReadFile(t, filepath.Join(dir, "context", "teaching", filepath.FromSlash(c.rel)))
		if !strings.Contains(got, c.wantBody) || strings.Contains(got, c.absentBody) {
			t.Errorf("%s body wrong (want %q, not %q):\n%s", c.slug, c.wantBody, c.absentBody, got)
		}
		if !strings.Contains(got, "kind: teaching") || !strings.Contains(got, "id: "+c.slug) {
			t.Errorf("%s frontmatter wrong:\n%s", c.slug, got)
		}
	}
}

const teachingTestSpan = "refs/converted/book-aaaa1111.md@1a2b3c4d:10-20"

func writeTeachingFixture(t *testing.T, rel, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rel, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestLintTeachingReadsTheCorpus proves the lint resolves the two pointers a
// package makes: the claims of its wiki page (so a rewritten claim marks the
// package stale) and the cases of a shared case document.
func TestLintTeachingReadsTheCorpus(t *testing.T) {
	runInTempDir(t)
	claim := "1. {#claim-1} <!-- c-aaaaaaaa --> A boundary keeps one model. (refs/converted/book-aaaa1111.md@1a2b3c4d:1-2)\n"
	writeTeachingFixture(t, "context/wiki/architecture/x.md", "---\nkind: wiki\n---\n\n## Claims\n\n"+claim)
	writeTeachingFixture(t, "context/teaching/cases/unit.md",
		"---\nkind: teaching\nid: cases/unit\nstatus: draft\n---\n\n## Cases\n\n### split\n\n- mechanism preserved: m\n")

	digest := contextwikiClaimDigestForTest(t, "context/wiki/architecture/x.md", "c-aaaaaaaa")
	pkg := func(recorded string) string {
		return "---\nkind: teaching\nid: architecture/x\nconcept: architecture/x\nstatus: active\nprivacy: none\nmatter: present\nclaims: {c-aaaaaaaa: " + recorded + "}\n---\n\n## Matter\n\n| id | kind | claim | span | datum |\n|---|---|---|---|---|\n| m1 | case | c-aaaaaaaa | " + teachingTestSpan + " | case: cases/unit#split — shows: the split |\n| m2 | pitfall | c-aaaaaaaa | " + teachingTestSpan + " | a widened boundary |\n\n## Item seeds\n\n| id | claim | type | prompt | expected | rubric | distractor | rooted_in |\n|---|---|---|---|---|---|---|---|\n| s1 | c-aaaaaaaa | apply | What now? | Split. | says split | Merge. | m2 |\n"
	}

	if got := lintTeaching("p", pkg(digest), ctxTypeTeaching); len(got) != 0 {
		t.Fatalf("a package in step with its page should pass, got %+v", got)
	}
	stale := lintTeaching("p", pkg("000000000000"), ctxTypeTeaching)
	if len(stale) != 1 || !strings.Contains(stale[0].Message, "stale") || stale[0].Priority != ctxLintWarning {
		t.Errorf("a changed claim should mark the package stale, got %+v", stale)
	}
	if got := lintTeaching("p", pkg(digest), ctxTypeLesson); got != nil {
		t.Errorf("only the teaching kind is checked, got %+v", got)
	}
	if got := lintTeaching("p", "no frontmatter", ctxTypeTeaching); len(got) != 1 || !strings.Contains(got[0].Message, "unreadable") {
		t.Errorf("an unreadable document should be one finding, got %+v", got)
	}
}

// TestTeachingLintEnvRefusesPathEscapes keeps the id-to-path join closed: an id
// that is not a corpus id never reaches the filesystem.
func TestTeachingLintEnvRefusesPathEscapes(t *testing.T) {
	runInTempDir(t)
	env := teachingLintEnv{}
	for _, id := range []string{"../secret", "a/../../b", "/abs", "UPPER", ""} {
		if _, ok := env.PageClaims(id); ok {
			t.Errorf("PageClaims(%q) should refuse", id)
		}
	}
	for _, id := range []string{"cases/../x", "architecture/x", "../cases/x"} {
		if _, ok := env.CaseDoc(id); ok {
			t.Errorf("CaseDoc(%q) should refuse", id)
		}
	}
}

func contextwikiClaimDigestForTest(t *testing.T, path, id string) string {
	t.Helper()
	digests := contextteaching.ClaimDigests(documentBody(mustReadFile(t, path)))
	d, ok := digests[id]
	if !ok {
		t.Fatalf("fixture page holds no claim %s: %v", id, digests)
	}
	return d
}
