//go:build unix

package agentcli

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
)

// CoordinatorScopeFromPlanSnapshot derives the first pending phase from an
// sdt-produced snapshot without reading the project corpus.
func CoordinatorScopeFromPlanSnapshot(snapshot agentconfig.PlanSnapshot, roles []string) (delegation.CoordinatorScope, error) {
	if err := agentconfig.ValidatePlanSnapshot(snapshot); err != nil {
		return delegation.CoordinatorScope{}, fmt.Errorf("validate coordinator plan snapshot: %w", err)
	}
	empty := delegation.CoordinatorScope{
		Plan: "none", Phase: "none", Revision: snapshot.Source.Revision,
		Items: map[string]delegation.CoordinatorWorkItem{},
	}
	if len(roles) == 0 {
		return empty, nil
	}
	phase := ""
	for _, item := range snapshot.Items {
		if item.Status == planSnapshotTodoStatus && strings.TrimSpace(item.Phase) != "" {
			phase = item.Phase
			break
		}
	}
	if phase == "" {
		return empty, nil
	}
	scope := delegation.CoordinatorScope{
		Plan: snapshot.Source.Plan, Phase: "Phase " + phase,
		Revision: snapshot.Source.Revision, Items: make(map[string]delegation.CoordinatorWorkItem),
	}
	for _, item := range snapshot.Items {
		if item.Status != planSnapshotTodoStatus || item.Phase != phase {
			continue
		}
		id := item.ChecklistID
		if _, exists := scope.Items[id]; exists {
			return delegation.CoordinatorScope{}, fmt.Errorf("coordinator plan snapshot repeats checklist id %q in phase %s", id, phase)
		}
		scope.Items[id] = delegation.CoordinatorWorkItem{
			ID: id, Brief: strings.TrimSpace(item.Text), Plan: snapshot.Source.Plan,
			Phase: scope.Phase, Roles: append([]string(nil), roles...),
		}
		if len(scope.Items) == 50 {
			break
		}
	}
	return scope, nil
}

// MaterializeCoordinatorSnapshot stores the complete verified snapshot below
// the coordinator state directory and makes its files and directories read-only.
func MaterializeCoordinatorSnapshot(stateRoot string, snapshot agentconfig.PlanSnapshot) (string, error) {
	if err := agentconfig.ValidatePlanSnapshot(snapshot); err != nil {
		return "", fmt.Errorf("validate coordinator plan snapshot: %w", err)
	}
	parent := filepath.Join(stateRoot, "coordinator-context")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", fmt.Errorf("create coordinator context directory: %w", err)
	}
	target := filepath.Join(parent, snapshot.Source.Revision)
	files := append(append([]agentconfig.PlanSnapshotFile(nil), snapshot.Files...), snapshot.GuidanceFiles...)
	if _, err := os.Lstat(target); err == nil {
		if err := verifyCoordinatorSnapshotDirectory(target, files); err != nil {
			return "", err
		}
		return target, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	temporary, err := os.MkdirTemp(parent, ".snapshot-")
	if err != nil {
		return "", fmt.Errorf("create coordinator snapshot staging directory: %w", err)
	}
	defer func() { _ = removeCoordinatorSnapshotStaging(temporary) }() //nolint:errcheck
	directories := map[string]struct{}{temporary: {}}
	for _, file := range files {
		path := filepath.Join(temporary, filepath.FromSlash(file.Path))
		directory := filepath.Dir(path)
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return "", err
		}
		for current := directory; current != temporary && strings.HasPrefix(current, temporary+string(filepath.Separator)); current = filepath.Dir(current) {
			directories[current] = struct{}{}
		}
		if err := os.WriteFile(path, file.Content, 0o400); err != nil {
			return "", fmt.Errorf("write coordinator snapshot file %s: %w", file.Path, err)
		}
	}
	dirs := make([]string, 0, len(directories))
	for directory := range directories {
		dirs = append(dirs, directory)
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, directory := range dirs {
		if err := os.Chmod(directory, 0o500); err != nil { // #nosec G302 -- coordinator context directories are intentionally read-only
			return "", err
		}
	}
	if err := os.Rename(temporary, target); err != nil {
		if _, statErr := os.Lstat(target); statErr == nil {
			if verifyErr := verifyCoordinatorSnapshotDirectory(target, files); verifyErr == nil {
				return target, nil
			}
		}
		return "", fmt.Errorf("activate coordinator snapshot: %w", err)
	}
	return target, nil
}

func verifyCoordinatorSnapshotDirectory(root string, expected []agentconfig.PlanSnapshotFile) error {
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() || rootInfo.Mode().Perm()&0o222 != 0 {
		return fmt.Errorf("coordinator snapshot root is unsafe or writable")
	}
	expectedByPath := make(map[string]agentconfig.PlanSnapshotFile, len(expected))
	for _, file := range expected {
		expectedByPath[file.Path] = file
	}
	seen := make(map[string]struct{}, len(expected))
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer rootFS.Close() //nolint:errcheck
	err = fs.WalkDir(rootFS.FS(), ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == "." {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("coordinator snapshot contains unsupported symlink %s", path)
		}
		info, err := rootFS.Lstat(path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if info.Mode().Perm()&0o222 != 0 {
				return fmt.Errorf("coordinator snapshot directory is writable")
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("coordinator snapshot contains non-regular file %s", path)
		}
		name := filepath.ToSlash(path)
		file, ok := expectedByPath[name]
		if !ok {
			return fmt.Errorf("coordinator snapshot contains unexpected file %s", name)
		}
		data, err := rootFS.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(data, file.Content) || info.Mode().Perm()&0o222 != 0 {
			return fmt.Errorf("coordinator snapshot file %s changed or is writable", name)
		}
		seen[name] = struct{}{}
		return nil
	})
	if err != nil {
		return fmt.Errorf("verify coordinator snapshot: %w", err)
	}
	if len(seen) != len(expectedByPath) {
		return fmt.Errorf("coordinator snapshot is incomplete")
	}
	return nil
}

func removeCoordinatorSnapshotStaging(root string) error {
	rootFS, err := os.OpenRoot(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	walkErr := fs.WalkDir(rootFS.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		mode := os.FileMode(0o600)
		if entry.IsDir() {
			mode = 0o700
		}
		return rootFS.Chmod(path, mode)
	})
	closeErr := rootFS.Close()
	if walkErr != nil {
		return walkErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.RemoveAll(root)
}
