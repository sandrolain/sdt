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
	"strings"
	"time"
)

const coordinatorStateVersion = 1

var ErrCoordinatorEventNotFound = errors.New("coordinator event not found")

const (
	coordinatorApprovalConflict    = "coordinator approval %q already has a different decision"
	CoordinatorEventUserMessage    = "user_message"
	CoordinatorEventTaskTransition = "task_transition"
	CoordinatorEventTimer          = "timer"
	CoordinatorEventInternalTask   = "internal_task"
	CoordinatorEventPending        = "pending"
	CoordinatorEventClaimed        = "claimed"
	CoordinatorEventAcknowledged   = "acknowledged"
	CoordinatorEventFailed         = "failed"
	CoordinatorEventCancelled      = "cancelled"
	CoordinatorEventRejected       = "rejected"
	CoordinatorEventAdmitted       = "admitted"
	CoordinatorHandoffOrigin       = "agent_handoff"
	CoordinatorChatMain            = "main"
	CoordinatorWakePending         = "pending"
	CoordinatorWakeClaimed         = "claimed"
	CoordinatorWakeSent            = "sent"
	CoordinatorWakeRetry           = "retry"
	CoordinatorWakeUncertain       = "uncertain"
	CoordinatorWakeUnsupported     = "unsupported"
	CoordinatorWakeFailed          = "failed"
	coordinatorWakeMaxAttempts     = 3
)

// CoordinatorState persists the logical conversation and work handoff state
// independently of any ACP process.
type CoordinatorState struct {
	SchemaVersion    int                                   `json:"schema_version"`
	Conversation     CoordinatorConversation               `json:"conversation"`
	Events           []CoordinatorEvent                    `json:"events,omitempty"`
	Actions          map[string]CoordinatorAction          `json:"actions,omitempty"`
	Deliveries       map[string]CoordinatorDelivery        `json:"deliveries,omitempty"`
	Notifications    map[string]CoordinatorNotification    `json:"notifications,omitempty"`
	TaskReservations map[string]CoordinatorTaskReservation `json:"task_reservations,omitempty"`
}

// CoordinatorTaskReservation selects one durable task identity and role for a
// pinned assignment. A conflict reason is a fail-closed sentinel for ambiguous
// history; it intentionally carries no selected task or role.
type CoordinatorTaskReservation struct {
	AssignmentFingerprint string `json:"assignment_fingerprint"`
	TaskID                string `json:"task_id,omitempty"`
	Role                  string `json:"role,omitempty"`
	EventID               string `json:"event_id,omitempty"`
	ConflictReason        string `json:"conflict_reason,omitempty"`
}

type CoordinatorConversation struct {
	ID        string    `json:"id"`
	SessionID string    `json:"session_id,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type CoordinatorEvent struct {
	ID                string          `json:"id"`
	Kind              string          `json:"kind"`
	Producer          string          `json:"producer,omitempty"`
	TargetRole        string          `json:"target_role,omitempty"`
	OriginFingerprint string          `json:"origin_fingerprint,omitempty"`
	TaskID            string          `json:"task_id,omitempty"`
	ConversationID    string          `json:"conversation_id"`
	Origin            string          `json:"origin,omitempty"`
	SourceChatID      string          `json:"source_chat_id,omitempty"`
	SourceMessageID   string          `json:"source_message_id,omitempty"`
	DestinationChatID string          `json:"destination_chat_id,omitempty"`
	WorkID            string          `json:"work_id,omitempty"`
	Revision          uint64          `json:"revision,omitempty"`
	ScheduleID        string          `json:"schedule_id,omitempty"`
	OccurrenceAt      time.Time       `json:"occurrence_at,omitempty"`
	SkippedCount      uint64          `json:"skipped_count,omitempty"`
	Payload           json.RawMessage `json:"payload,omitempty"`
	Status            string          `json:"status"`
	ClaimOwner        string          `json:"claim_owner,omitempty"`
	ClaimGeneration   uint64          `json:"claim_generation"`
	Attempts          uint8           `json:"attempts,omitempty"`
	ClaimExpiresAt    time.Time       `json:"claim_expires_at,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	AcknowledgedAt    time.Time       `json:"acknowledged_at,omitempty"`
	LastError         string          `json:"last_error,omitempty"`
}

type CoordinatorAction struct {
	ID                string    `json:"id"`
	EventID           string    `json:"event_id"`
	TaskID            string    `json:"task_id"`
	WorkID            string    `json:"work_id"`
	Role              string    `json:"role"`
	Brief             string    `json:"brief"`
	Plan              string    `json:"plan"`
	Phase             string    `json:"phase"`
	DestinationChatID string    `json:"destination_chat_id,omitempty"`
	Roles             []string  `json:"roles,omitempty"`
	Capabilities      []string  `json:"capabilities,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

type CoordinatorDelivery struct {
	ID                 string    `json:"id"`
	ConversationID     string    `json:"conversation_id"`
	DestinationChatID  string    `json:"destination_chat_id,omitempty"`
	EventID            string    `json:"event_id,omitempty"`
	Kind               string    `json:"kind,omitempty"`
	Content            string    `json:"content"`
	TaskIDs            []string  `json:"task_ids,omitempty"`
	TargetWorkID       string    `json:"target_work_id,omitempty"`
	TargetRole         string    `json:"target_role,omitempty"`
	TargetBrief        string    `json:"target_brief,omitempty"`
	TargetPlan         string    `json:"target_plan,omitempty"`
	TargetPhase        string    `json:"target_phase,omitempty"`
	TargetRevision     string    `json:"target_revision,omitempty"`
	TargetRoles        []string  `json:"target_roles,omitempty"`
	TargetCapabilities []string  `json:"target_capabilities,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	PublishedAt        time.Time `json:"published_at,omitempty"`
	DecisionEventID    string    `json:"decision_event_id,omitempty"`
	ResolvedAt         time.Time `json:"resolved_at,omitempty"`
}

// CoordinatorNotification is the durable state of one host-originated wake. It is
// separate from card visibility and deduplicated by delivery ID. An expired claim
// becomes uncertain: the process may have submitted the turn before it disappeared.
type CoordinatorNotification struct {
	DeliveryID        string    `json:"delivery_id"`
	DestinationChatID string    `json:"destination_chat_id"`
	Status            string    `json:"status"`
	Attempts          uint8     `json:"attempts"`
	Owner             string    `json:"owner,omitempty"`
	Generation        uint64    `json:"generation"`
	ClaimExpiresAt    time.Time `json:"claim_expires_at,omitempty"`
	SessionID         string    `json:"session_id,omitempty"`
	LastError         string    `json:"last_error,omitempty"`
	Report            string    `json:"report,omitempty"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// CoordinatorHandoffRequest contains only model-selected IDs and a bounded intent.
// Chat and message identity are supplied by the host from the ACP tool invocation.
type CoordinatorHandoffRequest struct {
	RequestID       string
	SourceChatID    string
	SourceMessageID string
	Intent          string
	Items           []CoordinatorDispatchItem
}

type coordinatorHandoffPayload struct {
	Intent string                   `json:"intent"`
	Items  []coordinatorHandoffItem `json:"items"`
}

type coordinatorHandoffItem struct {
	Work CoordinatorWorkItem `json:"work"`
	Role string              `json:"role"`
}

// ReadCoordinatorState returns the persisted coordination records, or an
// empty state when this project has not received a coordinator event yet.
func (s *Store) ReadCoordinatorState() (CoordinatorState, error) {
	path := filepath.Join(s.root, "coordinator.json")
	data, err := os.ReadFile(path) //#nosec G304 -- fixed file below Store.root (.sdt/delegation)
	if err != nil {
		if os.IsNotExist(err) {
			return emptyCoordinatorState(), nil
		}
		return CoordinatorState{}, err
	}
	var state CoordinatorState
	if err := json.Unmarshal(data, &state); err != nil {
		return CoordinatorState{}, fmt.Errorf("decode coordinator state: %w", err)
	}
	if state.SchemaVersion != coordinatorStateVersion {
		return CoordinatorState{}, fmt.Errorf("unsupported coordinator state version %d", state.SchemaVersion)
	}
	return normalizeCoordinatorState(state), nil
}

func (s *Store) SetCoordinatorConversation(conversation CoordinatorConversation) error {
	conversation.ID = strings.TrimSpace(conversation.ID)
	conversation.SessionID = strings.TrimSpace(conversation.SessionID)
	if !safeID.MatchString(conversation.ID) {
		return fmt.Errorf("invalid coordinator conversation id %q", conversation.ID)
	}
	return s.updateCoordinatorState(func(state *CoordinatorState) error {
		if state.Conversation.ID != "" && state.Conversation.ID != conversation.ID {
			return fmt.Errorf("coordinator conversation identity cannot change")
		}
		conversation.UpdatedAt = time.Now().UTC()
		state.Conversation = conversation
		return nil
	})
}

// EnqueueCoordinatorEvent is idempotent by event ID. A reused ID must describe
// the same source event so retries cannot replace pending work.
func (s *Store) EnqueueCoordinatorEvent(event CoordinatorEvent) error {
	if !safeID.MatchString(event.ID) || !validCoordinatorEventKind(event.Kind) || !safeID.MatchString(event.ConversationID) ||
		(event.Origin != "" && event.Origin != CoordinatorHandoffOrigin) ||
		!optionalCoordinatorID(event.SourceChatID) || !optionalCoordinatorID(event.SourceMessageID) || !optionalCoordinatorID(event.DestinationChatID) {
		return fmt.Errorf("invalid coordinator event identity or kind")
	}
	if !json.Valid(event.Payload) && len(event.Payload) != 0 {
		return fmt.Errorf("coordinator event payload is invalid JSON")
	}
	if event.Kind == CoordinatorEventInternalTask {
		if !safeID.MatchString(event.Producer) || !safeID.MatchString(event.WorkID) || !safeID.MatchString(event.TargetRole) || !safeID.MatchString(event.OriginFingerprint) {
			return fmt.Errorf("internal task event requires a producer, assignment, role and origin fingerprint")
		}
	} else if event.Producer != "" || event.TargetRole != "" || event.OriginFingerprint != "" || event.TaskID != "" {
		return fmt.Errorf("internal task event fields are not valid for this event kind")
	}
	return s.updateCoordinatorState(func(state *CoordinatorState) error {
		if state.Conversation.ID == "" || event.ConversationID != state.Conversation.ID {
			return fmt.Errorf("coordinator event does not match the stored conversation")
		}
		for _, current := range state.Events {
			if current.ID == event.ID {
				if !sameCoordinatorEvent(current, event) {
					return fmt.Errorf("coordinator event id %q was reused with different content", event.ID)
				}
				return nil
			}
		}
		event.Status = CoordinatorEventPending
		event.CreatedAt = time.Now().UTC()
		state.Events = append(state.Events, event)
		return nil
	})
}

// EnqueueInternalTaskEvent persists a project-local producer request. The caller
// supplies a stable ID on retries and the host-authored scope snapshot that binds
// the target checklist ID to its originating plan assignment.
func (s *Store) EnqueueInternalTaskEvent(id, producer, workID, role string, scope CoordinatorScope) error {
	if err := validateCoordinatorScope(scope); err != nil {
		return fmt.Errorf("invalid internal event origin scope: %w", err)
	}
	item, ok := scope.Items[workID]
	if !ok || item.ID != workID {
		return fmt.Errorf("internal event assignment %q is outside the approved origin scope", workID)
	}
	roleAllowed := false
	for _, allowedRole := range item.Roles {
		if allowedRole == role {
			roleAllowed = true
			break
		}
	}
	if !roleAllowed {
		return fmt.Errorf("internal event role %q is outside the approved origin assignment", role)
	}
	fingerprint, err := coordinatorAssignmentFingerprint(scope, item)
	if err != nil {
		return err
	}
	state, err := s.ReadCoordinatorState()
	if err != nil {
		return err
	}
	if state.Conversation.ID == "" {
		return fmt.Errorf("coordinator event ledger is not initialized")
	}
	return s.EnqueueCoordinatorEvent(CoordinatorEvent{
		ID: id, Kind: CoordinatorEventInternalTask, Producer: producer,
		ConversationID: state.Conversation.ID, WorkID: workID, TargetRole: role, OriginFingerprint: fingerprint,
	})
}

// CoordinatorEvents returns a copy of the durable event ledger for inspection.
func (s *Store) CoordinatorEvents() ([]CoordinatorEvent, error) {
	state, err := s.ReadCoordinatorState()
	if err != nil {
		return nil, err
	}
	return append([]CoordinatorEvent(nil), state.Events...), nil
}

func (s *Store) RejectInternalTaskEvent(id, reason string, generation uint64, at time.Time) error {
	return s.updateCoordinatorState(func(state *CoordinatorState) error {
		for i := range state.Events {
			event := &state.Events[i]
			if event.ID != id || event.Kind != CoordinatorEventInternalTask {
				continue
			}
			if event.Status != CoordinatorEventClaimed || event.ClaimGeneration != generation || !at.Before(event.ClaimExpiresAt) {
				return fmt.Errorf("coordinator event %q claim is stale", id)
			}
			event.Status = CoordinatorEventRejected
			event.LastError = reason
			event.AcknowledgedAt = at.UTC()
			event.ClaimOwner = ""
			event.ClaimExpiresAt = time.Time{}
			return nil
		}
		return ErrCoordinatorEventNotFound
	})
}

func (s *Store) AdmitInternalTaskEvent(id, taskID string, generation uint64, at time.Time) error {
	if !safeID.MatchString(taskID) {
		return fmt.Errorf("invalid admitted task id %q", taskID)
	}
	return s.updateCoordinatorState(func(state *CoordinatorState) error {
		for i := range state.Events {
			event := &state.Events[i]
			if event.ID != id || event.Kind != CoordinatorEventInternalTask {
				continue
			}
			if event.Status != CoordinatorEventClaimed || event.ClaimGeneration != generation || !at.Before(event.ClaimExpiresAt) {
				return fmt.Errorf("coordinator event %q claim is stale", id)
			}
			event.Status = CoordinatorEventAdmitted
			event.TaskID = taskID
			event.AcknowledgedAt = at.UTC()
			event.ClaimOwner = ""
			event.ClaimExpiresAt = time.Time{}
			return nil
		}
		return ErrCoordinatorEventNotFound
	})
}

// ReserveInternalTask chooses the durable role and task ID for one pinned
// assignment. It adopts a unique incumbent from event/action history before
// creating a new reservation and persists a conflict sentinel on ambiguity.
func (s *Store) ReserveInternalTask(eventID, fingerprint, role, requestedTaskID string, scope CoordinatorScope, item CoordinatorWorkItem) (CoordinatorTaskReservation, error) {
	if !safeID.MatchString(eventID) || !safeID.MatchString(fingerprint) || !safeID.MatchString(role) || !safeID.MatchString(requestedTaskID) {
		return CoordinatorTaskReservation{}, fmt.Errorf("invalid internal task reservation identity")
	}
	currentFingerprint, err := coordinatorAssignmentFingerprint(scope, item)
	if err != nil {
		return CoordinatorTaskReservation{}, err
	}
	if currentFingerprint != fingerprint {
		return CoordinatorTaskReservation{}, fmt.Errorf("internal task reservation does not match the approved assignment")
	}
	var reservation CoordinatorTaskReservation
	err = s.updateCoordinatorState(func(state *CoordinatorState) error {
		event, ok := coordinatorInternalEvent(state, eventID)
		if !ok || event.OriginFingerprint != fingerprint || event.TargetRole != role || event.WorkID != item.ID {
			return fmt.Errorf("internal task reservation does not match its event")
		}
		if existing, ok := state.TaskReservations[fingerprint]; ok {
			invalidSelection := existing.ConflictReason == "" && (!safeID.MatchString(existing.TaskID) || !safeID.MatchString(existing.Role))
			invalidConflict := existing.ConflictReason != "" && (existing.TaskID != "" || existing.Role != "")
			invalidEventID := existing.EventID != "" && !safeID.MatchString(existing.EventID)
			if existing.AssignmentFingerprint != fingerprint || invalidSelection || invalidConflict || invalidEventID {
				return fmt.Errorf("internal task reservation for %q is invalid", fingerprint)
			}
			reservation = existing
			return nil
		}

		candidate, ambiguous := historicalInternalTaskReservation(*state, fingerprint, scope, item)
		switch {
		case ambiguous != "":
			reservation = CoordinatorTaskReservation{AssignmentFingerprint: fingerprint, ConflictReason: ambiguous}
		case candidate != nil:
			reservation = *candidate
		case candidate == nil:
			reservation = CoordinatorTaskReservation{AssignmentFingerprint: fingerprint, TaskID: requestedTaskID, Role: role, EventID: eventID}
		}
		if state.TaskReservations == nil {
			state.TaskReservations = make(map[string]CoordinatorTaskReservation)
		}
		state.TaskReservations[fingerprint] = reservation
		return nil
	})
	return reservation, err
}

func historicalInternalTaskReservation(state CoordinatorState, fingerprint string, scope CoordinatorScope, item CoordinatorWorkItem) (*CoordinatorTaskReservation, string) {
	events := make(map[string]CoordinatorEvent, len(state.Events))
	candidates := make(map[string]CoordinatorTaskReservation)
	for _, event := range state.Events {
		events[event.ID] = event
	}
	if reason := collectHistoricalInternalEventCandidates(state.Events, fingerprint, item.ID, candidates); reason != "" {
		return nil, reason
	}
	if reason := collectHistoricalInternalActionCandidates(state.Actions, events, fingerprint, scope, item, candidates); reason != "" {
		return nil, reason
	}
	return resolveHistoricalInternalTaskCandidates(candidates)
}

func collectHistoricalInternalEventCandidates(events []CoordinatorEvent, fingerprint, workID string, candidates map[string]CoordinatorTaskReservation) string {
	for _, event := range events {
		if event.Kind != CoordinatorEventInternalTask {
			continue
		}
		if event.OriginFingerprint == fingerprint && event.TaskID != "" {
			if reason := addHistoricalInternalTaskCandidate(candidates, fingerprint, event.ID, event.TargetRole, event.TaskID); reason != "" {
				return reason
			}
			continue
		}
		if event.OriginFingerprint == "" && event.WorkID == workID && event.TaskID != "" {
			return "legacy internal event receipts for this checklist assignment have no origin fingerprint"
		}
	}
	return ""
}

func collectHistoricalInternalActionCandidates(actions map[string]CoordinatorAction, events map[string]CoordinatorEvent, fingerprint string, scope CoordinatorScope, item CoordinatorWorkItem, candidates map[string]CoordinatorTaskReservation) string {
	for _, action := range actions {
		event, ok := events[action.EventID]
		if !ok || event.Kind != CoordinatorEventInternalTask {
			continue
		}
		if event.OriginFingerprint == fingerprint {
			if action.WorkID != item.ID || action.Role != event.TargetRole || action.Plan != item.Plan || action.Phase != item.Phase ||
				action.Brief != item.Brief || !sameCoordinatorStrings(action.Roles, item.Roles) || !sameCoordinatorStrings(action.Capabilities, item.Capabilities) {
				return "historical task action does not match the pinned assignment snapshot"
			}
			if reason := addHistoricalInternalTaskCandidate(candidates, fingerprint, event.ID, action.Role, action.TaskID); reason != "" {
				return reason
			}
			continue
		}
		if event.OriginFingerprint == "" && event.WorkID == item.ID && action.WorkID == item.ID && action.Plan == item.Plan && action.Phase == item.Phase {
			legacyItem := CoordinatorWorkItem{ID: action.WorkID, Brief: action.Brief, Plan: action.Plan, Phase: action.Phase, Roles: action.Roles, Capabilities: action.Capabilities}
			legacyFingerprint, err := coordinatorAssignmentFingerprint(scope, legacyItem)
			if err != nil || legacyFingerprint != fingerprint || event.TargetRole != action.Role {
				return "legacy task actions for this checklist assignment cannot be bound unambiguously"
			}
			if reason := addHistoricalInternalTaskCandidate(candidates, fingerprint, event.ID, action.Role, action.TaskID); reason != "" {
				return reason
			}
		}
	}
	return ""
}

func addHistoricalInternalTaskCandidate(candidates map[string]CoordinatorTaskReservation, fingerprint, eventID, role, taskID string) string {
	if !safeID.MatchString(role) || !safeID.MatchString(taskID) {
		return "historical internal event records contain an invalid incumbent"
	}
	key := role + "\x00" + taskID
	if _, ok := candidates[key]; !ok {
		candidates[key] = CoordinatorTaskReservation{AssignmentFingerprint: fingerprint, TaskID: taskID, Role: role, EventID: eventID}
	}
	return ""
}

func resolveHistoricalInternalTaskCandidates(candidates map[string]CoordinatorTaskReservation) (*CoordinatorTaskReservation, string) {
	if len(candidates) > 1 {
		incumbents := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			incumbents = append(incumbents, candidate.Role+"/"+candidate.TaskID)
		}
		sort.Strings(incumbents)
		return nil, "historical internal task incumbents are ambiguous: " + strings.Join(incumbents, ", ")
	}
	for _, candidate := range candidates {
		copy := candidate
		return &copy, ""
	}
	return nil, ""
}

func optionalCoordinatorID(id string) bool { return id == "" || safeID.MatchString(id) }

// EnqueueCoordinatorHandoff accepts an ACP-originated structured request after the
// host has supplied chat/message identity and derived the current mandate. The model
// can select only listed work IDs and roles; briefs, capabilities and commands are
// taken from scope and never accepted from the request.
func (s *Store) EnqueueCoordinatorHandoff(conversationID string, request CoordinatorHandoffRequest, scope CoordinatorScope) (CoordinatorEvent, error) {
	conversationID = strings.TrimSpace(conversationID)
	request.RequestID = strings.TrimSpace(request.RequestID)
	request.SourceChatID = strings.TrimSpace(request.SourceChatID)
	request.SourceMessageID = strings.TrimSpace(request.SourceMessageID)
	request.Intent = strings.TrimSpace(request.Intent)
	if !safeID.MatchString(conversationID) || !safeID.MatchString(request.RequestID) || !safeID.MatchString(request.SourceChatID) ||
		!safeID.MatchString(request.SourceMessageID) || request.Intent == "" || len(request.Intent) > 2048 ||
		len(request.Items) == 0 || len(request.Items) > 8 {
		return CoordinatorEvent{}, fmt.Errorf("invalid coordinator handoff")
	}
	if scope.Plan == "" || scope.Phase == "" || len(scope.Items) == 0 {
		return CoordinatorEvent{}, fmt.Errorf("there is no active approved scope for this handoff")
	}
	seen := make(map[string]bool, len(request.Items))
	items := make([]coordinatorHandoffItem, 0, len(request.Items))
	for _, selected := range request.Items {
		selected.WorkID = strings.TrimSpace(selected.WorkID)
		selected.Role = strings.TrimSpace(selected.Role)
		item, ok := scope.Items[selected.WorkID]
		if !ok || item.ID != selected.WorkID || item.Plan != scope.Plan || item.Phase != scope.Phase || selected.Role == "" || seen[selected.WorkID] {
			return CoordinatorEvent{}, fmt.Errorf("handoff item %q is outside the current approved scope", selected.WorkID)
		}
		roleAllowed := false
		for _, role := range item.Roles {
			if role == selected.Role {
				roleAllowed = true
				break
			}
		}
		if !roleAllowed {
			return CoordinatorEvent{}, fmt.Errorf("handoff role %q is outside the current approved scope", selected.Role)
		}
		seen[selected.WorkID] = true
		items = append(items, coordinatorHandoffItem{Work: item, Role: selected.Role})
	}
	payload, err := json.Marshal(coordinatorHandoffPayload{Intent: request.Intent, Items: items})
	if err != nil {
		return CoordinatorEvent{}, err
	}
	event := CoordinatorEvent{
		ID:   coordinatorHandoffEventID(request.SourceChatID, request.RequestID),
		Kind: CoordinatorEventUserMessage, ConversationID: conversationID,
		Origin: CoordinatorHandoffOrigin, SourceChatID: request.SourceChatID,
		SourceMessageID: request.SourceMessageID, DestinationChatID: request.SourceChatID,
		Payload: payload,
	}
	if err := s.EnqueueCoordinatorEvent(event); err != nil {
		return CoordinatorEvent{}, err
	}
	state, err := s.ReadCoordinatorState()
	if err != nil {
		return CoordinatorEvent{}, err
	}
	for _, stored := range state.Events {
		if stored.ID == event.ID {
			return stored, nil
		}
	}
	return CoordinatorEvent{}, ErrCoordinatorEventNotFound
}

// ClaimCoordinatorEvent reclaims an expired event with a newer generation.
func (s *Store) ClaimCoordinatorEvent(id, owner string, now time.Time, lease time.Duration) (CoordinatorEvent, error) {
	if !safeID.MatchString(id) || strings.TrimSpace(owner) == "" || lease <= 0 {
		return CoordinatorEvent{}, fmt.Errorf("invalid coordinator event claim")
	}
	var claimed CoordinatorEvent
	err := s.updateCoordinatorState(func(state *CoordinatorState) error {
		for i := range state.Events {
			event := &state.Events[i]
			if event.ID != id {
				continue
			}
			if event.Status == CoordinatorEventAcknowledged {
				return fmt.Errorf("coordinator event %q is already acknowledged", id)
			}
			if event.Status != CoordinatorEventPending && event.Status != CoordinatorEventClaimed {
				return fmt.Errorf("coordinator event %q cannot be claimed in status %q", id, event.Status)
			}
			if event.Status == CoordinatorEventClaimed && now.Before(event.ClaimExpiresAt) {
				return fmt.Errorf("coordinator event %q has an active claim", id)
			}
			event.Status = CoordinatorEventClaimed
			event.ClaimOwner = owner
			event.ClaimGeneration++
			event.Attempts++
			event.ClaimExpiresAt = now.Add(lease).UTC()
			event.LastError = ""
			claimed = *event
			return nil
		}
		return ErrCoordinatorEventNotFound
	})
	return claimed, err
}

// SetCoordinatorEventError exposes failures and makes an event terminal after
// three attempts so later work can progress without hiding the failed turn.
func (s *Store) SetCoordinatorEventError(id, message string) error {
	return s.updateCoordinatorState(func(state *CoordinatorState) error {
		for i := range state.Events {
			if state.Events[i].ID == id && (state.Events[i].Status == CoordinatorEventPending || state.Events[i].Status == CoordinatorEventClaimed) {
				event := &state.Events[i]
				event.LastError = message
				if event.Attempts >= 3 {
					event.Status = CoordinatorEventFailed
					event.ClaimOwner = ""
					event.ClaimExpiresAt = time.Time{}
				}
				return nil
			}
		}
		return ErrCoordinatorEventNotFound
	})
}

// RetryCoordinatorEvent requeues one terminal failure without changing its ID or payload.
func (s *Store) RetryCoordinatorEvent(id string) error {
	return s.updateCoordinatorState(func(state *CoordinatorState) error {
		for i := range state.Events {
			event := &state.Events[i]
			if event.ID != id {
				continue
			}
			if event.Status != CoordinatorEventFailed {
				return fmt.Errorf("coordinator event %q is not a terminal failure", id)
			}
			event.Status = CoordinatorEventPending
			event.Attempts = 0
			event.LastError = ""
			event.ClaimOwner = ""
			event.ClaimExpiresAt = time.Time{}
			return nil
		}
		return ErrCoordinatorEventNotFound
	})
}

func (s *Store) AcknowledgeCoordinatorEvent(id string, generation uint64, at time.Time) error {
	return s.updateCoordinatorState(func(state *CoordinatorState) error {
		for i := range state.Events {
			event := &state.Events[i]
			if event.ID != id {
				continue
			}
			if event.Status != CoordinatorEventClaimed || event.ClaimGeneration != generation || !at.Before(event.ClaimExpiresAt) {
				return fmt.Errorf("coordinator event %q claim is stale", id)
			}
			event.Status = CoordinatorEventAcknowledged
			event.AcknowledgedAt = at.UTC()
			return nil
		}
		return ErrCoordinatorEventNotFound
	})
}

// CancelCoordinatorEvent keeps a canceled scheduled occurrence in the durable
// history while preventing it from being claimed after schedule revocation.
func (s *Store) CancelCoordinatorEvent(id, reason string, at time.Time) error {
	return s.updateCoordinatorState(func(state *CoordinatorState) error {
		for i := range state.Events {
			event := &state.Events[i]
			if event.ID != id {
				continue
			}
			if event.Status == CoordinatorEventAcknowledged || event.Status == CoordinatorEventCancelled {
				return nil
			}
			event.Status = CoordinatorEventCancelled
			event.LastError = reason
			event.AcknowledgedAt = at.UTC()
			return nil
		}
		return ErrCoordinatorEventNotFound
	})
}

// RecordCoordinatorAction persists an action receipt before an external task
// launch. Replaying the same ID returns the existing mapping.
func (s *Store) RecordCoordinatorAction(action CoordinatorAction) (CoordinatorAction, error) {
	if !safeID.MatchString(action.ID) || !safeID.MatchString(action.EventID) || !safeID.MatchString(action.TaskID) || !optionalCoordinatorID(action.DestinationChatID) ||
		!safeID.MatchString(action.WorkID) || strings.TrimSpace(action.Role) == "" || strings.TrimSpace(action.Brief) == "" ||
		strings.TrimSpace(action.Plan) == "" || strings.TrimSpace(action.Phase) == "" {
		return CoordinatorAction{}, fmt.Errorf("invalid coordinator action identity")
	}
	action.Roles = append([]string(nil), action.Roles...)
	action.Capabilities = append([]string(nil), action.Capabilities...)
	err := s.updateCoordinatorState(func(state *CoordinatorState) error {
		if !coordinatorEventExists(state, action.EventID) {
			return ErrCoordinatorEventNotFound
		}
		if existing, ok := state.Actions[action.ID]; ok {
			if existing.EventID != action.EventID || existing.TaskID != action.TaskID || existing.WorkID != action.WorkID ||
				existing.Role != action.Role || existing.Brief != action.Brief || existing.Plan != action.Plan || existing.DestinationChatID != action.DestinationChatID ||
				existing.Phase != action.Phase || !sameCoordinatorStrings(existing.Roles, action.Roles) || !sameCoordinatorStrings(existing.Capabilities, action.Capabilities) {
				return fmt.Errorf("coordinator action id %q conflicts with its receipt", action.ID)
			}
			action = existing
			return nil
		}
		if action.TaskID != "" && !safeID.MatchString(action.TaskID) {
			return fmt.Errorf("invalid delegated task id %q", action.TaskID)
		}
		action.CreatedAt = time.Now().UTC()
		state.Actions[action.ID] = action
		return nil
	})
	return action, err
}

func (s *Store) RecordCoordinatorDelivery(delivery CoordinatorDelivery) (CoordinatorDelivery, error) {
	if !safeID.MatchString(delivery.ID) || !safeID.MatchString(delivery.ConversationID) || !optionalCoordinatorID(delivery.DestinationChatID) {
		return CoordinatorDelivery{}, fmt.Errorf("invalid coordinator delivery")
	}
	err := s.updateCoordinatorState(func(state *CoordinatorState) error {
		return storeCoordinatorDelivery(state, &delivery)
	})
	return delivery, err
}

func storeCoordinatorDelivery(state *CoordinatorState, delivery *CoordinatorDelivery) error {
	source, err := coordinatorDeliverySource(state, delivery)
	if err != nil {
		return err
	}
	if existing, ok := state.Deliveries[delivery.ID]; ok {
		if !sameCoordinatorDelivery(existing, *delivery) {
			return fmt.Errorf("coordinator delivery id %q conflicts with its receipt", delivery.ID)
		}
		*delivery = existing
		return nil
	}
	delivery.CreatedAt = time.Now().UTC()
	state.Deliveries[delivery.ID] = *delivery
	return ensureCoordinatorDeliveryNotification(state, *delivery, source)
}

func coordinatorDeliverySource(state *CoordinatorState, delivery *CoordinatorDelivery) (CoordinatorEvent, error) {
	if state.Conversation.ID != delivery.ConversationID {
		return CoordinatorEvent{}, fmt.Errorf("coordinator delivery does not match the stored conversation")
	}
	if delivery.EventID != "" && !coordinatorEventExists(state, delivery.EventID) {
		return CoordinatorEvent{}, ErrCoordinatorEventNotFound
	}
	for _, event := range state.Events {
		if event.ID != delivery.EventID {
			continue
		}
		if delivery.DestinationChatID == "" {
			delivery.DestinationChatID = event.DestinationChatID
		}
		if delivery.DestinationChatID != event.DestinationChatID {
			return CoordinatorEvent{}, fmt.Errorf("coordinator delivery destination does not match the source event")
		}
		return event, nil
	}
	return CoordinatorEvent{}, nil
}

func sameCoordinatorDelivery(left, right CoordinatorDelivery) bool {
	return left.ConversationID == right.ConversationID && left.EventID == right.EventID && left.Kind == right.Kind && left.Content == right.Content &&
		sameCoordinatorStrings(left.TaskIDs, right.TaskIDs) &&
		left.DestinationChatID == right.DestinationChatID && left.TargetWorkID == right.TargetWorkID && left.TargetRole == right.TargetRole &&
		left.TargetBrief == right.TargetBrief && left.TargetPlan == right.TargetPlan && left.TargetPhase == right.TargetPhase &&
		left.TargetRevision == right.TargetRevision &&
		sameCoordinatorStrings(left.TargetRoles, right.TargetRoles) && sameCoordinatorStrings(left.TargetCapabilities, right.TargetCapabilities)
}

func ensureCoordinatorDeliveryNotification(state *CoordinatorState, delivery CoordinatorDelivery, source CoordinatorEvent) error {
	if delivery.DestinationChatID == "" || !coordinatorDeliveryWakeEligible(delivery.Kind, source) {
		return nil
	}
	if current, ok := state.Notifications[delivery.ID]; ok {
		if current.DestinationChatID != delivery.DestinationChatID {
			return fmt.Errorf("coordinator notification destination conflicts with its delivery")
		}
		return nil
	}
	state.Notifications[delivery.ID] = CoordinatorNotification{
		DeliveryID: delivery.ID, DestinationChatID: delivery.DestinationChatID,
		Status: CoordinatorWakePending, UpdatedAt: delivery.CreatedAt,
	}
	return nil
}

type CoordinatorOutcome string

const (
	CoordinatorOutcomeNone         CoordinatorOutcome = ""
	CoordinatorOutcomeReady        CoordinatorOutcome = "result_ready"
	CoordinatorOutcomeCompleted    CoordinatorOutcome = "completed"
	CoordinatorOutcomeFailed       CoordinatorOutcome = "failed"
	CoordinatorOutcomeIntervention CoordinatorOutcome = "intervention_required"
	CoordinatorOutcomeCancelled    CoordinatorOutcome = "cancelled"
)

// ClassifyCoordinatorOutcome normalizes a host-authored task transition and its
// captured status so enqueue and reporting use the same event contract.
func ClassifyCoordinatorOutcome(event, status string) CoordinatorOutcome {
	switch event {
	case "result_ready":
		return CoordinatorOutcomeReady
	case "completed", "result_applied":
		return CoordinatorOutcomeCompleted
	case "failed", "principal_failed", "task_failed":
		return CoordinatorOutcomeFailed
	case "cancelled", "task_cancelled":
		return CoordinatorOutcomeCancelled
	case "intervention_required", "attempt_intervention", "permission_requested", "permission_pending":
		return CoordinatorOutcomeIntervention
	case "attempt_failed":
		switch TaskStatus(status) {
		case TaskInterventionRequired:
			return CoordinatorOutcomeIntervention
		case TaskFailed:
			return CoordinatorOutcomeFailed
		default:
			return CoordinatorOutcomeNone
		}
	default:
		return CoordinatorOutcomeNone
	}
}

func coordinatorDeliveryWakeEligible(kind string, source CoordinatorEvent) bool {
	if kind == coordinatorActionApprovalRequired {
		return true
	}
	if kind != coordinatorActionReport {
		return false
	}
	if source.Origin == CoordinatorHandoffOrigin {
		return true
	}
	if source.Kind != CoordinatorEventTaskTransition {
		return false
	}
	var update struct {
		Event  string `json:"event"`
		Status string `json:"status"`
	}
	if json.Unmarshal(source.Payload, &update) != nil {
		return false
	}
	return ClassifyCoordinatorOutcome(update.Event, update.Status) != CoordinatorOutcomeNone
}

func (s *Store) ClaimCoordinatorNotification(deliveryID, owner, sessionID string, now time.Time, lease time.Duration) (CoordinatorNotification, error) {
	if !safeID.MatchString(deliveryID) || strings.TrimSpace(owner) == "" || !optionalCoordinatorID(sessionID) || lease <= 0 {
		return CoordinatorNotification{}, fmt.Errorf("invalid coordinator notification claim")
	}
	var claimed CoordinatorNotification
	var claimErr error
	err := s.updateCoordinatorState(func(state *CoordinatorState) error {
		delivery, exists := state.Deliveries[deliveryID]
		if !exists || delivery.DestinationChatID == "" {
			return fmt.Errorf("coordinator delivery is not eligible for notification")
		}
		notification, exists := state.Notifications[deliveryID]
		if !exists || notification.DestinationChatID != delivery.DestinationChatID {
			return fmt.Errorf("coordinator notification is not queued")
		}
		if notification.Status == CoordinatorWakeClaimed {
			if now.Before(notification.ClaimExpiresAt) {
				return fmt.Errorf("coordinator notification is already claimed")
			}
			notification.Status = CoordinatorWakeUncertain
			notification.Owner = ""
			notification.ClaimExpiresAt = time.Time{}
			notification.LastError = "notification claim expired; submission outcome is uncertain"
			notification.UpdatedAt = now.UTC()
			state.Notifications[deliveryID] = notification
			claimErr = fmt.Errorf("coordinator notification submission is uncertain")
			return nil
		}
		if notification.Status != CoordinatorWakePending && notification.Status != CoordinatorWakeRetry {
			return fmt.Errorf("coordinator notification is not retryable")
		}
		if notification.Attempts >= coordinatorWakeMaxAttempts {
			notification.Status = CoordinatorWakeFailed
			notification.LastError = "notification retry limit reached"
			notification.UpdatedAt = now.UTC()
			state.Notifications[deliveryID] = notification
			claimErr = fmt.Errorf("coordinator notification retry limit reached")
			return nil
		}
		notification.Status = CoordinatorWakeClaimed
		notification.Attempts++
		notification.Generation++
		notification.Owner = owner
		notification.SessionID = sessionID
		notification.ClaimExpiresAt = now.Add(lease).UTC()
		notification.LastError = ""
		notification.UpdatedAt = now.UTC()
		state.Notifications[deliveryID] = notification
		claimed = notification
		return nil
	})
	if err != nil {
		return CoordinatorNotification{}, err
	}
	if claimErr != nil {
		return CoordinatorNotification{}, claimErr
	}
	return claimed, err
}

// SetCoordinatorNotificationOutcome records a host-known submission result. Only a
// known pre-submission failure may be retried. An uncertain or submitted turn is
// terminal for this delivery ID, preventing duplicate prompts on reconnect.
func (s *Store) SetCoordinatorNotificationOutcome(deliveryID, owner string, generation uint64, status, message string, at time.Time, report ...string) error {
	if !safeID.MatchString(deliveryID) || strings.TrimSpace(owner) == "" || generation == 0 ||
		(status != CoordinatorWakeSent && status != CoordinatorWakeRetry && status != CoordinatorWakeUncertain && status != CoordinatorWakeUnsupported) {
		return fmt.Errorf("invalid coordinator notification outcome")
	}
	if len(message) > 1024 {
		message = message[:1024]
	}
	if len(report) > 1 || (len(report) == 1 && (status != CoordinatorWakeSent || len(report[0]) > 4096 || strings.TrimSpace(report[0]) == "")) {
		return fmt.Errorf("invalid coordinator notification report")
	}
	return s.updateCoordinatorState(func(state *CoordinatorState) error {
		notification, exists := state.Notifications[deliveryID]
		if !exists || notification.Status != CoordinatorWakeClaimed || notification.Owner != owner || notification.Generation != generation {
			return fmt.Errorf("coordinator notification claim is stale")
		}
		if status == CoordinatorWakeRetry && notification.Attempts >= coordinatorWakeMaxAttempts {
			notification.Status = CoordinatorWakeFailed
		} else {
			notification.Status = status
		}
		notification.Owner = ""
		notification.ClaimExpiresAt = time.Time{}
		notification.LastError = strings.TrimSpace(message)
		if len(report) == 1 {
			notification.Report = strings.TrimSpace(report[0])
		}
		notification.UpdatedAt = at.UTC()
		state.Notifications[deliveryID] = notification
		return nil
	})
}

func sameCoordinatorStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

// ResolveCoordinatorDelivery binds a user's decision event to the approval
// delivery it answers. A conflicting second decision is refused.
func (s *Store) ResolveCoordinatorDelivery(id, decisionEventID string, at time.Time) error {
	if !safeID.MatchString(id) || !safeID.MatchString(decisionEventID) {
		return fmt.Errorf("invalid coordinator decision receipt")
	}
	return s.updateCoordinatorState(func(state *CoordinatorState) error {
		delivery, ok := state.Deliveries[id]
		if !ok || delivery.Kind != coordinatorActionApprovalRequired {
			return fmt.Errorf("coordinator approval %q not found", id)
		}
		if delivery.DecisionEventID != "" && delivery.DecisionEventID != decisionEventID {
			return fmt.Errorf(coordinatorApprovalConflict, id)
		}
		delivery.DecisionEventID = decisionEventID
		if delivery.ResolvedAt.IsZero() {
			delivery.ResolvedAt = at.UTC()
		}
		state.Deliveries[id] = delivery
		return nil
	})
}

// ResolveCoordinatorApproval atomically appends the user's decision event and
// closes the approval receipt, so a crash cannot leave one without the other.
func (s *Store) ResolveCoordinatorApproval(id string, event CoordinatorEvent, at time.Time) error {
	if !safeID.MatchString(id) || !safeID.MatchString(event.ID) || event.Kind != CoordinatorEventUserMessage || !safeID.MatchString(event.ConversationID) {
		return fmt.Errorf("invalid coordinator approval decision")
	}
	if !json.Valid(event.Payload) && len(event.Payload) != 0 {
		return fmt.Errorf("coordinator approval decision payload is invalid JSON")
	}
	return s.updateCoordinatorState(func(state *CoordinatorState) error {
		return resolveCoordinatorApprovalState(state, id, event, at)
	})
}

func resolveCoordinatorApprovalState(state *CoordinatorState, id string, event CoordinatorEvent, at time.Time) error {
	delivery, err := validateCoordinatorApprovalDecision(state, id, event)
	if err != nil {
		return err
	}
	for _, current := range state.Events {
		if current.ID != event.ID {
			continue
		}
		if !sameCoordinatorEvent(current, event) {
			return fmt.Errorf("coordinator decision event %q conflicts with its receipt", event.ID)
		}
		if delivery.DecisionEventID != event.ID {
			return fmt.Errorf(coordinatorApprovalConflict, id)
		}
		return nil
	}
	if !delivery.ResolvedAt.IsZero() || delivery.DecisionEventID != "" {
		return fmt.Errorf(coordinatorApprovalConflict, id)
	}
	if state.Conversation.ID != event.ConversationID {
		return fmt.Errorf("coordinator decision does not match the stored conversation")
	}
	event.Status = CoordinatorEventPending
	event.CreatedAt = at.UTC()
	state.Events = append(state.Events, event)
	delivery.DecisionEventID = event.ID
	delivery.ResolvedAt = at.UTC()
	state.Deliveries[id] = delivery
	return nil
}

func validateCoordinatorApprovalDecision(state *CoordinatorState, id string, event CoordinatorEvent) (CoordinatorDelivery, error) {
	delivery, ok := state.Deliveries[id]
	if !ok || delivery.Kind != coordinatorActionApprovalRequired || delivery.ConversationID != event.ConversationID ||
		delivery.DestinationChatID != event.DestinationChatID || !completeCoordinatorApproval(delivery) {
		return CoordinatorDelivery{}, fmt.Errorf("coordinator approval %q not found", id)
	}
	if !coordinatorApprovalSourceMatches(state, delivery, event) {
		return CoordinatorDelivery{}, fmt.Errorf("coordinator decision does not match the approval source revision")
	}
	if err := coordinatorApprovalPayloadMatches(id, delivery, event); err != nil {
		return CoordinatorDelivery{}, err
	}
	return delivery, nil
}

func completeCoordinatorApproval(delivery CoordinatorDelivery) bool {
	return delivery.TargetWorkID != "" && delivery.TargetRole != "" && delivery.TargetBrief != "" && delivery.TargetPlan != "" && delivery.TargetPhase != ""
}

func coordinatorApprovalSourceMatches(state *CoordinatorState, delivery CoordinatorDelivery, event CoordinatorEvent) bool {
	for _, source := range state.Events {
		if source.ID == delivery.EventID {
			return source.WorkID == event.WorkID && source.Revision == event.Revision
		}
	}
	return false
}

func coordinatorApprovalPayloadMatches(id string, delivery CoordinatorDelivery, event CoordinatorEvent) error {
	var payload struct {
		Decision         string   `json:"decision"`
		ReplyTo          string   `json:"reply_to"`
		WorkID           string   `json:"approved_work_id"`
		Role             string   `json:"approved_role"`
		Brief            string   `json:"approved_brief"`
		Plan             string   `json:"approved_plan"`
		Phase            string   `json:"approved_phase"`
		SnapshotRevision string   `json:"approved_snapshot_revision"`
		Roles            []string `json:"approved_roles"`
		Capabilities     []string `json:"approved_capabilities"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode coordinator approval decision: %w", err)
	}
	if payload.ReplyTo != id || !validCoordinatorUserDecision(payload.Decision) ||
		payload.WorkID != delivery.TargetWorkID || payload.Role != delivery.TargetRole || payload.Brief != delivery.TargetBrief ||
		payload.Plan != delivery.TargetPlan || payload.Phase != delivery.TargetPhase || payload.SnapshotRevision != delivery.TargetRevision ||
		!sameCoordinatorStrings(payload.Roles, delivery.TargetRoles) || !sameCoordinatorStrings(payload.Capabilities, delivery.TargetCapabilities) {
		return fmt.Errorf("coordinator decision does not match the approved work snapshot")
	}
	return nil
}

func sameCoordinatorEvent(left, right CoordinatorEvent) bool {
	return left.Kind == right.Kind && left.Producer == right.Producer && left.TargetRole == right.TargetRole && left.OriginFingerprint == right.OriginFingerprint && left.ConversationID == right.ConversationID && left.Origin == right.Origin &&
		left.SourceChatID == right.SourceChatID && left.SourceMessageID == right.SourceMessageID && left.DestinationChatID == right.DestinationChatID && left.WorkID == right.WorkID &&
		left.Revision == right.Revision && left.ScheduleID == right.ScheduleID && left.OccurrenceAt.Equal(right.OccurrenceAt) &&
		left.SkippedCount == right.SkippedCount && string(left.Payload) == string(right.Payload)
}

func (s *Store) MarkCoordinatorDeliveryPublished(id string, at time.Time) error {
	return s.updateCoordinatorState(func(state *CoordinatorState) error {
		delivery, ok := state.Deliveries[id]
		if !ok {
			return fmt.Errorf("coordinator delivery %q not found", id)
		}
		if delivery.PublishedAt.IsZero() {
			delivery.PublishedAt = at.UTC()
			state.Deliveries[id] = delivery
		}
		return nil
	})
}

func (s *Store) updateCoordinatorState(update func(*CoordinatorState) error) error {
	return s.WithLock("coordinator", func() error {
		state, err := s.ReadCoordinatorState()
		if err != nil {
			return err
		}
		if err := update(&state); err != nil {
			return err
		}
		state = normalizeCoordinatorState(state)
		data, err := json.Marshal(state)
		if err != nil {
			return err
		}
		return atomicWrite(filepath.Join(s.root, "coordinator.json"), append(data, '\n'))
	})
}

func emptyCoordinatorState() CoordinatorState {
	return CoordinatorState{SchemaVersion: coordinatorStateVersion, Actions: map[string]CoordinatorAction{}, Deliveries: map[string]CoordinatorDelivery{}, Notifications: map[string]CoordinatorNotification{}, TaskReservations: map[string]CoordinatorTaskReservation{}}
}

func normalizeCoordinatorState(state CoordinatorState) CoordinatorState {
	if state.Actions == nil {
		state.Actions = map[string]CoordinatorAction{}
	}
	if state.Deliveries == nil {
		state.Deliveries = map[string]CoordinatorDelivery{}
	}
	if state.Notifications == nil {
		state.Notifications = map[string]CoordinatorNotification{}
	}
	if state.TaskReservations == nil {
		state.TaskReservations = map[string]CoordinatorTaskReservation{}
	}
	return state
}

func coordinatorHandoffEventID(chatID, requestID string) string {
	digest := sha256.Sum256([]byte(chatID + "\x00" + requestID))
	return "handoff" + hex.EncodeToString(digest[:16])
}

func validCoordinatorEventKind(kind string) bool {
	return kind == CoordinatorEventUserMessage || kind == CoordinatorEventTaskTransition || kind == CoordinatorEventTimer || kind == CoordinatorEventInternalTask
}

func coordinatorEventExists(state *CoordinatorState, id string) bool {
	for _, event := range state.Events {
		if event.ID == id {
			return true
		}
	}
	return false
}

func coordinatorInternalEvent(state *CoordinatorState, id string) (CoordinatorEvent, bool) {
	for _, event := range state.Events {
		if event.ID == id && event.Kind == CoordinatorEventInternalTask {
			return event, true
		}
	}
	return CoordinatorEvent{}, false
}
