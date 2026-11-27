package cmd

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// checkDocFixture writes a plan-shaped document with two checklist sections and
// returns its context-relative path.
func checkDocFixture(t *testing.T, dir string) string {
	t.Helper()
	rel := "context/plan/20260101-000000-plan-x.md"
	writeTestFile(t, dir+"/"+rel, `---
kind: plan
uid: 01a0e43d-a000-7000-a000-000000000001
status: active
created: 2026-01-01T00:00:00Z
updated: 2026-01-01T00:00:00Z
project: p
---

## Phases

- [ ] one
- [ ] two

## Completion criteria

- [ ] three
`)
	return rel
}

func TestContextCheckByAnchorAcrossSections(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)

	out := execute(t, contextCheckCmd, nil, rel, "c3", "--done")
	if !strings.Contains(string(out), "3") && !strings.Contains(string(out), "c3") {
		t.Errorf("unexpected output: %q", out)
	}
	body := mustReadFile(t, dir+"/"+rel)
	if !strings.Contains(body, "- [x] three <!-- c3 -->") {
		t.Errorf("third item (second section) not ticked:\n%s", body)
	}
	if !strings.Contains(body, "updated: 2026-01-02T03:04:05Z") {
		t.Errorf("updated not refreshed:\n%s", body)
	}
}

func TestContextCheckStaleExpectedRevisionPreservesProposal(t *testing.T) {
	dir := runInTempDir(t)
	rel := checkDocFixture(t, dir)
	original := mustReadFile(t, filepath.Join(dir, rel))
	stale := contextDocumentRevision([]byte(original))
	current := strings.Replace(original, "- [ ] one", "- [ ] external", 1)
	writeTestFile(t, filepath.Join(dir, rel), current)
	shouldExitWithCode(t, 4, func() string {
		return string(execute(t, contextCheckCmd, nil, rel, "c1", "--done", "--expected-revision", stale))
	})
	if got := mustReadFile(t, filepath.Join(dir, rel)); got != current {
		t.Fatalf("stale check overwrote intervening edit:\n%s", got)
	}
}

func TestContextCheckByOrdinalFallback(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)

	execute(t, contextCheckCmd, nil, rel, "2", "--wip")
	body := mustReadFile(t, dir+"/"+rel)
	if !strings.Contains(body, "- [~] two <!-- c2 -->") {
		t.Errorf("ordinal fallback failed:\n%s", body)
	}
}

func TestContextCheckBlockReason(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)

	execute(t, contextCheckCmd, nil, rel, "c1", "--block", "--reason", "needs data")
	body := mustReadFile(t, dir+"/"+rel)
	if !strings.Contains(body, "- [!] one (blocked: needs data) <!-- c1 -->") {
		t.Errorf("block+reason failed:\n%s", body)
	}
}

func TestContextCheckErrors(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)

	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextCheckCmd, nil, rel, "c9", "--done"))
	})
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextCheckCmd, nil, rel, "c1"))
	})
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextCheckCmd, nil, rel, "c1", "--done", "--wip"))
	})
}

func TestContextCheckMultipleIDsAppliesOneState(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)

	out := string(execute(t, contextCheckCmd, nil, rel, "c1", "c3", "--state", "block", "--reason", "needs data"))
	if !strings.Contains(out, "2 item(s) updated") {
		t.Fatalf("multi-ID result = %q", out)
	}
	body := mustReadFile(t, filepath.Join(dir, rel))
	for _, want := range []string{
		"- [!] one (blocked: needs data) <!-- c1 -->",
		"- [ ] two <!-- c2 -->",
		"- [!] three (blocked: needs data) <!-- c3 -->",
		"updated: 2026-01-02T03:04:05Z",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("expected %q in document:\n%s", want, body)
		}
	}
}

func TestContextCheckMultipleIDsPreflightLeavesDocumentUnchanged(t *testing.T) {
	cases := []struct {
		name      string
		ambiguous bool
		args      []string
	}{
		{name: "missing later id", args: []string{"c1", "c99", "--state", "done"}},
		{name: "ambiguous id", ambiguous: true, args: []string{"c1", "c2", "--state", "done"}},
		{name: "duplicate normalized id", args: []string{"c1", "C1", "--state", "done"}},
		{name: "ordinal in multi-id list", args: []string{"c1", "2", "--state", "done"}},
		{name: "mixed batch selector", args: []string{"c1", "c2", "--state", "done", "--all"}},
		{name: "multi-id waiver", args: []string{"c1", "c2", "--waive", "--reason", "not applicable"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := runInTempDir(t)
			var rel string
			if tc.ambiguous {
				rel = ambiguousCheckDocFixture(t, dir)
			} else {
				rel = checkDocFixture(t, dir)
			}
			path := filepath.Join(dir, rel)
			before := mustReadFile(t, path)

			shouldExitWithCode(t, 1, func() string {
				args := append([]string{rel}, tc.args...)
				return string(execute(t, contextCheckCmd, nil, args...))
			})
			if after := mustReadFile(t, path); after != before {
				t.Fatalf("failed multi-ID preflight changed the document:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}

func TestContextCheckMultipleIDsStaleRevisionPreservesDocument(t *testing.T) {
	dir := runInTempDir(t)
	rel := checkDocFixture(t, dir)
	path := filepath.Join(dir, rel)
	original := mustReadFile(t, path)
	stale := contextDocumentRevision([]byte(original))
	current := strings.Replace(original, "- [ ] one", "- [ ] external", 1)
	writeTestFile(t, path, current)

	shouldExitWithCode(t, 4, func() string {
		return string(execute(t, contextCheckCmd, nil, rel, "c1", "c3", "--state", "done", "--expected-revision", stale))
	})
	if after := mustReadFile(t, path); after != current {
		t.Fatalf("stale multi-ID write overwrote intervening edit:\n%s", after)
	}
}

func ambiguousCheckDocFixture(t *testing.T, dir string) string {
	t.Helper()
	rel := "context/plan/20260101-000000-plan-amb.md"
	writeTestFile(t, dir+"/"+rel, `---
kind: plan
uid: 01a0e43d-a000-7000-a000-000000000002
status: active
created: 2026-01-01T00:00:00Z
updated: 2026-01-01T00:00:00Z
project: p
---

## Phase 1

- [ ] a1 <!-- c1 -->
- [ ] a2 <!-- c2 -->

## Phase 2

- [ ] b1 <!-- c1 -->
- [ ] b2 <!-- c2 -->
`)
	return rel
}

// TestContextCheckAmbiguousIDRefused is the end-to-end guard: `sdt context
// check` on a document whose per-section ids collide must refuse rather than
// mutate the first match.
func TestContextCheckAmbiguousIDRefused(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := ambiguousCheckDocFixture(t, dir)
	before := mustReadFile(t, dir+"/"+rel)

	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextCheckCmd, nil, rel, "c1", "--done"))
	})
	if after := mustReadFile(t, dir+"/"+rel); after != before {
		t.Errorf("an ambiguous id must not write:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// The ordinal fallback still ticks one specific item (the 3rd = b1).
	execute(t, contextCheckCmd, nil, rel, "3", "--done")
	if after := mustReadFile(t, dir+"/"+rel); !strings.Contains(after, "- [x] b1 <!-- c1 -->") {
		t.Errorf("ordinal fallback should tick b1:\n%s", after)
	}
}

// phaseCheckDocFixture writes a plan with two distinct `## Phase <n>` sections
// and unique ids, for the batch selector tests.

func phaseCheckDocFixture(t *testing.T, dir string) string {
	t.Helper()
	rel := "context/plan/20260101-000000-plan-phases.md"
	writeTestFile(t, dir+"/"+rel, `---
kind: plan
uid: 01a0e43d-a000-7000-a000-000000000003
status: active
created: 2026-01-01T00:00:00Z
updated: 2026-01-01T00:00:00Z
project: p
---

## Phase 1

- [ ] alpha one <!-- c1 -->
- [ ] alpha two <!-- c2 -->

## Phase 2

- [ ] beta one <!-- c3 -->
- [ ] beta two <!-- c4 -->
`)
	return rel
}

// TestContextCheckBatchAll guards F5: `--all` ticks every item in one call.

func TestContextCheckBatchAll(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)
	out := execute(t, contextCheckCmd, nil, rel, "--done", "--all")
	if !strings.Contains(string(out), "3 item(s) updated") {
		t.Errorf("batch output = %q", out)
	}
	body := mustReadFile(t, dir+"/"+rel)
	for _, want := range []string{"- [x] one <!-- c1 -->", "- [x] two <!-- c2 -->", "- [x] three <!-- c3 -->"} {
		if !strings.Contains(body, want) {
			t.Errorf("expected %q in:\n%s", want, body)
		}
	}
}

// TestContextCheckBatchGrep guards F5: `--grep` ticks only matching items.

func TestContextCheckBatchGrep(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)
	execute(t, contextCheckCmd, nil, rel, "--done", "--grep", "two")
	body := mustReadFile(t, dir+"/"+rel)
	if !strings.Contains(body, "- [x] two <!-- c2 -->") {
		t.Errorf("grep did not tick 'two':\n%s", body)
	}
	if strings.Contains(body, "- [x] one") || strings.Contains(body, "- [x] three") {
		t.Errorf("grep ticked a non-matching item:\n%s", body)
	}
}

// TestContextCheckBatchPhase guards F5: `--phase <n>` scopes the batch to one
// phase section.

func TestContextCheckBatchPhase(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := phaseCheckDocFixture(t, dir)
	execute(t, contextCheckCmd, nil, rel, "--done", "--phase", "1")
	body := mustReadFile(t, dir+"/"+rel)
	if !strings.Contains(body, "- [x] alpha one <!-- c1 -->") || !strings.Contains(body, "- [x] alpha two <!-- c2 -->") {
		t.Errorf("phase 1 not fully ticked:\n%s", body)
	}
	if strings.Contains(body, "- [x] beta") {
		t.Errorf("phase batch ticked another phase:\n%s", body)
	}
}

// TestContextCheckBatchNeedsSelector guards F5: a batch with no selector is an
// error, never a silent no-op.

func TestContextCheckBatchNeedsSelector(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextCheckCmd, nil, rel, "--done"))
	})
}

// TestContextNewPlanStampsChecklistAnchors guards F4: a plan created from
// --input has its checklist items anchored so `check <plan> cN` works.

func TestContextNewPlanStampsChecklistAnchors(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 9, 20, 10, 0, 0, 0, time.UTC))
	out := execute(t, contextNewCmd, nil, "--type", "plan", "--slug", "p", "--summary", "s",
		"--input", "## Phases\n\n- [ ] a\n- [ ] b\n")
	path := strings.TrimSpace(string(out))
	body := mustReadFile(t, filepath.Join(dir, path))
	if !strings.Contains(body, "- [ ] a <!-- c1 -->") || !strings.Contains(body, "- [ ] b <!-- c2 -->") {
		t.Errorf("plan checklist anchors not stamped:\n%s", body)
	}
}

// TestContextCheckWaive guards F16: a waiver records a structured annotation and
// keeps the item unfinished, never a false pass.

func TestContextCheckWaive(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)
	execute(t, contextCheckCmd, nil, rel, "c1", "--waive", "--reason", "no browser")
	body := mustReadFile(t, dir+"/"+rel)
	if !strings.Contains(body, "- [~] one (waived: no browser) <!-- c1 -->") {
		t.Errorf("waiver not recorded:\n%s", body)
	}
	if strings.Contains(body, "- [x] one") {
		t.Errorf("waiver must not mark the item done:\n%s", body)
	}
}

func TestContextCheckWaiveRequiresReason(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextCheckCmd, nil, rel, "c1", "--waive"))
	})
}

// TestContextCheckRecordsProvenance guards F20: --agent/--model/--session are
// written to the frontmatter on a state mutation.

func TestContextCheckRecordsProvenance(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)
	execute(t, contextCheckCmd, nil, rel, "c1", "--done", "--agent", "opencode", "--model", "deepseek", "--session", "s1")
	body := mustReadFile(t, dir+"/"+rel)
	for _, want := range []string{"agent: opencode", "model: deepseek", "session: s1"} {
		if !strings.Contains(body, want) {
			t.Errorf("provenance %q missing:\n%s", want, body)
		}
	}
}

// TestContextCheckStatePendingIsTheReset: the documented reset word was refused
// while the stored one worked. Both now spell the same move, so the help and the
// binary agree.
func TestContextCheckStatePendingIsTheReset(t *testing.T) {
	for _, word := range []string{"pending", "todo"} {
		dir := runInTempDir(t)
		stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
		rel := checkDocFixture(t, dir)
		execute(t, contextCheckCmd, nil, rel, "1", "--state", "done")
		execute(t, contextCheckCmd, nil, rel, "1", "--state", word)

		body := mustReadFile(t, filepath.Join(dir, rel))
		if !strings.Contains(body, "- [ ] one") {
			t.Errorf("--state %s did not reset the item:\n%s", word, body)
		}
	}
}

// TestContextCheckBatchSection guards the answered gap: a plan's non-phase
// section — `## Validation`, `## Completion criteria` — ticks in one call by its
// heading, instead of one `--grep` per cell.

func TestContextCheckBatchSection(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)
	execute(t, contextCheckCmd, nil, rel, "--done", "--section", "Completion criteria")
	body := mustReadFile(t, dir+"/"+rel)
	if !strings.Contains(body, "- [x] three <!-- c3 -->") {
		t.Errorf("section item not ticked:\n%s", body)
	}
	if strings.Contains(body, "- [x] one") || strings.Contains(body, "- [x] two") {
		t.Errorf("--section ticked another section:\n%s", body)
	}
}

// TestContextCheckBatchSectionID addresses the same section by its stable id,
// the rule `read --section` and `edit --section` already resolve with.

func TestContextCheckBatchSectionID(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := checkDocFixture(t, dir)
	execute(t, contextCheckCmd, nil, rel, "--done", "--section", "completion-criteria")
	body := mustReadFile(t, dir+"/"+rel)
	if !strings.Contains(body, "- [x] three <!-- c3 -->") {
		t.Errorf("stable id did not select the section:\n%s", body)
	}
}

// TestContextCheckBatchPhaseIsSectionShortcut pins the answered shape:
// `--phase <n>` is `--section "Phase <n>"`, not a second boundary rule.

func TestContextCheckBatchPhaseIsSectionShortcut(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := phaseCheckDocFixture(t, dir)
	execute(t, contextCheckCmd, nil, rel, "--done", "--phase", "1")
	viaPhase := mustReadFile(t, dir+"/"+rel)

	rel = phaseCheckDocFixture(t, dir)
	execute(t, contextCheckCmd, nil, rel, "--done", "--section", "Phase 1")
	viaSection := mustReadFile(t, dir+"/"+rel)
	if viaPhase != viaSection {
		t.Errorf("--phase and --section \"Phase 1\" disagree:\n--phase:\n%s\n--section:\n%s", viaPhase, viaSection)
	}
}

// TestContextCheckBatchSelectorConflict refuses two selectors: they are
// alternatives, never a refinement.

func TestContextCheckBatchSelectorConflict(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	rel := phaseCheckDocFixture(t, dir)
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextCheckCmd, nil, rel, "--done", "--section", "Phase 1", "--phase", "1"))
	})
	body := mustReadFile(t, dir+"/"+rel)
	if strings.Contains(body, "- [x]") {
		t.Errorf("a refused selection still wrote:\n%s", body)
	}
}
