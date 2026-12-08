//go:build unix

package agentcli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/spf13/cobra"
)

const taskInspectOutputLimit = 1 << 20

type taskWorktreeInspection struct {
	TaskID    string                `json:"task_id" yaml:"task_id"`
	Status    delegation.TaskStatus `json:"status" yaml:"status"`
	Workspace string                `json:"workspace" yaml:"workspace"`
	Changes   string                `json:"changes" yaml:"changes"`
	Diff      string                `json:"diff" yaml:"diff"`
}

func NewTaskInspectCommand() *cobra.Command {
	return &cobra.Command{Use: "inspect <task-id>", Short: "Inspect retained worktree status and tracked diff", Args: cobra.ExactArgs(1), RunE: runTaskInspect}
}

func runTaskInspect(cmd *cobra.Command, args []string) error {
	store, root, err := taskStore(false)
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
	workspace, err := resolveTaskInspectionWorkspace(root, task)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()
	changes, err := taskInspectionGit(ctx, workspace, "status", "--short", "--untracked-files=all")
	if err != nil {
		return fmt.Errorf("inspect task worktree status: %w", err)
	}
	diff, err := taskInspectionGit(ctx, workspace, "diff", "--binary", "HEAD", "--")
	if err != nil {
		return fmt.Errorf("inspect task worktree diff: %w", err)
	}
	inspection := taskWorktreeInspection{TaskID: task.ID, Status: task.Status, Workspace: filepath.ToSlash(strings.TrimPrefix(workspace, root+string(filepath.Separator))), Changes: string(changes), Diff: string(diff)}
	if getFormat(cmd) != formatText {
		return outputValue(cmd, inspection)
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Task %s · %s\nWorkspace: %s\n\nChanges:\n%s\nTracked diff:\n%s", inspection.TaskID, inspection.Status, inspection.Workspace, emptyTaskInspectionValue(inspection.Changes), emptyTaskInspectionValue(inspection.Diff))
	return err
}

func resolveTaskInspectionWorkspace(root string, task delegation.Task) (string, error) {
	workspace, err := filepath.Abs(task.Source.Workspace)
	if err != nil {
		return "", err
	}
	root, err = projectconfig.CanonicalRoot(root)
	if err != nil {
		return "", err
	}
	expected := filepath.Join(root, ".sdt", "delegation", "worktrees", task.ID)
	if filepath.Clean(workspace) != filepath.Clean(expected) {
		return "", fmt.Errorf("refusing to inspect a worktree outside the task's retained workspace")
	}
	info, err := os.Lstat(workspace)
	if err != nil {
		return "", fmt.Errorf("resolve retained task worktree: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing to inspect a symlink task worktree")
	}
	resolved, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return "", err
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	if !pathWithinRoot(filepath.Join(resolvedRoot, ".sdt", "delegation", "worktrees"), resolved) {
		return "", fmt.Errorf("retained task worktree resolves outside its project directory")
	}
	return workspace, nil
}

func taskInspectionGit(ctx context.Context, workspace string, args ...string) ([]byte, error) {
	argv := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-C", workspace}
	argv = append(argv, args...)
	process := exec.CommandContext(ctx, "git", argv...) // #nosec G204 -- Fixed read-only Git argv; workspace has been checked against the task metadata.
	process.Env = taskInspectionGitEnv()
	stdout := &boundedInspectionOutput{limit: taskInspectOutputLimit}
	stderr := &boundedInspectionOutput{limit: taskInspectOutputLimit}
	process.Stdout = stdout
	process.Stderr = stderr
	if err := process.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

type boundedInspectionOutput struct {
	bytes.Buffer
	limit int
}

func (output *boundedInspectionOutput) Write(data []byte) (int, error) {
	if output.Len()+len(data) > output.limit {
		return 0, fmt.Errorf("task inspection output exceeds %d bytes", output.limit)
	}
	return output.Buffer.Write(data)
}

func taskInspectionGitEnv() []string {
	env := make([]string, 0, len(os.Environ())+5)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "GIT_") {
			env = append(env, entry)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1", "GIT_LFS_SKIP_SMUDGE=1")
}

func emptyTaskInspectionValue(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(none)\n"
	}
	return value
}
