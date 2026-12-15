// Package filesystem provides shared, project-neutral filesystem operations
// used by the SDT and sdtx command surfaces.
package filesystem

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Read reads the exact bytes at path.
func Read(path string) ([]byte, error) { // #nosec G304 -- the caller explicitly supplies the file path
	return os.ReadFile(path)
}

// Write writes or appends bytes to one explicit file. A guard may refuse the
// resolved path before any bytes are changed.
func Write(path string, data []byte, overwrite, appendMode bool, guard func(string) error) error {
	info, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil && info.IsDir() {
		return fmt.Errorf("%s is a directory: expected a file", path)
	}
	if guard != nil {
		if err := guard(path); err != nil {
			return err
		}
	}
	if appendMode {
		if os.IsNotExist(err) {
			return os.WriteFile(path, data, 0o644) // #nosec G306 -- new append files match sdt write mode
		}
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600) // #nosec G304 -- the caller explicitly supplies the file path
		if err != nil {
			return err
		}
		if _, writeErr := file.Write(data); writeErr != nil {
			if closeErr := file.Close(); closeErr != nil {
				return fmt.Errorf("%w (close append target: %v)", writeErr, closeErr)
			}
			return writeErr
		}
		return file.Close()
	}
	if err == nil && !overwrite {
		return fmt.Errorf("file %q already exist", path)
	}
	return os.WriteFile(path, data, 0o600)
}

// WriteAtomic replaces path through a same-directory temporary file, retaining
// the caller's mode and leaving the original intact when a write fails.
func WriteAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".sdt-edit-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }() //nolint:errcheck // cleanup after rename or failure
	if _, err := tmp.Write(data); err != nil {
		if closeErr := tmp.Close(); closeErr != nil {
			return fmt.Errorf("%w (close temporary file: %v)", err, closeErr)
		}
		return err
	}
	if err := tmp.Sync(); err != nil {
		if closeErr := tmp.Close(); closeErr != nil {
			return fmt.Errorf("%w (close temporary file: %v)", err, closeErr)
		}
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// SelectLines returns the selected lines and their first 1-based line number.
// It supports a:b inclusive ranges and -N: tail selections.
func SelectLines(content, spec string) ([]string, int, error) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if strings.HasSuffix(content, "\n") {
		lines = lines[:len(lines)-1]
	}
	if content == "" {
		lines = nil
	}
	if spec == "" {
		return lines, 1, nil
	}
	if strings.HasPrefix(spec, "-") && strings.HasSuffix(spec, ":") {
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(spec, "-"), ":"))
		if err != nil || n < 1 {
			return nil, 0, fmt.Errorf("invalid --lines range %q", spec)
		}
		if n > len(lines) {
			n = len(lines)
		}
		start := len(lines) - n
		return lines[start:], start + 1, nil
	}
	from, to, err := ParseLineRange(spec)
	if err != nil {
		return nil, 0, err
	}
	if from > len(lines) {
		return nil, 0, fmt.Errorf("--lines range %q starts past the last line (%d)", spec, len(lines))
	}
	if to > len(lines) {
		to = len(lines)
	}
	return lines[from-1 : to], from, nil
}

// ParseLineRange parses a 1-based inclusive range.
func ParseLineRange(spec string) (int, int, error) {
	parts := strings.SplitN(spec, ":", 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("--lines expects <from>:<to>, got %q", spec)
	}
	from, err1 := strconv.Atoi(parts[0])
	to, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || from < 1 || to < 1 {
		return 0, 0, fmt.Errorf("invalid --lines range %q", spec)
	}
	if from > to {
		return 0, 0, fmt.Errorf("--lines range %q is inverted: %d > %d", spec, from, to)
	}
	return from, to, nil
}

// NumberLines prefixes each line with its 1-based source line number.
func NumberLines(lines []string, start int) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = fmt.Sprintf("%d: %s", start+i, line)
	}
	return out
}

// ReplaceLiteral applies the same guarded literal operation used by the SDT
// and sdtx edit commands. An empty old value is always rejected.
func ReplaceLiteral(content, oldText, newText string, all bool) (updated string, occurrences, replaces int, err error) {
	if oldText == "" {
		return content, 0, 0, fmt.Errorf("--old is empty: an empty literal matches everywhere, so there is no safe replacement to make")
	}
	occurrences = strings.Count(content, oldText)
	if occurrences == 0 {
		return content, 0, 0, fmt.Errorf("the literal does not occur")
	}
	if occurrences > 1 && !all {
		return content, occurrences, 0, fmt.Errorf("the literal occurs %d times: make it unique, or pass --all to replace every occurrence", occurrences)
	}
	replaces = 1
	if all {
		replaces = occurrences
	}
	return strings.Replace(content, oldText, newText, replaces), occurrences, replaces, nil
}
