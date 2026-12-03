//go:build unix

package delegation

import (
	"context"
	"fmt"
	"strings"

	"github.com/sandrolain/sdt/internal/acpbridge"
	"github.com/sandrolain/sdt/internal/agentcontract"
)

const projectReviewerContractID = "project-reviewer"

// TaskInvocation is the protocol-neutral input passed from the task lifecycle
// to an adapter. Optional review and mutation metadata are empty unless a caller
// has evidence-bound values. Receiving a permission intent is not proof that a
// host enforces it.
type TaskInvocation struct {
	Store                  *Store
	Notifier               *Notifier
	TaskID                 string
	AttemptID              string
	ContractID             string
	Role                   string
	Agent                  string
	Model                  string
	RequiredCapabilities   []string
	ToolPermissions        []string
	MutationScope          []string
	ProbeRoot              string
	ReviewTarget           string
	ReviewIdentity         *agentcontract.ReviewIdentity
	OnModelAccepted        func(string) error
	LearnerStateAuthorized bool
	AvailabilityGroup      string
	Cooldown               string
	Command                []string
	Workspace              string
	Brief                  string
	Policy                 PermissionPolicy
	Trace                  bool
}

// AuthorizeAction exposes the same vendor-neutral conformance check to each
// protocol adapter before it performs a structured file action. An ACP prompt
// with no path cannot pass this check by guessing from its display title.
func (request TaskInvocation) AuthorizeAction(action agentcontract.Action) error {
	return agentcontract.Authorize(agentcontract.PolicyContext{
		ContractID: request.ContractID, Workspace: request.Workspace,
		MutationScope: request.MutationScope, ProbeRoot: request.ProbeRoot,
		ReviewTarget: request.ReviewTarget, ReviewIdentity: request.ReviewIdentity,
		LearnerStateAuthorized: request.LearnerStateAuthorized,
	}, action)
}

func (request TaskInvocation) fileAuthorizer() func(context.Context, string, string, string) error {
	if request.ContractID == "" {
		return nil
	}
	return func(_ context.Context, operation, path, revision string) error {
		if operation == string(agentcontract.OperationRead) && request.ContractID == projectReviewerContractID && request.ReviewIdentity != nil {
			// ACP reports the client's SHA-256 as bare hex; the portable review
			// contract stores the algorithm-qualified revision.
			if revision != "" && !strings.HasPrefix(revision, "sha256:") {
				revision = "sha256:" + revision
			}
		}
		if (operation == string(agentcontract.OperationCreate) || operation == string(agentcontract.OperationUpdate)) && request.ContractID == projectReviewerContractID && request.ReviewIdentity != nil {
			revision = request.ReviewIdentity.Revision
		}
		return request.AuthorizeAction(agentcontract.Action{Operation: agentcontract.Operation(operation), Path: path, Revision: revision})
	}
}

type TaskAdapter interface {
	Name() string
	Run(context.Context, TaskInvocation) error
}

const ACPAdapterName = "acp"

type ACPTaskAdapter struct {
	BridgeStart func(context.Context, *acpbridge.Bridge, []string, string) (string, error)
}

func (ACPTaskAdapter) Name() string { return ACPAdapterName }

func (a ACPTaskAdapter) Run(ctx context.Context, request TaskInvocation) error {
	if request.Store == nil || request.TaskID == "" || request.AttemptID == "" || request.Agent == "" || request.Model == "" || request.Workspace == "" || len(request.Command) == 0 {
		return fmt.Errorf("ACP adapter requires store, task, attempt, agent, model, workspace, and command")
	}
	return RunACPAttempt(ctx, ACPWorkerOptions{
		Store: request.Store, Notifier: request.Notifier, TaskID: request.TaskID, AttemptID: request.AttemptID,
		Agent: request.Agent, Model: request.Model, AvailabilityGroup: request.AvailabilityGroup,
		Cooldown: request.Cooldown, Command: request.Command, Workspace: request.Workspace,
		Brief: request.Brief, Policy: request.Policy, FileAuthorizer: request.fileAuthorizer(), Trace: request.Trace,
		OnModelAccepted: request.OnModelAccepted,
		bridgeStart:     a.BridgeStart,
	})
}
