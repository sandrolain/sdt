//go:build unix

package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

const (
	coordinatorBrokerWorkerArg  = "--sdt-delegation-worker="
	coordinatorPlanField        = ctxTypePlan
	coordinatorPhaseField       = "phase"
	coordinatorEmptyScopeMarker = "none"
)

var (
	agentCoordinatorCmd                 = &cobra.Command{Use: "coordinator", Short: "Manage the project background coordinator"}
	agentCoordinatorBrokerCmd           = &cobra.Command{Use: "broker", Short: "Manage the project-local coordinator service"}
	agentCoordinatorBrokerStartCmd      = &cobra.Command{Use: ctxBudgetGroupStart, Args: cobra.NoArgs, RunE: runAgentCoordinatorBrokerStart}
	agentCoordinatorBrokerStopCmd       = &cobra.Command{Use: "stop", Args: cobra.NoArgs, RunE: runAgentCoordinatorBrokerStop}
	agentCoordinatorBrokerStatusCmd     = &cobra.Command{Use: "status", Args: cobra.NoArgs, RunE: runAgentCoordinatorBrokerStatus}
	agentCoordinatorBrokerRunCmd        = &cobra.Command{Use: "run", Hidden: true, Args: cobra.ArbitraryArgs, RunE: runAgentCoordinatorBroker}
	agentCoordinatorBrokerSupervisedCmd = &cobra.Command{Use: "supervised", Short: "Run the coordinator under an OS supervisor", Args: cobra.NoArgs, RunE: runAgentCoordinatorBrokerSupervised}
)

var coordinatorScheduleIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

func init() {
	agentCoordinatorBrokerRunCmd.Flags().String("project-root", "", "Project root")
	agentCoordinatorBrokerCmd.AddCommand(agentCoordinatorBrokerStartCmd, agentCoordinatorBrokerStopCmd, agentCoordinatorBrokerStatusCmd, agentCoordinatorBrokerRunCmd, agentCoordinatorBrokerSupervisedCmd)
	agentCoordinatorCmd.AddCommand(agentCoordinatorBrokerCmd)
	agentCmd.AddCommand(agentCoordinatorCmd)
}

type coordinatorBrokerStatus struct {
	Status    string                      `json:"status"`
	Running   bool                        `json:"running"`
	Worker    *delegation.ProcessIdentity `json:"worker,omitempty"`
	StartedAt time.Time                   `json:"started_at,omitempty"`
	Mode      string                      `json:"mode,omitempty"`
}

func coordinatorProject() (*ProjectConfig, string, *delegation.Store, error) {
	cfg, root, err := findProjectConfigAt()
	if err != nil {
		return nil, "", nil, err
	}
	if cfg == nil || root == "" {
		return nil, "", nil, fmt.Errorf("coordinator service requires a valid project .sdt.yaml")
	}
	return cfg, root, delegation.NewStore(root), nil
}

func runAgentCoordinatorBrokerStart(cmd *cobra.Command, _ []string) error {
	cfg, root, store, err := coordinatorProject()
	if err != nil {
		return err
	}
	if len(cfg.Agent.Command) == 0 || strings.TrimSpace(cfg.Agent.Command[0]) == "" {
		return fmt.Errorf("coordinator service requires agent.command in .sdt.yaml")
	}
	if err := validateDelegationConfig(cfg.Delegation); err != nil {
		return err
	}
	if len(coordinatorConfiguredRoles(cfg.Delegation)) == 0 {
		return fmt.Errorf("coordinator service requires delegation.agents roles")
	}
	if _, err := exec.LookPath(cfg.Agent.Command[0]); err != nil {
		return fmt.Errorf("configured agent executable is unavailable: %w", err)
	}
	state, err := ensureCoordinatorBroker(root, store)
	if err != nil {
		return err
	}
	mode := state.Mode
	if mode == "" {
		mode = delegation.CoordinatorBrokerManual
	}
	status := coordinatorBrokerStatus{Status: delegation.CoordinatorBrokerRunning, Running: true, Worker: state.Worker, StartedAt: state.StartedAt, Mode: mode}
	if mode == delegation.CoordinatorBrokerSupervised {
		return outputAction(cmd, "Coordinator service is running under its OS supervisor.\n", status)
	}
	return outputAction(cmd, fmt.Sprintf("Coordinator service running (pid %d)\n", state.Worker.PID), status)
}

func ensureCoordinatorBroker(root string, store *delegation.Store) (delegation.CoordinatorBrokerState, error) {
	return ensureCoordinatorBrokerWithStart(root, store, delegation.CoordinatorBrokerManual, startCoordinatorBrokerWorker)
}

func startCoordinatorBrokerWorker(root, logPath string) (delegation.ProcessIdentity, error) {
	executable, err := os.Executable()
	if err != nil {
		return delegation.ProcessIdentity{}, err
	}
	return delegation.StartWorker(executable, root, logPath, "agent", "coordinator", "broker", "run", "--project-root", root)
}

func ensureCoordinatorBrokerWithStart(root string, store *delegation.Store, mode string, start func(string, string) (delegation.ProcessIdentity, error)) (delegation.CoordinatorBrokerState, error) {
	var state delegation.CoordinatorBrokerState
	err := store.WithLock("coordinator-broker-start", func() error {
		var err error
		state, err = store.ReadCoordinatorBrokerState()
		if err != nil {
			return err
		}
		if state.Worker != nil {
			alive, inspectErr := delegation.InspectWorker(*state.Worker)
			if inspectErr != nil {
				return fmt.Errorf("existing coordinator service cannot be verified: %w", inspectErr)
			}
			if alive {
				return nil
			}
		}
		if err := os.MkdirAll(store.Root(), 0o700); err != nil {
			return err
		}
		identity, err := start(root, filepath.Join(store.Root(), "coordinator-broker.log"))
		if err != nil {
			return fmt.Errorf("start coordinator service: %w", err)
		}
		state = delegation.CoordinatorBrokerState{Worker: &identity, StartedAt: time.Now().UTC(), Mode: mode}
		if err := store.WriteCoordinatorBrokerState(state); err != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = delegation.StopWorkerGroup(ctx, identity) //nolint:errcheck
			cancel()
			return err
		}
		return nil
	})
	return state, err
}

func runAgentCoordinatorBrokerStop(cmd *cobra.Command, _ []string) error {
	_, _, store, err := coordinatorProject()
	if err != nil {
		return err
	}
	stopped := false
	err = store.WithLock("coordinator-broker-start", func() error {
		state, err := store.ReadCoordinatorBrokerState()
		if err != nil {
			return err
		}
		if state.Worker == nil {
			return nil
		}
		if state.Mode == delegation.CoordinatorBrokerSupervised {
			return fmt.Errorf("coordinator service is supervised; stop the project LaunchAgent to stop it")
		}
		alive, err := delegation.InspectWorker(*state.Worker)
		if err != nil {
			return fmt.Errorf("coordinator service state is uncertain: %w", err)
		}
		if alive {
			ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Second)
			err = delegation.StopWorkerGroup(ctx, *state.Worker)
			cancel()
			if err != nil {
				return err
			}
		}
		state.Worker = nil
		if err := store.WriteCoordinatorBrokerState(state); err != nil {
			return err
		}
		stopped = true
		return nil
	})
	if err != nil {
		return err
	}
	if !stopped {
		return outputAction(cmd, "Coordinator service is not running.\n", coordinatorBrokerStatus{Status: delegation.CoordinatorBrokerStopped})
	}
	return outputAction(cmd, "Coordinator service stopped.\n", coordinatorBrokerStatus{Status: delegation.CoordinatorBrokerStopped})
}

func runAgentCoordinatorBrokerStatus(cmd *cobra.Command, _ []string) error {
	_, _, store, err := coordinatorProject()
	if err != nil {
		return err
	}
	state, err := store.ReadCoordinatorBrokerState()
	if err != nil {
		return err
	}
	health := store.ReadCoordinatorBrokerHealth()
	view := coordinatorBrokerStatus{Status: health.Status, Running: health.Status == delegation.CoordinatorBrokerRunning, Worker: state.Worker, StartedAt: state.StartedAt, Mode: health.Mode}
	if getFormat(cmd) == formatText {
		switch view.Status {
		case delegation.CoordinatorBrokerRunning:
			if state.Worker == nil {
				return outputAction(cmd, "Coordinator service is running.\n", view)
			}
			return outputAction(cmd, fmt.Sprintf("Coordinator service running (pid %d, %s)\n", state.Worker.PID, view.Mode), view)
		case delegation.CoordinatorBrokerUnknown:
			return outputAction(cmd, "Coordinator service state is unknown; no work was started.\n", view)
		default:
			return outputAction(cmd, "Coordinator service is stopped. Run `sdt agent coordinator broker start` to resume work.\n", view)
		}
	}
	return outputTask(cmd, view)
}

func runAgentCoordinatorBrokerSupervised(cmd *cobra.Command, _ []string) error {
	cfg, root, store, err := coordinatorProject()
	if err != nil {
		return err
	}
	if err := validateCoordinatorBrokerConfig(cfg); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return store.WithLock("coordinator-broker-supervisor", func() error {
		return superviseCoordinatorBroker(ctx, root, store)
	})
}

func validateCoordinatorBrokerConfig(cfg *ProjectConfig) error {
	if len(cfg.Agent.Command) == 0 || strings.TrimSpace(cfg.Agent.Command[0]) == "" {
		return fmt.Errorf("coordinator service requires agent.command in .sdt.yaml")
	}
	if err := validateDelegationConfig(cfg.Delegation); err != nil {
		return err
	}
	if len(coordinatorConfiguredRoles(cfg.Delegation)) == 0 {
		return fmt.Errorf("coordinator service requires delegation.agents roles")
	}
	if _, err := exec.LookPath(cfg.Agent.Command[0]); err != nil {
		return fmt.Errorf("configured agent executable is unavailable: %w", err)
	}
	return nil
}

func superviseCoordinatorBroker(ctx context.Context, root string, store *delegation.Store) error {
	return superviseCoordinatorBrokerWithStart(ctx, root, store, startCoordinatorBrokerWorker)
}

func superviseCoordinatorBrokerWithStart(ctx context.Context, root string, store *delegation.Store, start func(string, string) (delegation.ProcessIdentity, error)) error {
	for {
		keepRunning, err := coordinatorSupervisorStep(ctx, root, store, start)
		if err != nil {
			return err
		}
		if !keepRunning {
			return nil
		}
	}
}

func coordinatorSupervisorStep(ctx context.Context, root string, store *delegation.Store, start func(string, string) (delegation.ProcessIdentity, error)) (bool, error) {
	state, err := ensureCoordinatorBrokerWithStart(root, store, delegation.CoordinatorBrokerSupervised, start)
	if err != nil {
		return false, err
	}
	if state.Worker == nil {
		return false, fmt.Errorf("supervised coordinator did not record a worker")
	}
	if state.Mode == "" {
		state.Mode = delegation.CoordinatorBrokerManual
	}
	if state.Mode == delegation.CoordinatorBrokerManual {
		// An existing manually started service remains the only consumer. The
		// supervisor waits and adopts the project when that owner stops.
		return waitCoordinatorSupervisor(ctx, time.Second) == nil, nil
	}
	if state.Mode != delegation.CoordinatorBrokerSupervised {
		return false, fmt.Errorf("coordinator service ownership mode is unknown")
	}
	alive, err := delegation.InspectWorker(*state.Worker)
	if err != nil {
		return false, fmt.Errorf("supervised coordinator state is unknown: %w", err)
	}
	if !alive {
		return false, fmt.Errorf("supervised coordinator exited; the OS supervisor should restart it")
	}
	if err := waitCoordinatorSupervisor(ctx, time.Second); err == nil {
		return true, nil
	} else if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return false, err
	}
	return false, stopSupervisedCoordinator(store, *state.Worker)
}

func stopSupervisedCoordinator(store *delegation.Store, worker delegation.ProcessIdentity) error {
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	stopErr := delegation.StopWorkerGroup(stopCtx, worker)
	cancel()
	if stopErr != nil {
		return stopErr
	}
	return clearCoordinatorBrokerOwner(store, worker.StartToken)
}

func waitCoordinatorSupervisor(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func clearCoordinatorBrokerOwner(store *delegation.Store, token string) error {
	return store.WithLock("coordinator-broker-start", func() error {
		state, err := store.ReadCoordinatorBrokerState()
		if err != nil {
			return err
		}
		if state.Worker == nil || state.Worker.StartToken != token {
			return nil
		}
		state.Worker = nil
		state.Mode = ""
		return store.WriteCoordinatorBrokerState(state)
	})
}

func runAgentCoordinatorBroker(cmd *cobra.Command, args []string) error {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	token := ""
	for _, arg := range args {
		if strings.HasPrefix(arg, coordinatorBrokerWorkerArg) {
			token = strings.TrimPrefix(arg, coordinatorBrokerWorkerArg)
		}
	}
	if !validWorkerToken(token) || syscall.Getpgrp() != os.Getpid() {
		return fmt.Errorf("coordinator worker identity is invalid")
	}
	root, err := filepath.Abs(getStringFlag(cmd, "project-root", false))
	if err != nil {
		return err
	}
	store := delegation.NewStore(root)
	identity := delegation.ProcessIdentity{PID: os.Getpid(), GroupID: os.Getpid(), StartToken: token}
	deadline := time.Now().Add(3 * time.Second)
	for {
		state, err := store.ReadCoordinatorBrokerState()
		if err != nil {
			return err
		}
		if state.Worker != nil && state.Worker.StartToken == token {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("coordinator worker ownership was not persisted")
		}
		time.Sleep(25 * time.Millisecond)
	}
	return runCoordinatorService(ctx, root, store, identity)
}

func validWorkerToken(token string) bool {
	if len(token) != 32 {
		return false
	}
	_, err := hex.DecodeString(token)
	return err == nil
}

func runCoordinatorService(ctx context.Context, root string, store *delegation.Store, identity delegation.ProcessIdentity) error {
	if err := ensureCLIProjectCoordinatorConversation(store); err != nil {
		return err
	}
	owner := fmt.Sprintf("service-%s", identity.StartToken)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		cfg, projectRoot, err := findProjectConfigAt()
		if err != nil || cfg == nil || projectRoot != root {
			return fmt.Errorf("coordinator service requires the original project .sdt.yaml")
		}
		if len(cfg.Agent.Command) == 0 || strings.TrimSpace(cfg.Agent.Command[0]) == "" {
			return fmt.Errorf("coordinator service requires agent.command in .sdt.yaml")
		}
		if err := validateDelegationConfig(cfg.Delegation); err != nil {
			return err
		}
		roles := coordinatorConfiguredRoles(cfg.Delegation)
		if len(roles) == 0 {
			return fmt.Errorf("coordinator service requires delegation.agents roles")
		}
		if err := processProjectCoordinator(ctx, root, store, cfg, roles, owner); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "coordinator event deferred:", err)
		}
		if err := verifyCoordinatorOwnership(store, identity); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func verifyCoordinatorOwnership(store *delegation.Store, identity delegation.ProcessIdentity) error {
	state, err := store.ReadCoordinatorBrokerState()
	if err != nil {
		return err
	}
	if state.Worker == nil || state.Worker.StartToken != identity.StartToken {
		return fmt.Errorf("coordinator service ownership changed")
	}
	return nil
}

func ensureCLIProjectCoordinatorConversation(store *delegation.Store) error {
	state, err := store.ReadCoordinatorState()
	if err != nil {
		return err
	}
	if state.Conversation.ID == "" {
		return store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"})
	}
	return nil
}

func coordinatorConfiguredRoles(config DelegationConfig) []string {
	seen := map[string]bool{}
	var roles []string
	for _, agent := range config.Agents {
		for _, role := range agent.Roles {
			if role != "" && !seen[role] {
				seen[role] = true
				roles = append(roles, role)
			}
		}
	}
	return roles
}

func validateCoordinatorSchedule(schedule ProjectCoordinatorSchedule) (time.Time, time.Duration, time.Time, error) {
	if !coordinatorScheduleIDPattern.MatchString(schedule.ID) || strings.TrimSpace(schedule.Plan) == "" ||
		strings.TrimSpace(schedule.Phase) == "" || strings.TrimSpace(schedule.WorkID) == "" {
		return time.Time{}, 0, time.Time{}, fmt.Errorf("coordinator schedule identity, plan, phase, and work_id are required")
	}
	if _, ok := roleLookup(schedule.Role); !ok {
		return time.Time{}, 0, time.Time{}, fmt.Errorf("coordinator schedule %q has an unknown role", schedule.ID)
	}
	if filepath.IsAbs(schedule.Plan) || filepath.Clean(schedule.Plan) == "." || filepath.Clean(schedule.Plan) == ".." || strings.HasPrefix(filepath.Clean(schedule.Plan), ".."+string(filepath.Separator)) {
		return time.Time{}, 0, time.Time{}, fmt.Errorf("coordinator schedule %q plan must be project-relative", schedule.ID)
	}
	dueAt, err := time.Parse(time.RFC3339, schedule.DueAt)
	if err != nil {
		return time.Time{}, 0, time.Time{}, fmt.Errorf("coordinator schedule %q due_at must be RFC3339", schedule.ID)
	}
	var every time.Duration
	if schedule.Every != "" {
		every, err = time.ParseDuration(schedule.Every)
		if err != nil || every <= 0 {
			return time.Time{}, 0, time.Time{}, fmt.Errorf("coordinator schedule %q every must be a positive duration", schedule.ID)
		}
	}
	var expires time.Time
	if schedule.Expires != "" {
		expires, err = time.Parse(time.RFC3339, schedule.Expires)
		if err != nil || !expires.After(dueAt) {
			return time.Time{}, 0, time.Time{}, fmt.Errorf("coordinator schedule %q expires must follow due_at", schedule.ID)
		}
	}
	return dueAt.UTC(), every, expires.UTC(), nil
}

func enqueueDueCoordinatorSchedules(now time.Time, schedules []ProjectCoordinatorSchedule, store *delegation.Store) error {
	state, err := store.ReadCoordinatorScheduleState()
	if err != nil {
		return err
	}
	counts := make(map[string]int, len(schedules))
	for _, schedule := range schedules {
		counts[schedule.ID]++
	}
	var result error
	for _, schedule := range schedules {
		if counts[schedule.ID] != 1 {
			if counts[schedule.ID] > 1 {
				result = errors.Join(result, fmt.Errorf("coordinator schedule %q is declared more than once", schedule.ID))
				counts[schedule.ID] = 0
			}
			continue
		}
		if err := enqueueDueCoordinatorSchedule(now, schedule, &state, store); err != nil {
			result = errors.Join(result, err)
		}
	}
	return errors.Join(result, store.WriteCoordinatorScheduleState(state))
}

func enqueueDueCoordinatorSchedule(now time.Time, schedule ProjectCoordinatorSchedule, state *delegation.CoordinatorScheduleState, store *delegation.Store) error {
	dueAt, every, expires, err := validateCoordinatorSchedule(schedule)
	if err != nil {
		return err
	}
	latest, skipped, due, err := coordinatorScheduleOccurrence(now, dueAt, every, expires, state.Cursors[schedule.ID])
	if err != nil || !due {
		return err
	}
	payload, err := json.Marshal(map[string]string{
		"schedule_id": schedule.ID, coordinatorPlanField: filepath.ToSlash(filepath.Clean(schedule.Plan)),
		coordinatorPhaseField: schedule.Phase, "work_id": schedule.WorkID, metadataRoleKey: schedule.Role,
	})
	if err != nil {
		return err
	}
	if err := store.EnqueueCoordinatorEvent(delegation.CoordinatorEvent{
		ID: coordinatorScheduleEventID(schedule.ID, latest), Kind: delegation.CoordinatorEventTimer, ConversationID: "projectbot",
		DestinationChatID: delegation.CoordinatorChatMain,
		ScheduleID:        schedule.ID, OccurrenceAt: latest, SkippedCount: skipped, Payload: payload,
	}); err != nil {
		return err
	}
	state.Cursors[schedule.ID] = latest
	return nil
}

func coordinatorScheduleOccurrence(now, dueAt time.Time, every time.Duration, expires, cursor time.Time) (time.Time, uint64, bool, error) {
	latest := dueAt
	var skipped uint64
	if every > 0 {
		if now.Before(dueAt) {
			return time.Time{}, 0, false, nil
		}
		elapsedSteps := now.Sub(dueAt) / every
		occurrences, err := coordinatorDurationCount(elapsedSteps)
		if err != nil {
			return time.Time{}, 0, false, err
		}
		latest = dueAt.Add(elapsedSteps * every)
		if !cursor.IsZero() {
			if !latest.After(cursor) {
				return time.Time{}, 0, false, nil
			}
			skipped = occurrences
			if !cursor.Before(dueAt) {
				cursorSteps, err := coordinatorDurationCount(cursor.Sub(dueAt) / every)
				if err != nil {
					return time.Time{}, 0, false, err
				}
				skipped -= cursorSteps + 1
			}
		} else {
			skipped = occurrences
		}
	} else if !cursor.IsZero() || now.Before(dueAt) {
		return time.Time{}, 0, false, nil
	}
	if !expires.IsZero() && (now.After(expires) || latest.After(expires)) {
		return time.Time{}, 0, false, nil
	}
	return latest, skipped, true, nil
}

func coordinatorDurationCount(value time.Duration) (uint64, error) {
	if value < 0 {
		return 0, fmt.Errorf("coordinator schedule occurrence count is negative")
	}
	return uint64(value), nil
}

func coordinatorScheduleEventID(scheduleID string, occurrence time.Time) string {
	digest := sha256.Sum256([]byte(scheduleID + "\x00" + occurrence.UTC().Format(time.RFC3339Nano)))
	return "schedule" + hex.EncodeToString(digest[:16])
}

func activeCoordinatorSchedule(schedules []ProjectCoordinatorSchedule, id string) (ProjectCoordinatorSchedule, bool) {
	if id == "" {
		return ProjectCoordinatorSchedule{}, false
	}
	var match ProjectCoordinatorSchedule
	found := false
	for _, schedule := range schedules {
		if schedule.ID == id {
			if found {
				return ProjectCoordinatorSchedule{}, false
			}
			match, found = schedule, true
		}
	}
	return match, found
}

func coordinatorScheduleMatchesEvent(schedule ProjectCoordinatorSchedule, event delegation.CoordinatorEvent, now time.Time) bool {
	dueAt, every, expires, err := validateCoordinatorSchedule(schedule)
	if err != nil || event.ScheduleID != schedule.ID || event.OccurrenceAt.Before(dueAt) || event.OccurrenceAt.After(now) {
		return false
	}
	if !expires.IsZero() && (now.After(expires) || event.OccurrenceAt.After(expires)) {
		return false
	}
	var payload struct {
		ScheduleID string `json:"schedule_id"`
		Plan       string `json:"plan"`
		Phase      string `json:"phase"`
		WorkID     string `json:"work_id"`
		Role       string `json:"role"`
	}
	if json.Unmarshal(event.Payload, &payload) != nil || payload.ScheduleID != schedule.ID ||
		filepath.ToSlash(filepath.Clean(payload.Plan)) != filepath.ToSlash(filepath.Clean(schedule.Plan)) ||
		payload.Phase != schedule.Phase || payload.WorkID != schedule.WorkID || payload.Role != schedule.Role {
		return false
	}
	if every == 0 {
		return event.OccurrenceAt.Equal(dueAt)
	}
	if event.OccurrenceAt.Sub(dueAt)%every != 0 {
		return false
	}
	return true
}

func processProjectCoordinator(ctx context.Context, root string, store *delegation.Store, cfg *ProjectConfig, roles []string, owner string) error {
	scheduleErr := enqueueDueCoordinatorSchedules(time.Now().UTC(), cfg.Coordinator.Schedules, store)
	if err := reconcileDueCoordinatorTimers(time.Now().UTC(), root, roles, store); err != nil {
		scheduleErr = errors.Join(scheduleErr, err)
	}
	if err := enqueueProjectTaskTransitions(root, store); err != nil {
		return errors.Join(scheduleErr, err)
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		return err
	}
	var pending []delegation.CoordinatorEvent
	now := time.Now()
	for _, event := range state.Events {
		if event.Status == delegation.CoordinatorEventPending || (event.Status == delegation.CoordinatorEventClaimed && !now.Before(event.ClaimExpiresAt)) {
			pending = append(pending, event)
		}
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].CreatedAt.Before(pending[j].CreatedAt) })
	for _, event := range pending {
		scopeRoles := roles
		if event.ScheduleID != "" {
			schedule, ok := activeCoordinatorSchedule(cfg.Coordinator.Schedules, event.ScheduleID)
			if !ok || !coordinatorScheduleMatchesEvent(schedule, event, time.Now().UTC()) {
				if err := store.CancelCoordinatorEvent(event.ID, "the configured schedule was canceled, changed, or expired", time.Now()); err != nil {
					return err
				}
				continue
			}
		}
		if err := processCLIProjectCoordinatorEvent(ctx, root, store, cfg, scopeRoles, owner, event); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			_ = store.SetCoordinatorEventError(event.ID, err.Error()) //nolint:errcheck
		}
	}
	return scheduleErr
}

func reconcileDueCoordinatorTimers(now time.Time, root string, roles []string, store *delegation.Store) error {
	scope, err := coordinatorProjectScope(root, roles)
	if err != nil {
		return err
	}
	return store.ReconcileCoordinatorTimers(now, scope)
}

func processCLIProjectCoordinatorEvent(ctx context.Context, root string, store *delegation.Store, cfg *ProjectConfig, roles []string, owner string, event delegation.CoordinatorEvent) error {
	state, err := store.ReadCoordinatorState()
	if err != nil {
		return err
	}
	if state.Conversation.ID == "" {
		return fmt.Errorf("coordinator conversation is not initialized")
	}
	scope, schedule, scheduled, handled, err := coordinatorEventScope(root, store, cfg, roles, event)
	if err != nil {
		return err
	}
	if handled {
		return nil
	}
	baseDispatch := coordinatorTaskDispatcherWith(root, runCoordinatorTaskCommand)
	dispatch := coordinatorGuardedTaskDispatcher(root, event, baseDispatch)
	if event.Kind == delegation.CoordinatorEventInternalTask {
		runtime := delegation.CoordinatorRuntime{Store: store, Owner: owner, Lease: 3 * time.Minute, Dispatch: dispatch}
		return runtime.ProcessInternalEvent(ctx, event.ID, scope)
	}
	turn, err := coordinatorEventTurn(root, store, cfg, schedule, scheduled)
	if err != nil {
		return err
	}
	runtime := delegation.CoordinatorRuntime{
		Store: store, Owner: owner, Lease: 3 * time.Minute,
		Turn:     turn,
		Dispatch: dispatch,
	}
	return runtime.Process(ctx, event.ID, scope)
}

func coordinatorEventScope(root string, store *delegation.Store, cfg *ProjectConfig, roles []string, event delegation.CoordinatorEvent) (delegation.CoordinatorScope, ProjectCoordinatorSchedule, bool, bool, error) {
	scope, err := coordinatorProjectScope(root, roles)
	if err != nil {
		return delegation.CoordinatorScope{}, ProjectCoordinatorSchedule{}, false, false, err
	}
	schedule, scheduled := activeCoordinatorSchedule(cfg.Coordinator.Schedules, event.ScheduleID)
	if event.ScheduleID == "" {
		return scope, schedule, scheduled, false, nil
	}
	if !scheduled || !coordinatorScheduleMatchesEvent(schedule, event, time.Now().UTC()) {
		return delegation.CoordinatorScope{}, schedule, scheduled, true, store.CancelCoordinatorEvent(event.ID, "the configured schedule was canceled, changed, or expired", time.Now())
	}
	item, ok := scope.Items[schedule.WorkID]
	if !ok || item.Plan != schedule.Plan || item.Phase != schedule.Phase || !delegationContains(item.Roles, schedule.Role) {
		return delegation.CoordinatorScope{}, schedule, scheduled, true, store.CancelCoordinatorEvent(event.ID, "the scheduled plan item is no longer eligible", time.Now())
	}
	item.Roles = []string{schedule.Role}
	scope = delegation.CoordinatorScope{Plan: item.Plan, Phase: item.Phase, Items: map[string]delegation.CoordinatorWorkItem{item.ID: item}}
	return scope, schedule, scheduled, false, nil
}

func coordinatorEventTurn(root string, store *delegation.Store, cfg *ProjectConfig, schedule ProjectCoordinatorSchedule, scheduled bool) (delegation.CoordinatorTurn, error) {
	if scheduled {
		return coordinatorScheduledTurn(schedule), nil
	}
	executable, err := exec.LookPath(cfg.Agent.Command[0])
	if err != nil {
		return nil, fmt.Errorf("configured agent executable is unavailable: %w", err)
	}
	command := append([]string{executable}, cfg.Agent.Command[1:]...)
	models := cfg.Agent.Models
	if len(models) == 0 && strings.TrimSpace(cfg.Agent.Model) != "" {
		models = []string{cfg.Agent.Model}
	}
	return delegation.ACPCoordinatorTurn{Store: store, Root: root, Command: command, Models: models, Version: version}.Run, nil
}

func coordinatorGuardedTaskDispatcher(root string, event delegation.CoordinatorEvent, base delegation.CoordinatorDispatch) delegation.CoordinatorDispatch {
	return func(dispatchCtx context.Context, taskID string, item delegation.CoordinatorWorkItem, role string) error {
		latestConfig, latestRoot, err := findProjectConfigAt()
		if err != nil || latestConfig == nil || latestRoot != root {
			return fmt.Errorf("coordinator mandate changed before task dispatch")
		}
		if err := validateDelegationConfig(latestConfig.Delegation); err != nil {
			return err
		}
		latestScope, err := coordinatorProjectScope(root, coordinatorConfiguredRoles(latestConfig.Delegation))
		if err != nil {
			return err
		}
		current, ok := latestScope.Items[item.ID]
		if !ok || !delegationContains(current.Roles, role) {
			return fmt.Errorf("coordinator task mandate changed before dispatch")
		}
		if err := constrainScheduledDispatch(latestConfig, event, item, role, &current); err != nil {
			return err
		}
		if !sameCoordinatorWorkItemSnapshot(current, item) {
			return fmt.Errorf("coordinator task mandate changed before dispatch")
		}
		return base(dispatchCtx, taskID, current, role)
	}
}

func constrainScheduledDispatch(cfg *ProjectConfig, event delegation.CoordinatorEvent, item delegation.CoordinatorWorkItem, role string, current *delegation.CoordinatorWorkItem) error {
	if event.ScheduleID == "" {
		return nil
	}
	schedule, ok := activeCoordinatorSchedule(cfg.Coordinator.Schedules, event.ScheduleID)
	if !ok || !coordinatorScheduleMatchesEvent(schedule, event, time.Now().UTC()) || schedule.WorkID != item.ID || schedule.Role != role {
		return fmt.Errorf("coordinator schedule was canceled or changed before dispatch")
	}
	current.Roles = []string{schedule.Role}
	return nil
}

// The configured schedule is the mandate. Reuse the runtime's dispatch validation
// and receipts without asking a model to decide whether to start the task.
func coordinatorScheduledTurn(schedule ProjectCoordinatorSchedule) delegation.CoordinatorTurn {
	return func(context.Context, string, string) (string, string, error) {
		output, err := json.Marshal(delegation.CoordinatorDecision{
			Action: "dispatch",
			WorkID: schedule.WorkID,
			Role:   schedule.Role,
		})
		return "", string(output), err
	}
}

func sameCoordinatorWorkItemSnapshot(left, right delegation.CoordinatorWorkItem) bool {
	return left.ID == right.ID && left.Brief == right.Brief && left.Plan == right.Plan && left.Phase == right.Phase &&
		sameStrings(left.Roles, right.Roles) && sameStrings(left.Capabilities, right.Capabilities)
}

func runCoordinatorTaskCommand(ctx context.Context, root, executable string, args []string) error {
	command := exec.CommandContext(ctx, executable, args...) //#nosec G204 -- The executable and fixed argv are selected by the host dispatcher.
	command.Dir = root
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	return command.Run()
}

func enqueueProjectTaskTransitions(root string, store *delegation.Store) error {
	tasks, err := delegation.NewOrchestrationStore(root).List()
	if err != nil {
		return err
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		return err
	}
	lastSeen := map[string]uint64{}
	destinationByTask := map[string]string{}
	for _, event := range state.Events {
		if event.Kind == delegation.CoordinatorEventTaskTransition && event.WorkID != "" && event.Revision > lastSeen[event.WorkID] {
			lastSeen[event.WorkID] = event.Revision
		}
	}
	for _, action := range state.Actions {
		if action.DestinationChatID != "" {
			destinationByTask[action.TaskID] = action.DestinationChatID
		}
	}
	conversationID := state.Conversation.ID
	for _, task := range tasks {
		if len(task.Events) == 0 {
			continue
		}
		startAt := 0
		if lastSeen[task.ID] == 0 {
			startAt = len(task.Events) - 1
		}
		for _, transition := range task.Events[startAt:] {
			if transition.ID <= lastSeen[task.ID] {
				continue
			}
			fields := map[string]string{"event": transition.Type, ctxMapNameSummary: transition.Summary}
			if transition.ID == task.Revision {
				fields["status"] = string(task.Status)
			}
			payload, err := json.Marshal(fields)
			if err != nil {
				return err
			}
			id := coordinatorTransitionID(task.ID, transition.ID)
			if err := store.EnqueueCoordinatorEvent(delegation.CoordinatorEvent{ID: id, Kind: delegation.CoordinatorEventTaskTransition, ConversationID: conversationID, DestinationChatID: destinationByTask[task.ID], WorkID: task.ID, Revision: transition.ID, Payload: payload}); err != nil {
				return err
			}
			lastSeen[task.ID] = transition.ID
		}
	}
	return nil
}

func coordinatorTransitionID(taskID string, revision uint64) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d", taskID, revision)))
	return "task" + hex.EncodeToString(digest[:16])
}

func coordinatorProjectScope(root string, roles []string) (delegation.CoordinatorScope, error) {
	empty := delegation.CoordinatorScope{Plan: coordinatorEmptyScopeMarker, Phase: coordinatorEmptyScopeMarker, Items: map[string]delegation.CoordinatorWorkItem{}}
	if len(roles) == 0 {
		return empty, nil
	}
	plan, content, found, err := coordinatorActivePlan(root)
	if err != nil {
		return delegation.CoordinatorScope{}, err
	}
	if !found {
		return empty, nil
	}
	_, body := contextwiki.SplitFrontmatter(content)
	return coordinatorScopeFromPlan(plan, strings.Split(body, "\n"), roles, empty), nil
}

func coordinatorActivePlan(root string) (string, string, bool, error) {
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", false, err
	}
	paths, err := filepath.Glob(filepath.Join(root, "context", "plan", "*.md"))
	if err != nil {
		return "", "", false, err
	}
	var activePath, activeContent string
	activeCount := 0
	for _, path := range paths {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		relative, err := filepath.Rel(resolvedRoot, resolved)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		data, err := os.ReadFile(resolved) //#nosec G304 -- resolved plan paths remain within project root
		if err != nil {
			continue
		}
		content := string(data)
		if contextwiki.FrontmatterField(content, "kind") == ctxTypePlan && contextwiki.FrontmatterField(content, "status") == ctxWikiStatusActive {
			activePath, activeContent = filepath.ToSlash(relative), content
			activeCount++
		}
	}
	return activePath, activeContent, activeCount == 1, nil
}

func coordinatorScopeFromPlan(plan string, lines []string, roles []string, empty delegation.CoordinatorScope) delegation.CoordinatorScope {
	for index, line := range lines {
		heading := strings.TrimSpace(line)
		if !strings.HasPrefix(heading, "## Phase ") {
			continue
		}
		phase := strings.TrimPrefix(heading, "## ")
		items := coordinatorPhaseItems(lines, index+1, plan, phase, roles)
		if len(items) > 0 {
			return delegation.CoordinatorScope{Plan: plan, Phase: phase, Items: items}
		}
	}
	return empty
}

func coordinatorPhaseItems(lines []string, start int, plan, phase string, roles []string) map[string]delegation.CoordinatorWorkItem {
	items := make(map[string]delegation.CoordinatorWorkItem)
	for i := start; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "## "); i++ {
		itemLine := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(itemLine, "- [ ] ") {
			continue
		}
		brief, id, ok := coordinatorPlanChecklistItem(strings.TrimSpace(strings.TrimPrefix(itemLine, "- [ ] ")))
		if !ok {
			continue
		}
		items[id] = delegation.CoordinatorWorkItem{ID: id, Brief: brief, Plan: plan, Phase: phase, Roles: append([]string(nil), roles...)}
		if len(items) >= 50 {
			break
		}
	}
	return items
}

func coordinatorPlanChecklistItem(brief string) (string, string, bool) {
	start := strings.LastIndex(brief, "<!-- c")
	if start < 0 {
		return "", "", false
	}
	end := strings.Index(brief[start:], " -->")
	if end < 0 {
		return "", "", false
	}
	id := brief[start+5 : start+end]
	if len(id) < 2 || id[0] != 'c' {
		return "", "", false
	}
	return strings.TrimSpace(brief[:start]), id, true
}
