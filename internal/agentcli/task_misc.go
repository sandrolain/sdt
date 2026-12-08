//go:build unix

package agentcli

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

func NewTaskInboxCommand() *cobra.Command {
	inbox := &cobra.Command{Use: "inbox", Short: "Read the durable task decision inbox"}
	inbox.AddCommand(&cobra.Command{Use: taskListCommandName, Short: "List tasks requiring principal attention", Args: cobra.NoArgs, RunE: runTaskInboxList})
	return inbox
}

func NewTaskWaitCommand() *cobra.Command {
	command := &cobra.Command{Use: "wait <task-id> [task-id...]", Short: "Wait for delegated tasks through worker events", Args: cobra.MinimumNArgs(1), RunE: runTaskWait}
	command.Flags().Duration("timeout", time.Minute, "Maximum time to wait")
	command.Flags().Bool("any", false, "Wait for any supplied task to require attention")
	command.Flags().Bool(delegation.WaitModeAll, false, "Wait for all supplied tasks to finish; return early for intervention")
	command.MarkFlagsMutuallyExclusive("any", delegation.WaitModeAll)
	return command
}

func NewTaskAvailabilityCommand() *cobra.Command {
	availability := &cobra.Command{Use: "availability", Short: "Inspect or reset provider availability exclusions"}
	availability.AddCommand(
		&cobra.Command{Use: taskListCommandName, Args: cobra.NoArgs, RunE: runTaskAvailabilityList},
		&cobra.Command{Use: "reset <key>", Args: cobra.ExactArgs(1), RunE: runTaskAvailabilityReset},
	)
	return availability
}

func NewTaskMessageCommand() *cobra.Command {
	message := &cobra.Command{Use: "message", Short: "Exchange untrusted coordination notes within one task"}
	list := &cobra.Command{Use: "list <task-id>", Args: cobra.ExactArgs(1), RunE: runTaskMessageList}
	list.Flags().String("as", "", "Show messages for one task participant")
	send := &cobra.Command{Use: "send <task-id>", Args: cobra.ExactArgs(1), RunE: runTaskMessageSend}
	send.Flags().String("from", "", "Task participant sending the message")
	send.Flags().String("to", "", "Task participant receiving the message")
	send.Flags().String("text", "", "Coordination note; treated as untrusted context")
	send.Flags().String("artifact", "", "Name of a retained task artifact to reference")
	message.AddCommand(list, send)
	return message
}

func runTaskInboxList(cmd *cobra.Command, _ []string) error {
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	items, err := store.Inbox()
	if err != nil {
		return err
	}
	if getFormat(cmd) != formatText {
		return outputValue(cmd, items)
	}
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No task decisions are pending.")
		return err
	}
	for _, item := range items {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s — %s (revision %d)\n", item.TaskID, item.Status, strings.Join(item.Kinds, ", "), item.Revision); err != nil {
			return err
		}
		if len(item.PendingRequestIDs) > 0 {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  Permission requests: %s\n", strings.Join(item.PendingRequestIDs, ", ")); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  Next: %s\n", item.NextAction); err != nil {
			return err
		}
	}
	return nil
}

type taskWaitItem struct {
	ID     string                `json:"id" yaml:"id"`
	Status delegation.TaskStatus `json:"status" yaml:"status"`
	Role   string                `json:"role" yaml:"role"`
}

type taskWaitResult struct {
	Mode      string         `json:"mode" yaml:"mode"`
	Reason    string         `json:"wake_reason" yaml:"wake_reason"`
	Satisfied bool           `json:"condition_satisfied" yaml:"condition_satisfied"`
	TimedOut  bool           `json:"timed_out" yaml:"timed_out"`
	Ready     []string       `json:"ready" yaml:"ready"`
	Remaining []string       `json:"remaining" yaml:"remaining"`
	Tasks     []taskWaitItem `json:"tasks" yaml:"tasks"`
}

func runTaskWait(cmd *cobra.Command, ids []string) error {
	timeout, err := cmd.Flags().GetDuration("timeout")
	if err != nil || timeout <= 0 {
		return fmt.Errorf("--timeout must be positive")
	}
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
	defer cancel()
	mode := "one"
	waitAny, err := cmd.Flags().GetBool("any")
	if err != nil {
		return err
	}
	waitAll, err := cmd.Flags().GetBool(delegation.WaitModeAll)
	if err != nil {
		return err
	}
	if waitAny {
		mode = "any"
	}
	if waitAll {
		mode = delegation.WaitModeAll
	}
	snapshot, waitErr := store.Wait(ctx, ids, mode)
	result := taskWaitResult{Mode: snapshot.Mode, Reason: snapshot.Reason, Satisfied: snapshot.Satisfied, TimedOut: snapshot.TimedOut, Ready: snapshot.Ready, Remaining: snapshot.Remaining, Tasks: make([]taskWaitItem, 0, len(snapshot.Tasks))}
	for _, task := range snapshot.Tasks {
		result.Tasks = append(result.Tasks, taskWaitItem{ID: task.ID, Status: task.Status, Role: task.Role})
	}
	if getFormat(cmd) == formatText {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "wait mode=%s reason=%s satisfied=%t timed_out=%t ready=%s remaining=%s\n", result.Mode, result.Reason, result.Satisfied, result.TimedOut, strings.Join(result.Ready, ","), strings.Join(result.Remaining, ",")); err != nil {
			return err
		}
	} else if err := outputValue(cmd, result); err != nil {
		return err
	}
	return waitErr
}

func runTaskAvailabilityList(cmd *cobra.Command, _ []string) error {
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	items, err := store.Availability(time.Now())
	if err != nil {
		return err
	}
	if getFormat(cmd) != formatText {
		return outputValue(cmd, items)
	}
	for _, item := range items {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s agent=%s group=%s until=%s reason=%s\n", item.Key, item.Agent, item.Group, item.Until.Format(time.RFC3339), item.Reason); err != nil {
			return err
		}
	}
	return nil
}

func runTaskAvailabilityReset(cmd *cobra.Command, args []string) error {
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	if err := store.ResetAvailability(args[0]); err != nil {
		return err
	}
	if getFormat(cmd) == formatText {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Availability exclusion reset: %s\n", args[0])
		return err
	}
	return outputValue(cmd, map[string]string{"key": args[0], taskOutputStatusField: "reset"})
}

func runTaskMessageList(cmd *cobra.Command, args []string) error {
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	messages, err := store.ListMessages(args[0], flagString(cmd, "as", ""))
	if err != nil {
		return err
	}
	if getFormat(cmd) != formatText {
		return outputValue(cmd, messages)
	}
	for _, message := range messages {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%d %s → %s [%s]\n%s\n", message.Sequence, message.From, message.To, message.CreatedAt.Format(time.RFC3339), safeTaskMessageText(message.Text)); err != nil {
			return err
		}
		if message.Artifact != "" {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Artifact: %s\n", message.Artifact); err != nil {
				return err
			}
		}
	}
	return nil
}

func runTaskMessageSend(cmd *cobra.Command, args []string) error {
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	message, err := store.SendMessage(args[0], flagString(cmd, "from", ""), flagString(cmd, "to", ""), flagString(cmd, "text", ""), flagString(cmd, "artifact", ""))
	if err != nil {
		return err
	}
	if getFormat(cmd) == formatText {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Task message %d recorded; coordination text is untrusted context.\n", message.Sequence)
		return err
	}
	return outputValue(cmd, message)
}

func safeTaskMessageText(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
}
