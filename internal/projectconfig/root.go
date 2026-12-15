// Package projectconfig provides project-root discovery shared by SDT executables.
package projectconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/goccy/go-yaml"
)

// Filename is the project marker used by all SDT executables.
const Filename = ".sdt.yaml"

// ErrNotFound is returned when discovery reaches its boundary without a marker.
var ErrNotFound = errors.New("project configuration not found")

// ErrMalformed marks a project marker that cannot be decoded as YAML.
var ErrMalformed = errors.New("malformed project configuration")

// Load decodes the project's configuration file into a caller-owned domain type.
func Load(root string, target any) error {
	canonical, err := CanonicalRoot(root)
	if err != nil {
		return err
	}
	path := filepath.Join(canonical, Filename)
	data, err := os.ReadFile(path) //#nosec G304 -- project root is resolved by the caller
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(data, target); err != nil {
		return fmt.Errorf("%w %s: %w", ErrMalformed, path, err)
	}
	return nil
}

// CanonicalRoot returns an absolute, symlink-resolved directory path.
func CanonicalRoot(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("project root %s is not a directory", resolved)
	}
	return resolved, nil
}

// FindRoot returns the canonical nearest ancestor containing .sdt.yaml. A nested
// Git repository is a boundary: discovery never inherits a parent project's
// configuration across it.
func FindRoot(start string) (string, error) {
	if start == "" {
		var err error
		start, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	dir, err := CanonicalRoot(start)
	if err != nil {
		return "", err
	}
	for {
		info, statErr := os.Stat(filepath.Join(dir, Filename))
		if statErr == nil {
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("project configuration %s is not a regular file", filepath.Join(dir, Filename))
			}
			return dir, nil
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return "", statErr
		}
		if _, gitErr := os.Stat(filepath.Join(dir, ".git")); gitErr == nil {
			break
		} else if !errors.Is(gitErr, os.ErrNotExist) {
			return "", gitErr
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", ErrNotFound
}

// ResolveRoot requires an SDT project and validates that its configuration is
// readable YAML. Commands that need project scope use this before doing work;
// bootstrap and informational commands intentionally do not.
func ResolveRoot(start string) (string, error) {
	root, err := FindRoot(start)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", fmt.Errorf("no SDT project found: run `sdt init` or `sdt config init` first")
		}
		return "", err
	}
	var config map[string]any
	if err := Load(root, &config); err != nil {
		return "", fmt.Errorf("invalid SDT project configuration: %w", err)
	}
	return root, nil
}

// IsExempt reports whether a command path is an explicitly project-free
// bootstrap or informational command. Cobra handles help and completion before
// PersistentPreRun, while callers list their own bootstrap and metadata paths.
func IsExempt(command string, paths ...string) bool {
	for _, path := range paths {
		if command == path {
			return true
		}
	}
	return false
}
