//go:build unix

package agentcli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

func NewTaskCorrectCommand() *cobra.Command {
	command := &cobra.Command{Use: "correct <task-id>", Short: "Request a correction from the delegated agent", Args: cobra.ExactArgs(1), RunE: runTaskCorrect}
	command.Flags().String("instructions", "", "Required correction instructions")
	return command
}

func NewTaskResumeCommand() *cobra.Command {
	return &cobra.Command{Use: "resume <task-id>", Short: "Resume a queued or intervention-required task", Args: cobra.ExactArgs(1), RunE: runTaskResume}
}

type taskWorkerActionResult struct {
	TaskID string                     `json:"task_id" yaml:"task_id"`
	Status delegation.TaskStatus      `json:"status" yaml:"status"`
	Worker delegation.ProcessIdentity `json:"worker" yaml:"worker"`
}

func runTaskCorrect(cmd *cobra.Command, args []string) error {
	store, _, err := taskStore(false)
	if err != nil {
		return err
	}
	task, err := store.Read(args[0])
	if err != nil {
		return err
	}
	instructions := strings.TrimSpace(flagString(cmd, "instructions", ""))
	if instructions == "" {
		return fmt.Errorf("--instructions is required")
	}
	snapshot, err := taskConfigSnapshot(task.ConfigSnapshot)
	if err != nil {
		return err
	}
	if len(task.Attempts) >= snapshot.MaxAttempts {
		return fmt.Errorf("task %s has exhausted its original aggregate attempt limit", task.ID)
	}
	candidate, err := selectTaskAgent(snapshot, task.Role, task.RequiredCapabilities)
	if err != nil {
		return fmt.Errorf("task configuration snapshot has no eligible correction agent: %w", err)
	}
	if err := ensureACPTaskWorkerStopped(cmd, store, task); err != nil {
		return err
	}
	if err := store.RequestCorrection(task.ID, instructions); err != nil {
		return err
	}
	identity, err := launchACPTaskWorker(store, task.Source.ProjectRoot, task.ID, task.Source.Workspace, candidate.Name)
	if err != nil {
		return err
	}
	return outputTaskWorkerAction(cmd, taskWorkerActionResult{TaskID: task.ID, Status: delegation.TaskQueued, Worker: identity}, "Correction queued")
}

func runTaskResume(cmd *cobra.Command, args []string) error {
	store, _, err := taskStore(false)
	if err != nil {
		return err
	}
	task, err := store.Reconcile(args[0])
	if err != nil {
		return err
	}
	if task.Status != delegation.TaskQueued && task.Status != delegation.TaskInterventionRequired {
		return fmt.Errorf("task %s is %s; only queued or intervention-required tasks can resume", task.ID, task.Status)
	}
	if err := ensureACPTaskWorkerStopped(cmd, store, task); err != nil {
		return fmt.Errorf("task %s: %w", task.ID, err)
	}
	snapshot, err := taskConfigSnapshot(task.ConfigSnapshot)
	if err != nil {
		return err
	}
	if len(task.Attempts) >= snapshot.MaxAttempts {
		return fmt.Errorf("task %s has exhausted its original aggregate attempt limit", task.ID)
	}
	if task.Status == delegation.TaskInterventionRequired {
		if err := store.Update(task.ID, "principal_resume", "Principal explicitly resumed the retained task", func(task *delegation.Task) error {
			task.Status = delegation.TaskQueued
			return nil
		}); err != nil {
			return err
		}
	}
	if _, err := store.ReconcileCapacity(time.Now()); err != nil {
		return err
	}
	candidate, err := selectTaskAgent(snapshot, task.Role, task.RequiredCapabilities)
	if err != nil {
		return fmt.Errorf("no candidate in the task configuration snapshot matches the role and capabilities: %w", err)
	}
	if err := reconcileACPTaskRecoveryProbes(store, task.ID, snapshot.Agents); err != nil {
		return err
	}
	identity, err := launchACPTaskWorker(store, task.Source.ProjectRoot, task.ID, task.Source.Workspace, candidate.Name)
	if err != nil {
		return err
	}
	return outputTaskWorkerAction(cmd, taskWorkerActionResult{TaskID: task.ID, Status: delegation.TaskQueued, Worker: identity}, "Task resumed")
}

func outputTaskWorkerAction(cmd *cobra.Command, result taskWorkerActionResult, message string) error {
	if getFormat(cmd) == formatText {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s: %s (worker pid %d)\n", message, result.TaskID, result.Worker.PID)
		return err
	}
	return outputValue(cmd, result)
}

func taskConfigSnapshot(data json.RawMessage) (agentconfig.DelegationConfig, error) {
	var snapshot agentconfig.DelegationConfig
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return agentconfig.DelegationConfig{}, fmt.Errorf("decode task configuration snapshot: %w", err)
	}
	return snapshot, nil
}

func ensureACPTaskWorkerStopped(cmd *cobra.Command, store *delegation.Store, task delegation.Task) error {
	ctx, cancel := context.WithTimeout(cmd.Context(), 500*time.Millisecond)
	err := store.ProbeWorker(ctx, task.ID)
	cancel()
	if err == nil {
		return fmt.Errorf("task still has a live worker; wait for it to stop before replacing or cleaning up")
	}
	if task.Worker != nil {
		stopped, inspectErr := delegation.WorkerStopped(*task.Worker)
		if inspectErr != nil {
			return fmt.Errorf("cannot confirm task worker stopped: %w", inspectErr)
		}
		if !stopped {
			return fmt.Errorf("task still has a live worker; wait for it to stop before replacing or cleaning up")
		}
	}
	for _, attempt := range task.Attempts {
		identity := delegation.ProcessIdentity{PID: attempt.ProcessID, GroupID: attempt.ProcessID, StartToken: attempt.ProcessStart, StartTimeMS: attempt.ProcessStartTimeMS}
		stopped, inspectErr := delegation.WorkerStopped(identity)
		if inspectErr != nil {
			return fmt.Errorf("cannot confirm attempt worker stopped: %w", inspectErr)
		}
		if !stopped {
			return fmt.Errorf("task still has a live attempt worker; wait for it to stop before replacing or cleaning up")
		}
	}
	return nil
}

func reconcileACPTaskRecoveryProbes(store *delegation.Store, taskID string, candidates []agentconfig.DelegationAgentConfig) error {
	probes, err := store.RecoveryProbes(taskID)
	if err != nil {
		return err
	}
	for _, probe := range probes {
		var candidate *agentconfig.DelegationAgentConfig
		for i := range candidates {
			if probe.Key == "entry:"+candidates[i].Name || (candidates[i].AvailabilityGroup != "" && probe.Key == "group:"+candidates[i].AvailabilityGroup) {
				candidate = &candidates[i]
				break
			}
		}
		if candidate == nil {
			return fmt.Errorf("cannot reconcile probe %q from the task configuration snapshot", probe.Key)
		}
		cooldown, err := time.ParseDuration(candidate.Cooldown)
		if err != nil || cooldown <= 0 {
			return fmt.Errorf("task candidate %q has no valid recovery cooldown", candidate.Name)
		}
		if err := store.ReconcileRecoveryProbe(probe.Key, taskID, candidate.Name, candidate.AvailabilityGroup, cooldown, time.Now()); err != nil {
			return err
		}
	}
	return nil
}
