package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sandrolain/sdt/internal/delegation"
)

const (
	coordinatorStatusBody    = 4096
	coordinatorStatusBytes   = 16 << 10
	coordinatorStatusMax     = 10
	coordinatorStatusDefault = 5
	coordinatorStatusResult  = 4096
)

var coordinatorStatusID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)

var errCoordinatorReferenceUnavailable = errors.New("coordinator reference unavailable")

type coordinatorStatusInput struct {
	ReceiptID     string `json:"receipt_id,omitempty" jsonschema:"Stable coordinator event or action receipt to look up"`
	TaskID        string `json:"task_id,omitempty" jsonschema:"Task identifier to look up within this chat"`
	Limit         int    `json:"limit,omitempty" jsonschema:"Maximum summaries to return, from 1 to 10; defaults to 5"`
	IncludeResult bool   `json:"include_result,omitempty" jsonschema:"Explicitly include the latest bounded result artifact for this one task"`
}

type coordinatorStatusItem struct {
	ReceiptID       string `json:"receipt_id,omitempty"`
	TaskID          string `json:"task_id,omitempty"`
	State           string `json:"state"`
	LastOutcome     string `json:"last_outcome,omitempty"`
	DecisionPending bool   `json:"decision_pending"`
	ResultText      string `json:"result_text,omitempty"`
	ResultTruncated bool   `json:"result_truncated,omitempty"`
}

type coordinatorStatusResponse struct {
	Version int                     `json:"version"`
	Items   []coordinatorStatusItem `json:"items"`
}

type coordinatorStatusScope struct {
	receipts        map[string]struct{}
	receiptID       string
	lastOutcome     string
	lastRevision    uint64
	decisionPending bool
}

func (e *coordinatorHandoffEndpoint) handleStatus(w http.ResponseWriter, r *http.Request) {
	var sourceTurnID string
	if err := e.userTurn(func(turnID string) error {
		sourceTurnID = turnID
		return nil
	}); err != nil {
		writeErr(w, http.StatusConflict, "coordinator status requires an active user turn")
		return
	}
	var input coordinatorStatusInput
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, coordinatorStatusBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF || !validCoordinatorStatusInput(input) {
		writeErr(w, http.StatusBadRequest, "invalid coordinator status input")
		return
	}
	var response coordinatorStatusResponse
	err := e.userTurn(func(turnID string) error {
		if turnID != sourceTurnID || e.ctx != nil && e.ctx.Err() != nil || r.Context().Err() != nil {
			return errors.New("coordinator status capability expired")
		}
		var err error
		response, err = readCoordinatorStatus(e.server, e.chatID, input)
		return err
	})
	if errors.Is(err, errCoordinatorReferenceUnavailable) {
		writeErr(w, http.StatusNotFound, errCoordinatorReferenceUnavailable.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusConflict, "coordinator status capability expired")
		return
	}
	data, err := json.Marshal(response)
	if err != nil || len(data) > coordinatorStatusBytes {
		writeErr(w, http.StatusInternalServerError, "coordinator status is unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		return
	}
}

func validCoordinatorStatusInput(input coordinatorStatusInput) bool {
	if input.Limit < 0 || input.Limit > coordinatorStatusMax || input.ReceiptID != "" && !coordinatorStatusID.MatchString(input.ReceiptID) || input.TaskID != "" && !coordinatorStatusID.MatchString(input.TaskID) {
		return false
	}
	return (input.ReceiptID == "" || input.TaskID == "") && (!input.IncludeResult || input.TaskID != "" && input.ReceiptID == "")
}

func readCoordinatorStatus(s *server, chatID string, input coordinatorStatusInput) (coordinatorStatusResponse, error) {
	store := s.coordinatorStoreForRequest()
	state, err := store.ReadCoordinatorState()
	if err != nil {
		return coordinatorStatusResponse{}, err
	}
	scopes, receiptEvents := collectCoordinatorStatusScopes(state, chatID)
	taskIDs, direct, err := selectCoordinatorStatusTasks(scopes, receiptEvents, input)
	if err != nil {
		return coordinatorStatusResponse{}, err
	}
	if direct != nil {
		return *direct, nil
	}
	items, err := readCoordinatorStatusTasks(s.root, scopes, taskIDs, input)
	if err != nil {
		return coordinatorStatusResponse{}, err
	}
	if (input.ReceiptID != "" || input.TaskID != "") && len(items) == 0 {
		return coordinatorStatusResponse{}, errCoordinatorReferenceUnavailable
	}
	response := coordinatorStatusResponse{Version: 1, Items: items}
	data, err := json.Marshal(response)
	if err != nil {
		return coordinatorStatusResponse{}, err
	}
	if len(data) > coordinatorStatusBytes {
		return coordinatorStatusResponse{}, fmt.Errorf("coordinator status response exceeds %d bytes", coordinatorStatusBytes)
	}
	return response, nil
}

func collectCoordinatorStatusScopes(state delegation.CoordinatorState, chatID string) (map[string]*coordinatorStatusScope, map[string]delegation.CoordinatorEvent) {
	scopes := make(map[string]*coordinatorStatusScope)
	receiptEvents := make(map[string]delegation.CoordinatorEvent)
	for _, event := range state.Events {
		if event.DestinationChatID != chatID {
			continue
		}
		receiptEvents[event.ID] = event
		if event.WorkID != "" {
			scope := statusScope(scopes, event.WorkID)
			scope.receipts[event.ID] = struct{}{}
			if outcome := coordinatorStatusOutcome(event); outcome != "" && event.Revision >= scope.lastRevision {
				scope.lastOutcome, scope.lastRevision = outcome, event.Revision
				scope.receiptID = event.ID
			}
		}
	}
	eventByID := make(map[string]delegation.CoordinatorEvent, len(state.Events))
	for _, event := range state.Events {
		eventByID[event.ID] = event
	}
	actionIDs := make([]string, 0, len(state.Actions))
	for id := range state.Actions {
		actionIDs = append(actionIDs, id)
	}
	sort.Strings(actionIDs)
	for _, id := range actionIDs {
		action := state.Actions[id]
		source, ok := eventByID[action.EventID]
		if !ok || source.DestinationChatID != chatID || action.TaskID == "" {
			continue
		}
		scope := statusScope(scopes, action.TaskID)
		scope.receipts[action.ID] = struct{}{}
		scope.receipts[action.EventID] = struct{}{}
		if scope.receiptID == "" {
			scope.receiptID = action.EventID
		}
	}
	for id, delivery := range state.Deliveries {
		if delivery.DestinationChatID != chatID {
			continue
		}
		source := eventByID[delivery.EventID]
		taskID := delivery.TargetWorkID
		if taskID == "" && source.DestinationChatID == chatID {
			taskID = source.WorkID
		}
		if taskID == "" {
			continue
		}
		scope := statusScope(scopes, taskID)
		scope.receipts[id] = struct{}{}
		if delivery.Kind == coordinatorApprovalKind && delivery.ResolvedAt.IsZero() {
			scope.decisionPending = true
		}
	}
	return scopes, receiptEvents
}

func selectCoordinatorStatusTasks(scopes map[string]*coordinatorStatusScope, receiptEvents map[string]delegation.CoordinatorEvent, input coordinatorStatusInput) ([]string, *coordinatorStatusResponse, error) {
	taskIDs := make([]string, 0, len(scopes))
	for taskID := range scopes {
		taskIDs = append(taskIDs, taskID)
	}
	sort.Strings(taskIDs)
	if input.ReceiptID != "" {
		matchedTasks := make([]string, 0)
		for _, taskID := range taskIDs {
			scope := scopes[taskID]
			if _, ok := scope.receipts[input.ReceiptID]; ok {
				matchedTasks = append(matchedTasks, taskID)
			}
		}
		if len(matchedTasks) == 0 {
			if event, ok := receiptEvents[input.ReceiptID]; ok {
				response := coordinatorStatusResponse{Version: 1, Items: []coordinatorStatusItem{{ReceiptID: event.ID, State: event.Status}}}
				return nil, &response, nil
			}
			return nil, nil, errCoordinatorReferenceUnavailable
		}
		taskIDs = matchedTasks
	}
	if input.TaskID != "" {
		if scopes[input.TaskID] == nil {
			return nil, nil, errCoordinatorReferenceUnavailable
		}
		taskIDs = []string{input.TaskID}
	}
	limit := input.Limit
	if limit == 0 {
		limit = coordinatorStatusDefault
	}
	if len(taskIDs) > limit {
		taskIDs = taskIDs[:limit]
	}
	return taskIDs, nil, nil
}

func readCoordinatorStatusTasks(root string, scopes map[string]*coordinatorStatusScope, taskIDs []string, input coordinatorStatusInput) ([]coordinatorStatusItem, error) {
	tasks := delegation.NewStore(root)
	items := make([]coordinatorStatusItem, 0, len(taskIDs))
	for _, taskID := range taskIDs {
		// The task lookup happens only after a same-chat event, receipt, or delivery
		// admitted this ID into scopes; an unaddressed legacy task is never probed.
		task, err := tasks.Read(taskID)
		if err != nil {
			continue
		}
		scope := scopes[taskID]
		receiptID := scope.receiptID
		if input.ReceiptID != "" {
			receiptID = input.ReceiptID
		}
		item := coordinatorStatusItem{
			ReceiptID: receiptID, TaskID: taskID, State: string(task.Status),
			LastOutcome: scope.lastOutcome, DecisionPending: scope.decisionPending,
		}
		if input.IncludeResult && (task.Status == delegation.TaskResultReady || task.Status == delegation.TaskAccepted) {
			name := latestCoordinatorResultArtifact(task.Artifacts)
			if name != "" {
				content, err := tasks.ReadArtifact(taskID, name)
				if err != nil {
					return nil, err
				}
				item.ResultText, item.ResultTruncated = boundedCoordinatorResult(content)
			}
		}
		items = append(items, item)
	}
	return items, nil
}

var coordinatorResultArtifact = regexp.MustCompile(`^result-attempt-([0-9]+)(?:\.md)?$`)

func latestCoordinatorResultArtifact(artifacts []delegation.Artifact) string {
	var latest string
	var latestAttempt int
	for _, artifact := range artifacts {
		match := coordinatorResultArtifact.FindStringSubmatch(artifact.Name)
		if len(match) != 2 {
			continue
		}
		var attempt int
		if _, err := fmt.Sscanf(match[1], "%d", &attempt); err != nil || attempt <= latestAttempt {
			continue
		}
		latest, latestAttempt = fmt.Sprintf("result-attempt-%d.md", attempt), attempt
	}
	return latest
}

func boundedCoordinatorResult(content []byte) (string, bool) {
	text := strings.ToValidUTF8(string(content), "�")
	if len(text) <= coordinatorStatusResult {
		return text, false
	}
	text = text[:coordinatorStatusResult]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text, true
}

func statusScope(scopes map[string]*coordinatorStatusScope, taskID string) *coordinatorStatusScope {
	scope := scopes[taskID]
	if scope == nil {
		scope = &coordinatorStatusScope{receipts: make(map[string]struct{})}
		scopes[taskID] = scope
	}
	return scope
}

func coordinatorStatusOutcome(event delegation.CoordinatorEvent) string {
	if event.Kind != delegation.CoordinatorEventTaskTransition {
		return ""
	}
	var transition struct {
		Event  string `json:"event"`
		Status string `json:"status"`
	}
	if json.Unmarshal(event.Payload, &transition) != nil {
		return ""
	}
	return string(delegation.ClassifyCoordinatorOutcome(transition.Event, transition.Status))
}

func sendCoordinatorStatus(ctx context.Context, client *http.Client, key string, input coordinatorStatusInput) (coordinatorStatusResponse, error) {
	var response coordinatorStatusResponse
	payload, err := json.Marshal(input)
	if err != nil {
		return response, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/status", strings.NewReader(string(payload)))
	if err != nil {
		return response, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return response, errors.New("the viewer's coordinator status endpoint is unavailable")
	}
	defer res.Body.Close() //nolint:errcheck // Nothing can recover a response already read.
	decoder := json.NewDecoder(io.LimitReader(res.Body, coordinatorStatusBytes+256))
	if res.StatusCode != http.StatusOK {
		var reply struct {
			Error string `json:"error"`
		}
		if decoder.Decode(&reply) == nil && reply.Error != "" {
			return response, errors.New(reply.Error)
		}
		return response, errors.New("coordinator reference unavailable")
	}
	if err := decoder.Decode(&response); err != nil || response.Version != 1 {
		return coordinatorStatusResponse{}, errors.New("the viewer returned an invalid coordinator status")
	}
	return response, nil
}
