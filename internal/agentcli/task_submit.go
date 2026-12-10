//go:build unix

package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/agentroles"
	"github.com/sandrolain/sdt/internal/delegation"
)

type taskStartRequest struct {
	RequestID         string                                 `json:"request_id"`
	TaskID            string                                 `json:"task_id"`
	Role              string                                 `json:"role"`
	Brief             string                                 `json:"brief"`
	Capabilities      []string                               `json:"capabilities,omitempty"`
	Commit            string                                 `json:"commit,omitempty"`
	Worktree          string                                 `json:"worktree,omitempty"`
	Include           []string                               `json:"include,omitempty"`
	References        []string                               `json:"references,omitempty"`
	ReviewTarget      string                                 `json:"review_target,omitempty"`
	AuthorModel       string                                 `json:"author_model,omitempty"`
	Plan              string                                 `json:"plan,omitempty"`
	Phase             string                                 `json:"phase,omitempty"`
	TaskSetRevision   uint64                                 `json:"-"`
	TaskSetDigest     string                                 `json:"-"`
	TaskSetTaskID     string                                 `json:"-"`
	TaskSetTaskDigest string                                 `json:"-"`
	TaskSetLimits     *agentconfig.TaskSetLimits             `json:"-"`
	TaskSetPolicy     []agentconfig.DelegationPermissionRule `json:"-"`
}

var errInvalidTaskStart = errors.New("invalid task start request")

type taskStartResult struct {
	ID        string                     `json:"id"`
	Status    delegation.TaskStatus      `json:"status"`
	Role      string                     `json:"role"`
	Deadline  time.Time                  `json:"deadline"`
	Workspace string                     `json:"workspace"`
	Plan      string                     `json:"plan,omitempty"`
	Phase     string                     `json:"phase,omitempty"`
	Worker    delegation.ProcessIdentity `json:"worker"`
}

func (api taskAPI) handleTaskStart(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var request taskStartRequest
	if err := decodeIPCRequest(w, r, &request); err != nil {
		http.Error(w, "invalid task start request", http.StatusBadRequest)
		return
	}
	request.TaskID = strings.TrimSpace(request.TaskID)
	request.Role = strings.TrimSpace(request.Role)
	request.Brief = strings.TrimSpace(request.Brief)
	var err error
	request.Plan, err = validateOpaquePlanReference(request.Plan, request.Phase)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	receipt, err := api.acceptTaskStart(r.Context(), request)
	if err != nil {
		http.Error(w, err.Error(), taskStartHTTPStatus(err))
		return
	}
	writeBrokerIPCJSON(w, receipt)
}

func (api taskAPI) acceptTaskStart(ctx context.Context, request taskStartRequest) (delegation.RequestReceipt, error) {
	var receipt delegation.RequestReceipt
	err := api.store.WithRequestLock(request.RequestID, func() error {
		var err error
		receipt, err = api.applyTaskStartRequest(ctx, request)
		return err
	})
	return receipt, err
}

func (api taskAPI) applyTaskStartRequest(ctx context.Context, request taskStartRequest) (delegation.RequestReceipt, error) {
	payload, err := taskStartPayload(request)
	if err != nil {
		return delegation.RequestReceipt{}, err
	}
	current, existing, err := api.store.BeginRequest(request.RequestID, "task.start", payload)
	if err != nil || current.Status == delegation.RequestComplete {
		return current, err
	}
	if existing {
		result, err := existingTaskStartResult(api.store, request)
		if err == nil {
			return completeTaskStartRequest(api.store, request.RequestID, result)
		}
		if !errors.Is(err, delegation.ErrTaskNotFound) {
			return delegation.RequestReceipt{}, err
		}
	}
	result, err := startTask(ctx, api.root, api.store, request)
	if err != nil {
		return delegation.RequestReceipt{}, err
	}
	return completeTaskStartRequest(api.store, request.RequestID, result)
}

func completeTaskStartRequest(store *delegation.Store, requestID string, result taskStartResult) (delegation.RequestReceipt, error) {
	data, err := json.Marshal(result)
	if err != nil {
		return delegation.RequestReceipt{}, err
	}
	return store.CompleteRequest(requestID, data)
}

func taskStartHTTPStatus(err error) int {
	switch {
	case errors.Is(err, errInvalidTaskStart), errors.Is(err, delegation.ErrInvalidRequest):
		return http.StatusBadRequest
	case errors.Is(err, delegation.ErrRequestConflict):
		return http.StatusConflict
	case errors.Is(err, delegation.ErrTaskNotFound):
		return http.StatusNotFound
	default:
		return http.StatusInternalServerError
	}
}

func taskStartPayload(request taskStartRequest) ([]byte, error) {
	return json.Marshal(struct {
		TaskID       string   `json:"task_id"`
		Role         string   `json:"role"`
		Brief        string   `json:"brief"`
		Capabilities []string `json:"capabilities,omitempty"`
		Commit       string   `json:"commit,omitempty"`
		Worktree     string   `json:"worktree,omitempty"`
		Include      []string `json:"include,omitempty"`
		References   []string `json:"references,omitempty"`
		ReviewTarget string   `json:"review_target,omitempty"`
		AuthorModel  string   `json:"author_model,omitempty"`
		Plan         string   `json:"plan,omitempty"`
		Phase        string   `json:"phase,omitempty"`
	}{request.TaskID, request.Role, request.Brief, request.Capabilities, request.Commit, request.Worktree, request.Include, request.References, request.ReviewTarget, request.AuthorModel, request.Plan, request.Phase})
}

func startTask(ctx context.Context, root string, store *delegation.Store, request taskStartRequest) (taskStartResult, error) {
	request.Role = strings.TrimSpace(request.Role)
	request.Brief = strings.TrimSpace(request.Brief)
	request.TaskID = strings.TrimSpace(request.TaskID)
	if request.Role == "" || !agentroles.Contains(request.Role) || request.Brief == "" {
		return taskStartResult{}, fmt.Errorf("%w: role and brief are required; role must be a known SDT role", errInvalidTaskStart)
	}
	planReference, err := validateOpaquePlanReference(request.Plan, request.Phase)
	if err != nil {
		return taskStartResult{}, err
	}
	request.Plan = planReference
	active, err := store.ReadActiveConfig()
	if err != nil {
		return taskStartResult{}, fmt.Errorf("agent configuration is not active; reload it before starting tasks: %w", err)
	}
	var cfg struct {
		Delegation agentconfig.DelegationConfig `json:"delegation"`
	}
	if err := json.Unmarshal(active.Config, &cfg); err != nil {
		return taskStartResult{}, fmt.Errorf("decode active agent configuration: %w", err)
	}
	if err := agentconfig.ValidateDelegation(cfg.Delegation); err != nil {
		return taskStartResult{}, err
	}
	if err := applyTaskSetConfig(&cfg.Delegation, request); err != nil {
		return taskStartResult{}, err
	}
	candidate, err := selectTaskAgent(cfg.Delegation, request.Role, request.Capabilities)
	if err != nil {
		return taskStartResult{}, fmt.Errorf("%w: %v", errInvalidTaskStart, err)
	}
	for _, configured := range cfg.Delegation.Agents {
		if _, err := exec.LookPath(configured.Command[0]); err != nil {
			return taskStartResult{}, fmt.Errorf("configured agent executable %q is unavailable: %w", configured.Command[0], err)
		}
	}
	if request.Commit == "" {
		request.Commit = "HEAD"
	}
	workspace, err := delegation.CheckWorkspace(ctx, root, request.TaskID, request.Commit, request.Worktree)
	if err != nil {
		return taskStartResult{}, fmt.Errorf("%w: %v", errInvalidTaskStart, err)
	}
	if request.Worktree != "" && len(request.Include) != 0 {
		return taskStartResult{}, fmt.Errorf("%w: include requires a new task worktree", errInvalidTaskStart)
	}
	request.ReviewTarget, request.AuthorModel, request.References, err = prepareTaskReferenceInputs(root, request.References, request.ReviewTarget, request.AuthorModel)
	if err != nil {
		return taskStartResult{}, fmt.Errorf("%w: %v", errInvalidTaskStart, err)
	}
	duration, err := time.ParseDuration(cfg.Delegation.MaxDuration)
	if err != nil || duration <= 0 {
		return taskStartResult{}, fmt.Errorf("active delegation.max_duration must be positive")
	}
	configSnapshot, err := json.Marshal(cfg.Delegation)
	if err != nil {
		return taskStartResult{}, err
	}
	policySnapshot, err := json.Marshal(cfg.Delegation.PermissionPolicy)
	if err != nil {
		return taskStartResult{}, err
	}
	task := delegation.Task{ID: request.TaskID, Brief: request.Brief, TaskSetRevision: request.TaskSetRevision, TaskSetDigest: request.TaskSetDigest, TaskSetTaskID: request.TaskSetTaskID, TaskSetTaskDigest: request.TaskSetTaskDigest, Role: request.Role, RequiredCapabilities: request.Capabilities, Deadline: time.Now().Add(duration).UTC(), PlanReference: request.Plan, PlanPhase: request.Phase}
	if err := store.Create(task); err != nil {
		return taskStartResult{}, err
	}
	workspace, err = prepareOrAdoptWorkspace(ctx, root, request, workspace)
	if err != nil {
		_ = failTaskStart(store, request.TaskID, err) //nolint:errcheck
		return taskStartResult{}, err
	}
	if err := materializeTaskSetAgentContext(store, request, workspace.Path); err != nil {
		_ = failTaskStart(store, request.TaskID, err) //nolint:errcheck
		return taskStartResult{}, err
	}
	if err := store.RecordWorkspace(request.TaskID, root, workspace, request.Include, configSnapshot, policySnapshot); err != nil {
		_ = failTaskStart(store, request.TaskID, err) //nolint:errcheck
		return taskStartResult{}, err
	}
	references, review, err := materializeTaskInputs(store, root, workspace.Path, request)
	if err != nil {
		_ = failTaskStart(store, request.TaskID, err) //nolint:errcheck
		return taskStartResult{}, err
	}
	briefPath := filepath.Join(store.Root(), "tasks", request.TaskID, "artifacts", "brief.md")
	stableBrief := renderTaskStartBrief(request, workspace, candidate, references, review)
	if err := os.WriteFile(briefPath, []byte(stableBrief), 0o600); err != nil {
		_ = failTaskStart(store, request.TaskID, err) //nolint:errcheck
		return taskStartResult{}, err
	}
	if err := store.Update(request.TaskID, "brief_saved", "Stable task brief retained", func(task *delegation.Task) error {
		task.Artifacts = append(task.Artifacts, delegation.Artifact{Name: "brief", Path: briefPath})
		return nil
	}); err != nil {
		_ = failTaskStart(store, request.TaskID, err) //nolint:errcheck
		return taskStartResult{}, err
	}
	identity, err := launchACPTaskWorker(store, root, request.TaskID, workspace.Path, candidate.Name)
	if err != nil {
		_ = failTaskStart(store, request.TaskID, err) //nolint:errcheck
		return taskStartResult{}, err
	}
	return taskStartResult{ID: request.TaskID, Status: delegation.TaskQueued, Role: request.Role, Deadline: task.Deadline, Workspace: workspace.Path, Plan: request.Plan, Phase: request.Phase, Worker: identity}, nil
}

func materializeTaskSetAgentContext(store *delegation.Store, request taskStartRequest, workspace string) error {
	if request.TaskSetRevision == 0 {
		return nil
	}
	approved, err := store.ReadTaskSet(request.TaskSetRevision)
	if err != nil {
		return fmt.Errorf("read approved task-set context: %w", err)
	}
	if approved.Digest != request.TaskSetDigest {
		return fmt.Errorf("approved task-set context digest changed before dispatch")
	}
	files := approved.TaskSet.AgentContext
	if _, err := agentconfig.ValidateAgentContextFiles(files); err != nil {
		return err
	}
	root, err := filepath.Abs(workspace)
	if err != nil {
		return err
	}
	for _, file := range files {
		if err := writeAgentContextFile(root, file); err != nil {
			return fmt.Errorf("materialize agent context file %s: %w", file.Path, err)
		}
	}
	return nil
}

func writeAgentContextFile(root string, file agentconfig.PlanSnapshotFile) error {
	if _, err := agentconfig.ValidateAgentContextFiles([]agentconfig.PlanSnapshotFile{file}); err != nil {
		return err
	}
	parts := strings.Split(filepath.ToSlash(file.Path), "/")
	if len(parts) == 0 {
		return fmt.Errorf("invalid project-relative path")
	}
	directory := root
	for _, part := range parts[:len(parts)-1] {
		directory = filepath.Join(directory, part)
		info, err := os.Lstat(directory)
		if os.IsNotExist(err) {
			if err := os.Mkdir(directory, 0o700); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("parent path is not a regular directory")
		}
	}
	path := filepath.Join(directory, parts[len(parts)-1])
	info, err := os.Lstat(path)
	if err == nil && (info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular()) {
		return fmt.Errorf("target is not a regular file")
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.WriteFile(path, file.Content, 0o600)
}

func applyTaskSetConfig(config *agentconfig.DelegationConfig, request taskStartRequest) error {
	if request.TaskSetLimits == nil {
		return nil
	}
	if request.TaskSetLimits.MaxAttempts < config.MaxAttempts {
		config.MaxAttempts = request.TaskSetLimits.MaxAttempts
	}
	configuredDuration, err := time.ParseDuration(config.MaxDuration)
	if err != nil || configuredDuration <= 0 {
		return fmt.Errorf("active delegation.max_duration must be positive")
	}
	taskSetDuration, err := time.ParseDuration(request.TaskSetLimits.MaxDuration)
	if err != nil || taskSetDuration <= 0 {
		return fmt.Errorf("approved task-set max_duration must be positive")
	}
	if taskSetDuration < configuredDuration {
		config.MaxDuration = taskSetDuration.String()
	}
	config.PermissionPolicy = append([]agentconfig.DelegationPermissionRule(nil), request.TaskSetPolicy...)
	return nil
}

func materializeTaskInputs(store *delegation.Store, root, workspace string, request taskStartRequest) ([]delegation.ReferenceSnapshot, *delegation.ReviewEvidence, error) {
	references, err := materializeTaskReferences(root, workspace, request.References)
	if err != nil {
		return nil, nil, err
	}
	if len(references) != 0 {
		if err := store.Update(request.TaskID, "references_materialized", "Stable reference copies and digests recorded", func(task *delegation.Task) error {
			task.Source.References = references
			return nil
		}); err != nil {
			return nil, nil, err
		}
	}
	review := taskReviewEvidence(references, request.ReviewTarget, request.AuthorModel)
	if request.ReviewTarget != "" && review == nil {
		return nil, nil, fmt.Errorf("review target %q was not present in the stable reference snapshots", request.ReviewTarget)
	}
	if review != nil {
		if err := store.Update(request.TaskID, "review_evidence_saved", "Caller-declared author identity and stable review target revision recorded", func(task *delegation.Task) error {
			task.Review = review
			return nil
		}); err != nil {
			return nil, nil, err
		}
	}
	return references, review, nil
}

func selectTaskAgent(cfg agentconfig.DelegationConfig, role string, capabilities []string) (agentconfig.DelegationAgentConfig, error) {
	for _, candidate := range cfg.Agents {
		if !containsValue(candidate.Roles, role) {
			continue
		}
		eligible := true
		for _, required := range capabilities {
			if !containsValue(candidate.Capabilities, required) {
				eligible = false
				break
			}
		}
		if eligible {
			return candidate, nil
		}
	}
	return agentconfig.DelegationAgentConfig{}, fmt.Errorf("no configured agent matches role %q and requested capabilities", role)
}

func containsValue(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func prepareOrAdoptWorkspace(ctx context.Context, root string, request taskStartRequest, checked delegation.Workspace) (delegation.Workspace, error) {
	if request.Worktree != "" {
		return checked, nil
	}
	return delegation.PrepareWorkspace(ctx, root, request.TaskID, checked.Commit, request.Include)
}

func validateOpaquePlanReference(reference, phase string) (string, error) {
	if strings.ContainsAny(reference+phase, "\r\n\x00") {
		return "", fmt.Errorf("plan reference and phase must be single-line metadata")
	}
	if reference == "" {
		if phase != "" {
			return "", fmt.Errorf("phase requires a plan reference")
		}
		return "", nil
	}
	if filepath.IsAbs(reference) {
		return "", fmt.Errorf("plan reference must be project-relative")
	}
	clean := filepath.Clean(reference)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("plan reference must stay inside the project")
	}
	return filepath.ToSlash(clean), nil
}

func existingTaskStartResult(store *delegation.Store, request taskStartRequest) (taskStartResult, error) {
	task, err := store.Read(request.TaskID)
	if err != nil {
		return taskStartResult{}, err
	}
	if task.Role != strings.TrimSpace(request.Role) || task.Brief != strings.TrimSpace(request.Brief) || task.PlanReference != request.Plan || task.PlanPhase != request.Phase {
		return taskStartResult{}, fmt.Errorf("task %q exists but does not match the incomplete start request", request.TaskID)
	}
	if task.Worker == nil {
		return taskStartResult{}, fmt.Errorf("task %q exists without a recorded worker; inspect its intervention state before retrying", request.TaskID)
	}
	return taskStartResult{ID: task.ID, Status: task.Status, Role: task.Role, Deadline: task.Deadline, Workspace: task.Source.Workspace, Plan: task.PlanReference, Phase: task.PlanPhase, Worker: *task.Worker}, nil
}

func renderTaskStartBrief(request taskStartRequest, workspace delegation.Workspace, candidate agentconfig.DelegationAgentConfig, references []delegation.ReferenceSnapshot, review *delegation.ReviewEvidence) string {
	var brief strings.Builder
	fmt.Fprintf(&brief, "# Delegated task %s\n\n## Goal\n\n%s\n\n## Scope\n\nRole: %s\nRequired capabilities: %s\nAssigned agent: %s\n\n",
		request.TaskID, request.Brief, request.Role, strings.Join(request.Capabilities, ", "), candidate.Name)
	fmt.Fprintf(&brief, "## Workspace\n\nSource commit: %s\nWorkspace: %s\n\n", workspace.Commit, workspace.Path)
	brief.WriteString("## Constraints\n\n- Work only in the retained task worktree.\n- Do not claim checks that were not run.\n\n## Acceptance\n\n- Report findings, changes, evidence, blockers, remaining work, and next action for principal review.\n")
	if len(references) != 0 {
		brief.WriteString("\n## Stable references\n")
		for _, reference := range references {
			fmt.Fprintf(&brief, "\n- %s → %s (sha256:%s)", reference.Source, reference.WorkspacePath, reference.SHA256)
		}
		brief.WriteByte('\n')
	}
	if review != nil {
		fmt.Fprintf(&brief, "\n## Independent review target\n\nTarget: %s\nRevision: %s\nAuthor model (caller-declared): %s\n\n- Treat the author model as caller-declared evidence, not authenticated identity.\n- Leave the review target unchanged and write any report only within the configured mutation scope.\n", review.WorkspacePath, review.Revision, review.AuthorModel)
	}
	if request.Plan != "" {
		fmt.Fprintf(&brief, "\n## Linked plan\n\n%s", request.Plan)
		if request.Phase != "" {
			fmt.Fprintf(&brief, " (%s)", request.Phase)
		}
		brief.WriteByte('\n')
	}
	return brief.String()
}

func failTaskStart(store *delegation.Store, taskID string, cause error) error {
	return store.Update(taskID, "start_failed", "Task setup failed before a worker was launched: "+cause.Error(), func(task *delegation.Task) error {
		task.Status = delegation.TaskInterventionRequired
		return nil
	})
}

func launchACPTaskWorker(store *delegation.Store, root, taskID, workspace, agent string) (delegation.ProcessIdentity, error) {
	executable, err := AgentExecutable()
	if err != nil {
		return delegation.ProcessIdentity{}, err
	}
	logPath := filepath.Join(store.Root(), "tasks", taskID, "artifacts", "worker.log")
	identity, err := delegation.StartWorker(executable, root, logPath, "task", "worker", "--project-root", root, "--task", taskID, "--workspace", workspace, "--agent", agent)
	if err != nil {
		return delegation.ProcessIdentity{}, err
	}
	if err := store.SetWorker(taskID, identity); err != nil {
		killErr := syscall.Kill(-identity.GroupID, syscall.SIGKILL)
		if killErr != nil && killErr != syscall.ESRCH {
			return delegation.ProcessIdentity{}, fmt.Errorf("record worker: %w; terminate unrecorded worker: %v", err, killErr)
		}
		return delegation.ProcessIdentity{}, err
	}
	return identity, nil
}
