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
	Args:  cobra.ExactArgs(1),
	RunE:  runContextPlanExport,
}

func runContextPlanExport(cmd *cobra.Command, args []string) error {
	cfg, root, err := findProjectConfigAt()
	if err != nil {
		return err
	}
	if cfg == nil || cfg.Project == "" || cfg.Group == "" {
		return fmt.Errorf("plan export requires project and group in .sdt.yaml")
	}
	planPath, planRel, err := resolvePlanExportPath(root, args[0])
	if err != nil {
		return err
	}
	planData, err := os.ReadFile(planPath) //#nosec G304 -- resolved and confined to the project root
	if err != nil {
		return err
	}
	planContent := string(planData)
	if parseFrontmatterField(planContent, "kind") != ctxTypePlan {
		return fmt.Errorf("%s is not a plan document", planRel)
	}
	linkedTasks, err := linkedPlanTaskFiles(root, planRel)
	if err != nil {
		return err
	}
	planItems := planChecklistItems(cfg.Project, cfg.Group, planRel, planContent)
	if len(linkedTasks) > 0 && len(planItems) > 0 {
		return fmt.Errorf("plan %s and linked task files both contain phase checklists; export is ambiguous", planRel)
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
		if source.path == planRel && len(linkedTasks) > 0 {
			continue
		}
		items = append(items, planChecklistItems(cfg.Project, cfg.Group, source.path, source.content)...)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	if len(items) == 0 {
		return fmt.Errorf("plan %s has no phase checklist items to export", planRel)
	}
	snapshot := agentconfig.PlanSnapshot{
		SchemaVersion: agentconfig.PlanSnapshotSchemaVersion,
		Source:        agentconfig.PlanSnapshotSource{Project: cfg.Project, Group: cfg.Group, Plan: planRel},
		Files:         files,
		Items:         items,
	}
	for _, item := range snapshot.Items {
		if item.ID == "" {
			return fmt.Errorf("%s has a phase checklist item without a stable <!-- c<N> --> anchor; run `sdt context checklist backfill`", item.Source)
		}
	}
	snapshot.Source.Revision = agentconfig.PlanSnapshotRevision(cfg.Project, cfg.Group, planRel, files)
	if err := agentconfig.ValidatePlanSnapshot(snapshot); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	outputString(cmd, string(encoded)+"\n")
	return nil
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
	if !strings.HasPrefix(clean, "context/plan/") {
		clean = filepath.ToSlash(filepath.Join("context", "plan", reference))
	}
	if strings.Contains(clean, "\\") || clean == "context/plan" || strings.Contains(clean, "../") || clean == "context/plan/.." {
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
