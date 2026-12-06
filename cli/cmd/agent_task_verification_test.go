//go:build unix

package cmd

import (
	"testing"

	"github.com/sandrolain/sdt/internal/delegation"
)

func TestResultReadyRemainsActionableWithoutAutomaticVerification(t *testing.T) {
	store := delegation.NewStore(t.TempDir())
	if err := store.Create(delegation.Task{ID: "verify-inbox", Role: "reviewer"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("verify-inbox", "started", "Worker started", func(task *delegation.Task) error {
		task.Status = delegation.TaskRunning
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("verify-inbox", "result_ready", "Result ready", func(task *delegation.Task) error {
		task.Status = delegation.TaskResultReady
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	items, err := store.Inbox()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || !containsVerificationKind(items[0].Kinds, "result") {
		t.Fatalf("result-ready task was not actionable: %+v", items)
	}
}

func containsVerificationKind(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
