package delegation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func internalTestScope(workID string) CoordinatorScope {
	return CoordinatorScope{Plan: "plan.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{
		workID: {ID: workID, Brief: "Run the assigned check", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"backend"}},
	}}
}

func internalTestScopeWithRoles(workID string, roles ...string) CoordinatorScope {
	scope := internalTestScope(workID)
	item := scope.Items[workID]
	item.Roles = append([]string(nil), roles...)
	scope.Items[workID] = item
	return scope
}

func seedHistoricalInternalAction(t *testing.T, store *Store, eventID, role, taskID string, scope CoordinatorScope, receipt bool) {
	t.Helper()
	item := scope.Items["assignment"]
	if err := store.EnqueueInternalTaskEvent(eventID, "timer", item.ID, role, scope); err != nil {
		t.Fatal(err)
	}
	if err := store.updateCoordinatorState(func(state *CoordinatorState) error {
		if receipt {
			for i := range state.Events {
				if state.Events[i].ID == eventID {
					state.Events[i].Status = CoordinatorEventAdmitted
					state.Events[i].TaskID = taskID
					state.Events[i].AcknowledgedAt = time.Now().UTC()
				}
			}
		}
		action := coordinatorAction(coordinatorActionID(eventID), eventID, taskID, item, role)
		state.Actions[action.ID] = action
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func createInternalTaskFixture(t *testing.T, store *Store, item CoordinatorWorkItem, role, taskID string) {
	t.Helper()
	if err := store.Create(Task{
		ID: taskID, Role: role, Brief: item.Brief, PlanReference: item.Plan, PlanPhase: item.Phase,
		RequiredCapabilities: append([]string(nil), item.Capabilities...), Deadline: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCoordinatorRuntimeDispatchUsesHostScopeAndReplaysStableTask(t *testing.T) {
	store := NewStore(t.TempDir())
	seedCoordinatorEvent(t, store, "event1", CoordinatorEventUserMessage)
	var dispatches []string
	runtime := coordinatorTestRuntime(store, `{"action":"dispatch","work_id":"work1","role":"backend"}`, func(_ context.Context, taskID string, item CoordinatorWorkItem, role string) error {
		dispatches = append(dispatches, fmt.Sprintf("%s:%s:%s:%s", taskID, item.ID, item.Brief, role))
		return nil
	})
	scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 2", Items: map[string]CoordinatorWorkItem{
		"work1": {ID: "work1", Brief: "Implement the listed coordinator runtime.", Plan: "plan.md", Phase: "Phase 2", Roles: []string{"backend"}, Capabilities: []string{"file-read"}},
	}}
	if err := runtime.Process(context.Background(), "event1", scope); err != nil {
		t.Fatal(err)
	}
	if got := len(dispatches); got != 1 {
		t.Fatalf("dispatch count = %d, want 1", got)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	receipt := state.Actions[coordinatorActionID("event1")]
	if receipt.TaskID == "" || dispatches[0] != receipt.TaskID+":work1:Implement the listed coordinator runtime.:backend" {
		t.Fatalf("dispatch did not use the stable task receipt and host brief: %#v %q", receipt, dispatches[0])
	}
	if receipt.TaskID != coordinatorTaskID(coordinatorActionID("event1")) {
		t.Fatalf("task id = %q, want stable event action mapping %q", receipt.TaskID, coordinatorTaskID(coordinatorActionID("event1")))
	}
}

func TestCoordinatorHandoffRevalidatesTheWholeFrozenBatchBeforeDispatch(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	scope := CoordinatorScope{Plan: "context/plan/current.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{}}
	for _, id := range []string{"c1", "c2"} {
		scope.Items[id] = CoordinatorWorkItem{ID: id, Brief: "Approved work", Plan: scope.Plan, Phase: scope.Phase, Roles: []string{"backend"}}
	}
	event, err := store.EnqueueCoordinatorHandoff("projectbot", CoordinatorHandoffRequest{
		RequestID: "request-1", SourceChatID: "main", SourceMessageID: "message-1", Intent: "Start both approved items",
		Items: []CoordinatorDispatchItem{{WorkID: "c1", Role: "backend"}, {WorkID: "c2", Role: "backend"}},
	}, scope)
	if err != nil {
		t.Fatal(err)
	}
	changed := scope.Items["c2"]
	changed.Brief = "New brief that was never submitted"
	scope.Items["c2"] = changed
	runtime := coordinatorTestRuntime(store, "", func(context.Context, string, CoordinatorWorkItem, string) error {
		t.Fatal("an item was dispatched before the whole batch was validated")
		return nil
	})
	if err := runtime.Process(context.Background(), event.ID, scope); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Actions) != 0 || state.Deliveries[coordinatorDeliveryID(event.ID)].DestinationChatID != "main" {
		t.Fatalf("scope rejection must be visible only in its destination: %+v", state)
	}
}

func TestCoordinatorRuntimeUsesConversationalReply(t *testing.T) {
	store := NewStore(t.TempDir())
	seedCoordinatorEvent(t, store, "event-reply", CoordinatorEventUserMessage)
	runtime := coordinatorTestRuntime(store, `{"action":"report","reply":"There are two tasks awaiting review."}`, nil)
	if err := runtime.Process(context.Background(), "event-reply", CoordinatorScope{Plan: "plan.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{}}); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if got := state.Deliveries[coordinatorDeliveryID("event-reply")].Content; got != "There are two tasks awaiting review." {
		t.Fatalf("reply = %q", got)
	}
}

func TestCoordinatorChatApprovalBindsPlanSnapshotAndRevalidatesBeforeDispatch(t *testing.T) {
	for _, stale := range []bool{false, true} {
		name := "current"
		if stale {
			name = "stale"
		}
		t.Run(name, func(t *testing.T) {
			store := NewStore(t.TempDir())
			if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
				t.Fatal(err)
			}
			source := CoordinatorEvent{ID: "chat-source", Kind: CoordinatorEventUserMessage, ConversationID: "conversation", DestinationChatID: "main", Payload: json.RawMessage(`{"text":"Run this check"}`)}
			if err := store.EnqueueCoordinatorEvent(source); err != nil {
				t.Fatal(err)
			}
			scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 1", Revision: "snapshot-one", Items: map[string]CoordinatorWorkItem{
				"c1": {ID: "c1", Brief: "Run the accepted check", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"backend"}},
			}}
			turns := 0
			dispatches := 0
			runtime := coordinatorTestRuntime(store, `{"action":"approval_required","reply":"Please approve this check.","work_id":"c1","role":"backend"}`, func(context.Context, string, CoordinatorWorkItem, string) error {
				dispatches++
				return nil
			})
			runtime.Turn = func(context.Context, string, string) (string, string, error) {
				turns++
				if turns == 1 {
					return "session", `{"action":"approval_required","reply":"Please approve this check.","work_id":"c1","role":"backend"}`, nil
				}
				return "session", `{"action":"report","reply":"Decision received."}`, nil
			}
			if err := runtime.Process(context.Background(), source.ID, scope); err != nil {
				t.Fatal(err)
			}
			state, err := store.ReadCoordinatorState()
			if err != nil {
				t.Fatal(err)
			}
			approval := state.Deliveries[coordinatorDeliveryID(source.ID)]
			if approval.TargetRevision != scope.Revision || approval.TargetWorkID != "c1" {
				t.Fatalf("approval was not bound to the host snapshot: %+v", approval)
			}
			payload, err := json.Marshal(map[string]any{
				"text": "User decision: approve", "decision": "approve", "reply_to": approval.ID,
				"approved_work_id": approval.TargetWorkID, "approved_role": approval.TargetRole,
				"approved_brief": approval.TargetBrief, "approved_plan": approval.TargetPlan,
				"approved_phase": approval.TargetPhase, "approved_roles": approval.TargetRoles,
				"approved_capabilities": approval.TargetCapabilities, "approved_snapshot_revision": approval.TargetRevision,
			})
			if err != nil {
				t.Fatal(err)
			}
			decision := CoordinatorEvent{ID: "chat-decision", Kind: CoordinatorEventUserMessage, ConversationID: "conversation", DestinationChatID: "main", Payload: payload}
			if err := store.ResolveCoordinatorApproval(approval.ID, decision, time.Now()); err != nil {
				t.Fatal(err)
			}
			runtime.RefreshScope = func() (CoordinatorScope, error) {
				current := scope
				if stale {
					current.Revision = "snapshot-two"
				}
				return current, nil
			}
			if err := runtime.Process(context.Background(), decision.ID, scope); err != nil {
				t.Fatal(err)
			}
			state, err = store.ReadCoordinatorState()
			if err != nil {
				t.Fatal(err)
			}
			if stale {
				if dispatches != 0 || !strings.Contains(state.Deliveries[coordinatorDeliveryID(decision.ID)].Content, "snapshot changed") {
					t.Fatalf("stale plan snapshot dispatched or was not reported: dispatches=%d deliveries=%+v", dispatches, state.Deliveries)
				}
			} else if dispatches != 1 {
				t.Fatalf("current plan snapshot dispatch count = %d, want 1", dispatches)
			}
		})
	}
}

func TestCoordinatorPromptCarriesReadOnlyHostTaskFactsWithoutAuthority(t *testing.T) {
	scope := CoordinatorScope{
		Plan: "none", Phase: "none", Items: map[string]CoordinatorWorkItem{},
		GuidanceRoot: "/project/.sdt/agent/coordinator-context/approved-revision",
		TaskFacts:    []CoordinatorTaskFact{{ID: "task-7", Brief: "Review the parser", Status: "running", Plan: "context/plan/current.md"}},
	}
	prompt, err := coordinatorPrompt(CoordinatorEvent{ID: "status-question", Kind: CoordinatorEventUserMessage, Payload: json.RawMessage(`{"text":"Which task is running?"}`)}, scope)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, `"id":"task-7"`) || !strings.Contains(prompt, "read-only host task facts") ||
		!strings.Contains(prompt, scope.GuidanceRoot) || !strings.Contains(prompt, "frozen AGENTS.md") {
		t.Fatalf("host facts or their authority boundary are absent from prompt: %s", prompt)
	}
}

func TestCoordinatorRuntimeDispatchesMultipleItemsWithStableReceipts(t *testing.T) {
	store := NewStore(t.TempDir())
	seedCoordinatorEvent(t, store, "event-batch", CoordinatorEventUserMessage)
	var got []string
	output := `{"action":"dispatch","reply":"I assigned both checks.","items":[{"work_id":"one","role":"backend"},{"work_id":"two","role":"frontend"}]}`
	runtime := coordinatorTestRuntime(store, output, func(_ context.Context, taskID string, item CoordinatorWorkItem, role string) error {
		got = append(got, taskID+":"+item.ID+":"+role)
		return nil
	})
	scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{
		"one": {ID: "one", Brief: "First", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"backend"}},
		"two": {ID: "two", Brief: "Second", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"frontend"}},
	}}
	if err := runtime.Process(context.Background(), "event-batch", scope); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d dispatches", len(got))
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Actions) != 2 {
		t.Fatalf("got %d action receipts", len(state.Actions))
	}
	if state.Actions[coordinatorChildActionID("event-batch", "one")].WorkID != "one" || state.Actions[coordinatorChildActionID("event-batch", "two")].WorkID != "two" {
		t.Fatalf("missing stable per-item receipts: %#v", state.Actions)
	}
	if got := state.Deliveries[coordinatorDeliveryID("event-batch")].Content; got != "I assigned both checks." {
		t.Fatalf("delivery = %q", got)
	}
}

func TestInternalEventDispatchDoesNotRunConversationAndPersistsAdmission(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	scope := internalTestScope("assignment")
	if err := store.EnqueueInternalTaskEvent("internal-dispatch", "timer", "assignment", "backend", scope); err != nil {
		t.Fatal(err)
	}
	// Reopen the project store to model a broker restart before admission.
	store = &Store{root: store.Root()}
	dispatches := 0
	runtime := CoordinatorRuntime{
		Store: store, Owner: "test", Lease: time.Minute,
		Dispatch: func(_ context.Context, taskID string, _ CoordinatorWorkItem, _ string) error {
			dispatches++
			fingerprint, err := coordinatorAssignmentFingerprint(scope, scope.Items["assignment"])
			if err != nil {
				t.Fatal(err)
			}
			if taskID != coordinatorInternalTaskID(fingerprint, "backend") {
				t.Fatalf("unstable task id %q", taskID)
			}
			return nil
		},
	}
	if err := runtime.ProcessInternalEvent(context.Background(), "internal-dispatch", scope); err != nil {
		t.Fatal(err)
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 1 || events[0].Status != CoordinatorEventAdmitted || events[0].TaskID == "" {
		t.Fatalf("internal event disposition = %+v, %v", events, err)
	}
	if dispatches != 1 {
		t.Fatalf("dispatches = %d, want 1", dispatches)
	}
}

func TestInternalEventRecoveryAfterDispatchBeforeReceiptUsesStableTaskID(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	scope := internalTestScope("assignment")
	if err := store.EnqueueInternalTaskEvent("internal-recovery", "timer", "assignment", "backend", scope); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	claimed, err := store.ClaimCoordinatorEvent("internal-recovery", "old-worker", now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	runtime := CoordinatorRuntime{Store: store, Owner: "new-worker", Lease: time.Minute, Now: func() time.Time { return now.Add(2 * time.Minute) }}
	runtime.Dispatch = func(_ context.Context, taskID string, _ CoordinatorWorkItem, _ string) error {
		ids = append(ids, taskID)
		return nil
	}
	fingerprint, err := coordinatorAssignmentFingerprint(scope, scope.Items["assignment"])
	if err != nil {
		t.Fatal(err)
	}
	taskID := coordinatorInternalTaskID(fingerprint, "backend")
	if _, err := runtime.dispatchActionWithTaskID(context.Background(), claimed, scope.Items["assignment"], "backend", coordinatorActionID(claimed.ID), taskID); err != nil {
		t.Fatal(err)
	}
	if err := runtime.ProcessInternalEvent(context.Background(), claimed.ID, scope); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != ids[1] {
		t.Fatalf("replayed task IDs = %v", ids)
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 1 || events[0].Status != CoordinatorEventAdmitted || events[0].TaskID != ids[0] {
		t.Fatalf("recovered event = %+v, %v", events, err)
	}
}

func TestInternalEventRejectsAssignmentOutsideCurrentScope(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	origin := internalTestScope("removed-assignment")
	if err := store.EnqueueInternalTaskEvent("internal-stale", "timer", "removed-assignment", "backend", origin); err != nil {
		t.Fatal(err)
	}
	runtime := CoordinatorRuntime{Store: store, Owner: "test", Lease: time.Minute, Dispatch: func(context.Context, string, CoordinatorWorkItem, string) error {
		t.Fatal("unauthorized assignment was dispatched")
		return nil
	}}
	err := runtime.ProcessInternalEvent(context.Background(), "internal-stale", CoordinatorScope{Plan: "plan.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{}})
	if err != nil {
		t.Fatal(err)
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 1 || events[0].Status != CoordinatorEventRejected || !strings.Contains(events[0].LastError, "current approved scope") {
		t.Fatalf("rejected event = %+v, %v", events, err)
	}
}

func TestInternalEventRejectsReusedChecklistIDFromDifferentPlan(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	origin := CoordinatorScope{Plan: "plan-original.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{
		"c1": {ID: "c1", Brief: "Original assignment", Plan: "plan-original.md", Phase: "Phase 1", Roles: []string{"backend"}},
	}}
	if err := store.EnqueueInternalTaskEvent("internal-origin-plan", "timer", "c1", "backend", origin); err != nil {
		t.Fatal(err)
	}
	dispatches := 0
	runtime := CoordinatorRuntime{Store: store, Owner: "test", Lease: time.Minute, Dispatch: func(context.Context, string, CoordinatorWorkItem, string) error {
		dispatches++
		return nil
	}}
	// This plan reused c1 for unrelated work after the event was queued.
	current := CoordinatorScope{Plan: "plan-new.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{
		"c1": {ID: "c1", Brief: "Different assignment", Plan: "plan-new.md", Phase: "Phase 1", Roles: []string{"backend"}},
	}}
	if err := runtime.ProcessInternalEvent(context.Background(), "internal-origin-plan", current); err != nil {
		t.Fatal(err)
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 1 || events[0].Status != CoordinatorEventRejected {
		t.Fatalf("reused checklist ID disposition = %+v, %v", events, err)
	}
	if dispatches != 0 {
		t.Fatalf("dispatches = %d, want 0 for a changed assignment snapshot", dispatches)
	}
}

func TestLegacyInternalEventWithoutOriginFingerprintIsRejected(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	if err := store.updateCoordinatorState(func(state *CoordinatorState) error {
		state.Events = append(state.Events, CoordinatorEvent{
			ID: "legacy-internal", Kind: CoordinatorEventInternalTask, Producer: "timer",
			ConversationID: "conversation", WorkID: "assignment", TargetRole: "backend", Status: CoordinatorEventPending,
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	dispatches := 0
	runtime := CoordinatorRuntime{Store: store, Owner: "test", Lease: time.Minute, Dispatch: func(context.Context, string, CoordinatorWorkItem, string) error {
		dispatches++
		return nil
	}}
	if err := runtime.ProcessInternalEvent(context.Background(), "legacy-internal", internalTestScope("assignment")); err != nil {
		t.Fatal(err)
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 1 || events[0].Status != CoordinatorEventRejected || !strings.Contains(events[0].LastError, "no originating assignment fingerprint") {
		t.Fatalf("legacy event disposition = %+v, %v", events, err)
	}
	if dispatches != 0 {
		t.Fatalf("dispatches = %d, want 0 for an unpinned legacy event", dispatches)
	}
}

func TestDistinctInternalEventsReuseOneTaskIDForPinnedAssignment(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	scope := internalTestScope("assignment")
	for _, id := range []string{"internal-occurrence-1", "internal-occurrence-2"} {
		if err := store.EnqueueInternalTaskEvent(id, "timer", "assignment", "backend", scope); err != nil {
			t.Fatal(err)
		}
	}
	var taskIDs []string
	runtime := CoordinatorRuntime{Store: store, Owner: "test", Lease: time.Minute, Dispatch: func(_ context.Context, taskID string, _ CoordinatorWorkItem, _ string) error {
		taskIDs = append(taskIDs, taskID)
		return nil
	}}
	for _, id := range []string{"internal-occurrence-1", "internal-occurrence-2"} {
		if err := runtime.ProcessInternalEvent(context.Background(), id, scope); err != nil {
			t.Fatal(err)
		}
	}
	if len(taskIDs) != 2 || taskIDs[0] != taskIDs[1] {
		t.Fatalf("task IDs = %v, want the same task ID for the same assignment and role", taskIDs)
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 2 || events[0].TaskID != taskIDs[0] || events[1].TaskID != taskIDs[0] {
		t.Fatalf("event receipts = %+v, %v", events, err)
	}
}

func TestInternalEventsForSameAssignmentReserveFirstRoleInEitherArrivalOrder(t *testing.T) {
	for _, order := range [][]string{{"backend", "reviewer"}, {"reviewer", "backend"}} {
		t.Run(strings.Join(order, "-then-"), func(t *testing.T) {
			store := NewStore(t.TempDir())
			if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
				t.Fatal(err)
			}
			scope := internalTestScope("assignment")
			item := scope.Items["assignment"]
			item.Roles = []string{"backend", "reviewer"}
			scope.Items["assignment"] = item
			for _, role := range []string{"backend", "reviewer"} {
				if err := store.EnqueueInternalTaskEvent("event-"+role, "timer", "assignment", role, scope); err != nil {
					t.Fatal(err)
				}
			}
			dispatches := make(map[string]string)
			runtime := CoordinatorRuntime{Store: store, Owner: "test", Lease: time.Minute, Dispatch: func(_ context.Context, taskID string, _ CoordinatorWorkItem, role string) error {
				if previous, exists := dispatches[taskID]; exists && previous != role {
					t.Errorf("task %s changed role from %s to %s", taskID, previous, role)
				}
				dispatches[taskID] = role
				return nil
			}}
			for _, role := range order {
				if err := runtime.ProcessInternalEvent(context.Background(), "event-"+role, scope); err != nil {
					t.Fatal(err)
				}
			}
			if len(dispatches) != 1 {
				t.Fatalf("dispatches = %v, want exactly one task", dispatches)
			}
			winner := order[0]
			fingerprint, err := coordinatorAssignmentFingerprint(scope, scope.Items["assignment"])
			if err != nil {
				t.Fatal(err)
			}
			wantID := coordinatorInternalTaskID(fingerprint, winner)
			if dispatches[wantID] != winner {
				t.Fatalf("incumbent task identity = %v, want %s for %s", dispatches, wantID, winner)
			}
			events, err := store.CoordinatorEvents()
			if err != nil || len(events) != 2 {
				t.Fatalf("events = %+v, %v", events, err)
			}
			statuses := make(map[string]CoordinatorEvent)
			for _, event := range events {
				statuses[event.TargetRole] = event
			}
			if statuses[winner].Status != CoordinatorEventAdmitted || statuses[winner].TaskID != wantID {
				t.Fatalf("winning event = %+v", statuses[winner])
			}
			loser := order[1]
			if statuses[loser].Status != CoordinatorEventRejected || !strings.Contains(statuses[loser].LastError, winner) || statuses[loser].TaskID != "" {
				t.Fatalf("losing event conflict = %+v", statuses[loser])
			}
		})
	}
}

func TestConcurrentInternalEventsForSameAssignmentReserveOneRole(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	scope := internalTestScope("assignment")
	item := scope.Items["assignment"]
	item.Roles = []string{"backend", "reviewer"}
	scope.Items["assignment"] = item
	for _, role := range []string{"backend", "reviewer"} {
		if err := store.EnqueueInternalTaskEvent("event-"+role, "timer", "assignment", role, scope); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var dispatched []string
	runtime := CoordinatorRuntime{Store: store, Owner: "test", Lease: time.Minute, Dispatch: func(_ context.Context, taskID string, _ CoordinatorWorkItem, role string) error {
		mu.Lock()
		dispatched = append(dispatched, role+":"+taskID)
		mu.Unlock()
		return nil
	}}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, role := range []string{"backend", "reviewer"} {
		role := role
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := runtime.ProcessInternalEvent(context.Background(), "event-"+role, scope); err != nil {
				t.Errorf("process %s: %v", role, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if len(dispatched) != 1 {
		t.Fatalf("dispatched = %v, want exactly one role", dispatched)
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 2 {
		t.Fatalf("events = %+v, %v", events, err)
	}
	var admitted, rejected int
	for _, event := range events {
		switch event.Status {
		case CoordinatorEventAdmitted:
			admitted++
		case CoordinatorEventRejected:
			rejected++
		}
	}
	if admitted != 1 || rejected != 1 {
		t.Fatalf("event dispositions = %+v, want one admitted and one rejected", events)
	}
}

func TestInternalReservationReusesHistoricalRoleDerivedTaskAndBlocksOtherRole(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	scope := internalTestScopeWithRoles("assignment", "backend", "reviewer")
	item := scope.Items["assignment"]
	fingerprint, err := coordinatorAssignmentFingerprint(scope, item)
	if err != nil {
		t.Fatal(err)
	}
	historicalTaskID := coordinatorInternalTaskID(fingerprint, "backend")
	createInternalTaskFixture(t, store, item, "backend", historicalTaskID)
	seedHistoricalInternalAction(t, store, "old-backend-event", "backend", historicalTaskID, scope, false)
	if err := store.EnqueueInternalTaskEvent("new-reviewer-event", "timer", "assignment", "reviewer", scope); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueInternalTaskEvent("new-backend-event", "timer", "assignment", "backend", scope); err != nil {
		t.Fatal(err)
	}
	dispatches := 0
	runtime := CoordinatorRuntime{Store: store, Owner: "test", Lease: time.Minute, Dispatch: func(_ context.Context, taskID string, dispatchItem CoordinatorWorkItem, role string) error {
		dispatches++
		if taskID != historicalTaskID || role != "backend" {
			return fmt.Errorf("replay changed incumbent to %s/%s", role, taskID)
		}
		existing, err := store.Read(taskID)
		if err != nil || existing.Role != role || existing.Brief != dispatchItem.Brief {
			return fmt.Errorf("incumbent task changed: %+v, %v", existing, err)
		}
		return nil
	}}
	if err := runtime.ProcessInternalEvent(context.Background(), "new-reviewer-event", scope); err != nil {
		t.Fatal(err)
	}
	store = &Store{root: store.Root()}
	runtime.Store = store
	if err := runtime.ProcessInternalEvent(context.Background(), "new-backend-event", scope); err != nil {
		t.Fatal(err)
	}
	if dispatches != 1 {
		t.Fatalf("dispatches = %d, want one replay of the incumbent task", dispatches)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	reservation := state.TaskReservations[fingerprint]
	if reservation.TaskID != historicalTaskID || reservation.Role != "backend" || reservation.ConflictReason != "" {
		t.Fatalf("historical reservation = %+v", reservation)
	}
	events, err := store.CoordinatorEvents()
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]CoordinatorEvent)
	for _, event := range events {
		byID[event.ID] = event
	}
	if byID["new-reviewer-event"].Status != CoordinatorEventRejected || !strings.Contains(byID["new-reviewer-event"].LastError, "backend") {
		t.Fatalf("other-role event = %+v", byID["new-reviewer-event"])
	}
	if byID["new-backend-event"].Status != CoordinatorEventAdmitted || byID["new-backend-event"].TaskID != historicalTaskID {
		t.Fatalf("same-role retry = %+v", byID["new-backend-event"])
	}
}

func TestInternalReservationSeedsUniqueHistoricalEventReceipt(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	scope := internalTestScopeWithRoles("assignment", "backend", "reviewer")
	item := scope.Items["assignment"]
	fingerprint, err := coordinatorAssignmentFingerprint(scope, item)
	if err != nil {
		t.Fatal(err)
	}
	historicalID := coordinatorInternalTaskID(fingerprint, "backend")
	createInternalTaskFixture(t, store, item, "backend", historicalID)
	if err := store.EnqueueInternalTaskEvent("historical-receipt", "timer", "assignment", "backend", scope); err != nil {
		t.Fatal(err)
	}
	if err := store.updateCoordinatorState(func(state *CoordinatorState) error {
		for i := range state.Events {
			if state.Events[i].ID == "historical-receipt" {
				state.Events[i].Status = CoordinatorEventAdmitted
				state.Events[i].TaskID = historicalID
				state.Events[i].AcknowledgedAt = time.Now().UTC()
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueInternalTaskEvent("new-reviewer", "timer", "assignment", "reviewer", scope); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueInternalTaskEvent("new-backend", "timer", "assignment", "backend", scope); err != nil {
		t.Fatal(err)
	}
	var gotID, gotRole string
	runtime := CoordinatorRuntime{Store: store, Owner: "test", Lease: time.Minute, Dispatch: func(_ context.Context, taskID string, _ CoordinatorWorkItem, role string) error {
		gotID, gotRole = taskID, role
		return nil
	}}
	if err := runtime.ProcessInternalEvent(context.Background(), "new-reviewer", scope); err != nil {
		t.Fatal(err)
	}
	store = &Store{root: store.Root()}
	runtime.Store = store
	if err := runtime.ProcessInternalEvent(context.Background(), "new-backend", scope); err != nil {
		t.Fatal(err)
	}
	if gotID != historicalID || gotRole != "backend" {
		t.Fatalf("historical receipt was not preserved: %s/%s want %s/backend", gotID, gotRole, historicalID)
	}
}

func TestAmbiguousHistoricalInternalTasksPersistConflictWithoutChangingTasks(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	scope := internalTestScopeWithRoles("assignment", "backend", "reviewer")
	item := scope.Items["assignment"]
	fingerprint, err := coordinatorAssignmentFingerprint(scope, item)
	if err != nil {
		t.Fatal(err)
	}
	backendID := coordinatorInternalTaskID(fingerprint, "backend")
	reviewerID := coordinatorInternalTaskID(fingerprint, "reviewer")
	createInternalTaskFixture(t, store, item, "backend", backendID)
	createInternalTaskFixture(t, store, item, "reviewer", reviewerID)
	seedHistoricalInternalAction(t, store, "historical-backend", "backend", backendID, scope, true)
	seedHistoricalInternalAction(t, store, "historical-reviewer", "reviewer", reviewerID, scope, true)
	if err := store.EnqueueInternalTaskEvent("new-event", "timer", "assignment", "backend", scope); err != nil {
		t.Fatal(err)
	}
	dispatches := 0
	runtime := CoordinatorRuntime{Store: store, Owner: "test", Lease: time.Minute, Dispatch: func(context.Context, string, CoordinatorWorkItem, string) error {
		dispatches++
		return nil
	}}
	if err := runtime.ProcessInternalEvent(context.Background(), "new-event", scope); err != nil {
		t.Fatal(err)
	}
	if dispatches != 0 {
		t.Fatalf("dispatches = %d, want no new task for ambiguous history", dispatches)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	reservation := state.TaskReservations[fingerprint]
	if reservation.ConflictReason == "" || reservation.TaskID != "" || reservation.Role != "" {
		t.Fatalf("ambiguous reservation sentinel = %+v", reservation)
	}
	store = &Store{root: store.Root()}
	runtime.Store = store
	if err := store.EnqueueInternalTaskEvent("new-event-after-restart", "timer", "assignment", "reviewer", scope); err != nil {
		t.Fatal(err)
	}
	if err := runtime.ProcessInternalEvent(context.Background(), "new-event-after-restart", scope); err != nil {
		t.Fatal(err)
	}
	if dispatches != 0 {
		t.Fatalf("dispatches after restart = %d, want no task for persisted ambiguous history", dispatches)
	}
	for id, role := range map[string]string{backendID: "backend", reviewerID: "reviewer"} {
		task, err := store.Read(id)
		if err != nil {
			t.Fatal(err)
		}
		if task.ID != id || task.Role != role || task.Brief != item.Brief {
			t.Fatalf("historical task changed: got %+v, want id=%s role=%s", task, id, role)
		}
	}
	state, err = store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Actions) != 2 || state.Actions[coordinatorActionID("historical-backend")].TaskID != backendID || state.Actions[coordinatorActionID("historical-reviewer")].TaskID != reviewerID {
		t.Fatalf("historical action receipts changed: %+v", state.Actions)
	}
	events, err := store.CoordinatorEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if (event.ID == "new-event" || event.ID == "new-event-after-restart") && (event.Status != CoordinatorEventRejected || !strings.Contains(event.LastError, "ambiguous")) {
			t.Fatalf("new event did not record ambiguous history: %+v", event)
		}
	}
}

func TestInternalReservationRecoversAfterRestartBeforeTaskCreation(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	scope := internalTestScopeWithRoles("assignment", "backend", "reviewer")
	if err := store.EnqueueInternalTaskEvent("reserved-before-start", "timer", "assignment", "backend", scope); err != nil {
		t.Fatal(err)
	}
	fingerprint, err := coordinatorAssignmentFingerprint(scope, scope.Items["assignment"])
	if err != nil {
		t.Fatal(err)
	}
	wantID := coordinatorInternalTaskID(fingerprint, "backend")
	if _, err := store.ReserveInternalTask("reserved-before-start", fingerprint, "backend", wantID, scope, scope.Items["assignment"]); err != nil {
		t.Fatal(err)
	}
	store = &Store{root: store.Root()}
	var gotID, gotRole string
	runtime := CoordinatorRuntime{Store: store, Owner: "restarted", Lease: time.Minute, Dispatch: func(_ context.Context, taskID string, _ CoordinatorWorkItem, role string) error {
		gotID, gotRole = taskID, role
		return nil
	}}
	if err := runtime.ProcessInternalEvent(context.Background(), "reserved-before-start", scope); err != nil {
		t.Fatal(err)
	}
	if gotID != wantID || gotRole != "backend" {
		t.Fatalf("recovered dispatch = %s/%s, want %s/backend", gotID, gotRole, wantID)
	}
}

func TestInternalReservationRecoversAfterTaskCreationBeforeEventReceipt(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	scope := internalTestScopeWithRoles("assignment", "backend", "reviewer")
	if err := store.EnqueueInternalTaskEvent("created-before-receipt", "timer", "assignment", "backend", scope); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	created := 0
	runtime := CoordinatorRuntime{Store: store, Owner: "first", Lease: time.Minute, Now: func() time.Time { return now }, Dispatch: func(_ context.Context, taskID string, item CoordinatorWorkItem, role string) error {
		if created == 0 {
			createInternalTaskFixture(t, store, item, role, taskID)
			created++
			return errors.New("simulated broker crash after task creation")
		}
		existing, err := store.Read(taskID)
		if err != nil || existing.Role != role {
			return fmt.Errorf("task replay changed identity: %+v, %v", existing, err)
		}
		return nil
	}}
	if err := runtime.ProcessInternalEvent(context.Background(), "created-before-receipt", scope); err == nil {
		t.Fatal("expected injected failure after task creation")
	}
	store = &Store{root: store.Root()}
	runtime.Store = store
	runtime.Owner = "restarted"
	runtime.Now = func() time.Time { return now.Add(2 * time.Minute) }
	if err := runtime.ProcessInternalEvent(context.Background(), "created-before-receipt", scope); err != nil {
		t.Fatal(err)
	}
	fingerprint, err := coordinatorAssignmentFingerprint(scope, scope.Items["assignment"])
	if err != nil {
		t.Fatal(err)
	}
	wantID := coordinatorInternalTaskID(fingerprint, "backend")
	task, err := store.Read(wantID)
	if err != nil || task.Role != "backend" || created != 1 {
		t.Fatalf("replayed task = %+v, created=%d, err=%v", task, created, err)
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 1 || events[0].Status != CoordinatorEventAdmitted || events[0].TaskID != wantID {
		t.Fatalf("event receipt = %+v, %v", events, err)
	}
}

func TestConcurrentInternalEventRetriesAdmitOnce(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	scope := internalTestScope("assignment")
	if err := store.EnqueueInternalTaskEvent("internal-concurrent", "timer", "assignment", "backend", scope); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	dispatches := 0
	runtime := CoordinatorRuntime{Store: store, Owner: "test", Lease: time.Minute, Dispatch: func(context.Context, string, CoordinatorWorkItem, string) error {
		mu.Lock()
		dispatches++
		mu.Unlock()
		return nil
	}}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = runtime.ProcessInternalEvent(context.Background(), "internal-concurrent", scope)
		}()
	}
	wg.Wait()
	if dispatches != 1 {
		t.Fatalf("concurrent retries caused %d admissions, want 1", dispatches)
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 1 || events[0].Status != CoordinatorEventAdmitted {
		t.Fatalf("concurrent event disposition = %+v, %v", events, err)
	}
}

func TestCoordinatorRuntimeReportsPartialBatchAndKeepsPerTaskLinks(t *testing.T) {
	store := NewStore(t.TempDir())
	seedCoordinatorEvent(t, store, "event-partial", CoordinatorEventUserMessage)
	output := `{"action":"dispatch","reply":"I started the work I could.","items":[{"work_id":"one","role":"backend"},{"work_id":"two","role":"frontend"}]}`
	runtime := coordinatorTestRuntime(store, output, func(_ context.Context, taskID string, item CoordinatorWorkItem, _ string) error {
		if item.ID == "two" {
			return errors.New("dispatcher unavailable")
		}
		if taskID == "" {
			t.Fatal("successful dispatch did not receive a stable task ID")
		}
		return nil
	})
	scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{
		"one": {ID: "one", Brief: "First", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"backend"}},
		"two": {ID: "two", Brief: "Second", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"frontend"}},
	}}
	if err := runtime.Process(context.Background(), "event-partial", scope); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	delivery := state.Deliveries[coordinatorDeliveryID("event-partial")]
	if len(delivery.TaskIDs) != 1 || !strings.Contains(delivery.Content, "could not start two") {
		t.Fatalf("partial outcome was not recorded with its successful task link: %+v", delivery)
	}
}

func TestCoordinatorRuntimeRejectsOutOfScopeAndUnknownFields(t *testing.T) {
	store := NewStore(t.TempDir())
	seedCoordinatorEvent(t, store, "event1", CoordinatorEventUserMessage)
	runtime := coordinatorTestRuntime(store, `{"action":"dispatch","work_id":"invented","role":"backend"}`, func(context.Context, string, CoordinatorWorkItem, string) error { return nil })
	scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 2", Items: map[string]CoordinatorWorkItem{
		"work1": {ID: "work1", Brief: "Approved brief", Plan: "plan.md", Phase: "Phase 2", Roles: []string{"backend"}},
	}}
	if err := runtime.Process(context.Background(), "event1", scope); err == nil {
		t.Fatal("out-of-scope work item was accepted")
	}

	if _, err := parseCoordinatorDecision(`{"action":"dispatch","work_id":"work1","role":"backend","command":"rm -rf"}`); err == nil {
		t.Fatal("unknown model-controlled field was accepted")
	}
}

func TestCoordinatorApprovalEventDoesNotBlockIndependentEvent(t *testing.T) {
	store := NewStore(t.TempDir())
	seedCoordinatorEvent(t, store, "event1", CoordinatorEventUserMessage)
	seedCoordinatorEvent(t, store, "event2", CoordinatorEventTaskTransition)
	outputs := []string{
		`{"action":"approval_required","reason":"outside current plan"}`,
		`{"action":"report","reason":"task observed"}`,
	}
	runtime := CoordinatorRuntime{Store: store, Owner: "test", Lease: time.Minute, Now: func() time.Time { return time.Now().UTC() }}
	runtime.Turn = func(context.Context, string, string) (string, string, error) {
		out := outputs[0]
		outputs = outputs[1:]
		return "", out, nil
	}
	scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 2", Items: map[string]CoordinatorWorkItem{"work1": {ID: "work1", Brief: "Approved", Plan: "plan.md", Phase: "Phase 2"}}}
	if err := runtime.Process(context.Background(), "event1", scope); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Process(context.Background(), "event2", scope); err != nil {
		t.Fatalf("independent event was blocked by approval_required: %v", err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range state.Events {
		if event.Status != CoordinatorEventAcknowledged {
			t.Fatalf("event %s status = %s, want acknowledged", event.ID, event.Status)
		}
	}
	if got := state.Deliveries[coordinatorDeliveryID("event1")].Content; got != "outside current plan" {
		t.Fatalf("approval request was not durably recorded: %q", got)
	}
}

func TestCoordinatorRuntimeSerializesTurnsAcrossStoreHandles(t *testing.T) {
	root := t.TempDir()
	storeA, storeB := NewStore(root), NewStore(root)
	seedCoordinatorEvent(t, storeA, "event1", CoordinatorEventUserMessage)
	if err := storeA.EnqueueCoordinatorEvent(CoordinatorEvent{ID: "event2", Kind: CoordinatorEventTaskTransition, ConversationID: "conversation", Payload: json.RawMessage(`{"text":"second"}`)}); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	turn := CoordinatorTurn(func(context.Context, string, string) (string, string, error) {
		entered <- struct{}{}
		<-release
		return "", `{"action":"report","reason":"observed"}`, nil
	})
	scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{}}
	makeRuntime := func(store *Store, owner string) CoordinatorRuntime {
		return CoordinatorRuntime{Store: store, Owner: owner, Lease: time.Minute, Turn: turn}
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	wg.Add(1)
	go func() {
		defer wg.Done()
		results <- makeRuntime(storeA, "one").Process(context.Background(), "event1", scope)
	}()
	<-entered
	wg.Add(1)
	go func() {
		defer wg.Done()
		results <- makeRuntime(storeB, "two").Process(context.Background(), "event2", scope)
	}()
	select {
	case <-entered:
		close(release)
		t.Fatal("a second project coordinator turn entered concurrently")
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-entered:
	default:
		t.Fatal("the queued second coordinator turn never ran")
	}
}

func TestCoordinatorRuntimeExpiresStaleDecisionAndBlocksClarificationDispatch(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(Task{ID: "task1", Deadline: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	decision := CoordinatorEvent{ID: "stale-decision", Kind: CoordinatorEventUserMessage, ConversationID: "conversation", WorkID: "task1", Revision: 1, Payload: json.RawMessage(`{"decision":"approve"}`)}
	if err := store.EnqueueCoordinatorEvent(decision); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("task1", "started", "Task started", func(task *Task) error { task.Status = TaskRunning; return nil }); err != nil {
		t.Fatal(err)
	}
	turns := 0
	runtime := coordinatorTestRuntime(store, `{"action":"dispatch","work_id":"work1","role":"backend"}`, func(context.Context, string, CoordinatorWorkItem, string) error { return nil })
	runtime.Turn = func(context.Context, string, string) (string, string, error) {
		turns++
		return "", `{"action":"report","reason":"unexpected"}`, nil
	}
	scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{"work1": {ID: "work1", Brief: "Approved", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"backend"}}}}
	if err := runtime.Process(context.Background(), decision.ID, scope); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if turns != 0 || state.Deliveries[coordinatorDeliveryID(decision.ID)].Kind != "report" {
		t.Fatalf("stale decision reached the model or was not reported: turns=%d deliveries=%+v", turns, state.Deliveries)
	}

	clarifyStore := NewStore(t.TempDir())
	if err := clarifyStore.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	if err := clarifyStore.Create(Task{ID: "task1", Deadline: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	clarification := CoordinatorEvent{ID: "clarification", Kind: CoordinatorEventUserMessage, ConversationID: "conversation", WorkID: "task1", Revision: 1, Payload: json.RawMessage(`{"decision":"clarify","text":"Explain the dependency"}`)}
	if err := clarifyStore.EnqueueCoordinatorEvent(clarification); err != nil {
		t.Fatal(err)
	}
	dispatches := 0
	clarifyRuntime := coordinatorTestRuntime(clarifyStore, `{"action":"dispatch","work_id":"work1","role":"backend"}`, func(context.Context, string, CoordinatorWorkItem, string) error {
		dispatches++
		return nil
	})
	if err := clarifyRuntime.Process(context.Background(), clarification.ID, scope); err != nil {
		t.Fatal(err)
	}
	state, err = clarifyStore.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if dispatches != 0 || state.Deliveries[coordinatorDeliveryID(clarification.ID)].Kind != "report" {
		t.Fatalf("clarification request dispatched work: dispatches=%d deliveries=%+v", dispatches, state.Deliveries)
	}
}

func TestCoordinatorApprovalIsBoundToOneWorkItemAndRole(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(Task{ID: "pending-task", Deadline: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	trigger := CoordinatorEvent{ID: "task-trigger", Kind: CoordinatorEventTaskTransition, ConversationID: "conversation", WorkID: "pending-task", Revision: 1, Payload: json.RawMessage(`{"event":"needs_approval","summary":"Review requested"}`)}
	if err := store.EnqueueCoordinatorEvent(trigger); err != nil {
		t.Fatal(err)
	}
	scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{
		"work1": {ID: "work1", Brief: "Implement the accepted task", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"backend"}},
		"work2": {ID: "work2", Brief: "Different accepted task", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"backend"}},
	}}
	runtime := coordinatorTestRuntime(store, `{"action":"approval_required","work_id":"work1","role":"backend","reason":"Confirm this task."}`, func(context.Context, string, CoordinatorWorkItem, string) error { return nil })
	if err := runtime.Process(context.Background(), trigger.ID, scope); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	approval := state.Deliveries[coordinatorDeliveryID(trigger.ID)]
	if approval.TargetWorkID != "work1" || approval.TargetRole != "backend" || approval.TargetBrief != "Implement the accepted task" {
		t.Fatalf("approval did not persist its exact proposal: %+v", approval)
	}
	decision := CoordinatorEvent{ID: "user-approval", Kind: CoordinatorEventUserMessage, ConversationID: "conversation", WorkID: "pending-task", Revision: 1, Payload: json.RawMessage(`{"decision":"approve","approved_work_id":"work1","approved_role":"backend","approved_brief":"Implement the accepted task","approved_plan":"plan.md","approved_phase":"Phase 1","approved_roles":["backend"],"approved_capabilities":[],"reply_to":"` + approval.ID + `"}`)}
	if err := store.ResolveCoordinatorApproval(approval.ID, decision, time.Now()); err != nil {
		t.Fatal(err)
	}
	var dispatched []string
	runtime.Turn = func(context.Context, string, string) (string, string, error) {
		// Model output tries to switch to another in-scope task; approval remains exact.
		return "session-2", `{"action":"dispatch","work_id":"work2","role":"backend"}`, nil
	}
	runtime.Dispatch = func(_ context.Context, _ string, item CoordinatorWorkItem, role string) error {
		dispatched = append(dispatched, item.ID+":"+role)
		return nil
	}
	if err := runtime.Process(context.Background(), decision.ID, scope); err != nil {
		t.Fatal(err)
	}
	if len(dispatched) != 1 || dispatched[0] != "work1:backend" {
		t.Fatalf("approval dispatched a different action: %v", dispatched)
	}
}

func TestCoordinatorApprovalRejectsPlanItemChangedWhilePending(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(Task{ID: "pending-task", Deadline: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	trigger := CoordinatorEvent{ID: "task-trigger", Kind: CoordinatorEventTaskTransition, ConversationID: "conversation", WorkID: "pending-task", Revision: 1, Payload: json.RawMessage(`{"event":"needs_approval","summary":"Review requested"}`)}
	if err := store.EnqueueCoordinatorEvent(trigger); err != nil {
		t.Fatal(err)
	}
	original := CoordinatorWorkItem{ID: "work1", Brief: "Approved brief", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"backend"}}
	scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{"work1": original}}
	runtime := coordinatorTestRuntime(store, `{"action":"approval_required","work_id":"work1","role":"backend","reason":"Approve this item."}`, nil)
	if err := runtime.Process(context.Background(), trigger.ID, scope); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	approval := state.Deliveries[coordinatorDeliveryID(trigger.ID)]
	decision, err := json.Marshal(map[string]any{
		"decision": "approve", "reply_to": approval.ID, "approved_work_id": approval.TargetWorkID,
		"approved_role": approval.TargetRole, "approved_brief": approval.TargetBrief,
		"approved_plan": approval.TargetPlan, "approved_phase": approval.TargetPhase,
		"approved_roles": approval.TargetRoles, "approved_capabilities": approval.TargetCapabilities,
	})
	if err != nil {
		t.Fatal(err)
	}
	decisionEvent := CoordinatorEvent{ID: "approved", Kind: CoordinatorEventUserMessage, ConversationID: "conversation", WorkID: "pending-task", Revision: 1, Payload: decision}
	if err := store.ResolveCoordinatorApproval(approval.ID, decisionEvent, time.Now()); err != nil {
		t.Fatal(err)
	}
	changedScope := scope
	changed := original
	changed.Brief = "Changed after approval"
	changedScope.Items = map[string]CoordinatorWorkItem{"work1": changed}
	dispatches := 0
	runtime.Turn = func(context.Context, string, string) (string, string, error) {
		return "session", `{"action":"report","reason":"approval received"}`, nil
	}
	runtime.Dispatch = func(context.Context, string, CoordinatorWorkItem, string) error {
		dispatches++
		return nil
	}
	if err := runtime.Process(context.Background(), decisionEvent.ID, changedScope); err != nil {
		t.Fatal(err)
	}
	state, err = store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if dispatches != 0 || state.Deliveries[coordinatorDeliveryID(decisionEvent.ID)].Kind != "report" {
		t.Fatalf("changed approved brief was dispatched: dispatches=%d deliveries=%+v", dispatches, state.Deliveries)
	}
}

func TestCoordinatorRuntimeAcknowledgesCommittedDeliveryWithoutRepeatingTurn(t *testing.T) {
	store := NewStore(t.TempDir())
	seedCoordinatorEvent(t, store, "event1", CoordinatorEventUserMessage)
	now := time.Now().UTC()
	claimed, err := store.ClaimCoordinatorEvent("event1", "previous-run", now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordCoordinatorDelivery(CoordinatorDelivery{
		ID: coordinatorDeliveryID("event1"), ConversationID: "conversation", EventID: "event1", Kind: "report", Content: "Already delivered.",
	}); err != nil {
		t.Fatal(err)
	}
	turns := 0
	runtime := coordinatorTestRuntime(store, `{"action":"report","reason":"duplicate"}`, func(context.Context, string, CoordinatorWorkItem, string) error { return nil })
	runtime.Now = func() time.Time { return now.Add(2 * time.Minute) }
	runtime.Turn = func(context.Context, string, string) (string, string, error) {
		turns++
		return "", `{"action":"report","reason":"duplicate"}`, nil
	}
	if err := runtime.Process(context.Background(), "event1", CoordinatorScope{Plan: "none", Phase: "none", Items: map[string]CoordinatorWorkItem{}}); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if turns != 0 || state.Events[0].Status != CoordinatorEventAcknowledged || state.Deliveries[coordinatorDeliveryID("event1")].Content != "Already delivered." {
		t.Fatalf("committed delivery was repeated: turns=%d events=%+v deliveries=%+v", turns, state.Events, state.Deliveries)
	}
	_ = claimed
}

func TestCoordinatorRuntimeDispatchFailureCanReplaySameActionAndTaskID(t *testing.T) {
	store := NewStore(t.TempDir())
	seedCoordinatorEvent(t, store, "event1", CoordinatorEventUserMessage)
	var calls int
	var ids []string
	runtime := coordinatorTestRuntime(store, `{"action":"dispatch","work_id":"work1","role":"backend"}`, func(_ context.Context, taskID string, _ CoordinatorWorkItem, _ string) error {
		calls++
		ids = append(ids, taskID)
		if calls == 1 {
			return errors.New("simulated interruption after receipt")
		}
		return nil
	})
	// The failed first claim expires, then the same event and model action are
	// replayed. A dispatcher can therefore safely recognize the same task ID.
	scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 2", Items: map[string]CoordinatorWorkItem{"work1": {ID: "work1", Brief: "Approved", Plan: "plan.md", Phase: "Phase 2", Roles: []string{"backend"}}}}
	if err := runtime.Process(context.Background(), "event1", scope); err == nil {
		t.Fatal("first dispatch interruption was hidden")
	}
	runtime.Now = func() time.Time { return time.Now().UTC().Add(2 * time.Minute) }
	if err := runtime.Process(context.Background(), "event1", scope); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || ids[0] != ids[1] || ids[0] != coordinatorTaskID(coordinatorActionID("event1")) {
		t.Fatalf("dispatch replay = %v, want same stable task ID", ids)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if got := state.Actions[coordinatorActionID("event1")].TaskID; got != ids[0] {
		t.Fatalf("receipt task ID = %q, dispatch task ID = %q", got, ids[0])
	}
}

func TestCoordinatorRuntimeReplayRejectsChangedBriefAfterCrash(t *testing.T) {
	store := NewStore(t.TempDir())
	seedCoordinatorEvent(t, store, "event1", CoordinatorEventUserMessage)
	original := CoordinatorWorkItem{ID: "work1", Brief: "Original approved brief", Plan: "plan.md", Phase: "Phase 1", Roles: []string{"backend"}}
	scope := CoordinatorScope{Plan: "plan.md", Phase: "Phase 1", Items: map[string]CoordinatorWorkItem{"work1": original}}
	dispatches := 0
	runtime := coordinatorTestRuntime(store, `{"action":"dispatch","work_id":"work1","role":"backend"}`, func(context.Context, string, CoordinatorWorkItem, string) error {
		dispatches++
		return errors.New("simulated crash after action receipt")
	})
	if err := runtime.Process(context.Background(), "event1", scope); err == nil {
		t.Fatal("first dispatch interruption was hidden")
	}
	runtime.Now = func() time.Time { return time.Now().UTC().Add(2 * time.Minute) }
	changed := original
	changed.Brief = "Changed brief after restart"
	scope.Items["work1"] = changed
	if err := runtime.Process(context.Background(), "event1", scope); err == nil {
		t.Fatal("replay accepted a changed action snapshot")
	}
	if dispatches != 1 {
		t.Fatalf("changed action snapshot reached dispatch %d times, want only the initial attempt", dispatches)
	}
}

func coordinatorTestRuntime(store *Store, output string, dispatch CoordinatorDispatch) CoordinatorRuntime {
	return CoordinatorRuntime{
		Store: store, Owner: "test", Lease: time.Minute, Dispatch: dispatch,
		Turn: func(_ context.Context, _ string, _ string) (string, string, error) {
			return "", output, nil
		},
	}
}

func seedCoordinatorEvent(t *testing.T, store *Store, id, kind string) {
	t.Helper()
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueCoordinatorEvent(CoordinatorEvent{ID: id, Kind: kind, ConversationID: "conversation", Payload: json.RawMessage(`{"text":"do approved work"}`)}); err != nil {
		t.Fatal(err)
	}
}
