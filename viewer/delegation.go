package main

import (
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
)

type delegatedTaskView struct {
	ID                     string                  `json:"id"`
	Status                 delegation.TaskStatus   `json:"status"`
	Role                   string                  `json:"role"`
	Agent                  string                  `json:"agent,omitempty"`
	Model                  string                  `json:"model,omitempty"`
	CreatedAt              string                  `json:"created_at"`
	LatestAttemptStartedAt string                  `json:"latest_attempt_started_at,omitempty"`
	Plan                   string                  `json:"plan,omitempty"`
	Phase                  string                  `json:"phase,omitempty"`
	Workspace              string                  `json:"workspace,omitempty"`
	Deadline               string                  `json:"deadline,omitempty"`
	PendingPermissions     []string                `json:"pending_permissions,omitempty"`
	PendingPermissionCount int                     `json:"pending_permission_count,omitempty"`
	TraceArtifacts         []string                `json:"trace_artifacts,omitempty"`
	RecentActivity         []delegation.StateEvent `json:"recent_activity,omitempty"`
	ResultReady            bool                    `json:"result_ready"`
	NextAction             string                  `json:"next_action"`
}

type delegatedTasksResponse struct {
	Tasks   []delegatedTaskView    `json:"tasks"`
	Inbox   []delegation.InboxItem `json:"inbox"`
	Omitted int                    `json:"omitted,omitempty"`
}

const maxViewerDelegatedTasks = 100

func (s *server) handleDelegationTasks(w http.ResponseWriter, r *http.Request) {
	if !s.delegationReadOnly {
		writeErr(w, http.StatusForbidden, "delegated task status is disabled on a non-loopback bind host")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeErr(w, http.StatusMethodNotAllowed, "this endpoint takes a GET")
		return
	}
	if !agentOrigin(r) {
		writeErr(w, http.StatusForbidden, errAgentOrigin)
		return
	}
	store := delegation.NewStore(s.root)
	tasks, err := store.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "delegated task status could not be read")
		return
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].CreatedAt.After(tasks[j].CreatedAt) })
	inbox, err := store.Inbox()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "delegated task inbox could not be read")
		return
	}
	response := delegatedTasksResponse{Tasks: make([]delegatedTaskView, 0, min(len(tasks), maxViewerDelegatedTasks)), Inbox: inbox}
	if len(tasks) > maxViewerDelegatedTasks {
		response.Omitted = len(tasks) - maxViewerDelegatedTasks
		tasks = tasks[:maxViewerDelegatedTasks]
	}
	for _, task := range tasks {
		response.Tasks = append(response.Tasks, delegatedTaskViewFor(task, s.root))
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *server) handleDelegationMessages(w http.ResponseWriter, r *http.Request) {
	if !s.delegationReadOnly {
		writeErr(w, http.StatusForbidden, "delegated task messaging is disabled on a non-loopback bind host")
		return
	}
	if (r.Method != http.MethodGet && r.Method != http.MethodPost) || !agentOrigin(r) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, POST")
			writeErr(w, http.StatusMethodNotAllowed, "this endpoint takes GET or POST")
			return
		}
		writeErr(w, http.StatusForbidden, errAgentOrigin)
		return
	}
	taskID := strings.TrimSpace(r.URL.Query().Get("task_id"))
	if taskID == "" {
		writeErr(w, http.StatusBadRequest, "task_id is required")
		return
	}
	if err := s.ensureAgentBroker(r.Context()); err != nil {
		writeErr(w, http.StatusBadGateway, errAgentBrokerUnavailable)
		return
	}
	path := "/v1/tasks/" + url.PathEscape(taskID) + "/messages"
	if r.Method == http.MethodGet {
		path += "?as=principal"
		var messages []delegation.TaskMessage
		if err := agentipc.GetJSON(r.Context(), s.root, path, &messages); err != nil {
			writeErr(w, http.StatusBadGateway, "delegated task messages could not be read")
			return
		}
		writeJSON(w, http.StatusOK, messages)
		return
	}
	var request struct {
		RequestID string `json:"request_id"`
		To        string `json:"to"`
		Text      string `json:"text"`
		Artifact  string `json:"artifact,omitempty"`
	}
	if !decodeCoordinatorRequest(w, r, &request) {
		return
	}
	var message delegation.TaskMessage
	if err := agentipc.PostJSON(r.Context(), s.root, path, request, &message); err != nil {
		writeErr(w, http.StatusConflict, "delegated task message could not be queued")
		return
	}
	writeJSON(w, http.StatusAccepted, message)
}

func delegatedTaskViewFor(task delegation.Task, root string) delegatedTaskView {
	view := delegatedTaskView{
		ID: task.ID, Status: task.Status, Role: task.Role,
		Plan:        task.PlanReference,
		Phase:       task.PlanPhase,
		ResultReady: task.Status == delegation.TaskResultReady || task.Status == delegation.TaskAccepted,
		NextAction:  delegationNextAction(task.Status),
	}
	if !task.CreatedAt.IsZero() {
		view.CreatedAt = task.CreatedAt.UTC().Format(time.RFC3339)
	}
	if len(task.Attempts) > 0 {
		last := task.Attempts[len(task.Attempts)-1]
		view.Agent, view.Model = last.Agent, last.Model
		if !last.StartedAt.IsZero() {
			view.LatestAttemptStartedAt = last.StartedAt.UTC().Format(time.RFC3339)
		}
	}
	if !task.Deadline.IsZero() {
		view.Deadline = task.Deadline.UTC().Format("2006-01-02T15:04:05Z")
	}
	view.Workspace = delegatedWorkspace(root, task.Source.Workspace)
	addPendingPermissions(&view, task.Permissions)
	addTraceArtifacts(&view, task.Artifacts)
	addRecentActivity(&view, task.Events)
	return view
}

func delegatedWorkspace(root, workspace string) string {
	rel, err := filepath.Rel(root, workspace)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(rel)
}

func addPendingPermissions(view *delegatedTaskView, permissions []delegation.PermissionRecord) {
	for _, permission := range permissions {
		if permission.Disposition != delegation.PermissionPending {
			continue
		}
		view.PendingPermissionCount++
		if len(view.PendingPermissions) < 20 {
			view.PendingPermissions = append(view.PendingPermissions, permission.RequestID)
		}
	}
}

func addRecentActivity(view *delegatedTaskView, events []delegation.StateEvent) {
	start := len(events) - 5
	if start < 0 {
		start = 0
	}
	for _, event := range events[start:] {
		view.RecentActivity = append(view.RecentActivity, delegation.StateEvent{ID: event.ID, At: event.At, Type: event.Type})
	}
}

func addTraceArtifacts(view *delegatedTaskView, artifacts []delegation.Artifact) {
	for _, artifact := range artifacts {
		if validTraceArtifactName(artifact.Name) {
			view.TraceArtifacts = append(view.TraceArtifacts, artifact.Name)
		}
	}
}

func delegationNextAction(status delegation.TaskStatus) string {
	switch status {
	case delegation.TaskQueued, delegation.TaskRunning:
		return "wait or inspect status"
	case delegation.TaskInterventionRequired:
		return "inspect the failure and decide whether to correct or reassign"
	case delegation.TaskResultReady:
		return "review the result, then accept or request a correction"
	case delegation.TaskAccepted:
		return "preview and digest-check apply"
	case delegation.TaskCompleted:
		return "verify the applied changes and update the linked plan"
	case delegation.TaskCancelling:
		return "confirm worker shutdown"
	default:
		return "inspect task status"
	}
}
