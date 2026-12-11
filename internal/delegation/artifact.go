package delegation

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ReadArtifact confines reads, including symlinks, to the private delegation root.
func (s *Store) ReadArtifact(id, name string) ([]byte, error) {
	if !safeID.MatchString(id) || !filepath.IsLocal(name) || filepath.Base(name) != name {
		return nil, fmt.Errorf("invalid task artifact")
	}
	path := filepath.Join("tasks", id, "artifacts", name)
	if task, err := s.Read(id); err == nil {
		for _, artifact := range task.Artifacts {
			if artifact.Name != name {
				continue
			}
			path, err = taskArtifactPath(s.root, id, artifact.Path)
			if err != nil {
				return nil, err
			}
			break
		}
	}
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck // Preserve the read error.
	return root.ReadFile(path)
}

func taskArtifactPath(root, id, path string) (string, error) {
	if filepath.IsAbs(path) {
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return "", fmt.Errorf("resolve task artifact path: %w", err)
		}
		path = relative
	} else {
		path = filepath.Clean(path)
		switch {
		case strings.HasPrefix(path, "artifacts"+string(filepath.Separator)):
			path = filepath.Join("tasks", id, path)
		case filepath.Base(path) == path:
			path = filepath.Join("tasks", id, "artifacts", path)
		default:
			return "", fmt.Errorf("task artifact path must stay under its artifact directory")
		}
	}
	artifactRoot := filepath.Join("tasks", id, "artifacts")
	relative, err := filepath.Rel(artifactRoot, path)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || !filepath.IsLocal(relative) {
		return "", fmt.Errorf("task artifact path must stay under its artifact directory")
	}
	return filepath.Join(artifactRoot, relative), nil
}
