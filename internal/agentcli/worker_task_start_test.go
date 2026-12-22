//go:build unix

package agentcli

import (
	"strings"
	"testing"
)

func TestWorkerTaskStartRequiresProject(t *testing.T) {
	setupBrokerEnvironment(t)
	chdirBroker(t, brokerTempDir(t))
	_, err := runBrokerCommand(t, "task", "start", "--role", "reviewer", "--brief", "Review")
	if err == nil || !strings.Contains(err.Error(), "no SDT project found") {
		t.Fatalf("start outside a project = %v", err)
	}
}

func TestWorkerTaskStartSubmitsReplaysAndRejects(t *testing.T) {
	root, store := workerService(t)
	chdirBroker(t, root)
	args := []string{"task", "start", "--id", "task-1", "--request-id", "req-1", "--role", "reviewer",
		"--brief", "Review the change", "--capability", "read", "--plan", "context/plan/p.md", "--phase", "Phase 1"}

	out, err := runBrokerCommand(t, args...)
	if err != nil || !strings.Contains(out, "task task-1 queued role=reviewer") || !strings.Contains(out, "request=req-1") {
		t.Fatalf("start = %q, %v", out, err)
	}
	trackStartedWorker(t, store, "task-1")
	task, err := store.Read("task-1")
	if err != nil || task.PlanReference != "context/plan/p.md" || task.PlanPhase != "Phase 1" {
		t.Fatalf("started task = %+v, %v", task, err)
	}

	replay, err := runBrokerCommand(t, args...)
	if err != nil || replay != out {
		t.Fatalf("replay = %q, %v; want %q", replay, err, out)
	}

	jsonOut, err := runBrokerCommand(t, append([]string{"--format", "json"}, args...)...)
	if err != nil || !strings.Contains(jsonOut, `"request_id":"req-1"`) || !strings.Contains(jsonOut, `"role":"reviewer"`) {
		t.Fatalf("json replay = %q, %v", jsonOut, err)
	}

	conflict := []string{"task", "start", "--id", "task-1", "--request-id", "req-1", "--role", "reviewer", "--brief", "Review something else"}
	if _, err := runBrokerCommand(t, conflict...); err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("conflicting request = %v", err)
	}

	if _, err := runBrokerCommand(t, "task", "start", "--request-id", "req-bad", "--role", "astronaut", "--brief", "x"); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("unknown role = %v", err)
	}
}

// A start without identifiers generates both the task and the request id.
func TestWorkerTaskStartGeneratesIdentifiers(t *testing.T) {
	root, store := workerService(t)
	chdirBroker(t, root)
	out, err := runBrokerCommand(t, "--format", "json", "task", "start", "--role", "reviewer", "--brief", "Generated ids")
	if err != nil {
		t.Fatalf("start with generated identifiers = %q, %v", out, err)
	}
	if !strings.Contains(out, `"request_id":"`) || strings.Contains(out, `"request_id":""`) {
		t.Fatalf("generated request id missing: %q", out)
	}
	tasks, err := store.List()
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	trackStartedWorker(t, store, tasks[0].ID)
}
