//go:build unix

package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sandrolain/sdt/internal/delegation"
)

type coordinatorCommandRunner func(context.Context, string, string, []string) error

func coordinatorTaskDispatcherWith(projectRoot string, run coordinatorCommandRunner) delegation.CoordinatorDispatch {
	return func(ctx context.Context, taskID string, item delegation.CoordinatorWorkItem, role string) error {
		root, err := filepath.Abs(projectRoot)
		if err != nil {
			return err
		}
		store := delegation.NewStore(root)
		if existing, err := store.Read(taskID); err == nil {
			if existing.Role != role || existing.Brief != item.Brief || existing.PlanReference != item.Plan || existing.PlanPhase != item.Phase || !sameStrings(existing.RequiredCapabilities, item.Capabilities) {
				return fmt.Errorf("coordinator task replay %q conflicts with the existing task", taskID)
			}
			if existing.Status == delegation.TaskInterventionRequired {
				return fmt.Errorf("coordinator task replay %q requires principal intervention", taskID)
			}
			return nil
		} else if err != delegation.ErrTaskNotFound {
			return err
		}
		executable, err := os.Executable()
		if err != nil {
			return err
		}
		args := []string{"agent", agentTaskCommandName, ctxBudgetGroupStart, "--id", taskID, "--role", role, "--brief", item.Brief, "--plan", item.Plan, "--phase", item.Phase}
		for _, capability := range item.Capabilities {
			args = append(args, "--capability", capability)
		}
		return run(ctx, root, executable, args)
	}
}

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
