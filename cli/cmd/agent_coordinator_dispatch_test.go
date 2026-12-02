//go:build unix

package cmd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
)

func TestCoordinatorTaskDispatcherUsesNativeArgsAndReplaysExistingTask(t *testing.T) {
	root := t.TempDir()
	item := delegation.CoordinatorWorkItem{ID: "work1", Brief: "Host-approved task brief", Plan: "context/plan/current.md", Phase: "Phase 2", Capabilities: []string{"file-read", "file-write"}}
	var calls int
	dispatch := coordinatorTaskDispatcherWith(root, func(_ context.Context, gotRoot, executable string, args []string) error {
		calls++
		if gotRoot != root || executable == "" {
			t.Fatalf("native command target = %q %q", gotRoot, executable)
		}
		joined := strings.Join(args, "\x00")
		for _, want := range []string{"agent", "task", "start", "--id", delegationTaskIDFromArgs(args), "--role", "backend", "--brief", item.Brief, "--plan", item.Plan, "--phase", item.Phase, "--capability", "file-read", "file-write"} {
			if !strings.Contains(joined, want) {
				t.Errorf("native argv %q lacks %q", joined, want)
			}
		}
		store := delegation.NewStore(gotRoot)
		return store.Create(delegation.Task{ID: delegationTaskIDFromArgs(args), Brief: item.Brief, Role: "backend", PlanReference: item.Plan, PlanPhase: item.Phase, RequiredCapabilities: item.Capabilities, Deadline: time.Now().Add(time.Hour)})
	})
	taskID := "coord12345678901234567890123456789012"
	if err := dispatch(context.Background(), taskID, item, "backend"); err != nil {
		t.Fatal(err)
	}
	if err := dispatch(context.Background(), taskID, item, "backend"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("native start command ran %d times, want one", calls)
	}
	if err := dispatch(context.Background(), taskID, item, "reviewer"); err == nil {
		t.Fatal("conflicting action replay was accepted")
	}
	changedBrief := item
	changedBrief.Brief = "A different approved objective"
	if err := dispatch(context.Background(), taskID, changedBrief, "backend"); err == nil {
		t.Fatal("task replay with a different brief was accepted")
	}
}

func delegationTaskIDFromArgs(args []string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--id" {
			return args[i+1]
		}
	}
	return ""
}
