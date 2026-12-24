package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/distill"
	"github.com/sandrolain/sdt/internal/frontmatter"
)

// ── coverage record audit (sdt context wiki coverage) ─────────────────────────
//
// Classifies an artifact's units from the citations the destination pages
// actually carry, prints the routing block an ingestion receipt quotes, and
// (only with --write) regenerates the index page's coverage block and
// ## Structure list. It measures coverage, never comprehension.

// wikiCoverageReport is the machine view of one coverage run.
const wikiCoverageField = "coverage"

type wikiCoverageReport struct {
	Page     string                `json:"page" yaml:"page"`
	Artifact string                `json:"artifact" yaml:"artifact"`
	Pages    []string              `json:"pages" yaml:"pages"`
	Route    string                `json:"route" yaml:"route"`
	Stats    distill.Stats         `json:"stats" yaml:"stats"`
	Counts   distill.Counts        `json:"coverage" yaml:"coverage"`
	Concepts *contextwiki.Concepts `json:"concepts,omitempty" yaml:"concepts,omitempty"`
	Units    []distill.Unit        `json:"units" yaml:"units"`
	Matter   distill.MatterCounts  `json:"matter" yaml:"matter"`
	// Open lists the units still owed work; see distill.OpenUnits.
	Open []distill.OpenUnit `json:"open,omitempty" yaml:"open,omitempty"`
	// Unpackaged lists the concept and pattern pages citing the artifact that
	// have no teaching package.
	Unpackaged []string        `json:"unpackaged,omitempty" yaml:"unpackaged,omitempty"`
	OutOfSpan  []distill.Range `json:"out_of_span,omitempty" yaml:"out_of_span,omitempty"`
}

// completeForPromotion reports that the run owes no unit, matter declaration or
// teaching package.
func (r wikiCoverageReport) completeForPromotion() bool {
	return len(r.Open) == 0 && r.Matter.Undeclared == 0 && len(r.Unpackaged) == 0
}

var contextWikiCoverageCmd = &cobra.Command{
	Use:   "coverage <index-page> --artifact <artifact>",
	Short: "Classify an artifact's units from the pages' citations (OK/PART/GAP)",
	Long: `Audit a book-scale source's coverage from the destination's own citations.

Units are enumerated from the artifact (sdt context wiki units). Citations of the
form refs/<file>@<sha>:<lines> are read from the wiki pages that cite it (all
pages by default, or --from), and each unit is classified:

  OK    every substantive line of the span is cited (non-blank, outside fences,
        headings aside)
  PART  some lines are cited
  GAP   none are cited

The disposition already written in the page's ## Structure list is kept; a unit
without one gets "gap" when GAP, and front or back matter gets
"not-conceptual". Front and back matter is what precedes the first Part or
Chapter heading or is titled as such; a source with no Part or Chapter heading
goes by title alone, its document title saying nothing of the sections below, and a section it marks not-conceptual is warned about. --receipt prints the routing block and the
coverage line an ingestion receipt quotes. --write regenerates the frontmatter
coverage block and the ## Structure section; it is the only mutating mode and it
preserves every byte outside those two regions.

Examples:
  sdt context wiki coverage sources/the-hard-parts --artifact refs/converted/x.md
  sdt context wiki coverage sources/the-hard-parts --artifact refs/converted/x.md --receipt
  sdt context wiki coverage sources/the-hard-parts --artifact refs/converted/x.md --write --dry-run`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		artifactRef := getStringFlag(cmd, "artifact", true)
		for _, flag := range []string{"dispositions", coverageMatter} {
			if getStringFlag(cmd, flag, false) != "" && !getBoolFlag(cmd, "write", false) {
				exitWithError(cmd, fmt.Errorf("--%s applies to the regenerated table: pass --write (optionally with --dry-run)", flag))
				return
			}
		}
		report, pagePath, pageContent, err := buildCoverageReport(cmd, args[0], artifactRef)
		if err != nil {
			exitWithError(cmd, err)
			return
		}

		if write := getBoolFlag(cmd, "write", false); write {
			dryRun := getBoolFlag(cmd, "dry-run", false)
			if err := writeCoverage(pagePath, pageContent, report, dryRun); err != nil {
				exitWithError(cmd, err)
				return
			}
			if !dryRun {
				outputString(cmd, fmt.Sprintf("coverage updated: %s\n", report.Page))
			}
		}

		for _, page := range report.Unpackaged {
			fmt.Fprintf(os.Stderr, "warning: %s has no teaching package\n", page)
		}

		if getBoolFlag(cmd, "receipt", false) {
			outputString(cmd, receiptBlock(report))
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
			counts := report.Counts
			outputString(cmd, fmt.Sprintf("%s  units=%d ok=%d part=%d gap=%d no_op=%d\n",
				report.Artifact, counts.Units, counts.OK, counts.Part, counts.Gap, counts.NoOp))
			outputString(cmd, fmt.Sprintf("open: %d\n", len(report.Open)))
			if c := report.Concepts; c != nil {
				outputString(cmd, fmt.Sprintf("concepts: %d/%d paged, %d merged, %d inline, %d declined, %d pending\n",
					c.Paged, c.Candidates, c.Merged, c.Inline, c.Declined, c.Pending))
			}
			outputString(cmd, matterLine(report)+"\n")
			for _, u := range report.Units {
				if u.Kind == distill.UnitContainer {
					continue
				}
				outputString(cmd, fmt.Sprintf("  L%5d-%-5d %-8s %-14s %s\n", u.Line, u.End, displayState(u), u.Disposition, u.Title))
			}
		}
	},
}

// buildCoverageReport is the read-only half of the coverage command: it reads
// the artifact and the index page, classifies every unit from the pages'
// citations, and returns the report plus the page path and bytes a writer needs.
func buildCoverageReport(cmd *cobra.Command, pageRef, artifactRef string) (wikiCoverageReport, string, []byte, error) {
	artifact, err := resolveCorpusFile(artifactRef)
	if err != nil {
		return wikiCoverageReport{}, "", nil, err
	}
	source, err := os.ReadFile(artifact) //#nosec G304 -- corpus path resolved under context/
	if err != nil {
		return wikiCoverageReport{}, "", nil, err
	}
	pagePath, err := resolveWikiPage(pageRef)
	if err != nil {
		return wikiCoverageReport{}, "", nil, err
	}
	pageContent, err := os.ReadFile(pagePath) //#nosec G304 G703 -- corpus path resolved under context/wiki/
	if err != nil {
		return wikiCoverageReport{}, "", nil, err
	}

	relArtifact := corpusRelative(artifact)
	pageIDs, cites := coverageCitations(cmd, relArtifact, pagePath)
	ranges, whole := distill.RangesFor(cites, relArtifact)
	if whole > 0 {
		fmt.Fprintf(os.Stderr, "warning: %d citation(s) name no line range and cannot be classified\n", whole)
	}

	units, stats := distill.Parse(string(source), distill.Options{})
	declared := readStructureMatter(pageContent)
	declarations, err := readMatterMap(cmd, units)
	if err != nil {
		return wikiCoverageReport{}, "", nil, err
	}
	for line, m := range declarations {
		declared[line] = m
	}
	dispositions := readStructureDispositions(pageContent)
	overrides, err := readDispositionMap(cmd, units)
	if err != nil {
		return wikiCoverageReport{}, "", nil, err
	}
	for line, d := range overrides {
		dispositions[line] = d
	}
	for i := range units {
		if d, ok := dispositions[units[i].Line]; ok {
			units[i].Disposition = d
		}
		units[i].Matter = declared[units[i].Line]
	}
	units = distill.Classify(units, ranges, string(source))
	units = applyDefaultDispositions(units)
	if stats.Chapterless {
		warnStoredNotConceptual(units)
	}
	rows := matterRows(relArtifact)
	units = distill.ApplyMatter(units, rows)
	units = clearSettledGaps(units)
	counts := distill.Count(units)
	outOfSpan := citationsOutsideUnits(ranges, units)
	for _, c := range outOfSpan {
		fmt.Fprintf(os.Stderr, "warning: citation %s:%d-%d falls outside every unit span\n", c.Ref, c.Start, c.End)
	}

	route := routeFor(stats)
	concepts, cerr := conceptsForWrite(cmd, pageContent, relArtifact)
	if cerr != nil {
		return wikiCoverageReport{}, "", nil, cerr
	}
	report := wikiCoverageReport{
		Page:      corpusRelative(pagePath),
		Artifact:  relArtifact,
		Pages:     pageIDs,
		Route:     route,
		Stats:     stats,
		Counts:    counts,
		Concepts:  concepts,
		Units:     units,
		OutOfSpan: outOfSpan,

		Matter:     distill.CountMatter(units, rows),
		Open:       distill.OpenUnits(units, rows),
		Unpackaged: unpackagedPages(pageIDs),
	}
	return report, pagePath, pageContent, nil
}

// coverageCitations resolves the pages to read and returns their ids and the
// citations they carry. No artifact-wide scan is guessed: every page is a
// document with a path in the report.
func coverageCitations(cmd *cobra.Command, artifact, indexPage string) ([]string, []distill.Citation) {
	var paths []string
	if from := getStringArrayFlag(cmd, "from", false); len(from) > 0 {
		for _, ref := range from {
			if path, err := resolveWikiPage(ref); err == nil {
				paths = append(paths, path)
			}
		}
	} else {
		bld, _, err := contextwiki.LoadWiki(sdtWikiDir)
		if err == nil {
			for _, p := range bld.Pages {
				if strings.Contains(p.Body, artifact) {
					paths = append(paths, p.Path)
				}
			}
		}
	}
	var ids []string
	var cites []distill.Citation
	for _, path := range paths {
		if sameFile(path, indexPage) {
			continue // the index page is the destination, never its own evidence
		}
		data, err := os.ReadFile(path) //#nosec G304 -- corpus path from the wiki walker
		if err != nil {
			continue
		}
		ids = append(ids, corpusRelative(path))
		_, body := contextwiki.SplitFrontmatter(string(data))
		cites = append(cites, distill.ParseCitations(body)...)
	}
	return ids, cites
}

// sameFile compares two paths after resolving them, so a relative and an
// absolute spelling of the index page cannot slip back in as evidence.
func sameFile(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	return errA == nil && errB == nil && absA == absB
}

// resolveWikiPage resolves a wiki page by path, context-relative path, id or
// bare file name.
func resolveWikiPage(ref string) (string, error) {
	clean := filepath.Clean(ref)
	candidates := []string{
		ref,
		filepath.Join(sdtWorkDir, ref),
		filepath.Join(sdtWikiDir, ref+".md"),
		filepath.Join(sdtWikiDir, clean+".md"),
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() { //#nosec G703 -- a page the caller names, only probed for existence
			return candidate, nil
		}
	}
	if bld, _, err := contextwiki.LoadWiki(sdtWikiDir); err == nil {
		if p := bld.Resolve(ref); p != nil {
			return p.Path, nil
		}
	}
	return "", fmt.Errorf("wiki page %q not found under %s/", ref, sdtWikiDir)
}

// readStructureDispositions reads the disposition cell of every `## Structure` row.
func readStructureDispositions(content []byte) map[int]string {
	out := map[int]string{}
	for _, row := range structureRows(content) {
		out[row.line] = row.disposition
	}
	return out
}

// readStructureMatter reads the matter cell of every `## Structure` row.
func readStructureMatter(content []byte) map[int]distill.Matter {
	out := map[int]distill.Matter{}
	for _, row := range structureRows(content) {
		out[row.line] = distill.ParseMatter(row.matter)
	}
	return out
}

type structureRow struct {
	line                       int
	state, disposition, matter string
}

// structureRows reads `- L<n> · title · STATE · disposition · matter` lines.
func structureRows(content []byte) []structureRow {
	var out []structureRow
	_, body := contextwiki.SplitFrontmatter(string(content))
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "- L") {
			continue
		}
		if row, ok := parseStructureLine(line); ok {
			out = append(out, row)
		}
	}
	return out
}

// readDispositionMap reads the `--dispositions` input: a line-keyed map of
// `no-op` / `not-conceptual` that overrides the rows it names. It never sets
// `ok`/`part`, which stay derived from citations, and it is an input, not a
// file kept beside the page.
func readDispositionMap(cmd *cobra.Command, units []distill.Unit) (map[int]string, error) {
	if cmd.Flags().Lookup("dispositions") == nil {
		return nil, nil // a caller other than `coverage` has no such flag
	}
	ref := getStringFlag(cmd, "dispositions", false)
	if ref == "" {
		return nil, nil
	}
	data, err := os.ReadFile(ref) //#nosec G304 -- path named by the caller
	if err != nil {
		return nil, fmt.Errorf("read dispositions %s: %w", ref, err)
	}
	var raw map[string]string
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse dispositions %s: %w", ref, err)
	}
	known := map[int]bool{}
	for _, u := range units {
		if u.Kind != distill.UnitContainer {
			known[u.Line] = true
		}
	}
	out := make(map[int]string, len(raw))
	for key, value := range raw {
		line, err := parseDispositionLine(key)
		if err != nil {
			return nil, err
		}
		if !known[line] {
			return nil, fmt.Errorf("dispositions: L%d names no unit", line)
		}
		if value != distill.DispositionNoOp && value != distill.DispositionNotConceptual {
			return nil, fmt.Errorf("dispositions: L%d value %q must be %s or %s", line, value, distill.DispositionNoOp, distill.DispositionNotConceptual)
		}
		out[line] = value
	}
	return out, nil
}

// parseDispositionLine accepts `L<n>` or `<n>`.
func parseDispositionLine(key string) (int, error) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(key), "L"))
	n, err := strconv.Atoi(trimmed)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("dispositions: key %q is not a line number (use L<n> or <n>)", key)
	}
	return n, nil
}

// structureStates are the classifications a row can carry; they tell a row with
// a matter cell from one written without it.
var structureStates = []string{distill.StateOK, distill.StatePart, distill.StateGap, "CLOSED"}

// parseStructureLine parses one `## Structure` row from the right, so a title
// containing the separator survives. A row without the matter cell reads as
// undeclared.
func parseStructureLine(line string) (structureRow, bool) {
	parts := strings.Split(strings.TrimPrefix(line, "- L"), " · ")
	row := structureRow{}
	if len(parts) >= 5 && slices.Contains(structureStates, parts[len(parts)-3]) {
		row.matter = parts[len(parts)-1]
		parts = parts[:len(parts)-1]
	}
	if len(parts) < 4 {
		return structureRow{}, false
	}
	if _, err := fmt.Sscanf(parts[0], "%d", &row.line); err != nil {
		return structureRow{}, false
	}
	row.disposition = parts[len(parts)-1]
	row.state = parts[len(parts)-2]
	if row.disposition == "—" {
		row.disposition = ""
	}
	return row, true
}

// applyDefaultDispositions fills the disposition a page did not write: GAP/PART
// units are owed, front/back matter is not-conceptual, OK units carry none.
func applyDefaultDispositions(units []distill.Unit) []distill.Unit {
	for i := range units {
		u := &units[i]
		if u.Kind == distill.UnitContainer {
			continue
		}
		switch u.Disposition {
		case "", "—":
			switch {
			case u.Kind == distill.UnitFrontBack:
				u.Disposition = distill.DispositionNotConceptual
			case u.State == distill.StateOK:
				u.Disposition = "—"
			default:
				u.Disposition = distill.DispositionGap
			}
		}
	}
	return units
}

// clearSettledGaps drops a recorded "gap" from an OK unit: it says content is
// owed, and none is. Other recorded dispositions are decisions and stay.
func clearSettledGaps(units []distill.Unit) []distill.Unit {
	for i := range units {
		if units[i].State == distill.StateOK && units[i].Disposition == distill.DispositionGap {
			units[i].Disposition = "—"
		}
	}
	return units
}

// warnStoredNotConceptual names the content sections of a chapterless source
// that are marked not-conceptual. A default once written by --write reads like
// a hand-written mark, so the page is left to its reader.
func warnStoredNotConceptual(units []distill.Unit) {
	for _, u := range units {
		if u.Kind == distill.UnitSection && u.Disposition == distill.DispositionNotConceptual {
			fmt.Fprintf(os.Stderr, "warning: L%d %q is marked not-conceptual in a source without chapters; check it still holds\n", u.Line, u.Title)
		}
	}
}

// citationsOutsideUnits reports citations whose span touches no unit, the sign
// that a page cites the wrong artifact or a stale line range.
func citationsOutsideUnits(ranges []distill.Range, units []distill.Unit) []distill.Range {
	var out []distill.Range
	for _, r := range ranges {
		found := false
		for _, u := range units {
			if r.Start <= u.End && r.End >= u.Line {
				found = true
				break
			}
		}
		if !found {
			out = append(out, r)
		}
	}
	return out
}

// routeFor applies the doctrine's routing test: more than 100 section-level
// headings or more than 2500 body lines is book-scale.
func routeFor(stats distill.Stats) string {
	if stats.Headings23 > 100 || stats.Lines > 2500 {
		return "book-scale"
	}
	return "single-pass"
}

// receiptBlock renders the lines an ingestion receipt quotes for one source.
// The two counts are deliberately separate: route_headings is the levels 2-3
// routing proxy, coverage_units is the levels 1-3 coverage denominator.
func receiptBlock(r wikiCoverageReport) string {
	out := fmt.Sprintf("source: %s\nroute: %s\nroute_headings: %d\nlines: %d\nroute_verdict: pending\ncoverage_units: %d\ncoverage: ok=%d part=%d gap=%d no_op=%d\n",
		r.Artifact, r.Route, r.Stats.Headings23, r.Stats.Lines, r.Counts.Units,
		r.Counts.OK, r.Counts.Part, r.Counts.Gap, r.Counts.NoOp)
	if r.Concepts != nil {
		out += fmt.Sprintf("concepts: candidates=%d paged=%d merged=%d inline=%d declined=%d pending=%d\n",
			r.Concepts.Candidates, r.Concepts.Paged, r.Concepts.Merged, r.Concepts.Inline,
			r.Concepts.Declined, r.Concepts.Pending)
	}
	return out + matterLine(r) + fmt.Sprintf("\nopen: %d\n", len(r.Open)) + receiptReaderCheck + " " + receiptVerdictPending + "\n" +
		receiptSourceReview + " " + receiptVerdictPending + "\n"
}

// displayState is the human classification: a GAP unit that the page has
// dispositioned no-op or not-conceptual is CLOSED, not an open gap.
func displayState(u distill.Unit) string {
	if u.State == distill.StateGap &&
		(u.Disposition == distill.DispositionNoOp || u.Disposition == distill.DispositionNotConceptual) {
		return "CLOSED"
	}
	return u.State
}

// conceptsForWrite resolves the concept-coverage block: from the --inventory
// flag, or from the `from` already recorded on the page. The note is read and
// validated (source match and the counters' identity), never trusted as typed.
// With neither, the page keeps no block.
func conceptsForWrite(cmd *cobra.Command, pageContent []byte, artifact string) (*contextwiki.Concepts, error) {
	ref := getStringFlag(cmd, "inventory", false)
	if ref == "" {
		recorded, present, err := contextwiki.ConceptsBlock(string(pageContent))
		if err != nil {
			return nil, fmt.Errorf("read concepts block: %w", err)
		}
		if !present {
			return nil, nil
		}
		ref = recorded.From
	}
	notePath, err := resolveInventoryNote(ref)
	if err != nil {
		return nil, err
	}
	note, err := readInventoryNote(notePath)
	if err != nil {
		return nil, err
	}
	source := note.artifactSource()
	if source == "" {
		return nil, fmt.Errorf("inventory %s names no refs/ source", ref)
	}
	if source != artifact {
		return nil, fmt.Errorf("inventory %s describes %s, not %s", ref, source, artifact)
	}
	c := note.Inventory
	if sum := c.Paged + c.Merged + c.Inline + c.Declined + c.Pending; sum != c.Candidates {
		return nil, fmt.Errorf("inventory %s does not add up: paged+merged+inline+declined+pending = %d, candidates = %d", ref, sum, c.Candidates)
	}
	return &contextwiki.Concepts{
		From:       corpusRelative(notePath),
		Candidates: c.Candidates,
		Paged:      c.Paged,
		Merged:     c.Merged,
		Inline:     c.Inline,
		Declined:   c.Declined,
		Pending:    c.Pending,
	}, nil
}

// writeCoverage regenerates the coverage block and the ## Structure section.
// Every byte outside those two regions is preserved: the frontmatter splice is
// internal/frontmatter's, the body splice only replaces the section.
func writeCoverage(path string, content []byte, report wikiCoverageReport, dryRun bool) error {
	block, err := frontmatter.Parse(string(content))
	if err != nil {
		return fmt.Errorf("parse frontmatter of %s: %w", path, err)
	}
	value := fmt.Sprintf("  units: %d\n  ok: %d\n  part: %d\n  gap: %d\n  no_op: %d",
		report.Counts.Units, report.Counts.OK, report.Counts.Part, report.Counts.Gap, report.Counts.NoOp)
	newYAML, err := block.Set(wikiCoverageField, value, []string{ctxFrontmatterSources, "tags", ctxFrontmatterRelations})
	if err != nil {
		return err
	}
	if c := report.Concepts; c != nil {
		conceptValue := fmt.Sprintf("  from: %s\n  candidates: %d\n  paged: %d\n  merged: %d\n  inline: %d\n  declined: %d\n  pending: %d",
			c.From, c.Candidates, c.Paged, c.Merged, c.Inline, c.Declined, c.Pending)
		staged, perr := frontmatter.Parse("---\n" + newYAML + "\n---\n")
		if perr != nil {
			return fmt.Errorf("stage coverage block of %s: %w", path, perr)
		}
		newYAML, err = staged.Set("concepts", conceptValue, []string{wikiCoverageField})
		if err != nil {
			return err
		}
	}
	matterValue := matterBlockValue(report.Matter)
	withMatter, perr := frontmatter.Parse("---\n" + newYAML + "\n---\n")
	if perr != nil {
		return fmt.Errorf("stage coverage block of %s: %w", path, perr)
	}
	newYAML, err = withMatter.Set(coverageMatter, matterValue, []string{wikiCoverageField})
	if err != nil {
		return err
	}
	updated := block.ReplaceBody(string(content), newYAML)
	fm, body := contextwiki.SplitFrontmatter(updated)
	body = replaceStructure(body, report.Units)
	if dryRun {
		extra := ""
		if c := report.Concepts; c != nil {
			extra = fmt.Sprintf("concepts:\n  from: %s\n  candidates: %d\n  paged: %d\n  merged: %d\n  inline: %d\n  declined: %d\n  pending: %d\n",
				c.From, c.Candidates, c.Paged, c.Merged, c.Inline, c.Declined, c.Pending)
		}
		if _, werr := fmt.Fprintf(os.Stdout, "--- coverage ---\ncoverage:\n%s\n%smatter:\n%s\n--- structure ---\n%s", strings.TrimPrefix(value, "  "), extra, matterValue, structureSection(report.Units)); werr != nil {
			return werr
		}
		return nil
	}
	info, statErr := os.Stat(path)
	mode := os.FileMode(0o644)
	if statErr == nil {
		mode = info.Mode().Perm()
	}
	_ = mode // writeContextDocFile preserves the current document mode.
	return writeContextDocFile(path, content, fm+body)
}

// replaceStructure replaces the `## Structure` section (to the next level-2
// heading) with the generated unit list, appending the section when absent.
func replaceStructure(body string, units []distill.Unit) string {
	generated := structureSection(units)
	lines := strings.Split(body, "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == "## Structure" {
			start = i
			break
		}
	}
	if start < 0 {
		return strings.TrimRight(body, "\n") + "\n\n" + generated
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "## ") {
			end = i
			break
		}
	}
	out := append([]string{}, lines[:start]...)
	out = append(out, strings.Split(strings.TrimRight(generated, "\n"), "\n")...)
	out = append(out, "")
	out = append(out, lines[end:]...)
	return strings.Join(out, "\n")
}

// structureSection renders one line per unit, grouped by its container.
func structureSection(units []distill.Unit) string {
	var b strings.Builder
	b.WriteString("## Structure\n\n")
	b.WriteString("One line per unit: artifact span · title · classification · disposition · matter.\n")
	b.WriteString("Classification: OK = fully cited, PART = partly cited or matter missing, GAP = open, CLOSED = no-op/not-conceptual.\n")
	for _, u := range units {
		if u.Opens {
			b.WriteString("\n### " + u.Title + "\n\n")
		}
		if u.Kind == distill.UnitContainer {
			continue
		}
		disposition := u.Disposition
		if disposition == "" {
			disposition = "—"
		}
		fmt.Fprintf(&b, "- L%d · %s · %s · %s · %s\n", u.Line, u.Title, displayState(u), disposition, u.Matter)
	}
	return b.String()
}

func init() {
	contextWikiCoverageCmd.Flags().String("artifact", "", "Converted artifact the page represents (required)")
	contextWikiCoverageCmd.Flags().String("inventory", "", "Concept-inventory note to derive the concepts block from (default: the page's recorded from)")
	contextWikiCoverageCmd.Flags().StringArray("from", nil, "Page carrying the citations (repeatable; default: every wiki page citing the artifact)")
	contextWikiCoverageCmd.Flags().String(coverageMatter, "", "With --write, a YAML map of L<n>: none or {kinds: [...], dropped: {kind: reason}} declaring each unit's teaching matter")
	contextWikiCoverageCmd.Flags().Bool("receipt", false, "Print the ingestion receipt's routing block")
	contextWikiCoverageCmd.Flags().Bool("write", false, "Regenerate the coverage block and ## Structure")
	contextWikiCoverageCmd.Flags().Bool("dry-run", false, "With --write, print the result without writing")
	contextWikiCoverageCmd.Flags().String("dispositions", "", "With --write, a YAML map of L<n>: no-op|not-conceptual overriding the Structure rows")
	contextWikiCmd.AddCommand(contextWikiCoverageCmd)
}
