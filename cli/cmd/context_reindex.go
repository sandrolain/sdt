package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/sandrolain/sdt/internal/ctxrel"
)

func buildIndex() (string, error) {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("kind: index\n")
	b.WriteString("summary: Generated knowledge index of context documents grouped by relevance tier\n")
	b.WriteString("_generated: auto\n")
	b.WriteString("---\n\n")
	b.WriteString("## context — Knowledge Index\n\n")
	b.WriteString("_Managed by `sdt context reindex`. Each row lists the file and its frontmatter `summary`._\n\n")

	// The lifecycle edges (task file → its plan) are the typed relations,
	// resolved once: a task inherits its plan's objective through them.
	edges, err := ctxrel.Load(sdtWorkDir)
	if err != nil {
		return "", err
	}

	// Cross-tier objective section: every document whose effective objective
	// resolves (analysis/plan `objective`, or a task inheriting its plan's) is
	// grouped here instead of its tier list.
	objectives, slugs, err := collectObjectiveBuckets(edges)
	if err != nil {
		return "", err
	}
	sort.Strings(slugs)
	if len(slugs) > 0 {
		b.WriteString("## Objectives\n\n")
		for _, slug := range slugs {
			b.WriteString("### " + slug + "\n\n")
			for _, r := range objectives[slug] {
				b.WriteString(r + "\n")
			}
			b.WriteString("\n")
		}
	}

	for _, tier := range ctxTierOrder {
		rows, err := collectTierRows(tier, edges)
		if err != nil {
			return "", err
		}
		if len(rows) == 0 {
			continue
		}
		b.WriteString("## " + cases.Title(language.English).String(tier) + "\n\n")
		for _, r := range rows {
			b.WriteString(r + "\n")
		}
	}
	return b.String(), nil
}

// collectObjectiveBuckets groups every objective-tagged document (analysis,
// plan, or a task inheriting its plan's objective, plus dead-end notes tied to
// an objective) into one bucket per slug, regardless of tier. Bucket rows are
// sorted so the section is deterministic.
func collectObjectiveBuckets(edges *ctxrel.Edges) (map[string][]string, []string, error) {
	buckets := map[string][]string{}
	var slugs []string
	for _, dir := range ctxIndexDirs {
		files, err := dirFilesFor(dir)
		if err != nil {
			return nil, nil, err
		}
		for _, f := range files {
			kind, objective, noteType, _ := ctxDocMeta(f)
			eff := ctxEffectiveObjective(f, kind, objective, noteType, edges)
			if eff == "" {
				continue
			}
			line := ctxIndexLine(dir, f)
			if kind == ctxTypeNotes && noteType == ctxNoteTypeDeadEnd {
				line = ctxDeadEndLine(f)
			}
			slugs = addObjectiveBucket(buckets, slugs, eff, line)
		}
	}
	for slug := range buckets {
		sort.Strings(buckets[slug])
	}
	return buckets, slugs, nil
}

// ctxEffectiveObjective resolves the objective a document groups under:
// analysis/plan read their own `objective`; a task inherits the objective of the
// plan it derives from; a note only when it is a dead-end. Other kinds (and
// ungrouped docs) return "".
func ctxEffectiveObjective(path, kind, objective, noteType string, edges *ctxrel.Edges) string {
	switch kind {
	case ctxTypeAnalysis, ctxTypePlan:
		return objective
	case ctxTypeTasks:
		return ctxTaskPlanObjective(path, edges)
	case ctxTypeNotes:
		if noteType == ctxNoteTypeDeadEnd {
			return objective
		}
	}
	return ""
}

// ctxTaskPlanObjective reads the objective of the plan a task file derives
// from. The parent is the typed relation (`plan_id`), resolved by ctxrel; a
// `sources` or `links` citation is correlation and never a derivation edge.
// "" when the plan is missing or carries no objective.
func ctxTaskPlanObjective(taskPath string, edges *ctxrel.Edges) string {
	planRef := edges.ParentOf(filepath.ToSlash(taskPath))
	if planRef == "" {
		return ""
	}
	planPath := filepath.Join(sdtWorkDir, filepath.FromSlash(strings.TrimPrefix(planRef, sdtWorkDir+"/")))
	data, err := os.ReadFile(planPath) //#nosec G304 -- path resolved within context/
	if err != nil {
		return ""
	}
	if parseFrontmatterField(string(data), "kind") != ctxTypePlan {
		return ""
	}
	return parseFrontmatterField(string(data), "objective")
}

// collectTierRows returns the general rows of a relevance tier: documents
// without an effective objective. Objective-tagged documents are rendered by
// collectObjectiveBuckets instead, so they never appear in a tier list.
func collectTierRows(tier string, edges *ctxrel.Edges) ([]string, error) {
	var rows []string
	for _, dir := range ctxIndexDirs {
		if ctxTierForDir(dir) != tier {
			continue
		}
		files, err := dirFilesFor(dir)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			kind, objective, noteType, _ := ctxDocMeta(f)
			if ctxEffectiveObjective(f, kind, objective, noteType, edges) != "" {
				continue
			}
			rows = append(rows, ctxIndexLine(dir, f))
		}
	}
	return rows, nil
}

// addObjectiveBucket appends a line to an objective bucket, registering the
// slug once and returning the (possibly extended) ordered slug list.
func addObjectiveBucket(buckets map[string][]string, bucketSlugs []string, objective, line string) []string {
	if _, seen := buckets[objective]; !seen {
		bucketSlugs = append(bucketSlugs, objective)
	}
	buckets[objective] = append(buckets[objective], line)
	return bucketSlugs
}

// ctxDeadEndLine renders a dead-end note index row with an explicit marker.
func ctxDeadEndLine(path string) string {
	line := ctxIndexLine(sdtNotesDir, path)
	return strings.Replace(line, " — ", " — **dead-end** ", 1)
}

// ctxDocMeta returns the frontmatter kind, optional `objective` group key and
// optional `note_type` of a context document.
func ctxDocMeta(path string) (kind, objective, noteType, status string) {
	data, err := os.ReadFile(path) //#nosec G304 -- fixed repo path
	if err != nil {
		return "", "", "", ""
	}
	content := string(data)
	return parseFrontmatterField(content, "kind"),
		parseFrontmatterField(content, "objective"),
		parseFrontmatterField(content, "note_type"),
		parseFrontmatterField(content, "status")
}

func writeIndex(content string) error {
	if err := os.MkdirAll(sdtWorkDir, 0o750); err != nil { //#nosec G301 -- user work dir
		return err
	}
	//#nosec G306 -- user work file
	return os.WriteFile(sdtContextIndex, []byte(content), 0o644)
}

// ctxRegenerateIndex rewrites context/index.md and context/index.json from the
// current corpus and reports what each write did. `context reindex` and every
// verb that adds or removes a document go through it, so an index entry can
// never outlive the file it names — which is what a discarded document would
// otherwise leave behind.

func ctxRegenerateIndex() (ctxIndexJSONSummary, error) {
	content, err := buildIndex()
	if err != nil {
		return ctxIndexJSONSummary{}, err
	}
	written, err := writeIndexIfChanged(content)
	if err != nil {
		return ctxIndexJSONSummary{}, err
	}
	jsonContent, err := buildIndexJSON()
	if err != nil {
		return ctxIndexJSONSummary{}, err
	}
	jsonWritten, err := writeIndexJSONIfChanged(jsonContent)
	if err != nil {
		return ctxIndexJSONSummary{}, err
	}
	essentials, err := buildEssentials()
	if err != nil {
		return ctxIndexJSONSummary{}, err
	}
	essentialsState, err := writeEssentialsIfChanged(essentials)
	if err != nil {
		return ctxIndexJSONSummary{}, err
	}
	return ctxIndexJSONSummary{Markdown: written, JSON: ctxIndexWriteState(jsonWritten), Essentials: essentialsState}, nil
}

// regenerateCorpusEntry writes the corpus entry point — index, index.json and the
// bounded essentials digest — and reports each write. `sdt context reindex` and
// `sdt agent init|refresh` share it: a fresh project must have the file its
// session-start contract names before the first session runs, so the producer
// and the citation ship together.
func regenerateCorpusEntry() ([]FileResult, error) {
	summary, err := ctxRegenerateIndex()
	if err != nil {
		return nil, err
	}
	return []FileResult{
		{Path: sdtContextIndex, Status: summary.Markdown},
		{Path: ctxIndexJSONPath, Status: summary.JSON},
		{Path: sdtEssentialsFile, Status: summary.Essentials},
	}, nil
}

var contextReindexCmd = &cobra.Command{
	Use:   "reindex",
	Short: "Regenerate context/index.md and context/index.json from frontmatter summaries",
	Long: `Scan the context/ knowledge directories, read the mandatory frontmatter
summary of every document and regenerate context/index.md grouped by
relevance tier (essential, important, medium, operational, history), plus
context/index.json — the same documents as a flat, queryable projection.

Query the JSON with sdt q, e.g.:
  sdt q get context/index.json ` + "`" + ctxIndexJSONDotPath + "`" + `

Examples:
  sdt context reindex
  sdt context reindex --format json
  sdt context reindex --lint`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		if getBoolFlag(cmd, "lint", false) {
			report, err := runContextReindexLint(cmd)
			outputContextReindexLint(cmd, report)
			exitWithError(cmd, err)
			return
		}
		summary, err := ctxRegenerateIndex()
		exitWithError(cmd, err)
		switch getFormat(cmd) {
		case fmtJSON:
			out, err := json.MarshalIndent(summary, "", "  ")
			exitWithError(cmd, err)
			outputBytes(cmd, out)
		case fmtYAML:
			out, err := yaml.Marshal(summary)
			exitWithError(cmd, err)
			outputBytes(cmd, out)
		default:
			outputString(cmd, sdtContextIndex+" ("+summary.Markdown+"); "+ctxIndexJSONPath+" ("+summary.JSON+")\n")
		}
	},
}

func init() {
	contextReindexCmd.Flags().Bool("lint", false, "Run context lint after regenerating the index")
}

type ctxReindexLintReport struct {
	DocumentPath  string               `json:"document_path,omitempty" yaml:"document_path,omitempty"`
	ReindexStatus string               `json:"reindex_status" yaml:"reindex_status"`
	LintStatus    string               `json:"lint_status" yaml:"lint_status"`
	Reindex       *ctxIndexJSONSummary `json:"reindex,omitempty" yaml:"reindex,omitempty"`
	Findings      []ctxLintIssue       `json:"findings,omitempty" yaml:"findings,omitempty"`
	Error         string               `json:"error,omitempty" yaml:"error,omitempty"`
}

func runContextReindexLint(cmd *cobra.Command) (ctxReindexLintReport, error) {
	report := ctxReindexLintReport{ReindexStatus: gateStatusFailed, LintStatus: statusSkipped}
	summary, err := ctxRegenerateIndex()
	if err != nil {
		report.Error = err.Error()
		return report, err
	}
	report.Reindex = &summary
	report.ReindexStatus = gateStatusPassed
	issues, err := collectContextLintIssues(cmd, nil, false, ctxStaleInProgressDays)
	if err != nil {
		report.LintStatus, report.Error = gateStatusFailed, err.Error()
		return report, err
	}
	base, err := loadLintBaseline()
	if err != nil {
		report.LintStatus, report.Error = gateStatusFailed, err.Error()
		return report, err
	}
	if base != nil {
		issues, _ = filterAgainstBaseline(issues, base)
	}
	report.Findings = issues
	critical := 0
	for _, issue := range issues {
		if issue.Priority == ctxLintCritical {
			critical++
		}
	}
	if critical > 0 {
		report.LintStatus = gateStatusFailed
		report.Error = fmt.Sprintf("%d CRITICAL lint issue(s)", critical)
		return report, fmt.Errorf("%s", report.Error)
	}
	report.LintStatus = gateStatusPassed
	return report, nil
}

func outputContextReindexLint(cmd *cobra.Command, report ctxReindexLintReport) {
	switch getFormat(cmd) {
	case fmtJSON:
		out, err := json.MarshalIndent(report, "", "  ")
		exitWithError(cmd, err)
		outputBytes(cmd, out)
	case fmtYAML:
		out, err := yaml.Marshal(report)
		exitWithError(cmd, err)
		outputBytes(cmd, out)
	default:
		if report.DocumentPath != "" {
			outputString(cmd, "document: "+report.DocumentPath+"\n")
		}
		outputString(cmd, fmt.Sprintf("reindex: %s; lint: %s\n", report.ReindexStatus, report.LintStatus))
		outputString(cmd, lintTextReport(report.Findings, 0))
		if report.Error != "" {
			outputString(cmd, "error: "+report.Error+"\n")
		}
	}
}

func writeIndexIfChanged(content string) (string, error) {
	if data, err := os.ReadFile(sdtContextIndex); err == nil && string(data) == content {
		return "skipped", nil
	}
	if err := writeIndex(content); err != nil {
		return "", err
	}
	return "written", nil
}

// ctxLintIssue is one validation finding from lint.
