package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/contextteaching"
	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/contextwrite"
	"github.com/sandrolain/sdt/internal/materialbrief"
)

// ── brief proposal (sdt material brief propose) ───────────────────────────────
//
// A brief is assembled from what the corpus already holds: the page's claims and
// their fields, the concept's teaching cases and the lesson objectives. It is a
// proposal: the writer reads it before it becomes an immutable revision.

// The length a proposal asks for; the writer changes it in the preview.
const (
	proposedMinWords = 500
	proposedMaxWords = 900
)

var materialBriefProposeCmd = &cobra.Command{
	Use:   "propose <concept> <material-id> <revision>",
	Short: "Propose a material brief from a wiki page and its teaching package",
	Long: `Assemble a material brief from the concept's wiki page, teaching package and
lesson: claims, mechanism and counter-case sources with their digests,
explanations, and one exercise per case that carries data.

Without --write it prints the proposal and changes nothing: review it, or edit it
and pass it to "brief create". --write creates the revision, and refuses a
proposal that is not a valid brief or rests on a package whose claims moved.

Examples:
  sdt material brief propose architecture/aggregate course/aggregate.en 1
  sdt material brief propose architecture/aggregate course/aggregate.en 1 --write`,
	Args: cobra.ExactArgs(3),
	Run: func(cmd *cobra.Command, args []string) {
		root := sdtProjectRoot()
		if root == "" {
			root = "."
		}
		brief, stale, err := proposeMaterialBrief(root, args[0], args[1], args[2])
		if err != nil {
			exitWithError(cmd, err)
			return
		}
		if getBoolFlag(cmd, "write", false) {
			if err := createProposedBrief(root, brief, stale); err != nil {
				exitWithError(cmd, err)
				return
			}
			outputString(cmd, fmt.Sprintf("created material brief %s@%s\n", brief.ID, brief.Revision))
			return
		}
		if getFormat(cmd) == fmtJSON {
			data, merr := json.MarshalIndent(brief, "", "  ")
			exitWithError(cmd, merr)
			outputBytes(cmd, data)
			return
		}
		data, merr := yaml.Marshal(brief)
		exitWithError(cmd, merr)
		if len(stale) > 0 {
			data = append([]byte("# stale claims: "+strings.Join(stale, ", ")+" (refresh the teaching package)\n"), data...)
		}
		outputBytes(cmd, data)
	},
}

func createProposedBrief(root string, brief materialbrief.Brief, stale []string) error {
	if len(stale) > 0 {
		return fmt.Errorf("the teaching package is stale on %s: refresh it before writing a brief", strings.Join(stale, ", "))
	}
	data, err := materialbrief.Encode(brief)
	if err != nil {
		return fmt.Errorf("the proposal is not a valid brief, edit the preview and use `brief create`: %w", err)
	}
	path := filepath.Join("context", "learning", "briefs", filepath.FromSlash(brief.ID), brief.Revision+".yaml")
	return contextwrite.Create(root, path, data, 0o644)
}

// proposeMaterialBrief builds the proposal and returns the package's moved claims.
func proposeMaterialBrief(root, concept, materialID, revision string) (materialbrief.Brief, []string, error) {
	var none materialbrief.Brief
	if !corpusID(concept) || strings.HasPrefix(concept, contextteaching.CasesPrefix) {
		return none, nil, fmt.Errorf("%q is not a concept id", concept)
	}
	if !materialbrief.ValidMaterialID(materialID) {
		return none, nil, fmt.Errorf("invalid material id %q", materialID)
	}
	wiki, _, err := contextwiki.LoadWiki(filepath.Join(root, filepath.FromSlash(sdtWikiDir)))
	if err != nil {
		return none, nil, err
	}
	page := wiki.Resolve(concept)
	if page == nil {
		return none, nil, fmt.Errorf("wiki page %q does not exist", concept)
	}
	content, err := os.ReadFile(filepath.Join(root, sdtTeachingDir, filepath.FromSlash(concept)+sdtMarkdownExt)) //#nosec G304 -- concept matched the corpus-id shape above
	if err != nil {
		return none, nil, fmt.Errorf("no teaching package for %q: %w", concept, err)
	}
	view, err := contextteaching.Resolve(string(content), teachingLintEnv{root: root})
	if err != nil {
		return none, nil, fmt.Errorf("teaching package %s: %w", concept, err)
	}

	title := page.Title
	if title == "" {
		title = concept
	}
	brief := materialbrief.Brief{
		SchemaVersion: materialbrief.SchemaVersion, ID: materialID, Revision: revision, Title: title,
		Outcome:      strings.Join(lessonObjectives(root, concept), "; "),
		Forms:        []string{"conceptual-explanation"},
		Length:       materialbrief.Length{MinWords: proposedMinWords, MaxWords: proposedMaxWords},
		Overrides:    []materialbrief.Override{},
		Examples:     []materialbrief.TeachingCase{},
		ExerciseData: []materialbrief.ExerciseData{},
	}
	addProposedClaims(&brief, concept, page.Claims())
	addProposedCases(&brief, view.Cases)
	return brief, view.StaleClaims, nil
}

// lessonObjectives returns the objectives of the concept's lesson, or none.
func lessonObjectives(root, concept string) []string {
	data, err := os.ReadFile(filepath.Join(root, learnLessonPath(concept))) //#nosec G304 -- concept matched the corpus-id shape
	if err != nil {
		return nil
	}
	return learningMetadataFrom(string(data)).Objectives
}

// addProposedClaims puts every identified claim in scope, pins it and its two
// fields, and takes the field as the claim's reason.
func addProposedClaims(b *materialbrief.Brief, concept string, claims []contextwiki.Claim) {
	for _, c := range claims {
		if c.ID == "" {
			continue
		}
		ref := concept + "#" + c.ID
		b.ContentScope = append(b.ContentScope, "claim "+c.ID+": "+c.Text)
		b.Sources = append(b.Sources, materialbrief.Source{Kind: materialbrief.SourceClaim, Ref: ref, Version: c.Digest})
		if c.MechanismDigest != "" {
			b.Sources = append(b.Sources, materialbrief.Source{Kind: materialbrief.SourceMechanism, Ref: ref, Version: c.MechanismDigest})
		}
		if c.CounterCaseDigest != "" {
			b.Sources = append(b.Sources, materialbrief.Source{Kind: materialbrief.SourceCounterCase, Ref: ref, Version: c.CounterCaseDigest})
		}
		reason := c.Mechanism
		if reason == "" {
			reason = c.CounterCase
		}
		if reason != "" {
			b.Explanations = append(b.Explanations, materialbrief.Explanation{Claim: ref, Reason: reason})
		}
	}
}

// addProposedCases cites each case once; a case with data and an answer is also
// an exercise.
func addProposedCases(b *materialbrief.Brief, cases []contextteaching.Case) {
	seen := map[string]bool{}
	for _, c := range cases {
		if c.Missing || seen[c.Ref] {
			continue
		}
		seen[c.Ref] = true
		b.Sources = append(b.Sources, materialbrief.Source{Kind: materialbrief.SourceCase, Ref: c.Ref, Version: c.Digest})
		if c.Data != "" && c.Expected != "" {
			b.ExerciseData = append(b.ExerciseData, materialbrief.ExerciseData{Exercise: c.Shows, Source: c.Ref, Data: []string{c.Data}, Expected: c.Expected})
		}
	}
	if len(seen) > 0 {
		b.Forms = append(b.Forms, "decision-case")
	}
}

func init() {
	materialBriefProposeCmd.Flags().Bool("write", false, "Create the brief revision from the proposal")
	materialBriefCmd.AddCommand(materialBriefProposeCmd)
}
