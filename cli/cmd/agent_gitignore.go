package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sandrolain/sdt/internal/doc2md"
	"github.com/sandrolain/sdt/internal/templates"
	"github.com/spf13/cobra"
)

func resolveGitIgnoreMode(cmd *cobra.Command, yes bool) string {
	return resolveGitIgnoreModeWithWizard(cmd, newAgentInitWizard(cmd, yes))
}

func resolveGitIgnoreModeWithWizard(cmd *cobra.Command, wizard *agentInitWizard) string {
	mode, _ := resolveGitIgnoreSelection(cmd, wizard)
	return mode
}

func resolveGitIgnoreSelection(cmd *cobra.Command, wizard *agentInitWizard) (string, bool) {
	raw := strings.ToLower(strings.TrimSpace(getStringFlag(cmd, "gitignore", false)))
	if raw != "" {
		switch raw {
		case gitIgnoreModeWork, gitIgnoreModeContext:
			return raw, true
		}
		exitWithError(cmd, fmt.Errorf("invalid --gitignore %q (want work or context)", raw))
	}
	if !wizard.interactive {
		return gitIgnoreModeWork, false
	}
	value, selected := wizard.booleanSelection("Ignore the entire context/ directory?", false)
	if value {
		return gitIgnoreModeContext, selected
	}
	return gitIgnoreModeWork, selected
}

const gitIgnoreTmpEntry = "/context/.tmp/"

const gitIgnoreSDTEntry = "/.sdt/"

const gitIgnoreTrashEntry = "/context/.trash/"

// gitIgnoreDocsEntry keeps generated agent docs out of version control. The
// reference is regenerated per binary version, so it is never committed.

const gitIgnoreDocsEntry = "/context/sdtdocs/"

// gitIgnoreContextEntry ignores the entire context/ working directory,
// including plans, work logs, notes and instruction files.

const gitIgnoreContextEntry = "/context/"

// gitIgnoreWorkEntries are the stable work-scope entries. Generated paths are
// derived from the CLI's writers below so a new template cannot silently become
// an unignored runtime file.
var gitIgnoreWorkEntries = []string{gitIgnoreSDTEntry, gitIgnoreTmpEntry, gitIgnoreTrashEntry, gitIgnoreDocsEntry}

// gitIgnore block markers bound the sdt-managed .gitignore entries so later
// runs can update them in place and the block is distinguishable from
// hand-written entries.
const (
	gitIgnoreBlockStart = "# sdt:start"
	gitIgnoreBlockEnd   = "# sdt:end"
	gitIgnoreScopeMark  = "# sdt:scope="
)

// gitIgnoreEntriesForMode maps an accepted scope to its exact managed entries.

func gitIgnoreEntriesForMode(mode string, generated ...string) []string {
	entries := append([]string(nil), gitIgnoreWorkEntries...)
	switch mode {
	case gitIgnoreModeContext:
		entries = []string{gitIgnoreSDTEntry, gitIgnoreContextEntry}
		for _, path := range generated {
			if !strings.HasPrefix(path, "/context/") {
				entries = append(entries, path)
			}
		}
	default:
		entries = append(entries, generated...)
	}
	return uniqueIgnoreEntries(entries)
}

// ensureGitIgnore ensures the .gitignore file located in the current working
// directory (the .sdt.yaml location) ignores the context working
// directories selected by mode (work or context). The file is
// maintained even outside a git repository and parent directories are never
// resolved. Entries live inside a `# sdt:start` / `# sdt:end` block: the block
// is appended when absent or replaced exactly when present, so changing scopes
// removes obsolete SDT-managed entries without touching user content outside it.

func ensureGitIgnore(mode string) *FileResult {
	entries := gitIgnoreEntriesForMode(mode, generatedIgnorePaths()...)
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
	content, changed := replaceGitIgnoreBlock(existing, mode, entries)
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

// refreshManagedGitIgnore refreshes an existing SDT block after template-backed
// files are regenerated. It preserves the recorded scope and leaves projects
// without an SDT-managed block untouched.
func refreshManagedGitIgnore() *FileResult {
	data, err := os.ReadFile(".gitignore") //#nosec G304 -- project-local managed file
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return &FileResult{Path: ".gitignore", Status: statusError, Reason: err.Error()}
	}
	mode, managed := gitIgnoreScopeFromBlock(string(data))
	if !managed {
		return nil
	}
	return ensureGitIgnore(mode)
}

func gitIgnoreScopeFromBlock(content string) (string, bool) {
	start := strings.Index(content, gitIgnoreBlockStart)
	if start < 0 {
		return "", false
	}
	innerStart := start + len(gitIgnoreBlockStart)
	endRelative := strings.Index(content[innerStart:], gitIgnoreBlockEnd)
	if endRelative < 0 {
		return "", false
	}
	block := content[start : innerStart+endRelative]
	for _, line := range strings.Split(block, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), gitIgnoreScopeMark); ok {
			if value == gitIgnoreModeContext {
				return gitIgnoreModeContext, true
			}
			if value == gitIgnoreModeWork {
				return gitIgnoreModeWork, true
			}
		}
	}
	if gitIgnoreHasEntry(block, gitIgnoreContextEntry) {
		return gitIgnoreModeContext, true
	}
	return gitIgnoreModeWork, true
}

func replaceGitIgnoreBlock(content, mode string, entries []string) (string, bool) {
	block := gitIgnoreBlockStart + "\n" + gitIgnoreScopeMark + mode + "\n" + strings.Join(entries, "\n") + "\n" + gitIgnoreBlockEnd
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
	}
	block = gitIgnoreBlockStart + "\n" + gitIgnoreScopeMark + mode + "\n" + strings.Join(entries, "\n") + "\n" + gitIgnoreBlockEnd
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return content + block + "\n", true
}

// generatedIgnorePaths is the source-of-truth inventory of rebuildable files.
// Template registries provide the agent surfaces; fixed writers provide the
// corpus projections. The paths are exact so project-authored siblings remain
// trackable.
func generatedIgnorePaths() []string {
	paths := []string{
		sdtContextIndex,
		ctxIndexJSONPath,
		sdtEssentialsFile,
		ctxTodoProjectionPath,
		filepath.Join(sdtConvertedDir, doc2md.IndexMarkdownName),
		filepath.Join(sdtConvertedDir, doc2md.IndexJSONName),
	}
	profiles := agentProfileSlugs()
	for _, file := range instructionFilesFor(profiles, "", "") {
		paths = append(paths, filepath.Join(sdtInstrDir, file.name))
	}
	for _, file := range skillFilesFor(profiles) {
		paths = append(paths, filepath.Join(sdtSkillsDir, file.dir, file.name))
	}
	paths = append(paths, filepath.Join(sdtRolesDir, sdtRolesSharedFile))
	for _, role := range roleRegister {
		if templates.Exists("roles/core/" + role.Slug + ".md.tmpl") {
			paths = append(paths, filepath.Join(sdtRolesDir, role.Slug+sdtMarkdownExt))
		}
	}
	for i, path := range paths {
		paths[i] = "/" + filepath.ToSlash(filepath.Clean(path))
	}
	sort.Strings(paths)
	return uniqueIgnoreEntries(paths)
}

func uniqueIgnoreEntries(entries []string) []string {
	seen := make(map[string]struct{}, len(entries))
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if _, ok := seen[entry]; ok {
			continue
		}
		seen[entry] = struct{}{}
		out = append(out, entry)
	}
	return out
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
