//go:build unix

package agentcli

import (
	"fmt"
	"strings"

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

const taskListCommandName = "list"

func NewTaskStatusCommand() *cobra.Command {
	return &cobra.Command{Use: "status <task-id>", Short: "Inspect one delegated task", Args: cobra.ExactArgs(1), RunE: runTaskStatus}
}

func NewTaskListCommand() *cobra.Command {
	return &cobra.Command{Use: taskListCommandName, Short: "List delegated ACP tasks", Args: cobra.NoArgs, RunE: runTaskList}
}

func NewTaskResultCommand() *cobra.Command {
	command := &cobra.Command{Use: "result <task-id> [artifact]", Short: "Read retained task artifacts", Args: cobra.RangeArgs(1, 2), RunE: runTaskResult}
	command.Flags().Bool("log", false, "Read the retained worker log")
	command.Flags().Bool("export", false, "Export retained artifacts with their approved task-set and plan revision")
	return command
}

type taskResultExport struct {
	TaskID    string                   `json:"task_id" yaml:"task_id"`
	TaskSet   *taskResultTaskSetSource `json:"task_set,omitempty" yaml:"task_set,omitempty"`
	Artifacts []taskResultArtifact     `json:"artifacts" yaml:"artifacts"`
}

type taskResultTaskSetSource struct {
	Revision   uint64                     `json:"revision" yaml:"revision"`
	Digest     string                     `json:"digest" yaml:"digest"`
	TaskID     string                     `json:"task_id" yaml:"task_id"`
	PlanSource *agentconfig.TaskSetSource `json:"plan_source,omitempty" yaml:"plan_source,omitempty"`
}

type taskResultArtifact struct {
	Artifact delegation.Artifact `json:"artifact" yaml:"artifact"`
	Content  string              `json:"content" yaml:"content"`
}

func taskStateStore() (*delegation.Store, error) {
	store, _, err := taskStore(false)
	return store, err
}

func runTaskStatus(cmd *cobra.Command, args []string) error {
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	task, err := store.Read(args[0])
	if err != nil {
		return err
	}
	if getFormat(cmd) != formatText {
		return outputValue(cmd, task)
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s %s role=%s deadline=%s workspace=%s\n", task.ID, task.Status, task.Role, task.Deadline.Format("2006-01-02T15:04:05Z"), task.Source.Workspace)
	return err
}

func runTaskList(cmd *cobra.Command, _ []string) error {
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	tasks, err := store.List()
	if err != nil {
		return err
	}
	if getFormat(cmd) != formatText {
		return outputValue(cmd, tasks)
	}
	var output strings.Builder
	for _, task := range tasks {
		fmt.Fprintf(&output, "%s %s role=%s", task.ID, task.Status, task.Role)
		if task.PlanReference != "" {
			fmt.Fprintf(&output, " plan=%s", task.PlanReference)
			if task.PlanPhase != "" {
				fmt.Fprintf(&output, " phase=%s", task.PlanPhase)
			}
		}
		output.WriteByte('\n')
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), output.String())
	return err
}

func runTaskResult(cmd *cobra.Command, args []string) error {
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	task, err := store.Read(args[0])
	if err != nil {
		return err
	}
	showLog, err := cmd.Flags().GetBool("log")
	if err != nil {
		return err
	}
	export, err := cmd.Flags().GetBool("export")
	if err != nil {
		return err
	}
	if export {
		if showLog {
			return fmt.Errorf("--export cannot be combined with --log")
		}
		if getFormat(cmd) == formatText {
			return fmt.Errorf("--export requires --format json or yaml")
		}
		artifactName := ""
		if len(args) == 2 {
			artifactName = args[1]
		}
		result, err := buildTaskResultExport(store, task, artifactName)
		if err != nil {
			return err
		}
		return outputValue(cmd, result)
	}
	if showLog {
		data, err := store.ReadArtifact(task.ID, "worker.log")
		if err != nil {
			return err
		}
		_, err = cmd.OutOrStdout().Write(data)
		return err
	}
	if len(task.Artifacts) == 0 {
		return fmt.Errorf("task %s has no retained artifacts", task.ID)
	}
	if len(args) == 1 {
		return outputValue(cmd, task.Artifacts)
	}
	for _, artifact := range task.Artifacts {
		if artifact.Name != args[1] {
			continue
		}
		data, err := store.ReadArtifact(task.ID, artifact.Name)
		if err != nil {
			return err
		}
		if getFormat(cmd) == formatText {
			_, err = cmd.OutOrStdout().Write(data)
			return err
		}
		return outputValue(cmd, map[string]any{taskOutputIDField: task.ID, "plan": task.PlanReference, "phase": task.PlanPhase, "artifact": artifact, "content": string(data)})
	}
	return fmt.Errorf("artifact %q is not recorded for task %s", args[1], task.ID)
}

func buildTaskResultExport(store *delegation.Store, task delegation.Task, artifactName string) (taskResultExport, error) {
	if len(task.Artifacts) == 0 {
		return taskResultExport{}, fmt.Errorf("task %s has no retained artifacts", task.ID)
	}
	result := taskResultExport{TaskID: task.ID, Artifacts: make([]taskResultArtifact, 0, len(task.Artifacts))}
	if task.TaskSetRevision > 0 {
		approved, err := store.ReadTaskSet(task.TaskSetRevision)
		if err != nil {
			return taskResultExport{}, fmt.Errorf("read approved task-set revision %d for result export: %w", task.TaskSetRevision, err)
		}
		if approved.Digest != task.TaskSetDigest {
			return taskResultExport{}, fmt.Errorf("task %s is bound to a different task-set digest than revision %d", task.ID, task.TaskSetRevision)
		}
		var matched *agentconfig.TaskSetTask
		for i := range approved.TaskSet.Tasks {
			if approved.TaskSet.Tasks[i].ID == task.TaskSetTaskID {
				matched = &approved.TaskSet.Tasks[i]
				break
			}
		}
		if matched == nil {
			return taskResultExport{}, fmt.Errorf("task %s is absent from approved task-set revision %d", task.ID, task.TaskSetRevision)
		}
		digest, err := taskSetAssignmentDigest(approved.TaskSet, *matched)
		if err != nil {
			return taskResultExport{}, err
		}
		if digest != task.TaskSetTaskDigest {
			return taskResultExport{}, fmt.Errorf("task %s does not match its approved task-set assignment", task.ID)
		}
		var planSource *agentconfig.TaskSetSource
		if approved.TaskSet.Source != nil {
			source := *approved.TaskSet.Source
			planSource = &source
		}
		result.TaskSet = &taskResultTaskSetSource{
			Revision: task.TaskSetRevision, Digest: task.TaskSetDigest,
			TaskID: task.TaskSetTaskID, PlanSource: planSource,
		}
	}
	foundArtifact := artifactName == ""
	for _, artifact := range task.Artifacts {
		if artifactName != "" && artifact.Name != artifactName {
			continue
		}
		content, err := store.ReadArtifact(task.ID, artifact.Name)
		if err != nil {
			return taskResultExport{}, fmt.Errorf("read result artifact %q: %w", artifact.Name, err)
		}
		result.Artifacts = append(result.Artifacts, taskResultArtifact{Artifact: artifact, Content: string(content)})
		foundArtifact = true
	}
	if !foundArtifact {
		return taskResultExport{}, fmt.Errorf("artifact %q is not recorded for task %s", artifactName, task.ID)
	}
	return result, nil
}
