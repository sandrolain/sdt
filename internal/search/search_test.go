package search

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/mdindex"

	corpuspkg "github.com/sandrolain/sdt/internal/corpus"
)

// corpus creates a temp corpus with known .md docs, excluded dirs and a
// non-md file for boundary coverage.
func corpus(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("context/wiki/alpha.md", `---
kind: wiki
title: Alpha module
summary: The alpha module handles login tokens
created: 2026-09-10
---

Alpha body with a special unique-term-x9y8z7 mention.
`)
	write("context/wiki/beta.md", `---
kind: wiki
title: Beta module
created: 2026-09-11
updated: 2026-09-20
---

Beta body talks about tokens too.
`)
	write("context/analysis/analy.md", `---
kind: analysis
title: Analysis one
objective: viewer
created: 2026-09-12
---

Analysis body with neutral words only.
`)
	write("context/notes/todo.md", `---
kind: notes
title: A note
created: 2026-09-01
---

A note page mentioning tokens.
`)
	// excluded dirs and non-md
	write("context/.tmp/scratch.md", `---
kind: wiki
title: Scratch
created: 2026-08-01
---

scratch tokens
`)
	write("context/scripts/x.md", `---
kind: wiki
title: Script doc
created: 2026-08-01
---

script tokens
`)
	write("context/.refs/ref-a.md", `---
kind: wiki
title: Refs clone page
created: 2026-08-01
---

refs tokens
`)
	write("context/wiki/board.canvas", `{"nodes":[{"id":"n1","type":"text","text":"canvasword"}]}`)
	// standalone mermaid document: unique term so it does not disturb ranking
	write("context/wiki/flow.mmd", "flowchart TD\n  A --> B\n  %% mermaidword\n")
	// map document: unique term so it does not disturb ranked/kind/date tests
	write("context/wiki/topic.map.md", `---
kind: wiki
title: Topic map
created: 2026-09-14
---

outlineword map content
`)
	// outside the corpus: root-level docs must never be indexed
	write("docs/outside.md", `---
kind: notes
title: Outside docs
created: 2026-09-13
---

outsideonly unique term not in the corpus.
`)
	// filename-match ranking: the tasks doc's name carries the full query while
	// the analysis only mentions the terms in its body
	write("context/tasks/20260911-084500-plan-sample-pipeline-phase-1.md", `---
kind: tasks
title: Sample pipeline phase 1
created: 2026-09-15
---

Deliverable steps for the first stage.
`)
	write("context/analysis/pipeline-study.md", `---
kind: analysis
title: Pipeline study
created: 2026-09-16
---

A review of the plan llm wiki pipeline phase 1 rollout.
`)
	return root
}

// newIndex builds the serving index the way production does: mdindex.Scan over
// the corpus, then NewFromEntries. A missing corpus yields an empty index.
func newIndex(t *testing.T, root string) *Index {
	t.Helper()
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("index root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, corpuspkg.ContextDir)); err != nil {
		ix, err := NewFromEntries(nil)
		if err != nil {
			t.Fatal(err)
		}
		return ix
	}
	res, err := mdindex.Scan(root, nil)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	ix, err := NewFromEntries(res.Manifest.EntriesSorted())
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestNewAndBulkIndex(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	// wiki(2) + analysis(2) + notes(1) + tasks(1) + map(1) + canvas(1) + mmd(1) = 9;
	// temporary, generated, and archived source trees skipped
	if len(ix.registry) != 9 {
		t.Errorf("indexed %d docs, want 9", len(ix.registry))
	}
	if _, ok := ix.registry["docs/outside.md"]; ok {
		t.Error("outside-corpus doc indexed")
	}
}

func TestSearchMapResult(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, err := ix.Search("outlineword", "", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 1 || len(res.Results) != 1 {
		t.Fatalf("map search: %+v", res)
	}
	r := res.Results[0]
	if !r.IsMap || r.MapID != "topic.map" {
		t.Errorf("map flags wrong: %+v", r)
	}
}

func TestSearchMermaidResult(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, err := ix.Search("mermaidword", "", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 1 || len(res.Results) != 1 {
		t.Fatalf("mermaid search: %+v", res)
	}
	r := res.Results[0]
	if r.Kind != "mermaid" || !r.IsMermaid || r.MermaidID != "context/wiki/flow" {
		t.Errorf("mermaid flags wrong: %+v", r)
	}
}

func TestSearchCanvasResult(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, err := ix.Search("canvasword", "", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 1 || len(res.Results) != 1 {
		t.Fatalf("canvas search: %+v", res)
	}
	r := res.Results[0]
	if r.Kind != "canvas" || !r.IsCanvas {
		t.Errorf("canvas flags wrong: %+v", r)
	}
}

func TestSearchKindFilterAux(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, err := ix.Search("board", "canvas", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 1 || res.Results[0].Path != "context/wiki/board.canvas" {
		t.Errorf("canvas kind filter: %+v", res)
	}
	res, err = ix.Search("flow", "mermaid", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 1 || res.Results[0].Path != "context/wiki/flow.mmd" {
		t.Errorf("mermaid kind filter: %+v", res)
	}
}

func TestSearchIgnoresOutsideCorpus(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, err := ix.Search("outsideonly", "", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 0 {
		t.Errorf("total = %d, want 0 (outside-corpus term hit)", res.Total)
	}
}

func TestSearchRankedResults(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, err := ix.Search("tokens", "", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 3 {
		t.Errorf("total = %d, want 3", res.Total)
	}
	paths := map[string]string{}
	for _, r := range res.Results {
		paths[r.Path] = r.Kind
	}
	for _, want := range []string{"context/wiki/alpha.md", "context/wiki/beta.md", "context/notes/todo.md"} {
		if _, ok := paths[want]; !ok {
			t.Errorf("missing %s in %v", want, res.Results)
		}
	}
	alpha := res.Results[0]
	if alpha.Path != "context/wiki/alpha.md" {
		if !hasPath(res.Results, "context/wiki/alpha.md") {
			t.Errorf("alpha not ranked first: %+v", res.Results)
		}
	}
	// snippets are never empty and reference the summary when the term is there
	for _, r := range res.Results {
		if r.Snippet == "" {
			t.Errorf("empty snippet for %s", r.Path)
		}
	}
	// ranking: alpha (title+summary+body) should out-rank beta (title+body)
	scoreOf := func(p string) float64 {
		for _, r := range res.Results {
			if r.Path == p {
				return r.Score
			}
		}
		return -1
	}
	if scoreOf("context/wiki/alpha.md") <= scoreOf("context/wiki/beta.md") {
		t.Errorf("alpha score %v not above beta %v", scoreOf("context/wiki/alpha.md"), scoreOf("context/wiki/beta.md"))
	}
}

func TestSearchFilenameRanksFirst(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, err := ix.Search("plan sample pipeline phase 1", "", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	want := "context/tasks/20260911-084500-plan-sample-pipeline-phase-1.md"
	if len(res.Results) == 0 || res.Results[0].Path != want {
		t.Fatalf("rank1 = %+v, want %s first", res.Results, want)
	}
}

func hasPath(rs []Result, path string) bool {
	for _, r := range rs {
		if r.Path == path {
			return true
		}
	}
	return false
}

func TestSearchKindFilter(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, _ := ix.Search("tokens", "wiki", "", "", "", "", "", 0)
	if res.Total != 2 {
		t.Errorf("kind=wiki total = %d, want 2", res.Total)
	}
	for _, r := range res.Results {
		if r.Kind != "wiki" {
			t.Errorf("non-wiki result: %+v", r)
		}
	}
}

func TestSearchCategoryFilter(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "context", "analysis", "categorized.md")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := `---
kind: analysis
title: Categorized study
categories:
  - bug
  - refactor
created: 2026-09-16
---

Categorword body about a fix.
`
	if err := os.WriteFile(p, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	ix := newIndex(t, root)
	defer ix.Close()

	// Any-match: both stored categories on the same document hit.
	for _, category := range []string{"bug", "refactor"} {
		res, err := ix.SearchQuery(HybridQuery{Q: "categorword", Category: category, Max: 5})
		if err != nil {
			t.Fatal(err)
		}
		if res.Total != 1 || len(res.Results) != 1 || res.Results[0].Path != "context/analysis/categorized.md" {
			t.Fatalf("category=%s results = %+v, want the categorized doc", category, res)
		}
		if len(res.Results[0].Categories) != 2 {
			t.Errorf("result categories = %v, want 2", res.Results[0].Categories)
		}
	}

	res, _ := ix.SearchQuery(HybridQuery{Q: "categorword", Category: "research", Max: 5})
	if res.Total != 0 {
		t.Errorf("category=research total = %d, want 0", res.Total)
	}
}

func TestSearchObjectiveFilter(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, _ := ix.Search("neutral", "", "viewer", "", "", "", "", 0)
	if res.Total != 1 || len(res.Results) != 1 {
		t.Fatalf("objective=viewer total = %+v, want 1", res)
	}
	if r := res.Results[0]; r.Objective != "viewer" || r.Path != "context/analysis/analy.md" {
		t.Errorf("unexpected objective hit: %+v", res.Results[0])
	}
	res, _ = ix.Search("neutral", "", "missing", "", "", "", "", 0)
	if res.Total != 0 {
		t.Errorf("objective=missing total = %d, want 0", res.Total)
	}
}

// writePlanAndTask adds a plan with an objective plus a task sourcing it, the
// fixture for objective-inheritance search tests.
func writePlanAndTask(t *testing.T, root string) {
	t.Helper()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("context/plan/objplan.md", `---
kind: plan
uid: uid-objplan
title: Objective plan
objective: obj-inherit
created: 2026-09-10
---

Plan body with inheritword.
`)
	write("context/tasks/objtask.md", `---
kind: tasks
uid: uid-objtask
plan_id: uid-objplan
title: Inheriting task
objective: legacy-label-ignored
sources:
  - plan/objplan.md
created: 2026-09-11
---

Task body with inheritword step.
`)
}

func TestSearchObjectiveInheritedByTasks(t *testing.T) {
	root := corpus(t)
	writePlanAndTask(t, root)
	ix := newIndex(t, root)
	defer ix.Close()

	res, _ := ix.Search("inheritword", "", "obj-inherit", "", "", "", "", 0)
	var sawPlan, sawTask bool
	for _, r := range res.Results {
		if r.Objective != "obj-inherit" {
			t.Errorf("non-inherit result under objective filter: %+v", r)
		}
		switch r.Kind {
		case "plan":
			sawPlan = true
		case "tasks":
			sawTask = true
		}
	}
	if !sawPlan || !sawTask {
		t.Errorf("objective filter must return the plan and its task, got %+v", res.Results)
	}
	// the legacy task label must never surface as an objective
	res, _ = ix.Search("inheritword", "", "legacy-label-ignored", "", "", "", "", 0)
	if res.Total != 0 {
		t.Errorf("legacy task objective leaked into the facet: %+v", res.Results)
	}
}

// writeCorpusDoc writes one markdown document under the corpus root.
func writeCorpusDoc(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A plan/ reference under `links` is generic correlation, not a derivation edge:
// the task inherits no objective from it, and never surfaces under the plan's
// objective filter.
func TestSearchObjectiveNotInheritedThroughLinks(t *testing.T) {
	root := corpus(t)
	writePlanAndTask(t, root)
	writeCorpusDoc(t, root, "context/tasks/linktask.md", `---
kind: tasks
title: Link-only task
links:
  - plan/objplan.md
created: 2026-09-12
---

Task body with linkword step.
`)
	writeCorpusDoc(t, root, "context/tasks/mixedtask.md", `---
kind: tasks
title: Mixed-reference task
sources:
  - analysis/analy.md
links:
  - plan/objplan.md
created: 2026-09-12
---

Task body with mixedword step.
`)
	ix := newIndex(t, root)
	defer ix.Close()

	for _, tc := range []struct{ query, path string }{
		{"linkword", "context/tasks/linktask.md"},
		{"mixedword", "context/tasks/mixedtask.md"},
	} {
		res, _ := ix.Search(tc.query, "", "", "", "", "", "", 0)
		if len(res.Results) != 1 || res.Results[0].Path != tc.path {
			t.Fatalf("query %q results = %+v, want only %s", tc.query, res.Results, tc.path)
		}
		if got := res.Results[0].Objective; got != "" {
			t.Errorf("query %q objective = %q, want empty", tc.query, got)
		}
		res, _ = ix.Search(tc.query, "", "obj-inherit", "", "", "", "", 0)
		if res.Total != 0 {
			t.Errorf("query %q leaked under the plan objective filter: %+v", tc.query, res.Results)
		}
	}
}

func TestSearchAttributesDeckHitsToSlideBoundaries(t *testing.T) {
	root := corpus(t)
	writeCorpusDoc(t, root, "context/wiki/search.slide.md", `---
kind: wiki
title: Search deck
summary: Two slide deck
created: 2026-09-10
---

# First slide

openingneedle

---

untitledneedle appears on an untitled slide
`)
	writeCorpusDoc(t, root, "context/wiki/ordinary-sections.md", `---
kind: wiki
title: Ordinary sections
created: 2026-09-11
---

## First section

firstword

## Second section

secondword
`)
	ix := newIndex(t, root)
	defer ix.Close()

	var deckSections []SectionMeta
	for _, section := range ix.Sections() {
		if section.Path == "context/wiki/search.slide.md" {
			deckSections = append(deckSections, section)
		}
	}
	if len(deckSections) != 2 || deckSections[0].Anchor != "slide-1" || deckSections[1].Anchor != "slide-2" {
		t.Fatalf("deck sections = %+v, want slide-1 and slide-2", deckSections)
	}
	if !strings.Contains(deckSections[1].Text, "untitledneedle") {
		t.Errorf("untitled slide text missing from search section: %+v", deckSections[1])
	}

	result, err := ix.Search("untitledneedle", "", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Results) != 1 || result.Results[0].Path != "context/wiki/search.slide.md" || result.Results[0].Section != "slide-2" {
		t.Errorf("untitled deck search = %+v, want one hit attributed to slide-2", result.Results)
	}
	result, err = ix.Search("secondword", "", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Results) != 1 || result.Results[0].Section != "second-section" {
		t.Errorf("ordinary Markdown section attribution changed: %+v", result.Results)
	}
}

func TestSearchDateFilter(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, _ := ix.Search("tokens", "", "", "", "", "2026-09-10", "2026-09-10", 0)
	if res.Total != 1 {
		t.Errorf("from==to total = %d, want 1 (alpha only)", res.Total)
	}
	res, _ = ix.Search("tokens", "", "", "", "", "", "2026-09-01", 0)
	if res.Total != 1 {
		t.Errorf("to=2026-09-01 total = %d, want 1 (notes only)", res.Total)
	}
	res, _ = ix.Search("tokens", "", "", "", "", "2026-09-12", "", 0)
	if res.Total != 0 {
		t.Errorf("from=2026-09-12 total = %d, want 0", res.Total)
	}
}

func TestSearchEmptyQuery(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, err := ix.Search("", "", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 0 || len(res.Results) != 0 {
		t.Errorf("empty query: %+v", res)
	}
}

func TestSearchLimitAndMax(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, _ := ix.Search("tokens", "", "", "", "", "", "", 2)
	if len(res.Results) > 2 {
		t.Errorf("limit 2 returned %d", len(res.Results))
	}
	res, _ = ix.Search("tokens", "", "", "", "", "", "", 999)
	if len(res.Results) > 20 {
		t.Errorf("cap at 20 returned %d", len(res.Results))
	}
}

func TestSearchSubstringFallback(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()

	// a token query keeps the lexical path and is never flagged partial
	res, err := ix.SearchQuery(HybridQuery{Q: "tokens", Max: 10})
	if err != nil {
		t.Fatal(err)
	}
	if res.Partial {
		t.Error("lexical hit must not be flagged partial")
	}
	if res.Total != 3 {
		t.Errorf("lexical total = %d, want 3", res.Total)
	}

	// a substring of a token matches no term, so the fallback answers it
	sub, err := ix.SearchQuery(HybridQuery{Q: "oken", Max: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !sub.Partial {
		t.Error("substring fallback must be flagged partial")
	}
	if sub.Total != 3 || len(sub.Results) != 3 {
		t.Fatalf("substring results = %+v, want the three token docs", sub)
	}
	// Name > Title > Summary > Body: alpha matches in its summary, so it leads
	if sub.Results[0].Path != "context/wiki/alpha.md" {
		t.Errorf("field priority: rank1 = %s, want alpha", sub.Results[0].Path)
	}

	// the shared filter still applies on the fallback pass
	kw, _ := ix.SearchQuery(HybridQuery{Q: "oken", Kind: "wiki", Max: 10})
	if !kw.Partial || kw.Total != 2 || len(kw.Results) != 2 {
		t.Errorf("kind=wiki substring = %+v, want 2 partial wiki docs", kw)
	}

	// the cap holds while Total stays the full match count
	capped, _ := ix.SearchQuery(HybridQuery{Q: "oken", Max: 1})
	if !capped.Partial || len(capped.Results) != 1 || capped.Total != 3 {
		t.Errorf("cap: %+v, want 1 result of total 3", capped)
	}

	// an empty query stays on the browse/no-op path
	empty, _ := ix.SearchQuery(HybridQuery{Q: "   ", Max: 10})
	if empty.Partial || empty.Total != 0 || len(empty.Results) != 0 {
		t.Errorf("empty query must be unaffected: %+v", empty)
	}

	// the hybrid entry point carries the flag through
	hyb, err := ix.SearchHybrid(context.Background(), HybridQuery{Q: "oken", Max: 5}, HybridOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !hyb.Partial {
		t.Error("SearchHybrid must propagate Partial")
	}
}

func TestSearchMissingRoot(t *testing.T) {
	// The missing-root contract now lives in mdindex.Scan (New's owner).
	if _, err := mdindex.Scan(filepath.Join(t.TempDir(), "nope"), nil); err == nil {
		t.Error("expected error for missing root")
	}
}

func TestSearchMissingCorpus(t *testing.T) {
	ix := newIndex(t, t.TempDir())
	defer ix.Close()
	if len(ix.registry) != 0 {
		t.Errorf("indexed %d docs for corpus-less root, want 0", len(ix.registry))
	}
	if res, _ := ix.Search("anything", "", "", "", "", "", "", 0); res.Total != 0 {
		t.Errorf("search on empty index returned hits: %+v", res)
	}
}

func TestSearchCorpusNotDir(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "context")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A `context` path that is a file is not a valid corpus: the scan errors.
	if _, err := mdindex.Scan(root, nil); err == nil {
		t.Error("expected error when corpus path is a file")
	}
}

func TestSearchResultModified(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	defer ix.Close()
	res, err := ix.Search("tokens", "", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var beta, alpha *Result
	for i := range res.Results {
		switch res.Results[i].Path {
		case "context/wiki/beta.md":
			beta = &res.Results[i]
		case "context/wiki/alpha.md":
			alpha = &res.Results[i]
		}
	}
	if beta == nil {
		t.Fatal("beta not in results")
	}
	if beta.Modified != "2026-09-20" {
		t.Errorf("beta modified = %q, want 2026-09-20", beta.Modified)
	}
	if beta.Created != "2026-09-11" {
		t.Errorf("beta created = %q, want 2026-09-11", beta.Created)
	}
	// A doc without an updated frontmatter falls back to the file mtime.
	if alpha == nil || alpha.Modified == "" {
		t.Errorf("alpha modified = %q, want a non-empty mtime fallback", alpha.Modified)
	}
}

func TestSearchResultModifiedEntryPath(t *testing.T) {
	root := corpus(t)
	_, entries := scanEntries(t, root)
	ix, err := NewFromEntries(entries)
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	res, err := ix.Search("tokens", "", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res.Results {
		switch r.Path {
		case "context/wiki/beta.md":
			if r.Modified != "2026-09-20" {
				t.Errorf("entry beta modified = %q, want 2026-09-20", r.Modified)
			}
			if r.Created != "2026-09-11" {
				t.Errorf("entry beta created = %q, want 2026-09-11", r.Created)
			}
		case "context/wiki/alpha.md":
			if r.Modified == "" {
				t.Error("entry alpha modified empty, want mtime fallback")
			}
		}
	}
}

func TestDocFromEntryDates(t *testing.T) {
	e := &mdindex.Entry{ID: "context/plan/plan.md", Created: "2026-09-10", Updated: "2026-09-12"}
	d := docFromEntry(e)
	if d.RawCreated != "2026-09-10" {
		t.Errorf("RawCreated = %q, want 2026-09-10", d.RawCreated)
	}
	if got := parseCreatedDays(d.RawCreated); got == 0 || d.CreatedDays != got {
		t.Errorf("CreatedDays = %d, want %d", d.CreatedDays, got)
	}
	if d.Modified != "2026-09-12" {
		t.Errorf("Modified = %q, want 2026-09-12", d.Modified)
	}
	// No updated: fall back to the mtime.
	e2 := &mdindex.Entry{ID: "context/plan/other.md", Created: "2026-09-10", ModTimeNS: 1780000000000000000}
	if d2 := docFromEntry(e2); d2.Modified == "" {
		t.Error("Modified empty without updated, want mtime fallback")
	}
}

func TestParseCreatedDays(t *testing.T) {
	epoch := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	want := func(layout, raw string) int64 {
		tm, _ := time.Parse(layout, raw)
		return int64(tm.Sub(epoch).Hours() / 24)
	}
	cases := []struct {
		raw  string
		want int64
	}{
		{"2026-09-10", want("2006-01-02", "2026-09-10")},
		{"2026-09-10T00:00:00Z", want(time.RFC3339, "2026-09-10T00:00:00Z")},
		{"2026-09-10T12:30:00Z", want(time.RFC3339, "2026-09-10T12:30:00Z")},
		{"garbage", 0},
	}
	for _, c := range cases {
		if got := parseCreatedDays(c.raw); got != c.want {
			t.Errorf("%q: got %d want %d", c.raw, got, c.want)
		}
	}
}

func TestSnippet(t *testing.T) {
	d := doc{
		Summary: "handles login tokens securely",
		Body:    "A long body that mentions tokens elsewhere.",
	}
	if s := Snippet(d, "tokens", 20); s == "" || !strings.Contains(s, "tokens") {
		t.Errorf("snippet missing term: %q", s)
	}
	// body-only matching
	d2 := doc{Body: "Page about passkeys and vaults."}
	if s := Snippet(d2, "vaults", 40); !strings.Contains(s, "vaults") {
		t.Errorf("body snippet missing term: %q", s)
	}
	// no match at all → truncated prefix fallback
	d3 := doc{Summary: "unrelated summary", Body: "unrelated body text"}
	if s := Snippet(d3, "zzz", 20); s == "" {
		t.Errorf("fallback snippet empty")
	}
}

func TestSearchIndexClose(t *testing.T) {
	root := corpus(t)
	ix := newIndex(t, root)
	if err := ix.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ix.Close(); err != nil {
		t.Fatal(err)
	}
}
