package mdindex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeDoc(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanDerivesFacetsAndSections(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "context/analysis/a.md", `---
kind: analysis
status: active
objective: obj-x
title: Hybrid search
summary: design
topics:
  - context-search
  - viewer
entities:
  - bleve
created: 2026-09-01
---

## One

body one

## Two

`+"```\n## not a heading\n```\n")

	res, err := Scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := res.Manifest.Entries["context/analysis/a.md"]
	if !ok {
		t.Fatalf("entry missing: %+v", res.Manifest.Entries)
	}
	if e.Kind != "analysis" || e.Status != "active" || e.Objective != "obj-x" {
		t.Errorf("facets wrong: %+v", e)
	}
	if len(e.Topics) != 2 || e.Topics[0] != "context-search" || len(e.Entities) != 1 {
		t.Errorf("topics/entities wrong: %v / %v", e.Topics, e.Entities)
	}
	if len(e.Sections) != 3 || e.Sections[0].Heading != "" || e.Sections[1].ID != "one" || e.Sections[2].ID != "two" {
		t.Errorf("sections wrong: %+v", e.Sections)
	}
	f := res.Manifest.Facets()
	if len(f.Kinds) != 1 || f.Kinds[0] != "analysis" || len(f.Topics) != 2 || len(f.Entities) != 1 {
		t.Errorf("facets summary wrong: %+v", f)
	}
	if f.Objectives[0] != "obj-x" || f.Statuses[0] != "active" {
		t.Errorf("facets summary wrong: %+v", f)
	}
}

func TestScanUsesSlideBoundariesOnlyForDeckDocuments(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "context/wiki/deck.slide.md", `---
kind: wiki
title: Search deck
summary: Deck summary
created: 2026-09-10
---

## Titled slide

first body

---

untitled body
`)
	writeDoc(t, root, "context/wiki/ordinary.md", `---
kind: wiki
title: Ordinary page
created: 2026-09-11
---

## Titled slide

first body

## Another heading

ordinary body
`)

	result, err := Scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	deck := result.Manifest.Entries["context/wiki/deck.slide.md"]
	if deck == nil {
		t.Fatal("deck entry missing")
	}
	if len(deck.Sections) != 2 || deck.Sections[0].ID != "slide-1" || deck.Sections[1].ID != "slide-2" || deck.Sections[1].Heading != "" {
		t.Errorf("deck sections = %+v, want titled slide-1 and untitled slide-2", deck.Sections)
	}
	for _, section := range deck.Sections {
		if strings.Contains(section.Heading, "Search deck") || strings.Contains(section.Heading, "Deck summary") {
			t.Errorf("frontmatter leaked into deck sections: %+v", deck.Sections)
		}
	}

	ordinary := result.Manifest.Entries["context/wiki/ordinary.md"]
	if ordinary == nil {
		t.Fatal("ordinary Markdown entry missing")
	}
	if len(ordinary.Sections) != 3 || ordinary.Sections[1].ID != "titled-slide" || ordinary.Sections[2].ID != "another-heading" {
		t.Errorf("ordinary Markdown did not keep heading sections: %+v", ordinary.Sections)
	}
}

func TestScanViewsAuxResources(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "context/wiki/flow.mmd", "flowchart TD\n  A --> B\n")
	writeDoc(t, root, "context/wiki/board.canvas", `{"nodes":[],"edges":[]}`)

	res, err := Scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	mmd, ok := res.Manifest.Entries["context/wiki/flow.mmd"]
	if !ok {
		t.Fatalf("mermaid entry missing: %+v", res.Manifest.Entries)
	}
	if mmd.Kind != "mermaid" || mmd.Title != "flow" || mmd.Name != "flow" {
		t.Errorf("mermaid entry wrong: %+v", mmd)
	}
	if mmd.Body != "flowchart TD\n  A --> B\n" || len(mmd.Sections) != 0 {
		t.Errorf("mermaid body/sections wrong: %q / %+v", mmd.Body, mmd.Sections)
	}
	canvas, ok := res.Manifest.Entries["context/wiki/board.canvas"]
	if !ok {
		t.Fatalf("canvas entry missing: %+v", res.Manifest.Entries)
	}
	if canvas.Kind != "canvas" || canvas.Title != "board" || canvas.Name != "board" {
		t.Errorf("canvas entry wrong: %+v", canvas)
	}
	// Synthesized kinds surface in the facet summary for filter dropdowns.
	kinds := res.Manifest.Facets().Kinds
	if len(kinds) != 2 || kinds[0] != "canvas" || kinds[1] != "mermaid" {
		t.Errorf("facet kinds wrong: %v", kinds)
	}
}

func TestScanNamesMaterialsWithoutFrontmatter(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "context/renders/materials/s/four-key-metrics.it.md",
		"<!-- material: concept=wiki/architecture/four-key-metrics; syllabus=s; lang=it -->\n\n# Quattro metriche — guida\n\nbody\n")
	writeDoc(t, root, "context/renders/materials/s/four-key-metrics.it.ledger.json", "{}\n")
	writeDoc(t, root, "context/renders/materials/s/four-key-metrics.it.md.meta.yaml", "schema_version: \"1.0\"\n")

	res, err := Scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := res.Manifest.Entries["context/renders/materials/s/four-key-metrics.it.md"]
	if !ok {
		t.Fatalf("material missing from the manifest: %+v", res.Manifest.Entries)
	}
	if e.Kind != "material" || e.Title != "Quattro metriche — guida" {
		t.Errorf("material kind/title wrong: %+v", e)
	}
	if _, indexed := res.Manifest.Entries["context/renders/materials/s/four-key-metrics.it.ledger.json"]; indexed {
		t.Error("the ledger sidecar must not be indexed")
	}
	if _, indexed := res.Manifest.Entries["context/renders/materials/s/four-key-metrics.it.md.meta.yaml"]; indexed {
		t.Error("the metadata companion must not be indexed")
	}
}

func TestScanSkipsExcludedDirs(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "context/analysis/keep.md", "---\nkind: analysis\n---\nbody\n")
	writeDoc(t, root, "context/.refs/big/ignore.md", "---\nkind: analysis\n---\nbody\n")
	writeDoc(t, root, "context/.tmp/ignore.md", "---\nkind: analysis\n---\nbody\n")

	res, err := Scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Manifest.Entries) != 1 {
		t.Errorf("expected only the kept doc, got %d: %v", len(res.Manifest.Entries), res.Changed)
	}
	if _, ok := res.Manifest.Entries["context/analysis/keep.md"]; !ok {
		t.Error("kept doc missing")
	}
}

// TestScanIncludesInstructions guards that context/instructions is corpus
// content: the shared exclusion set (mirrored in the web bundle) no longer
// skips it, so the index and the tree carry the per-type contract modules.
func TestScanIncludesInstructions(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "context/instructions/plan.md", "---\nkind: instructions\n---\nbody\n")

	res, err := Scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := res.Manifest.Entries["context/instructions/plan.md"]
	if !ok {
		t.Fatalf("instruction doc not scanned: %v", res.Manifest.Entries)
	}
	if e.Kind != "instructions" {
		t.Errorf("instruction kind = %q, want instructions", e.Kind)
	}
}

func TestScanIncremental(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "context/analysis/a.md", "---\nkind: analysis\n---\none\n")
	writeDoc(t, root, "context/analysis/b.md", "---\nkind: analysis\n---\ntwo\n")

	first, err := Scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Changed) != 2 {
		t.Errorf("first scan should change 2 docs, got %v", first.Changed)
	}

	// No change: manifest reused, no changed docs.
	second, err := Scan(root, first.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Changed) != 0 || second.Unchanged != 2 {
		t.Errorf("expected no changes and 2 unchanged, got changed=%v unchanged=%d", second.Changed, second.Unchanged)
	}

	// Modify one file with a different size so mtime/size detects it.
	writeDoc(t, root, "context/analysis/a.md", "---\nkind: analysis\n---\none modified with more text\n")
	third, err := Scan(root, first.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if len(third.Changed) != 1 || third.Changed[0] != "context/analysis/a.md" {
		t.Errorf("expected only a.md changed, got %v", third.Changed)
	}

	// Remove a file.
	if err := os.Remove(filepath.Join(root, "context/analysis/b.md")); err != nil {
		t.Fatal(err)
	}
	fourth, err := Scan(root, third.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if len(fourth.Removed) != 1 || fourth.Removed[0] != "context/analysis/b.md" {
		t.Errorf("expected b.md removed, got %v", fourth.Removed)
	}
}

func TestEnsureFreshPersistsManifest(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "context/analysis/a.md", "---\nkind: analysis\n---\nbody\n")

	first, err := EnsureFresh(root)
	if err != nil {
		t.Fatal(err)
	}
	if first.FromCache {
		t.Error("first refresh must not be from cache")
	}
	if _, err := os.Stat(filepath.Join(root, ManifestFile)); err != nil {
		t.Fatalf("manifest not written: %v", err)
	}

	second, err := EnsureFresh(root)
	if err != nil {
		t.Fatal(err)
	}
	if !second.FromCache || len(second.Changed) != 0 {
		t.Errorf("second refresh should reuse cache with no changes: %+v", second)
	}
}

func TestManifestSaveLoadRoundTripAndVersion(t *testing.T) {
	root := t.TempDir()
	m := &Manifest{Version: ManifestVersion, Entries: map[string]*Entry{
		"context/analysis/a.md": {ID: "context/analysis/a.md", Kind: "analysis", Hash: "x"},
	}}
	path := filepath.Join(root, ManifestFile)
	if err := m.Save(path); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || got == nil {
		t.Fatalf("load failed: %v %v", got, err)
	}
	if got.Entries["context/analysis/a.md"].Kind != "analysis" {
		t.Errorf("round trip lost data: %+v", got.Entries)
	}

	// Stale version is ignored.
	if err := os.WriteFile(path, []byte(`{"version":0,"entries":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := Load(path); got != nil {
		t.Errorf("stale-version manifest must be ignored, got %+v", got)
	}
}

func TestRefreshLockSingleWriter(t *testing.T) {
	root := t.TempDir()
	release, ok := RefreshLock(root)
	if !ok {
		t.Fatal("first lock must succeed")
	}
	if _, ok2 := RefreshLock(root); ok2 {
		t.Error("second concurrent lock must fail")
	}
	release()
	release2, ok3 := RefreshLock(root)
	if !ok3 {
		t.Error("lock must be acquirable after release")
	}
	release2()
}

func TestRefreshLockIgnoresLeftoverFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, CacheDir, "refresh.lock")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	// A file left by a process that died without releasing the lock.
	if err := os.WriteFile(path, []byte("2020-01-01T00:00:00Z\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	release, ok := RefreshLock(root)
	if !ok {
		t.Fatal("a leftover lock file must not block the lock")
	}
	release()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("release must keep the lock file (removing it is a race): %v", err)
	}
}

func TestEntriesSortedAndFacetsNilSafe(t *testing.T) {
	m := &Manifest{Entries: map[string]*Entry{
		"context/b.md": {ID: "context/b.md"},
		"context/a.md": {ID: "context/a.md"},
	}}
	got := m.EntriesSorted()
	if len(got) != 2 || got[0].ID != "context/a.md" || got[1].ID != "context/b.md" {
		t.Errorf("EntriesSorted not ordered: %v", got)
	}
	var nilM *Manifest
	if f := nilM.Facets(); f == nil || len(f.Kinds) != 0 {
		t.Errorf("nil manifest facets must be an empty summary, got %+v", f)
	}
}

func TestManifestSetRootAndLoadBody(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "context/analysis/a.md", "---\nkind: analysis\n---\n\n## H\n\nthe body text\n")
	res, err := Scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Manifest.Save(filepath.Join(root, ManifestFile)); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(filepath.Join(root, ManifestFile))
	if err != nil || loaded == nil {
		t.Fatalf("load: %v %v", loaded, err)
	}
	loaded.SetRoot(root)
	e := loaded.Entries["context/analysis/a.md"]
	if err := e.LoadBody(); err != nil {
		t.Fatalf("LoadBody: %v", err)
	}
	if !strings.Contains(e.Body, "the body text") || e.Name == "" {
		t.Errorf("LoadBody did not refresh body/name: %+v", e)
	}
	// Second call is a no-op.
	if err := e.LoadBody(); err != nil {
		t.Errorf("second LoadBody: %v", err)
	}
}

func TestScanResolvesTaskObjectiveFromPlan(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "context/plan/p.md", `---
kind: plan
uid: uid-plan-p
objective: obj-x
---

body
`)
	// The task→plan edge is the typed `plan_id`; the `sources` citation below it
	// is human-readable derivation prose and carries no weight on its own.
	writeDoc(t, root, "context/tasks/t.md", `---
kind: tasks
uid: uid-task-t
plan_id: uid-plan-p
status: pending
sources:
  - plan/p.md
---

body
`)
	writeDoc(t, root, "context/tasks/own.md", `---
kind: tasks
uid: uid-task-own
plan_id: uid-plan-p
status: pending
objective: should-be-ignored
sources:
  - plan/p.md
---

body
`)
	// No `plan_id`: a `links` citation is correlation, never a derivation edge.
	writeDoc(t, root, "context/tasks/linked.md", `---
kind: tasks
uid: uid-task-linked
status: pending
objective: should-be-ignored
links:
  - plan/p.md
---

body
`)
	// `plan_id` decides: a task whose `sources` prose names another plan still
	// derives from the plan its typed field points at.
	writeDoc(t, root, "context/plan/q.md", "---\nkind: plan\nuid: uid-plan-q\nobjective: obj-y\n---\n\nbody\n")
	writeDoc(t, root, "context/tasks/swapped.md", "---\nkind: tasks\nuid: uid-task-swapped\nplan_id: uid-plan-p\nstatus: pending\nsources:\n  - plan/q.md\n---\n\nbody\n")
	// A `sources` analysis plus a `links` plan is still not a plan reference.
	writeDoc(t, root, "context/tasks/mixed.md", `---
kind: tasks
uid: uid-task-mixed
status: pending
sources:
  - analysis/a.md
links:
  - plan/p.md
---

body
`)
	writeDoc(t, root, "context/tasks/loose.md", `---
kind: tasks
status: pending
---

body
`)

	res, err := Scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Manifest.Entries["context/tasks/t.md"].Objective; got != "obj-x" {
		t.Errorf("sourced task objective = %q, want obj-x", got)
	}
	// A task's own `objective` is never authoritative: the plan's wins.
	if got := res.Manifest.Entries["context/tasks/own.md"].Objective; got != "obj-x" {
		t.Errorf("sourced task own objective must be ignored and inherited: %q", got)
	}
	// `links` is correlation, not a derivation edge: a links-only task keeps no
	// plan association, so it inherits no objective.
	if got := res.Manifest.Entries["context/tasks/linked.md"].Objective; got != "" {
		t.Errorf("links-only task objective = %q, want empty", got)
	}
	if got := res.Manifest.Entries["context/tasks/linked.md"].PlanRef; got != "" {
		t.Errorf("links-only task plan ref = %q, want empty", got)
	}
	// A non-plan `sources` entry does not re-open the `links` list either.
	if got := res.Manifest.Entries["context/tasks/mixed.md"].PlanRef; got != "" {
		t.Errorf("mixed-reference task plan ref = %q, want empty", got)
	}
	if got := res.Manifest.Entries["context/tasks/mixed.md"].Objective; got != "" {
		t.Errorf("mixed-reference task objective = %q, want empty", got)
	}
	if got := res.Manifest.Entries["context/tasks/loose.md"].Objective; got != "" {
		t.Errorf("loose task objective = %q, want empty", got)
	}
	if got := res.Manifest.Entries["context/tasks/t.md"].PlanRef; got != "context/plan/p.md" {
		t.Errorf("plan ref = %q, want context/plan/p.md", got)
	}
	// the typed `plan_id` wins over the plan its `sources` prose names
	if got := res.Manifest.Entries["context/tasks/swapped.md"].PlanRef; got != "context/plan/p.md" {
		t.Errorf("swapped plan ref = %q, want the plan_id target context/plan/p.md", got)
	}
	if got := res.Manifest.Entries["context/tasks/swapped.md"].Objective; got != "obj-x" {
		t.Errorf("swapped objective = %q, want obj-x from the plan_id target", got)
	}
}

func TestScanRefreshesTaskObjectiveOnPlanChange(t *testing.T) {
	root := t.TempDir()
	plan := `---
kind: plan
uid: uid-plan-p
objective: obj-x
---

body
`
	writeDoc(t, root, "context/plan/p.md", plan)
	writeDoc(t, root, "context/tasks/t.md", `---
kind: tasks
uid: uid-task-t
plan_id: uid-plan-p
sources:
  - plan/p.md
---

body
`)
	first, err := Scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := first.Manifest.Entries["context/tasks/t.md"].Objective; got != "obj-x" {
		t.Fatalf("first objective = %q, want obj-x", got)
	}

	writeDoc(t, root, "context/plan/p.md", strings.Replace(plan, "obj-x", "obj-y", 1))
	second, err := Scan(root, first.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if got := second.Manifest.Entries["context/tasks/t.md"].Objective; got != "obj-y" {
		t.Errorf("task objective after plan edit = %q, want obj-y", got)
	}
}
