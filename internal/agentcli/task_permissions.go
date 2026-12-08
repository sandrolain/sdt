//go:build unix

package agentcli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/spf13/cobra"
)

type permissionBatchInput struct {
	Decisions []delegation.PermissionBatchDecision `json:"decisions" yaml:"decisions"`
}

func NewTaskPermissionsCommand() *cobra.Command {
	permissions := &cobra.Command{Use: "permissions", Short: "Inspect or resolve ACP permission requests"}
	list := &cobra.Command{Use: "list <task-id>", Args: cobra.ExactArgs(1), RunE: runTaskPermissionList}
	list.Flags().String("source", "", "Filter decision source, including principal or user")
	list.Flags().String("outcome", "", "Filter disposition, such as pending, resolved or stale")
	list.Flags().Bool("escalated", false, "Show only requests carrying an escalation reason")
	resolve := &cobra.Command{Use: "resolve <task-id> <request-id>", Args: cobra.ExactArgs(2), RunE: runTaskPermissionResolve}
	resolve.Flags().String("option", "", "Exact offered permission option id")
	addPermissionAuthorityFlags(resolve)
	resolveBatch := &cobra.Command{
		Use:   "resolve-batch <task-id>",
		Short: "Resolve independent permission requests with exact per-request choices",
		Args:  cobra.ExactArgs(1),
		RunE:  runTaskPermissionResolveBatch,
	}
	resolveBatch.Flags().String("decisions", "", "JSON or YAML containing a decisions list")
	resolveBatch.Flags().String("decisions-file", "", "File containing JSON or YAML decisions")
	addPermissionAuthorityFlags(resolveBatch)
	permissions.AddCommand(list, resolve, resolveBatch)
	return permissions
}

func addPermissionAuthorityFlags(command *cobra.Command) {
	command.Flags().String("rationale", "", "Rationale recorded with the decision")
	command.Flags().String("source", delegation.PermissionSourcePrincipal, "Decision source: principal or user")
	command.Flags().String("mandate", "", "Existing mandate reference required for a principal decision")
}

func runTaskPermissionList(cmd *cobra.Command, args []string) error {
	store, err := taskStateStore()
	if err != nil {
		return err
	}
	task, err := store.Read(args[0])
	if err != nil {
		return err
	}
	source := flagString(cmd, "source", "")
	outcome := flagString(cmd, "outcome", "")
	escalated, err := cmd.Flags().GetBool("escalated")
	if err != nil {
		return err
	}
	rows := make([]delegation.PermissionRecord, 0, len(task.Permissions))
	for _, record := range task.Permissions {
		if (source != "" && record.Source != source) || (outcome != "" && record.Disposition != outcome) || (escalated && record.Escalation == "") {
			continue
		}
		rows = append(rows, record)
	}
	if getFormat(cmd) != formatText {
		return outputValue(cmd, rows)
	}
	for _, record := range rows {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s %s/%s/%s source=%s", record.RequestID, record.Disposition, record.Capability, record.Operation, record.Scope, record.Source); err != nil {
			return err
		}
		if record.Escalation != "" {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), " escalation=%q", record.Escalation); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(cmd.OutOrStdout()); err != nil {
			return err
		}
	}
	return nil
}

func runTaskPermissionResolve(cmd *cobra.Command, args []string) error {
	if err := validatePermissionAuthority(flagString(cmd, "source", ""), flagString(cmd, "rationale", ""), flagString(cmd, "mandate", "")); err != nil {
		return err
	}
	store, root, err := taskStore(false)
	if err != nil {
		return err
	}
	task, err := store.Read(args[0])
	if err != nil {
		return err
	}
	request, err := pendingPermission(task.Permissions, args[1])
	if err != nil {
		return err
	}
	version, err := currentPermissionPolicyVersion(root)
	if err != nil {
		return err
	}
	if err := store.ResolvePermissionWithPolicy(args[0], request.AttemptID, request.RequestID,
		flagString(cmd, "option", ""), flagString(cmd, "source", ""), flagString(cmd, "rationale", ""), version,
		"explicit sdtagent CLI decision", flagString(cmd, "mandate", "")); err != nil {
		return err
	}
	return outputPermissionResolution(cmd, args[0], []string{args[1]})
}

func runTaskPermissionResolveBatch(cmd *cobra.Command, args []string) error {
	if err := validatePermissionAuthority(flagString(cmd, "source", ""), flagString(cmd, "rationale", ""), flagString(cmd, "mandate", "")); err != nil {
		return err
	}
	input, err := decodePermissionBatch(cmd)
	if err != nil {
		return err
	}
	store, root, err := taskStore(false)
	if err != nil {
		return err
	}
	task, err := store.Read(args[0])
	if err != nil {
		return err
	}
	if len(task.Attempts) == 0 {
		return fmt.Errorf("task %q has no attempt with pending permissions", args[0])
	}
	version, err := currentPermissionPolicyVersion(root)
	if err != nil {
		return err
	}
	if err := store.ResolvePermissionBatchWithPolicy(args[0], task.Attempts[len(task.Attempts)-1].ID, input.Decisions,
		flagString(cmd, "source", ""), flagString(cmd, "rationale", ""), version,
		"explicit sdtagent CLI batch decision", flagString(cmd, "mandate", "")); err != nil {
		return err
	}
	ids := make([]string, 0, len(input.Decisions))
	for _, decision := range input.Decisions {
		ids = append(ids, decision.RequestID)
	}
	return outputPermissionResolution(cmd, args[0], ids)
}

func decodePermissionBatch(cmd *cobra.Command) (permissionBatchInput, error) {
	raw := flagString(cmd, "decisions", "")
	path := flagString(cmd, "decisions-file", "")
	if raw != "" && path != "" {
		return permissionBatchInput{}, fmt.Errorf("use either --decisions or --decisions-file")
	}
	if path != "" {
		data, err := os.ReadFile(path) // #nosec G304 -- this path is an explicit CLI input selected by the user
		if err != nil {
			return permissionBatchInput{}, err
		}
		raw = string(data)
	}
	if strings.TrimSpace(raw) == "" {
		return permissionBatchInput{}, fmt.Errorf("permission batch input is required via --decisions or --decisions-file")
	}
	var input permissionBatchInput
	if err := yaml.Unmarshal([]byte(raw), &input); err != nil {
		return permissionBatchInput{}, fmt.Errorf("decode permission batch input: %w", err)
	}
	if len(input.Decisions) == 0 {
		return permissionBatchInput{}, fmt.Errorf("permission batch input must contain at least one decision")
	}
	return input, nil
}

func validatePermissionAuthority(source, rationale, mandate string) error {
	if source != delegation.PermissionSourcePrincipal && source != delegation.PermissionUser {
		return fmt.Errorf("--source must be principal or user")
	}
	if strings.TrimSpace(rationale) == "" {
		return fmt.Errorf("--rationale must explain the decision")
	}
	if source == delegation.PermissionSourcePrincipal && strings.TrimSpace(mandate) == "" {
		return fmt.Errorf("--mandate must reference the existing authority; otherwise ask the user")
	}
	return nil
}

func pendingPermission(records []delegation.PermissionRecord, requestID string) (delegation.PermissionRecord, error) {
	for _, record := range records {
		if record.RequestID == requestID && record.Disposition == delegation.PermissionPending {
			return record, nil
		}
	}
	return delegation.PermissionRecord{}, fmt.Errorf("permission request %s is not pending", requestID)
}

func currentPermissionPolicyVersion(root string) (string, error) {
	var cfg struct {
		Delegation agentconfig.DelegationConfig `yaml:"delegation"`
	}
	if err := projectconfig.Load(root, &cfg); err != nil {
		return "", err
	}
	data, err := json.Marshal(cfg.Delegation.PermissionPolicy)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

func outputPermissionResolution(cmd *cobra.Command, taskID string, requestIDs []string) error {
	task, err := func() (delegation.Task, error) {
		store, _, err := taskStore(false)
		if err != nil {
			return delegation.Task{}, err
		}
		return store.Read(taskID)
	}()
	if err != nil {
		return err
	}
	if getFormat(cmd) == formatText {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Recorded %d permission decision(s); the worker reconciles durable state even if wake notification is unavailable.\n", len(requestIDs))
		return err
	}
	return outputValue(cmd, map[string]any{taskOutputIDField: taskID, taskOutputStatusField: task.Status, "resolved_request_ids": requestIDs})
}
