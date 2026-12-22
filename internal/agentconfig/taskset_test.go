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

func TestValidateDelegationRejectsAmbiguousAndUnsafeConfiguration(t *testing.T) {
	valid := DelegationConfig{
		MaxAttempts: 2, MaxDuration: "1m",
		Groups: []DelegationGroupConfig{{Name: "workers", Concurrency: 2}},
		Agents: []DelegationAgentConfig{{
			Name: "worker", Adapter: "acp", Command: []string{"agent"}, Model: "model",
			Roles: []string{"backend"}, Capabilities: []string{"read"},
			AvailabilityGroup: "workers", Concurrency: 1, Cooldown: "1s",
		}},
		PermissionPolicy: []DelegationPermissionRule{{Capability: "read", Decision: PermissionDecisionAsk}},
	}
	if err := ValidateDelegation(valid); err != nil {
		t.Fatalf("valid delegation rejected: %v", err)
	}

	cases := []struct {
		name string
		edit func(*DelegationConfig)
		want string
	}{
		{"limits without agents", func(c *DelegationConfig) { c.Agents = nil }, "require at least one agent"},
		{"attempt limit", func(c *DelegationConfig) { c.MaxAttempts = 0 }, "max_attempts"},
		{"duration", func(c *DelegationConfig) { c.MaxDuration = "later" }, "max_duration"},
		{"blank group", func(c *DelegationConfig) { c.Groups[0].Name = " " }, "name is required"},
		{"duplicate group", func(c *DelegationConfig) { c.Groups = append(c.Groups, c.Groups[0]) }, "duplicate delegation group"},
		{"invalid adapter", func(c *DelegationConfig) { c.Agents[0].Adapter = "shell" }, "not available"},
		{"blank command", func(c *DelegationConfig) { c.Agents[0].Command = []string{" "} }, "executable"},
		{"duplicate agent", func(c *DelegationConfig) { c.Agents = append(c.Agents, c.Agents[0]) }, "duplicate delegation agent"},
		{"unknown group", func(c *DelegationConfig) { c.Agents[0].AvailabilityGroup = "missing" }, "unknown availability group"},
		{"unsafe scope", func(c *DelegationConfig) { c.Agents[0].MutationScope = []string{"../outside"} }, "inside the project workspace"},
		{"duplicate scope", func(c *DelegationConfig) { c.Agents[0].MutationScope = []string{"docs", "docs"} }, "repeats mutation scope"},
		{"missing role", func(c *DelegationConfig) { c.Agents[0].Roles = nil }, "at least one role"},
		{"bad role", func(c *DelegationConfig) { c.Agents[0].Roles = []string{"invented"} }, "unknown role"},
		{"empty capability", func(c *DelegationConfig) { c.Agents[0].Capabilities = []string{" "} }, "cannot be empty"},
		{"duplicate capability", func(c *DelegationConfig) { c.Agents[0].Capabilities = []string{"read", "read"} }, "repeats capability"},
		{"invalid permission", func(c *DelegationConfig) { c.PermissionPolicy[0].Decision = "maybe" }, "invalid decision"},
		{"duplicate permission", func(c *DelegationConfig) { c.PermissionPolicy = append(c.PermissionPolicy, c.PermissionPolicy[0]) }, "duplicate delegation permission"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			candidate := valid
			candidate.Groups = append([]DelegationGroupConfig(nil), valid.Groups...)
			candidate.Agents = append([]DelegationAgentConfig(nil), valid.Agents...)
			candidate.Agents[0].Command = append([]string(nil), valid.Agents[0].Command...)
			candidate.Agents[0].Roles = append([]string(nil), valid.Agents[0].Roles...)
			candidate.Agents[0].Capabilities = append([]string(nil), valid.Agents[0].Capabilities...)
			candidate.PermissionPolicy = append([]DelegationPermissionRule(nil), valid.PermissionPolicy...)
			test.edit(&candidate)
			if err := ValidateDelegation(candidate); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ValidateDelegation() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestAgentContextDigestAndSnapshotPathBoundaries(t *testing.T) {
	files := []PlanSnapshotFile{{Path: "context/roles/backend.md", SHA256: strings.Repeat("a", 64)}}
	if AgentContextDigest(files) == AgentContextDigest([]PlanSnapshotFile{{Path: "context/roles/other.md", SHA256: strings.Repeat("a", 64)}}) {
		t.Fatal("agent context digest did not bind the path")
	}
	for _, path := range []string{"AGENTS.md", "context/essentials.md", "context/instructions/dev.md", "context/roles/backend.md", "context/sdtdocs/help.md", "context/plan/current.md", "context/tasks/task.md", ".agents/skills/example/SKILL.md"} {
		if !agentContextPath(path) {
			t.Errorf("agent context path %q was rejected", path)
		}
	}
	for _, path := range []string{"", ".", "../outside", "/absolute", "context\\roles\\backend.md"} {
		if safeSnapshotPath(path) {
			t.Errorf("unsafe snapshot path %q was accepted", path)
		}
	}
}
