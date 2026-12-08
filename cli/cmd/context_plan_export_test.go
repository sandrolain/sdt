package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/agentconfig"
)

func TestContextPlanExportSnapshotUsesPhaseChecklistAndStableIdentity(t *testing.T) {
	runInTempDir(t)
	writeTestFile(t, ".sdt.yaml", "project: project-a\ngroup: group-a\n")
	writeTestFile(t, "context/plan/p.md", `---
kind: plan
project: project-a
---
## Phase 1 — Build
- [ ] Implement the feature <!-- c1 -->
      Acceptance: existing callers still work.
- [x] Already done <!-- c2 -->
## Completion criteria
- [ ] Do not export this gate <!-- c3 -->
`)
	out := execute(t, contextPlanExportCmd, nil, "context/plan/p.md", "--format", "json")
	var first agentconfig.PlanSnapshot
	if err := json.Unmarshal(out, &first); err != nil {
		t.Fatalf("decode plan snapshot: %v\n%s", err, out)
	}
	if err := agentconfig.ValidatePlanSnapshot(first); err != nil {
		t.Fatalf("exported snapshot invalid: %v", err)
	}
	if first.Source.Project != "project-a" || first.Source.Group != "group-a" || first.Source.Plan != "context/plan/p.md" {
		t.Fatalf("snapshot source = %+v", first.Source)
	}
	if len(first.Items) != 2 || first.Items[0].ChecklistID != "c1" || first.Items[1].ChecklistID != "c2" {
		t.Fatalf("phase items = %+v; completion criteria or task was lost", first.Items)
	}
	if first.Items[0].Phase != "1" || first.Items[0].Status != "todo" || !strings.Contains(first.Items[0].Text, "Acceptance: existing callers still work.") {
		t.Fatalf("first exported item lost phase/status/details: %+v", first.Items[0])
	}
	if first.Items[1].Status != "done" {
		t.Fatalf("done status = %q, want done", first.Items[1].Status)
	}

	out = execute(t, contextPlanExportCmd, nil, "p.md", "--format", "json")
	var second agentconfig.PlanSnapshot
	if err := json.Unmarshal(out, &second); err != nil {
		t.Fatal(err)
	}
	if first.Source.Revision != second.Source.Revision || first.Items[0].ID != second.Items[0].ID {
		t.Fatal("repeat export changed source revision or stable item identity")
	}
}

func TestContextPlanExportUsesLinkedTaskFilesAndRejectsDuplicateLedgers(t *testing.T) {
	runInTempDir(t)
	writeTestFile(t, ".sdt.yaml", "project: project-a\ngroup: group-a\n")
	writeTestFile(t, "context/plan/p.md", `---
kind: plan
project: project-a
---
## Phase 1 — Build
The split task file owns the executable checklist.
`)
	taskPath := "context/tasks/20260101-000000-p-review.md"
	writeTestFile(t, taskPath, `---
kind: tasks
project: project-a
links:
  - plan/p.md
---
## Phase 1 — Review
- [ ] Review the change <!-- c1 -->
`)
	out := execute(t, contextPlanExportCmd, nil, "p.md", "--format", "json")
	var snapshot agentconfig.PlanSnapshot
	if err := json.Unmarshal(out, &snapshot); err != nil {
		t.Fatalf("decode split snapshot: %v\n%s", err, out)
	}
	if len(snapshot.Files) != 2 || len(snapshot.Items) != 1 || snapshot.Items[0].Source != taskPath || snapshot.Items[0].Phase != "1" {
		t.Fatalf("split plan snapshot = %+v", snapshot)
	}

	writeTestFile(t, "context/plan/p.md", `---
kind: plan
project: project-a
---
## Phase 1 — Build
- [ ] Parent item <!-- c2 -->
`)
	err := runContextPlanExport(contextPlanExportCmd, []string{"p.md"})
	if err == nil || !strings.Contains(err.Error(), "both contain phase checklists") {
		t.Fatalf("ambiguous parent/child ledgers error = %v", err)
	}
}
