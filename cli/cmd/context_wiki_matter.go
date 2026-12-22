package cmd

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/contextteaching"
	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/distill"
	"github.com/sandrolain/sdt/internal/frontmatter"
)

// ── teaching matter in the coverage record ────────────────────────────────────
//
// A unit declares the matter it holds; the rows that exist are read from the
// teaching packages' spans. The audit counts both and never takes the
// declaration as proof that the matter was extracted.

const (
	coverageMatter      = "matter"
	matterKeyDropped    = "dropped"
	matterKeyUndeclared = "undeclared"
	matterKeyUnpackaged = "unpackaged"
)

// matterBlockKeys are the keys of the index page's `matter:` block, in order.
func matterBlockKeys() []string {
	return append(slices.Clone(contextteaching.MatterKinds), matterKeyDropped, matterKeyUndeclared)
}

// matterValues flattens the counts into the block's keys.
func matterValues(c distill.MatterCounts) map[string]int {
	out := map[string]int{matterKeyDropped: c.Dropped, matterKeyUndeclared: c.Undeclared}
	for _, kind := range contextteaching.MatterKinds {
		out[kind] = c.Kinds[kind]
	}
	return out
}

func matterBlockValue(c distill.MatterCounts) string {
	values := matterValues(c)
	lines := make([]string, 0, len(values))
	for _, k := range matterBlockKeys() {
		lines = append(lines, fmt.Sprintf("  %s: %d", k, values[k]))
	}
	return strings.Join(lines, "\n")
}

// matterLine is the receipt's `matter:` line.
func matterLine(r wikiCoverageReport) string {
	values := matterValues(r.Matter)
	parts := []string{"matter:"}
	for _, k := range matterBlockKeys() {
		parts = append(parts, fmt.Sprintf("%s=%d", k, values[k]))
	}
	parts = append(parts, fmt.Sprintf("%s=%d", matterKeyUnpackaged, len(r.Unpackaged)))
	return strings.Join(parts, " ")
}

func teachingPackageArchived(data []byte) bool {
	block, err := frontmatter.Parse(string(data))
	if err != nil {
		return false
	}
	status, _ := block.Key("status")
	return status == statusArchived
}

// matterRows reads the matter every live teaching package draws from artifact.
func matterRows(artifact string) []distill.MatterRow {
	var out []distill.MatterRow
	// A project with no teaching directory simply has no matter yet: the callback
	// skips what cannot be read, so the walk itself has nothing to report.
	if err := filepath.WalkDir(sdtTeachingDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != sdtMarkdownExt {
			return nil
		}
		data, rerr := os.ReadFile(path) //#nosec G304 G122 -- path from the teaching directory walk
		if rerr != nil {
			return nil
		}
		if teachingPackageArchived(data) {
			return nil
		}
		for _, row := range contextteaching.MatterRows(string(data)) {
			ranges, _ := distill.RangesFor(distill.ParseCitations(row.Span), artifact)
			for _, r := range ranges {
				out = append(out, distill.MatterRow{Kind: row.Kind, Range: r})
			}
		}
		return nil
	}); err != nil {
		fmt.Fprintf(os.Stderr, "warning: reading %s: %v\n", sdtTeachingDir, err)
	}
	return out
}

// unpackagedPages returns the citing pages that owe a teaching package and have
// none. pages are corpus-relative paths.
func unpackagedPages(pages []string) []string {
	bld, _, err := contextwiki.LoadWiki(sdtWikiDir)
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range bld.Pages {
		if !wikiInventoriableType(p.Type) || !slices.Contains(pages, corpusRelative(p.Path)) {
			continue
		}
		if _, ok := (teachingLintEnv{}).PageClaims(p.ID); !ok {
			continue
		}
		packagePath := filepath.Join(sdtTeachingDir, filepath.FromSlash(p.ID)+sdtMarkdownExt)
		data, err := os.ReadFile(packagePath) //#nosec G304 -- path built from the page id
		if err != nil || teachingPackageArchived(data) {
			out = append(out, p.ID)
		}
	}
	sort.Strings(out)
	return out
}

// matterEntry is one value of the `--matter` map: `none`, or kinds and drops.
type matterEntry struct {
	Kinds   []string          `yaml:"kinds"`
	Dropped map[string]string `yaml:"dropped"`
}

// readMatterMap reads the `--matter` input, the line-keyed declaration of each
// unit's matter. Like `--dispositions` it is an input, not a file kept beside
// the page.
func readMatterMap(cmd *cobra.Command, units []distill.Unit) (map[int]distill.Matter, error) {
	if cmd.Flags().Lookup(coverageMatter) == nil {
		return nil, nil // a caller other than `coverage` has no such flag
	}
	ref := getStringFlag(cmd, coverageMatter, false)
	if ref == "" {
		return nil, nil
	}
	data, err := os.ReadFile(ref) //#nosec G304 -- path named by the caller
	if err != nil {
		return nil, fmt.Errorf("read matter %s: %w", ref, err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse matter %s: %w", ref, err)
	}
	known := map[int]bool{}
	for _, u := range units {
		if distill.OwesMatter(u) {
			known[u.Line] = true
		}
	}
	out := make(map[int]distill.Matter, len(raw))
	for key, value := range raw {
		line, err := parseDispositionLine(key)
		if err != nil {
			return nil, fmt.Errorf("matter: %w", err)
		}
		if !known[line] {
			return nil, fmt.Errorf("matter: L%d names no unit that declares matter", line)
		}
		m, err := parseMatterEntry(value)
		if err != nil {
			return nil, fmt.Errorf("matter: L%d: %w", line, err)
		}
		out[line] = m
	}
	return out, nil
}

func parseMatterEntry(value any) (distill.Matter, error) {
	m := distill.Matter{Declared: true}
	if s, ok := value.(string); ok {
		if s != "none" {
			return m, fmt.Errorf("%q is not `none` or a map of kinds and dropped", s)
		}
		return m, nil
	}
	data, err := yaml.Marshal(value)
	if err != nil {
		return m, err
	}
	var entry matterEntry
	if err := yaml.UnmarshalWithOptions(data, &entry, yaml.Strict()); err != nil {
		return m, err
	}
	if len(entry.Kinds) == 0 && len(entry.Dropped) == 0 {
		return m, fmt.Errorf("an empty entry: write `none` to declare no matter")
	}
	m.Kinds = entry.Kinds
	kinds := make([]string, 0, len(entry.Dropped))
	for k := range entry.Dropped {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		m.Dropped = append(m.Dropped, distill.DroppedMatter{Kind: k, Reason: entry.Dropped[k]})
	}
	return m, m.Validate(contextteaching.MatterKinds)
}

// lintOpenMatter names each unit whose declared matter no package row covers.
func lintOpenMatter(b *wikiIssueBuilder, path string, open []distill.OpenUnit) {
	for _, o := range open {
		if len(o.Missing) == 0 {
			continue
		}
		b.add(path, ctxLintWarning, "L%d %q has no package row for declared matter %s: add the package row, or declare the kind dropped with a reason", o.Unit.Line, o.Unit.Title, strings.Join(o.Missing, ", "))
	}
}

// lintWikiMatter checks the matter half of a coverage record: a malformed block,
// undeclared units, pages without a package and counters that no longer match.
func lintWikiMatter(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	for _, p := range pages {
		block, present, err := contextwiki.MatterBlock(p.Frontmatter, matterBlockKeys())
		if !present {
			continue
		}
		if err != nil {
			b.add(p.Path, ctxLintWarning, "matter block is malformed: %v", err)
			continue
		}
		if n := block[matterKeyUndeclared]; n > 0 {
			b.add(p.Path, ctxLintWarning, "%d unit(s) declare no matter: the run is incomplete — declare each with `sdt context wiki coverage --write --matter`", n)
		}
		artifact := coverageArtifactRef(p)
		if artifact == "" {
			continue
		}
		report, _, _, err := buildCoverageReport(contextWikiCoverageCmd, p.Path, artifact)
		if err != nil {
			continue
		}
		for _, page := range report.Unpackaged {
			b.add(p.Path, ctxLintWarning, "%s has no teaching package: the run is incomplete", page)
		}
		lintOpenMatter(b, p.Path, report.Open)
		got := matterValues(report.Matter)
		for _, k := range matterBlockKeys() {
			if block[k] != got[k] {
				b.add(p.Path, ctxLintWarning, "matter block disagrees with the recomputed counters (%s: block %d, recomputed %d) — re-run `sdt context wiki coverage --write`", k, block[k], got[k])
				break
			}
		}
	}
}
