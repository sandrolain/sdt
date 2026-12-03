//go:build unix

package delegation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/sandrolain/sdt/internal/agentcontract"
)

func TestTaskInvocationConformancePolicyAllowsAndRefusesActions(t *testing.T) {
	workspace := t.TempDir()
	for _, path := range []string{"review", "reports", "probes", "wiki/assigned", "wiki/other"} {
		if err := os.MkdirAll(filepath.Join(workspace, path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(workspace, "review/input.md"), []byte("reviewed input"), 0o600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("reviewed input"))
	revision := "sha256:" + hex.EncodeToString(digest[:])
	t.Run("review identity and revision", func(t *testing.T) {
		request := TaskInvocation{
			ContractID: "project-reviewer", Workspace: workspace, ReviewTarget: "review/input.md",
			MutationScope:  []string{"reports"},
			ReviewIdentity: &agentcontract.ReviewIdentity{AuthorModel: "provider/model-a", ReviewerModel: "provider/model-b", Revision: revision},
		}
		if err := request.AuthorizeAction(agentcontract.Action{Operation: agentcontract.OperationRead, Path: "review/input.md", Revision: revision}); err != nil {
			t.Fatalf("bound review read refused: %v", err)
		}
		if err := request.AuthorizeAction(agentcontract.Action{Operation: agentcontract.OperationRead, Path: "review/input.md", Revision: "changed"}); err == nil {
			t.Fatal("review of a changed revision was accepted")
		}
		if err := request.AuthorizeAction(agentcontract.Action{Operation: agentcontract.OperationUpdate, Path: "review/input.md", Revision: revision}); err == nil {
			t.Fatal("reviewer modification of the target was accepted")
		}
		filePolicy := request.fileAuthorizer()
		if err := filePolicy(context.Background(), "read", filepath.Join(workspace, "review/input.md"), revision); err != nil {
			t.Fatalf("ACP file callback refused exact reviewed revision: %v", err)
		}
		if err := filePolicy(context.Background(), "read", filepath.Join(workspace, "review/input.md"), "changed"); err == nil {
			t.Fatal("ACP file callback accepted a changed reviewed revision")
		}
		if err := filePolicy(context.Background(), "create", filepath.Join(workspace, "reports/review.md"), ""); err != nil {
			t.Fatalf("ACP file callback refused separate review report: %v", err)
		}
	})
	t.Run("tester isolation", func(t *testing.T) {
		request := TaskInvocation{ContractID: "project-tester-reviewer", Workspace: workspace, ProbeRoot: "probes", MutationScope: []string{"probes"}}
		if err := request.AuthorizeAction(agentcontract.Action{Operation: agentcontract.OperationCreate, Path: "probes/reproducer.txt"}); err != nil {
			t.Fatalf("isolated probe write refused: %v", err)
		}
		if err := request.AuthorizeAction(agentcontract.Action{Operation: agentcontract.OperationUpdate, Path: "wiki/assigned/expected.txt"}); err == nil {
			t.Fatal("tester write outside the probe root was accepted")
		}
	})
	t.Run("knowledge assignment", func(t *testing.T) {
		request := TaskInvocation{ContractID: "knowledge-manager", Workspace: workspace, MutationScope: []string{"wiki/assigned"}}
		if err := request.AuthorizeAction(agentcontract.Action{Operation: agentcontract.OperationUpdate, Path: "wiki/assigned/page.md"}); err != nil {
			t.Fatalf("assigned knowledge update refused: %v", err)
		}
		if err := request.AuthorizeAction(agentcontract.Action{Operation: agentcontract.OperationUpdate, Path: "wiki/other/page.md"}); err == nil {
			t.Fatal("out-of-scope knowledge update was accepted")
		}
	})
}
