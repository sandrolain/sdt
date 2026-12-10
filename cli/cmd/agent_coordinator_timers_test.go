//go:build unix

package cmd

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

func coordinatorTimerCLIProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Cleanup(func() {
		snapshotRoot := filepath.Join(root, ".sdt", "delegation", "coordinator-context")
		rootFS, err := os.OpenRoot(snapshotRoot)
		if os.IsNotExist(err) {
			return
		}
		if err != nil {
			t.Error(err)
			return
		}
		walkErr := fs.WalkDir(rootFS.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			mode := os.FileMode(0o600)
			if entry.IsDir() {
				mode = 0o700
			}
			return rootFS.Chmod(path, mode)
		})
		if err := rootFS.Close(); err != nil {
			t.Error(err)
		}
		if walkErr != nil {
			t.Error(walkErr)
		}
	})
	t.Chdir(root)
	cfg := ProjectConfig{Project: "timer-test", Group: "timer-test", Delegation: validDelegationConfig()}
	cfg.Delegation.Agents[0].Roles = []string{"backend"}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Agent.Command = []string{executable, "--acp"}
	config := buildProjectConfigContent(&cfg, "")
	if err := os.WriteFile(filepath.Join(root, sdtConfigFile), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	planDir := filepath.Join(root, "context", "plan")
	if err := os.MkdirAll(planDir, 0o700); err != nil {
		t.Fatal(err)
	}
	plan := "---\nkind: plan\nstatus: active\n---\n\n## Phase 1\n\n- [ ] Implement the pinned assignment <!-- c1 -->\n"
	if err := os.WriteFile(filepath.Join(planDir, "current.md"), []byte(plan), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func timerCreateCommand(id, dueAt, workID, role string) *cobra.Command {
	cmd := &cobra.Command{}
	cmd.Flags().String("id", "", "")
	cmd.Flags().String("due-at", "", "")
	cmd.Flags().String("work-id", "", "")
	cmd.Flags().String("role", "", "")
	_ = cmd.Flags().Set("id", id)
	_ = cmd.Flags().Set("due-at", dueAt)
	_ = cmd.Flags().Set("work-id", workID)
	_ = cmd.Flags().Set("role", role)
	return cmd
}

func timerCancelCommand(id string) *cobra.Command {
	cmd := &cobra.Command{}
	cmd.Flags().String("id", "", "")
	_ = cmd.Flags().Set("id", id)
	return cmd
}

func TestCoordinatorTimerCLIUsesCurrentAuthorizedAssignment(t *testing.T) {
	root := coordinatorTimerCLIProject(t)
	cmd := timerCreateCommand("follow-up", "2026-12-05T12:30:00+02:00", "c1", "backend")
	if err := runAgentCoordinatorTimerCreate(cmd, nil); err != nil {
		t.Fatal(err)
	}
	store := delegation.NewStore(root)
	timers, err := store.CoordinatorTimers()
	if err != nil || len(timers) != 1 {
		t.Fatalf("created timers = %+v, err=%v", timers, err)
	}
	if timers[0].ID != "follow-up" || timers[0].WorkID != "c1" || timers[0].Role != "backend" ||
		timers[0].Plan != "context/plan/current.md" || timers[0].Phase != "Phase 1" ||
		!timers[0].DueAt.Equal(time.Date(2026, 12, 5, 10, 30, 0, 0, time.UTC)) {
		t.Fatalf("created timer did not retain the approved snapshot and UTC instant: %+v", timers[0])
	}

	var listedOutput bytes.Buffer
	listed := &cobra.Command{}
	listed.SetOut(&listedOutput)
	if err := runAgentCoordinatorTimerList(listed, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(listedOutput.String(), "follow-up scheduled") || !strings.Contains(listedOutput.String(), "role=backend") {
		t.Fatalf("timer list output = %q", listedOutput.String())
	}
	cancel := timerCancelCommand("follow-up")
	if err := runAgentCoordinatorTimerCancel(cancel, nil); err != nil {
		t.Fatal(err)
	}
	timers, err = store.CoordinatorTimers()
	if err != nil || len(timers) != 1 || timers[0].Status != delegation.CoordinatorTimerCancelled {
		t.Fatalf("cancelled timer = %+v, err=%v", timers, err)
	}
	if err := runAgentCoordinatorTimerCreate(cmd, nil); err != nil {
		t.Fatal(err)
	}
	timers, err = store.CoordinatorTimers()
	if err != nil || len(timers) != 1 || timers[0].Status != delegation.CoordinatorTimerCancelled {
		t.Fatalf("recreating a retained ID changed its disposition: timers=%+v err=%v", timers, err)
	}
}

func TestCoordinatorBrokerReconcilesDueTimerToInternalInboxWithoutViewer(t *testing.T) {
	root := coordinatorTimerCLIProject(t)
	cfg, _, store, err := coordinatorProject()
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureCLIProjectCoordinatorConversation(store); err != nil {
		t.Fatal(err)
	}
	roles := coordinatorConfiguredRoles(cfg.Delegation)
	scope, err := coordinatorProjectScope(root, roles)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	if _, err := store.CreateCoordinatorTimer(delegation.CoordinatorTimer{
		ID: "viewer-closed", DueAt: now, WorkID: "c1", Role: "backend",
	}, scope, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := reconcileDueCoordinatorTimers(now, root, roles, store); err != nil {
		t.Fatal(err)
	}
	if err := reconcileDueCoordinatorTimers(now.Add(time.Second), root, roles, store); err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil || len(state.Events) != 1 || state.Events[0].Producer != "timer" || state.Events[0].Status != delegation.CoordinatorEventPending {
		t.Fatalf("due timer did not produce one pending internal inbox event: %+v, err=%v", state.Events, err)
	}
	dispatches := 0
	runtime := delegation.CoordinatorRuntime{
		Store: store, Owner: "viewer-closed-test", Lease: time.Minute,
		Dispatch: func(_ context.Context, taskID string, item delegation.CoordinatorWorkItem, role string) error {
			dispatches++
			if taskID == "" || item.ID != "c1" || role != "backend" {
				t.Fatalf("timer dispatched task=%q item=%+v role=%q", taskID, item, role)
			}
			return nil
		},
	}
	if err := runtime.ProcessInternalEvent(context.Background(), state.Events[0].ID, scope); err != nil {
		t.Fatal(err)
	}
	state, err = store.ReadCoordinatorState()
	if err != nil || dispatches != 1 || len(state.Events) != 1 || state.Events[0].Status != delegation.CoordinatorEventAdmitted {
		t.Fatalf("timer task admission = dispatches %d events %+v err=%v", dispatches, state.Events, err)
	}
}

func TestCoordinatorTimerCLIAuthorizationAndDueTimeValidation(t *testing.T) {
	for _, tc := range []struct {
		name, due, workID, role, want string
	}{
		{name: "offset required", due: "2026-12-05T12:00:00", workID: "c1", role: "backend", want: "RFC3339 timestamp"},
		{name: "single digit clock hour", due: "2026-12-05T1:00:00Z", workID: "c1", role: "backend", want: "RFC3339 timestamp"},
		{name: "comma fraction separator", due: "2026-12-05T12:00:00,125Z", workID: "c1", role: "backend", want: "RFC3339 timestamp"},
		{name: "positive offset hour out of range", due: "2026-12-05T12:00:00+24:00", workID: "c1", role: "backend", want: "out of range"},
		{name: "positive offset minute out of range", due: "2026-12-05T12:00:00+00:60", workID: "c1", role: "backend", want: "out of range"},
		{name: "negative offset hour out of range", due: "2026-12-05T12:00:00-24:00", workID: "c1", role: "backend", want: "out of range"},
		{name: "negative offset minute out of range", due: "2026-12-05T12:00:00-00:60", workID: "c1", role: "backend", want: "out of range"},
		{name: "unknown assignment", due: "2026-12-05T12:00:00Z", workID: "c2", role: "backend", want: "not eligible"},
		{name: "unauthorized role", due: "2026-12-05T12:00:00Z", workID: "c1", role: "reviewer", want: "not authorized"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := coordinatorTimerCLIProject(t)
			cmd := timerCreateCommand("invalid", tc.due, tc.workID, tc.role)
			err := runAgentCoordinatorTimerCreate(cmd, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("create error = %v, want %q", err, tc.want)
			}
			timers, listErr := delegation.NewStore(root).CoordinatorTimers()
			if listErr != nil || len(timers) != 0 {
				t.Fatalf("rejected timer input persisted records %+v, err=%v", timers, listErr)
			}
		})
	}
}

func TestCoordinatorTimerCLIValidRFC3339OffsetsNormalizeAtStoredPrecision(t *testing.T) {
	root := coordinatorTimerCLIProject(t)
	cases := []struct {
		id, due string
		want    time.Time
	}{
		{id: "utc", due: "2026-12-05T12:00:00Z", want: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)},
		{id: "positive", due: "2026-12-05T12:00:00+02:30", want: time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)},
		{id: "negative", due: "2026-12-05T12:00:00-03:30", want: time.Date(2026, 12, 5, 15, 30, 0, 0, time.UTC)},
		{id: "fractional", due: "2026-12-05T12:00:00.123456789+02:30", want: time.Date(2026, 12, 5, 9, 30, 0, 123456789, time.UTC)},
	}
	for _, tc := range cases {
		if err := runAgentCoordinatorTimerCreate(timerCreateCommand(tc.id, tc.due, "c1", "backend"), nil); err != nil {
			t.Fatalf("create %s: %v", tc.id, err)
		}
	}
	timers, err := delegation.NewStore(root).CoordinatorTimers()
	if err != nil || len(timers) != len(cases) {
		t.Fatalf("valid timers = %+v, err=%v", timers, err)
	}
	byID := make(map[string]time.Time, len(timers))
	for _, timer := range timers {
		byID[timer.ID] = timer.DueAt
	}
	for _, tc := range cases {
		got, ok := byID[tc.id]
		if !ok || !got.Equal(tc.want) || got.Location() != time.UTC || got.Nanosecond() != tc.want.Nanosecond() {
			t.Errorf("timer %q due instant = %s (%s), want %s at stored precision", tc.id, got, got.Location(), tc.want)
		}
	}
}

func TestCoordinatorTimerCLIReportsPublishedEventAtCancellation(t *testing.T) {
	root := coordinatorTimerCLIProject(t)
	cfg, _, store, err := coordinatorProject()
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureCLIProjectCoordinatorConversation(store); err != nil {
		t.Fatal(err)
	}
	scope, err := coordinatorProjectScope(root, coordinatorConfiguredRoles(cfg.Delegation))
	if err != nil {
		t.Fatal(err)
	}
	timer, err := store.CreateCoordinatorTimer(delegation.CoordinatorTimer{
		ID: "published", DueAt: time.Now().UTC().Add(-time.Minute), WorkID: "c1", Role: "backend",
	}, scope, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReconcileCoordinatorTimers(time.Now().UTC(), scope); err != nil {
		t.Fatal(err)
	}
	cmd := timerCancelCommand(timer.ID)
	if err := runAgentCoordinatorTimerCancel(cmd, nil); err != nil {
		t.Fatal(err)
	}
	rows, err := store.CoordinatorTimers()
	if err != nil || len(rows) != 1 || rows[0].Status != delegation.CoordinatorTimerPublished || rows[0].EventID == "" {
		t.Fatalf("published timer cancellation result = %+v, err=%v", rows, err)
	}
}
