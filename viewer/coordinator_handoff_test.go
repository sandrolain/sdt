package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "handoff" {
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
	state, err := s.coordinatorStoreForRequest().ReadCoordinatorState()
	if err != nil || len(state.Events) != 1 {
		t.Fatalf("expected one durable event: %+v, %v", state.Events, err)
	}
	event := state.Events[0]
	if event.SourceChatID != "host-chat" || event.DestinationChatID != "host-chat" || event.SourceMessageID != "host-turn" {
		t.Fatalf("lost host identity: %+v", event)
	}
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
