package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
)

func TestCoordinatorConversationFiltersCardsAndReportsByChat(t *testing.T) {
	now := time.Now().UTC()
	state := delegation.CoordinatorState{
		Deliveries: map[string]delegation.CoordinatorDelivery{
			"legacy": {ID: "legacy", Content: "Legacy project card"},
			"main":   {ID: "main", DestinationChatID: delegation.CoordinatorChatMain, Content: "Main card"},
			"other":  {ID: "other", DestinationChatID: "other-chat", Content: "Private card"},
		},
		Notifications: map[string]delegation.CoordinatorNotification{
			"other": {DeliveryID: "other", DestinationChatID: "other-chat", Status: delegation.CoordinatorWakeSent, Report: "Private follow-up", UpdatedAt: now},
		},
	}
	main := coordinatorConversationForChat(state, delegation.CoordinatorChatMain)
	if len(main.Messages) != 2 || main.Messages[0].ID != "legacy" || main.Messages[1].ID != "main" {
		t.Fatalf("main chat saw wrong cards: %+v", main.Messages)
	}
	other := coordinatorConversationForChat(state, "other-chat")
	if len(other.Messages) != 2 || other.Messages[0].ID != "other" || other.Messages[1].ID != "notification-other" ||
		other.Messages[1].Role != "assistant" || other.Messages[1].Text != "Private follow-up" {
		t.Fatalf("other chat saw wrong cards or follow-up: %+v", other.Messages)
	}
}

func TestCoordinatorStateExposesReadOnlyBrokerAndHandoffReceipt(t *testing.T) {
	s := newCoordinatorViewerCore(t)
	store := s.coordinatorStore
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: coordinatorID}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueCoordinatorEvent(delegation.CoordinatorEvent{
		ID: "handoff-event", Kind: delegation.CoordinatorEventUserMessage, ConversationID: coordinatorID,
		Origin: delegation.CoordinatorHandoffOrigin, SourceChatID: delegation.CoordinatorChatMain,
		DestinationChatID: delegation.CoordinatorChatMain, Payload: json.RawMessage(`{"intent":"review"}`),
	}); err != nil {
		t.Fatal(err)
	}
	read := func() coordinatorConversationView {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, coordinatorStatePath, nil)
		request.Host = "127.0.0.1:8080"
		request.Header.Set("Origin", "http://127.0.0.1:8080")
		response := httptest.NewRecorder()
		s.handleCoordinatorState(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("state status = %d: %s", response.Code, response.Body.String())
		}
		var view coordinatorConversationView
		if err := json.NewDecoder(response.Body).Decode(&view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	before, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	queued := read()
	if queued.Broker.Status != delegation.CoordinatorBrokerStopped || len(queued.Messages) != 1 ||
		queued.Messages[0].Kind != "coordinator_handoff" || queued.Messages[0].Status != "queued" || !strings.Contains(queued.Messages[0].Text, "service is stopped") {
		t.Fatalf("stopped broker or queued handoff was not visible: %+v", queued)
	}
	after, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("Coordinator status read mutated project state")
	}

	if _, err := store.RecordCoordinatorAction(delegation.CoordinatorAction{
		ID: "action-1", EventID: "handoff-event", TaskID: "task-1", WorkID: "work-1", Role: "backend",
		Brief: "Review the approved task", Plan: "context/plan/current.md", Phase: "c1",
		DestinationChatID: delegation.CoordinatorChatMain,
	}); err != nil {
		t.Fatal(err)
	}
	dispatched := read()
	if len(dispatched.Messages) != 1 || dispatched.Messages[0].Status != "dispatched" || !strings.Contains(dispatched.Messages[0].Text, "task-1") {
		t.Fatalf("native receipt was not shown as dispatched: %+v", dispatched.Messages)
	}
	if _, err := store.RecordCoordinatorDelivery(delegation.CoordinatorDelivery{
		ID: "handoff-delivery", ConversationID: coordinatorID, EventID: "handoff-event",
		DestinationChatID: delegation.CoordinatorChatMain, Kind: "coordinator_dispatched", Content: "Started task task-1.",
	}); err != nil {
		t.Fatal(err)
	}
	delivered := read()
	if len(delivered.Messages) != 1 || delivered.Messages[0].ID != "handoff-delivery" || delivered.Messages[0].Text != "Started task task-1." {
		t.Fatalf("durable delivery was duplicated by the synthetic handoff message: %+v", delivered.Messages)
	}
}

func newCoordinatorViewer(t *testing.T) (*server, *httptest.Server) {
	t.Helper()
	s := newCoordinatorViewerCore(t)
	ts := httptest.NewServer(s.mux())
	t.Cleanup(ts.Close)
	return s, ts
}

func newCoordinatorViewerCore(t *testing.T) *server {
	t.Helper()
	root := t.TempDir()
	s, err := newServer(root)
	if err != nil {
		t.Fatal(err)
	}
	s.agentCommand = []string{"declared-agent", "acp"}
	s.delegationReadOnly = true
	s.coordinatorStore = delegation.NewStore(root)
	s.coordinatorTurn = func(_ context.Context, sessionID, prompt string) (string, string, error) {
		if prompt == "" {
			t.Error("coordinator prompt is empty")
		}
		if sessionID == "" {
			sessionID = "persistent-test-session"
		}
		return sessionID, `{"action":"report","reason":"Coordinator reply"}`, nil
	}
	return s
}

func TestCoordinatorMessageQueuesDurablyForTheProjectService(t *testing.T) {
	s := newCoordinatorViewerCore(t)
	request := httptest.NewRequest(http.MethodPost, coordinatorMessagePath, strings.NewReader(`{"request_id":"message-1","text":"What is the next approved task?"}`))
	request.Host = "127.0.0.1:8080"
	request.Header.Set("Origin", "http://127.0.0.1:8080")
	response := httptest.NewRecorder()
	s.handleCoordinatorMessage(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("message status = %d", response.Code)
	}
	var view coordinatorConversationView
	if err := json.NewDecoder(response.Body).Decode(&view); err != nil {
		t.Fatal(err)
	}
	if len(view.Messages) != 1 || view.Messages[0].Role != "user" || view.Messages[0].Status != "accepted" {
		t.Fatalf("unexpected persistent conversation: %+v", view.Messages)
	}
	state, err := s.coordinatorStore.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if state.Conversation.ID != coordinatorID || state.Conversation.SessionID != "" || state.Events[0].Status != delegation.CoordinatorEventPending {
		t.Fatalf("coordinator state was not durable: %+v", state)
	}
	read := httptest.NewRequest(http.MethodGet, coordinatorStatePath, nil)
	read.Host = "127.0.0.1:8080"
	read.Header.Set("Origin", "http://127.0.0.1:8080")
	readResponse := httptest.NewRecorder()
	s.handleCoordinatorState(readResponse, read)
	if readResponse.Code != http.StatusOK {
		t.Fatalf("state status = %d", readResponse.Code)
	}
	var reopened coordinatorConversationView
	if err := json.NewDecoder(readResponse.Body).Decode(&reopened); err != nil {
		t.Fatal(err)
	}
	if len(reopened.Messages) != 1 || reopened.Messages[0].ID != view.Messages[0].ID {
		t.Fatalf("conversation changed after re-read: %+v", reopened.Messages)
	}
}

func TestCoordinatorRetryRequeuesTerminalMessageWithSameEventID(t *testing.T) {
	s := newCoordinatorViewerCore(t)
	message := httptest.NewRequest(http.MethodPost, coordinatorMessagePath, strings.NewReader(`{"request_id":"message-retry","text":"Summarize task status"}`))
	message.Host = "127.0.0.1:8080"
	message.Header.Set("Origin", "http://127.0.0.1:8080")
	accepted := httptest.NewRecorder()
	s.handleCoordinatorMessage(accepted, message)
	var view coordinatorConversationView
	if err := json.NewDecoder(accepted.Body).Decode(&view); err != nil {
		t.Fatal(err)
	}
	eventID := view.Messages[0].ID
	now := time.Now().UTC()
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := s.coordinatorStore.ClaimCoordinatorEvent(eventID, "test", now.Add(time.Duration(attempt)*2*time.Minute), time.Minute); err != nil {
			t.Fatal(err)
		}
		if err := s.coordinatorStore.SetCoordinatorEventError(eventID, "provider timeout"); err != nil {
			t.Fatal(err)
		}
	}
	retry := httptest.NewRequest(http.MethodPost, coordinatorRetryPath, strings.NewReader(`{"event_id":"`+eventID+`"}`))
	retry.Host = "127.0.0.1:8080"
	retry.Header.Set("Origin", "http://127.0.0.1:8080")
	response := httptest.NewRecorder()
	s.handleCoordinatorRetry(response, retry)
	if response.Code != http.StatusOK {
		t.Fatalf("retry status = %d: %s", response.Code, response.Body.String())
	}
	if err := json.NewDecoder(response.Body).Decode(&view); err != nil {
		t.Fatal(err)
	}
	if len(view.Messages) != 1 || view.Messages[0].ID != eventID || view.Messages[0].Status != "accepted" {
		t.Fatalf("retry changed message identity or failed to requeue it: %+v", view.Messages)
	}
}

func TestCoordinatorChatApprovalDecisionUsesFrozenPlanSnapshot(t *testing.T) {
	s := newCoordinatorViewerCore(t)
	store := s.coordinatorStore
	conversation, err := ensureCoordinatorConversation(store)
	if err != nil {
		t.Fatal(err)
	}
	source := delegation.CoordinatorEvent{ID: "chat-source", Kind: delegation.CoordinatorEventUserMessage, ConversationID: conversation.ID, DestinationChatID: "main", Payload: json.RawMessage(`{"text":"Run the accepted check"}`)}
	if err := store.EnqueueCoordinatorEvent(source); err != nil {
		t.Fatal(err)
	}
	approval := delegation.CoordinatorDelivery{
		ID: "chat-approval", ConversationID: conversation.ID, EventID: source.ID, DestinationChatID: "main",
		Kind: coordinatorApprovalKind, Content: "Approve this check?", TargetWorkID: "c1", TargetRole: "backend",
		TargetBrief: "Run the accepted check", TargetPlan: "context/plan/current.md", TargetPhase: "Phase 1",
		TargetRoles: []string{"backend"}, TargetRevision: "plan-snapshot-sha256",
	}
	if _, err := store.RecordCoordinatorDelivery(approval); err != nil {
		t.Fatal(err)
	}
	body := `{"request_id":"decision-1","approval_id":"chat-approval","revision":0,"snapshot_revision":"plan-snapshot-sha256","decision":"approve"}`
	request := httptest.NewRequest(http.MethodPost, coordinatorDecisionPath, strings.NewReader(body))
	request.Host = "127.0.0.1:8080"
	request.Header.Set("Origin", "http://127.0.0.1:8080")
	response := httptest.NewRecorder()
	s.handleCoordinatorDecision(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("decision status = %d: %s", response.Code, response.Body.String())
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	decisionID := coordinatorChatEventID("decision", "main", "decision-1")
	if state.Deliveries[approval.ID].DecisionEventID != decisionID || state.Deliveries[approval.ID].ResolvedAt.IsZero() {
		t.Fatalf("chat approval decision was not durably bound: %+v", state.Deliveries[approval.ID])
	}
	for _, event := range state.Events {
		if event.ID == decisionID && (event.WorkID != "" || event.Revision != 0) {
			t.Fatalf("chat approval invented a source task revision: %+v", event)
		}
	}
}

func TestCoordinatorDecisionRequiresCurrentTaskRevisionAndBindsReply(t *testing.T) {
	s, ts := newCoordinatorViewer(t)
	store := s.coordinatorStore
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: coordinatorID}); err != nil {
		t.Fatal(err)
	}
	tasks := delegation.NewStore(s.root)
	if err := tasks.Create(delegation.Task{ID: "task-1", PlanReference: "context/plan/current.md", PlanPhase: "Phase 1", Deadline: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueCoordinatorEvent(delegation.CoordinatorEvent{ID: "approval-event", Kind: delegation.CoordinatorEventTaskTransition, ConversationID: coordinatorID, WorkID: "task-1", Revision: 1, Payload: json.RawMessage(`{"text":"Approval needed"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordCoordinatorDelivery(delegation.CoordinatorDelivery{
		ID: "approval-1", ConversationID: coordinatorID, EventID: "approval-event", Kind: "approval_required", Content: "Approve this task?",
		TargetWorkID: "work1", TargetRole: "backend", TargetBrief: "Review the approved checklist item.",
		TargetPlan: "context/plan/current.md", TargetPhase: "Phase 1", TargetRoles: []string{"backend"},
	}); err != nil {
		t.Fatal(err)
	}
	body := `{"request_id":"decision-1","approval_id":"approval-1","revision":1,"decision":"approve"}`
	response := post(t, ts, coordinatorDecisionPath, body, ts.URL)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("decision status = %d", response.StatusCode)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	delivery := state.Deliveries["approval-1"]
	if delivery.DecisionEventID != coordinatorEventID("decision", "decision-1") || delivery.ResolvedAt.IsZero() {
		t.Fatalf("decision was not bound to the approval: %+v", delivery)
	}
	var decisionEvent *delegation.CoordinatorEvent
	for i := range state.Events {
		if state.Events[i].ID == delivery.DecisionEventID {
			decisionEvent = &state.Events[i]
		}
	}
	if decisionEvent == nil || decisionEvent.WorkID != "task-1" || decisionEvent.Revision != 1 {
		t.Fatalf("decision event lost its task revision binding: %+v", decisionEvent)
	}
	var approvedSnapshot struct {
		WorkID string `json:"approved_work_id"`
		Role   string `json:"approved_role"`
		Brief  string `json:"approved_brief"`
		Plan   string `json:"approved_plan"`
		Phase  string `json:"approved_phase"`
	}
	if err := json.Unmarshal(decisionEvent.Payload, &approvedSnapshot); err != nil {
		t.Fatal(err)
	}
	if approvedSnapshot.WorkID != delivery.TargetWorkID || approvedSnapshot.Role != delivery.TargetRole || approvedSnapshot.Brief != delivery.TargetBrief || approvedSnapshot.Plan != delivery.TargetPlan || approvedSnapshot.Phase != delivery.TargetPhase {
		t.Fatalf("decision did not preserve the approved action snapshot: %+v", approvedSnapshot)
	}

	if err := tasks.Update("task-1", "advance", "advance task revision", func(task *delegation.Task) error { task.Status = delegation.TaskRunning; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueCoordinatorEvent(delegation.CoordinatorEvent{ID: "approval-event-2", Kind: delegation.CoordinatorEventTaskTransition, ConversationID: coordinatorID, WorkID: "task-1", Revision: 1, Payload: json.RawMessage(`{"text":"Stale approval"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordCoordinatorDelivery(delegation.CoordinatorDelivery{
		ID: "approval-2", ConversationID: coordinatorID, EventID: "approval-event-2", Kind: "approval_required", Content: "This is stale.",
		TargetWorkID: "work1", TargetRole: "backend", TargetBrief: "Review the approved checklist item.",
		TargetPlan: "context/plan/current.md", TargetPhase: "Phase 1", TargetRoles: []string{"backend"},
	}); err != nil {
		t.Fatal(err)
	}
	stale := post(t, ts, coordinatorDecisionPath, `{"request_id":"decision-2","approval_id":"approval-2","revision":1,"decision":"reject"}`, ts.URL)
	if stale.StatusCode != http.StatusConflict {
		t.Fatalf("stale decision status = %d, want conflict", stale.StatusCode)
	}
}

func TestCoordinatorScopeSelectsOnlyPendingItemsFromOneActivePlan(t *testing.T) {
	root := t.TempDir()
	planDir := filepath.Join(root, "context", "plan")
	if err := os.MkdirAll(planDir, 0o700); err != nil {
		t.Fatal(err)
	}
	plan := "---\nkind: plan\nstatus: active\n---\n## Phase 1 — Setup\n- [ ] Prepare the approved task <!-- c1 -->\n- [~] Work already in progress <!-- c2 -->\n\n## Phase 2 — Later\n- [ ] Do not select this yet <!-- c3 -->\n"
	if err := os.WriteFile(filepath.Join(planDir, "accepted.md"), []byte(plan), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &server{root: root, coordinatorRoles: []string{"backend"}}
	scope, err := s.coordinatorScope()
	if err != nil {
		t.Fatal(err)
	}
	if scope.Plan != "context/plan/accepted.md" || scope.Phase != "Phase 1 — Setup" || scope.Revision == "" || len(scope.Items) != 1 || scope.Items["c1"].Roles[0] != "backend" {
		t.Fatalf("unexpected authorized scope: %+v", scope)
	}
}

func TestCoordinatorStatusFactsRemainAvailableWithoutAnActivePlan(t *testing.T) {
	root := t.TempDir()
	if err := delegation.NewStore(root).Create(delegation.Task{
		ID: "status-task", Brief: "Review the parser", Status: delegation.TaskRunning, Deadline: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	s := &server{root: root}
	scope, err := s.coordinatorScope()
	if err != nil {
		t.Fatal(err)
	}
	if scope.Plan != coordinatorNoScope || len(scope.Items) != 0 || len(scope.TaskFacts) != 1 || scope.TaskFacts[0].ID != "status-task" || scope.TaskFacts[0].Status != string(delegation.TaskQueued) {
		t.Fatalf("status snapshot was coupled to dispatch scope: %+v", scope)
	}
}

func TestCoordinatorScopeSkipsPlanSymlinksOutsideProject(t *testing.T) {
	root := t.TempDir()
	planDir := filepath.Join(root, "context", "plan")
	if err := os.MkdirAll(planDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	plan := "---\nkind: plan\nstatus: active\n---\n## Phase 1 — Setup\n- [ ] Outside task <!-- c1 -->\n"
	if err := os.WriteFile(outside, []byte(plan), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(planDir, "linked.md")); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	s := &server{root: root, coordinatorRoles: []string{"backend"}}
	scope, err := s.coordinatorScope()
	if err != nil {
		t.Fatal(err)
	}
	if scope.Plan != "none" || len(scope.Items) != 0 {
		t.Fatalf("outside symlink entered coordinator scope: %+v", scope)
	}
}

func TestCoordinatorWorkerQueuesTaskTransitionsIdempotently(t *testing.T) {
	s, _ := newCoordinatorViewer(t)
	tasks := delegation.NewStore(s.root)
	if err := tasks.Create(delegation.Task{ID: "worker-task", Deadline: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	store := s.coordinatorStore
	if err := s.enqueueTaskTransitions(store); err != nil {
		t.Fatal(err)
	}
	if err := s.enqueueTaskTransitions(store); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Events) != 1 || state.Events[0].WorkID != "worker-task" || state.Events[0].Revision != 1 {
		t.Fatalf("initial task transition was not queued once: %+v", state.Events)
	}

	if err := tasks.Update("worker-task", "started", "Worker started", func(task *delegation.Task) error {
		task.Status = delegation.TaskRunning
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := tasks.Update("worker-task", "stopped", "Worker stopped", func(task *delegation.Task) error {
		task.Status = delegation.TaskCancelled
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.enqueueTaskTransitions(store); err != nil {
		t.Fatal(err)
	}
	state, err = store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Events) != 3 || state.Events[1].WorkID != "worker-task" || state.Events[1].Revision != 2 || state.Events[2].Revision != 3 {
		t.Fatalf("all unseen task transitions were not queued: %+v", state.Events)
	}
	var payload map[string]string
	if err := json.Unmarshal(state.Events[2].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["status"] != string(delegation.TaskCancelled) || payload["summary"] != "Worker stopped" {
		t.Fatalf("task transition payload = %+v", payload)
	}
	if err := s.processCoordinatorInbox(context.Background(), "worker-owner"); err != nil {
		t.Fatal(err)
	}
	state, err = store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Deliveries) != 3 || state.Events[0].Status != delegation.CoordinatorEventAcknowledged || state.Events[1].Status != delegation.CoordinatorEventAcknowledged || state.Events[2].Status != delegation.CoordinatorEventAcknowledged {
		t.Fatalf("background coordinator did not process both durable transitions: events=%+v deliveries=%+v", state.Events, state.Deliveries)
	}
	view := coordinatorConversation(state)
	if len(view.Messages) != 3 || view.Messages[0].Role != "assistant" || view.Messages[0].Kind != "task_report" {
		t.Fatalf("task event stream leaked into the user transcript or lost its report label: %+v", view.Messages)
	}
}

func TestCoordinatorWorkerUsesStatusCapturedForEachTransition(t *testing.T) {
	s, _ := newCoordinatorViewer(t)
	tasks := delegation.NewStore(s.root)
	if err := tasks.Create(delegation.Task{ID: "transition-task", Status: delegation.TaskQueued, Deadline: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := tasks.Update("transition-task", "attempt_failed", "worker attempt failed", func(task *delegation.Task) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.enqueueTaskTransitions(s.coordinatorStore); err != nil {
		t.Fatal(err)
	}
	if err := tasks.Update("transition-task", "principal_failed", "task failed", func(task *delegation.Task) error {
		task.Status = delegation.TaskFailed
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.enqueueTaskTransitions(s.coordinatorStore); err != nil {
		t.Fatal(err)
	}
	state, err := s.coordinatorStore.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]string
	for _, event := range state.Events {
		if event.WorkID != "transition-task" {
			continue
		}
		var payload map[string]string
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		got = append(got, payload)
	}
	if len(got) != 2 || got[0]["event"] != "attempt_failed" || got[0]["status"] != string(delegation.TaskQueued) || got[1]["status"] != string(delegation.TaskFailed) {
		t.Fatalf("transition payloads = %#v", got)
	}
}
