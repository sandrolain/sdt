//go:build unix

package agentcli

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sandrolain/sdt/internal/delegation"
)

func prepareTaskReferenceInputs(root string, references []string, target, authorModel string) (string, string, []string, error) {
	target, authorModel = strings.TrimSpace(target), strings.TrimSpace(authorModel)
	if (target == "") != (authorModel == "") {
		return "", "", nil, fmt.Errorf("--review-target and --author-model must be supplied together")
	}
	cleaned := make([]string, 0, len(references)+1)
	seen := make(map[string]struct{}, len(references)+1)
	for _, reference := range references {
		clean, err := cleanTaskReference(reference)
		if err != nil {
			return "", "", nil, err
		}
		if _, ok := seen[clean]; !ok {
			cleaned = append(cleaned, clean)
			seen[clean] = struct{}{}
		}
	}
	if target == "" {
		return "", "", cleaned, nil
	}
	clean, err := cleanTaskReference(target)
	if err != nil {
		return "", "", nil, fmt.Errorf("--review-target: %w", err)
	}
	if strings.ContainsAny(authorModel, "\r\n\x00") {
		return "", "", nil, fmt.Errorf("--author-model must be a single non-empty model identifier")
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", nil, fmt.Errorf("resolve project root: %w", err)
	}
	resolvedTarget, err := filepath.EvalSymlinks(filepath.Join(resolvedRoot, filepath.FromSlash(clean)))
	if err != nil || !pathWithinRoot(resolvedRoot, resolvedTarget) {
		return "", "", nil, fmt.Errorf("review target %q is not a readable project file", clean)
	}
	info, err := os.Stat(resolvedTarget)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", nil, fmt.Errorf("review target %q is not a readable regular file", clean)
	}
	if _, err := os.ReadFile(resolvedTarget); err != nil { // #nosec G304 -- the target is project-relative and symlink-confined
		return "", "", nil, fmt.Errorf("review target %q is not readable: %w", clean, err)
	}
	if _, ok := seen[clean]; !ok {
		cleaned = append(cleaned, clean)
	}
	return clean, authorModel, cleaned, nil
}

func cleanTaskReference(reference string) (string, error) {
	if filepath.IsAbs(reference) || strings.ContainsAny(reference, "\r\n\x00") {
		return "", fmt.Errorf("reference %q must be a project-relative file path", reference)
	}
	clean := filepath.Clean(reference)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("reference %q escapes the project", reference)
	}
	return filepath.ToSlash(clean), nil
}

func materializeTaskReferences(projectRoot, workspace string, references []string) ([]delegation.ReferenceSnapshot, error) {
	root, err := filepath.EvalSymlinks(projectRoot)
	if err != nil {
		return nil, err
	}
	workspaceRoot, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return nil, err
	}
	snapshots := make([]delegation.ReferenceSnapshot, 0, len(references))
	for _, reference := range references {
		clean, err := cleanTaskReference(reference)
		if err != nil {
			return nil, err
		}
		source, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(clean)))
		if err != nil {
			return nil, fmt.Errorf("resolve reference %q: %w", reference, err)
		}
		if !pathWithinRoot(root, source) {
			return nil, fmt.Errorf("reference %q escapes the project through a symlink", reference)
		}
		info, err := os.Stat(source)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("reference %q must be a regular file", reference)
		}
		content, err := os.ReadFile(source) // #nosec G304 -- source is project-relative and symlink-confined
		if err != nil {
			return nil, err
		}
		workspacePath := filepath.ToSlash(filepath.Join("context", "delegation-references", clean))
		target := filepath.Join(workspaceRoot, filepath.FromSlash(workspacePath))
		if err := writeTaskReference(target, content); err != nil {
			return nil, fmt.Errorf("copy stable reference %q: %w", reference, err)
		}
		digest := sha256.Sum256(content)
		snapshots = append(snapshots, delegation.ReferenceSnapshot{Source: clean, WorkspacePath: workspacePath, SHA256: hex.EncodeToString(digest[:])})
	}
	return snapshots, nil
}

func writeTaskReference(target string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(target), ".sdt-reference-*")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name) //nolint:errcheck // rename consumes the temporary file on success
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close() //nolint:errcheck
		return err
	}
	if _, err := io.Copy(file, strings.NewReader(string(content))); err != nil {
		_ = file.Close() //nolint:errcheck
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close() //nolint:errcheck
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(name, target)
}

func taskReviewEvidence(references []delegation.ReferenceSnapshot, target, authorModel string) *delegation.ReviewEvidence {
	for _, reference := range references {
		if reference.Source == target {
			return &delegation.ReviewEvidence{Target: target, WorkspacePath: reference.WorkspacePath, Revision: "sha256:" + reference.SHA256, AuthorModel: authorModel, AuthorModelSource: "caller-declared"}
		}
	}
	return nil
}
