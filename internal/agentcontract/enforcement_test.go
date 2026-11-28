package agentcontract

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAuthorizeReviewRequiresExactRevisionAndDistinctModels(t *testing.T) {
	workspace := t.TempDir()
	target := filepath.Join(workspace, "review.md")
	if err := os.WriteFile(target, []byte("review"), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := PolicyContext{
		ContractID: "project-reviewer", Workspace: workspace,
		ReviewTarget:   "review.md",
		ReviewIdentity: &ReviewIdentity{AuthorModel: "provider/model-a", ReviewerModel: "provider/model-b", Revision: "sha256:abc"},
		MutationScope:  []string{"reports"},
	}
	if err := Authorize(policy, Action{Operation: OperationRead, Path: "review.md", Revision: "sha256:abc"}); err != nil {
		t.Fatalf("exact independent review refused: %v", err)
	}
	if err := Authorize(policy, Action{Operation: OperationCreate, Path: "reports/review.md", Revision: "sha256:abc"}); err != nil {
		t.Fatalf("separate review report refused: %v", err)
	}
	for name, candidate := range map[string]struct {
		identity *ReviewIdentity
		revision string
	}{
		"missing identity": {nil, "sha256:abc"},
		"same model":       {&ReviewIdentity{AuthorModel: "provider/model-a", ReviewerModel: "provider/model-a", Revision: "sha256:abc"}, "sha256:abc"},
		"unknown reviewer": {&ReviewIdentity{AuthorModel: "provider/model-a", Revision: "sha256:abc"}, "sha256:abc"},
		"missing revision": {policy.ReviewIdentity, ""},
		"changed revision": {policy.ReviewIdentity, "sha256:other"},
	} {
		t.Run(name, func(t *testing.T) {
			candidatePolicy := policy
			candidatePolicy.ReviewIdentity = candidate.identity
			if err := Authorize(candidatePolicy, Action{Operation: OperationRead, Path: "review.md", Revision: candidate.revision}); err == nil {
				t.Fatal("invalid review identity or revision was accepted")
			}
		})
	}
	if err := Authorize(policy, Action{Operation: OperationUpdate, Path: "review.md", Revision: "sha256:abc"}); err == nil {
		t.Fatal("reviewer was allowed to modify the reviewed document")
	}
}

func TestAuthorizeTesterAndKnowledgeMutationScopes(t *testing.T) {
	workspace := t.TempDir()
	for _, path := range []string{"probes", "wiki/assigned", "wiki/other"} {
		if err := os.MkdirAll(filepath.Join(workspace, path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("tester probe scope", func(t *testing.T) {
		policy := PolicyContext{ContractID: "project-tester-reviewer", Workspace: workspace, ProbeRoot: "probes", MutationScope: []string{"probes"}}
		if err := Authorize(policy, Action{Operation: OperationCreate, Path: "probes/case.txt"}); err != nil {
			t.Fatalf("probe write refused: %v", err)
		}
		if err := Authorize(policy, Action{Operation: OperationUpdate, Path: "internal/official_test.go"}); err == nil {
			t.Fatal("tester write outside the probe root was accepted")
		}
	})
	t.Run("knowledge manager assignment", func(t *testing.T) {
		policy := PolicyContext{ContractID: "knowledge-manager", Workspace: workspace, MutationScope: []string{"wiki/assigned"}}
		if err := Authorize(policy, Action{Operation: OperationUpdate, Path: "wiki/assigned/page.md"}); err != nil {
			t.Fatalf("assigned knowledge update refused: %v", err)
		}
		if err := Authorize(policy, Action{Operation: OperationUpdate, Path: "wiki/other/page.md"}); err == nil {
			t.Fatal("unassigned knowledge update was accepted")
		}
		if err := Authorize(policy, Action{Operation: OperationDelete, Path: "wiki/assigned/page.md"}); err == nil {
			t.Fatal("knowledge deletion was accepted")
		}
	})
	t.Run("tutor needs separate learner-state authorization", func(t *testing.T) {
		policy := PolicyContext{ContractID: "knowledge-tutor", Workspace: workspace, MutationScope: []string{"learner-state"}}
		if err := Authorize(policy, Action{Operation: OperationUpdate, Path: "learner-state/progress.json"}); err == nil {
			t.Fatal("learner-state update without separate authorization was accepted")
		}
		policy.LearnerStateAuthorized = true
		if err := Authorize(policy, Action{Operation: OperationUpdate, Path: "learner-state/progress.json"}); err != nil {
			t.Fatalf("separately authorized learner-state update refused: %v", err)
		}
	})
}

func TestAuthorizeRejectsWorkspaceEscapeAndUnknownOperations(t *testing.T) {
	workspace := t.TempDir()
	outside := t.TempDir()
	policy := PolicyContext{ContractID: "project-developer", Workspace: workspace, MutationScope: []string{"."}}
	if err := Authorize(policy, Action{Operation: OperationRead, Path: filepath.Join(outside, "secret.txt")}); err == nil {
		t.Fatal("absolute path outside workspace was accepted")
	}
	if err := Authorize(policy, Action{Operation: OperationUpdate, Path: "../outside.txt"}); err == nil {
		t.Fatal("parent traversal outside workspace was accepted")
	}
	if err := Authorize(policy, Action{Operation: Operation("unknown"), Path: "file.txt"}); err == nil {
		t.Fatal("unknown operation was accepted")
	}
	link := filepath.Join(workspace, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink test unavailable: %v", err)
	}
	if err := Authorize(policy, Action{Operation: OperationRead, Path: "escape/secret.txt"}); err == nil {
		t.Fatal("symlink escape was accepted")
	}
}

func TestAuthorizeRejectsMissingContractAndUnassignedWrites(t *testing.T) {
	workspace := t.TempDir()
	if err := Authorize(PolicyContext{Workspace: workspace}, Action{Operation: OperationRead, Path: "file.txt"}); err == nil {
		t.Fatal("missing contract was accepted")
	}
	policy := PolicyContext{ContractID: "project-analyst", Workspace: workspace}
	if err := Authorize(policy, Action{Operation: OperationCreate, Path: "analysis.md"}); err == nil {
		t.Fatal("write without an assigned mutation scope was accepted")
	}
	if err := Authorize(policy, Action{Operation: OperationRead, Path: "file.txt"}); err != nil {
		t.Fatalf("workspace read refused: %v", err)
	}
}
