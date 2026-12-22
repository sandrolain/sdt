package cmd

import (
	"strings"
	"testing"
)

func TestWikiAuditPrintsReceiptPagesAndClaims(t *testing.T) {
	setupContextProject(t)
	writeCovRunFixture(t)

	out := string(execute(t, contextWikiAuditCmd, nil,
		"sources/book", "--artifact", "refs/converted/book-abcdef123456.md"))
	for _, want := range []string{
		"source: refs/converted/book-abcdef123456.md",
		"route: single-pass",
		"route_verdict: pending",
		"route_headings: 4",
		"coverage_units: 5",
		"coverage: ok=1 part=1 gap=1 no_op=2",
		"pages: 1",
		"claims: 2",
		"inventory: not checked",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("audit is missing %q:\n%s", want, out)
		}
	}
}

func TestWikiAuditJSONAndInventory(t *testing.T) {
	setupContextProject(t)
	writeCovRunFixture(t)
	writeCtxDoc(t, "context/notes/book-inventory.md", covRunInventory)

	out := string(execute(t, contextWikiAuditCmd, nil,
		"sources/book", "--artifact", "refs/converted/book-abcdef123456.md",
		"--inventory", "notes/book-inventory.md", "--format", "json"))
	for _, want := range []string{
		`"citing_pages": 1`,
		`"claims": 2`,
		`"inventory": "clean"`,
		`"route_headings": 4`,
		`"coverage_units": 5`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("audit JSON is missing %q:\n%s", want, out)
		}
	}
}

const goodReceiptNote = `---
kind: notes
summary: receipt fixture
---

## Receipt

` + "```text" + `
source: refs/converted/book-abcdef123456.md
route: single-pass
route_headings: 4
lines: 26
coverage_units: 5
coverage: ok=1 part=1 gap=0 no_op=2
concepts: candidates=4 paged=2 merged=0 inline=2 declined=0 pending=0
matter: example=0 case=0 analogy=0 alternative=0 pitfall=0 exercise=0 figure=0 gloss=0 dropped=0 undeclared=0 unpackaged=0
` + "```" + `
`

func TestWikiReceiptLintAcceptsCompleteBlock(t *testing.T) {
	setupContextProject(t)
	writeCtxDoc(t, "context/notes/receipt.md", goodReceiptNote)
	out := string(execute(t, contextWikiReceiptLintCmd, nil, "notes/receipt.md"))
	if !strings.Contains(out, "receipt: clean") {
		t.Fatalf("complete receipt was not accepted:\n%s", out)
	}
}

func TestWikiReceiptLintIncompleteCounters(t *testing.T) {
	base := strings.TrimSpace(strings.TrimSuffix(strings.Split(goodReceiptNote, "```text\n")[1], "\n```"))
	for _, tc := range []struct{ name, from, to, want string }{
		{"gap", "gap=0", "gap=3", "incomplete: gap=3"},
		{"pending", "pending=0", "pending=2", "incomplete: pending=2"},
		{"undeclared", "undeclared=0", "undeclared=4", "incomplete: undeclared=4"},
		{"unpackaged", "unpackaged=0", "unpackaged=5", "incomplete: unpackaged=5"},
		{"open", "matter: example=0", "open: 242\nmatter: example=0", "incomplete: open=242"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			block := strings.Replace(base, tc.from, tc.to, 1)
			findings := lintReceiptBlock("receipt.md", 1, block)
			found := false
			for _, f := range findings {
				found = found || f.Message == tc.want
			}
			if !found {
				t.Fatalf("missing %q in %#v", tc.want, findings)
			}
		})
	}
}

func TestWikiReceiptLintCounterValuesAndOpenRequirement(t *testing.T) {
	base := strings.TrimSpace(strings.TrimSuffix(strings.Split(goodReceiptNote, "```text\n")[1], "\n```"))
	for _, tc := range []struct{ name, block, want string }{
		{"negative", strings.Replace(base, "gap=0", "gap=-1", 1), `coverage has a non-numeric gap: "-1"`},
		{"positive counters", strings.NewReplacer("ok=1", "ok=2", "part=1", "part=3", "no_op=2", "no_op=4", "dropped=0", "dropped=5").Replace(base), ""},
		{"non-numeric", strings.Replace(base, "gap=0", "gap=x", 1), `coverage has a non-numeric gap: "x"`},
		{"book missing open", strings.Replace(base, "route: single-pass", "route: book-scale", 1), "missing open"},
		{"single-pass missing open", base, ""},
		{"failed reviews clean", base + "\nreader_check: fail (concepts: a)\nsource_review: fail (cases: none)", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			findings := lintReceiptBlock("receipt.md", 1, tc.block)
			found := false
			for _, f := range findings {
				found = found || f.Message == tc.want
			}
			if tc.want != "" && !found {
				t.Fatalf("missing %q in %#v", tc.want, findings)
			}
			if tc.want == "" && len(findings) != 0 {
				t.Fatalf("unexpected findings: %#v", findings)
			}
		})
	}
}

func TestWikiReceiptLintAcceptsGeneratedAudit(t *testing.T) {
	completeMatterFixture(t)
	writeCtxDoc(t, "context/notes/book-inventory.md", covRunInventory)
	receipt := string(execute(t, contextWikiAuditCmd, nil,
		"sources/book", "--artifact", "refs/converted/book-abcdef123456.md",
		"--inventory", "notes/book-inventory.md"))
	writeCtxDoc(t, "context/notes/generated-receipt.md",
		"---\nkind: notes\nsummary: generated receipt\n---\n\n## Receipt\n\n```text\n"+
			strings.NewReplacer("reader_check: pending", "reader_check: pass (concepts: a)", "source_review: pending", "source_review: pass (cases: none)").Replace(receipt)+"```\n")
	if strings.Count(receipt, "open:") != 1 {
		t.Fatalf("generated receipt must contain one open line:\n%s", receipt)
	}
	out := string(execute(t, contextWikiReceiptLintCmd, nil, "notes/generated-receipt.md"))
	if !strings.Contains(out, "receipt: clean") {
		t.Fatalf("generated receipt did not pass lint:\n%s", out)
	}
}

func TestWikiReceiptLintRejectsOldBlock(t *testing.T) {
	setupContextProject(t)
	old := strings.Replace(goodReceiptNote, "route_headings: 4\n", "section_headings: 4\n", 1)
	old = strings.Replace(old, "coverage_units: 5\n", "", 1)
	old = strings.Replace(old, "coverage: ok=1 part=1 gap=0 no_op=2", "coverage: 1/5", 1)
	old = strings.Replace(old, "concepts: candidates=4 paged=2 merged=0 inline=2 declined=0 pending=0\n", "", 1)
	writeCtxDoc(t, "context/notes/receipt.md", old)

	var out string
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, contextWikiReceiptLintCmd, nil, "notes/receipt.md"))
		return out
	})
	for _, want := range []string{"missing route_headings", "coverage is missing ok"} {
		if !strings.Contains(out, want) {
			t.Errorf("receipt lint is missing %q:\n%s", want, out)
		}
	}
}

func TestWikiReceiptLintAcceptsSinglePassWithoutCoverage(t *testing.T) {
	setupContextProject(t)
	note := `---
kind: notes
summary: single-pass receipt
---

## Receipt

` + "```text" + `
source: refs/converted/book-abcdef123456.md
route: single-pass
route_headings: 4
lines: 26
` + "```" + `
`
	writeCtxDoc(t, "context/notes/receipt.md", note)
	out := string(execute(t, contextWikiReceiptLintCmd, nil, "notes/receipt.md"))
	if !strings.Contains(out, "receipt: clean") {
		t.Fatalf("a minimal single-pass receipt was rejected:\n%s", out)
	}
}

func TestWikiReceiptLintRejectsBookScaleWithoutCoverage(t *testing.T) {
	setupContextProject(t)
	note := `---
kind: notes
summary: book-scale receipt
---

## Receipt

` + "```text" + `
source: refs/converted/book-abcdef123456.md
route: book-scale
route_headings: 159
lines: 5383
` + "```" + `
`
	writeCtxDoc(t, "context/notes/receipt.md", note)
	var out string
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, contextWikiReceiptLintCmd, nil, "notes/receipt.md"))
		return out
	})
	for _, want := range []string{"missing coverage_units", "missing coverage", "missing concepts"} {
		if !strings.Contains(out, want) {
			t.Errorf("book-scale lint is missing %q:\n%s", want, out)
		}
	}
}

func TestWikiReceiptLintRejectsNoBlock(t *testing.T) {
	setupContextProject(t)
	writeCtxDoc(t, "context/notes/receipt.md", "---\nkind: notes\nsummary: no receipt\n---\n\n## Receipt\n\nnone\n")
	var out string
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, contextWikiReceiptLintCmd, nil, "notes/receipt.md"))
		return out
	})
	if !strings.Contains(out, "no fenced receipt block found") {
		t.Errorf("missing no-block finding:\n%s", out)
	}
}

// TestWikiReceiptLintJudgementLines covers the four optional judgement lines:
// accepted with their closed vocabulary, refused with a value outside it, and
// silent when absent (a judgement the reviewer did not record is not a defect).
func TestWikiReceiptLintJudgementLines(t *testing.T) {
	setupContextProject(t)
	valid := strings.Replace(goodReceiptNote, "route: single-pass",
		"route: single-pass\nroute_verdict: under\nfidelity: pass (claims: a#c-aaaaaaaa)\n"+
			"scaffolding: fail (pages: a)\nvalidation: complete (claims: 4, gap-filled: 1)", 1)
	writeCtxDoc(t, "context/notes/valid.md", valid)
	if out := string(execute(t, contextWikiReceiptLintCmd, nil, "notes/valid.md")); !strings.Contains(out, "receipt: clean") {
		t.Fatalf("judgement lines were rejected:\n%s", out)
	}

	bad := strings.Replace(goodReceiptNote, "route: single-pass",
		"route: single-pass\nroute_verdict: maybe\nfidelity: mostly", 1)
	writeCtxDoc(t, "context/notes/bad.md", bad)
	var out string
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, contextWikiReceiptLintCmd, nil, "notes/bad.md"))
		return out
	})
	for _, want := range []string{`route_verdict "maybe"`, `fidelity "mostly"`, "ok, under, over, pending"} {
		if !strings.Contains(out, want) {
			t.Errorf("receipt lint is missing %q:\n%s", want, out)
		}
	}

	// Absent lines stay silent: goodReceiptNote carries none of them.
	writeCtxDoc(t, "context/notes/plain.md", goodReceiptNote)
	if out := string(execute(t, contextWikiReceiptLintCmd, nil, "notes/plain.md")); !strings.Contains(out, "receipt: clean") {
		t.Fatalf("a receipt without judgement lines must stay clean:\n%s", out)
	}
}

// TestWikiReceiptLintValidationVocabulary covers the lane's four outcomes and
// refuses a fifth: the receipt cannot answer "mostly".
func TestWikiReceiptLintValidationVocabulary(t *testing.T) {
	setupContextProject(t)
	for _, value := range []string{"none", "partial", "complete", "declined"} {
		writeCtxDoc(t, "context/notes/lane.md", strings.Replace(goodReceiptNote,
			"route: single-pass", "route: single-pass\nvalidation: "+value, 1))
		if out := string(execute(t, contextWikiReceiptLintCmd, nil, "notes/lane.md")); !strings.Contains(out, "receipt: clean") {
			t.Errorf("validation %q was rejected:\n%s", value, out)
		}
	}

	writeCtxDoc(t, "context/notes/lane.md", strings.Replace(goodReceiptNote,
		"route: single-pass", "route: single-pass\nvalidation: mostly", 1))
	var out string
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, contextWikiReceiptLintCmd, nil, "notes/lane.md"))
		return out
	})
	if !strings.Contains(out, `validation "mostly"`) || !strings.Contains(out, "none, partial, complete, declined") {
		t.Errorf("an out-of-vocabulary validation was not refused:\n%s", out)
	}
}

// TestWikiReceiptLintRefusesEmptyVerdict: the key with no value says nothing.
func TestWikiReceiptLintRefusesEmptyVerdict(t *testing.T) {
	setupContextProject(t)
	writeCtxDoc(t, "context/notes/empty.md",
		strings.Replace(goodReceiptNote, "route: single-pass", "route: single-pass\nfidelity:", 1))
	var out string
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, contextWikiReceiptLintCmd, nil, "notes/empty.md"))
		return out
	})
	if !strings.Contains(out, "fidelity carries no verdict") {
		t.Errorf("an empty judgement line must be refused:\n%s", out)
	}
}
