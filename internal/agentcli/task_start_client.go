//go:build unix

package agentcli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/segmentio/ksuid"
	"github.com/spf13/cobra"
)

// NewTaskStartCommand submits an ACP task to the project-local sdtagent broker.
func NewTaskStartCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   startCommandName,
		Short: "Start a bounded delegated ACP task",
		Args:  cobra.NoArgs,
		RunE:  runTaskStart,
	}
	flags := command.Flags()
	flags.String("role", "", "Existing SDT role for the task")
	flags.String("brief", "", "Task objective and acceptance criteria")
	flags.StringSlice("capability", nil, "Indispensable capability (repeatable)")
	flags.String("worktree", "", "Use an existing dedicated task worktree")
	flags.String("commit", "HEAD", "Identified source commit")
	flags.StringSlice("include", nil, "Explicit project-relative dirty file to include (repeatable)")
	flags.StringSlice("reference", nil, "Project-relative reference file copied into the stable task workspace (repeatable)")
	flags.String("review-target", "", "Project-relative file to review against a stable content revision")
	flags.String("author-model", "", "Caller-declared model identity that authored the review target")
	flags.String("id", "", "Task id (generated when omitted)")
	flags.String("request-id", "", "Stable IPC request id (generated when omitted)")
	flags.String("plan", "", "Project-relative plan reference to link")
	flags.String("phase", "", "Plan phase or checklist id; omit to link the entire plan")
	return command
}

func runTaskStart(cmd *cobra.Command, _ []string) error {
	root, err := projectconfig.FindRoot("")
	if err != nil {
		return fmt.Errorf("task start requires a valid project .sdt.yaml: %w", err)
	}
	store := delegation.NewOrchestrationStore(root)
	if _, err := EnsureTaskBroker(root, store); err != nil {
		return err
	}
	taskID := strings.TrimSpace(flagString(cmd, "id", ""))
	if taskID == "" {
		taskID = ksuid.New().String()
	}
	requestID := strings.TrimSpace(flagString(cmd, "request-id", ""))
	if requestID == "" {
		requestID = ksuid.New().String()
	}
	capabilities, err := cmd.Flags().GetStringSlice("capability")
	if err != nil {
		return err
	}
	include, err := cmd.Flags().GetStringSlice("include")
	if err != nil {
		return err
	}
	references, err := cmd.Flags().GetStringSlice("reference")
	if err != nil {
		return err
	}
	request := taskStartRequest{
		RequestID:    requestID,
		TaskID:       taskID,
		Role:         strings.TrimSpace(flagString(cmd, "role", "")),
		Brief:        strings.TrimSpace(flagString(cmd, "brief", "")),
		Capabilities: capabilities,
		Commit:       flagString(cmd, "commit", "HEAD"),
		Worktree:     flagString(cmd, "worktree", ""),
		Include:      include,
		References:   references,
		ReviewTarget: flagString(cmd, "review-target", ""),
		AuthorModel:  flagString(cmd, "author-model", ""),
		Plan:         flagString(cmd, "plan", ""),
		Phase:        flagString(cmd, "phase", ""),
	}
	var receipt delegation.RequestReceipt
	if err := agentipc.PostJSON(cmd.Context(), root, "/v1/tasks/start", request, &receipt); err != nil {
		return err
	}
	var result taskStartResult
	if err := json.Unmarshal(receipt.Result, &result); err != nil {
		return fmt.Errorf("decode task start receipt: %w", err)
	}
	if getFormat(cmd) == formatText {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "task %s %s role=%s workspace=%s request=%s\n", result.ID, result.Status, result.Role, result.Workspace, receipt.RequestID)
		return err
	}
	return outputValue(cmd, struct {
		RequestID string `json:"request_id" yaml:"request_id"`
		taskStartResult
	}{RequestID: receipt.RequestID, taskStartResult: result})
}
