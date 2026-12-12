package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/contextpaths"
	"github.com/spf13/cobra"
)

var contextPlanCmd = &cobra.Command{
	Use:   "plan",
	Short: "Export a frozen plan revision for agent task import",
	Args:  cobra.NoArgs,
	RunE:  func(cmd *cobra.Command, args []string) error { return cmd.Help() },
}

var contextPlanExportCmd = &cobra.Command{
	Use:   "export <plan>",
	Short: "Export a versioned plan snapshot as JSON",
	Long: `Export the selected plan, its linked task files, and project agent context as one versioned JSON snapshot.
The context includes AGENTS.md, context instructions, role profiles, SDT command references, and all project skills and their resources. File contents and SHA-256 digests are bound to the source revision so imported task worktrees can use the exact approved guidance.
The snapshot refuses symlinked guidance paths and is limited to 64 MiB of file contents.`,
	Args: cobra.ExactArgs(1),
	RunE: runContextPlanExport,
}

func runContextPlanExport(cmd *cobra.Command, args []string) error {
	cfg, root, err := findProjectConfigAt()
	if err != nil {
		return err
	}
	if cfg == nil || cfg.Project == "" || cfg.Group == "" {
		return fmt.Errorf("plan export requires project and group in .sdt.yaml")
	}
	snapshot, err := buildPlanSnapshot(root, cfg.Project, cfg.Group, args[0])
	if err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	outputString(cmd, string(encoded)+"\n")
	return nil
}

func buildPlanSnapshot(root, project, group, reference string) (agentconfig.PlanSnapshot, error) {
	planPath, planRel, err := resolvePlanExportPath(root, reference)
	if err != nil {
		return agentconfig.PlanSnapshot{}, err
	}
	planData, err := os.ReadFile(planPath) //#nosec G304 -- resolved and confined to the project root
	if err != nil {
		return agentconfig.PlanSnapshot{}, err
	}
	planContent := string(planData)
	if parseFrontmatterField(planContent, "kind") != ctxTypePlan {
		return agentconfig.PlanSnapshot{}, fmt.Errorf("%s is not a plan document", planRel)
	}
	linkedTasks, err := linkedPlanTaskFiles(root, planRel)
	if err != nil {
		return agentconfig.PlanSnapshot{}, err
	}
	planItems := planChecklistItems(project, group, planRel, planContent)
	if len(linkedTasks) > 0 && len(planItems) > 0 {
		return agentconfig.PlanSnapshot{}, fmt.Errorf("plan %s and linked task files both contain phase checklists; export is ambiguous", planRel)
	}
	sources := []planSourceDocument{{path: planRel, data: planData, content: planContent}}
	if len(linkedTasks) > 0 {
		sources = linkedTasks
		sources = append([]planSourceDocument{{path: planRel, data: planData, content: planContent}}, sources...)
	}
	files := make([]agentconfig.PlanSnapshotFile, 0, len(sources))
	items := make([]agentconfig.PlanSnapshotItem, 0)
	for _, source := range sources {
		digest := sha256.Sum256(source.data)
		files = append(files, agentconfig.PlanSnapshotFile{Path: source.path, SHA256: hex.EncodeToString(digest[:])})
		files[len(files)-1].Content = append([]byte(nil), source.data...)
		if source.path == planRel && len(linkedTasks) > 0 {
			continue
		}
		items = append(items, planChecklistItems(project, group, source.path, source.content)...)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	if len(items) == 0 {
		return agentconfig.PlanSnapshot{}, fmt.Errorf("plan %s has no phase checklist items to export", planRel)
	}
	guidanceFiles, err := agentContextSnapshotFiles(root)
	if err != nil {
		return agentconfig.PlanSnapshot{}, err
	}
	snapshot := agentconfig.PlanSnapshot{
		SchemaVersion: agentconfig.PlanSnapshotSchemaVersion,
		Source:        agentconfig.PlanSnapshotSource{Project: project, Group: group, Plan: planRel},
		Files:         files,
		GuidanceFiles: guidanceFiles,
		Items:         items,
	}
	for _, item := range snapshot.Items {
		if item.ID == "" {
			return agentconfig.PlanSnapshot{}, fmt.Errorf("%s has a phase checklist item without a stable <!-- c<N> --> anchor; run `sdt context checklist backfill`", item.Source)
		}
	}
	snapshot.Source.Revision = agentconfig.PlanSnapshotRevision(project, group, planRel, files, guidanceFiles)
	if err := agentconfig.ValidatePlanSnapshot(snapshot); err != nil {
		return agentconfig.PlanSnapshot{}, err
	}
	return snapshot, nil
}

func agentContextSnapshotFiles(root string) ([]agentconfig.PlanSnapshotFile, error) {
	paths, err := collectAgentContextPaths(root)
	if err != nil {
		return nil, err
	}
	files := make([]agentconfig.PlanSnapshotFile, 0, len(paths))
	for _, path := range paths {
		data, err := readAgentContextFile(root, path)
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256(data)
		files = append(files, agentconfig.PlanSnapshotFile{Path: path, SHA256: hex.EncodeToString(digest[:]), Content: data})
	}
	return files, nil
}

func collectAgentContextPaths(root string) ([]string, error) {
	paths := make([]string, 0)
	for _, path := range []string{"AGENTS.md", "context/essentials.md"} {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(path)))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("agent context path %s must be a regular file", path)
		}
		paths = append(paths, path)
	}
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		seen[path] = struct{}{}
	}
	for _, directory := range []string{contextpaths.Instructions, contextpaths.Roles, contextpaths.SDTDocs, ".agents/skills"} {
		collected, err := collectAgentContextDirectory(root, directory)
		if err != nil {
			return nil, err
		}
		for _, path := range collected {
			seen[path] = struct{}{}
		}
	}
	paths = paths[:0]
	for path := range seen {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths, nil
}

func collectAgentContextDirectory(root, directory string) ([]string, error) {
	base := filepath.Join(root, filepath.FromSlash(directory))
	info, err := os.Lstat(base)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, fmt.Errorf("agent context path %s must be a regular directory", directory)
	}
	paths := make([]string, 0)
	err = filepath.WalkDir(base, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("agent context contains unsupported symlink %s", path)
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("agent context contains non-regular file %s", path)
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		paths = append(paths, filepath.ToSlash(relative))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("collect agent context files under %s: %w", directory, err)
	}
	return paths, nil
}

func readAgentContextFile(root, path string) ([]byte, error) {
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(path)))
	if clean != path || !agentContextPathAllowed(path) {
		return nil, fmt.Errorf("agent context file %q has an invalid project path", path)
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(clean))) // #nosec G304 -- path is derived from fixed, project-confined guidance roots
	if err != nil {
		return nil, fmt.Errorf("read agent context file %s: %w", path, err)
	}
	return data, nil
}

func agentContextPathAllowed(path string) bool {
	if path == "AGENTS.md" || path == "context/essentials.md" {
		return true
	}
	for _, prefix := range []string{contextpaths.Instructions + "/", contextpaths.Roles + "/", contextpaths.SDTDocs + "/", ".agents/skills/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

type planSourceDocument struct {
	path    string
	data    []byte
	content string
}

func resolvePlanExportPath(root, reference string) (string, string, error) {
	if filepath.IsAbs(reference) {
		return "", "", fmt.Errorf("plan reference must be project-relative")
	}
	clean := filepath.ToSlash(filepath.Clean(reference))
	if !strings.HasPrefix(clean, contextpaths.Plan+"/") {
		clean = filepath.ToSlash(filepath.Join("context", "plan", reference))
	}
	if strings.Contains(clean, "\\") || clean == contextpaths.Plan || strings.Contains(clean, "../") || clean == contextpaths.Plan+"/.." {
		return "", "", fmt.Errorf("plan reference must stay inside context/plan")
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(clean)))
	if err != nil {
		return "", "", fmt.Errorf("resolve plan document: %w", err)
	}
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", err
	}
	relative, err := filepath.Rel(canonicalRoot, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.ToSlash(relative) != clean {
		return "", "", fmt.Errorf("plan reference resolves outside its project path")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("plan reference must resolve to a regular file")
	}
	return resolved, clean, nil
}

func linkedPlanTaskFiles(root, planRel string) ([]planSourceDocument, error) {
	directory := filepath.Join(root, "context", "tasks")
	entries, err := os.ReadDir(directory)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	wantLink := filepath.ToSlash(filepath.Join("plan", filepath.Base(planRel)))
	var sources []planSourceDocument
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), sdtMarkdownExt) {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, fmt.Errorf("resolve linked task file %s: %w", entry.Name(), err)
		}
		canonicalRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			return nil, err
		}
		relative, err := filepath.Rel(canonicalRoot, resolved)
		if err != nil || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("linked task file %s resolves outside the project", entry.Name())
		}
		data, err := os.ReadFile(resolved) //#nosec G304 -- resolved task file is confined to the project root
		if err != nil {
			return nil, err
		}
		content := string(data)
		if parseFrontmatterField(content, "kind") != ctxTypeTasks {
			continue
		}
		linked := false
		for _, ref := range parseFrontmatterList(content, ctxFrontmatterLinks) {
			if filepath.ToSlash(filepath.Clean(ref)) == wantLink {
				linked = true
				break
			}
		}
		if linked {
			sources = append(sources, planSourceDocument{path: filepath.ToSlash(relative), data: data, content: content})
		}
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].path < sources[j].path })
	return sources, nil
}

func planChecklistItems(project, group, source, content string) []agentconfig.PlanSnapshotItem {
	body := ctxDocBody(content)
	lines := strings.Split(body, "\n")
	entries := parseChecklistEntries(lines)
	items := make([]agentconfig.PlanSnapshotItem, 0, len(entries))
	for _, entry := range entries {
		phase := phaseForChecklistLine(lines, entry.First)
		if phase == "" {
			continue
		}
		text := entry.Body
		for line := entry.First + 1; line <= entry.Last; line++ {
			continuation := strings.TrimSpace(lines[line])
			if continuation != "" {
				text += "\n" + continuation
			}
		}
		id := ""
		if entry.ID != "" {
			id = agentconfig.PlanSnapshotItemID(project, group, source, entry.ID)
		}
		items = append(items, agentconfig.PlanSnapshotItem{ID: id, Source: source, ChecklistID: entry.ID, Phase: phase, Text: text, Status: checklistStatus(entry.Marker)})
	}
	return items
}

func phaseForChecklistLine(lines []string, line int) string {
	phase := ""
	phaseLevel := 0
	for i := 0; i <= line && i < len(lines); i++ {
		level := headingLevel(lines[i])
		if level == 0 {
			continue
		}
		heading := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(lines[i]), "#"))
		match := ctxPhaseHeadingLabelRegexp.FindStringSubmatch(heading)
		if match != nil {
			phase, phaseLevel = match[1], level
			continue
		}
		if phaseLevel > 0 && level <= phaseLevel {
			phase, phaseLevel = "", 0
		}
	}
	return phase
}

func init() {
	contextPlanCmd.AddCommand(contextPlanExportCmd)
	contextCmd.AddCommand(contextPlanCmd)
}
