package delegation

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func coordinatorTimerTestScope(role string) CoordinatorScope {
	item := CoordinatorWorkItem{
		ID: "c1", Brief: "Implement the assigned change", Plan: "context/plan/current.md",
		Phase: "Phase 1", Roles: []string{role}, Capabilities: []string{"code"},
	}
	return CoordinatorScope{Plan: item.Plan, Phase: item.Phase, Items: map[string]CoordinatorWorkItem{item.ID: item}}
}

func createCoordinatorTimerFixture(t *testing.T, store *Store, due time.Time, role string) CoordinatorTimer {
	t.Helper()
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	timer, err := store.CreateCoordinatorTimer(CoordinatorTimer{ID: "reminder-1", DueAt: due, WorkID: "c1", Role: role}, coordinatorTimerTestScope(role), due.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return timer
}

func assertTimerNotPublished(t *testing.T, store *Store) {
	t.Helper()
	rows, err := store.CoordinatorTimers()
	if err != nil || len(rows) != 1 || rows[0].Status != CoordinatorTimerScheduled {
		t.Fatalf("future timer state = %+v, err=%v", rows, err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil || len(state.Events) != 0 {
		t.Fatalf("timer published before due: events=%+v err=%v", state.Events, err)
	}
}

func assertTimerPublishedOnce(t *testing.T, store *Store, timerID string) CoordinatorEvent {
	t.Helper()
	rows, err := store.CoordinatorTimers()
	if err != nil || len(rows) != 1 || rows[0].Status != CoordinatorTimerPublished || rows[0].EventID != CoordinatorTimerEventID(timerID) {
		t.Fatalf("timer was not published exactly at due: %+v, err=%v", rows, err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil || len(state.Events) != 1 || state.Events[0].ID != CoordinatorTimerEventID(timerID) {
		t.Fatalf("timer inbox events = %+v, err=%v", state.Events, err)
	}
	event := state.Events[0]
	if event.Kind != CoordinatorEventInternalTask || event.Producer != "timer" || event.TargetRole != "backend" {
		t.Fatalf("timer published the wrong event: %+v", event)
	}
	return event
}

func TestDueOneShotTimerPublishesOneInternalEventAndDispatchesOneTaskWithoutViewer(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	due := time.Date(2026, 12, 4, 12, 0, 0, 0, time.FixedZone("+02", 2*60*60))
	timer := createCoordinatorTimerFixture(t, store, due, "backend")
	scope := coordinatorTimerTestScope("backend")
	if err := store.ReconcileCoordinatorTimers(due.Add(-time.Nanosecond), scope); err != nil {
		t.Fatal(err)
	}
	assertTimerNotPublished(t, store)
	if err := store.ReconcileCoordinatorTimers(due.UTC(), scope); err != nil {
		t.Fatal(err)
	}
	assertTimerPublishedOnce(t, store, timer.ID)
	if err := store.ReconcileCoordinatorTimers(due.UTC(), scope); err != nil {
		t.Fatal(err)
	}
	store = NewStore(root)
	if err := store.ReconcileCoordinatorTimers(due.Add(24*time.Hour), scope); err != nil {
		t.Fatal(err)
	}
	event := assertTimerPublishedOnce(t, store, timer.ID)

	dispatches := 0
	var dispatchedID string
	runtime := CoordinatorRuntime{
		Store: store, Owner: "timer-test", Lease: time.Minute,
		Dispatch: func(_ context.Context, taskID string, _ CoordinatorWorkItem, _ string) error {
			dispatches++
			dispatchedID = taskID
			return nil
		},
	}
	if err := runtime.ProcessInternalEvent(context.Background(), event.ID, scope); err != nil {
		t.Fatal(err)
	}
	if err := runtime.ProcessInternalEvent(context.Background(), event.ID, scope); err == nil {
		t.Fatal("an admitted timer event was claimed and dispatched twice")
	}
	if dispatches != 1 || dispatchedID == "" {
		t.Fatalf("timer dispatches = %d, task=%q", dispatches, dispatchedID)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil || len(state.Events) != 1 || state.Events[0].Status != CoordinatorEventAdmitted || state.Events[0].TaskID != dispatchedID {
		t.Fatalf("admitted timer event = %+v, err=%v", state.Events, err)
	}
}

func TestCoordinatorTimerCancellationBoundaryAndRecovery(t *testing.T) {
	t.Run("cancel before publication", func(t *testing.T) {
		store := NewStore(t.TempDir())
		due := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
		createCoordinatorTimerFixture(t, store, due, "backend")
		timer, err := store.CancelCoordinatorTimer("reminder-1", due.Add(-time.Minute))
		if err != nil || timer.Status != CoordinatorTimerCancelled {
			t.Fatalf("cancel result = %+v, err=%v", timer, err)
		}
		if err := store.ReconcileCoordinatorTimers(due, coordinatorTimerTestScope("backend")); err != nil {
			t.Fatal(err)
		}
		state, err := store.ReadCoordinatorState()
		if err != nil || len(state.Events) != 0 {
			t.Fatalf("cancelled timer published events: %+v, err=%v", state.Events, err)
		}
	})

	t.Run("published event wins after restart", func(t *testing.T) {
		root := t.TempDir()
		store := NewStore(root)
		due := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
		createCoordinatorTimerFixture(t, store, due, "backend")
		if err := store.EnqueueInternalTaskEvent(CoordinatorTimerEventID("reminder-1"), "timer", "c1", "backend", coordinatorTimerTestScope("backend")); err != nil {
			t.Fatal(err)
		}
		store = NewStore(root)
		if err := store.ReconcileCoordinatorTimers(due, coordinatorTimerTestScope("reviewer")); err != nil {
			t.Fatal(err)
		}
		timer, err := store.CancelCoordinatorTimer("reminder-1", due.Add(time.Minute))
		if err != nil || timer.Status != CoordinatorTimerPublished || timer.EventID != CoordinatorTimerEventID(timer.ID) {
			t.Fatalf("recovered publication = %+v, err=%v", timer, err)
		}
		state, err := store.ReadCoordinatorState()
		if err != nil || len(state.Events) != 1 {
			t.Fatalf("recovered event ledger = %+v, err=%v", state.Events, err)
		}
	})

	t.Run("cancel after publication reports event", func(t *testing.T) {
		store := NewStore(t.TempDir())
		due := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
		createCoordinatorTimerFixture(t, store, due, "backend")
		if err := store.ReconcileCoordinatorTimers(due, coordinatorTimerTestScope("backend")); err != nil {
			t.Fatal(err)
		}
		timer, err := store.CancelCoordinatorTimer("reminder-1", due.Add(time.Minute))
		if err != nil || timer.Status != CoordinatorTimerPublished || timer.EventID != CoordinatorTimerEventID(timer.ID) {
			t.Fatalf("post-publication cancel = %+v, err=%v", timer, err)
		}
	})
}

func TestCoordinatorTimerRejectsRevokedAssignmentAndRole(t *testing.T) {
	cases := []struct {
		name  string
		roles []string
		brief string
	}{
		{name: "role revoked", roles: []string{"reviewer"}, brief: "Implement the assigned change"},
		{name: "assignment changed", roles: []string{"backend"}, brief: "A different assignment"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := NewStore(t.TempDir())
			due := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
			createCoordinatorTimerFixture(t, store, due, "backend")
			current := coordinatorTimerTestScope(tc.roles[0])
			item := current.Items["c1"]
			item.Brief = tc.brief
			current.Items[item.ID] = item
			if err := store.ReconcileCoordinatorTimers(due, current); err != nil {
				t.Fatal(err)
			}
			timers, err := store.CoordinatorTimers()
			if err != nil || len(timers) != 1 || timers[0].Status != CoordinatorTimerRejected || timers[0].LastError == "" {
				t.Fatalf("revoked timer state = %+v, err=%v", timers, err)
			}
			state, err := store.ReadCoordinatorState()
			if err != nil || len(state.Events) != 0 {
				t.Fatalf("revoked timer published an event: %+v, err=%v", state.Events, err)
			}
		})
	}
}

func TestCoordinatorTimerPublicationConflictIsInspectable(t *testing.T) {
	store := NewStore(t.TempDir())
	due := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	createCoordinatorTimerFixture(t, store, due, "backend")
	if err := store.EnqueueInternalTaskEvent(CoordinatorTimerEventID("reminder-1"), "other", "c1", "backend", coordinatorTimerTestScope("backend")); err != nil {
		t.Fatal(err)
	}
	if err := store.ReconcileCoordinatorTimers(due, coordinatorTimerTestScope("backend")); err == nil {
		t.Fatal("conflicting event identity was accepted")
	}
	timers, err := store.CoordinatorTimers()
	if err != nil || len(timers) != 1 || timers[0].Status != CoordinatorTimerScheduled || timers[0].LastError == "" {
		t.Fatalf("publication conflict was not retained: timers=%+v err=%v", timers, err)
	}
}

func TestCoordinatorTimerConcurrentCancelAndPublishHaveOneBoundary(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	due := time.Now().UTC().Truncate(time.Second)
	createCoordinatorTimerFixture(t, store, due, "backend")
	scope := coordinatorTimerTestScope("backend")
	start := make(chan struct{})
	var wg sync.WaitGroup
	var reconcileErr, cancelErr error
	var cancelled CoordinatorTimer
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		reconcileErr = store.ReconcileCoordinatorTimers(due, scope)
	}()
	go func() {
		defer wg.Done()
		<-start
		cancelled, cancelErr = NewStore(root).CancelCoordinatorTimer("reminder-1", due)
	}()
	close(start)
	wg.Wait()
	if reconcileErr != nil || cancelErr != nil {
		t.Fatalf("race errors: reconcile=%v cancel=%v", reconcileErr, cancelErr)
	}
	store = NewStore(root)
	timers, err := store.CoordinatorTimers()
	if err != nil || len(timers) != 1 {
		t.Fatalf("timer state = %+v, err=%v", timers, err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if timers[0].Status == CoordinatorTimerCancelled {
		if len(state.Events) != 0 || cancelled.Status != CoordinatorTimerCancelled {
			t.Fatalf("cancel won but publication exists: timer=%+v events=%+v", timers[0], state.Events)
		}
		return
	}
	if timers[0].Status != CoordinatorTimerPublished || len(state.Events) != 1 || cancelled.EventID != CoordinatorTimerEventID(timers[0].ID) {
		t.Fatalf("publication won without one visible event: timer=%+v cancel=%+v events=%+v", timers[0], cancelled, state.Events)
	}
}

func TestCoordinatorTimerStateReopensAndNormalizesOffset(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	due := time.Date(2026, 12, 4, 12, 30, 0, 0, time.FixedZone("-05", -5*60*60))
	timer := createCoordinatorTimerFixture(t, store, due, "backend")
	store = NewStore(root)
	rows, err := store.CoordinatorTimers()
	if err != nil || len(rows) != 1 || !rows[0].DueAt.Equal(due.UTC()) || rows[0].DueAt.Location() != time.UTC {
		t.Fatalf("reopened timer = %+v, err=%v", rows, err)
	}
	if timer.DueAt.Location() != time.UTC {
		t.Fatalf("created timer due instant was not normalized to UTC: %s", timer.DueAt.Location())
	}
	if _, err := os.Stat(filepath.Join(store.Root(), "coordinator-timers.json")); err != nil {
		t.Fatalf("timer state is not in the project delegation store: %v", err)
	}
}
