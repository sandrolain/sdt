package cmd

import (
	"os"
	"strings"
	"testing"
)

const matterRunPackage = `---
kind: teaching
id: architecture/alpha
concept: architecture/alpha
summary: s
status: draft
matter: present
claims: {}
---

## Matter

| id | kind | claim | span | datum |
|---|---|---|---|---|
| m1 | pitfall |  | refs/converted/book-abcdef123456.md@abcdef12:9-12 | a mistake |
`

const matterRunDeclaration = `L5: none
L9: {kinds: [pitfall]}
L15: {kinds: [case], dropped: {figure: decorative}}
L20: {kinds: [case]}
`

func matterRun(t *testing.T, args ...string) string {
	t.Helper()
	return string(execute(t, contextWikiCoverageCmd, nil, append([]string{
		"sources/book", "--artifact", "refs/converted/book-abcdef123456.md",
	}, args...)...))
}

func matterFixture(t *testing.T) {
	t.Helper()
	setupContextProject(t)
	writeCovRunFixture(t)
	writeCtxDoc(t, "context/teaching/architecture/alpha.md", matterRunPackage)
	writeCtxDoc(t, "matter.yaml", matterRunDeclaration)
	writeCtxDoc(t, "dispositions.yaml", "L20: not-conceptual\n")
}

func completeMatterFixture(t *testing.T) {
	t.Helper()
	matterFixture(t)
	completePackage := strings.Replace(matterRunPackage, "status: draft", "status: active", 1)
	completePackage = strings.Replace(completePackage, "| m1 | pitfall |  | refs/converted/book-abcdef123456.md@abcdef12:9-12 | a mistake |", "| m1 | pitfall |  | refs/converted/book-abcdef123456.md@abcdef12:9-12 | a mistake |\n| m2 | case |  | refs/converted/book-abcdef123456.md@abcdef12:15-15 | case |\n| m3 | case |  | refs/converted/book-abcdef123456.md@abcdef12:20-20 | case |", 1)
	writeCtxDoc(t, "context/teaching/architecture/alpha.md", completePackage)
	writeCtxDoc(t, "dispositions.yaml", "L9: no-op\nL15: no-op\nL20: no-op\n")
	matterRun(t, "--write", "--matter", "matter.yaml", "--dispositions", "dispositions.yaml")
}

func TestWikiCoverageMatterStatesAndBlock(t *testing.T) {
	matterFixture(t)
	matterRun(t, "--write", "--matter", "matter.yaml", "--dispositions", "dispositions.yaml")
	content, err := os.ReadFile("context/wiki/sources/book.md")
	if err != nil {
		t.Fatal(err)
	}
	page := string(content)
	for _, want := range []string{
		"- L9 · Alpha · OK · — · pitfall\n",
		"- L15 · Beta · PART · gap · case; dropped figure: decorative\n",
		"- L20 · Gamma · PART · not-conceptual · case\n",
		"matter:", "  pitfall: 1", "  case: 0", "  dropped: 1", "  undeclared: 0",
		"  part: 2",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q:\n%s", want, page)
		}
	}
	// The declarations are read back, so a second run is byte-identical.
	matterRun(t, "--write")
	again, err := os.ReadFile("context/wiki/sources/book.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != page {
		t.Errorf("second run changed the page:\n%s", again)
	}
	receipt := matterRun(t, "--receipt")
	if want := "matter: example=0 case=0 analogy=0 alternative=0 pitfall=1 exercise=0 figure=0 gloss=0 dropped=1 undeclared=0 unpackaged=0"; !strings.Contains(receipt, want) {
		t.Errorf("receipt is missing %q:\n%s", want, receipt)
	}
}

func TestWikiCoverageReportsMissingPackageAndUndeclared(t *testing.T) {
	setupContextProject(t)
	writeCovRunFixture(t)
	matterRun(t, "--write")
	receipt := matterRun(t, "--receipt")
	for _, want := range []string{"undeclared=4", "unpackaged=1"} {
		if !strings.Contains(receipt, want) {
			t.Errorf("receipt is missing %q:\n%s", want, receipt)
		}
	}
	out, _ := aliasLint(t)
	for _, want := range []string{"4 unit(s) declare no matter", "architecture/alpha has no teaching package"} {
		if !strings.Contains(out, want) {
			t.Errorf("lint is missing %q:\n%s", want, out)
		}
	}
}

func TestWikiCoverageMatterRefusals(t *testing.T) {
	for _, input := range []string{
		"L9: maybe\n",
		"L9: {kinds: [story]}\n",
		"L9: {}\n",
		"L26: none\n",
		"L9: {kind: [case]}\n",
		"L9: {dropped: {figure: \"a; b\"}}\n",
		"nine: none\n",
	} {
		setupContextProject(t)
		writeCovRunFixture(t)
		writeCtxDoc(t, "matter.yaml", input)
		shouldExitWithCode(t, 1, func() string { return matterRun(t, "--write", "--matter", "matter.yaml") })
	}
	setupContextProject(t)
	writeCovRunFixture(t)
	writeCtxDoc(t, "matter.yaml", "L9: none\n")
	shouldExitWithCode(t, 1, func() string { return matterRun(t, "--matter", "matter.yaml") })
}

func TestWikiCoverageLintsOwedPartAndOpenMatter(t *testing.T) {
	matterFixture(t)
	matterRun(t, "--write", "--matter", "matter.yaml", "--dispositions", "dispositions.yaml")
	out, _ := aliasLint(t)
	for _, want := range []string{
		`L15 "Beta" has no package row for declared matter case`,
		`L20 "Gamma" has no package row for declared matter case`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("lint is missing %q:\n%s", want, out)
		}
	}
	// Beta is PART only because its matter is missing: it is reported once, as matter.
	if strings.Contains(out, "as PART with content still owed") {
		t.Errorf("lint double-reports a unit whose only gap is matter:\n%s", out)
	}
}

func TestWikiCoverageClearsTheGapOfAnOKUnit(t *testing.T) {
	setupContextProject(t)
	writeCovRunFixture(t)
	matterRun(t, "--write")
	page := string(mustReadFile(t, "context/wiki/sources/book.md"))
	if !strings.Contains(page, "- L15 · Beta · PART · gap") {
		t.Fatalf("fixture has no owed PART unit:\n%s", page)
	}
	// Both body lines are cited now, the heading is not.
	writeCtxDoc(t, "context/wiki/architecture/alpha.md", strings.Replace(covRunConcept, "@abcdef12:15-17)", "@abcdef12:17-18)", 1))
	matterRun(t, "--write")
	page = string(mustReadFile(t, "context/wiki/sources/book.md"))
	if !strings.Contains(page, "- L15 · Beta · OK · — ·") {
		t.Errorf("a fully cited unit keeps its gap:\n%s", page)
	}
	if !strings.Contains(page, "- L20 · Gamma · GAP · gap") {
		t.Errorf("an uncited unit lost its gap:\n%s", page)
	}
}

func TestWikiCoverageLintsOwedPart(t *testing.T) {
	setupContextProject(t)
	writeCovRunFixture(t)
	matterRun(t, "--write")
	out, _ := aliasLint(t)
	if !strings.Contains(out, "1 unit(s) as PART with content still owed") {
		t.Errorf("lint is missing the owed PART warning:\n%s", out)
	}
}

func TestWikiReceiptCountsOnlyLivePackageRows(t *testing.T) {
	matterFixture(t)
	matterRun(t, "--write", "--matter", "matter.yaml", "--dispositions", "dispositions.yaml")
	if receipt := matterRun(t, "--receipt"); !strings.Contains(receipt, "pitfall=1") {
		t.Fatalf("draft package row missing: %s", receipt)
	}
	writeCtxDoc(t, "context/teaching/architecture/alpha.md", strings.Replace(matterRunPackage, "status: draft", "status: archived", 1))
	if receipt := matterRun(t, "--receipt"); !strings.Contains(receipt, "pitfall=0") {
		t.Fatalf("archived package row counted: %s", receipt)
	}
}
