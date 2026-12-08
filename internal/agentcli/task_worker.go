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
	"strings"
	"time"

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/spf13/cobra"
)

const delegationTaskWorkerEnv = "SDT_DELEGATION_TASK_WORKER"

// NewACPWorkerCommand creates the hidden process entry point used by the task
// launcher. The legacy form selects the pre-split task store while old task
// submission remains in sdt.
func NewACPWorkerCommand(legacy bool) *cobra.Command {
	worker := &cobra.Command{Use: "worker", Hidden: true, Args: cobra.ArbitraryArgs, RunE: func(cmd *cobra.Command, args []string) error {
		legacyMode, err := cmd.Flags().GetBool("legacy-state")
		if err != nil {
			return err
		}
		return RunACPTaskWorker(cmd, args, legacyMode)
	}}
	worker.Flags().String("project-root", "", "Project root")
	worker.Flags().String("task", "", "Task id")
	worker.Flags().String("workspace", "", "Task workspace")
	worker.Flags().String("agent", "", "Initial candidate")
	worker.Flags().Bool("legacy-state", legacy, "Use the previous delegation state namespace")
	return worker
}

func RunACPTaskWorker(cmd *cobra.Command, args []string, legacy bool) error {
	token := workerToken(args)
	if token == "" {
		return fmt.Errorf("worker identity token is missing")
	}
	root, taskID, workspace := flagString(cmd, "project-root", ""), flagString(cmd, "task", ""), flagString(cmd, "workspace", "")
	if err := os.Setenv(delegationTaskWorkerEnv, taskID); err != nil {
		return fmt.Errorf("mark delegated worker context: %w", err)
	}
	defer os.Unsetenv(delegationTaskWorkerEnv) //nolint:errcheck // dedicated worker process
	config, err := readWorkerConfig(root)
	if err != nil {
		return fmt.Errorf("cannot load project delegation config: %w", err)
	}
	if err := agentconfig.ValidateDelegation(config.Delegation); err != nil {
		return fmt.Errorf("project delegation config is invalid: %w", err)
	}
	store := delegation.NewOrchestrationStore(root)
	if legacy {
		store = delegation.NewStore(root)
	}
	identity := delegation.ProcessIdentity{PID: os.Getpid(), GroupID: os.Getpid(), StartToken: token}
	task, err := waitForWorkerAssignment(cmd.Context(), store, taskID, identity)
	if err != nil {
		return err
	}
	notifier, err := store.Listen(cmd.Context(), taskID, identity)
	if err != nil {
		updateErr := store.Update(taskID, "worker_control_unavailable", "Worker control socket could not be initialized: "+err.Error(), func(task *delegation.Task) error {
			task.Status = delegation.TaskInterventionRequired
			return nil
		})
		if updateErr != nil {
			return fmt.Errorf("initialize worker control socket: %w (record intervention: %v)", err, updateErr)
		}
		return fmt.Errorf("initialize worker control socket: %w", err)
	}
	defer notifier.Close() //nolint:errcheck // worker owns its subscription endpoint
	workerCtx, cancelWorker := context.WithCancel(cmd.Context())
	defer cancelWorker()
	go func() {
		select {
		case <-notifier.CancelRequests():
			cancelWorker()
		case <-workerCtx.Done():
		}
	}()
	brief, err := store.ReadArtifact(taskID, "brief.md")
	if err != nil {
		return err
	}
	if task.Correction != "" {
		brief = append(brief, []byte("\n\n## Principal correction\n\n"+task.Correction+"\n")...)
	}
	var snapshot agentconfig.DelegationConfig
	if err := json.Unmarshal(task.ConfigSnapshot, &snapshot); err != nil {
		return err
	}
	selected := flagString(cmd, "agent", "")
	if !hasConfiguredAgent(snapshot.Agents, selected) {
		return fmt.Errorf("initial agent %q is absent from task config snapshot", selected)
	}
	defer store.ReleaseCapacity(taskID) //nolint:errcheck
	policy := func(_ context.Context, capability, operation, scope string) (delegation.PermissionRule, error) {
		return currentPermissionRule(root, store, taskID, capability, operation, scope)
	}
	candidates := workerCandidates(snapshot)
	return runACPTaskLoop(cmd.Context(), workerCtx, store, taskID, workspace, brief, snapshot, candidates, policy, identity, notifier)
}

func runACPTaskLoop(parentCtx, workerCtx context.Context, store *delegation.Store, taskID, workspace string, brief []byte, snapshot agentconfig.DelegationConfig, candidates []delegation.ACPAgentCandidate, policy delegation.PermissionPolicy, identity delegation.ProcessIdentity, notifier *delegation.Notifier) error {
	for {
		task, err := store.Read(taskID)
		if err != nil {
			return err
		}
		if task.Status == delegation.TaskCancelling || task.Status == delegation.TaskCancelled {
			return nil
		}
		runErr := delegation.RunACPTask(workerCtx, delegation.ACPTaskOptions{
			Store: store, TaskID: taskID, Workspace: workspace, Brief: string(brief),
			Candidates: candidates, MaxAttempts: snapshot.MaxAttempts, Policy: policy,
			WorkerIdentity: identity, Trace: snapshot.Trace, Notifier: notifier,
		})
		if errors.Is(workerCtx.Err(), context.Canceled) {
			return nil
		}
		if !errors.Is(runErr, delegation.ErrWaitingAvailability) {
			return runErr
		}
		task, err = store.Read(taskID)
		if err != nil {
			return err
		}
		if !task.Deadline.IsZero() && !task.Deadline.After(time.Now()) {
			return nil
		}
		if err := waitForAvailability(workerCtx, store, task); err != nil {
			if errors.Is(workerCtx.Err(), context.Canceled) && parentCtx.Err() == nil {
				return nil
			}
			return parentCtx.Err()
		}
	}
}

func workerToken(args []string) string {
	for _, arg := range args {
		if strings.HasPrefix(arg, "--sdt-delegation-worker=") {
			return strings.TrimPrefix(arg, "--sdt-delegation-worker=")
		}
	}
	return ""
}

func readWorkerConfig(root string) (struct {
	Delegation agentconfig.DelegationConfig `yaml:"delegation"`
}, error) {
	var cfg struct {
		Delegation agentconfig.DelegationConfig `yaml:"delegation"`
	}
	return cfg, projectconfig.Load(root, &cfg)
}

func waitForWorkerAssignment(ctx context.Context, store *delegation.Store, taskID string, identity delegation.ProcessIdentity) (delegation.Task, error) {
	deadline := time.Now().Add(3 * time.Second)
	for {
		task, err := store.Read(taskID)
		if err != nil {
			return delegation.Task{}, err
		}
		if task.Worker != nil && task.Worker.PID == identity.PID && task.Worker.StartToken == identity.StartToken {
			return task, nil
		}
		if task.Worker != nil && task.Worker.StartToken != identity.StartToken {
			probeCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
			probeErr := store.ProbeWorker(probeCtx, taskID)
			cancel()
			if probeErr == nil || delegation.WorkerMatches(*task.Worker) {
				return delegation.Task{}, fmt.Errorf("task %s is owned by another live worker", taskID)
			}
		}
		if time.Now().After(deadline) {
			return delegation.Task{}, fmt.Errorf("worker identity was not durably assigned to task %s", taskID)
		}
		select {
		case <-ctx.Done():
			return delegation.Task{}, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func hasConfiguredAgent(agents []agentconfig.DelegationAgentConfig, name string) bool {
	for _, candidate := range agents {
		if candidate.Name == name {
			return true
		}
	}
	return false
}

func workerCandidates(snapshot agentconfig.DelegationConfig) []delegation.ACPAgentCandidate {
	candidates := make([]delegation.ACPAgentCandidate, 0, len(snapshot.Agents))
	for _, candidate := range snapshot.Agents {
		groupConcurrency := 0
		for _, group := range snapshot.Groups {
			if group.Name == candidate.AvailabilityGroup {
				groupConcurrency = group.Concurrency
				break
			}
		}
		candidates = append(candidates, delegation.ACPAgentCandidate{
			Name: candidate.Name, Adapter: candidate.Adapter, ContractID: candidate.ContractID,
			MutationScope: candidate.MutationScope, ProbeRoot: candidate.ProbeRoot,
			Command: candidate.Command, Model: candidate.Model, Roles: candidate.Roles,
			Capabilities: candidate.Capabilities, AvailabilityGroup: candidate.AvailabilityGroup,
			Concurrency: candidate.Concurrency, GroupConcurrency: groupConcurrency, Cooldown: candidate.Cooldown,
		})
	}
	return candidates
}

func currentPermissionRule(root string, store *delegation.Store, taskID, capability, operation, scope string) (delegation.PermissionRule, error) {
	current, err := readWorkerConfig(root)
	if err != nil {
		return delegation.PermissionRule{}, fmt.Errorf("current project permission policy is unavailable: %w", err)
	}
	if err := agentconfig.ValidateDelegation(current.Delegation); err != nil {
		return delegation.PermissionRule{}, fmt.Errorf("current delegation policy is invalid: %w", err)
	}
	data, err := json.Marshal(current.Delegation.PermissionPolicy)
	if err != nil {
		return delegation.PermissionRule{}, err
	}
	digest := sha256.Sum256(data)
	version := hex.EncodeToString(digest[:])
	task, err := store.Read(taskID)
	if err != nil {
		return delegation.PermissionRule{}, err
	}
	for i, rule := range current.Delegation.PermissionPolicy {
		if rule.Capability != capability || rule.Operation != operation || rule.Scope != scope {
			continue
		}
		validFor, err := time.ParseDuration(rule.ValidFor)
		if err != nil || validFor <= 0 {
			return delegation.PermissionRule{}, fmt.Errorf("current permission mandate has invalid validity")
		}
		expiresAt := task.CreatedAt.Add(validFor)
		if !task.Deadline.IsZero() && task.Deadline.Before(expiresAt) {
			expiresAt = task.Deadline
		}
		decision := rule.Decision
		if !expiresAt.After(time.Now()) {
			decision = agentconfig.PermissionDecisionAsk
		}
		return delegation.PermissionRule{Capability: capability, Operation: operation, Scope: scope, Decision: decision, Version: version, Mandate: fmt.Sprintf("delegation.permission_policy[%d]", i), ExpiresAt: expiresAt}, nil
	}
	return delegation.PermissionRule{Capability: capability, Operation: operation, Scope: scope, Decision: agentconfig.PermissionDecisionAsk, Version: version}, nil
}

func waitForAvailability(ctx context.Context, store *delegation.Store, task delegation.Task) error {
	wait := time.Minute
	if exclusions, err := store.Availability(time.Now()); err == nil {
		for _, exclusion := range exclusions {
			if until := time.Until(exclusion.Until); until > 0 && until < wait {
				wait = until
			}
		}
	}
	if !task.Deadline.IsZero() {
		if until := time.Until(task.Deadline); until > 0 && until < wait {
			wait = until
		}
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
