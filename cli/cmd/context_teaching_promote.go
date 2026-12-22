package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/contextteaching"
)

// ── seed promotion (sdt context teaching promote) ─────────────────────────────
//
// A package's item seeds become rows of the concept's assessment with the claim
// reference and both digests computed. The verb only appends: an existing row is
// never touched, and the objective and the freeze date stay the author's.

// teachingSeedSkip is one seed that was not promoted, and why.
type teachingSeedSkip struct {
	ID     string `json:"id" yaml:"id"`
	Reason string `json:"reason" yaml:"reason"`
}

// teachingPromoteReport says which seeds become items.
type teachingPromoteReport struct {
	Concept string             `json:"concept" yaml:"concept"`
	Status  string             `json:"status" yaml:"status"`
	Added   []string           `json:"added,omitempty" yaml:"added,omitempty"`
	Skipped []teachingSeedSkip `json:"skipped,omitempty" yaml:"skipped,omitempty"`
	Written bool               `json:"written" yaml:"written"`
}

var contextTeachingPromoteCmd = &cobra.Command{
	Use:   "promote <concept>",
	Short: "Turn a teaching package's item seeds into assessment rows",
	Long: `Turn the item seeds of a teaching package into rows of the concept's
assessment, with the claim reference, the claim digest and the key digest filled.

Without --write it prints what would be added and changes nothing. --write needs
an active package: a draft is refused, as it becomes active only after its
reviews. A seed is skipped when its id is already an item, its claim is gone, has
changed since extraction or is not recorded in the package's claims (record it
with ` + "`sdt context teaching claims <concept> --write`" + `), or it has no
distractor, prompt or expected answer. Existing rows are never changed. The
objective and the freeze date are left empty.

Examples:
  sdt context teaching promote architecture/aggregate
  sdt context teaching promote architecture/aggregate --write`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		report, err := teachingPromote(args[0], getBoolFlag(cmd, "write", false))
		if err != nil {
			exitWithError(cmd, err)
			return
		}
		switch getFormat(cmd) {
		case fmtJSON:
			out, merr := json.MarshalIndent(report, "", "  ")
			exitWithError(cmd, merr)
			outputBytes(cmd, out)
		case fmtYAML:
			out, merr := yaml.Marshal(report)
			exitWithError(cmd, merr)
			outputBytes(cmd, out)
		default:
			outputString(cmd, report.text())
		}
	},
}

func (r teachingPromoteReport) text() string {
	var b strings.Builder
	for _, id := range r.Added {
		fmt.Fprintf(&b, "add   %s\n", id)
	}
	for _, s := range r.Skipped {
		fmt.Fprintf(&b, "skip  %s: %s\n", s.ID, s.Reason)
	}
	if b.Len() == 0 {
		b.WriteString("the package has no item seed\n")
	}
	if r.Status != contextteaching.StatusActive {
		fmt.Fprintf(&b, "--write needs an active package (status: %s)\n", statusLabel(r.Status))
	}
	if r.Written {
		fmt.Fprintf(&b, "assessment updated: %s\n", r.Concept)
	}
	return b.String()
}

// statusLabel names a document's status for a message.
func statusLabel(status string) string {
	if status == "" {
		return "without a status"
	}
	return status
}

// teachingPromote builds the report and, with write, appends the rows.
func teachingPromote(concept string, write bool) (teachingPromoteReport, error) {
	report := teachingPromoteReport{Concept: concept}
	if !corpusID(concept) || strings.HasPrefix(concept, contextteaching.CasesPrefix) {
		return report, fmt.Errorf("%q is not a concept id", concept)
	}
	page, ok := (teachingLintEnv{}).PageClaims(concept)
	if !ok {
		return report, fmt.Errorf("wiki page %q does not exist", concept)
	}
	view, err := learnMatterOf(concept)
	if err != nil {
		return report, err
	}
	if view == nil {
		return report, fmt.Errorf("no teaching package for %q", concept)
	}
	report.Status = view.Status
	if write && view.Status != contextteaching.StatusActive {
		return report, fmt.Errorf("teaching package %s is %s: --write needs an active package, which becomes active after its reviews", concept, statusLabel(view.Status))
	}

	taken := map[string]bool{}
	items, _ := learnAssessmentItems(concept)
	for _, it := range items {
		taken[it.ID] = true
	}
	var rows []learnLessonItem
	for _, seed := range view.Seeds {
		if reason := seedRefusal(seed, concept, page, taken); reason != "" {
			report.Skipped = append(report.Skipped, teachingSeedSkip{ID: seed.ID, Reason: reason})
			continue
		}
		taken[seed.ID] = true
		item := learnLessonItem{
			ID: seed.ID, Type: seed.Type, Prompt: seed.Prompt,
			Expected: seed.Expected, Rubric: seed.Rubric, Distractor: seed.Distractor,
			Claim: concept + "#" + seed.Claim, Hash: page[seed.Claim],
			Grading: learnGradingAuto, Provenance: "ai_generated",
		}
		item.KeyHash = learnItemKeyDigest(item)
		rows = append(rows, item)
		report.Added = append(report.Added, seed.ID)
	}
	if !write || len(rows) == 0 {
		return report, nil
	}
	if err := appendAssessmentRows(concept, rows); err != nil {
		return report, err
	}
	report.Written = true
	return report, nil
}

// seedRefusal says why a seed cannot become an item, or "" when it can.
func seedRefusal(s contextteaching.Seed, concept string, page map[string]string, taken map[string]bool) string {
	switch {
	case s.ID == "":
		return "no id"
	case taken[s.ID]:
		return "already an item"
	case page[s.Claim] == "":
		return "the page holds no claim " + s.Claim
	case s.Stale:
		return "stale: claim " + s.Claim + " changed since extraction"
	case s.Unrecorded:
		return "claim " + s.Claim + " is not recorded in claims: run `sdt context teaching claims " + concept + " --write`"
	case !slices.Contains(contextteaching.SeedTypes, s.Type):
		return "unknown type " + s.Type
	case s.Prompt == "" || s.Expected == "":
		return "no prompt or expected answer"
	case s.Distractor == "":
		return "no distractor"
	case strings.EqualFold(s.Distractor, s.Expected):
		return "the distractor is the expected answer"
	}
	return ""
}

// appendAssessmentRows adds rows at the end of the `## Items` table, placing each
// value under its header, and leaves every other byte.
func appendAssessmentRows(concept string, rows []learnLessonItem) error {
	path := learnAssessmentPath(concept)
	content, err := os.ReadFile(path) //#nosec G304 -- concept matched the corpus-id shape above
	if err != nil {
		return fmt.Errorf("no assessment document (create it with `sdt context new --type assessment --slug %s`): %w", concept, err)
	}
	lines := strings.Split(string(content), "\n")
	var header []string
	last, inItems := -1, false
	for i, line := range lines {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "## "):
			inItems = t == "## "+learnAssessmentSection
		case inItems && strings.HasPrefix(t, "|"):
			if header == nil {
				header = lessonTableCells(t)
			}
			last = i
		}
	}
	index := lessonColumnIndex(header)
	for _, column := range append(slices.Clone(ctxLessonItemColumns), "hash", "key_hash") {
		if _, ok := index[column]; !ok {
			return fmt.Errorf("%s: the item table has no `%s` column", path, column)
		}
	}
	added := make([]string, 0, len(rows))
	for _, r := range rows {
		values := map[string]string{
			"id": r.ID, ctxFrontmatterType: r.Type, "prompt": r.Prompt, "expected": r.Expected, "rubric": r.Rubric,
			"distractor": r.Distractor, ctxFrontmatterClaim: r.Claim, "grading": r.Grading,
			"provenance": r.Provenance, "hash": r.Hash, "key_hash": r.KeyHash,
		}
		cells := make([]string, len(header))
		for name, i := range index {
			cells[i] = values[name]
		}
		added = append(added, "| "+strings.Join(cells, " | ")+" |")
	}
	lines = slices.Insert(lines, last+1, added...)
	return writeContextDocFile(path, content, strings.Join(lines, "\n"))
}

func init() {
	contextTeachingPromoteCmd.Flags().Bool("write", false, "Append the rows to the assessment")
	contextTeachingCmd.AddCommand(contextTeachingPromoteCmd)
}
