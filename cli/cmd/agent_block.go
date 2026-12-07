package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/templates"
)

func sectionBlock(name, body string) string {
	body = strings.TrimSpace(body)
	return fmt.Sprintf("<!-- sdt:begin:%s -->\n\n%s\n\n<!-- sdt:end:%s -->\n", name, body, name)
}

func sectionBeginMarker(name string) string {
	return "<!-- sdt:begin:" + name + " -->"
}

func sectionEndMarker(name string) string {
	return "<!-- sdt:end:" + name + " -->"
}

func sectionRegexp(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?s)` + regexp.QuoteMeta(sectionBeginMarker(name)) + `.*?` + regexp.QuoteMeta(sectionEndMarker(name)))
}

const statusReasonExists = "file already exists (use --force to overwrite)"

func hasSection(content, name string) bool {
	return sectionRegexp(name).MatchString(content)
}

// agentReplaceSection rebuilds content around the named section after a force
// refresh: the text before and after the markers is preserved (trimmed of stray
// blank lines) and the section is re-inserted separated by a single blank line.
// The output is deterministic and, for files whose only content is the section
// (optionally prefixed by frontmatter), equals agentRenderGenerated.

func agentReplaceSection(content, name, body string) string {
	m := sectionRegexp(name).FindStringIndex(content)
	if m == nil {
		return content
	}
	var b strings.Builder
	before := strings.TrimRight(content[:m[0]], "\n")
	if before != "" {
		b.WriteString(before + "\n\n")
	}
	b.WriteString(sectionBlock(name, body))
	if rest := strings.Trim(content[m[1]:], "\n"); rest != "" {
		b.WriteString("\n" + rest)
	}
	out := b.String()
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out
}

// agentMergeBlock ensures the named block exists in content. With force it is
// refreshed, otherwise left untouched when already present. Returns the new
// content and whether it changed.

func agentMergeBlock(content, name, body string, force bool) (string, bool) {
	if hasSection(content, name) {
		if force {
			return agentReplaceSection(content, name, body), true
		}
		return content, false
	}
	content = strings.TrimRight(content, "\n")
	if content != "" {
		content += "\n\n"
	}
	return content + sectionBlock(name, body), true
}

// agentAppendIfMissing appends the named block only when it is absent. Unlike
// agentMergeBlock it has no force semantics: once present, the block is never
// touched. Used for write-once sections owned by the user/agent.

func agentAppendIfMissing(content, name, body string) string {
	if hasSection(content, name) {
		return content
	}
	content = strings.TrimRight(content, "\n")
	if content != "" {
		content += "\n\n"
	}
	return content + sectionBlock(name, body)
}

// ── generated per-file markers ─────────────────────────────────────────────────

// agentGeneratedMarkerName returns the marker name for a generated file, scoped
// by its owning directory so files with the same name stay distinct.

func agentGeneratedMarkerName(dir, name string) string {
	return dir + "/" + strings.TrimSuffix(name, sdtMarkdownExt)
}

// generatedMarkerBeginRe matches a generated sdt:begin marker and captures its
// name (e.g. "instructions/analysis").
var generatedMarkerBeginRe = regexp.MustCompile(`<!-- sdt:begin:([^\s>]+) -->`)

// generatedMarkerName returns the name inside the first generated begin marker
// of content, and whether the file carries one at all.

func generatedMarkerName(content string) (string, bool) {
	m := generatedMarkerBeginRe.FindStringSubmatch(content)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// obsoleteGeneratedFiles returns the .md files in dir that carry a generated
// marker owned by scope whose target is no longer in the current generated set
// (current, the generated file names). Files without a generated marker are not
// detected here — they are the caller's explicit legacy list.

func obsoleteGeneratedFiles(dir, scope string, current []string) []string {
	currentMarkers := make(map[string]bool, len(current))
	for _, name := range current {
		currentMarkers[agentGeneratedMarkerName(scope, name)] = true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var stale []string
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != sdtMarkdownExt {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name())) //#nosec G304 -- generated dir, listed entry
		if err != nil {
			continue
		}
		marker, ok := generatedMarkerName(string(data))
		if !ok || currentMarkers[marker] || !strings.HasPrefix(marker, scope+"/") {
			continue
		}
		stale = append(stale, e.Name())
	}
	return stale
}

// agentRenderGenerated renders the on-disk form of a generated file from its
// template body: the leading frontmatter block stays at the first line (the
// context tools parse it from there) and the document body is wrapped in an
// sdt:begin/end marker. The output is deterministic so the drift guard can
// compare it byte-for-byte to the committed file.

func agentRenderGenerated(name, templateBody string) string {
	fm, body := contextwiki.SplitFrontmatter(templateBody)
	body = strings.TrimSpace(body)
	if fm = strings.TrimRight(fm, "\n"); fm != "" {
		return fm + "\n\n" + sectionBlock(name, body)
	}
	return sectionBlock(name, body)
}

// adoptGeneratedFrontmatter prepends the template's frontmatter to a generated
// file that carries none, so a file created before the template gained
// frontmatter adopts it on a --force refresh. An existing frontmatter block is
// never rewritten: a user edit to the generated header survives.

func adoptGeneratedFrontmatter(content, templateBody string) string {
	if strings.HasPrefix(content, "---\n") {
		return content
	}
	fm, _ := contextwiki.SplitFrontmatter(templateBody)
	if fm = strings.TrimRight(fm, "\n"); fm == "" {
		return content
	}
	return fm + "\n\n" + content
}

// agentWriteGeneratedFile creates or refreshes a single generated file whose
// body comes from a template. Without --force an existing file is skipped
// (write-once semantics). With --force a file that already carries the marker
// is refreshed in place — content outside the markers survives; a legacy file
// without the marker has no merge boundary, so it is rewritten wholesale.

func agentWriteGeneratedFile(path, name, templateBody string, force bool) FileResult {
	return agentWriteGeneratedFileWithFrontmatterPolicy(path, name, templateBody, force, true)
}

// agentWriteGeneratedFileExact owns every byte of the generated file. Use it
// for surfaces whose frontmatter is static template metadata rather than
// project state or user-authored metadata.
func agentWriteGeneratedFileExact(path, name, templateBody string, force bool) FileResult {
	return agentWriteGeneratedFileWithFrontmatterPolicy(path, name, templateBody, force, false)
}

func agentWriteGeneratedFileWithFrontmatterPolicy(path, name, templateBody string, force, preserveExistingFrontmatter bool) FileResult {
	res := FileResult{Path: path}
	data, err := os.ReadFile(path) //#nosec G304 -- fixed generated dir, user-chosen output
	if err != nil && !os.IsNotExist(err) {
		res.Status = statusError
		res.Reason = err.Error()
		return res
	}
	exists := err == nil
	if exists && !force {
		res.Status = statusSkipped
		res.Reason = statusReasonExists
		return res
	}
	content := string(data)
	if exists && force && preserveExistingFrontmatter && hasSection(content, name) {
		_, secBody := contextwiki.SplitFrontmatter(templateBody)
		content = agentReplaceSection(content, name, strings.TrimSpace(secBody))
		content = adoptGeneratedFrontmatter(content, templateBody)
	} else {
		content = agentRenderGenerated(name, templateBody)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil { //#nosec G301
		res.Status = statusError
		res.Reason = err.Error()
		return res
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil { //#nosec G703 G306 -- user-chosen output
		res.Status = statusError
		res.Reason = err.Error()
		return res
	}
	if exists {
		res.Status = statusUpdated
	} else {
		res.Status = statusCreated
	}
	return res
}

// agentArchiveGenerated moves an obsolete generated file to
// context/trash/<base>-DEPRECATED-<stamp>.md with a loud header,
// preserving history. It reports skipped when the file is already gone or
// already deprecated, and error when either the write or the removal fails.

func agentArchiveGenerated(dir, name, reason string) FileResult {
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return FileResult{Path: path, Status: statusSkipped, Reason: "file does not exist"}
	}
	base := strings.TrimSuffix(name, filepath.Ext(name))
	stamp := time.Now().Format("20060102-150405")
	dst := filepath.Join(sdtTrashDir, base+"-DEPRECATED-"+stamp+sdtMarkdownExt)
	if _, err := os.Stat(dst); err == nil {
		return FileResult{Path: path, Status: statusSkipped, Reason: "already deprecated"}
	}
	data, err := os.ReadFile(path) //#nosec G304 -- fixed generated dir, user-chosen output
	if err != nil {
		return FileResult{Path: path, Status: statusError, Reason: err.Error()}
	}
	header := fmt.Sprintf("# DEPRECATED — no longer generated\n\n*sdt agent init --force* moved this obsolete file to `%s` on %s: it no longer belongs to the generated set (%s). Run `sdt context clean --trash` when its history stops mattering.\n\n---\n\n",
		sdtTrashDir, time.Now().Format(time.RFC3339), reason)
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil { //#nosec G301
		return FileResult{Path: path, Status: statusError, Reason: err.Error()}
	}
	if err := os.WriteFile(dst, []byte(header+string(data)), 0o644); err != nil { //#nosec G703 G306 -- user-chosen output
		return FileResult{Path: path, Status: statusError, Reason: err.Error()}
	}
	if err := os.Remove(path); err != nil {
		return FileResult{Path: path, Status: statusError, Reason: err.Error()}
	}
	return FileResult{Path: path, Status: statusArchived, Reason: "moved to " + dst}
}

// ── target file helpers ────────────────────────────────────────────────────────

func agentMergeTarget(target, project, group string, profiles []string, force, wantProject bool) (FileResult, string) {
	res := FileResult{Path: target}
	content := ""
	if _, err := os.Stat(target); err == nil {
		data, rerr := os.ReadFile(target) //#nosec G304 -- user-chosen target file
		if rerr != nil {
			res.Status = statusError
			res.Reason = rerr.Error()
			return res, content
		}
		content = string(data)
	}

	// Instructions block: refreshed with --force, else preserved.
	instrContent, instrChanged := agentMergeBlock(content, agentSectionNameInstructions, agentBlockInstructionsFor(project, group, profiles), force)

	// Project block: write-once, created only when absent and requested, never
	// by --force. Declining never removes an already-present block.
	projectContent := instrContent
	projectAdded := false
	if wantProject {
		beforeProject := projectContent
		projectContent = agentAppendIfMissing(projectContent, agentSectionNameProject, agentBlockProject(project, group))
		projectAdded = projectContent != beforeProject
	}

	if !instrChanged && !projectAdded {
		res.Status = statusSkipped
		res.Reason = "AGENTS.md already up to date"
	} else if strings.TrimSpace(content) == "" {
		res.Status = statusCreated
	} else {
		res.Status = statusUpdated
	}
	return res, projectContent
}

// agentBlockInstructions renders the always-loaded block with every profile
// selected: it is the full catalogue, used by the distribution gates and the
// golden fixture. `agent init` renders the project's actual selection.
func agentBlockInstructions(project, group string) string {
	return agentBlockInstructionsFor(project, group, nil)
}

// agentBlockInstructionsFor renders the block for a selection: the on-action
// table advertises only the modules the project actually has.
func agentBlockInstructionsFor(project, group string, profiles []string) string {
	data := struct {
		Project  string
		Group    string
		Toolbox  string
		Profiles map[string]bool
	}{Project: project, Group: group, Toolbox: templates.ToolboxMarkdown(), Profiles: selectedProfiles(profiles)}
	if len(profiles) == 0 {
		for _, p := range agentProfileRegister {
			data.Profiles[p.Slug] = true
		}
	}
	return collapseTableBlankLines(templates.Must("agents/instructions.md.tmpl", data, nil))
}

// collapseTableBlankLines removes the empty line a false profile conditional
// leaves between two rows of the on-action table. A blank line inside a markdown
// table ends it, so a project that selects a few profiles would otherwise read
// three tables instead of one. Only a blank line whose neighbours are both rows
// is dropped: prose keeps its spacing.
func collapseTableBlankLines(block string) string {
	lines := strings.Split(block, "\n")
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			previousIsRow := len(out) > 0 && strings.HasPrefix(strings.TrimSpace(out[len(out)-1]), "|")
			next := i + 1
			for next < len(lines) && strings.TrimSpace(lines[next]) == "" {
				next++
			}
			if previousIsRow && next < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[next]), "|") {
				continue
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// agentBlockProject returns the write-once, single generic template placed in
// the `<!-- sdt:begin:project -->` block. The user or agent fills in the
// sections over time; the template does not vary by project type.

func agentBlockProject(project, group string) string {
	_ = project
	_ = group
	return templates.Must("agents/project.md.tmpl", nil, nil)
}

// ── registration ───────────────────────────────────────────────────────────────
