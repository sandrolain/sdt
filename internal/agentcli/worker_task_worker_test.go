//go:build unix

package agentcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/acpfixture"
	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
)

func TestWorkerCommandRequiresIdentityToken(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	_, err := runBrokerCommand(t, "task", "worker", "--project-root", root, "--task", "t-1")
	if err == nil || !strings.Contains(err.Error(), "identity token is missing") {
		t.Fatalf("worker without identity = %v", err)
	}
}

func TestWorkerRejectsUnusableProjectConfiguration(t *testing.T) {
	env := setupBrokerEnvironment(t)
	missing := brokerTempDir(t)
	if _, err := runBrokerCommand(t, "task", "worker", "--project-root", missing, "--task", "t-1", "--", "--sdt-delegation-worker="+workerTestToken); err == nil || !strings.Contains(err.Error(), "cannot load project delegation config") {
		t.Fatalf("worker without configuration = %v", err)
	}

	invalid := workerDelegation(env.exe)
	invalid.MaxAttempts = 0
	root := writeWorkerProject(t, env.exe, invalid)
	if _, err := runBrokerCommand(t, "task", "worker", "--project-root", root, "--task", "t-1", "--", "--sdt-delegation-worker="+workerTestToken); err == nil || !strings.Contains(err.Error(), "project delegation config is invalid") {
		t.Fatalf("worker with invalid configuration = %v", err)
	}
}

func TestWorkerLegacyNamespaceReadsLegacyTaskState(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	command := NewACPWorkerCommand(true)
	command.SetArgs([]string{"--project-root", root, "--task", "missing-task", "--", "--sdt-delegation-worker=" + workerTestToken})
	command.SetOut(&strings.Builder{})
	command.SetErr(&strings.Builder{})
	if err := command.Execute(); err == nil {
		t.Fatal("legacy worker started without a recorded task")
	}
}

func TestWorkerRefusesTaskOwnedByLiveWorker(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	store := createWorkerTask(t, root, "owned-task", workerDelegation(env.exe))
	owner := startBrokerHoldWorker(t, env, root)
	if err := store.Update("owned-task", "worker_started", "Owned by a live worker", func(task *delegation.Task) error {
		task.Worker = &owner
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, err := runBrokerCommand(t, "task", "worker", "--project-root", root, "--task", "owned-task", "--", "--sdt-delegation-worker="+workerTestToken)
	if err == nil || !strings.Contains(err.Error(), "owned by another live worker") {
		t.Fatalf("worker over a live owner = %v", err)
	}
}

func TestWorkerAssignmentWaitHonoursCancellation(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	store := createWorkerTask(t, root, "unassigned", workerDelegation(env.exe))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := waitForWorkerAssignment(ctx, store, "unassigned", workerIdentity(workerTestToken)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled assignment wait = %v", err)
	}
	if _, err := waitForWorkerAssignment(context.Background(), store, "absent", workerIdentity(workerTestToken)); err == nil {
		t.Fatal("assignment wait for an absent task succeeded")
	}
}

// TestWorkerRunsAssignedTaskThroughACPFixture runs the worker as its own process
// group, the way the launcher does, because the delegation identity check reads
// the process's own argument list. The scripted ACP fixture answers the turn.
func TestWorkerRunsAssignedTaskThroughACPFixture(t *testing.T) {
	env := setupBrokerEnvironment(t)
	t.Setenv(brokerACPScriptEnv, string(acpfixture.ScriptAnswer))
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	store := createWorkerTask(t, root, "assigned-task", workerDelegation(env.exe))
	workspace := filepath.Join(root, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	identity, err := delegation.StartWorker(env.exe, root, filepath.Join(store.Root(), "worker.log"),
		"task", "worker", "--project-root", root, "--task", "assigned-task", "--workspace", workspace, "--agent", "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	trackBrokerWorker(t, identity)
	if err := store.SetWorker("assigned-task", identity); err != nil {
		t.Fatal(err)
	}
	waitBroker(t, "assigned worker to leave the queue", func() bool {
		task, err := store.Read("assigned-task")
		return err == nil && task.Status != delegation.TaskQueued && task.Status != delegation.TaskRunning
	})
	task, err := store.Read("assigned-task")
	if err != nil {
		t.Fatal(err)
	}
	if task.Status == delegation.TaskInterventionRequired {
		t.Fatalf("worker ended in intervention: %+v", task.Attempts)
	}
}

func TestWorkerPermissionRuleLookup(t *testing.T) {
	env := setupBrokerEnvironment(t)
	policy := workerDelegation(env.exe)
	policy.PermissionPolicy = []agentconfig.DelegationPermissionRule{
		{Capability: "read", Operation: "file", Scope: "src", Decision: "allow", ValidFor: "1h"},
		{Capability: "exec", Operation: "run", Scope: "tool", Decision: "allow", ValidFor: "1ns"},
	}
	root := writeWorkerProject(t, env.exe, policy)
	store := createWorkerTask(t, root, "policy-task", policy)
	task, err := store.Read("policy-task")
	if err != nil {
		t.Fatal(err)
	}

	rule, err := currentPermissionRule(root, store, "policy-task", "read", "file", "src")
	if err != nil {
		t.Fatal(err)
	}
	if rule.Decision != "allow" || rule.Mandate != "delegation.permission_policy[0]" || len(rule.Version) != 64 {
		t.Fatalf("matching rule = %+v", rule)
	}
	// The mandate is capped by the task deadline, which is earlier than the
	// one-hour validity from creation.
	if !rule.ExpiresAt.Equal(task.Deadline) {
		t.Fatalf("mandate expiry = %v, want the task deadline %v", rule.ExpiresAt, task.Deadline)
	}

	expired, err := currentPermissionRule(root, store, "policy-task", "exec", "run", "tool")
	if err != nil {
		t.Fatal(err)
	}
	if expired.Decision != agentconfig.PermissionDecisionAsk {
		t.Fatalf("expired mandate decision = %q, want ask", expired.Decision)
	}

	unmatched, err := currentPermissionRule(root, store, "policy-task", "net", "connect", "host")
	if err != nil {
		t.Fatal(err)
	}
	if unmatched.Decision != agentconfig.PermissionDecisionAsk || unmatched.Mandate != "" {
		t.Fatalf("unmatched rule = %+v", unmatched)
	}

	if _, err := currentPermissionRule(root, store, "absent-task", "read", "file", "src"); err == nil {
		t.Fatal("permission lookup for an absent task succeeded")
	}
	if _, err := currentPermissionRule(brokerTempDir(t), store, "policy-task", "read", "file", "src"); err == nil {
		t.Fatal("permission lookup without project configuration succeeded")
	}
}

func TestWorkerPermissionRuleRejectsInvalidValidity(t *testing.T) {
	env := setupBrokerEnvironment(t)
	policy := workerDelegation(env.exe)
	policy.PermissionPolicy = []agentconfig.DelegationPermissionRule{{Capability: "write", Operation: "file", Scope: "x", Decision: "allow", ValidFor: "bogus"}}
	root := writeWorkerProject(t, env.exe, policy)
	store := createWorkerTask(t, root, "invalid-validity", policy)
	if _, err := currentPermissionRule(root, store, "invalid-validity", "write", "file", "x"); err == nil {
		t.Fatal("permission rule with unreadable validity was accepted")
	}
}

func TestWorkerRunACPTaskLoopEndsCancelledTask(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	store := createWorkerTask(t, root, "cancelled-task", workerDelegation(env.exe))
	if err := store.Update("cancelled-task", "cancelled", "Cancelled before launch", func(task *delegation.Task) error {
		task.Status = delegation.TaskCancelled
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := runACPTaskLoop(ctx, ctx, store, "cancelled-task", "", []byte("brief"), workerDelegation(env.exe), nil, nil, workerIdentity(workerTestToken), nil); err != nil {
		t.Fatalf("cancelled loop = %v", err)
	}
}

func TestWorkerRunACPTaskLoopReportsRunFailure(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	store := createWorkerTask(t, root, "no-candidates", workerDelegation(env.exe))
	ctx := context.Background()
	err := runACPTaskLoop(ctx, ctx, store, "no-candidates", "", []byte("brief"), workerDelegation(env.exe), nil, nil, workerIdentity(workerTestToken), nil)
	if err == nil || errors.Is(err, delegation.ErrWaitingAvailability) {
		t.Fatalf("loop without candidates = %v", err)
	}
}

func TestWorkerAvailabilityWaitIsBounded(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	store := createWorkerTask(t, root, "waiting", workerDelegation(env.exe))
	task, err := store.Read("waiting")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitForAvailability(ctx, store, task); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled availability wait = %v", err)
	}

	task.Deadline = time.Now().Add(20 * time.Millisecond)
	if err := waitForAvailability(context.Background(), store, task); err != nil {
		t.Fatalf("deadline-bounded availability wait = %v", err)
	}
}

func TestWorkerCandidatesCarryGroupConcurrency(t *testing.T) {
	cfg := agentconfig.DelegationConfig{
		Groups: []agentconfig.DelegationGroupConfig{{Name: "shared", Concurrency: 3}},
		Agents: []agentconfig.DelegationAgentConfig{
			{Name: "grouped", AvailabilityGroup: "shared", Concurrency: 1, Roles: []string{"reviewer"}},
			{Name: "solo", Concurrency: 2, Roles: []string{"reviewer"}},
		},
	}
	candidates := workerCandidates(cfg)
	if len(candidates) != 2 || candidates[0].GroupConcurrency != 3 || candidates[1].GroupConcurrency != 0 {
		t.Fatalf("candidates = %+v", candidates)
	}
	if !hasConfiguredAgent(cfg.Agents, "solo") || hasConfiguredAgent(cfg.Agents, "absent") {
		t.Fatal("configured agent lookup is wrong")
	}
}
