//go:build unix

package cmd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
)

func TestCoordinatorScheduleCoalescesMissedOccurrences(t *testing.T) {
	root := t.TempDir()
	store := delegation.NewStore(root)
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	due := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	schedule := ProjectCoordinatorSchedule{
		ID: "weekly-check", Plan: "context/plan/current.md", Phase: "Phase 1", WorkID: "c4", Role: "backend",
		DueAt: due.Format(time.RFC3339), Every: "1h",
	}
	if err := enqueueDueCoordinatorSchedules(due.Add(3*time.Hour), []ProjectCoordinatorSchedule{schedule}, store); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Events) != 1 || state.Events[0].Kind != delegation.CoordinatorEventTimer ||
		state.Events[0].ScheduleID != schedule.ID || !state.Events[0].OccurrenceAt.Equal(due.Add(3*time.Hour)) || state.Events[0].SkippedCount != 3 {
		t.Fatalf("schedule occurrence was not coalesced to the latest due time: %+v", state.Events)
	}
	cursors, err := store.ReadCoordinatorScheduleState()
	if err != nil {
		t.Fatal(err)
	}
	if !cursors.Cursors[schedule.ID].Equal(due.Add(3 * time.Hour)) {
		t.Fatalf("schedule cursor = %v", cursors.Cursors[schedule.ID])
	}
	store = delegation.NewStore(root)
	if err := enqueueDueCoordinatorSchedules(due.Add(4*time.Hour), []ProjectCoordinatorSchedule{schedule}, store); err != nil {
		t.Fatal(err)
	}
	state, err = store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Events) != 2 || state.Events[1].SkippedCount != 0 {
		t.Fatalf("next schedule occurrence was duplicated or coalesced incorrectly: %+v", state.Events)
	}
}

func TestCoordinatorRemovedScheduleCancelsPendingOccurrence(t *testing.T) {
	root := t.TempDir()
	store := delegation.NewStore(root)
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	schedule := ProjectCoordinatorSchedule{
		ID: "removed", Plan: "context/plan/current.md", Phase: "Phase 1", WorkID: "c4", Role: "backend",
		DueAt: now.Format(time.RFC3339),
	}
	if err := enqueueDueCoordinatorSchedules(now, []ProjectCoordinatorSchedule{schedule}, store); err != nil {
		t.Fatal(err)
	}
	if err := processProjectCoordinator(context.Background(), root, store, &ProjectConfig{}, nil, "test"); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Events) != 1 || state.Events[0].Status != delegation.CoordinatorEventCancelled {
		t.Fatalf("removed schedule occurrence was not cancelled: %+v", state.Events)
	}
}

func TestCoordinatorScheduleIntervalChangeUsesOriginalDueTime(t *testing.T) {
	store := delegation.NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	due := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	schedule := ProjectCoordinatorSchedule{
		ID: "interval-change", Plan: "context/plan/current.md", Phase: "Phase 1", WorkID: "c4", Role: "backend",
		DueAt: due.Format(time.RFC3339), Every: "1h",
	}
	if err := enqueueDueCoordinatorSchedules(due.Add(time.Hour), []ProjectCoordinatorSchedule{schedule}, store); err != nil {
		t.Fatal(err)
	}
	schedule.Every = "2h"
	if err := enqueueDueCoordinatorSchedules(due.Add(2*time.Hour), []ProjectCoordinatorSchedule{schedule}, store); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Events) != 2 || state.Events[1].SkippedCount != 0 {
		t.Fatalf("interval change introduced skipped occurrences: %+v", state.Events)
	}
}

func TestCoordinatorScheduleDispatchesOnceFromConfiguredSelection(t *testing.T) {
	store := delegation.NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	schedule := ProjectCoordinatorSchedule{
		ID: "deterministic", Plan: "context/plan/current.md", Phase: "Phase 1", WorkID: "c4", Role: "backend",
		DueAt: now.Format(time.RFC3339),
	}
	if err := enqueueDueCoordinatorSchedules(now, []ProjectCoordinatorSchedule{schedule}, store); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil || len(state.Events) != 1 {
		t.Fatalf("read scheduled event: %+v, %v", state.Events, err)
	}
	item := delegation.CoordinatorWorkItem{
		ID: schedule.WorkID, Plan: schedule.Plan, Phase: schedule.Phase, Roles: []string{schedule.Role}, Brief: "Review this checklist item.",
	}
	scope := delegation.CoordinatorScope{Plan: item.Plan, Phase: item.Phase, Items: map[string]delegation.CoordinatorWorkItem{item.ID: item}}
	dispatches := 0
	runtime := delegation.CoordinatorRuntime{
		Store: store, Owner: "test-scheduler", Lease: time.Minute, Turn: coordinatorScheduledTurn(schedule),
		Dispatch: func(_ context.Context, id string, work delegation.CoordinatorWorkItem, role string) error {
			dispatches++
			if id == "" || work.ID != item.ID || role != schedule.Role {
				t.Fatalf("unexpected dispatch: %q, %+v, %q", id, work, role)
			}
			return nil
		},
	}
	if err := runtime.Process(context.Background(), state.Events[0].ID, scope); err != nil {
		t.Fatal(err)
	}
	_ = runtime.Process(context.Background(), state.Events[0].ID, scope)
	if dispatches != 1 {
		t.Fatalf("schedule dispatched %d times", dispatches)
	}
}

func TestCoordinatorInvalidScheduleDoesNotBlockReadyEvents(t *testing.T) {
	root := t.TempDir()
	store := delegation.NewStore(root)
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	schedule := ProjectCoordinatorSchedule{
		ID: "then-canceled", Plan: "context/plan/current.md", Phase: "Phase 1", WorkID: "c4", Role: "backend",
		DueAt: now.Format(time.RFC3339),
	}
	if err := enqueueDueCoordinatorSchedules(now, []ProjectCoordinatorSchedule{schedule}, store); err != nil {
		t.Fatal(err)
	}
	valid := schedule
	valid.ID = "independent"
	invalid := schedule
	invalid.ID, invalid.DueAt = "invalid", "not a time"
	cfg := &ProjectConfig{Coordinator: ProjectCoordinatorConfig{Schedules: []ProjectCoordinatorSchedule{invalid, valid}}}
	if err := processProjectCoordinator(context.Background(), root, store, cfg, nil, "test"); err == nil || !strings.Contains(err.Error(), "due_at") {
		t.Fatalf("expected invalid schedule error, got %v", err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Events) != 2 || state.Events[0].Status != delegation.CoordinatorEventCancelled || state.Events[1].ScheduleID != valid.ID {
		t.Fatalf("invalid schedule blocked independent events: %+v", state.Events)
	}
}

func TestCoordinatorOneOffScheduleRemainsDurableAndDoesNotRepeat(t *testing.T) {
	store := delegation.NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	due := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	schedule := ProjectCoordinatorSchedule{
		ID: "one-off", Plan: "context/plan/current.md", Phase: "Phase 1", WorkID: "c4", Role: "backend",
		DueAt: due.Format(time.RFC3339), Expires: due.Add(24 * time.Hour).Format(time.RFC3339),
	}
	if err := enqueueDueCoordinatorSchedules(due.Add(time.Hour), []ProjectCoordinatorSchedule{schedule}, store); err != nil {
		t.Fatal(err)
	}
	if err := enqueueDueCoordinatorSchedules(due.Add(2*time.Hour), []ProjectCoordinatorSchedule{schedule}, store); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Events) != 1 || state.Events[0].Status != delegation.CoordinatorEventPending || !state.Events[0].OccurrenceAt.Equal(due) {
		t.Fatalf("one-off occurrence did not remain pending exactly once: %+v", state.Events)
	}
}
