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
proposal that is not a valid brief, rests on a package whose claims moved, or
rests on a teaching package or a case document that is not active (a draft
becomes active after its reviews).

A page's "## Quotations" table becomes the brief's quotations, for the claims the
proposal puts in scope: the quote without its marks, with its author and span.
--write refuses a quotation without an author; the live check reports a quotation
the page no longer holds identically. The YAML preview comments on claims without
a usable reason. A concept whose cases carry no data gives a valid brief without
exercises, and the command says so: its guide cannot carry an exercise section.

Examples:
  sdt material brief propose architecture/aggregate course/aggregate.en 1
  sdt material brief propose architecture/aggregate course/aggregate.en 1 --write`,
	Args: cobra.ExactArgs(3),
	Run: func(cmd *cobra.Command, args []string) {
		root := sdtProjectRoot()
		if root == "" {
			root = "."
		}
		brief, stale, inactive, err := proposeMaterialBrief(root, args[0], args[1], args[2])
		if err != nil {
			exitWithError(cmd, err)
			return
		}
		if getBoolFlag(cmd, "write", false) {
			if err := createProposedBrief(root, brief, stale, inactive); err != nil {
				exitWithError(cmd, err)
				return
			}
			outputString(cmd, fmt.Sprintf("created material brief %s@%s\n", brief.ID, brief.Revision))
			if len(brief.ExerciseData) == 0 {
				outputString(cmd, proposeNoExerciseNote+"\n")
			}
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
		var notes string
		if len(stale) > 0 {
			notes += "# stale claims: " + strings.Join(stale, ", ") + " (refresh the teaching package)\n"
		}
		if len(inactive) > 0 {
			notes += "# not active: " + strings.Join(inactive, ", ") + "\n"
		}
		if missing := proposedClaimsWithoutReason(brief); len(missing) > 0 {
			notes += "# no reason for: " + strings.Join(missing, ", ") + " (write one, or drop the claim)\n"
		}
		if len(brief.ExerciseData) == 0 {
			notes += "# " + proposeNoExerciseNote + "\n"
		}
		data = append([]byte(notes), data...)
		outputBytes(cmd, data)
	},
}

// proposeNoExerciseNote tells the writer what a brief without exercise data rules out.
const proposeNoExerciseNote = "no exercise data: a guide bound to this brief cannot carry an " +
	materialbrief.ExerciseSection + " section"

func createProposedBrief(root string, brief materialbrief.Brief, stale, inactive []string) error {
	if len(inactive) > 0 {
		return fmt.Errorf("the proposal rests on documents that are not active: %s: an active package and active cases only", strings.Join(inactive, ", "))
	}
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

// proposeMaterialBrief builds the proposal and returns the package's moved claims
// and the documents it rests on that are not active, each with its status.
func proposeMaterialBrief(root, concept, materialID, revision string) (materialbrief.Brief, []string, []string, error) {
	var none materialbrief.Brief
	if !corpusID(concept) || strings.HasPrefix(concept, contextteaching.CasesPrefix) {
		return none, nil, nil, fmt.Errorf("%q is not a concept id", concept)
	}
	if !materialbrief.ValidMaterialID(materialID) {
		return none, nil, nil, fmt.Errorf("invalid material id %q", materialID)
	}
	wiki, _, err := contextwiki.LoadWiki(filepath.Join(root, filepath.FromSlash(sdtWikiDir)))
	if err != nil {
		return none, nil, nil, err
	}
	page := wiki.Resolve(concept)
	if page == nil {
		return none, nil, nil, fmt.Errorf("wiki page %q does not exist", concept)
	}
	content, err := os.ReadFile(filepath.Join(root, sdtTeachingDir, filepath.FromSlash(concept)+sdtMarkdownExt)) //#nosec G304 -- concept matched the corpus-id shape above
	if err != nil {
		return none, nil, nil, fmt.Errorf("no teaching package for %q: %w", concept, err)
	}
	view, err := contextteaching.Resolve(string(content), teachingLintEnv{root: root})
	if err != nil {
		return none, nil, nil, fmt.Errorf("teaching package %s: %w", concept, err)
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
	addProposedQuotations(&brief, pageQuotations(page.Body, concept))
	addProposedCases(&brief, view.Cases)
	return brief, view.StaleClaims, notActive(view, concept), nil
}

// notActive lists the package and each case document the proposal cites that is
// not active, with its status.
func notActive(view *contextteaching.View, concept string) []string {
	var out []string
	if view.Status != contextteaching.StatusActive {
		out = append(out, concept+" ("+statusLabel(view.Status)+")")
	}
	seen := map[string]bool{}
	for _, c := range view.Cases {
		doc, _, _ := strings.Cut(c.Ref, "#")
		if c.Missing || seen[doc] {
			continue
		}
		seen[doc] = true
		if c.Status != contextteaching.StatusActive {
			out = append(out, doc+" ("+statusLabel(c.Status)+")")
		}
	}
	return out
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
		reason := ""
		if na, _ := contextwiki.FieldNotApplicable(c.Mechanism); !na {
			reason = c.Mechanism
		}
		if reason == "" {
			if na, _ := contextwiki.FieldNotApplicable(c.CounterCase); !na {
				reason = c.CounterCase
			}
		}
		if reason != "" {
			b.Explanations = append(b.Explanations, materialbrief.Explanation{Claim: ref, Reason: reason})
		}
	}
}

func proposedClaimsWithoutReason(b materialbrief.Brief) []string {
	explained := make(map[string]bool, len(b.Explanations))
	for _, e := range b.Explanations {
		explained[e.Claim] = true
	}
	var missing []string
	for _, s := range b.Sources {
		if s.Kind == materialbrief.SourceClaim && !explained[s.Ref] {
			missing = append(missing, s.Ref[strings.LastIndex(s.Ref, "#")+1:])
		}
	}
	return missing
}

// addProposedQuotations keeps the quotations whose claim the proposal puts in scope.
func addProposedQuotations(b *materialbrief.Brief, quotes []materialbrief.Quotation) {
	inScope := map[string]bool{}
	for _, s := range b.Sources {
		if s.Kind == materialbrief.SourceClaim {
			inScope[s.Ref] = true
		}
	}
	for _, q := range quotes {
		if inScope[q.Claim] {
			b.Quotations = append(b.Quotations, q)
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
