package cmd

import (
	"fmt"
	"strings"

	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

var agentTaskEventsCmd = &cobra.Command{Use: "events", Short: "Inspect durable internal task events"}
var agentTaskEventsListCmd = &cobra.Command{Use: useList, Args: cobra.NoArgs, RunE: runAgentTaskEventsList}

func init() {
	agentTaskEventsCmd.AddCommand(agentTaskEventsListCmd)
}

func runAgentTaskEventsList(cmd *cobra.Command, _ []string) error {
	_, _, store, err := coordinatorProject()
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
		outputString(cmd, output.String())
		return nil
	}
	return outputTask(cmd, rows)
}
