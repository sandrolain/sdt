// Package dotenv parses the subset of dotenv syntax supported by SDT.
package dotenv

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// Entry is one parsed key-value pair, in source order.
type Entry struct {
	Key   string
	Value string
}

// Parse parses KEY=VALUE lines, optional export prefixes, comments and quoted values.
func Parse(content string) ([]Entry, error) {
	var entries []Entry
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		idx := strings.IndexByte(line, '=')
		if idx < 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		value := unquote(stripInlineComment(line[idx+1:]))
		if key != "" {
			entries = append(entries, Entry{Key: key, Value: value})
		}
	}
	return entries, scanner.Err()
}

// Read reads and parses a dotenv file.
func Read(path string) ([]Entry, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- caller selects the dotenv file.
	if err != nil {
		return nil, err
	}
	return Parse(string(data))
}

// FindNearest returns the first .env file from the working directory upward.
func FindNearest() (string, bool) {
	dir, err := os.Getwd()
	if err != nil {
		return "", false
	}
	for {
		path := filepath.Join(dir, ".env")
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func stripInlineComment(s string) string {
	inSingle, inDouble := false, false
	for i, c := range s {
		switch {
		case c == '\'' && !inDouble:
			inSingle = !inSingle
		case c == '"' && !inSingle:
			inDouble = !inDouble
		case c == '#' && !inSingle && !inDouble:
			return strings.TrimRight(s[:i], " \t")
		}
	}
	return s
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}
