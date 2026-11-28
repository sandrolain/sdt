package agentcontract

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Operation string

const (
	OperationRead    Operation = "read"
	OperationCreate  Operation = "create"
	OperationUpdate  Operation = "update"
	OperationDelete  Operation = "delete"
	OperationCommit  Operation = "commit"
	OperationPublish Operation = "publish"
	OperationSpend   Operation = "spend"
)

// Action is a structured request from a protocol adapter. ACP permission titles
// do not carry a trustworthy path, so the ACP adapter must not invent one.
type Action struct {
	Operation Operation
	Path      string
	Revision  string
}

// PolicyContext binds an action to the explicit task boundary. MutationScope
// entries are project-relative paths assigned to this invocation. ProbeRoot is
// required for tester writes; ReviewTarget prevents a reviewer from changing the
// document whose revision it is assessing.
type PolicyContext struct {
	ContractID             string
	Workspace              string
	MutationScope          []string
	ProbeRoot              string
	ReviewTarget           string
	ReviewIdentity         *ReviewIdentity
	LearnerStateAuthorized bool
}

// Authorize applies the vendor-neutral contract to one structured action. It
// fails closed when a required path, assignment, or review identity is absent.
// This is a protocol-adapter policy check, not an OS sandbox: tools launched
// outside the adapter can bypass it unless the host also confines the process.
func Authorize(policy PolicyContext, action Action) error {
	contract, err := Lookup(policy.ContractID)
	if err != nil {
		return err
	}
	workspace, err := canonicalExisting(policy.Workspace)
	if err != nil {
		return fmt.Errorf("authorization workspace is unavailable: %w", err)
	}
	if action.Path == "" {
		return fmt.Errorf("authorization action path is required")
	}
	actionPath, err := pathWithin(workspace, action.Path)
	if err != nil {
		return fmt.Errorf("action path is outside the task workspace: %w", err)
	}

	switch action.Operation {
	case OperationRead:
		return authorizeRead(contract.ID, policy, workspace, actionPath, action.Revision)
	case OperationCreate, OperationUpdate:
		return authorizeWrite(contract.ID, policy, workspace, actionPath, action.Revision)
	case OperationDelete, OperationCommit, OperationPublish, OperationSpend:
		return fmt.Errorf("operation %q requires separate principal authorization", action.Operation)
	default:
		return fmt.Errorf("unknown authorization operation %q", action.Operation)
	}
}

func authorizeRead(contractID string, policy PolicyContext, workspace, actionPath, revision string) error {
	if contractID != contractProjectReviewer {
		return nil
	}
	if policy.ReviewIdentity == nil || !ReviewAvailable(*policy.ReviewIdentity) || policy.ReviewTarget == "" {
		return fmt.Errorf("review requires a target and distinct resolved author and reviewer models")
	}
	target, err := pathWithin(workspace, policy.ReviewTarget)
	if err != nil {
		return fmt.Errorf("review target is outside the task workspace: %w", err)
	}
	if actionPath == target && (revision == "" || revision != policy.ReviewIdentity.Revision) {
		return fmt.Errorf("review requires the exact target revision")
	}
	return nil
}

func authorizeWrite(contractID string, policy PolicyContext, workspace, actionPath, revision string) error {
	if contractID == contractProjectReviewer {
		if err := authorizeReviewWrite(policy, workspace, actionPath, revision); err != nil {
			return err
		}
	}
	if contractID == "project-tester-reviewer" {
		if err := authorizeTesterWrite(policy, workspace, actionPath); err != nil {
			return err
		}
	}
	if contractID == "knowledge-tutor" && !policy.LearnerStateAuthorized {
		return fmt.Errorf("learner-state mutation requires separate authorization")
	}
	if !inMutationScope(workspace, actionPath, policy.MutationScope) {
		return fmt.Errorf("action path is outside the assigned mutation scope")
	}
	return nil
}

func authorizeReviewWrite(policy PolicyContext, workspace, actionPath, revision string) error {
	if err := validateReview(policy, revision); err != nil {
		return err
	}
	if policy.ReviewTarget == "" {
		return fmt.Errorf("review target is required")
	}
	target, err := pathWithin(workspace, policy.ReviewTarget)
	if err != nil {
		return fmt.Errorf("review target is outside the task workspace: %w", err)
	}
	if sameOrWithin(target, actionPath) || sameOrWithin(actionPath, target) {
		return fmt.Errorf("reviewer cannot modify the reviewed document")
	}
	return nil
}

func authorizeTesterWrite(policy PolicyContext, workspace, actionPath string) error {
	if policy.ProbeRoot == "" {
		return fmt.Errorf("tester writes require an isolated probe root")
	}
	probeRoot, err := pathWithin(workspace, policy.ProbeRoot)
	if err != nil {
		return fmt.Errorf("tester probe root is outside the task workspace: %w", err)
	}
	if !sameOrWithin(probeRoot, actionPath) {
		return fmt.Errorf("tester writes are limited to the isolated probe root")
	}
	return nil
}

func validateReview(policy PolicyContext, revision string) error {
	if policy.ReviewIdentity == nil || !ReviewAvailable(*policy.ReviewIdentity) || revision == "" || revision != policy.ReviewIdentity.Revision {
		return fmt.Errorf("review requires the exact revision and distinct resolved author and reviewer models")
	}
	return nil
}

func inMutationScope(workspace, target string, scopes []string) bool {
	for _, scope := range scopes {
		resolved, err := pathWithin(workspace, scope)
		if err == nil && sameOrWithin(resolved, target) {
			return true
		}
	}
	return false
}

func pathWithin(root, path string) (string, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	resolved, err := canonicalPossiblyMissing(path)
	if err != nil {
		return "", err
	}
	if !sameOrWithin(root, resolved) {
		return "", fmt.Errorf("%q escapes %q", path, root)
	}
	return resolved, nil
}

func sameOrWithin(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	return err == nil && (rel == "." || (rel != ".." && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}

func canonicalExisting(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(filepath.Clean(absolute))
}

// canonicalPossiblyMissing resolves every existing ancestor before restoring
// nonexistent path components. This catches a symlinked parent escaping the
// workspace even when the final file has not been created yet.
func canonicalPossiblyMissing(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	current := filepath.Clean(absolute)
	var tail []string
	for {
		_, err := os.Lstat(current)
		if err == nil {
			resolved, err := filepath.EvalSymlinks(current)
			if err != nil {
				return "", err
			}
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", fmt.Errorf("no existing ancestor for %q", path)
		}
		tail = append(tail, filepath.Base(current))
		current = parent
	}
}
