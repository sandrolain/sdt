package delegation

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func delegationTestRoot(t *testing.T) string {
	t.Helper()
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(workingDirectory, "..", "..", "context", ".tmp")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "delegation-events-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove test project root: %v", err)
		}
	})
	return root
}

func TestTaskEventReplaySurvivesBrokerRestartAndRecoversMissingLog(t *testing.T) {
	root := delegationTestRoot(t)
	store := NewStore(root)
	if err := store.Create(Task{ID: "replay", Role: "reviewer"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("replay", "started", "Worker started", func(task *Task) error {
		task.Status = TaskRunning
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.TaskSnapshot()
	if err != nil || snapshot.Cursor != 2 || len(snapshot.Tasks) != 1 || snapshot.Tasks[0].Status != TaskRunning {
		t.Fatalf("snapshot = %+v, %v", snapshot, err)
	}

	// A new Store models a broker restart while the client is disconnected.
	restarted := NewStore(root)
	if err := restarted.Update("replay", "worker_lost", "Worker exited", func(task *Task) error {
		task.Status = TaskInterventionRequired
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	first, err := restarted.TaskEventsAfter(snapshot.Cursor, 1)
	if err != nil || first.Cursor != 3 || first.Next != 3 || len(first.Events) != 1 || first.Events[0].Event.Type != "worker_lost" {
		t.Fatalf("replayed page = %+v, %v", first, err)
	}
	retry, err := restarted.TaskEventsAfter(snapshot.Cursor, 1)
	if err != nil || retry.Next != first.Next || len(retry.Events) != 1 || retry.Events[0] != first.Events[0] {
		t.Fatalf("retry after lost acknowledgement = %+v, %v", retry, err)
	}
	future, err := restarted.TaskEventsAfter(first.Cursor+1, 1)
	if err != nil || !future.ResetRequired || len(future.Events) != 0 {
		t.Fatalf("future cursor page = %+v, %v", future, err)
	}

	// Reconciliation rebuilds the event ledger from durable task state after a
	// broker restart finds a task write whose event-log append was interrupted.
	data, err := json.Marshal(taskEventLog{Version: taskEventLogVersion, LastRevision: map[string]uint64{}, Events: []TaskEventRecord{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restarted.root, "task-events.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	recovered, err := NewStore(root).TaskSnapshot()
	if err != nil || recovered.Cursor != 3 || len(recovered.Tasks) != 1 {
		t.Fatalf("recovered snapshot = %+v, %v", recovered, err)
	}
	all, err := NewStore(root).TaskEventsAfter(0, 10)
	if err != nil || all.Cursor != 3 || len(all.Events) != 3 || all.Events[2].Event.Type != "worker_lost" {
		t.Fatalf("recovered event log = %+v, %v", all, err)
	}
}

func TestConcurrentTaskEventsHaveOneOrderedProjectCursor(t *testing.T) {
	const tasks = 12
	store := NewStore(delegationTestRoot(t))
	var group sync.WaitGroup
	errs := make(chan error, tasks)
	for i := range tasks {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			err := store.Create(Task{ID: fmt.Sprintf("parallel-%d", i), Role: "reviewer"})
			errs <- err
		}(i)
	}
	group.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	page, err := store.TaskEventsAfter(0, tasks)
	if err != nil || page.Cursor != tasks || len(page.Events) != tasks {
		t.Fatalf("concurrent event page = %+v, %v", page, err)
	}
	for i, event := range page.Events {
		if event.Cursor != uint64(i+1) || event.TaskID == "" {
			t.Fatalf("event %d has a gap or missing task ID: %+v", i, event)
		}
	}
}
