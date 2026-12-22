//go:build unix

package agentcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
)

func brokerItem() delegation.CoordinatorWorkItem {
	return delegation.CoordinatorWorkItem{ID: "c1", Brief: "Scheduled work", Plan: "context/plan/p.md", Phase: "Phase 1", Roles: []string{"reviewer"}}
}

func TestBrokerTaskDispatcherStartsNewTaskAfterReload(t *testing.T) {
	root := brokerTempDir(t)
	var calls [][]string
	run := func(_ context.Context, dir, executable string, args []string) error {
		if dir != root || executable != "/bin/sdtagent" {
			t.Fatalf("command dir/executable = %q/%q", dir, executable)
		}
		calls = append(calls, args)
		return nil
	}
	item := brokerItem()
	item.Capabilities = []string{"read"}
	dispatch := coordinatorTaskDispatcherWithExecutable(root, func() (string, error) { return "/bin/sdtagent", nil }, run)
	if err := dispatch(context.Background(), "task-1", item, "reviewer"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || strings.Join(calls[0], " ") != "task broker reload" {
		t.Fatalf("dispatch calls = %q", calls)
	}
	want := "task start --id task-1 --role reviewer --brief Scheduled work --plan context/plan/p.md --phase Phase 1 --capability read"
	if strings.Join(calls[1], " ") != want {
		t.Fatalf("start call = %q, want %q", strings.Join(calls[1], " "), want)
	}
}

func TestBrokerTaskDispatcherReplaysAndRefusesConflicts(t *testing.T) {
	root := brokerTempDir(t)
	store := delegation.NewOrchestrationStore(root)
	item := brokerItem()
	if err := store.Create(delegation.Task{ID: "task-1", Role: "reviewer", Brief: item.Brief, PlanReference: item.Plan, PlanPhase: item.Phase}); err != nil {
		t.Fatal(err)
	}
	var calls int
	run := func(context.Context, string, string, []string) error { calls++; return nil }
	dispatch := coordinatorTaskDispatcherWithExecutable(root, func() (string, error) { return "/bin/sdtagent", nil }, run)

	if err := dispatch(context.Background(), "task-1", item, "reviewer"); err != nil || calls != 0 {
		t.Fatalf("replay of an identical task = %v after %d commands", err, calls)
	}
	conflict := item
	conflict.Brief = "Different work"
	if err := dispatch(context.Background(), "task-1", conflict, "reviewer"); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("conflicting replay = %v", err)
	}
	if err := dispatch(context.Background(), "task-1", item, "backend"); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("replay with another role = %v", err)
	}

	if err := store.Update("task-1", "running", "started", func(task *delegation.Task) error { task.Status = delegation.TaskRunning; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("task-1", "intervention", "needs a principal", func(task *delegation.Task) error {
		task.Status = delegation.TaskInterventionRequired
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := dispatch(context.Background(), "task-1", item, "reviewer"); err == nil || !strings.Contains(err.Error(), "requires principal intervention") {
		t.Fatalf("replay of an intervention task = %v", err)
	}
}

func TestBrokerTaskDispatcherSurfacesStoreAndCommandFailures(t *testing.T) {
	root := brokerTempDir(t)
	store := delegation.NewOrchestrationStore(root)
	if err := store.Create(delegation.Task{ID: "task-2", Role: "reviewer"}); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(store.Root(), "tasks", "task-2", "state.json")
	if err := os.WriteFile(statePath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	dispatch := coordinatorTaskDispatcherWithExecutable(root, func() (string, error) { return "/bin/sdtagent", nil }, func(context.Context, string, string, []string) error {
		t.Fatal("corrupt task state dispatched a command")
		return nil
	})
	if err := dispatch(context.Background(), "task-2", brokerItem(), "reviewer"); err == nil {
		t.Fatal("corrupt task state was treated as absent")
	}

	fresh := coordinatorTaskDispatcherWithExecutable(brokerTempDir(t), func() (string, error) { return "", errors.New("no companion") }, nil)
	if err := fresh(context.Background(), "task-3", brokerItem(), "reviewer"); err == nil || !strings.Contains(err.Error(), "no companion") {
		t.Fatalf("unresolvable companion = %v", err)
	}

	reloadFails := coordinatorTaskDispatcherWithExecutable(brokerTempDir(t), func() (string, error) { return "/bin/sdtagent", nil }, func(_ context.Context, _, _ string, args []string) error {
		return errors.New("reload refused")
	})
	if err := reloadFails(context.Background(), "task-4", brokerItem(), "reviewer"); err == nil || !strings.Contains(err.Error(), "reload ACP configuration") {
		t.Fatalf("reload failure = %v", err)
	}

	startFails := coordinatorTaskDispatcherWithExecutable(brokerTempDir(t), func() (string, error) { return "/bin/sdtagent", nil }, func(_ context.Context, _, _ string, args []string) error {
		if len(args) > 1 && args[1] == "start" {
			return errors.New("start refused")
		}
		return nil
	})
	if err := startFails(context.Background(), "task-5", brokerItem(), "reviewer"); err == nil || err.Error() != "start refused" {
		t.Fatalf("start failure = %v", err)
	}
}

func TestBrokerTaskDispatcherRunsRealCompanionCommand(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := brokerTempDir(t)
	dispatch := coordinatorTaskDispatcherWith(root, runCoordinatorTaskCommand)
	if err := dispatch(context.Background(), "task-6", brokerItem(), "reviewer"); err != nil {
		t.Fatalf("dispatch through fake sdtagent: %v", err)
	}
	calls := brokerInvocations(t, env)
	if len(calls) != 2 || calls[0][0] != "sdtagent" || calls[1][0] != "sdtagent" || calls[1][2] != "start" {
		t.Fatalf("fake sdtagent invocations = %q", calls)
	}

	writeBrokerFile(t, filepath.Join(env.fake, "agent-fail"), nil)
	if err := dispatch(context.Background(), "task-7", brokerItem(), "reviewer"); err == nil {
		t.Fatal("failing companion reported success")
	}
}

func TestBrokerSameStringsComparesOrderedValues(t *testing.T) {
	if !sameStrings(nil, []string{}) || !sameStrings([]string{"a", "b"}, []string{"a", "b"}) {
		t.Fatal("equal string slices differ")
	}
	if sameStrings([]string{"a"}, []string{"a", "b"}) || sameStrings([]string{"a", "b"}, []string{"b", "a"}) {
		t.Fatal("different string slices compare equal")
	}
}

func TestBrokerGuardedDispatchRevalidatesMandateBeforeCommand(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	publishBrokerPlan(t, env, "Scheduled work")
	var dispatched []string
	base := func(_ context.Context, taskID string, item delegation.CoordinatorWorkItem, role string) error {
		dispatched = append(dispatched, taskID+"/"+role+"/"+item.ID)
		return nil
	}
	event := delegation.CoordinatorEvent{ID: "e1", Kind: delegation.CoordinatorEventInternalTask}
	guard := coordinatorGuardedTaskDispatcher(root, event, base)

	stored := brokerItem()
	stored.Brief = "Scheduled work"
	if err := guard(context.Background(), "task-8", stored, "reviewer"); err != nil || len(dispatched) != 1 {
		t.Fatalf("current mandate = %v after %v", err, dispatched)
	}
	if err := guard(context.Background(), "task-8", stored, "backend"); err == nil || !strings.Contains(err.Error(), "mandate changed before dispatch") {
		t.Fatalf("role outside the mandate = %v", err)
	}
	drifted := stored
	drifted.Brief = "Earlier work"
	if err := guard(context.Background(), "task-8", drifted, "reviewer"); err == nil {
		t.Fatal("drifted brief dispatched")
	}
	missing := stored
	missing.ID = "absent"
	if err := guard(context.Background(), "task-8", missing, "reviewer"); err == nil {
		t.Fatal("unknown assignment dispatched")
	}
	if len(dispatched) != 1 {
		t.Fatalf("rejected mandates reached the base dispatcher: %v", dispatched)
	}

	noProject := coordinatorGuardedTaskDispatcher(brokerTempDir(t), event, base)
	if err := noProject(context.Background(), "task-8", stored, "reviewer"); err == nil || !strings.Contains(err.Error(), "mandate changed before task dispatch") {
		t.Fatalf("dispatch without a project = %v", err)
	}
}

func TestBrokerScheduledDispatchIsConstrainedToSchedule(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, brokerDueSchedule)
	cfg, _, err := loadCoordinatorProject(root)
	if err != nil {
		t.Fatal(err)
	}
	schedule := cfg.Coordinator.Schedules[0]
	event := delegation.CoordinatorEvent{ID: "e2", ScheduleID: schedule.ID, OccurrenceAt: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		Payload: []byte(`{"schedule_id":"nightly","plan":"context/plan/p.md","phase":"Phase 1","work_id":"c1","role":"reviewer"}`)}
	item := brokerItem()
	current := item
	if err := constrainScheduledDispatch(cfg, event, item, "reviewer", &current); err != nil {
		t.Fatalf("matching scheduled dispatch = %v", err)
	}
	if len(current.Roles) != 1 || current.Roles[0] != "reviewer" {
		t.Fatalf("scheduled dispatch roles = %v", current.Roles)
	}
	if err := constrainScheduledDispatch(cfg, event, item, "backend", &current); err == nil {
		t.Fatal("role not in the schedule accepted")
	}
	unscheduled := delegation.CoordinatorEvent{ID: "e3"}
	if err := constrainScheduledDispatch(cfg, unscheduled, item, "backend", &current); err != nil {
		t.Fatalf("unscheduled dispatch constrained: %v", err)
	}
	cfg.Coordinator.Schedules = nil
	if err := constrainScheduledDispatch(cfg, event, item, "reviewer", &current); err == nil || !strings.Contains(err.Error(), "canceled or changed") {
		t.Fatalf("dispatch after schedule removal = %v", err)
	}
}

func TestBrokerEventTurnSelectsScheduledOrAgentTurn(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	store := delegation.NewOrchestrationStore(root)
	cfg, _, err := loadCoordinatorProject(root)
	if err != nil {
		t.Fatal(err)
	}
	schedule := brokerSchedule("nightly")
	turn, err := coordinatorEventTurn(root, store, cfg, schedule, true)
	if err != nil || turn == nil {
		t.Fatalf("scheduled turn = %v, %v", turn, err)
	}
	_, output, err := turn(context.Background(), "", "")
	if err != nil || !strings.Contains(output, `"action":"dispatch"`) || !strings.Contains(output, `"work_id":"c1"`) {
		t.Fatalf("scheduled turn output = %q, %v", output, err)
	}
	agentTurn, err := coordinatorEventTurn(root, store, cfg, coordinatorSchedule{}, false)
	if err != nil || agentTurn == nil {
		t.Fatalf("agent turn = %v, %v", agentTurn, err)
	}
	cfg.Agent.Command = []string{"definitely-missing-agent-binary"}
	if _, err := coordinatorEventTurn(root, store, cfg, coordinatorSchedule{}, false); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("missing agent turn = %v", err)
	}
}

func TestBrokerEventScopeNarrowsScheduledWork(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, brokerDueSchedule)
	publishBrokerPlan(t, env, "Scheduled work")
	store := delegation.NewOrchestrationStore(root)
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := loadCoordinatorProject(root)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"schedule_id":"nightly","plan":"context/plan/p.md","phase":"Phase 1","work_id":"c1","role":"reviewer"}`)
	event := delegation.CoordinatorEvent{ID: "scope-1", Kind: delegation.CoordinatorEventTimer, ConversationID: "projectbot",
		ScheduleID: "nightly", WorkID: "c1", OccurrenceAt: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), Payload: payload}
	scope, schedule, scheduled, handled, err := coordinatorEventScope(root, store, cfg, []string{"reviewer", "backend"}, event)
	if err != nil || handled || !scheduled || schedule.ID != "nightly" {
		t.Fatalf("scoped event = handled %v scheduled %v err %v", handled, scheduled, err)
	}
	if len(scope.Items) != 1 || len(scope.Items["c1"].Roles) != 1 || scope.Items["c1"].Roles[0] != "reviewer" {
		t.Fatalf("narrowed scope = %+v", scope.Items)
	}

	plain := delegation.CoordinatorEvent{ID: "plain", ConversationID: "projectbot"}
	scope, _, scheduled, handled, err = coordinatorEventScope(root, store, cfg, []string{"reviewer"}, plain)
	if err != nil || handled || scheduled || len(scope.Items) != 1 {
		t.Fatalf("unscheduled event scope = %+v handled %v err %v", scope, handled, err)
	}
}

func TestBrokerProjectScopeHandlesEmptyAndMaterializedScopes(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	empty, err := coordinatorProjectScope(root, nil)
	if err != nil || empty.Plan != "none" || empty.Phase != "none" || len(empty.Items) != 0 {
		t.Fatalf("scope without roles = %+v, %v", empty, err)
	}
	noPlan, err := coordinatorProjectScope(root, []string{"reviewer"})
	if err != nil || len(noPlan.Items) != 0 || noPlan.Plan != "none" {
		t.Fatalf("scope without an active plan = %+v, %v", noPlan, err)
	}
	publishBrokerPlan(t, env, "Scheduled work")
	scope, err := coordinatorProjectScope(root, []string{"reviewer"})
	if err != nil || scope.Plan != "context/plan/p.md" || len(scope.Items) != 1 || scope.GuidanceRoot == "" {
		t.Fatalf("scope with an active plan = %+v, %v", scope, err)
	}
	writeBrokerFile(t, filepath.Join(env.fake, "sdt-fail"), nil)
	if _, err := coordinatorProjectScope(root, []string{"reviewer"}); err == nil {
		t.Fatal("scope with a failing sdt succeeded")
	}
}

func TestBrokerProjectTaskTransitionsEnqueueOncePerRevision(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	store := delegation.NewOrchestrationStore(root)
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(delegation.Task{ID: "task-9", Role: "reviewer", Brief: "work"}); err != nil {
		t.Fatal(err)
	}
	if err := enqueueProjectTaskTransitions(root, store); err != nil {
		t.Fatal(err)
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 1 || events[0].Kind != delegation.CoordinatorEventTaskTransition || events[0].WorkID != "task-9" || events[0].Revision != 1 {
		t.Fatalf("first transition events = %+v, %v", events, err)
	}
	if !strings.Contains(string(events[0].Payload), `"status":"queued"`) {
		t.Fatalf("transition payload = %s", events[0].Payload)
	}
	if err := enqueueProjectTaskTransitions(root, store); err != nil {
		t.Fatal(err)
	}
	if events, _ = store.CoordinatorEvents(); len(events) != 1 {
		t.Fatalf("repeat scan enqueued duplicates: %+v", events)
	}
	if err := store.Update("task-9", "running", "started", func(task *delegation.Task) error { task.Status = delegation.TaskRunning; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := enqueueProjectTaskTransitions(root, store); err != nil {
		t.Fatal(err)
	}
	events, err = store.CoordinatorEvents()
	if err != nil || len(events) != 2 || events[1].Revision != 2 {
		t.Fatalf("new revision events = %+v, %v", events, err)
	}
}
