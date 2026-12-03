package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sandrolain/sdt/internal/delegation"
)

type handoffRoundTrip func(*http.Request) (*http.Response, error)

func (roundTrip handoffRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	return roundTrip(r)
}

func TestCoordinatorHandoffMCPBindsHostTurnAndDeduplicates(t *testing.T) {
	root := t.TempDir()
	const config = "delegation:\n  agents:\n    - roles: [backend]\n"
	if err := os.WriteFile(filepath.Join(root, sdtConfigFile), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	planDir := filepath.Join(root, "context", "plan")
	if err := os.MkdirAll(planDir, 0o700); err != nil {
		t.Fatal(err)
	}
	const plan = "---\nkind: plan\nstatus: active\n---\n## Phase 1 — Setup\n- [ ] Prepare the approved task <!-- c1 -->\n"
	if err := os.WriteFile(filepath.Join(planDir, "accepted.md"), []byte(plan), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &server{root: root, coordinatorRoles: []string{"backend"}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ep := &coordinatorHandoffEndpoint{server: s, chatID: "host-chat", key: "secret", ctx: ctx}
	ep.userTurn = func(_ func(string) error) error { return errors.New("no active user turn") }
	client := &http.Client{Transport: handoffRoundTrip(func(req *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		ep.handle(w, req)
		return w.Result(), nil
	})}
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := coordinatorHandoffMCPServer(client, ep.key).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 2 {
		t.Fatalf("unexpected tool list: %+v, %v", tools, err)
	}
	args := map[string]any{"intent": "Prepare the approved task", "items": []map[string]string{{"work_id": "c1", "role": "backend"}}}
	call := func() (*mcp.CallToolResult, error) {
		return session.CallTool(ctx, &mcp.CallToolParams{Name: "handoff", Arguments: args})
	}
	if result, err := call(); err != nil || !result.IsError {
		t.Fatalf("idle handoff should be refused: %+v, %v", result, err)
	}
	ep.userTurn = func(action func(string) error) error { return action("host-turn") }
	for range 2 {
		if result, err := call(); err != nil || result.IsError {
			t.Fatalf("authorized handoff should be accepted: %+v, %v", result, err)
		}
	}
	status, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "coordinator_status", Arguments: map[string]any{"limit": 1}})
	if err != nil || status.IsError {
		t.Fatalf("interactive coordinator status tool was unavailable: %+v, %v", status, err)
	}
	state, err := s.coordinatorStoreForRequest().ReadCoordinatorState()
	if err != nil || len(state.Events) != 1 {
		t.Fatalf("expected one durable event: %+v, %v", state.Events, err)
	}
	event := state.Events[0]
	if event.SourceChatID != "host-chat" || event.DestinationChatID != "host-chat" || event.SourceMessageID != "host-turn" {
		t.Fatalf("lost host identity: %+v", event)
	}
}

func TestCoordinatorStatusIsChatScopedReadOnlyAndRequiresActiveTurn(t *testing.T) {
	store, endpoint, setActive := newCoordinatorStatusFixture(t)
	before, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	visible := coordinatorStatusTestRequest(t, endpoint, `{"task_id":"task-visible","limit":1}`)
	if visible.Code != http.StatusOK {
		t.Fatalf("visible task status = %d: %s", visible.Code, visible.Body.String())
	}
	var response coordinatorStatusResponse
	if err := json.Unmarshal(visible.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Version != 1 || len(response.Items) != 1 || response.Items[0].TaskID != "task-visible" || response.Items[0].State != string(delegation.TaskFailed) || response.Items[0].LastOutcome != "failed" || !response.Items[0].DecisionPending {
		t.Fatalf("visible status response = %+v", response)
	}
	if strings.Contains(visible.Body.String(), "private approval details") {
		t.Fatal("status response included private delivery content")
	}
	limited := coordinatorStatusTestRequest(t, endpoint, `{"limit":1}`)
	var limitedResponse coordinatorStatusResponse
	if limited.Code != http.StatusOK || json.Unmarshal(limited.Body.Bytes(), &limitedResponse) != nil || len(limitedResponse.Items) != 1 {
		t.Fatalf("bounded list response = %d, %s", limited.Code, limited.Body.String())
	}
	if overLimit := coordinatorStatusTestRequest(t, endpoint, `{"limit":11}`); overLimit.Code != http.StatusBadRequest {
		t.Fatalf("over-limit request answered %d", overLimit.Code)
	}
	if byReceipt := coordinatorStatusTestRequest(t, endpoint, `{"receipt_id":"receipt-visible"}`); byReceipt.Code != http.StatusOK {
		t.Fatalf("visible receipt status = %d: %s", byReceipt.Code, byReceipt.Body.String())
	}
	unknown := coordinatorStatusTestRequest(t, endpoint, `{"task_id":"unknown-task"}`)
	outOfScope := coordinatorStatusTestRequest(t, endpoint, `{"task_id":"task-secret"}`)
	if unknown.Code != http.StatusNotFound || outOfScope.Code != http.StatusNotFound || unknown.Body.String() != outOfScope.Body.String() {
		t.Fatalf("unknown and out-of-scope responses differ: %d %q / %d %q", unknown.Code, unknown.Body.String(), outOfScope.Code, outOfScope.Body.String())
	}
	setActive(false)
	if expired := coordinatorStatusTestRequest(t, endpoint, `{"task_id":"task-visible"}`); expired.Code != http.StatusConflict {
		t.Fatalf("expired user-turn capability answered %d", expired.Code)
	}
	after, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("coordinator status read mutated durable state")
	}
}

func TestCoordinatorStatusIncludesOnlyExplicitLatestBoundedResult(t *testing.T) {
	store, endpoint, _ := newCoordinatorStatusFixture(t)
	const taskID = "task-result"
	if err := store.Create(delegation.Task{ID: taskID, Status: delegation.TaskQueued, Deadline: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	artifactsDir := filepath.Join(store.Root(), "tasks", taskID, "artifacts")
	if err := os.MkdirAll(artifactsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(taskID, "started", "worker started", func(task *delegation.Task) error {
		task.Status = delegation.TaskRunning
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("x", coordinatorStatusResult+200)
	for _, artifact := range []delegation.Artifact{{Name: "result-attempt-1", Path: "artifacts/result-attempt-1.md"}, {Name: "result-attempt-2", Path: "artifacts/result-attempt-2.md"}} {
		content := []byte("older result")
		if artifact.Name == "result-attempt-2" {
			content = []byte(large)
		}
		if err := os.WriteFile(filepath.Join(artifactsDir, artifact.Name+".md"), content, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := store.Update(taskID, "result_ready", "result is ready", func(task *delegation.Task) error {
			task.Status = delegation.TaskResultReady
			task.Artifacts = append(task.Artifacts, artifact)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.EnqueueCoordinatorEvent(delegation.CoordinatorEvent{
		ID: "receipt-result", Kind: delegation.CoordinatorEventTaskTransition, ConversationID: "project-chat",
		DestinationChatID: "chat-a", WorkID: taskID, Revision: 3, Payload: json.RawMessage(`{"event":"result_ready","status":"result_ready"}`),
	}); err != nil {
		t.Fatal(err)
	}

	without := coordinatorStatusTestRequest(t, endpoint, `{"task_id":"task-result"}`)
	if without.Code != http.StatusOK || strings.Contains(without.Body.String(), "result_text") || strings.Contains(without.Body.String(), large[:64]) {
		t.Fatalf("default status exposed result content: %d %s", without.Code, without.Body.String())
	}
	with := coordinatorStatusTestRequest(t, endpoint, `{"task_id":"task-result","include_result":true}`)
	var response coordinatorStatusResponse
	if with.Code != http.StatusOK || json.Unmarshal(with.Body.Bytes(), &response) != nil || len(response.Items) != 1 {
		t.Fatalf("result status = %d, %s", with.Code, with.Body.String())
	}
	item := response.Items[0]
	if item.ResultText != large[:coordinatorStatusResult] || !item.ResultTruncated || len(item.ResultText) > coordinatorStatusResult {
		t.Fatalf("result was not latest and bounded: len=%d truncated=%v", len(item.ResultText), item.ResultTruncated)
	}
	if invalid := coordinatorStatusTestRequest(t, endpoint, `{"include_result":true}`); invalid.Code != http.StatusBadRequest {
		t.Fatalf("unscoped result request answered %d", invalid.Code)
	}
	if outOfScope := coordinatorStatusTestRequest(t, endpoint, `{"task_id":"task-secret","include_result":true}`); outOfScope.Code != http.StatusNotFound {
		t.Fatalf("out-of-chat result request answered %d", outOfScope.Code)
	}
}

func newCoordinatorStatusFixture(t *testing.T) (*delegation.Store, *coordinatorHandoffEndpoint, func(bool)) {
	t.Helper()
	root := t.TempDir()
	store := delegation.NewStore(root)
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "project-chat"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"task-visible", "task-secret"} {
		if err := store.Create(delegation.Task{ID: id, Status: delegation.TaskQueued, Deadline: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		if err := store.Update(id, "failed", "task failed", func(task *delegation.Task) error {
			task.Status = delegation.TaskFailed
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Create(delegation.Task{ID: "task-visible-2", Status: delegation.TaskQueued, Deadline: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("task-visible-2", "principal_failed", "task failed", func(task *delegation.Task) error {
		task.Status = delegation.TaskFailed
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ id, chat, task string }{
		{"receipt-visible", "chat-a", "task-visible"},
		{"receipt-visible-2", "chat-a", "task-visible-2"},
		{"receipt-secret", "chat-b", "task-secret"},
	} {
		payload := json.RawMessage(`{"event":"principal_failed","status":"failed"}`)
		if err := store.EnqueueCoordinatorEvent(delegation.CoordinatorEvent{
			ID: item.id, Kind: delegation.CoordinatorEventTaskTransition, ConversationID: "project-chat",
			DestinationChatID: item.chat, WorkID: item.task, Revision: 2, Payload: payload,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.RecordCoordinatorDelivery(delegation.CoordinatorDelivery{
			ID: "delivery-" + item.id, ConversationID: "project-chat", EventID: item.id, Kind: "report",
			DestinationChatID: item.chat, Content: "bounded card",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.RecordCoordinatorDelivery(delegation.CoordinatorDelivery{
		ID: "approval-visible", ConversationID: "project-chat", EventID: "receipt-visible",
		Kind: coordinatorApprovalKind, DestinationChatID: "chat-a", TargetWorkID: "task-visible",
		Content: "private approval details",
	}); err != nil {
		t.Fatal(err)
	}
	server := &server{root: root, coordinatorStore: store}
	active := true
	endpoint := &coordinatorHandoffEndpoint{
		server: server, chatID: "chat-a", key: "capability-key",
		userTurn: func(action func(string) error) error {
			if !active {
				return errors.New("no active user turn")
			}
			return action("turn-1")
		},
	}
	return store, endpoint, func(value bool) { active = value }
}

func coordinatorStatusTestRequest(t *testing.T, endpoint *coordinatorHandoffEndpoint, input string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/status", strings.NewReader(input))
	request.Header.Set("Authorization", "Bearer "+endpoint.key)
	response := httptest.NewRecorder()
	endpoint.handle(response, request)
	return response
}

func TestCoordinatorHandoffDeniesWrongKeyAndCallerIdentity(t *testing.T) {
	ep := &coordinatorHandoffEndpoint{key: "host-key", userTurn: func(action func(string) error) error { return action("host-turn") }}
	for _, tt := range []struct {
		name string
		key  string
		body string
		want int
	}{
		{"wrong key", "model-key", "{}", http.StatusForbidden},
		{"caller identity", "host-key", `{"intent":"delegate","items":[],"source_chat_id":"another"}`, http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/handoff", strings.NewReader(tt.body))
			req.Header.Set("Authorization", "Bearer "+tt.key)
			w := httptest.NewRecorder()
			ep.handle(w, req)
			if w.Code != tt.want {
				t.Fatalf("status = %d, want %d", w.Code, tt.want)
			}
		})
	}
}

func TestCoordinatorHandoffCannotCrossUserTurn(t *testing.T) {
	calls := 0
	ep := &coordinatorHandoffEndpoint{key: "host-key", ctx: context.Background()}
	ep.userTurn = func(action func(string) error) error {
		calls++
		if calls == 1 {
			return action("starting-turn")
		}
		return action("replacement-turn")
	}
	req := httptest.NewRequest(http.MethodPost, "/handoff", strings.NewReader(`{"intent":"delegate","items":[{"work_id":"c1","role":"backend"}]}`))
	req.Header.Set("Authorization", "Bearer "+ep.key)
	w := httptest.NewRecorder()
	ep.handle(w, req)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "expired") {
		t.Fatalf("cross-turn handoff returned status %d: %s", w.Code, w.Body)
	}
}
