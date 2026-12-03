//go:build unix

package delegation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sandrolain/sdt/internal/agentcontract"
)

type deterministicAdapter struct {
	called  bool
	request TaskInvocation
}

func TestRunACPTaskReviewSkipsUnknownEqualAndNonReviewerModels(t *testing.T) {
	store, workspace := newQueuedTask(t, []string{"file-read"})
	if err := os.WriteFile(filepath.Join(workspace, "review.md"), []byte("target"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("chain-task", "review_evidence_saved", "review target fixed", func(task *Task) error {
		task.Review = &ReviewEvidence{Target: "review.md", WorkspacePath: "review.md", Revision: "sha256:target", AuthorModel: "provider/author", AuthorModelSource: "caller-declared"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	adapter := &confirmingReviewAdapter{}
	err := RunACPTask(context.Background(), ACPTaskOptions{
		Store: store, TaskID: "chain-task", Workspace: workspace, Brief: "review", MaxAttempts: 1,
		Candidates: []ACPAgentCandidate{
			{Name: "same-model", Adapter: "test", ContractID: "project-reviewer", Model: "provider/author", Roles: []string{"reviewer"}, Capabilities: []string{"file-read"}, Concurrency: 1},
			{Name: "unknown-model", Adapter: "test", ContractID: "project-reviewer", Roles: []string{"reviewer"}, Capabilities: []string{"file-read"}, Concurrency: 1},
			{Name: "wrong-contract", Adapter: "test", ContractID: "project-author", Model: "provider/reviewer", Roles: []string{"reviewer"}, Capabilities: []string{"file-read"}, Concurrency: 1},
			{Name: "eligible", Adapter: "test", ContractID: "project-reviewer", MutationScope: []string{"reports"}, Model: "provider/reviewer", Roles: []string{"reviewer"}, Capabilities: []string{"file-read"}, Concurrency: 1},
		},
		Adapters: map[string]TaskAdapter{"test": adapter},
	})
	if err != nil {
		t.Fatal(err)
	}
	if adapter.request.Agent != "eligible" || adapter.acceptedModel != "provider/reviewer" {
		t.Fatalf("review candidate or accepted identity = %q / %q", adapter.request.Agent, adapter.acceptedModel)
	}
	if adapter.beforeAcceptedErr == nil || adapter.afterAcceptedErr != nil {
		t.Fatalf("review authorization before/after model confirmation = %v / %v", adapter.beforeAcceptedErr, adapter.afterAcceptedErr)
	}
	if adapter.mismatchedModelErr == nil || adapter.targetWriteErr == nil || adapter.reportWriteErr != nil || adapter.outOfScopeErr == nil {
		t.Fatalf("review refusal/scope checks: mismatched model=%v target write=%v report write=%v out of scope=%v", adapter.mismatchedModelErr, adapter.targetWriteErr, adapter.reportWriteErr, adapter.outOfScopeErr)
	}
	task, err := store.Read("chain-task")
	if err != nil || task.Review == nil || task.Review.ReviewerModel != "provider/reviewer" {
		t.Fatalf("ACP-confirmed reviewer was not persisted: %+v, %v", task.Review, err)
	}
}

type confirmingReviewAdapter struct {
	request            TaskInvocation
	acceptedModel      string
	beforeAcceptedErr  error
	afterAcceptedErr   error
	mismatchedModelErr error
	targetWriteErr     error
	reportWriteErr     error
	outOfScopeErr      error
}

func (*confirmingReviewAdapter) Name() string { return "test" }

func (a *confirmingReviewAdapter) Run(_ context.Context, request TaskInvocation) error {
	a.request = request
	action := agentcontract.Action{Operation: agentcontract.OperationRead, Path: "review.md", Revision: "sha256:target"}
	a.beforeAcceptedErr = request.AuthorizeAction(action)
	a.mismatchedModelErr = request.OnModelAccepted("provider/mismatched")
	if err := request.OnModelAccepted(request.Model); err != nil {
		return err
	}
	a.acceptedModel = request.ReviewIdentity.ReviewerModel
	a.afterAcceptedErr = request.AuthorizeAction(action)
	a.targetWriteErr = request.AuthorizeAction(agentcontract.Action{Operation: agentcontract.OperationUpdate, Path: "review.md", Revision: "sha256:target"})
	a.reportWriteErr = request.AuthorizeAction(agentcontract.Action{Operation: agentcontract.OperationCreate, Path: "reports/review.md", Revision: "sha256:target"})
	a.outOfScopeErr = request.AuthorizeAction(agentcontract.Action{Operation: agentcontract.OperationCreate, Path: "other/review.md", Revision: "sha256:target"})
	return nil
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
