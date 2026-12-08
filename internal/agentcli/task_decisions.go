//go:build unix

package agentcli

import (
	"fmt"
	"strings"

	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

func NewTaskAcceptCommand() *cobra.Command {
	command := &cobra.Command{Use: "accept <task-id>", Short: "Accept a delivered task result", Args: cobra.ExactArgs(1), RunE: runTaskAccept}
	command.Flags().String("note", "", "Optional acceptance note")
	return command
}

func NewTaskFailCommand() *cobra.Command {
	command := &cobra.Command{Use: "fail <task-id>", Short: "Mark a task failed after confirming worker shutdown", Args: cobra.ExactArgs(1), RunE: runTaskFail}
	command.Flags().String("reason", "", "Required reason for marking the task failed")
	return command
}

func NewTaskDiscardCommand() *cobra.Command {
	command := &cobra.Command{Use: "discard <task-id>", Short: "Discard a delivered task result", Args: cobra.ExactArgs(1), RunE: runTaskDiscard}
	command.Flags().String("reason", "", "Required reason for discarding the result")
	return command
}

func runTaskAccept(cmd *cobra.Command, args []string) error {
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	note := flagString(cmd, "note", "")
	if err := store.AcceptResult(args[0], note); err != nil {
		return err
	}
	return writeTaskDecision(cmd, args[0], delegation.TaskAccepted, "Result accepted")
}

func runTaskFail(cmd *cobra.Command, args []string) error {
	reason := strings.TrimSpace(flagString(cmd, "reason", ""))
	if reason == "" {
		return fmt.Errorf("--reason is required")
	}
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	if err := store.Fail(args[0], reason); err != nil {
		return err
	}
	return writeTaskDecision(cmd, args[0], delegation.TaskFailed, "Task marked failed")
}

func runTaskDiscard(cmd *cobra.Command, args []string) error {
	reason := strings.TrimSpace(flagString(cmd, "reason", ""))
	if reason == "" {
		return fmt.Errorf("--reason is required")
	}
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	if err := store.DiscardResult(args[0], reason); err != nil {
		return err
	}
	return writeTaskDecision(cmd, args[0], delegation.TaskDiscarded, "Task result discarded")
}

func writeTaskDecision(cmd *cobra.Command, taskID string, status delegation.TaskStatus, message string) error {
	if getFormat(cmd) == formatText {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", message, taskID)
		return err
	}
	return outputValue(cmd, map[string]string{taskOutputIDField: taskID, taskOutputStatusField: string(status)})
}
