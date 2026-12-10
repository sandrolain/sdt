//go:build unix

package agentcli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
)

type taskSetAssignment struct {
	Task             agentconfig.TaskSetTask                `json:"task"`
	MaxAttempts      int                                    `json:"max_attempts"`
	MaxDuration      string                                 `json:"max_duration"`
	PermissionPolicy []agentconfig.DelegationPermissionRule `json:"permission_policy"`
	ContextDigest    string                                 `json:"context_digest"`
}

func dispatchActiveTaskSet(ctx context.Context, root string, store *delegation.Store) error {
	return dispatchActiveTaskSetWithStart(ctx, root, store, func(ctx context.Context, request taskStartRequest) error {
		_, err := (taskAPI{root: root, store: store}).applyTaskStartRequest(ctx, request)
		return err
	})
}

func dispatchActiveTaskSetWithStart(ctx context.Context, root string, store *delegation.Store, start func(context.Context, taskStartRequest) error) error {
	active, err := store.ReadActiveTaskSet()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	approved, err := store.ReadTaskSet(active.Revision)
	if err != nil {
		return err
	}
	activeConfig, err := store.ReadActiveConfig()
	if err != nil {
		return err
	}
	var configured struct {
		Delegation agentconfig.DelegationConfig `json:"delegation"`
	}
	if err := json.Unmarshal(activeConfig.Config, &configured); err != nil {
		return fmt.Errorf("decode active agent configuration for task set: %w", err)
	}
	if activeConfig.Digest != approved.ConfigDigest {
		return fmt.Errorf("active agent configuration changed since task set revision %d was approved; approve the task set again to continue", approved.Revision)
	}
	if err := agentconfig.ValidateDelegation(configured.Delegation); err != nil {
		return err
	}
	existing, err := store.List()
	if err != nil {
		return err
	}
	byTaskDigest := make(map[string]delegation.Task, len(existing))
	inFlight := 0
	for _, task := range existing {
		if task.TaskSetTaskDigest == "" {
			continue
		}
		byTaskDigest[task.TaskSetTaskDigest] = task
		if taskSetTaskConsumesSlot(task.Status) {
			inFlight++
		}
	}
	assignmentByID := make(map[string]string, len(approved.TaskSet.Tasks))
	for _, item := range approved.TaskSet.Tasks {
		digest, err := taskSetAssignmentDigest(approved.TaskSet, item)
		if err != nil {
			return err
		}
		assignmentByID[item.ID] = digest
	}
	for _, item := range approved.TaskSet.Tasks {
		digest := assignmentByID[item.ID]
		if existingTask, ok := byTaskDigest[digest]; ok {
			if existingTask.TaskSetTaskID != item.ID || existingTask.ID != taskSetTaskRecordID(digest) {
				return fmt.Errorf("stored task-set identity conflicts with approved task %q", item.ID)
			}
			continue
		}
		ready, err := taskSetDependenciesAccepted(item, assignmentByID, byTaskDigest)
		if err != nil {
			return err
		}
		if !ready || inFlight >= approved.TaskSet.Limits.MaxParallel {
			continue
		}
		taskID := taskSetTaskRecordID(digest)
		requestID := taskSetRequestID(digest)
		request := taskStartRequest{
			RequestID:         requestID,
			TaskID:            taskID,
			Role:              item.Role,
			Brief:             item.Brief,
			Capabilities:      append([]string(nil), item.Capabilities...),
			TaskSetRevision:   approved.Revision,
			TaskSetDigest:     approved.Digest,
			TaskSetTaskID:     item.ID,
			TaskSetTaskDigest: digest,
			TaskSetLimits:     &approved.TaskSet.Limits,
			TaskSetPolicy:     append([]agentconfig.DelegationPermissionRule(nil), approved.TaskSet.PermissionPolicy...),
		}
		if err := start(ctx, request); err != nil {
			return fmt.Errorf("dispatch approved task %q: %w", item.ID, err)
		}
		inFlight++
	}
	return nil
}

func taskSetAssignmentDigest(set agentconfig.TaskSet, item agentconfig.TaskSetTask) (string, error) {
	content, err := json.Marshal(taskSetAssignment{
		Task: item, MaxAttempts: set.Limits.MaxAttempts, MaxDuration: set.Limits.MaxDuration,
		PermissionPolicy: set.PermissionPolicy,
		ContextDigest:    agentconfig.AgentContextDigest(set.AgentContext),
	})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:]), nil
}

func taskSetTaskRecordID(digest string) string { return "taskset-" + digest[:32] }

func taskSetRequestID(digest string) string { return "taskset-start-" + digest[:32] }

func taskSetTaskConsumesSlot(status delegation.TaskStatus) bool {
	switch status {
	case delegation.TaskQueued, delegation.TaskRunning, delegation.TaskCancelling:
		return true
	default:
		return false
	}
}

func taskSetDependenciesAccepted(item agentconfig.TaskSetTask, assignmentByID map[string]string, dispatched map[string]delegation.Task) (bool, error) {
	for _, dependencyID := range item.DependsOn {
		digest, ok := assignmentByID[dependencyID]
		if !ok {
			return false, fmt.Errorf("approved task %q depends on missing task %q", item.ID, dependencyID)
		}
		task, ok := dispatched[digest]
		if !ok {
			return false, nil
		}
		if task.Status != delegation.TaskAccepted && task.Status != delegation.TaskCompleted {
			return false, nil
		}
	}
	return true, nil
}
