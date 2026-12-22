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

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

func TestRecoveryInspectRequiresRetainedWorktree(t *testing.T) {
	_, _, store := recoveryGitProject(t)
	recoveryPutTask(t, store, delegation.Task{ID: "inspect-none"})
	if _, err := runBrokerCommand(t, "task", "inspect", "inspect-none"); err == nil || !strings.Contains(err.Error(), "no retained worktree") {
		t.Fatalf("inspect without workspace error = %v", err)
	}
	if _, err := runBrokerCommand(t, "task", "inspect", "missing-task"); err == nil {
		t.Fatal("inspect of missing task succeeded")
	}
}

func TestRecoveryInspectReportsChangesAndDiff(t *testing.T) {
	_, root, store := recoveryGitProject(t)
	recoveryAcceptedWorkspace(t, store, root, "inspect-changes")

	out, err := runBrokerCommand(t, "task", "inspect", "inspect-changes")
	if err != nil {
		t.Fatalf("text inspect: %v", err)
	}
	for _, want := range []string{"Task inspect-changes", "Workspace: .sdt/delegation/worktrees/inspect-changes", "tracked.txt", "delegate update", "new file.txt"} {
		if !strings.Contains(out, want) {
			t.Fatalf("inspect output does not contain %q:\n%s", want, out)
		}
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "inspect", "inspect-changes")
	if err != nil || !strings.Contains(out, "inspect-changes") || !strings.Contains(out, "delegate update") {
		t.Fatalf("json inspect = %q, %v", out, err)
	}
}

func TestRecoveryInspectCleanWorktreeShowsNone(t *testing.T) {
	_, root, store := recoveryGitProject(t)
	base := strings.TrimSpace(runWorkerGit(t, root, "rev-parse", "HEAD"))
	workspace, err := delegation.PrepareWorkspace(context.Background(), root, "inspect-clean", base, nil)
	if err != nil {
		t.Fatal(err)
	}
	recoveryPutTaskWithoutMove(t, store, delegation.Task{ID: "inspect-clean"})
	if err := store.RecordWorkspace("inspect-clean", root, workspace, nil, json.RawMessage(`{}`), json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	out, err := runBrokerCommand(t, "task", "inspect", "inspect-clean")
	if err != nil || strings.Count(out, "(none)") != 2 {
		t.Fatalf("clean inspect = %q, %v", out, err)
	}
}

func TestRecoveryResolveTaskInspectionWorkspaceRefusals(t *testing.T) {
	root := brokerTempDir(t)
	worktrees := filepath.Join(root, ".sdt", "delegation", "worktrees")
	if err := os.MkdirAll(worktrees, 0o700); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(root, "elsewhere")
	if _, err := resolveTaskInspectionWorkspace(root, delegation.Task{ID: "a", Source: delegation.SourceSnapshot{Workspace: elsewhere}}); err == nil || !strings.Contains(err.Error(), "outside the task's retained workspace") {
		t.Fatalf("foreign workspace error = %v", err)
	}
	if _, err := resolveTaskInspectionWorkspace(root, delegation.Task{ID: "gone", Source: delegation.SourceSnapshot{Workspace: filepath.Join(worktrees, "gone")}}); err == nil || !strings.Contains(err.Error(), "resolve retained task worktree") {
		t.Fatalf("missing workspace error = %v", err)
	}
	target := filepath.Join(worktrees, "linked")
	if err := os.Symlink(t.TempDir(), target); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveTaskInspectionWorkspace(root, delegation.Task{ID: "linked", Source: delegation.SourceSnapshot{Workspace: target}}); err == nil || !strings.Contains(err.Error(), "symlink task worktree") {
		t.Fatalf("symlink workspace error = %v", err)
	}
	if err := os.MkdirAll(filepath.Join(worktrees, "real"), 0o700); err != nil {
		t.Fatal(err)
	}
	resolved, err := resolveTaskInspectionWorkspace(root, delegation.Task{ID: "real", Source: delegation.SourceSnapshot{Workspace: filepath.Join(worktrees, "real")}})
	if err != nil || resolved != filepath.Join(worktrees, "real") {
		t.Fatalf("valid workspace = %q, %v", resolved, err)
	}
}

func TestRecoveryTaskInspectionGitHelpers(t *testing.T) {
	if _, err := taskInspectionGit(context.Background(), filepath.Join(t.TempDir(), "absent"), "status"); err == nil {
		t.Fatal("git status in a missing directory succeeded")
	}
	output := &boundedInspectionOutput{limit: 4}
	if _, err := output.Write([]byte("12345")); err == nil || !strings.Contains(err.Error(), "exceeds 4 bytes") {
		t.Fatalf("bounded write error = %v", err)
	}
	if n, err := output.Write([]byte("1234")); err != nil || n != 4 {
		t.Fatalf("bounded write at limit = %d, %v", n, err)
	}
	t.Setenv("GIT_DIR", "/should/not/leak")
	env := taskInspectionGitEnv()
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "GIT_DIR=") || !strings.Contains(joined, "GIT_TERMINAL_PROMPT=0") || !strings.Contains(joined, "GIT_CONFIG_GLOBAL=/dev/null") {
		t.Fatal("inspection environment did not isolate Git configuration")
	}
	if emptyTaskInspectionValue("  \n") != "(none)\n" || emptyTaskInspectionValue("diff") != "diff" {
		t.Fatal("empty inspection value rendering is wrong")
	}
}

func TestRecoveryCorrectRefusals(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	store := createWorkerTask(t, root, "correct-refused", workerDelegation(env.exe))

	if _, err := runBrokerCommand(t, "task", "correct", "correct-refused"); err == nil || !strings.Contains(err.Error(), "--instructions is required") {
		t.Fatalf("missing instructions error = %v", err)
	}
	if _, err := runBrokerCommand(t, "task", "correct", "correct-refused", "--instructions", "   "); err == nil {
		t.Fatal("blank instructions accepted")
	}
	recoveryMutate(t, store, "correct-refused", func(task *delegation.Task) {
		task.Attempts = []delegation.Attempt{{ID: "attempt-1", Status: "failed"}}
	})
	if _, err := runBrokerCommand(t, "task", "correct", "correct-refused", "--instructions", "fix it"); err == nil || !strings.Contains(err.Error(), "exhausted") {
		t.Fatalf("exhausted attempts error = %v", err)
	}
	recoveryMutate(t, store, "correct-refused", func(task *delegation.Task) {
		task.Attempts = nil
		task.Role = "backend"
	})
	if _, err := runBrokerCommand(t, "task", "correct", "correct-refused", "--instructions", "fix it"); err == nil || !strings.Contains(err.Error(), "no eligible correction agent") {
		t.Fatalf("no candidate error = %v", err)
	}
	recoveryMutate(t, store, "correct-refused", func(task *delegation.Task) { task.Role = "reviewer" })
	recoveryHoldWorker(t, env, store, root, "correct-refused")
	if _, err := runBrokerCommand(t, "task", "correct", "correct-refused", "--instructions", "fix it"); err == nil || !strings.Contains(err.Error(), "live worker") {
		t.Fatalf("live worker error = %v", err)
	}
}

func TestRecoveryCorrectQueuesCorrectionAndLaunchesWorker(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	store := createWorkerTask(t, root, "correct-ok", workerDelegation(env.exe))
	recoveryMoveTo(t, store, "correct-ok", delegation.TaskResultReady)

	out, err := runBrokerCommand(t, "task", "correct", "correct-ok", "--instructions", "Tighten the review")
	if err != nil || !strings.Contains(out, "Correction queued: correct-ok (worker pid ") {
		t.Fatalf("correct output = %q, %v", out, err)
	}
	trackStartedWorker(t, store, "correct-ok")
	task, err := store.Read("correct-ok")
	if err != nil || task.Status != delegation.TaskQueued || task.Correction != "Tighten the review" {
		t.Fatalf("corrected task = %+v, %v", task, err)
	}
}

func TestRecoveryResumeRefusals(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	store := createWorkerTask(t, root, "resume-refused", workerDelegation(env.exe))
	recoveryMoveTo(t, store, "resume-refused", delegation.TaskCompleted)
	if _, err := runBrokerCommand(t, "task", "resume", "resume-refused"); err == nil || !strings.Contains(err.Error(), "only queued or intervention-required") {
		t.Fatalf("completed resume error = %v", err)
	}

	createWorkerTask(t, root, "resume-exhausted", workerDelegation(env.exe))
	recoveryMoveTo(t, store, "resume-exhausted", delegation.TaskInterventionRequired)
	recoveryMutate(t, store, "resume-exhausted", func(task *delegation.Task) {
		task.Attempts = []delegation.Attempt{{ID: "attempt-1", Status: "failed"}}
	})
	if _, err := runBrokerCommand(t, "task", "resume", "resume-exhausted"); err == nil || !strings.Contains(err.Error(), "exhausted") {
		t.Fatalf("exhausted resume error = %v", err)
	}

	createWorkerTask(t, root, "resume-role", workerDelegation(env.exe))
	recoveryMutate(t, store, "resume-role", func(task *delegation.Task) { task.Role = "backend" })
	if _, err := runBrokerCommand(t, "task", "resume", "resume-role"); err == nil || !strings.Contains(err.Error(), "no candidate") {
		t.Fatalf("resume without candidate error = %v", err)
	}

	createWorkerTask(t, root, "resume-live", workerDelegation(env.exe))
	recoveryHoldWorker(t, env, store, root, "resume-live")
	if _, err := runBrokerCommand(t, "task", "resume", "resume-live"); err == nil || !strings.Contains(err.Error(), "live worker") {
		t.Fatalf("resume live worker error = %v", err)
	}
}

func TestRecoveryResumeLaunchesWorkerAfterIntervention(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	store := createWorkerTask(t, root, "resume-ok", workerDelegation(env.exe))
	recoveryMoveTo(t, store, "resume-ok", delegation.TaskInterventionRequired)

	out, err := runBrokerCommand(t, "--format", "json", "task", "resume", "resume-ok")
	if err != nil || !strings.Contains(out, `"resume-ok"`) || !strings.Contains(out, `"queued"`) {
		t.Fatalf("json resume output = %q, %v", out, err)
	}
	trackStartedWorker(t, store, "resume-ok")
	task, err := store.Read("resume-ok")
	if err != nil || task.Status != delegation.TaskQueued {
		t.Fatalf("resumed task = %+v, %v", task, err)
	}
}

func TestRecoveryProbeReconciliationAndWorkerStopChecks(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	store := delegation.NewOrchestrationStore(root)
	agents := []agentconfig.DelegationAgentConfig{
		{Name: "reviewer", Cooldown: "1s"},
		{Name: "nocool", Cooldown: ""},
	}
	// claimProbe records an exhausted exclusion for the agent and claims its
	// recovery probe for the task, after the cooldown has elapsed.
	claimProbe := func(agent, taskID string) {
		t.Helper()
		now := time.Now()
		signal := delegation.FailureSignal{Kind: delegation.FailureUnavailable, Scope: "entry", Until: now.Add(time.Minute)}
		if _, err := store.RecordAvailabilityFailure(agent, "", signal, time.Minute, now); err != nil {
			t.Fatal(err)
		}
		claimed, err := store.ClaimRecoveryProbe("entry:"+agent, taskID, now.Add(time.Hour))
		if err != nil || !claimed {
			t.Fatalf("claim probe for %s = %t, %v", agent, claimed, err)
		}
	}

	recoveryPutTask(t, store, delegation.Task{ID: "probe-ghost"})
	claimProbe("ghost", "probe-ghost")
	if err := reconcileACPTaskRecoveryProbes(store, "probe-ghost", agents); err == nil || !strings.Contains(err.Error(), "cannot reconcile probe") {
		t.Fatalf("unknown probe error = %v", err)
	}
	recoveryPutTask(t, store, delegation.Task{ID: "probe-cool"})
	claimProbe("nocool", "probe-cool")
	if err := reconcileACPTaskRecoveryProbes(store, "probe-cool", agents); err == nil || !strings.Contains(err.Error(), "no valid recovery cooldown") {
		t.Fatalf("missing cooldown error = %v", err)
	}
	recoveryPutTask(t, store, delegation.Task{ID: "probe-ok"})
	claimProbe("reviewer", "probe-ok")
	if err := reconcileACPTaskRecoveryProbes(store, "probe-ok", agents); err != nil {
		t.Fatalf("valid reconciliation: %v", err)
	}

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	task, err := store.Read("probe-ok")
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureACPTaskWorkerStopped(cmd, store, task); err != nil {
		t.Fatalf("task without workers: %v", err)
	}
	task.Attempts = []delegation.Attempt{{ID: "attempt-1", ProcessID: 0}}
	if err := ensureACPTaskWorkerStopped(cmd, store, task); err == nil || !strings.Contains(err.Error(), "cannot confirm attempt worker stopped") {
		t.Fatalf("unverifiable attempt error = %v", err)
	}
	live := startBrokerHoldWorker(t, env, root)
	task.Attempts = []delegation.Attempt{{ID: "attempt-2", ProcessID: live.PID, ProcessStart: live.StartToken}}
	if err := ensureACPTaskWorkerStopped(cmd, store, task); err == nil || !strings.Contains(err.Error(), "live attempt worker") {
		t.Fatalf("live attempt error = %v", err)
	}
}

func TestRecoveryTaskConfigSnapshotDecoding(t *testing.T) {
	if _, err := taskConfigSnapshot([]byte("{not json")); err == nil {
		t.Fatal("malformed configuration snapshot accepted")
	}
	snapshot, err := taskConfigSnapshot([]byte(`{"max_attempts":3}`))
	if err != nil || snapshot.MaxAttempts != 3 {
		t.Fatalf("snapshot = %+v, %v", snapshot, err)
	}
}
