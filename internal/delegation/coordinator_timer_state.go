package delegation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const (
	CoordinatorTimerScheduled       = "scheduled"
	CoordinatorTimerPublished       = "published"
	CoordinatorTimerCancelled       = "cancelled"
	CoordinatorTimerRejected        = "rejected"
	coordinatorTimerStateVersion    = 1
	coordinatorTimerLimitPerProject = 1000 // Bounds each broker scan while retaining inspectable timer history.
)

// CoordinatorTimer is a project-local one-shot authorization. The assignment
// snapshot and fingerprint bind the timer to the mandate that existed at creation.
type CoordinatorTimer struct {
	ID                string    `json:"id"`
	DueAt             time.Time `json:"due_at"`
	Plan              string    `json:"plan"`
	Phase             string    `json:"phase"`
	WorkID            string    `json:"work_id"`
	Role              string    `json:"role"`
	OriginFingerprint string    `json:"origin_fingerprint"`
	Status            string    `json:"status"`
	EventID           string    `json:"event_id,omitempty"`
	LastError         string    `json:"last_error,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type coordinatorTimerState struct {
	SchemaVersion int                         `json:"schema_version"`
	Timers        map[string]CoordinatorTimer `json:"timers,omitempty"`
}

// CoordinatorTimerEventID derives the stable internal event key for one timer.
func CoordinatorTimerEventID(id string) string {
	digest := sha256.Sum256([]byte(id))
	return "timer" + hex.EncodeToString(digest[:16])
}

// CreateCoordinatorTimer persists an explicitly requested one-shot timer and
// captures the authorized task assignment that gives it meaning.
func (s *Store) CreateCoordinatorTimer(timer CoordinatorTimer, scope CoordinatorScope, at time.Time) (CoordinatorTimer, error) {
	if !safeID.MatchString(timer.ID) || timer.DueAt.IsZero() {
		return CoordinatorTimer{}, fmt.Errorf("timer requires a valid id and due instant")
	}
	if err := validateCoordinatorScope(scope); err != nil {
		return CoordinatorTimer{}, err
	}
	item, ok := scope.Items[timer.WorkID]
	if !ok || item.Plan != scope.Plan || item.Phase != scope.Phase {
		return CoordinatorTimer{}, fmt.Errorf("timer target is not an eligible assignment in the current scope")
	}
	if !coordinatorTimerRoleAllowed(item, timer.Role) {
		return CoordinatorTimer{}, fmt.Errorf("timer role %q is not authorized for assignment %q", timer.Role, item.ID)
	}
	fingerprint, err := coordinatorAssignmentFingerprint(scope, item)
	if err != nil {
		return CoordinatorTimer{}, err
	}
	timer.Plan = item.Plan
	timer.Phase = item.Phase
	timer.OriginFingerprint = fingerprint
	timer.DueAt = timer.DueAt.UTC()
	if timer.DueAt.Nanosecond() == 0 {
		timer.DueAt = timer.DueAt.Truncate(time.Second)
	}
	at = at.UTC()
	timer.Status = CoordinatorTimerScheduled
	timer.CreatedAt = at
	timer.UpdatedAt = at

	var result CoordinatorTimer
	err = s.WithLock("coordinator-timers", func() error {
		state, err := s.readCoordinatorTimerState()
		if err != nil {
			return err
		}
		if current, exists := state.Timers[timer.ID]; exists {
			if !sameCoordinatorTimerRequest(current, timer) {
				return fmt.Errorf("coordinator timer id %q was reused with different content", timer.ID)
			}
			result = current
			return nil
		}
		if len(state.Timers) >= coordinatorTimerLimitPerProject {
			return fmt.Errorf("project has reached the limit of %d retained coordinator timers", coordinatorTimerLimitPerProject)
		}
		state.Timers[timer.ID] = timer
		if err := s.writeCoordinatorTimerState(state); err != nil {
			return err
		}
		result = timer
		return nil
	})
	return result, err
}

// CoordinatorTimers returns timers in due-time and ID order for inspection.
func (s *Store) CoordinatorTimers() ([]CoordinatorTimer, error) {
	state, err := s.readCoordinatorTimerState()
	if err != nil {
		return nil, err
	}
	rows := make([]CoordinatorTimer, 0, len(state.Timers))
	for _, timer := range state.Timers {
		rows = append(rows, timer)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].DueAt.Equal(rows[j].DueAt) {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].DueAt.Before(rows[j].DueAt)
	})
	return rows, nil
}

// CancelCoordinatorTimer serializes cancellation with publication. If the event
// was already enqueued before a crash, cancellation reconciles the timer to its
// published disposition and returns its event reference instead of hiding it.
func (s *Store) CancelCoordinatorTimer(id string, at time.Time) (CoordinatorTimer, error) {
	if !safeID.MatchString(id) {
		return CoordinatorTimer{}, fmt.Errorf("invalid coordinator timer id %q", id)
	}
	var result CoordinatorTimer
	err := s.WithLock("coordinator-timers", func() error {
		state, err := s.readCoordinatorTimerState()
		if err != nil {
			return err
		}
		timer, exists := state.Timers[id]
		if !exists {
			return fmt.Errorf("coordinator timer %q not found", id)
		}
		if timer.Status == CoordinatorTimerScheduled {
			coordinatorState, err := s.ReadCoordinatorState()
			if err != nil {
				return err
			}
			eventID := CoordinatorTimerEventID(timer.ID)
			if event, found := coordinatorInternalEvent(&coordinatorState, eventID); found {
				if !coordinatorTimerEventMatches(timer, event) {
					return fmt.Errorf("coordinator event %q conflicts with timer %q", eventID, id)
				}
				timer.Status = CoordinatorTimerPublished
				timer.EventID = eventID
				timer.LastError = ""
			} else {
				timer.Status = CoordinatorTimerCancelled
				timer.LastError = ""
			}
			timer.UpdatedAt = at.UTC()
			state.Timers[id] = timer
			if err := s.writeCoordinatorTimerState(state); err != nil {
				return err
			}
		}
		result = timer
		return nil
	})
	return result, err
}

// ReconcileCoordinatorTimers publishes due timers through the durable internal
// event inbox. The timer lock spans validation, event publication, and state
// advancement so cancellation has an unambiguous before/after boundary.
func (s *Store) ReconcileCoordinatorTimers(now time.Time, scope CoordinatorScope) error {
	if err := validateCoordinatorScope(scope); err != nil {
		return err
	}
	return s.WithLock("coordinator-timers", func() error {
		return s.reconcileCoordinatorTimersLocked(now, scope)
	})
}

func (s *Store) reconcileCoordinatorTimersLocked(now time.Time, scope CoordinatorScope) error {
	state, err := s.readCoordinatorTimerState()
	if err != nil {
		return err
	}
	coordinatorState, err := s.ReadCoordinatorState()
	if err != nil {
		return err
	}
	events := make(map[string]CoordinatorEvent, len(coordinatorState.Events))
	for _, event := range coordinatorState.Events {
		events[event.ID] = event
	}
	ids := make([]string, 0, len(state.Timers))
	for id := range state.Timers {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		left, right := state.Timers[ids[i]], state.Timers[ids[j]]
		if left.DueAt.Equal(right.DueAt) {
			return ids[i] < ids[j]
		}
		return left.DueAt.Before(right.DueAt)
	})
	var result error
	changed := false
	for _, id := range ids {
		timer := state.Timers[id]
		timerChanged, err := s.reconcileCoordinatorTimer(now, scope, coordinatorState.Conversation.ID, &timer, events)
		if timerChanged {
			state.Timers[id] = timer
			changed = true
		}
		result = errors.Join(result, err)
	}
	if changed {
		result = errors.Join(result, s.writeCoordinatorTimerState(state))
	}
	return result
}

func (s *Store) reconcileCoordinatorTimer(now time.Time, scope CoordinatorScope, conversationID string, timer *CoordinatorTimer, events map[string]CoordinatorEvent) (bool, error) {
	if timer.Status != CoordinatorTimerScheduled || now.Before(timer.DueAt) {
		return false, nil
	}
	eventID := CoordinatorTimerEventID(timer.ID)
	if event, found := events[eventID]; found {
		if coordinatorTimerEventMatches(*timer, event) {
			setCoordinatorTimerPublished(timer, eventID, now)
			return true, nil
		}
		err := fmt.Errorf("coordinator event %q conflicts with timer %q", eventID, timer.ID)
		timer.LastError = err.Error()
		timer.UpdatedAt = now.UTC()
		return true, err
	}
	if reason := coordinatorTimerScopeError(*timer, scope); reason != "" {
		timer.Status = CoordinatorTimerRejected
		timer.LastError = reason
		timer.UpdatedAt = now.UTC()
		return true, nil
	}
	if err := s.EnqueueInternalTaskEvent(eventID, "timer", timer.WorkID, timer.Role, scope); err != nil {
		timer.LastError = err.Error()
		timer.UpdatedAt = now.UTC()
		return true, fmt.Errorf("publish timer %q: %w", timer.ID, err)
	}
	event := CoordinatorEvent{
		ID: eventID, Kind: CoordinatorEventInternalTask, Producer: "timer",
		ConversationID: conversationID, WorkID: timer.WorkID,
		TargetRole: timer.Role, OriginFingerprint: timer.OriginFingerprint,
	}
	events[eventID] = event
	setCoordinatorTimerPublished(timer, eventID, now)
	return true, nil
}

func setCoordinatorTimerPublished(timer *CoordinatorTimer, eventID string, now time.Time) {
	timer.Status = CoordinatorTimerPublished
	timer.EventID = eventID
	timer.LastError = ""
	timer.UpdatedAt = now.UTC()
}

func coordinatorTimerRoleAllowed(item CoordinatorWorkItem, role string) bool {
	for _, allowed := range item.Roles {
		if allowed == role {
			return true
		}
	}
	return false
}

func coordinatorTimerScopeError(timer CoordinatorTimer, scope CoordinatorScope) string {
	item, ok := scope.Items[timer.WorkID]
	if !ok || item.Plan != timer.Plan || item.Phase != timer.Phase {
		return "the timer assignment is no longer present in the current approved scope"
	}
	if !coordinatorTimerRoleAllowed(item, timer.Role) {
		return "the timer role is no longer authorized for the assignment"
	}
	fingerprint, err := coordinatorAssignmentFingerprint(scope, item)
	if err != nil {
		return "the timer assignment could not be verified: " + err.Error()
	}
	if fingerprint != timer.OriginFingerprint {
		return "the timer assignment changed after it was scheduled"
	}
	return ""
}

func coordinatorTimerEventMatches(timer CoordinatorTimer, event CoordinatorEvent) bool {
	return event.ID == CoordinatorTimerEventID(timer.ID) && event.Kind == CoordinatorEventInternalTask &&
		event.Producer == "timer" && event.WorkID == timer.WorkID && event.TargetRole == timer.Role &&
		event.OriginFingerprint == timer.OriginFingerprint
}

func sameCoordinatorTimerRequest(left, right CoordinatorTimer) bool {
	return left.ID == right.ID && left.DueAt.Equal(right.DueAt) && left.Plan == right.Plan && left.Phase == right.Phase &&
		left.WorkID == right.WorkID && left.Role == right.Role && left.OriginFingerprint == right.OriginFingerprint
}

func (s *Store) readCoordinatorTimerState() (coordinatorTimerState, error) {
	path := filepath.Join(s.root, "coordinator-timers.json")
	data, err := os.ReadFile(path) //#nosec G304 -- fixed file below Store.root (.sdt/delegation)
	if os.IsNotExist(err) {
		return coordinatorTimerState{SchemaVersion: coordinatorTimerStateVersion, Timers: map[string]CoordinatorTimer{}}, nil
	}
	if err != nil {
		return coordinatorTimerState{}, err
	}
	var state coordinatorTimerState
	if err := json.Unmarshal(data, &state); err != nil {
		return coordinatorTimerState{}, fmt.Errorf("decode coordinator timers: %w", err)
	}
	if state.SchemaVersion != coordinatorTimerStateVersion {
		return coordinatorTimerState{}, fmt.Errorf("unsupported coordinator timer state version %d", state.SchemaVersion)
	}
	if state.Timers == nil {
		state.Timers = map[string]CoordinatorTimer{}
	}
	if err := validateCoordinatorTimerState(state); err != nil {
		return coordinatorTimerState{}, err
	}
	return state, nil
}

func (s *Store) writeCoordinatorTimerState(state coordinatorTimerState) error {
	if err := validateCoordinatorTimerState(state); err != nil {
		return err
	}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(s.root, "coordinator-timers.json"), append(data, '\n'))
}

func validateCoordinatorTimerState(state coordinatorTimerState) error {
	if state.SchemaVersion != coordinatorTimerStateVersion {
		return fmt.Errorf("unsupported coordinator timer state version %d", state.SchemaVersion)
	}
	for id, timer := range state.Timers {
		if id != timer.ID || !safeID.MatchString(id) || timer.DueAt.IsZero() || timer.Plan == "" || timer.Phase == "" ||
			timer.WorkID == "" || !safeID.MatchString(timer.Role) || !safeID.MatchString(timer.OriginFingerprint) ||
			timer.CreatedAt.IsZero() || timer.UpdatedAt.IsZero() {
			return fmt.Errorf("coordinator timer %q has an invalid identity or assignment snapshot", id)
		}
		switch timer.Status {
		case CoordinatorTimerScheduled:
			if timer.EventID != "" {
				return fmt.Errorf("coordinator timer %q has fields inconsistent with status %q", id, timer.Status)
			}
		case CoordinatorTimerCancelled:
			if timer.EventID != "" || timer.LastError != "" {
				return fmt.Errorf("coordinator timer %q has fields inconsistent with status %q", id, timer.Status)
			}
		case CoordinatorTimerPublished:
			if timer.EventID != CoordinatorTimerEventID(id) || timer.LastError != "" {
				return fmt.Errorf("coordinator timer %q has fields inconsistent with status %q", id, timer.Status)
			}
		case CoordinatorTimerRejected:
			if timer.EventID != "" || timer.LastError == "" {
				return fmt.Errorf("coordinator timer %q has fields inconsistent with status %q", id, timer.Status)
			}
		default:
			return fmt.Errorf("coordinator timer %q has unknown status %q", id, timer.Status)
		}
	}
	return nil
}
