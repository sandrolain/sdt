//go:build unix

package agentcli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
)

// recoveryProject writes an activated reviewer project in a canonical temporary
// directory, makes it the working directory, and returns its orchestration store.
func recoveryProject(t *testing.T) (brokerEnvironment, string, *delegation.Store) {
	t.Helper()
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	return env, root, delegation.NewOrchestrationStore(root)
}

// recoveryPutTask records a task in the store. The store always creates tasks
// as queued, so the status is reached through the legal transition path.
func recoveryPutTask(t *testing.T, store *delegation.Store, task delegation.Task) {
	t.Helper()
	if task.Role == "" {
		task.Role = "reviewer"
	}
	if task.Deadline.IsZero() {
		task.Deadline = time.Now().Add(time.Hour).UTC()
	}
	if err := store.Create(task); err != nil {
		t.Fatal(err)
	}
	recoveryMoveTo(t, store, task.ID, task.Status)
}

// recoveryMoveTo walks a freshly created (queued) task through legal transitions
// to the requested status.
func recoveryMoveTo(t *testing.T, store *delegation.Store, id string, status delegation.TaskStatus) {
	t.Helper()
	paths := map[delegation.TaskStatus][]delegation.TaskStatus{
		"":                                  nil,
		delegation.TaskQueued:               nil,
		delegation.TaskRunning:              {delegation.TaskRunning},
		delegation.TaskInterventionRequired: {delegation.TaskInterventionRequired},
		delegation.TaskFailed:               {delegation.TaskFailed},
		delegation.TaskCancelled:            {delegation.TaskCancelled},
		delegation.TaskResultReady:          {delegation.TaskRunning, delegation.TaskResultReady},
		delegation.TaskAccepted:             {delegation.TaskRunning, delegation.TaskResultReady, delegation.TaskAccepted},
		delegation.TaskCompleted:            {delegation.TaskRunning, delegation.TaskResultReady, delegation.TaskAccepted, delegation.TaskCompleted},
		delegation.TaskDiscarded:            {delegation.TaskRunning, delegation.TaskResultReady, delegation.TaskDiscarded},
	}
	steps, ok := paths[status]
	if !ok {
		t.Fatalf("no transition path to status %q", status)
	}
	for _, step := range steps {
		next := step
		if err := store.Update(id, "test_transition", "test transition", func(task *delegation.Task) error {
			task.Status = next
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// recoveryMutate applies a test-only change to a recorded task.
func recoveryMutate(t *testing.T, store *delegation.Store, id string, mutate func(*delegation.Task)) {
	t.Helper()
	if err := store.Update(id, "test_mutate", "test mutation", func(task *delegation.Task) error {
		mutate(task)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// recoveryGitProject creates a committed project repository with tracked files
// and returns its root and orchestration store. Git is required.
func recoveryGitProject(t *testing.T) (brokerEnvironment, string, *delegation.Store) {
	t.Helper()
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	writeBrokerFile(t, filepath.Join(root, "tracked.txt"), []byte("base\n"))
	writeBrokerFile(t, filepath.Join(root, "delete.txt"), []byte("remove me\n"))
	runWorkerGit(t, root, "init", "-q")
	runWorkerGit(t, root, "add", "-A")
	runWorkerGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "base")
	chdirBroker(t, root)
	return env, root, delegation.NewOrchestrationStore(root)
}

// recoveryAcceptedWorkspace prepares a real task worktree with tracked, deleted
// and new files, and accepts its result. It returns the worktree path.
func recoveryAcceptedWorkspace(t *testing.T, store *delegation.Store, root, id string) string {
	t.Helper()
	base := strings.TrimSpace(runWorkerGit(t, root, "rev-parse", "HEAD"))
	workspace, err := delegation.PrepareWorkspace(context.Background(), root, id, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	recoveryPutTaskWithoutMove(t, store, delegation.Task{ID: id, Role: "reviewer"})
	if err := store.RecordWorkspace(id, root, workspace, nil, json.RawMessage(`{}`), json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	writeBrokerFile(t, filepath.Join(workspace.Path, "tracked.txt"), []byte("delegate update\n"))
	if err := os.Remove(filepath.Join(workspace.Path, "delete.txt")); err != nil {
		t.Fatal(err)
	}
	writeBrokerFile(t, filepath.Join(workspace.Path, "new file.txt"), []byte("new delegate file\n"))
	recoveryMoveTo(t, store, id, delegation.TaskRunning)
	recoveryMutate(t, store, id, func(task *delegation.Task) {
		task.Attempts = []delegation.Attempt{{ID: "attempt-1", Status: "running"}}
	})
	if err := store.RecordCandidateDigest(context.Background(), id, "attempt-1"); err != nil {
		t.Fatal(err)
	}
	recoveryMoveTo(t, store, id, delegation.TaskResultReady)
	if err := store.AcceptResult(id, "reviewed"); err != nil {
		t.Fatal(err)
	}
	return workspace.Path
}

// recoveryPutTaskWithoutMove records a task that is still queued.
func recoveryPutTaskWithoutMove(t *testing.T, store *delegation.Store, task delegation.Task) {
	t.Helper()
	if task.Role == "" {
		task.Role = "reviewer"
	}
	task.Deadline = time.Now().Add(time.Hour).UTC()
	if err := store.Create(task); err != nil {
		t.Fatal(err)
	}
}

// recoveryHoldWorker records a live, owned worker on the task so that the
// stop checks refuse to replace or clean it up.
func recoveryHoldWorker(t *testing.T, env brokerEnvironment, store *delegation.Store, root, id string) {
	t.Helper()
	identity := startBrokerHoldWorker(t, env, root)
	if err := store.SetWorker(id, identity); err != nil {
		t.Fatal(err)
	}
}
