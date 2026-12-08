//go:build unix

package agentcli

import (
	"encoding/json"
	"fmt"

	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/segmentio/ksuid"
	"github.com/spf13/cobra"
)

func NewTaskCancelCommand() *cobra.Command {
	command := &cobra.Command{Use: "cancel <task-id>", Short: "Cancel a delegated ACP task", Args: cobra.ExactArgs(1), RunE: runTaskCancel}
	command.Flags().String("request-id", "", "Stable IPC request id (generated when omitted)")
	return command
}

func runTaskCancel(cmd *cobra.Command, args []string) error {
	root, err := projectconfig.FindRoot("")
	if err != nil {
		return fmt.Errorf("task cancellation requires a valid project .sdt.yaml: %w", err)
	}
	store := delegation.NewOrchestrationStore(root)
	if _, err := EnsureTaskBroker(root, store); err != nil {
		return err
	}
	requestID := flagString(cmd, "request-id", "")
	if requestID == "" {
		requestID = ksuid.New().String()
	}
	payload := struct {
		RequestID string `json:"request_id"`
		TaskID    string `json:"task_id"`
	}{RequestID: requestID, TaskID: args[0]}
	var receipt delegation.RequestReceipt
	if err := agentipc.PostJSON(cmd.Context(), root, "/v1/requests/cancel", payload, &receipt); err != nil {
		return err
	}
	var result struct {
		TaskID string                `json:"task_id"`
		Status delegation.TaskStatus `json:"status"`
	}
	if err := json.Unmarshal(receipt.Result, &result); err != nil {
		return fmt.Errorf("decode task cancellation receipt: %w", err)
	}
	if getFormat(cmd) == formatText {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "task %s %s request=%s\n", result.TaskID, result.Status, receipt.RequestID)
		return err
	}
	return outputValue(cmd, struct {
		RequestID string                `json:"request_id" yaml:"request_id"`
		TaskID    string                `json:"task_id" yaml:"task_id"`
		Status    delegation.TaskStatus `json:"status" yaml:"status"`
	}{RequestID: receipt.RequestID, TaskID: result.TaskID, Status: result.Status})
}
