//go:build unix

package delegation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/acpbridge"
	"github.com/sandrolain/sdt/internal/acpbridge/acptest"
	"github.com/sandrolain/sdt/internal/acpfixture"
)

// TestDelegationACPFixtureProcessHelper is selected by RunACPAttempt as the declared
// agent executable, exercising the stdio process transport used outside socket tests.
func TestDelegationACPFixtureProcessHelper(t *testing.T) {
	script := acpfixture.Script(os.Getenv("SDT_DELEGATION_ACP_FIXTURE_SCRIPT"))
	if script == "" {
		t.Skip("fixture helper only runs in the spawned agent process")
	}
	if err := acpfixture.Serve(os.Stdin, os.Stdout, script); err != nil {
		t.Fatalf("serve fixture: %v", err)
	}
}

func TestRunACPAttemptUsesSharedStdioScenarios(t *testing.T) {
	for _, script := range []acpfixture.Script{acpfixture.ScriptModels, acpfixture.ScriptRejectModel, acpfixture.ScriptPermission} {
		t.Run(string(script), func(t *testing.T) {
			t.Setenv("SDT_DELEGATION_ACP_FIXTURE_SCRIPT", string(script))
			store, workspace := runningTask(t)
			if err := os.MkdirAll(workspace, 0o700); err != nil {
				t.Fatal(err)
			}
			options := ACPWorkerOptions{
				Store: store, TaskID: "task-1", AttemptID: "attempt-1", Agent: "reviewer", Model: "fixture/alternate",
				Command:   []string{os.Args[0], "-test.run=^TestDelegationACPFixtureProcessHelper$"},
				Workspace: workspace, Brief: "Review this",
			}
			acceptedModel := ""
			if script != acpfixture.ScriptPermission {
				options.OnModelAccepted = func(model string) error {
					acceptedModel = model
					return nil
				}
			}
			if script == acpfixture.ScriptPermission {
				options.Model = ""
				options.Policy = func(_ context.Context, capability, operation, scope string) (PermissionRule, error) {
					return PermissionRule{Capability: capability, Operation: operation, Scope: scope, Decision: "allow", Version: "fixture-v1", Mandate: "fixture-test", ExpiresAt: time.Now().Add(time.Hour)}, nil
				}
			}
			err := RunACPAttempt(context.Background(), options)
			task, readErr := store.Read("task-1")
			if readErr != nil {
				t.Fatal(readErr)
			}
			if script == acpfixture.ScriptModels || script == acpfixture.ScriptPermission {
				if err != nil || task.Status != TaskResultReady {
					t.Fatalf("fixture attempt status=%s error=%v", task.Status, err)
				}
				if len(task.Artifacts) != 1 {
					t.Fatalf("artifacts = %+v, want a result", task.Artifacts)
				}
				if script == acpfixture.ScriptModels && acceptedModel != "fixture/alternate" {
					t.Fatalf("accepted model callback = %q, want the ACP-confirmed model", acceptedModel)
				}
				if script == acpfixture.ScriptPermission && (len(task.Permissions) != 1 || task.Permissions[0].Disposition != "resolved" || task.Permissions[0].OptionID != "allow_once") {
					t.Fatalf("permission fixture did not resolve its offered allow choice: %+v", task.Permissions)
				}
				return
			}
			if err == nil || task.Status != TaskFailed {
				t.Fatalf("rejected model attempt status=%s error=%v", task.Status, err)
			}
			if acceptedModel != "" {
				t.Fatalf("refused ACP model was reported as accepted: %q", acceptedModel)
			}
		})
	}
}

func runningTask(t *testing.T) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	store := NewStore(root)
	if err := store.Create(Task{ID: "task-1", Role: "reviewer", Deadline: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("task-1", "attempt_started", "Attempt started", func(task *Task) error {
		task.Status = TaskRunning
		task.Attempts = []Attempt{{ID: "attempt-1", Agent: "reviewer", Model: "test-model", Status: "running"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return store, filepath.Join(root, "workspace")
}

func TestRunACPAttemptCapturesVisibleResultAndDoesNotAcceptIt(t *testing.T) {
	store, workspace := runningTask(t)
	queued, err := store.SendMessage("task-1", "principal", "reviewer", "Check the revised test path", "")
	if err != nil || queued.Status != TaskMessageQueued {
		t.Fatalf("queue subagent message = %+v, %v", queued, err)
	}
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	peer := acptest.NewAgent(t, acptest.Streams("visible answer"))
	err = RunACPAttempt(context.Background(), ACPWorkerOptions{
		Store: store, TaskID: "task-1", AttemptID: "attempt-1", Agent: "reviewer",
		Command: []string{"unused-test-command"}, Workspace: workspace, Brief: "Review this",
		bridgeStart: func(ctx context.Context, bridge *acpbridge.Bridge, _ []string, _ string) (string, error) {
			return bridge.Activate(ctx, peer.Path())
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := store.Read("task-1")
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != TaskResultReady || task.PrincipalDecision != nil || len(task.Artifacts) != 1 {
		t.Fatalf("turn completion incorrectly changed acceptance or lost artifact: %+v", task)
	}
	if len(task.Attempts) != 1 || task.Attempts[0].SessionID == "" || task.Attempts[0].SessionIdentity != "subagent:task-1:attempt-1:"+task.Attempts[0].SessionID {
		t.Fatalf("attempt ACP session identity was not retained: %+v", task.Attempts)
	}
	delivered, err := store.ListMessages("task-1", "reviewer")
	if err != nil || len(delivered) != 1 || delivered[0].Status != TaskMessageDelivered || delivered[0].SessionID != task.Attempts[0].SessionID || delivered[0].SessionIdentity != task.Attempts[0].SessionIdentity {
		t.Fatalf("subagent message delivery = %+v, %v", delivered, err)
	}
	result, err := os.ReadFile(task.Artifacts[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(result), "visible answer") || !strings.Contains(string(result), "Pending principal review") || strings.Contains(string(result), "thought") {
		t.Fatalf("result artifact has wrong content: %s", result)
	}
}

func TestQueuedSubagentMessageBecomesFailedWhenAttemptCannotDeliver(t *testing.T) {
	store, _ := runningTask(t)
	queued, err := store.SendMessage("task-1", "principal", "reviewer", "Review this follow-up", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := failQueuedTaskMessages(ACPWorkerOptions{Store: store, TaskID: "task-1", AttemptID: "attempt-1", Agent: "reviewer"}, errors.New("ACP connection closed")); err != nil {
		t.Fatal(err)
	}
	messages, err := store.ListMessages("task-1", "reviewer")
	if err != nil || len(messages) != 1 || messages[0].Sequence != queued.Sequence || messages[0].Status != TaskMessageFailed || messages[0].Error != "ACP connection closed" {
		t.Fatalf("failed subagent message = %+v, %v", messages, err)
	}
}

func TestModelRejectionFailsACPAttempt(t *testing.T) {
	store, workspace := runningTask(t)
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	peer := acptest.NewAgent(t, acptest.Scripted(acpfixture.ScriptRejectModel))
	err := RunACPAttempt(context.Background(), ACPWorkerOptions{
		Store: store, TaskID: "task-1", AttemptID: "attempt-1", Agent: "reviewer", Model: "rejected-model",
		Command: []string{"unused-test-command"}, Workspace: workspace, Brief: "Review this",
		bridgeStart: func(ctx context.Context, bridge *acpbridge.Bridge, _ []string, _ string) (string, error) {
			return bridge.Activate(ctx, peer.Path())
		},
	})
	if err == nil || !strings.Contains(err.Error(), "model") {
		t.Fatalf("model rejection was not surfaced as an attempt failure: %v", err)
	}
	task, err := store.Read("task-1")
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != TaskFailed || len(task.Artifacts) != 0 {
		t.Fatalf("rejected model left a result or wrong task state: %+v", task)
	}
}

func TestACPAttemptRecordsAgentDisconnectWithoutResult(t *testing.T) {
	store, workspace := runningTask(t)
	peerScript := acptest.Scripted(acpfixture.ScriptAnswer)
	peer := acptest.NewAgent(t, func(agent *acptest.Agent, method string, params json.RawMessage) any {
		if method == "session/prompt" {
			agent.Disconnect()
			return nil
		}
		return peerScript(agent, method, params)
	})
	err := RunACPAttempt(context.Background(), ACPWorkerOptions{
		Store: store, TaskID: "task-1", AttemptID: "attempt-1", Agent: "reviewer",
		Command: []string{"unused-test-command"}, Workspace: workspace, Brief: "Review this",
		bridgeStart: func(ctx context.Context, bridge *acpbridge.Bridge, _ []string, _ string) (string, error) {
			return bridge.Activate(ctx, peer.Path())
		},
	})
	if err == nil {
		t.Fatal("disconnected ACP transport produced a successful attempt")
	}
	task, readErr := store.Read("task-1")
	if readErr != nil {
		t.Fatal(readErr)
	}
	if task.Status != TaskInterventionRequired || len(task.Artifacts) != 0 {
		t.Fatalf("disconnect left status=%s artifacts=%d", task.Status, len(task.Artifacts))
	}
}

func TestAutomaticPermissionRequiresMatchingOnceOptionAndOmitsRawInput(t *testing.T) {
	store, _ := runningTask(t)
	opts := ACPWorkerOptions{
		Store: store, TaskID: "task-1", AttemptID: "attempt-1", Agent: "reviewer", Model: "m1",
		Policy: func(_ context.Context, capability, operation, scope string) (PermissionRule, error) {
			return PermissionRule{Capability: capability, Operation: operation, Scope: scope, Decision: "allow", Version: "v1", Mandate: "test-rule", ExpiresAt: time.Now().Add(time.Hour)}, nil
		},
	}
	request := acpbridge.Permission{
		RequestID: "acp-perm-1", ToolCallID: "call-1", ToolKind: "edit", Title: "write file",
		Input: map[string]any{"secret": "must not persist"},
		Options: []acpbridge.PermissionOption{
			{OptionID: "always", Kind: "allow_always"},
			{OptionID: "once", Kind: "allow_once"},
			{OptionID: "reject", Kind: "reject_once"},
		},
	}
	option, err := opts.handlePermission(context.Background(), request)
	if err != nil || option != "once" {
		t.Fatalf("automatic policy selected %q, %v; want exact allow-once option", option, err)
	}
	task, err := store.Read("task-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(task.Permissions) != 1 || task.Permissions[0].Disposition != "resolved" || task.Permissions[0].Source != "automatic" || task.Permissions[0].PolicyVersion != "v1" || task.Permissions[0].Operation != "write file" || task.Permissions[0].Mandate == "" || task.Permissions[0].MandateExpiresAt.IsZero() {
		t.Fatalf("automatic permission decision was not recorded: %+v", task.Permissions)
	}
	data, err := os.ReadFile(store.statePath("task-1"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "must not persist") {
		t.Fatal("raw permission input leaked into durable state")
	}
}

func TestAutomaticDenySelectsOnlyRejectOnce(t *testing.T) {
	store, _ := runningTask(t)
	opts := ACPWorkerOptions{
		Store: store, TaskID: "task-1", AttemptID: "attempt-1", Agent: "reviewer",
		Policy: func(_ context.Context, capability, operation, scope string) (PermissionRule, error) {
			return PermissionRule{Capability: capability, Operation: operation, Scope: scope, Decision: "deny", Version: "v1", Mandate: "test-rule", ExpiresAt: time.Now().Add(time.Hour)}, nil
		},
	}
	option, err := opts.handlePermission(context.Background(), acpbridge.Permission{
		RequestID: "acp-perm-2", ToolKind: "terminal", Options: []acpbridge.PermissionOption{
			{OptionID: "reject-always", Kind: "reject_always"},
			{OptionID: "reject-once", Kind: "reject_once"},
			{OptionID: "allow-once", Kind: "allow_once"},
		},
	})
	if err != nil || option != "reject-once" {
		t.Fatalf("automatic denial selected %q, %v; want the exact one-request refusal", option, err)
	}
	task, err := store.Read("task-1")
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != TaskRunning || len(task.Permissions) != 1 || task.Permissions[0].OptionID != "reject-once" || task.Permissions[0].Source != "automatic" {
		t.Fatalf("automatic denial changed task authority or was not recorded: %+v", task)
	}
}

func TestExpiredExactMandateEscalatesInsteadOfResolving(t *testing.T) {
	store, _ := runningTask(t)
	opts := ACPWorkerOptions{Store: store, TaskID: "task-1", AttemptID: "attempt-1", Agent: "reviewer",
		Policy: func(_ context.Context, capability, operation, scope string) (PermissionRule, error) {
			return PermissionRule{Capability: capability, Operation: operation, Scope: scope, Decision: "allow", Version: "v1", Mandate: "expired-rule", ExpiresAt: time.Now().Add(-time.Second)}, nil
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	option, err := opts.handlePermission(ctx, acpbridge.Permission{RequestID: "expired", ToolKind: "edit", Title: "write file", Options: []acpbridge.PermissionOption{{OptionID: "allow", Kind: "allow_once"}}})
	if option != "" || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired mandate resolved as %q, %v", option, err)
	}
	task, err := store.Read("task-1")
	if err != nil || len(task.Permissions) != 1 || task.Permissions[0].Disposition != string(TaskCancelled) || task.Permissions[0].Source == "automatic" {
		t.Fatalf("expired mandate was not retained for principal review: %+v, %v", task.Permissions, err)
	}
}

func TestPermissionDecisionRequiresExactCurrentAttemptAndOfferedOption(t *testing.T) {
	store, _ := runningTask(t)
	if err := store.RecordPermission("task-1", PermissionRecord{
		RequestID: "req-1", AttemptID: "attempt-1", Capability: "edit", Scope: "edit: file",
		Options: []PermissionChoice{{OptionID: "yes", Kind: "allow_once"}}, Disposition: "pending", PolicyVersion: "v1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ResolvePermission("task-1", "old-attempt", "req-1", "yes", "principal", "within mandate", "v1", ""); err == nil {
		t.Fatal("stale attempt resolved a request")
	}
	if err := store.ResolvePermission("task-1", "attempt-1", "req-1", "invented", "principal", "within mandate", "v1", ""); err == nil {
		t.Fatal("unoffered option resolved a request")
	}
	if err := store.ResolvePermission("task-1", "attempt-1", "req-1", "yes", "principal", "within mandate", "v1", ""); err != nil {
		t.Fatal(err)
	}
	task, err := store.Read("task-1")
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != TaskRunning || task.Permissions[0].OptionID != "yes" || task.Permissions[0].Source != "principal" {
		t.Fatalf("decision was not durably resolved: %+v", task)
	}
	if err := store.ResolvePermission("task-1", "attempt-1", "req-1", "yes", "principal", "duplicate", "v1", ""); err == nil {
		t.Fatal("late duplicate resolution changed an already resolved request")
	}
}

func TestPolicyChangeMarksPendingPermissionStaleWithoutApproval(t *testing.T) {
	store, _ := runningTask(t)
	if err := store.RecordPermission("task-1", PermissionRecord{
		RequestID: "req-2", AttemptID: "attempt-1", Capability: "edit", Scope: "edit: file",
		Options: []PermissionChoice{{OptionID: "yes", Kind: "allow_once"}}, Disposition: "pending", PolicyVersion: "v1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ResolvePermission("task-1", "attempt-1", "req-2", "yes", "principal", "within mandate", "v2", ""); err == nil {
		t.Fatal("answer under a changed policy was accepted")
	}
	if err := store.MarkPermissionStale("task-1", "attempt-1", "req-2", "v2"); err != nil {
		t.Fatal(err)
	}
	task, err := store.Read("task-1")
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != TaskInterventionRequired || task.Permissions[0].Disposition != "stale" || task.Permissions[0].OptionID != "" {
		t.Fatalf("policy change granted an approval or lost intervention: %+v", task)
	}
}
