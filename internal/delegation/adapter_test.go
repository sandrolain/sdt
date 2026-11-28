//go:build unix

package delegation

import (
	"context"
	"errors"
	"testing"
)

type deterministicAdapter struct {
	called  bool
	request TaskInvocation
}

func (*deterministicAdapter) Name() string { return "test" }
func (a *deterministicAdapter) Run(_ context.Context, request TaskInvocation) error {
	a.called = true
	a.request = request
	return errors.New("deterministic adapter probe")
}

func TestResolveTaskAdapterDefaultsToACPAndRejectsUnknown(t *testing.T) {
	adapter, err := resolveTaskAdapter("", nil, nil)
	if err != nil || adapter.Name() != "acp" {
		t.Fatalf("default adapter = %v, %v", adapter, err)
	}
	if _, err := resolveTaskAdapter("missing", nil, nil); err == nil {
		t.Fatal("unknown adapter accepted")
	}
}

func TestRunACPTaskUsesInjectedProtocolAdapter(t *testing.T) {
	store, workspace := newQueuedTask(t, []string{"file-read"})
	adapter := &deterministicAdapter{}
	err := RunACPTask(context.Background(), ACPTaskOptions{
		Store: store, TaskID: "chain-task", Workspace: workspace, Brief: "inspect", MaxAttempts: 1,
		Candidates: []ACPAgentCandidate{{Name: "agent", Adapter: "test", ContractID: "project-reviewer", MutationScope: []string{"reports"}, Command: []string{"unused"}, Model: "resolved-id", Roles: []string{"reviewer"}, Capabilities: []string{"file-read"}, Concurrency: 1}},
		Adapters:   map[string]TaskAdapter{"test": adapter},
	})
	if err == nil || err.Error() != "deterministic adapter probe" {
		t.Fatalf("run error = %v", err)
	}
	if !adapter.called {
		t.Fatal("configured protocol adapter was not invoked")
	}
	if adapter.request.Agent != "agent" || adapter.request.Model != "resolved-id" || adapter.request.Role != "reviewer" || adapter.request.Brief != "inspect" || adapter.request.Workspace != workspace || len(adapter.request.RequiredCapabilities) != 1 || adapter.request.ContractID != "project-reviewer" || len(adapter.request.MutationScope) != 1 || adapter.request.MutationScope[0] != "reports" {
		t.Fatalf("adapter request lost task identity: %+v", adapter.request)
	}
}
