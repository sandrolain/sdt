package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
)

func TestDelegationTasksExposeTheSameDurableInbox(t *testing.T) {
	root := t.TempDir()
	store := delegation.NewStore(root)
	if err := store.Create(delegation.Task{ID: "viewer-inbox", Role: "reviewer"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("viewer-inbox", "started", "Worker started", func(task *delegation.Task) error {
		task.Status = delegation.TaskRunning
		task.Attempts = []delegation.Attempt{{ID: "attempt-1", Status: "running"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordPermission("viewer-inbox", delegation.PermissionRecord{
		RequestID: "permission-1", AttemptID: "attempt-1", Capability: "file-write",
		Options: []delegation.PermissionChoice{{OptionID: "allow", Name: "Allow"}}, Disposition: delegation.PermissionPending,
	}); err != nil {
		t.Fatal(err)
	}
	server := &server{root: root, delegationReadOnly: true}
	request := httptest.NewRequest("GET", "http://localhost/api/delegation/tasks", nil)
	request.Header.Set("Origin", "http://localhost")
	response := httptest.NewRecorder()
	server.handleDelegationTasks(response, request)
	if response.Code != 200 {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}
	var payload delegatedTasksResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Inbox) != 1 || payload.Inbox[0].TaskID != "viewer-inbox" || len(payload.Inbox[0].PendingRequestIDs) != 1 || payload.Inbox[0].PendingRequestIDs[0] != "permission-1" {
		t.Fatalf("viewer inbox did not mirror durable task state: %+v", payload.Inbox)
	}
}

func TestDelegationMessagesUseBrokerAndExposeDeliveryState(t *testing.T) {
	root := t.TempDir()
	listener, err := agentipc.Listen(root)
	if err != nil {
		t.Fatal(err)
	}
	broker := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
		if r.Header.Get("X-SDT-Protocol") != fmt.Sprint(agentipc.ProtocolVersion) {
			http.Error(w, "protocol mismatch", http.StatusUpgradeRequired)
			return
		}
		if r.Method == http.MethodPost {
			_ = json.NewEncoder(w).Encode(delegation.TaskMessage{Sequence: 1, Status: delegation.TaskMessageQueued})
			return
		}
		_ = json.NewEncoder(w).Encode([]delegation.TaskMessage{{Sequence: 1, Status: delegation.TaskMessageFailed, SessionIdentity: "subagent:viewer-message:attempt-1:acp-session-1"}})
	})}
	go func() { _ = broker.Serve(listener) }()
	t.Cleanup(func() { _ = broker.Shutdown(context.Background()) })

	s, err := newServer(root)
	if err != nil {
		t.Fatal(err)
	}
	s.delegationReadOnly = true
	s.agentBrokerBootstrap = func() error { return nil }
	post := httptest.NewRequest(http.MethodPost, "/api/delegation/messages?task_id=viewer-message", strings.NewReader(`{"request_id":"message-request-1","to":"copilot","text":"Check this finding"}`))
	post.Host = "127.0.0.1:8080"
	post.Header.Set("Origin", "http://127.0.0.1:8080")
	posted := httptest.NewRecorder()
	s.handleDelegationMessages(posted, post)
	if posted.Code != http.StatusAccepted || !strings.Contains(posted.Body.String(), `"status":"queued"`) {
		t.Fatalf("viewer message POST = %d %s", posted.Code, posted.Body.String())
	}
	get := httptest.NewRequest(http.MethodGet, "/api/delegation/messages?task_id=viewer-message", nil)
	get.Host = "127.0.0.1:8080"
	get.Header.Set("Origin", "http://127.0.0.1:8080")
	listed := httptest.NewRecorder()
	s.handleDelegationMessages(listed, get)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"status":"failed"`) || !strings.Contains(listed.Body.String(), `"session_identity":"subagent:viewer-message:attempt-1:acp-session-1"`) {
		t.Fatalf("viewer message GET = %d %s", listed.Code, listed.Body.String())
	}
}

func TestDelegationMessagesKeepLoopbackAndOwnOriginGates(t *testing.T) {
	cases := []struct {
		name        string
		loopback    bool
		origin      string
		wantStatus  int
		wantMessage string
	}{
		{name: "non-loopback bind", loopback: false, origin: "http://127.0.0.1:8080", wantStatus: http.StatusForbidden, wantMessage: "disabled on a non-loopback"},
		{name: "foreign origin", loopback: true, origin: "http://attacker.example", wantStatus: http.StatusForbidden, wantMessage: errAgentOrigin},
		{name: "missing origin", loopback: true, wantStatus: http.StatusForbidden, wantMessage: errAgentOrigin},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &server{root: t.TempDir(), delegationReadOnly: tc.loopback}
			request := httptest.NewRequest(http.MethodPost, "/api/delegation/messages?task_id=task-1", strings.NewReader(`{"request_id":"message-1","to":"copilot","text":"Follow up"}`))
			request.Host = "127.0.0.1:8080"
			if tc.origin != "" {
				request.Header.Set("Origin", tc.origin)
			}
			response := httptest.NewRecorder()
			s.handleDelegationMessages(response, request)
			if response.Code != tc.wantStatus || !strings.Contains(response.Body.String(), tc.wantMessage) {
				t.Fatalf("message endpoint = %d %s, want %d with %q", response.Code, response.Body.String(), tc.wantStatus, tc.wantMessage)
			}
		})
	}
}
