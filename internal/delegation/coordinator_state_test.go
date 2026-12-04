package delegation

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCoordinatorStateSurvivesStoreRestart(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "project-chat", SessionID: "acp-session-1"}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueCoordinatorEvent(CoordinatorEvent{ID: "user-event-1", Kind: CoordinatorEventUserMessage, ConversationID: "project-chat", Payload: json.RawMessage(`{"text":"start two tasks"}`)}); err != nil {
		t.Fatal(err)
	}
	action := CoordinatorAction{ID: "dispatch-1", EventID: "user-event-1", TaskID: "task-1", WorkID: "c4", Role: "backend", Brief: "Implement approved work", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"backend"}, Capabilities: []string{"file-write"}}
	if _, err := store.RecordCoordinatorAction(action); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordCoordinatorAction(action); err != nil {
		t.Fatal(err)
	}
	conflict := action
	conflict.Brief = "Changed after the action receipt"
	if _, err := store.RecordCoordinatorAction(conflict); err == nil {
		t.Fatal("an action receipt was reused for a different brief")
	}
	conflict = action
	conflict.WorkID = "c5"
	if _, err := store.RecordCoordinatorAction(conflict); err == nil {
		t.Fatal("an action receipt was reused for a different work item")
	}
	delivery, err := store.RecordCoordinatorDelivery(CoordinatorDelivery{ID: "reply-1", ConversationID: "project-chat", EventID: "user-event-1", Content: "Started task-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkCoordinatorDeliveryPublished(delivery.ID, time.Now()); err != nil {
		t.Fatal(err)
	}

	restarted, err := NewStore(root).ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if restarted.Conversation.ID != "project-chat" || restarted.Conversation.SessionID != "acp-session-1" {
		t.Fatalf("conversation identity was not recovered: %+v", restarted.Conversation)
	}
	if len(restarted.Events) != 1 || restarted.Events[0].Status != CoordinatorEventPending {
		t.Fatalf("unhandled event was not recovered: %+v", restarted.Events)
	}
	recoveredAction := restarted.Actions["dispatch-1"]
	if recoveredAction.TaskID != "task-1" || recoveredAction.WorkID != "c4" || recoveredAction.Brief != "Implement approved work" || recoveredAction.Role != "backend" || recoveredAction.Plan != "plan.md" || recoveredAction.Phase != "Phase 1" {
		t.Fatalf("action snapshot was not recovered: %+v", recoveredAction)
	}
	if restarted.Deliveries["reply-1"].PublishedAt.IsZero() {
		t.Fatal("delivery receipt was not persisted")
	}
}

func TestCoordinatorStateWithoutTaskReservationsRemainsReadable(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := os.MkdirAll(store.Root(), 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := []byte(`{"schema_version":1,"conversation":{"id":"conversation"},"events":[],"actions":{},"deliveries":{},"notifications":{}}`)
	if err := os.WriteFile(filepath.Join(store.Root(), "coordinator.json"), legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if state.Conversation.ID != "conversation" || state.TaskReservations == nil || len(state.TaskReservations) != 0 {
		t.Fatalf("legacy coordinator state = %+v", state)
	}
}

func TestCoordinatorStateReadsLegacySchemaWithoutNewFields(t *testing.T) {
	store := NewStore(t.TempDir())
	legacy := `{"schema_version":1,"conversation":{"id":"project-chat"},"events":[{"id":"legacy-event","kind":"task_transition","conversation_id":"project-chat","status":"pending"}]}`
	if err := os.MkdirAll(store.Root(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.Root(), "coordinator.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if state.Conversation.ID != "project-chat" || len(state.Events) != 1 || state.Events[0].ID != "legacy-event" {
		t.Fatalf("legacy Coordinator state was not preserved: %+v", state)
	}
	if state.Actions == nil || state.Deliveries == nil || state.Notifications == nil {
		t.Fatalf("legacy state maps were not normalized: %+v", state)
	}
}

func TestCoordinatorEventClaimGenerationFencesStaleWorker(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "project-chat"}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueCoordinatorEvent(CoordinatorEvent{ID: "task-event-1", Kind: CoordinatorEventTaskTransition, ConversationID: "project-chat", WorkID: "task-1", Revision: 4}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	first, err := store.ClaimCoordinatorEvent("task-event-1", "coordinator-a", now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetCoordinatorEventError("task-event-1", "provider timeout"); err != nil {
		t.Fatal(err)
	}
	failed, err := store.ReadCoordinatorState()
	if err != nil || failed.Events[0].LastError != "provider timeout" {
		t.Fatalf("failed turn was not persisted: %+v, %v", failed.Events, err)
	}
	if _, err := store.ClaimCoordinatorEvent("task-event-1", "coordinator-b", now.Add(30*time.Second), time.Minute); err == nil {
		t.Fatal("active event claim was stolen")
	}
	if err := store.AcknowledgeCoordinatorEvent("task-event-1", first.ClaimGeneration, now.Add(2*time.Minute)); err == nil {
		t.Fatal("expired coordinator claim acknowledged an event")
	}
	second, err := store.ClaimCoordinatorEvent("task-event-1", "coordinator-b", now.Add(2*time.Minute), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if second.ClaimGeneration != first.ClaimGeneration+1 {
		t.Fatalf("claim generation = %d, want %d", second.ClaimGeneration, first.ClaimGeneration+1)
	}
	if second.LastError != "" {
		t.Fatalf("retry claim retained old error: %q", second.LastError)
	}
	if err := store.AcknowledgeCoordinatorEvent("task-event-1", first.ClaimGeneration, now.Add(2*time.Minute)); err == nil {
		t.Fatal("stale coordinator acknowledged a reclaimed event")
	}
	if err := store.AcknowledgeCoordinatorEvent("task-event-1", second.ClaimGeneration, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimCoordinatorEvent("task-event-1", "coordinator-c", now.Add(4*time.Minute), time.Minute); err == nil {
		t.Fatal("acknowledged event was claimed again")
	}
}

func TestCoordinatorTerminalFailureCanRetryWithSameDurableIdentity(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "project-chat"}); err != nil {
		t.Fatal(err)
	}
	event := CoordinatorEvent{ID: "user-event-retry", Kind: CoordinatorEventUserMessage, ConversationID: "project-chat", Payload: json.RawMessage(`{"text":"hello"}`)}
	if err := store.EnqueueCoordinatorEvent(event); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := store.ClaimCoordinatorEvent(event.ID, "coordinator", now.Add(time.Duration(attempt)*2*time.Minute), time.Minute); err != nil {
			t.Fatal(err)
		}
		if err := store.SetCoordinatorEventError(event.ID, "provider timeout"); err != nil {
			t.Fatal(err)
		}
	}
	state, err := store.ReadCoordinatorState()
	if err != nil || state.Events[0].Status != CoordinatorEventFailed || state.Events[0].Attempts != 3 {
		t.Fatalf("event did not reach a visible terminal failure: %+v, %v", state.Events, err)
	}
	if err := store.RetryCoordinatorEvent(event.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueCoordinatorEvent(event); err != nil {
		t.Fatal(err)
	}
	state, err = store.ReadCoordinatorState()
	if err != nil || len(state.Events) != 1 || state.Events[0].ID != event.ID || state.Events[0].Status != CoordinatorEventPending || state.Events[0].Attempts != 0 {
		t.Fatalf("retry did not preserve the request identity and reset its bounded attempt count: %+v, %v", state.Events, err)
	}
}

func TestCoordinatorEventRetryIsIdempotentAndConflictIsAtomic(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "project-chat"}); err != nil {
		t.Fatal(err)
	}
	event := CoordinatorEvent{ID: "user-event-1", Kind: CoordinatorEventUserMessage, ConversationID: "project-chat", Payload: json.RawMessage(`{"text":"hello"}`)}
	if err := store.EnqueueCoordinatorEvent(event); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueCoordinatorEvent(event); err != nil {
		t.Fatalf("same event retry failed: %v", err)
	}
	conflict := event
	conflict.Payload = json.RawMessage(`{"text":"different"}`)
	if err := store.EnqueueCoordinatorEvent(conflict); err == nil {
		t.Fatal("event ID reuse with changed payload was accepted")
	}
	state, err := store.ReadCoordinatorState()
	if err != nil || len(state.Events) != 1 || string(state.Events[0].Payload) != string(event.Payload) {
		t.Fatalf("conflicting retry changed durable state: %+v, %v", state, err)
	}
}

func TestInternalTaskEventRetryConflictAndDisposition(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	scope := internalTestScope("assignment-1")
	if err := store.EnqueueInternalTaskEvent("timer-occurrence-1", "timer", "assignment-1", "backend", scope); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueInternalTaskEvent("timer-occurrence-1", "timer", "assignment-1", "backend", scope); err != nil {
		t.Fatalf("identical retry failed: %v", err)
	}
	if err := store.EnqueueInternalTaskEvent("timer-occurrence-1", "other", "assignment-1", "backend", scope); err == nil {
		t.Fatal("conflicting reuse of event ID was accepted")
	}
	changedScope := internalTestScope("assignment-1")
	changedItem := changedScope.Items["assignment-1"]
	changedItem.Brief = "Changed after event creation"
	changedScope.Items["assignment-1"] = changedItem
	if err := store.EnqueueInternalTaskEvent("timer-occurrence-1", "timer", "assignment-1", "backend", changedScope); err == nil {
		t.Fatal("retry with a changed assignment snapshot was accepted")
	}
	if err := store.EnqueueInternalTaskEvent("timer-occurrence-2", "timer", "assignment-1", "reviewer", scope); err == nil {
		t.Fatal("event with a role outside the assignment was accepted")
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 1 || events[0].Status != CoordinatorEventPending || events[0].Producer != "timer" {
		t.Fatalf("event ledger = %+v, %v", events, err)
	}
	restarted := &Store{root: store.Root()}
	recovered, err := restarted.CoordinatorEvents()
	if err != nil || len(recovered) != 1 || recovered[0].Status != CoordinatorEventPending || recovered[0].ID != "timer-occurrence-1" {
		t.Fatalf("pending event did not survive store restart: %+v, %v", recovered, err)
	}
}

func TestCoordinatorHandoffBindsHostIdentityAndValidatesMandate(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "project-chat"}); err != nil {
		t.Fatal(err)
	}
	scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{
		"c1": {ID: "c1", Brief: "Implement approved service work", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"backend"}, Capabilities: []string{"file-write"}},
	}}
	request := CoordinatorHandoffRequest{
		RequestID: "call-1", SourceChatID: "chat-main", SourceMessageID: "turn-7",
		Intent: "Run the approved service work in the background.",
		Items:  []CoordinatorDispatchItem{{WorkID: "c1", Role: "backend"}},
	}
	event, err := store.EnqueueCoordinatorHandoff("project-chat", request, scope)
	if err != nil {
		t.Fatal(err)
	}
	if event.Origin != CoordinatorHandoffOrigin || event.SourceChatID != request.SourceChatID || event.SourceMessageID != request.SourceMessageID || event.DestinationChatID != request.SourceChatID {
		t.Fatalf("handoff source or destination was not host-bound: %+v", event)
	}
	if retry, err := store.EnqueueCoordinatorHandoff("project-chat", request, scope); err != nil || retry.ID != event.ID {
		t.Fatalf("same handoff retry = %+v, %v", retry, err)
	}
	changed := request
	changed.Intent = "A different intent with the same request ID."
	if _, err := store.EnqueueCoordinatorHandoff("project-chat", changed, scope); err == nil {
		t.Fatal("handoff request ID reuse with changed content was accepted")
	}
	for _, invalid := range []CoordinatorHandoffRequest{
		{RequestID: "call-2", SourceChatID: "chat-main", SourceMessageID: "turn-8", Intent: "out of scope", Items: []CoordinatorDispatchItem{{WorkID: "unknown", Role: "backend"}}},
		{RequestID: "call-3", SourceChatID: "chat-main", SourceMessageID: "turn-9", Intent: "wrong role", Items: []CoordinatorDispatchItem{{WorkID: "c1", Role: "principal"}}},
	} {
		if _, err := store.EnqueueCoordinatorHandoff("project-chat", invalid, scope); err == nil {
			t.Fatalf("invalid handoff was accepted: %+v", invalid)
		}
	}
}

func TestCoordinatorCancelledEventCannotBeClaimed(t *testing.T) {
	store := NewStore(t.TempDir())
	seedCoordinatorEvent(t, store, "cancelled-event", CoordinatorEventUserMessage)
	now := time.Now().UTC()
	if err := store.CancelCoordinatorEvent("cancelled-event", "revoked", now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimCoordinatorEvent("cancelled-event", "worker-a", now, time.Minute); err == nil {
		t.Fatal("cancelled event was claimed")
	}
}

func TestCoordinatorWakeStateIsDurableAndNeverRetriesUncertainSubmission(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "project-chat"}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueCoordinatorEvent(CoordinatorEvent{ID: "report-event", Kind: CoordinatorEventTaskTransition, ConversationID: "project-chat", DestinationChatID: "chat-main", Payload: json.RawMessage(`{"event":"result_ready"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordCoordinatorDelivery(CoordinatorDelivery{ID: "report-delivery", ConversationID: "project-chat", EventID: "report-event", Kind: "report", DestinationChatID: "chat-main", Content: "The task completed."}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordCoordinatorDelivery(CoordinatorDelivery{ID: "report-delivery", ConversationID: "project-chat", EventID: "report-event", Kind: "report", DestinationChatID: "chat-main", Content: "The task completed."}); err != nil {
		t.Fatalf("idempotent delivery retry failed: %v", err)
	}
	now := time.Now().UTC()
	claimed, err := store.ClaimCoordinatorNotification("report-delivery", "viewer-a", "provider-session-1", now, time.Minute)
	if err != nil || claimed.Status != CoordinatorWakeClaimed || claimed.Attempts != 1 {
		t.Fatalf("first wake claim = %+v, %v", claimed, err)
	}
	if err := store.SetCoordinatorNotificationOutcome(claimed.DeliveryID, "viewer-a", claimed.Generation, CoordinatorWakeRetry, "prompt was not submitted", now); err != nil {
		t.Fatal(err)
	}
	debugState, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if got := debugState.Deliveries["report-delivery"]; got.DestinationChatID != "chat-main" || got.Kind != "report" {
		t.Fatalf("delivery changed after retry outcome: %+v; wake=%+v", got, debugState.Notifications["report-delivery"])
	}
	if got := debugState.Notifications["report-delivery"]; got.Status != CoordinatorWakeRetry || got.DestinationChatID != "chat-main" {
		t.Fatalf("wake did not enter retry: %+v", got)
	}
	claimed, err = NewStore(root).ClaimCoordinatorNotification("report-delivery", "viewer-b", "provider-session-1", now.Add(time.Second), time.Minute)
	if err != nil || claimed.Attempts != 2 {
		t.Fatalf("known pre-submit retry claim = %+v, %v", claimed, err)
	}
	if err := store.SetCoordinatorNotificationOutcome(claimed.DeliveryID, "viewer-b", claimed.Generation, CoordinatorWakeUncertain, "connection ended during submission", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimCoordinatorNotification("report-delivery", "viewer-c", "provider-session-1", now.Add(2*time.Minute), time.Minute); err == nil {
		t.Fatal("uncertain notification was submitted a second time")
	}
	restarted, err := NewStore(root).ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if got := restarted.Notifications["report-delivery"]; got.Status != CoordinatorWakeUncertain || got.Attempts != 2 || got.DestinationChatID != "chat-main" {
		t.Fatalf("wake state was not durable: %+v", got)
	}
	if restarted.Deliveries["report-delivery"].Content != "The task completed." {
		t.Fatal("notification state changed the visible delivery card")
	}
}

func TestCoordinatorStateCorruptionAndIdentityConflictFailClosed(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "project-chat"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "other-chat"}); err == nil {
		t.Fatal("conversation identity change was accepted")
	}
	path := filepath.Join(store.Root(), "coordinator.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadCoordinatorState(); err == nil {
		t.Fatal("corrupt coordinator state was accepted")
	}
}
