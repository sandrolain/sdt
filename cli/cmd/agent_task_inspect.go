package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const taskReviewDiffLimit = 1 << 20

type taskWorktreeReview struct {
	TaskID    string `json:"task_id" yaml:"task_id"`
	Status    string `json:"status" yaml:"status"`
	Workspace string `json:"workspace" yaml:"workspace"`
	Changes   string `json:"changes" yaml:"changes"`
	Diff      string `json:"diff" yaml:"diff"`
}

var agentTaskInspectCmd = &cobra.Command{
	Use: "inspect <task-id>", Short: "Inspect retained worktree status and tracked diff without changing it",
	Args: cobra.ExactArgs(1), RunE: runAgentTaskInspect,
}

func init() { agentTaskCmd.AddCommand(agentTaskInspectCmd) }

func runAgentTaskInspect(cmd *cobra.Command, args []string) error {
	store, err := taskStore()
	if err != nil {
		return err
	}
	task, err := store.Read(args[0])
	if err != nil {
		return err
	}
	if task.Source.Workspace == "" {
		return fmt.Errorf("task %s has no retained worktree", task.ID)
	}
	_, root, err := findProjectConfigAt()
	if err != nil {
		return err
	}
	workspace, err := filepath.Abs(task.Source.Workspace)
	if err != nil {
		return err
	}
	expected := filepath.Join(root, ".sdt", "delegation", "worktrees", task.ID)
	if filepath.Clean(workspace) != filepath.Clean(expected) {
		return fmt.Errorf("refusing to inspect a worktree outside the task's retained workspace")
	}
	info, err := os.Lstat(workspace)
	if err != nil {
		return fmt.Errorf("resolve retained task worktree: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to inspect a symlink task worktree")
	}
	resolved, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return err
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	if !withinRoot(filepath.Join(resolvedRoot, ".sdt", "delegation", "worktrees"), resolved) {
		return fmt.Errorf("retained task worktree resolves outside its project directory")
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()
	changes, err := taskGitOutput(ctx, workspace, "status", "--short", "--untracked-files=all")
	if err != nil {
		return fmt.Errorf("inspect task worktree status: %w", err)
	}
	diff, err := taskGitOutput(ctx, workspace, "diff", "--binary", "HEAD", "--")
	if err != nil {
		return fmt.Errorf("inspect task worktree diff: %w", err)
	}
	if len(diff) > taskReviewDiffLimit {
		return fmt.Errorf("task diff exceeds the %d-byte review limit", taskReviewDiffLimit)
	}
	review := taskWorktreeReview{TaskID: task.ID, Status: string(task.Status), Workspace: filepath.ToSlash(strings.TrimPrefix(workspace, root+string(filepath.Separator))), Changes: string(changes), Diff: string(diff)}
	if getFormat(cmd) != formatText {
		return outputTask(cmd, review)
	}
	text := fmt.Sprintf("Task %s · %s\nWorkspace: %s\n\nChanges:\n%s\nTracked diff:\n%s", review.TaskID, review.Status, review.Workspace, emptyReviewValue(review.Changes), emptyReviewValue(review.Diff))
	outputString(cmd, text)
	return nil
}

func taskGitOutput(ctx context.Context, workspace string, args ...string) ([]byte, error) {
	argv := []string{"-c", repoGitHooksConfig, "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-C", workspace}
	argv = append(argv, args...)
	process := exec.CommandContext(ctx, "git", argv...) //#nosec G204 -- Fixed read-only Git argv, worktree path checked against task metadata; no shell.
	process.Env = repoGitEnv()
	var stdout, stderr strings.Builder
	process.Stdout = &limitedWriter{w: &stdout, limit: taskReviewDiffLimit}
	process.Stderr = &limitedWriter{w: &stderr, limit: 1 << 20}
	err := process.Run()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return []byte(stdout.String()), nil
}

func emptyReviewValue(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(none)\n"
	}
	return value
}
