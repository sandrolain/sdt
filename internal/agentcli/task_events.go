//go:build unix

package agentcli

import (
	"fmt"
	"strings"

	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

// NewTaskEventsCommand builds the durable internal-task event reader.
func NewTaskEventsCommand() *cobra.Command {
	events := &cobra.Command{Use: "events", Short: "Inspect durable internal task events"}
	events.AddCommand(&cobra.Command{Use: taskListCommandName, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return runTaskEventsList(cmd)
	}})
	return events
}

func runTaskEventsList(cmd *cobra.Command) error {
	store, _, err := taskStore(false)
	if err != nil {
		return err
	}
	events, err := store.CoordinatorEvents()
	if err != nil {
		return err
	}
	rows := make([]delegation.CoordinatorEvent, 0, len(events))
	for _, event := range events {
		if event.Kind == delegation.CoordinatorEventInternalTask {
			rows = append(rows, event)
		}
	}
	if getFormat(cmd) == formatText {
		var output strings.Builder
		for _, event := range rows {
			fmt.Fprintf(&output, "%s %s producer=%s target=%s role=%s", event.ID, event.Status, event.Producer, event.WorkID, event.TargetRole)
			if event.TaskID != "" {
				fmt.Fprintf(&output, " task=%s", event.TaskID)
			}
			if event.LastError != "" {
				fmt.Fprintf(&output, " reason=%q", event.LastError)
			}
			output.WriteByte('\n')
		}
		_, err := fmt.Fprint(cmd.OutOrStdout(), output.String())
		return err
	}
	return outputValue(cmd, rows)
}
