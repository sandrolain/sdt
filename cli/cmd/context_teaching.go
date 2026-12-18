package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/contextteaching"
	"github.com/sandrolain/sdt/internal/frontmatter"
)

// ── teaching package claims map (sdt context teaching claims) ─────────────────
//
// A package records the digest of each claim it was extracted against, and lint
// calls it stale when a digest moves. The verb writes that map so nobody copies
// digests by hand. It never replaces a changed digest on its own: saying "the
// matter still fits this claim" is a judgement, made one claim at a time.

var contextTeachingCmd = &cobra.Command{
	Use:   ctxTypeTeaching,
	Short: "Teaching package operations (claims, promote)",
}

// teachingClaimChange is one claim whose page digest differs from the recorded one.
type teachingClaimChange struct {
	ID       string `json:"id" yaml:"id"`
	Recorded string `json:"recorded" yaml:"recorded"`
	Now      string `json:"now" yaml:"now"`
}

// teachingClaimsReport compares a package's `claims` map with its page.
type teachingClaimsReport struct {
	Concept string                `json:"concept" yaml:"concept"`
	Added   []string              `json:"added,omitempty" yaml:"added,omitempty"`
	Changed []teachingClaimChange `json:"changed,omitempty" yaml:"changed,omitempty"`
	Removed []string              `json:"removed,omitempty" yaml:"removed,omitempty"`
	Written bool                  `json:"written" yaml:"written"`
}

var contextTeachingClaimsCmd = &cobra.Command{
	Use:   "claims <concept>",
	Short: "Compare or refresh the claim digests a teaching package records",
	Long: `Compare a teaching package's ` + "`claims`" + ` map with the claims of its wiki page.

Without --write it prints what differs and changes nothing:

  added    a claim of the page the map does not record
  changed  a claim whose digest differs from the recorded one
  removed  a recorded claim the page no longer holds

--write records the added claims. A changed digest is replaced only for a claim
named with --claim, after checking that the matter resting on it still fits. A
removed entry is never deleted here: remove it with the rows that rested on it.

Examples:
  sdt context teaching claims architecture/aggregate
  sdt context teaching claims architecture/aggregate --write
  sdt context teaching claims architecture/aggregate --write --claim c-ab12cd34`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		report, err := teachingClaims(args[0], getBoolFlag(cmd, "write", false), getStringArrayFlag(cmd, "claim", false))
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

func (r teachingClaimsReport) text() string {
	var b strings.Builder
	for _, id := range r.Added {
		fmt.Fprintf(&b, "added    %s\n", id)
	}
	for _, c := range r.Changed {
		fmt.Fprintf(&b, "changed  %s recorded %s, now %s\n", c.ID, c.Recorded, c.Now)
	}
	for _, id := range r.Removed {
		fmt.Fprintf(&b, "removed  %s\n", id)
	}
	if b.Len() == 0 {
		b.WriteString("claims are current\n")
	}
	if r.Written {
		fmt.Fprintf(&b, "claims updated: %s\n", r.Concept)
	}
	return b.String()
}

// teachingClaims builds the report and, with write, updates the package.
func teachingClaims(concept string, write bool, accept []string) (teachingClaimsReport, error) {
	report := teachingClaimsReport{Concept: concept}
	if !write && len(accept) > 0 {
		return report, fmt.Errorf("--claim replaces a recorded digest: pass --write")
	}
	if !corpusID(concept) || strings.HasPrefix(concept, contextteaching.CasesPrefix) {
		return report, fmt.Errorf("%q is not a concept id", concept)
	}
	page, ok := (teachingLintEnv{}).PageClaims(concept)
	if !ok {
		return report, fmt.Errorf("wiki page %q does not exist", concept)
	}
	path := filepath.Join(sdtTeachingDir, filepath.FromSlash(concept)+sdtMarkdownExt)
	content, err := os.ReadFile(path) //#nosec G304 -- concept matched the corpus-id shape above
	if err != nil {
		return report, fmt.Errorf("no teaching package for %q (create it with `sdt context new --type teaching --slug %s`): %w", concept, concept, err)
	}
	doc, err := contextteaching.Parse(string(content))
	if err != nil {
		return report, fmt.Errorf("%s: %w", path, err)
	}

	next := map[string]string{}
	for id, digest := range doc.Claims {
		next[id] = digest
		switch now, held := page[id]; {
		case !held:
			report.Removed = append(report.Removed, id)
		case now != digest:
			report.Changed = append(report.Changed, teachingClaimChange{ID: id, Recorded: digest, Now: now})
		}
	}
	for id, digest := range page {
		if _, recorded := doc.Claims[id]; !recorded {
			report.Added = append(report.Added, id)
			next[id] = digest
		}
	}
	sort.Strings(report.Added)
	sort.Strings(report.Removed)
	sort.Slice(report.Changed, func(i, j int) bool { return report.Changed[i].ID < report.Changed[j].ID })

	for _, id := range accept {
		if !slices.ContainsFunc(report.Changed, func(c teachingClaimChange) bool { return c.ID == id }) {
			return report, fmt.Errorf("claim %s has no changed digest to replace", id)
		}
		next[id] = page[id]
	}
	if !write || (len(report.Added) == 0 && len(accept) == 0) {
		return report, nil
	}
	if err := writeTeachingClaims(path, content, next); err != nil {
		return report, err
	}
	report.Written = true
	return report, nil
}

// writeTeachingClaims replaces the `claims` key and leaves every other byte.
// Digests are quoted: one made of digits alone would otherwise read as a number.
func writeTeachingClaims(path string, content []byte, claims map[string]string) error {
	block, err := frontmatter.Parse(string(content))
	if err != nil {
		return fmt.Errorf("parse frontmatter of %s: %w", path, err)
	}
	ids := make([]string, 0, len(claims))
	for id := range claims {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	lines := make([]string, 0, len(ids))
	for _, id := range ids {
		lines = append(lines, fmt.Sprintf("  %s: %q", id, claims[id]))
	}
	newYAML, err := block.Set("claims", strings.Join(lines, "\n"), []string{coverageMatter})
	if err != nil {
		return err
	}
	return writeContextDocFile(path, content, block.ReplaceBody(string(content), newYAML))
}

func init() {
	contextTeachingClaimsCmd.Flags().Bool("write", false, "Record the added claims (and the changed ones named with --claim)")
	contextTeachingClaimsCmd.Flags().StringArray("claim", nil, "With --write, replace the recorded digest of this changed claim (repeatable)")
	contextTeachingCmd.AddCommand(contextTeachingClaimsCmd)
	contextCmd.AddCommand(contextTeachingCmd)
}
