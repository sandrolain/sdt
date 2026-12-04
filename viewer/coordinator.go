package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/delegation"
)

const (
	coordinatorStatePath     = "/api/coordinator/state"
	coordinatorMessagePath   = "/api/coordinator/message"
	coordinatorRetryPath     = "/api/coordinator/retry"
	coordinatorDecisionPath  = "/api/coordinator/decision"
	coordinatorID            = "projectbot"
	coordinatorLease         = 3 * time.Minute
	coordinatorApprove       = "approve"
	coordinatorReject        = "reject"
	coordinatorClarify       = "clarify"
	coordinatorApprovalKind  = "approval_required"
	coordinatorTextField     = "text"
	coordinatorNoScope       = "none"
	coordinatorAssistantRole = "assistant"
)

type coordinatorMessageRequest struct {
	RequestID string `json:"request_id"`
	Text      string `json:"text"`
}

type coordinatorDecisionRequest struct {
	RequestID        string `json:"request_id"`
	ApprovalID       string `json:"approval_id"`
	Revision         uint64 `json:"revision"`
	SnapshotRevision string `json:"snapshot_revision,omitempty"`
	Decision         string `json:"decision"`
	Text             string `json:"text,omitempty"`
}

type coordinatorConversationView struct {
	Messages []coordinatorMessageView           `json:"messages"`
	Broker   delegation.CoordinatorBrokerHealth `json:"broker"`
}

type coordinatorMessageView struct {
	ID               string    `json:"id"`
	Role             string    `json:"role"`
	Text             string    `json:"text"`
	Kind             string    `json:"kind,omitempty"`
	Status           string    `json:"status,omitempty"`
	Error            string    `json:"error,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	ReplyID          string    `json:"reply_id,omitempty"`
	WorkID           string    `json:"work_id,omitempty"`
	Revision         uint64    `json:"revision,omitempty"`
	TargetWorkID     string    `json:"target_work_id,omitempty"`
	TargetRole       string    `json:"target_role,omitempty"`
	TargetBrief      string    `json:"target_brief,omitempty"`
	SnapshotRevision string    `json:"snapshot_revision,omitempty"`
	TaskIDs          []string  `json:"task_ids,omitempty"`
	RequiresDecision bool      `json:"requires_decision,omitempty"`
	SkippedCount     uint64    `json:"skipped_count,omitempty"`
}

func (s *server) handleCoordinatorState(w http.ResponseWriter, r *http.Request) {
	if s.coordinatorUnavailable(w, r, http.MethodGet) {
		return
	}
	store := s.coordinatorStoreForRequest()
	state, err := store.ReadCoordinatorState()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "the coordinator conversation could not be read")
		return
	}
	writeJSON(w, http.StatusOK, coordinatorConversationForChat(state, s.coordinatorAgentChatID(), store.ReadCoordinatorBrokerHealth()))
}

func (s *server) handleCoordinatorMessage(w http.ResponseWriter, r *http.Request) {
	if s.coordinatorUnavailable(w, r, http.MethodPost) {
		return
	}
	var request coordinatorMessageRequest
	if !decodeCoordinatorRequest(w, r, &request) {
		return
	}
	request.RequestID, request.Text = strings.TrimSpace(request.RequestID), strings.TrimSpace(request.Text)
	if request.RequestID == "" || len(request.RequestID) > 128 || request.Text == "" {
		writeErr(w, http.StatusBadRequest, "request_id and text are required")
		return
	}
	store := s.coordinatorStoreForRequest()
	chatID := s.coordinatorAgentChatID()
	conversation, err := ensureCoordinatorConversation(store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "the coordinator conversation could not be initialized")
		return
	}
	eventID := coordinatorChatEventID("user", chatID, request.RequestID)
	payload, err := json.Marshal(map[string]string{coordinatorTextField: request.Text})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "the coordinator message could not be encoded")
		return
	}
	if err := store.EnqueueCoordinatorEvent(delegation.CoordinatorEvent{
		ID: eventID, Kind: delegation.CoordinatorEventUserMessage, ConversationID: conversation.ID, DestinationChatID: chatID, Payload: payload,
	}); err != nil {
		writeErr(w, http.StatusConflict, "the message id conflicts with an existing coordinator event")
		return
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "the coordinator conversation could not be read")
		return
	}
	writeJSON(w, http.StatusOK, coordinatorConversationForChat(state, chatID, store.ReadCoordinatorBrokerHealth()))
}

func (s *server) handleCoordinatorRetry(w http.ResponseWriter, r *http.Request) {
	if s.coordinatorUnavailable(w, r, http.MethodPost) {
		return
	}
	var request struct {
		EventID string `json:"event_id"`
	}
	if !decodeCoordinatorRequest(w, r, &request) {
		return
	}
	request.EventID = strings.TrimSpace(request.EventID)
	if request.EventID == "" || len(request.EventID) > 128 {
		writeErr(w, http.StatusBadRequest, "event_id is required")
		return
	}
	store := s.coordinatorStoreForRequest()
	state, err := store.ReadCoordinatorState()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "the coordinator conversation could not be read")
		return
	}
	eventID := request.EventID
	var found bool
	for _, event := range state.Events {
		if event.ID == eventID && event.Kind == delegation.CoordinatorEventUserMessage &&
			event.Origin != delegation.CoordinatorHandoffOrigin && coordinatorChatMatches(event.DestinationChatID, s.coordinatorAgentChatID()) &&
			event.Status == delegation.CoordinatorEventFailed {
			found = true
			break
		}
	}
	if !found {
		writeErr(w, http.StatusConflict, "the failed coordinator message is no longer retryable")
		return
	}
	if err := store.RetryCoordinatorEvent(eventID); err != nil {
		writeErr(w, http.StatusConflict, "the failed coordinator message could not be retried")
		return
	}
	state, err = store.ReadCoordinatorState()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "the coordinator conversation could not be read")
		return
	}
	writeJSON(w, http.StatusOK, coordinatorConversationForChat(state, s.coordinatorAgentChatID(), store.ReadCoordinatorBrokerHealth()))
}

func (s *server) handleCoordinatorDecision(w http.ResponseWriter, r *http.Request) {
	if s.coordinatorUnavailable(w, r, http.MethodPost) {
		return
	}
	request, ok := readCoordinatorDecisionRequest(w, r)
	if !ok {
		return
	}
	store := s.coordinatorStoreForRequest()
	state, err := store.ReadCoordinatorState()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "the coordinator conversation could not be read")
		return
	}
	delivery, source, ok := coordinatorPendingApproval(state, request)
	chatID := s.coordinatorAgentChatID()
	if !ok || !coordinatorChatMatches(delivery.DestinationChatID, chatID) {
		writeErr(w, http.StatusConflict, "the approval request is no longer pending")
		return
	}
	conversation, err := ensureCoordinatorConversation(store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "the coordinator conversation could not be initialized")
		return
	}
	eventID := coordinatorChatEventID("decision", chatID, request.RequestID)
	payload, err := coordinatorDecisionPayload(request, delivery)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "the coordinator decision could not be encoded")
		return
	}
	decisionEvent := delegation.CoordinatorEvent{
		ID: eventID, Kind: delegation.CoordinatorEventUserMessage, ConversationID: conversation.ID,
		DestinationChatID: delivery.DestinationChatID,
		WorkID:            source.WorkID, Revision: source.Revision, Payload: payload,
	}
	tasks := delegation.NewStore(s.root)
	err = resolveViewerCoordinatorApproval(tasks, store, source.WorkID, request.Revision, request.ApprovalID, decisionEvent)
	if err != nil {
		writeErr(w, http.StatusConflict, "the approval request is stale or already has a different decision")
		return
	}
	state, err = store.ReadCoordinatorState()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "the coordinator conversation could not be read")
		return
	}
	writeJSON(w, http.StatusOK, coordinatorConversationForChat(state, chatID, store.ReadCoordinatorBrokerHealth()))
}

func readCoordinatorDecisionRequest(w http.ResponseWriter, r *http.Request) (coordinatorDecisionRequest, bool) {
	var request coordinatorDecisionRequest
	if !decodeCoordinatorRequest(w, r, &request) {
		return coordinatorDecisionRequest{}, false
	}
	request.RequestID = strings.TrimSpace(request.RequestID)
	request.ApprovalID = strings.TrimSpace(request.ApprovalID)
	request.Decision = strings.TrimSpace(request.Decision)
	request.Text = strings.TrimSpace(request.Text)
	if request.RequestID == "" || len(request.RequestID) > 128 || request.ApprovalID == "" || (request.Revision == 0 && request.SnapshotRevision == "") {
		writeErr(w, http.StatusBadRequest, "request_id, approval_id, and an approval revision are required")
		return coordinatorDecisionRequest{}, false
	}
	if request.Decision != coordinatorApprove && request.Decision != coordinatorReject && request.Decision != coordinatorClarify {
		writeErr(w, http.StatusBadRequest, "decision must be approve, reject, or clarify")
		return coordinatorDecisionRequest{}, false
	}
	if request.Decision == coordinatorClarify && request.Text == "" {
		writeErr(w, http.StatusBadRequest, "clarification text is required")
		return coordinatorDecisionRequest{}, false
	}
	return request, true
}

func coordinatorPendingApproval(state delegation.CoordinatorState, request coordinatorDecisionRequest) (delegation.CoordinatorDelivery, *delegation.CoordinatorEvent, bool) {
	delivery, ok := state.Deliveries[request.ApprovalID]
	if !ok || delivery.Kind != coordinatorApprovalKind || !delivery.ResolvedAt.IsZero() || delivery.TargetWorkID == "" ||
		delivery.TargetRole == "" || delivery.TargetBrief == "" || delivery.TargetPlan == "" || delivery.TargetPhase == "" {
		return delegation.CoordinatorDelivery{}, nil, false
	}
	for i := range state.Events {
		source := &state.Events[i]
		if source.ID != delivery.EventID {
			continue
		}
		if source.WorkID != "" && source.Revision == request.Revision {
			return delivery, source, true
		}
		if source.WorkID == "" && request.Revision == 0 && delivery.TargetRevision != "" && request.SnapshotRevision == delivery.TargetRevision {
			return delivery, source, true
		}
	}
	return delegation.CoordinatorDelivery{}, nil, false
}

func coordinatorDecisionPayload(request coordinatorDecisionRequest, delivery delegation.CoordinatorDelivery) (json.RawMessage, error) {
	text := request.Text
	if text == "" {
		text = "User decision: " + request.Decision
	}
	return json.Marshal(map[string]any{
		"text": text, "decision": request.Decision, "reply_to": request.ApprovalID,
		"approved_work_id": delivery.TargetWorkID, "approved_role": delivery.TargetRole,
		"approved_brief": delivery.TargetBrief, "approved_plan": delivery.TargetPlan,
		"approved_phase":             delivery.TargetPhase,
		"approved_snapshot_revision": delivery.TargetRevision,
		"approved_roles":             delivery.TargetRoles, "approved_capabilities": delivery.TargetCapabilities,
	})
}

func resolveViewerCoordinatorApproval(tasks, coordinator *delegation.Store, workID string, revision uint64, approvalID string, event delegation.CoordinatorEvent) error {
	if workID == "" {
		return coordinator.ResolveCoordinatorApproval(approvalID, event, time.Now())
	}
	return tasks.WithLock("task-"+workID, func() error {
		task, err := tasks.Read(workID)
		if err != nil || task.Revision != revision {
			return fmt.Errorf("the task changed after this approval request")
		}
		return coordinator.ResolveCoordinatorApproval(approvalID, event, time.Now())
	})
}

func (s *server) coordinatorUnavailable(w http.ResponseWriter, r *http.Request, method string) bool {
	switch {
	case s.agentReason != "":
		writeErr(w, http.StatusForbidden, s.agentReason)
	case !s.delegationReadOnly:
		writeErr(w, http.StatusForbidden, errAgentDisabled)
	case r.Method != method:
		writeErr(w, http.StatusMethodNotAllowed, "the coordinator endpoint does not accept this method")
	case !agentOrigin(r):
		writeErr(w, http.StatusForbidden, errAgentOrigin)
	case len(s.agentCommand) == 0:
		writeErr(w, http.StatusConflict, errAgentNoCommand)
	default:
		return false
	}
	return true
}

func (s *server) coordinatorStoreForRequest() *delegation.Store {
	if s.coordinatorStore != nil {
		return s.coordinatorStore
	}
	return delegation.NewStore(s.root)
}

func ensureCoordinatorConversation(store *delegation.Store) (delegation.CoordinatorConversation, error) {
	state, err := store.ReadCoordinatorState()
	if err != nil {
		return delegation.CoordinatorConversation{}, err
	}
	if state.Conversation.ID == "" {
		if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: coordinatorID}); err != nil {
			return delegation.CoordinatorConversation{}, err
		}
		state.Conversation.ID = coordinatorID
	}
	return state.Conversation, nil
}

func decodeCoordinatorRequest(w http.ResponseWriter, r *http.Request, dst any) bool {
	body, err := limitedBody(w, r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "the coordinator request is too large or unreadable")
		return false
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		writeErr(w, http.StatusBadRequest, "the coordinator request is invalid")
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeErr(w, http.StatusBadRequest, "the coordinator request has trailing content")
		return false
	}
	return true
}

func (s *server) processCoordinatorEventAs(ctx context.Context, store *delegation.Store, eventID, owner string) error {
	s.coordinatorTurnMu.Lock()
	defer s.coordinatorTurnMu.Unlock()
	var turn delegation.CoordinatorTurn
	if s.coordinatorTurn != nil {
		turn = s.coordinatorTurn
	} else {
		command, err := resolveCommand(s.agentCommand, s.self)
		if err != nil {
			return err
		}
		adapter := delegation.ACPCoordinatorTurn{Store: store, Root: s.root, Command: command, Models: s.agentModels, Version: version}
		turn = adapter.Run
	}
	runtime := delegation.CoordinatorRuntime{
		Store: store, Owner: owner, Lease: coordinatorLease, Turn: turn,
		Dispatch: s.coordinatorTaskDispatcher(), RefreshScope: s.coordinatorScope,
	}
	scope, err := s.coordinatorScope()
	if err != nil {
		return err
	}
	return runtime.Process(ctx, eventID, scope)
}

func (s *server) coordinatorTaskDispatcher() delegation.CoordinatorDispatch {
	if s.cmd == nil || s.cmd.run == nil {
		return nil
	}
	return func(ctx context.Context, taskID string, item delegation.CoordinatorWorkItem, role string) error {
		tasks := delegation.NewStore(s.root)
		if task, err := tasks.Read(taskID); err == nil {
			if task.Role != role || task.Brief != item.Brief || task.PlanReference != item.Plan || task.PlanPhase != item.Phase || !sameCoordinatorStrings(task.RequiredCapabilities, item.Capabilities) {
				return fmt.Errorf("coordinator task replay %q conflicts with the existing task", taskID)
			}
			if task.Status == delegation.TaskInterventionRequired {
				return fmt.Errorf("coordinator task replay %q requires principal intervention", taskID)
			}
			return nil
		} else if err != delegation.ErrTaskNotFound {
			return err
		}
		args := []string{"agent", "task", "start", "--id", taskID, "--role", role, "--brief", item.Brief, "--plan", item.Plan, "--phase", item.Phase}
		for _, capability := range item.Capabilities {
			args = append(args, "--capability", capability)
		}
		_, err := s.cmd.run(ctx, s.cmd.bin, s.root, args...)
		return err
	}
}

func sameCoordinatorStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (s *server) coordinatorScope() (delegation.CoordinatorScope, error) {
	empty := delegation.CoordinatorScope{Plan: coordinatorNoScope, Phase: coordinatorNoScope, Items: map[string]delegation.CoordinatorWorkItem{}}
	tasks, err := delegation.NewStore(s.root).List()
	if err != nil {
		return delegation.CoordinatorScope{}, err
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].UpdatedAt.After(tasks[j].UpdatedAt) })
	if len(tasks) > 100 {
		tasks = tasks[:100]
	}
	for _, task := range tasks {
		empty.TaskFacts = append(empty.TaskFacts, delegation.CoordinatorTaskFact{
			ID: task.ID, Brief: task.Brief, Status: string(task.Status), Plan: task.PlanReference,
		})
	}
	if len(s.coordinatorRoles) == 0 {
		return empty, nil
	}
	active, err := activeCoordinatorPlans(s.root)
	if err != nil {
		return delegation.CoordinatorScope{}, err
	}
	if len(active) != 1 {
		return empty, nil
	}
	rel, err := filepath.Rel(s.root, active[0].path)
	if err != nil {
		return delegation.CoordinatorScope{}, err
	}
	scope := coordinatorScopeFromPlan(filepath.ToSlash(rel), active[0].content, s.coordinatorRoles)
	revision := sha256.Sum256([]byte(active[0].content))
	scope.Revision = hex.EncodeToString(revision[:])
	scope.TaskFacts = empty.TaskFacts
	return scope, nil
}

type coordinatorPlanFile struct {
	path    string
	content string
}

func activeCoordinatorPlans(root string) ([]coordinatorPlanFile, error) {
	projectRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(filepath.Join(root, "context", "plan", "*.md"))
	if err != nil {
		return nil, err
	}
	var active []coordinatorPlanFile
	for _, path := range paths {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil || !coordinatorPathWithin(projectRoot, resolved) {
			continue
		}
		data, err := os.ReadFile(resolved) //#nosec G304 -- canonical path was checked to remain inside the project root above
		if err != nil {
			continue
		}
		content := string(data)
		if contextwiki.FrontmatterField(content, "kind") == "plan" && contextwiki.FrontmatterField(content, "status") == "active" {
			active = append(active, coordinatorPlanFile{path: path, content: content})
		}
	}
	return active, nil
}

func coordinatorPathWithin(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func coordinatorScopeFromPlan(plan string, content string, roles []string) delegation.CoordinatorScope {
	_, body := contextwiki.SplitFrontmatter(content)
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		heading := strings.TrimSpace(line)
		if !strings.HasPrefix(heading, "## Phase ") {
			continue
		}
		phase := strings.TrimPrefix(heading, "## ")
		items := coordinatorPhaseItems(lines, i, plan, phase, roles)
		if len(items) > 0 {
			return delegation.CoordinatorScope{Plan: plan, Phase: phase, Items: items}
		}
	}
	return delegation.CoordinatorScope{Plan: coordinatorNoScope, Phase: coordinatorNoScope, Items: map[string]delegation.CoordinatorWorkItem{}}
}

func coordinatorPhaseItems(lines []string, heading int, plan, phase string, roles []string) map[string]delegation.CoordinatorWorkItem {
	items := map[string]delegation.CoordinatorWorkItem{}
	for i := heading + 1; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "## "); i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "- [ ] ") {
			continue
		}
		brief := strings.TrimSpace(strings.TrimPrefix(line, "- [ ] "))
		id := checklistID(brief)
		if id == "" {
			continue
		}
		brief = stripChecklistMarker(brief)
		items[id] = delegation.CoordinatorWorkItem{ID: id, Brief: brief, Plan: plan, Phase: phase, Roles: append([]string(nil), roles...)}
		if len(items) >= 50 {
			break
		}
	}
	return items
}

func checklistID(text string) string {
	start := strings.LastIndex(text, "<!-- c")
	if start < 0 {
		return ""
	}
	end := strings.Index(text[start:], " -->")
	if end < 0 {
		return ""
	}
	value := text[start+5 : start+end]
	if len(value) < 2 || value[0] != 'c' {
		return ""
	}
	for _, r := range value[1:] {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return value
}

func stripChecklistMarker(text string) string {
	if marker := strings.LastIndex(text, "<!-- c"); marker >= 0 {
		return strings.TrimSpace(text[:marker])
	}
	return strings.TrimSpace(text)
}

func coordinatorEventID(kind, requestID string) string {
	digest := sha256.Sum256([]byte(kind + "\x00" + requestID))
	return kind + hex.EncodeToString(digest[:16])
}

func coordinatorChatEventID(kind, chatID, requestID string) string {
	if chatID != delegation.CoordinatorChatMain {
		requestID = chatID + "\x00" + requestID
	}
	return coordinatorEventID(kind, requestID)
}

func coordinatorConversation(state delegation.CoordinatorState) coordinatorConversationView {
	return coordinatorConversationForChat(state, delegation.CoordinatorChatMain)
}

func coordinatorChatMatches(destination, chatID string) bool {
	if destination == "" {
		destination = delegation.CoordinatorChatMain
	}
	return chatID != "" && destination == chatID
}

func coordinatorConversationForChat(state delegation.CoordinatorState, chatID string, brokerHealth ...delegation.CoordinatorBrokerHealth) coordinatorConversationView {
	view := coordinatorConversationView{Broker: coordinatorConversationBroker(brokerHealth)}
	events := coordinatorEventsByID(state.Events)
	messages := append(coordinatorHandoffMessages(state, events, chatID, view.Broker), coordinatorUserMessages(state, chatID)...)
	messages = append(messages, coordinatorDeliveryMessages(state, events, chatID)...)
	sort.Slice(messages, func(i, j int) bool {
		if messages[i].CreatedAt.Equal(messages[j].CreatedAt) {
			return messages[i].ID < messages[j].ID
		}
		return messages[i].CreatedAt.Before(messages[j].CreatedAt)
	})
	view.Messages = messages
	return view
}

func coordinatorConversationBroker(brokerHealth []delegation.CoordinatorBrokerHealth) delegation.CoordinatorBrokerHealth {
	if len(brokerHealth) > 0 {
		return brokerHealth[0]
	}
	return delegation.CoordinatorBrokerHealth{Status: delegation.CoordinatorBrokerUnknown}
}

func coordinatorEventsByID(events []delegation.CoordinatorEvent) map[string]delegation.CoordinatorEvent {
	byID := make(map[string]delegation.CoordinatorEvent, len(events))
	for _, event := range events {
		byID[event.ID] = event
	}
	return byID
}

func coordinatorHandoffMessages(state delegation.CoordinatorState, events map[string]delegation.CoordinatorEvent, chatID string, broker delegation.CoordinatorBrokerHealth) []coordinatorMessageView {
	delivered := make(map[string]bool)
	for _, delivery := range state.Deliveries {
		if delivery.EventID != "" && coordinatorChatMatches(delivery.DestinationChatID, chatID) {
			delivered[delivery.EventID] = true
		}
	}
	actions := coordinatorHandoffActions(state, events, chatID)
	var messages []coordinatorMessageView
	for _, event := range state.Events {
		if event.Origin != delegation.CoordinatorHandoffOrigin || !coordinatorChatMatches(event.DestinationChatID, chatID) || delivered[event.ID] {
			continue
		}
		messages = append(messages, coordinatorHandoffMessage(event, actions[event.ID], broker))
	}
	return messages
}

func coordinatorHandoffActions(state delegation.CoordinatorState, events map[string]delegation.CoordinatorEvent, chatID string) map[string][]delegation.CoordinatorAction {
	actions := make(map[string][]delegation.CoordinatorAction)
	ids := make([]string, 0, len(state.Actions))
	for id := range state.Actions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		action := state.Actions[id]
		source, ok := events[action.EventID]
		if ok && coordinatorChatMatches(source.DestinationChatID, chatID) {
			actions[action.EventID] = append(actions[action.EventID], action)
		}
	}
	return actions
}

func coordinatorHandoffMessage(event delegation.CoordinatorEvent, actions []delegation.CoordinatorAction, broker delegation.CoordinatorBrokerHealth) coordinatorMessageView {
	taskIDs := make([]string, 0, len(actions))
	for _, action := range actions {
		if action.TaskID != "" {
			taskIDs = append(taskIDs, action.TaskID)
		}
	}
	status := "queued"
	var text string
	if len(taskIDs) > 0 {
		status, text = "dispatched", "The Coordinator recorded native task receipts: "+strings.Join(taskIDs, ", ")+"."
	} else {
		switch broker.Status {
		case delegation.CoordinatorBrokerRunning:
			text = "The handoff is queued; the Coordinator service is running."
		case delegation.CoordinatorBrokerStopped:
			text = "The handoff is queued; the Coordinator service is stopped. Start it with `sdt agent coordinator broker start`."
		default:
			text = "The handoff is queued; Coordinator service state is unknown."
		}
	}
	return coordinatorMessageView{ID: "handoff-" + event.ID, Role: coordinatorAssistantRole, Kind: "coordinator_handoff", Status: status, Text: text, CreatedAt: event.CreatedAt}
}

func coordinatorUserMessages(state delegation.CoordinatorState, chatID string) []coordinatorMessageView {
	var messages []coordinatorMessageView
	for _, event := range state.Events {
		if event.Kind != delegation.CoordinatorEventUserMessage || event.Origin == delegation.CoordinatorHandoffOrigin || !coordinatorChatMatches(event.DestinationChatID, chatID) {
			continue
		}
		var payload struct {
			Text     string `json:"text"`
			Decision string `json:"decision,omitempty"`
		}
		if json.Unmarshal(event.Payload, &payload) != nil {
			continue
		}
		text := strings.TrimSpace(payload.Text)
		if payload.Decision != "" {
			text = "Decision: " + payload.Decision
			if payload.Text != "" && payload.Text != text {
				text += " — " + payload.Text
			}
		}
		status := coordinatorTurnStatus(event.Status)
		if event.LastError != "" && status != "failed" {
			status = "retrying"
		}
		messages = append(messages, coordinatorMessageView{ID: event.ID, Role: "user", Text: text, Kind: event.Kind, Status: status, Error: event.LastError, CreatedAt: event.CreatedAt, WorkID: event.WorkID, Revision: event.Revision})
	}
	return messages
}

func coordinatorTurnStatus(status string) string {
	switch status {
	case delegation.CoordinatorEventPending:
		return "accepted"
	case delegation.CoordinatorEventClaimed:
		return "processing"
	case delegation.CoordinatorEventAcknowledged:
		return "completed"
	case delegation.CoordinatorEventFailed:
		return "failed"
	default:
		return status
	}
}

func coordinatorDeliveryMessages(state delegation.CoordinatorState, events map[string]delegation.CoordinatorEvent, chatID string) []coordinatorMessageView {
	var messages []coordinatorMessageView
	for _, delivery := range state.Deliveries {
		if !coordinatorChatMatches(delivery.DestinationChatID, chatID) {
			continue
		}
		event := events[delivery.EventID]
		messages = append(messages, coordinatorDeliveryMessage(delivery, event))
		if notification, ok := state.Notifications[delivery.ID]; ok && notification.Status == delegation.CoordinatorWakeSent &&
			notification.Report != "" && notification.DestinationChatID == delivery.DestinationChatID {
			messages = append(messages, coordinatorMessageView{ID: "notification-" + delivery.ID, Role: coordinatorAssistantRole, Kind: "coordinator_notification", Text: notification.Report, CreatedAt: notification.UpdatedAt, WorkID: event.WorkID})
		}
	}
	return messages
}

func coordinatorDeliveryMessage(delivery delegation.CoordinatorDelivery, event delegation.CoordinatorEvent) coordinatorMessageView {
	kind := delivery.Kind
	if event.Kind == delegation.CoordinatorEventTaskTransition && kind == "report" {
		kind = "task_report"
	}
	return coordinatorMessageView{
		ID: delivery.ID, Role: coordinatorAssistantRole, Text: delivery.Content, Kind: kind,
		CreatedAt: delivery.CreatedAt, ReplyID: delivery.ID, WorkID: event.WorkID,
		Revision: event.Revision, TargetWorkID: delivery.TargetWorkID, TargetRole: delivery.TargetRole,
		TargetBrief:      delivery.TargetBrief,
		SnapshotRevision: delivery.TargetRevision,
		TaskIDs:          append([]string(nil), delivery.TaskIDs...),
		RequiresDecision: delivery.Kind == coordinatorApprovalKind && delivery.ResolvedAt.IsZero() &&
			((event.WorkID != "" && event.Revision > 0) || delivery.TargetRevision != "") && delivery.TargetWorkID != "" && delivery.TargetRole != "",
		SkippedCount: event.SkippedCount,
	}
}
