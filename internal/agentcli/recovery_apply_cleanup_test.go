//go:build unix

package agentcli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/delegation"
)

func TestRecoveryApplyPreviewAndExecuteThroughCommands(t *testing.T) {
	_, root, store := recoveryGitProject(t)
	recoveryAcceptedWorkspace(t, store, root, "apply-task")

	preview, err := store.PreviewIntegration(context.Background(), "apply-task", root)
	if err != nil {
		t.Fatal(err)
	}
	out, err := runBrokerCommand(t, "task", "apply", "preview", "apply-task")
	if err != nil || !strings.Contains(out, "digest="+preview.Digest) || !strings.Contains(out, "delegate update") {
		t.Fatalf("text preview = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "apply", "preview", "apply-task")
	if err != nil || !strings.Contains(out, preview.Digest) {
		t.Fatalf("json preview = %q, %v", out, err)
	}
	if _, err := runBrokerCommand(t, "task", "apply", "execute", "apply-task", "--digest", "stale"); err == nil {
		t.Fatal("stale digest was applied")
	}
	out, err = runBrokerCommand(t, "task", "apply", "execute", "apply-task", "--digest", preview.Digest)
	if err != nil || !strings.Contains(out, "Applied accepted task apply-task") || !strings.Contains(out, "no commit created") {
		t.Fatalf("apply execute = %q, %v", out, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "tracked.txt")); err != nil || string(got) != "delegate update\n" {
		t.Fatalf("tracked file after apply = %q, %v", got, err)
	}
}

func TestRecoveryApplyExecuteJSONAndConflictOutput(t *testing.T) {
	_, root, store := recoveryGitProject(t)
	workspace := recoveryAcceptedWorkspace(t, store, root, "apply-json")
	if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte("principal update\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	preview, err := store.PreviewIntegration(context.Background(), "apply-json", root)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Conflicts) == 0 {
		t.Fatalf("overlapping principal change not reported: %+v", preview)
	}
	out, err := runBrokerCommand(t, "task", "apply", "preview", "apply-json")
	if err != nil || !strings.Contains(out, "conflicts: destination has local changes at tracked.txt") {
		t.Fatalf("conflict preview = %q, %v", out, err)
	}
	if _, err := runBrokerCommand(t, "task", "apply", "execute", "apply-json", "--digest", preview.Digest); err == nil {
		t.Fatal("conflicting integration was applied")
	}
	if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	preview, err = store.PreviewIntegration(context.Background(), "apply-json", root)
	if err != nil {
		t.Fatal(err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "apply", "execute", "apply-json", "--digest", preview.Digest)
	if err != nil || !strings.Contains(out, `"task_id"`) || !strings.Contains(out, "apply-json") {
		t.Fatalf("json apply execute = %q, %v", out, err)
	}
	if _, err := os.Stat(workspace); err != nil {
		t.Fatalf("apply removed the retained worktree: %v", err)
	}
}

func TestRecoveryCleanupPreviewReportsDirtyWorktree(t *testing.T) {
	_, root, store := recoveryGitProject(t)
	workspace := recoveryAcceptedWorkspace(t, store, root, "cleanup-preview")
	writeBrokerFile(t, filepath.Join(workspace, "scratch.txt"), []byte("dirty\n"))

	out, err := runBrokerCommand(t, "task", "cleanup", "preview", "cleanup-preview")
	if err != nil {
		t.Fatalf("text cleanup preview: %v", err)
	}
	for _, want := range []string{"task cleanup-preview", "branch=sdt/delegation/cleanup-preview", "artifacts:", "state:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("cleanup preview %q does not contain %q", out, want)
		}
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "cleanup", "preview", "cleanup-preview")
	if err != nil || !strings.Contains(out, "scratch.txt") || !strings.Contains(out, "worker.log") {
		t.Fatalf("json cleanup preview = %q, %v", out, err)
	}
}

func TestRecoveryCleanupExecuteRefusesActiveTasksAndLiveWorkers(t *testing.T) {
	env, root, store := recoveryGitProject(t)
	recoveryPutTask(t, store, delegation.Task{ID: "cleanup-queued"})
	if _, err := runBrokerCommand(t, "task", "cleanup", "execute", "cleanup-queued"); err == nil || !strings.Contains(err.Error(), "active or queued") {
		t.Fatalf("queued cleanup error = %v", err)
	}
	recoveryPutTask(t, store, delegation.Task{ID: "cleanup-live"})
	recoveryMoveTo(t, store, "cleanup-live", delegation.TaskRunning)
	recoveryMoveTo(t, store, "cleanup-live", delegation.TaskInterventionRequired)
	recoveryHoldWorker(t, env, store, root, "cleanup-live")
	if _, err := runBrokerCommand(t, "task", "cleanup", "execute", "cleanup-live"); err == nil || !strings.Contains(err.Error(), "live worker") {
		t.Fatalf("live worker cleanup error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(store.Root(), "tasks", "cleanup-live")); err != nil {
		t.Fatalf("refused cleanup removed task state: %v", err)
	}
}

func TestRecoveryCleanupExecuteRemovesRetainedResources(t *testing.T) {
	_, root, store := recoveryGitProject(t)
	workspace := recoveryAcceptedWorkspace(t, store, root, "cleanup-done")
	recoveryMoveTo(t, store, "cleanup-done", delegation.TaskAccepted)
	recoveryMutate(t, store, "cleanup-done", func(task *delegation.Task) { task.Attempts = nil })

	out, err := runBrokerCommand(t, "task", "cleanup", "execute", "cleanup-done")
	if err != nil || !strings.Contains(out, "Removed retained resources for task cleanup-done") {
		t.Fatalf("cleanup execute = %q, %v", out, err)
	}
	if _, err := os.Stat(workspace); !os.IsNotExist(err) {
		t.Fatalf("worktree still exists after cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(store.Root(), "tasks", "cleanup-done")); !os.IsNotExist(err) {
		t.Fatalf("task state directory still exists after cleanup: %v", err)
	}
}

func TestRecoveryRemoveTaskWorktreeRefusesUnsafeTargets(t *testing.T) {
	root := brokerTempDir(t)
	worktrees := filepath.Join(root, ".sdt", "delegation", "worktrees")
	if err := os.MkdirAll(worktrees, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if err := removeTaskWorktree(ctx, delegation.Task{ID: "x", Source: delegation.SourceSnapshot{}}); err != nil {
		t.Fatalf("task without workspace = %v, want nil", err)
	}
	outside := delegation.Task{ID: "outside", Source: delegation.SourceSnapshot{ProjectRoot: root, Workspace: filepath.Join(root, "elsewhere"), Branch: "sdt/delegation/outside"}}
	if err := removeTaskWorktree(ctx, outside); err == nil || !strings.Contains(err.Error(), "outside delegation worktrees") {
		t.Fatalf("outside workspace error = %v", err)
	}
	wrongBranch := delegation.Task{ID: "branch", Source: delegation.SourceSnapshot{ProjectRoot: root, Workspace: filepath.Join(worktrees, "branch"), Branch: "main"}}
	if err := removeTaskWorktree(ctx, wrongBranch); err == nil || !strings.Contains(err.Error(), "unexpected task branch") {
		t.Fatalf("wrong branch error = %v", err)
	}
	target := filepath.Join(worktrees, "link")
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, target); err != nil {
		t.Fatal(err)
	}
	symlinked := delegation.Task{ID: "link", Source: delegation.SourceSnapshot{ProjectRoot: root, Workspace: target, Branch: "sdt/delegation/link"}}
	if err := removeTaskWorktree(ctx, symlinked); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlink worktree error = %v", err)
	}
	plain := filepath.Join(worktrees, "plain")
	if err := os.MkdirAll(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	unregistered := delegation.Task{ID: "plain", Source: delegation.SourceSnapshot{ProjectRoot: root, Workspace: plain, Branch: "sdt/delegation/plain"}}
	if err := removeTaskWorktree(ctx, unregistered); err == nil || !strings.Contains(err.Error(), "remove task worktree") {
		t.Fatalf("unregistered worktree error = %v", err)
	}
	missing := delegation.Task{ID: "missing", Source: delegation.SourceSnapshot{ProjectRoot: root, Workspace: filepath.Join(worktrees, "missing"), Branch: "sdt/delegation/missing"}}
	if err := removeTaskWorktree(ctx, missing); err != nil {
		t.Fatalf("missing worktree path = %v, want nil", err)
	}
	if err := removeTaskBranch(ctx, root, "sdt/delegation/absent"); err != nil {
		t.Fatalf("absent branch = %v, want nil", err)
	}
}

func TestRecoveryPathWithinRootBoundaries(t *testing.T) {
	for _, test := range []struct {
		root, path string
		want       bool
	}{
		{"/a/b", "/a/b/c", true},
		{"/a/b", "/a/b", false},
		{"/a/b", "/a", false},
		{"/a/b", "/a/c", false},
		{"/a/b", "/a/b/../b/c", true},
	} {
		if got := pathWithinRoot(test.root, test.path); got != test.want {
			t.Errorf("pathWithinRoot(%q, %q) = %t, want %t", test.root, test.path, got, test.want)
		}
	}
}
