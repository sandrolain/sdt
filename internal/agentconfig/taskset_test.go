package agentconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func validTaskSetForTest() TaskSet {
	return TaskSet{
		SchemaVersion: TaskSetSchemaVersion,
		Limits:        TaskSetLimits{MaxParallel: 2, MaxAttempts: 3, MaxDuration: "1m"},
		PermissionPolicy: []DelegationPermissionRule{{
			Capability: "file-write", Operation: "write", Scope: "docs", Decision: "allow", ValidFor: "5m",
		}},
		Tasks: []TaskSetTask{
			{ID: "second", Role: "reviewer", Brief: "Review the first result", Capabilities: []string{"test", "read"}, DependsOn: []string{"first"}},
			{ID: "first", Role: "backend", Brief: "Implement the change", Capabilities: []string{"write"}},
		},
	}
}

func TestNormalizeTaskSetCanonicalizesUnorderedFields(t *testing.T) {
	set, err := NormalizeTaskSet(validTaskSetForTest())
	if err != nil {
		t.Fatal(err)
	}
	if set.Tasks[0].ID != "first" || set.Tasks[1].ID != "second" {
		t.Fatalf("task order = %q, %q; want stable ID order", set.Tasks[0].ID, set.Tasks[1].ID)
	}
	if set.Tasks[1].Capabilities[0] != "read" || set.Tasks[1].Capabilities[1] != "test" {
		t.Fatalf("capabilities were not normalized: %v", set.Tasks[1].Capabilities)
	}
	if set.Limits.MaxDuration != "1m0s" {
		t.Fatalf("normalized duration = %q, want 1m0s", set.Limits.MaxDuration)
	}
}

func TestNormalizeTaskSetRejectsOutOfMandateInputs(t *testing.T) {
	cases := []struct {
		name string
		edit func(*TaskSet)
		want string
	}{
		{"schema version", func(set *TaskSet) { set.SchemaVersion++ }, "schema_version"},
		{"parallel limit", func(set *TaskSet) { set.Limits.MaxParallel = 0 }, "max_parallel"},
		{"attempt limit", func(set *TaskSet) { set.Limits.MaxAttempts = 0 }, "max_attempts"},
		{"duration", func(set *TaskSet) { set.Limits.MaxDuration = "0s" }, "max_duration"},
		{"unknown role", func(set *TaskSet) { set.Tasks[0].Role = "invented" }, "unknown role"},
		{"empty brief", func(set *TaskSet) { set.Tasks[0].Brief = " " }, "requires a brief"},
		{"duplicate task ID", func(set *TaskSet) { set.Tasks[1].ID = set.Tasks[0].ID }, "repeats task id"},
		{"unknown dependency", func(set *TaskSet) { set.Tasks[0].DependsOn = []string{"missing"} }, "unknown task"},
		{"dependency cycle", func(set *TaskSet) { set.Tasks[1].DependsOn = []string{"second"} }, "dependency cycle"},
		{"invalid permission decision", func(set *TaskSet) { set.PermissionPolicy[0].Decision = "maybe" }, "invalid decision"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			set := validTaskSetForTest()
			test.edit(&set)
			if _, err := NormalizeTaskSet(set); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("NormalizeTaskSet() error = %v, want substring %q", err, test.want)
			}
		})
	}
}

func TestValidatePlanSnapshotChecksVersionSourcesAndStableItemIdentity(t *testing.T) {
	content := []byte("plan source")
	digest := sha256.Sum256(content)
	file := PlanSnapshotFile{Path: "context/plan/example.md", SHA256: hex.EncodeToString(digest[:]), Content: content}
	snapshot := PlanSnapshot{
		SchemaVersion: PlanSnapshotSchemaVersion,
		Source:        PlanSnapshotSource{Project: "project", Group: "group", Plan: file.Path},
		Files:         []PlanSnapshotFile{file},
		Items:         []PlanSnapshotItem{{ID: PlanSnapshotItemID("project", "group", file.Path, "c1"), Source: file.Path, ChecklistID: "c1", Text: "Implement the feature", Status: "todo"}},
	}
	snapshot.Source.Revision = PlanSnapshotRevision(snapshot.Source.Project, snapshot.Source.Group, snapshot.Source.Plan, snapshot.Files)
	if err := ValidatePlanSnapshot(snapshot); err != nil {
		t.Fatalf("valid plan snapshot rejected: %v", err)
	}
	if PlanSnapshotItemID("project", "group", file.Path, "c1") != snapshot.Items[0].ID || PlanSnapshotItemID("project", "group", file.Path, "c2") == snapshot.Items[0].ID {
		t.Fatal("stable item identity did not bind source file and checklist anchor")
	}

	cases := []struct {
		name string
		edit func(*PlanSnapshot)
		want string
	}{
		{"unsupported version", func(s *PlanSnapshot) { s.SchemaVersion++ }, "schema_version"},
		{"revision mismatch", func(s *PlanSnapshot) { s.Source.Revision = strings.Repeat("b", 64) }, "does not match"},
		{"unlisted item source", func(s *PlanSnapshot) { s.Items[0].Source = "context/tasks/other.md" }, "unlisted source"},
		{"changed item identity", func(s *PlanSnapshot) { s.Items[0].ID = "plan-changed" }, "stable identity"},
		{"unsafe source path", func(s *PlanSnapshot) { s.Source.Plan = "../outside.md" }, "project-relative"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			candidate := snapshot
			candidate.Files = append([]PlanSnapshotFile(nil), snapshot.Files...)
			candidate.Items = append([]PlanSnapshotItem(nil), snapshot.Items...)
			test.edit(&candidate)
			if err := ValidatePlanSnapshot(candidate); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ValidatePlanSnapshot() error = %v, want substring %q", err, test.want)
			}
		})
	}
}

func TestPlanSnapshotBindsEmbeddedGuidanceContentToRevision(t *testing.T) {
	planContent := []byte("plan source")
	planDigest := sha256.Sum256(planContent)
	plan := PlanSnapshotFile{Path: "context/plan/example.md", SHA256: hex.EncodeToString(planDigest[:]), Content: planContent}
	guidanceContent := []byte("project instructions")
	guidanceDigest := sha256.Sum256(guidanceContent)
	guidance := PlanSnapshotFile{Path: "AGENTS.md", SHA256: hex.EncodeToString(guidanceDigest[:]), Content: guidanceContent}
	snapshot := PlanSnapshot{
		SchemaVersion: PlanSnapshotSchemaVersion,
		Source:        PlanSnapshotSource{Project: "project", Group: "group", Plan: plan.Path},
		Files:         []PlanSnapshotFile{plan},
		GuidanceFiles: []PlanSnapshotFile{guidance},
		Items:         []PlanSnapshotItem{{ID: PlanSnapshotItemID("project", "group", plan.Path, "c1"), Source: plan.Path, ChecklistID: "c1", Text: "Implement the feature", Status: "todo"}},
	}
	snapshot.Source.Revision = PlanSnapshotRevision(snapshot.Source.Project, snapshot.Source.Group, snapshot.Source.Plan, snapshot.Files, snapshot.GuidanceFiles)
	if err := ValidatePlanSnapshot(snapshot); err != nil {
		t.Fatalf("valid context snapshot rejected: %v", err)
	}
	snapshot.GuidanceFiles[0].Content = []byte("changed without a new digest")
	if err := ValidatePlanSnapshot(snapshot); err == nil || !strings.Contains(err.Error(), "content does not match") {
		t.Fatalf("tampered guidance was accepted: %v", err)
	}
}
