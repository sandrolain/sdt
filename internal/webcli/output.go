package webcli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/text/unicode/norm"
)

const maxNameAttempts = 1000

// outputDirectory tracks the names one run has given to pages, so that no other
// output of the same run takes them.
type outputDirectory struct {
	path  string
	pages map[string]bool
}

func newOutputDirectory(path string) *outputDirectory {
	return &outputDirectory{path: path, pages: make(map[string]bool)}
}

// nameKey folds names that a case- or normalization-insensitive filesystem
// would treat as one file.
func nameKey(name string) string { return strings.ToLower(norm.NFC.String(name)) }

func numberedName(name string, attempt int) string {
	if attempt == 1 {
		return name
	}
	ext := filepath.Ext(name)
	return fmt.Sprintf("%s-%d%s", strings.TrimSuffix(name, ext), attempt, ext)
}

// reservePage returns a page name no earlier page of this run has taken.
func (d *outputDirectory) reservePage(name string) string {
	candidate := name
	for attempt := 2; d.pages[nameKey(candidate)]; attempt++ {
		candidate = numberedName(name, attempt)
	}
	d.pages[nameKey(candidate)] = true
	return candidate
}

// writeDocument stores a server-named document without replacing different
// content or following a symlink, and returns the path holding the body.
func (d *outputDirectory) writeDocument(name string, body []byte) (string, error) {
	if name == "" || name == "." || name == ".." {
		name = "download.bin"
	}
	for attempt := 1; attempt <= maxNameAttempts; attempt++ {
		candidate := numberedName(name, attempt)
		if d.pages[nameKey(candidate)] {
			continue
		}
		path := filepath.Join(d.path, candidate)
		err := createFile(path, body)
		if err == nil {
			return path, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		if holds(path, body) {
			return path, nil
		}
	}
	return "", fmt.Errorf("no free name for %q", name)
}

// createFile writes a new file; O_EXCL also refuses an existing symlink.
func createFile(path string, body []byte) error {
	// #nosec G304 -- a sanitized base name inside the user's output directory.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(body)
	return errors.Join(writeErr, file.Close())
}

// holds reports whether path is a regular file with exactly this content.
func holds(path string, body []byte) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(body)) {
		return false
	}
	// #nosec G304 -- a regular file inside the user's output directory.
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	existing, readErr := io.ReadAll(file)
	return errors.Join(readErr, file.Close()) == nil && bytes.Equal(existing, body)
}

// replaceFile refreshes a page. Renaming over the destination replaces a
// symlink itself instead of writing through it.
func replaceFile(path string, body []byte) (err error) {
	mode := fs.FileMode(0o600)
	if info, statErr := os.Lstat(path); statErr == nil && info.Mode().IsRegular() {
		mode = info.Mode().Perm()
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".sdtweb-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(temp.Name()))
		}
	}()
	_, writeErr := temp.Write(body)
	if err = errors.Join(writeErr, temp.Chmod(mode), temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}
