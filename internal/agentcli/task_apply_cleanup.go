//go:build unix

package agentcli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

func NewTaskApplyCommand() *cobra.Command {
	apply := &cobra.Command{Use: "apply", Short: "Preview or apply accepted task changes"}
	preview := &cobra.Command{Use: "preview <task-id>", Args: cobra.ExactArgs(1), RunE: runTaskApplyPreview}
	execute := &cobra.Command{Use: "execute <task-id>", Args: cobra.ExactArgs(1), RunE: runTaskApplyExecute}
	execute.Flags().String("digest", "", "Digest from the reviewed integration preview")
	apply.AddCommand(preview, execute)
	return apply
}

func NewTaskCleanupCommand() *cobra.Command {
	cleanup := &cobra.Command{Use: "cleanup", Short: "Preview or remove retained task resources"}
	cleanup.AddCommand(
		&cobra.Command{Use: "preview <task-id>", Args: cobra.ExactArgs(1), RunE: runTaskCleanupPreview},
		&cobra.Command{Use: "execute <task-id>", Args: cobra.ExactArgs(1), RunE: runTaskCleanupExecute},
	)
	return cleanup
}

func runTaskApplyPreview(cmd *cobra.Command, args []string) error {
	store, root, err := taskStore(false)
	if err != nil {
		return err
	}
	preview, err := store.PreviewIntegration(cmd.Context(), args[0], root)
	if err != nil {
		return err
	}
	if getFormat(cmd) != formatText {
		return outputValue(cmd, preview)
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "task %s digest=%s source=%s\n", preview.TaskID, preview.Digest, preview.SourceWorkspace); err != nil {
		return err
	}
	if len(preview.Conflicts) != 0 {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "conflicts: %s\n", strings.Join(preview.Conflicts, ", ")); err != nil {
			return err
		}
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), preview.Patch)
	return err
}

func runTaskApplyExecute(cmd *cobra.Command, args []string) error {
	store, root, err := taskStore(false)
	if err != nil {
		return err
	}
	result, err := store.ApplyIntegration(cmd.Context(), args[0], root, flagString(cmd, "digest", ""))
	if err != nil {
		return err
	}
	if getFormat(cmd) == formatText {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Applied accepted task %s to the working tree (%d paths); no commit created.\n", result.TaskID, len(result.Paths))
		return err
	}
	return outputValue(cmd, result)
}

type taskCleanupPreview struct {
	TaskID         string                `json:"task_id" yaml:"task_id"`
	Status         delegation.TaskStatus `json:"status" yaml:"status"`
	Worktree       string                `json:"worktree" yaml:"worktree"`
	Branch         string                `json:"branch" yaml:"branch"`
	Artifacts      []string              `json:"artifacts" yaml:"artifacts"`
	StateDirectory string                `json:"state_directory" yaml:"state_directory"`
	DirtyPaths     []string              `json:"dirty_paths,omitempty" yaml:"dirty_paths,omitempty"`
}

func makeTaskCleanupPreview(store *delegation.Store, task delegation.Task) taskCleanupPreview {
	files := make([]string, 0, len(task.Artifacts)+1)
	for _, artifact := range task.Artifacts {
		files = append(files, artifact.Path)
	}
	files = append(files, filepath.Join(store.Root(), "tasks", task.ID, "artifacts", "worker.log"))
	return taskCleanupPreview{TaskID: task.ID, Status: task.Status, Worktree: task.Source.Workspace, Branch: task.Source.Branch, Artifacts: files, StateDirectory: filepath.Join(store.Root(), "tasks", task.ID)}
}

func runTaskCleanupPreview(cmd *cobra.Command, args []string) error {
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	task, err := store.Read(args[0])
	if err != nil {
		return err
	}
	preview := makeTaskCleanupPreview(store, task)
	if task.Source.Workspace != "" {
		output, err := exec.CommandContext(cmd.Context(), "git", "-C", task.Source.Workspace, "status", "--short").Output() // #nosec G204 -- Read-only Git status receives the stored worktree as one argv value; no shell.
		if err == nil {
			for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
				if line != "" {
					preview.DirtyPaths = append(preview.DirtyPaths, strings.TrimSpace(line))
				}
			}
		}
	}
	if getFormat(cmd) != formatText {
		return outputValue(cmd, preview)
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "task %s status=%s worktree=%s branch=%s\nartifacts: %s\nstate: %s\n", preview.TaskID, preview.Status, preview.Worktree, preview.Branch, strings.Join(preview.Artifacts, ", "), preview.StateDirectory)
	return err
}

func runTaskCleanupExecute(cmd *cobra.Command, args []string) error {
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	task, err := store.Read(args[0])
	if err != nil {
		return err
	}
	if task.Status == delegation.TaskRunning || task.Status == delegation.TaskQueued || task.Status == delegation.TaskCancelling {
		return fmt.Errorf("active or queued task resources cannot be cleaned up")
	}
	if err := ensureACPTaskWorkerStopped(cmd, store, task); err != nil {
		return err
	}
	preview := makeTaskCleanupPreview(store, task)
	if err := removeTaskWorktree(cmd.Context(), task); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(store.Root(), "tasks", task.ID)); err != nil {
		return err
	}
	_ = store.ReleaseCapacity(task.ID) //nolint:errcheck // cleanup result remains authoritative
	if getFormat(cmd) == formatText {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Removed retained resources for task %s\n", preview.TaskID)
		return err
	}
	return outputValue(cmd, map[string]string{taskOutputIDField: preview.TaskID, taskOutputStatusField: "cleaned"})
}

func removeTaskWorktree(ctx context.Context, task delegation.Task) error {
	if task.Source.Workspace == "" {
		return nil
	}
	root, err := filepath.Abs(task.Source.ProjectRoot)
	if err != nil {
		return err
	}
	workspace, err := filepath.Abs(task.Source.Workspace)
	if err != nil {
		return err
	}
	worktreeRoot := filepath.Join(root, ".sdt", "delegation", "worktrees")
	if workspace != filepath.Join(worktreeRoot, task.ID) || !pathWithinRoot(worktreeRoot, workspace) {
		return fmt.Errorf("refusing to remove workspace outside delegation worktrees")
	}
	if task.Source.Branch != "sdt/delegation/"+task.ID {
		return fmt.Errorf("refusing to remove an unexpected task branch %q", task.Source.Branch)
	}
	if err := removeTaskWorktreePath(ctx, root, workspace); err != nil {
		return err
	}
	return removeTaskBranch(ctx, root, task.Source.Branch)
}

func removeTaskWorktreePath(ctx context.Context, root, workspace string) error {
	info, err := os.Lstat(workspace)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to remove a symlink worktree path")
	}
	output, err := exec.CommandContext(ctx, "git", "-C", root, "worktree", "remove", "--force", workspace).CombinedOutput() // #nosec G204 -- Task path is validated under the project's delegation worktrees; fixed argv and no shell.
	if err != nil {
		return fmt.Errorf("remove task worktree: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func removeTaskBranch(ctx context.Context, root, branch string) error {
	ref := "refs/heads/" + branch
	err := exec.CommandContext(ctx, "git", "-C", root, "show-ref", "--verify", "--quiet", ref).Run() // #nosec G204 -- Branch was validated as the task branch; fixed argv and no shell.
	if err != nil {
		return nil
	}
	output, err := exec.CommandContext(ctx, "git", "-C", root, "branch", "-D", branch).CombinedOutput() // #nosec G204 -- Branch was validated as the task branch; fixed argv and no shell.
	if err != nil {
		return fmt.Errorf("remove task branch: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func pathWithinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
