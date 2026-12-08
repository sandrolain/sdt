package delegation

import (
	"os"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/agentconfig"
)

func taskSetFixture() agentconfig.TaskSet {
	return agentconfig.TaskSet{
		SchemaVersion: agentconfig.TaskSetSchemaVersion,
		Limits:        agentconfig.TaskSetLimits{MaxParallel: 1, MaxAttempts: 2, MaxDuration: "1m"},
		Tasks:         []agentconfig.TaskSetTask{{ID: "work", Role: "reviewer", Brief: "Review the change"}},
	}
}

func TestApproveTaskSetKeepsImmutableRevisionsAndBindsConfig(t *testing.T) {
	store := NewOrchestrationStore(t.TempDir())
	configOne := strings.Repeat("a", 64)
	first, err := store.ApproveTaskSet(taskSetFixture(), configOne)
	if err != nil {
		t.Fatal(err)
	}
	again, err := store.ApproveTaskSet(taskSetFixture(), configOne)
	if err != nil {
		t.Fatal(err)
	}
	if again.Revision != first.Revision || !again.ApprovedAt.Equal(first.ApprovedAt) {
		t.Fatalf("idempotent approval = %+v, original = %+v", again, first)
	}

	changed := taskSetFixture()
	changed.Tasks[0].Brief = "Review the revised change"
	second, err := store.ApproveTaskSet(changed, configOne)
	if err != nil {
		t.Fatal(err)
	}
	if second.Revision != first.Revision+1 {
		t.Fatalf("changed task set revision = %d, want %d", second.Revision, first.Revision+1)
	}
	newConfig := strings.Repeat("b", 64)
	third, err := store.ApproveTaskSet(changed, newConfig)
	if err != nil {
		t.Fatal(err)
	}
	if third.Revision != second.Revision+1 || third.ConfigDigest != newConfig {
		t.Fatalf("changed configuration did not require a new approval revision: %+v", third)
	}
	retained, err := store.ReadTaskSet(first.Revision)
	if err != nil || retained.TaskSet.Tasks[0].Brief != "Review the change" {
		t.Fatalf("prior approved revision changed: %+v, %v", retained, err)
	}
	active, err := store.ReadActiveTaskSet()
	if err != nil || active.Revision != third.Revision || active.ConfigDigest != newConfig {
		t.Fatalf("active task-set pointer = %+v, %v", active, err)
	}
}

func TestReadTaskSetRejectsModifiedRevision(t *testing.T) {
	store := NewOrchestrationStore(t.TempDir())
	approved, err := store.ApproveTaskSet(taskSetFixture(), strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	path := store.taskSetRevisionPath(approved.Revision)
	if err := os.WriteFile(path, []byte(`{"version":1,"revision":1,"digest":"bad"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadTaskSet(approved.Revision); err == nil || !strings.Contains(err.Error(), "invalid configuration binding") {
		t.Fatalf("ReadTaskSet() error = %v, want invalid-binding error", err)
	}
}
