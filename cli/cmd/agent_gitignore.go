package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

func resolveGitIgnoreMode(cmd *cobra.Command, yes bool) string {
	return resolveGitIgnoreModeWithWizard(cmd, newAgentInitWizard(cmd, yes))
}

func resolveGitIgnoreModeWithWizard(cmd *cobra.Command, wizard *agentInitWizard) string {
	raw := strings.ToLower(strings.TrimSpace(getStringFlag(cmd, "gitignore", false)))
	if raw != "" {
		switch raw {
		case gitIgnoreModeWork, gitIgnoreModeContext:
			return raw
		}
		exitWithError(cmd, fmt.Errorf("invalid --gitignore %q (want work or context)", raw))
	}
	if !wizard.interactive {
		return gitIgnoreModeWork
	}
	if wizard.boolean("Ignore the entire context/ directory?", false) {
		return gitIgnoreModeContext
	}
	return gitIgnoreModeWork
}

const gitIgnoreTmpEntry = "/context/tmp/"

const gitIgnoreSDTEntry = "/.sdt/"

// Retained for migration tests that ensure obsolete managed entries are removed.
const gitIgnoreTrashEntry = "/context/trash/"

// gitIgnoreDocsEntry keeps generated agent docs out of version control. The
// reference is regenerated per binary version, so it is never committed.

const gitIgnoreDocsEntry = "/context/sdtdocs/"

// gitIgnoreContextEntry ignores the entire context/ working directory,
// including plans, work logs, notes and instruction files.

const gitIgnoreContextEntry = "/context/"

// gitIgnoreWorkEntries is the default minimal context ignore scope.
var gitIgnoreWorkEntries = []string{gitIgnoreSDTEntry, gitIgnoreTmpEntry, gitIgnoreDocsEntry}

// gitIgnore block markers bound the sdt-managed .gitignore entries so later
// runs can update them in place and the block is distinguishable from
// hand-written entries.
const (
	gitIgnoreBlockStart = "# sdt:start"
	gitIgnoreBlockEnd   = "# sdt:end"
)

// gitIgnoreEntriesForMode maps an accepted scope to its exact managed entries.

func gitIgnoreEntriesForMode(mode string) []string {
	switch mode {
	case gitIgnoreModeContext:
		return []string{gitIgnoreSDTEntry, gitIgnoreContextEntry}
	default:
		return gitIgnoreWorkEntries
	}
}

// ensureGitIgnore ensures the .gitignore file located in the current working
// directory (the .sdt.yaml location) ignores the context working
// directories selected by mode (work or context). The file is
// maintained even outside a git repository and parent directories are never
// resolved. Entries live inside a `# sdt:start` / `# sdt:end` block: the block
// is appended when absent or replaced exactly when present, so changing scopes
// removes obsolete SDT-managed entries without touching user content outside it.

func ensureGitIgnore(mode string) *FileResult {
	entries := gitIgnoreEntriesForMode(mode)
	if len(entries) == 0 {
		return nil
	}
	path := filepath.Join(".", ".gitignore")
	res := &FileResult{Path: path}
	existing := ""
	if data, err := os.ReadFile(path); err == nil { //#nosec G304 -- user project directory derived from cwd
		existing = string(data)
	} else if !os.IsNotExist(err) {
		res.Status = statusError
		res.Reason = err.Error()
		return res
	}
	if !strings.Contains(existing, gitIgnoreBlockStart) && len(gitIgnoreMissingEntries(existing, entries)) == 0 {
		res.Status = statusSkipped
		res.Reason = "selected scope already present"
		return res
	}
	content, changed := replaceGitIgnoreBlock(existing, entries)
	if !changed {
		res.Status = statusSkipped
		res.Reason = "selected scope already present"
		return res
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil { //#nosec G306,G703 -- user project directory derived from cwd
		res.Status = statusError
		res.Reason = err.Error()
		return res
	}
	if existing == "" {
		res.Status = statusCreated
	} else {
		res.Status = statusUpdated
	}
	return res
}

func replaceGitIgnoreBlock(content string, entries []string) (string, bool) {
	block := gitIgnoreBlockStart + "\n" + strings.Join(entries, "\n") + "\n" + gitIgnoreBlockEnd
	start := strings.Index(content, gitIgnoreBlockStart)
	if start >= 0 {
		innerStart := start + len(gitIgnoreBlockStart)
		endRelative := strings.Index(content[innerStart:], gitIgnoreBlockEnd)
		if endRelative >= 0 {
			end := innerStart + endRelative + len(gitIgnoreBlockEnd)
			if content[start:end] == block {
				return content, false
			}
			return content[:start] + block + content[end:], true
		}
	}
	if start < 0 {
		entries = gitIgnoreMissingEntries(content, entries)
		if len(entries) == 0 {
			return content, false
		}
	}
	block = gitIgnoreBlockStart + "\n" + strings.Join(entries, "\n") + "\n" + gitIgnoreBlockEnd
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return content + block + "\n", true
}

// gitIgnoreMissingEntries returns the entries not already present as a line in
// content (tolerating a missing trailing slash), independent of the sdt block.

func gitIgnoreMissingEntries(content string, entries []string) []string {
	var missing []string
	for _, entry := range entries {
		if !gitIgnoreHasEntry(content, entry) {
			missing = append(missing, entry)
		}
	}
	return missing
}

// gitIgnoreHasEntry reports whether content already contains entry as a line,
// tolerating a missing trailing slash and surrounding whitespace.

func gitIgnoreHasEntry(content, entry string) bool {
	base := strings.TrimSuffix(entry, "/")
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == entry || line == base {
			return true
		}
	}
	return false
}

// agentMergeTarget ensures AGENTS.md carries the instructions block (refreshed
// with --force) plus the write-once project block (never touched once present),
// without destroying custom content. Returns the new content.
