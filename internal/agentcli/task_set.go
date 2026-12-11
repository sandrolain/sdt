//go:build unix

package agentcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/segmentio/ksuid"
	"github.com/spf13/cobra"
)

const planSnapshotTodoStatus = "todo"

const (
	maxPlanSnapshotInputBytes int64 = 96 << 20
	// An imported task set base64-encodes snapshot file contents and adds the
	// task-set envelope. Keep enough room for the full bounded snapshot.
	maxTaskSetInputBytes int64 = ((maxPlanSnapshotInputBytes + 2) / 3 * 4) + (1 << 20)
)

func NewTaskSetCommand() *cobra.Command {
	command := &cobra.Command{Use: "set", Short: "Approve and inspect bounded task sets"}
	importCommand := &cobra.Command{Use: "import", Short: "Build an unapproved task set from a frozen SDT plan snapshot", Args: cobra.NoArgs, RunE: runTaskSetImport}
	importCommand.Flags().String("file", "", "Project-relative plan snapshot JSON or YAML")
	importCommand.Flags().String("role", "", "Role assigned to each imported plan item")
	importCommand.Flags().StringSlice("capability", nil, "Required capability added to each imported task (repeatable)")
	importCommand.Flags().Int("max-parallel", 0, "Maximum concurrent tasks in the imported set")
	importCommand.Flags().Int("max-attempts", 0, "Maximum attempts per imported task")
	importCommand.Flags().String("max-duration", "", "Maximum duration per imported task (for example 30m)")
	for _, name := range []string{"file", "role", "max-parallel", "max-attempts", "max-duration"} {
		if err := importCommand.MarkFlagRequired(name); err != nil {
			panic(err)
		}
	}
	approve := &cobra.Command{Use: "approve", Short: "Approve a task set and make its revision active", Args: cobra.NoArgs, RunE: runTaskSetApprove}
	approve.Flags().String("file", "", "Project-relative JSON or YAML task-set input")
	approve.Flags().String("request-id", "", "Stable IPC request id (generated when omitted)")
	show := &cobra.Command{Use: "show [revision]", Short: "Show the active or a retained approved task-set revision", Args: cobra.MaximumNArgs(1), RunE: runTaskSetShow}
	command.AddCommand(importCommand, approve, show)
	return command
}

func runTaskSetImport(cmd *cobra.Command, _ []string) error {
	root, err := projectconfig.FindRoot("")
	if err != nil {
		return fmt.Errorf("task-set import requires a valid project .sdt.yaml: %w", err)
	}
	path := strings.TrimSpace(flagString(cmd, "file", ""))
	data, err := readProjectPlanSnapshotFile(root, path)
	if err != nil {
		return err
	}
	var snapshot agentconfig.PlanSnapshot
	if json.Valid(data) {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&snapshot); err != nil {
			return fmt.Errorf("decode plan snapshot: %w", err)
		}
		var trailing any
		if err := decoder.Decode(&trailing); err == nil {
			return fmt.Errorf("plan snapshot must contain exactly one document")
		} else if !errors.Is(err, io.EOF) {
			return fmt.Errorf("decode trailing plan snapshot: %w", err)
		}
	} else {
		decoder := yaml.NewDecoder(bytes.NewReader(data), yaml.DisallowUnknownField())
		if err := decoder.Decode(&snapshot); err != nil {
			return fmt.Errorf("decode plan snapshot: %w", err)
		}
		var trailing any
		if err := decoder.Decode(&trailing); err == nil {
			return fmt.Errorf("plan snapshot must contain exactly one document")
		} else if !errors.Is(err, io.EOF) {
			return fmt.Errorf("decode trailing plan snapshot: %w", err)
		}
	}
	if err := agentconfig.ValidatePlanSnapshot(snapshot); err != nil {
		return err
	}
	capabilities, err := cmd.Flags().GetStringSlice("capability")
	if err != nil {
		return err
	}
	set, err := taskSetFromPlanSnapshot(snapshot, flagString(cmd, "role", ""), capabilities, agentconfig.TaskSetLimits{
		MaxParallel: flagInt(cmd, "max-parallel", 0),
		MaxAttempts: flagInt(cmd, "max-attempts", 0),
		MaxDuration: strings.TrimSpace(flagString(cmd, "max-duration", "")),
	})
	if err != nil {
		return err
	}
	return outputValue(cmd, set)
}

func taskSetFromPlanSnapshot(snapshot agentconfig.PlanSnapshot, role string, capabilities []string, limits agentconfig.TaskSetLimits) (agentconfig.TaskSet, error) {
	set := agentconfig.TaskSet{
		SchemaVersion: agentconfig.TaskSetSchemaVersion,
		Limits:        limits,
		Source:        &agentconfig.TaskSetSource{Project: snapshot.Source.Project, Group: snapshot.Source.Group, Plan: snapshot.Source.Plan, Revision: snapshot.Source.Revision},
		AgentContext:  append(append([]agentconfig.PlanSnapshotFile(nil), snapshot.Files...), snapshot.GuidanceFiles...),
	}
	role = strings.TrimSpace(role)
	for _, item := range snapshot.Items {
		if item.Status != planSnapshotTodoStatus {
			continue
		}
		set.Tasks = append(set.Tasks, agentconfig.TaskSetTask{
			ID: item.ID, Role: role, Brief: item.Text, Capabilities: append([]string(nil), capabilities...),
		})
	}
	normalized, err := agentconfig.NormalizeTaskSet(set)
	if err != nil {
		return agentconfig.TaskSet{}, err
	}
	return normalized, nil
}

type taskSetApproveRequest struct {
	RequestID string              `json:"request_id"`
	TaskSet   agentconfig.TaskSet `json:"task_set"`
}

type taskSetApproveResult struct {
	ActiveRevision uint64 `json:"active_revision"`
	Revision       uint64 `json:"revision"`
	Digest         string `json:"digest"`
	ConfigDigest   string `json:"config_digest"`
	ApprovedAt     string `json:"approved_at"`
	TaskCount      int    `json:"task_count"`
}

func runTaskSetApprove(cmd *cobra.Command, _ []string) error {
	root, err := projectconfig.FindRoot("")
	if err != nil {
		return fmt.Errorf("task set approval requires a valid project .sdt.yaml: %w", err)
	}
	path := strings.TrimSpace(flagString(cmd, "file", ""))
	if path == "" {
		return fmt.Errorf("--file is required")
	}
	data, err := readProjectTaskSetFile(root, path)
	if err != nil {
		return err
	}
	input, err := decodeTaskSetInput(data)
	if err != nil {
		return err
	}
	if _, err := agentconfig.NormalizeTaskSet(input); err != nil {
		return err
	}
	store := delegation.NewOrchestrationStore(root)
	if _, err := EnsureTaskBroker(root, store); err != nil {
		return err
	}
	requestID := strings.TrimSpace(flagString(cmd, "request-id", ""))
	if requestID == "" {
		requestID = ksuid.New().String()
	}
	var receipt delegation.RequestReceipt
	if err := agentipc.PostJSON(cmd.Context(), root, "/v1/task-sets/approve", taskSetApproveRequest{RequestID: requestID, TaskSet: input}, &receipt); err != nil {
		return err
	}
	var result taskSetApproveResult
	if err := json.Unmarshal(receipt.Result, &result); err != nil {
		return fmt.Errorf("decode task-set approval receipt: %w", err)
	}
	if getFormat(cmd) == formatText {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "task set revision %d approved (%d tasks, digest %s)\n", result.Revision, result.TaskCount, result.Digest)
		return err
	}
	return outputValue(cmd, struct {
		RequestID string `json:"request_id"`
		taskSetApproveResult
	}{RequestID: receipt.RequestID, taskSetApproveResult: result})
}

func decodeTaskSetInput(data []byte) (agentconfig.TaskSet, error) {
	var input agentconfig.TaskSet
	if json.Valid(data) {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			return agentconfig.TaskSet{}, fmt.Errorf("decode task-set input: %w", err)
		}
		var trailing any
		if err := decoder.Decode(&trailing); err == nil {
			return agentconfig.TaskSet{}, fmt.Errorf("task-set input must contain exactly one document")
		} else if !errors.Is(err, io.EOF) {
			return agentconfig.TaskSet{}, fmt.Errorf("decode trailing task-set input: %w", err)
		}
		return input, nil
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data), yaml.DisallowUnknownField())
	if err := decoder.Decode(&input); err != nil {
		return agentconfig.TaskSet{}, fmt.Errorf("decode task-set input: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err == nil {
		return agentconfig.TaskSet{}, fmt.Errorf("task-set input must contain exactly one document")
	} else if !errors.Is(err, io.EOF) {
		return agentconfig.TaskSet{}, fmt.Errorf("decode trailing task-set input: %w", err)
	}
	return input, nil
}

func (api taskAPI) handleTaskSetApprove(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var request taskSetApproveRequest
	if err := decodeIPCRequestLimit(w, r, &request, maxTaskSetInputBytes); err != nil {
		http.Error(w, "invalid task-set approval request", http.StatusBadRequest)
		return
	}
	normalized, err := agentconfig.NormalizeTaskSet(request.TaskSet)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	request.TaskSet = normalized
	var receipt delegation.RequestReceipt
	err = api.store.WithRequestLock(request.RequestID, func() error {
		payload, err := json.Marshal(request.TaskSet)
		if err != nil {
			return err
		}
		current, _, err := api.store.BeginRequest(request.RequestID, "task-set.approve", payload)
		if err != nil {
			return err
		}
		if current.Status == delegation.RequestComplete {
			receipt = current
			return nil
		}
		activeConfig, err := api.store.ReadActiveConfig()
		if err != nil {
			return fmt.Errorf("reload the project agent configuration before approving a task set: %w", err)
		}
		approved, err := api.store.ApproveTaskSet(request.TaskSet, activeConfig.Digest)
		if err != nil {
			return err
		}
		active, err := api.store.ReadActiveTaskSet()
		if err != nil {
			return err
		}
		result, err := json.Marshal(taskSetApproveResult{ActiveRevision: active.Revision, Revision: approved.Revision, Digest: approved.Digest, ConfigDigest: approved.ConfigDigest, ApprovedAt: approved.ApprovedAt.Format("2006-01-02T15:04:05.999999999Z07:00"), TaskCount: len(approved.TaskSet.Tasks)})
		if err != nil {
			return err
		}
		receipt, err = api.store.CompleteRequest(request.RequestID, result)
		return err
	})
	if err != nil {
		http.Error(w, err.Error(), taskSetApproveHTTPStatus(err))
		return
	}
	writeBrokerIPCJSON(w, receipt)
}

func runTaskSetShow(cmd *cobra.Command, args []string) error {
	root, err := projectconfig.FindRoot("")
	if err != nil {
		return fmt.Errorf("task set inspection requires a valid project .sdt.yaml: %w", err)
	}
	store := delegation.NewOrchestrationStore(root)
	var approved delegation.ApprovedTaskSet
	if len(args) == 0 {
		active, err := store.ReadActiveTaskSet()
		if err != nil {
			return err
		}
		approved, err = store.ReadTaskSet(active.Revision)
		if err != nil {
			return err
		}
	} else {
		revision, err := strconv.ParseUint(args[0], 10, 64)
		if err != nil {
			return fmt.Errorf("invalid task-set revision %q", args[0])
		}
		approved, err = store.ReadTaskSet(revision)
		if err != nil {
			return err
		}
	}
	if getFormat(cmd) == formatText {
		active, activeErr := store.ReadActiveTaskSet()
		activeRevision := uint64(0)
		if activeErr != nil && !os.IsNotExist(activeErr) {
			return activeErr
		}
		if activeErr == nil {
			activeRevision = active.Revision
		}
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "task set revision %d (active=%t, tasks=%d, digest=%s)\n", approved.Revision, approved.Revision == activeRevision, len(approved.TaskSet.Tasks), approved.Digest)
		return err
	}
	return outputValue(cmd, approved)
}

func readProjectTaskSetFile(root, path string) ([]byte, error) {
	return readConfinedProjectFile(root, path, "task-set", maxTaskSetInputBytes)
}

func readProjectPlanSnapshotFile(root, path string) ([]byte, error) {
	return readConfinedProjectFile(root, path, "plan snapshot", maxPlanSnapshotInputBytes)
}

func readConfinedProjectFile(root, path, kind string, maxSize int64) ([]byte, error) {
	if filepath.IsAbs(path) {
		return nil, fmt.Errorf("%s input path must be project-relative", kind)
	}
	clean := filepath.Clean(path)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("%s input path must stay inside the project", kind)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(root, clean))
	if err != nil {
		return nil, fmt.Errorf("resolve %s input: %w", kind, err)
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("%s input path resolves outside the project", kind)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxSize {
		return nil, fmt.Errorf("%s input must be a regular file no larger than %d bytes", kind, maxSize)
	}
	return os.ReadFile(resolved) //#nosec G304 -- resolved path is confined to the project root
}

func taskSetApproveHTTPStatus(err error) int {
	switch {
	case errors.Is(err, delegation.ErrInvalidRequest):
		return http.StatusBadRequest
	case errors.Is(err, delegation.ErrRequestConflict):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}
