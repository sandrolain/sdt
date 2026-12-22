package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/distill"
	"github.com/sandrolain/sdt/internal/sourceclass"
)

// ── wiki knowledge-graph lint (sdt context wiki lint) ──────────────────────────

// Status aliases shared beyond the wiki lint (context.go default status map).
const (
	ctxWikiStatusDraft  = contextwiki.StatusDraft
	ctxWikiStatusActive = contextwiki.StatusActive
)

// lint priorities for the wiki graph (reuses ctxLintCritical/Warning).
const ctxLintSuggestion = "SUGGESTION"

// Wiki exit codes: 0 clean / 1 warnings / 2 errors.
const (
	exitWikiWarn  = 1
	exitWikiError = 2
)

// wikiIssueBuilder gathers lint findings for one run.
type wikiIssueBuilder struct {
	issues []ctxLintIssue
}

func (b *wikiIssueBuilder) add(path, priority, format string, args ...any) {
	b.issues = append(b.issues, ctxLintIssue{Path: path, Priority: priority, Message: fmt.Sprintf(format, args...)})
}

// lintWikiLint runs all wiki checks across wiki/ and the source dirs.
func lintWikiLint() []ctxLintIssue {
	b := &wikiIssueBuilder{}
	bld := lintWikiLoad(b)
	lintWikiSchema(b, bld.Pages)
	lintWikiDuplicateKeys(b, bld.Pages)
	lintWikiClaims(b, bld.Pages)
	lintWikiClaimFields(b, bld.Pages)
	lintClaimLineage(b, bld.Pages)
	lintSourceClassification(b, bld.Pages)
	for _, p := range bld.Pages {
		// Wiki pages intentionally stay out of lintDoc's corpus route; apply only
		// the cross-kind axes promised to this dedicated loader using the source
		// text the shared rules expect.
		content := p.Frontmatter + "\n" + p.Body
		b.issues = append(b.issues, lintMaturity(p.Path, content, true)...)
		b.issues = append(b.issues, lintVerifiedStamp(p.Path, content)...)
	}
	lintWikiLinks(b, bld)
	lintWikiGraph(b, bld)
	lintWikiBudget(b, bld.Pages)
	lintWikiDepth(b, bld.Pages)
	lintWikiCoverage(b, bld.Pages)
	lintWikiMatter(b, bld.Pages)
	lintWikiConcepts(b, bld.Pages)
	lintWikiMarkdownLD(b, bld.Pages)
	lintWikiMarkers(b)
	lintWikiTerms(b, bld.Pages)
	return b.issues
}

// lintWikiLoad scans context/wiki recursively into a shared contextwiki.Builder
// (pages plus id/title indexes). Wiki subdirectories are allowed
// (wiki/<context>/<slug>.md); each page's FileID is the relative subpath minus
// ".md" (wiki/backend/auth.md → "backend/auth").
func lintWikiLoad(b *wikiIssueBuilder) *contextwiki.Builder {
	bld, errs, werr := contextwiki.LoadWiki(sdtWikiDir)
	if werr != nil {
		if os.IsNotExist(werr) {
			b.add(sdtWikiDir, ctxLintWarning, "directory missing: %s", sdtWikiDir)
		} else {
			b.add(sdtWikiDir, ctxLintCritical, "cannot read wiki directory: %v", werr)
		}
		return bld
	}
	for _, le := range errs {
		b.add(le.Path, ctxLintCritical, "unreadable: %v", le.Err)
	}
	return bld
}

// lintWikiSchema validates frontmatter fields, enums and per-claim citations.
func lintWikiSchema(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	for _, p := range pages {
		switch {
		case p.Kind == "":
			b.add(p.Path, ctxLintCritical, "frontmatter missing `kind: wiki`")
		case p.Kind != contextwiki.Kind:
			b.add(p.Path, ctxLintCritical, "kind %q but must be that of a wiki page", p.Kind)
		}
		switch {
		case p.ID == "":
			b.add(p.Path, ctxLintCritical, "missing mandatory `id` (must equal the file id %q)", p.FileID)
		case p.ID != p.FileID:
			b.add(p.Path, ctxLintCritical, "`id` %q does not match the file id %q", p.ID, p.FileID)
		}
		if p.Title == "" || p.Title == p.FileID && !p.ExplicitTitle() {
			b.add(p.Path, ctxLintCritical, "missing mandatory `title`")
		}
		if p.Summary == "" {
			b.add(p.Path, ctxLintCritical, "missing mandatory `summary`")
		}
		if !contextwiki.Types[p.Type] {
			b.add(p.Path, ctxLintCritical, "unknown `type` %q (use concept|entity|decision|pattern|module)", p.Type)
		}
		if !contextwiki.Statuses[p.Status] {
			b.add(p.Path, ctxLintCritical, "%s", wikiBrokenReason(p.Status))
		}
		if len(p.Tags) == 0 {
			b.add(p.Path, ctxLintCritical, "missing mandatory `tags`")
		}
		if p.Verified != "" && p.Verified != contextwiki.VerifiedTrue && p.Verified != contextwiki.VerifiedFalse {
			b.add(p.Path, ctxLintWarning, "`verified` must be true or false when present, got %q", p.Verified)
		}
		for _, cm := range contextwiki.ClaimRegexp.FindAllStringIndex(p.Body, -1) {
			if !contextwiki.CitationRegexp.MatchString(lineAt(p.Body, cm[0])) {
				b.add(p.Path, ctxLintWarning, "claim %s has no refs/ citation", p.Body[cm[0]:cm[1]])
			}
		}
		// Verify the hash of every body citation against the source archive (the wiki
		// pages are outside the corpus-wide lint, so the check runs here too).
		b.issues = append(b.issues, lintCitationText(p.Path, p.Body)...)
		lintWikiSpans(b, p.Path, p.Body)
		lintWikiQuotations(b, p.Path, p.Body)
		for _, t := range p.Tags {
			if !contextwiki.CleanTag(t) {
				b.add(p.Path, ctxLintWarning, "malformed tag %q (use lowercase a-z 0-9 - /)", t)
			}
		}
	}
}

// wikiBrokenReason explains an out-of-vocabulary status value.
func wikiBrokenReason(status string) string {
	enum := contextwiki.StatusDraft + "|" + contextwiki.StatusActive + "|" + contextwiki.StatusArchived
	if status == "" {
		return "missing `status` (must be " + enum + ")"
	}
	return fmt.Sprintf("status %q is not %s", status, enum)
}

// lintWikiLinks validates closed verbs, relation targets and body wikilinks.
func lintWikiLinks(b *wikiIssueBuilder, bld *contextwiki.Builder) {
	for _, p := range bld.Pages {
		lintWikiRelations(b, p, bld)
		lintWikiBodyLinks(b, p, bld)
	}
	lintWikiTitleUniqueness(b, bld.Pages)
	lintWikiAliases(b, bld.Pages)
}

// lintWikiRelations validates the closed-verb relations block targets.
func lintWikiRelations(b *wikiIssueBuilder, p *contextwiki.Page, bld *contextwiki.Builder) {
	for verb, targets := range p.Relations {
		if verb == "" || !contextwiki.Verbs[verb] {
			b.add(p.Path, ctxLintCritical, "relation verb %q is outside the closed vocabulary", verb)
			continue
		}
		for _, t := range targets {
			m := contextwiki.LinkRegexp.FindStringSubmatch(t)
			if m == nil {
				b.add(p.Path, ctxLintWarning, "relation %s target %q is not a [[id|label]] link", verb, t)
				continue
			}
			if bld.Resolve(strings.TrimSpace(m[1])) == nil {
				b.add(p.Path, ctxLintWarning, "relation %s targets missing page %q", verb, strings.TrimSpace(m[1]))
			}
		}
	}
}

// lintWikiBodyLinks validates the [[...]] occurrences in the page body.
func lintWikiBodyLinks(b *wikiIssueBuilder, p *contextwiki.Page, bld *contextwiki.Builder) {
	for _, l := range p.Links {
		if l.Verb != "" && !contextwiki.Verbs[l.Verb] {
			b.add(p.Path, ctxLintCritical, "body link verb %q is outside the closed vocabulary", l.Verb)
			continue
		}
		if l.Verb != "" && l.Target == "" {
			b.add(p.Path, ctxLintWarning, "typed link %q has no target title", l.Raw)
			continue
		}
		if l.Verb == "" && strings.HasPrefix(l.Target, "http") {
			continue // external URL
		}
		switch {
		case len(bld.ByTitle[l.Target]) > 1:
			b.add(p.Path, ctxLintCritical, "link target %q is ambiguous (%d pages share the title)", l.Target, len(bld.ByTitle[l.Target]))
		case len(bld.ByTitle[l.Target]) == 1, bld.ByID[l.Target] != nil:
		default:
			b.add(p.Path, ctxLintWarning, "broken link %q (no page with id or title %q)", l.Raw, l.Target)
		}
	}
}

// lintWikiDuplicateKeys flags a top-level frontmatter key repeated in one page.
// The single-value readers keep the first occurrence and drop the rest, so the
// page cannot be read the way it is written; that is a fact about the document,
// hence CRITICAL, reported without touching the parse.
func lintWikiDuplicateKeys(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	for _, p := range pages {
		for _, dup := range contextwiki.DuplicateFrontmatterKeys(p.Frontmatter) {
			b.add(p.Path, ctxLintCritical, "duplicate frontmatter key `%s` %s", dup.Key, ctxLineList(dup.Lines))
		}
	}
}

// claimAnchor is one `{#claim-N}` occurrence with its 1-based file line.
type claimAnchor struct {
	Number int
	Line   int
}

// claimAnchors reads a page's claim anchors with file line numbers. The body
// starts after the frontmatter block, so the offset's newline count is shifted by
// the block's own line span.
func claimAnchors(p *contextwiki.Page) []claimAnchor {
	base := strings.Count(p.Frontmatter, "\n") + 1
	var anchors []claimAnchor
	for _, loc := range contextwiki.ClaimRegexp.FindAllStringIndex(p.Body, -1) {
		text := strings.TrimSuffix(strings.TrimPrefix(p.Body[loc[0]:loc[1]], "{#claim-"), "}")
		n, err := strconv.Atoi(text)
		if err != nil {
			continue
		}
		anchors = append(anchors, claimAnchor{
			Number: n,
			Line:   base + strings.Count(p.Body[:loc[0]], "\n"),
		})
	}
	return anchors
}

// lintWikiClaims flags a claim anchor repeated within one page (CRITICAL: a
// citation to that number is ambiguous) and a claim that carries no stable id
// (WARNING: an item cites the id, so a claim without one cannot be referenced
// safely). A hole in the numbering is legal: deleting a claim leaves its number
// unused, and renumbering to close the hole would move every later anchor.
func lintWikiClaims(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	for _, p := range pages {
		byNumber := map[int][]int{}
		var order []int
		for _, a := range claimAnchors(p) {
			if _, known := byNumber[a.Number]; !known {
				order = append(order, a.Number)
			}
			byNumber[a.Number] = append(byNumber[a.Number], a.Line)
		}
		for _, n := range order {
			if lines := byNumber[n]; len(lines) > 1 {
				b.add(p.Path, ctxLintCritical, "duplicate claim anchor {#claim-%d} %s", n, ctxLineList(lines))
			}
		}
		// An id is page-scoped: an item cites `<page-id>#c-…`, so the same id on
		// two pages is not ambiguous. Twice on one page is.
		byID := map[string][]int{}
		var idOrder []string
		for _, c := range p.Claims() {
			if c.ID == "" {
				b.add(p.Path, ctxLintWarning, "claim {#claim-%d} carries no stable id; add `<!-- c-… -->` beside the anchor (an item cites the id, not the number)", c.Number)
				continue
			}
			if _, known := byID[c.ID]; !known {
				idOrder = append(idOrder, c.ID)
			}
			byID[c.ID] = append(byID[c.ID], c.Line)
		}
		for _, id := range idOrder {
			if lines := byID[id]; len(lines) > 1 {
				b.add(p.Path, ctxLintCritical, "duplicate claim id %s %s", id, ctxLineList(lines))
			}
		}
	}
}

// lintWikiClaimFields checks the mechanism and counter-case fields of a claim.
// They are mandatory on a concept or pattern page and optional elsewhere. A field
// states its reason and cites the span it comes from, or it is the explicit
// `n/a — <reason>` form. A field without either is a WARNING, because a
// brief pins its digest and teaches from it.
func lintWikiClaimFields(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	for _, p := range pages {
		for _, c := range p.Claims() {
			fields := []struct {
				name, text string
				cited      bool
			}{
				{contextwiki.FieldMechanism, c.Mechanism, c.MechanismCited},
				{contextwiki.FieldCounterCase, c.CounterCase, c.CounterCaseCited},
			}
			for _, f := range fields {
				if f.text == "" {
					// A concept or pattern claim states why it holds and where it
					// fails, or says in `n/a — <reason>` that neither applies; an
					// entity or decision page indexes something that is not a claim
					// to teach from, so the fields stay optional there.
					if wikiInventoriableType(p.Type) {
						b.add(p.Path, ctxLintWarning, "claim {#claim-%d} has no %s (state it with a refs/ citation, or `n/a — <reason>`)", c.Number, f.name)
					}
					continue
				}
				if na, reason := contextwiki.FieldNotApplicable(f.text); na {
					if reason == "" {
						b.add(p.Path, ctxLintWarning, "claim {#claim-%d} marks its %s `n/a` without a reason", c.Number, f.name)
					}
					continue
				}
				if !f.cited {
					b.add(p.Path, ctxLintWarning, "claim {#claim-%d} has a %s with no refs/ citation", c.Number, f.name)
				}
			}
		}
	}
}

// termEntry is one line of a page's `## Terms` section: the term, the claim that
// defines it, and what the entry is missing. One parser serves the lint and the
// glossary, so the check and the index can never disagree.
type termEntry struct {
	Line    int
	Term    string
	Anchor  int
	ClaimID string
	Span    string
	Text    string
	Missing []string
}

// termSection returns the body of a page's `## Terms` section, or "" when the page
// carries none. The section ends at the next `##` heading.
func termSection(body string) string {
	lines := strings.Split(body, "\n")
	start := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "## Terms" {
			start = i + 1
			continue
		}
		if start >= 0 && strings.HasPrefix(trimmed, "## ") {
			return strings.Join(lines[start:i], "\n")
		}
	}
	if start >= 0 {
		return strings.Join(lines[start:], "\n")
	}
	return ""
}

// termLeadRe matches the term itself: the first bold segment of an entry, which
// follows the anchor and id the way a Claims list writes its number.
var termLeadRe = regexp.MustCompile(`\*\*(.+?)\*\*`)

// termAnchorRe matches the claim anchor an entry cites.
var termAnchorRe = regexp.MustCompile(`\{#claim-([0-9]+)\}`)

// termSpanRe matches the source span an entry restates.
var termSpanRe = regexp.MustCompile(`refs/[A-Za-z0-9_./-]+@[0-9a-f]{6,}(?::[0-9]+(?:-[0-9]+)?)?`)

// parseTermEntries reads a page body's `## Terms` entries in document order, with the
// parts each one is missing. A page with no section yields none.
func parseTermEntries(body string) []termEntry {
	var entries []termEntry
	base := 0
	for i, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == "## Terms" {
			base = i + 1
			break
		}
	}
	section := termSection(body)
	if section == "" {
		return nil
	}
	for i, line := range strings.Split(section, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "- ") && !strings.HasPrefix(trimmed, "* ") {
			continue
		}
		if contextwiki.IsClaimFieldLine(line) {
			continue
		}
		entry := termEntry{Line: base + i + 1, Text: trimmed}
		if match := termLeadRe.FindStringSubmatch(trimmed); match != nil {
			entry.Term = strings.TrimSpace(match[1])
		} else {
			entry.Missing = append(entry.Missing, "no term")
		}
		if match := termAnchorRe.FindStringSubmatch(trimmed); match != nil {
			anchor, convErr := strconv.Atoi(match[1])
			if convErr != nil {
				entry.Missing = append(entry.Missing, "an unreadable claim anchor")
			} else {
				entry.Anchor = anchor
			}
		} else {
			entry.Missing = append(entry.Missing, "no claim anchor")
		}
		if id := contextwiki.ClaimIDRegexp.FindStringSubmatch(trimmed); id != nil {
			entry.ClaimID = id[1]
		} else {
			entry.Missing = append(entry.Missing, "no stable id")
		}
		if span := termSpanRe.FindString(trimmed); span != "" {
			entry.Span = span
		} else {
			entry.Missing = append(entry.Missing, "no source span")
		}
		entries = append(entries, entry)
	}
	return entries
}

// lintWikiTerms enforces the mechanical half of the "no undefined term" rule
// (instructions/wiki.md, Page contract): an entry in a page's `## Terms` section is
// a claim, with its anchor, its stable id and the span it restates. A page with no
// section is not a finding: the rule asks for a definition where a term appears, and
// no check can see that.
func lintWikiTerms(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	for _, p := range pages {
		for _, entry := range parseTermEntries(p.Body) {
			for _, missing := range entry.Missing {
				b.add(p.Path, ctxLintWarning, "term entry carries %s: %s", missing, truncateLintText(entry.Text))
			}
		}
	}
}

// lintSourceClassification checks what a page inherits from its sources: the
// strictest classification wins, a page may be stricter than its sources but
// never weaker, and a mixed set must be stated instead of flattened silently.
func lintSourceClassification(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	for _, p := range pages {
		inherited := sourceclass.ForSources(p.Sources)
		declared := parseFrontmatterField(p.Frontmatter, "classification")
		license := parseFrontmatterField(p.Frontmatter, "license")
		for _, finding := range sourceclass.CheckPage(declared, license, inherited) {
			b.add(p.Path, ctxLintWarning, "%s", finding)
		}
	}
}

// claimLineageEntry is one `claim_lineage` record: a claim that no longer exists
// and what became of it. The block is written only where an event happened.
type claimLineageEntry struct {
	From    string   `yaml:"from"`
	Outcome string   `yaml:"outcome"`
	Into    []string `yaml:"into"`
}

// claimLineageDoc reads the optional block off a page's frontmatter.
type claimLineageDoc struct {
	ClaimLineage []claimLineageEntry `yaml:"claim_lineage"`
}

// ctxClaimOutcomeRetired is the lineage outcome that ends a claim with no
// successor; split and merged name theirs.
const ctxClaimOutcomeRetired = "retired"

// ctxClaimLineageOutcomes is the closed vocabulary of a claim's fate.
var ctxClaimLineageOutcomes = []string{"split", "merged", ctxClaimOutcomeRetired}

// lintClaimLineageEntry validates one lineage record against the live ids.
func lintClaimLineageEntry(b *wikiIssueBuilder, path string, e claimLineageEntry, live map[string]bool) {
	if e.From == "" {
		b.add(path, ctxLintWarning, "`claim_lineage` entry names no `from` id")
		return
	}
	if !containsItem(ctxClaimLineageOutcomes, e.Outcome) {
		b.add(path, ctxLintWarning, "`claim_lineage` outcome %q is not one of %s", e.Outcome, strings.Join(ctxClaimLineageOutcomes, ", "))
	}
	if live[e.From] {
		b.add(path, ctxLintWarning, "`claim_lineage` names %s as gone, but the claim is still live", e.From)
	}
	if e.Outcome == ctxClaimOutcomeRetired && len(e.Into) > 0 {
		b.add(path, ctxLintWarning, "`claim_lineage` retires %s but names successors", e.From)
	}
	if e.Outcome != ctxClaimOutcomeRetired && len(e.Into) == 0 {
		b.add(path, ctxLintWarning, "`claim_lineage` %s %s names no successor", e.Outcome, e.From)
	}
	for _, into := range e.Into {
		if !live[into] {
			b.add(path, ctxLintWarning, "`claim_lineage` successor %s does not resolve to a live claim", into)
		}
	}
}

// lintClaimLineage validates the optional `claim_lineage` block: a retired id is
// not live any more, a split or merged id names its successors, and every
// successor resolves. Absence is the normal case and is silent.
func lintClaimLineage(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	live := map[string]bool{}
	for _, p := range pages {
		for _, c := range p.Claims() {
			if c.ID != "" {
				live[c.ID] = true
			}
		}
	}
	for _, p := range pages {
		if !strings.Contains(p.Frontmatter, "claim_lineage:") {
			continue
		}
		var doc claimLineageDoc
		if err := yaml.Unmarshal([]byte(p.Frontmatter), &doc); err != nil {
			b.add(p.Path, ctxLintWarning, "`claim_lineage` does not parse: %v", err)
			continue
		}
		for _, e := range doc.ClaimLineage {
			lintClaimLineageEntry(b, p.Path, e, live)
		}
	}
}

// ctxLineList renders cited file lines as a reader says them: "at line 7",
// "at lines 7 and 9", "at lines 7, 9 and 12".
func ctxLineList(lines []int) string {
	if len(lines) == 0 {
		return ""
	}
	parts := make([]string, len(lines))
	for i, n := range lines {
		parts[i] = strconv.Itoa(n)
	}
	if len(parts) == 1 {
		return "at line " + parts[0]
	}
	return "at lines " + strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// lintWikiTitleUniqueness flags duplicate explicit titles across wiki pages.
func lintWikiTitleUniqueness(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	seen := map[string]bool{}
	for _, p := range pages {
		if !p.ExplicitTitle() {
			continue
		}
		ttl := strings.TrimSpace(p.Title)
		if seen[ttl] {
			b.add(p.Path, ctxLintCritical, "duplicate title %q across wiki pages", ttl)
		}
		seen[ttl] = true
	}
}

// lintWikiAliases keeps a concept's other names checkable: one alias belongs to
// one page. A repeat on one page is that page's defect; a claim shared by two
// pages is exactly the collision "one concept, one page" exists to catch, and so
// is critical like a duplicate title. An alias equal to another page's title or
// id is a naming collision rather than a broken page — a warning, with a lint of
// the same weight as any other cross-kind clash.
func lintWikiAliases(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	names := map[string]string{} // normalised title/id → the page that owns it
	for _, p := range pages {
		for _, name := range []string{p.Title, p.ID} {
			if k := contextwiki.NormalizeAlias(name); k != "" {
				names[k] = p.Path
			}
		}
	}
	owner := map[string]string{} // normalised alias → the page that claimed it
	for _, p := range pages {
		local := map[string]bool{}
		for _, raw := range p.Aliases {
			alias := strings.TrimSpace(raw)
			key := contextwiki.NormalizeAlias(raw)
			if key == "" {
				b.add(p.Path, ctxLintWarning, "empty `aliases` entry")
				continue
			}
			if local[key] {
				b.add(p.Path, ctxLintCritical, "duplicate alias %q on this page", alias)
				continue
			}
			local[key] = true
			if prev, ok := owner[key]; ok {
				b.add(p.Path, ctxLintCritical, "alias %q is already claimed by %s", alias, prev)
				continue
			}
			owner[key] = p.Path
			if other, ok := names[key]; ok && other != p.Path {
				b.add(p.Path, ctxLintWarning, "alias %q is another page's title or id (%s)", alias, other)
			}
		}
	}
}

// lintWikiGraph checks orphans, depends_on cycles and supersede semantics.
func lintWikiGraph(b *wikiIssueBuilder, bld *contextwiki.Builder) {
	inbound := bld.Inbound()
	for _, p := range bld.Pages {
		if p.Active() && len(inbound[p.ID]) == 0 {
			b.add(p.Path, ctxLintSuggestion, "orphan page: no inbound relations/wikilinks from active pages")
		}
	}
	for path := range bld.Cycles() {
		b.add(path, ctxLintCritical, "depends_on cycle detected (page participates in a dependency loop)")
	}
	for _, p := range bld.Pages {
		lintWikiSupersedes(b, p, bld, inbound)
	}
}

// lintWikiSupersedes checks supersede semantics against the target page state.
func lintWikiSupersedes(b *wikiIssueBuilder, p *contextwiki.Page, bld *contextwiki.Builder, inbound map[string][]string) {
	for _, t := range p.Relations["supersedes"] {
		m := contextwiki.LinkRegexp.FindStringSubmatch(t)
		if m == nil {
			continue
		}
		tgt := bld.Resolve(strings.TrimSpace(m[1]))
		if tgt == nil {
			continue
		}
		if tgt.Active() {
			b.add(p.Path, ctxLintWarning, "supersedes %q but target is still active", tgt.ID)
		}
		if tgt.Status == contextwiki.StatusArchived && len(inbound[tgt.ID]) > 0 {
			b.add(p.Path, ctxLintWarning, "archived superseded page %q still has inbound relations", tgt.ID)
		}
	}
}

// lintWikiBudget flags pages over the frozen concept budget as a split signal.
func lintWikiBudget(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	for _, p := range pages {
		// A source's index page carries the coverage record's `## Structure`
		// list — one line per unit — so its length is the source's, never a
		// concept's; the concept budget does not apply to it (wiki.md, *The
		// coverage record*). A block that does not parse is lintWikiCoverage's
		// finding, not a reason to apply the line budget here.
		_, hasCoverage, covErr := contextwiki.CoverageBlock(p.Frontmatter)
		if !hasCoverage && covErr == nil && p.LineCount > contextwiki.BudgetLines {
			b.add(p.Path, ctxLintWarning, "page is %d lines (budget ~%d; counted as `sdt read --count`): over budget → split", p.LineCount, contextwiki.BudgetLines)
		}
		if p.ClaimCount > contextwiki.BudgetClaims {
			b.add(p.Path, ctxLintWarning, "page has %d claims (budget ~%d): over budget → split", p.ClaimCount, contextwiki.BudgetClaims)
		}
	}
}

// Density floor for a distilled concept page. The concept budget is a ceiling;
// without a floor a 7-claim, 40-word page passes every check while carrying one
// umbrella concept. The numbers are calibrated on the 2026-10-19 pages (11-16
// claims, 64-89 summary words) and are a SUGGESTION, never a target to pad.
const (
	wikiTypeConcept          = "concept"
	wikiTypePattern          = "pattern"
	wikiTypeEntity           = "entity"
	wikiDepthMinClaims       = 8
	wikiDepthMinSummaryWords = 50
)

// wikiInventoriableType reports whether a page can be named as an inventory
// target: a concept page and a pattern page both carry claims a candidate can be
// distilled into. An entity page indexes a source, not a claim, so it stays out.
func wikiInventoriableType(t string) bool {
	return t == wikiTypeConcept || t == wikiTypePattern
}

// lintWikiDepth flags a concept page below the density floor. Index pages (a
// coverage block) and non-concept pages are exempt: the floor is about the
// knowledge layer, not source frames or maps.
func lintWikiDepth(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	for _, p := range pages {
		if p.Type != wikiTypeConcept {
			continue
		}
		if _, hasCoverage, covErr := contextwiki.CoverageBlock(p.Frontmatter); hasCoverage || covErr != nil {
			continue
		}
		if p.ClaimCount < wikiDepthMinClaims {
			b.add(p.Path, ctxLintSuggestion, "page has %d claim(s); the density floor is %d — the concept inventory expects more", p.ClaimCount, wikiDepthMinClaims)
		}
		if words := wikiSummaryWords(p.Body); words < wikiDepthMinSummaryWords {
			b.add(p.Path, ctxLintSuggestion, "summary is %d word(s); the density floor is %d — restate the knowledge, do not name the topic", words, wikiDepthMinSummaryWords)
		}
	}
}

// wikiSummaryWords counts the words of the page's `## Summary` section. A
// missing section is 0, so the finding names the absence instead of skipping it.
func wikiSummaryWords(body string) int {
	in := false
	var b strings.Builder
	for _, line := range strings.Split(body, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "## ") {
			if in {
				break
			}
			if trim == "## Summary" {
				in = true
			}
			continue
		}
		if in {
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	return len(strings.Fields(b.String()))
}

// lintWikiCoverage checks the countable half of a book-scale run's coverage
// record: a malformed block, a sum that does not match `units`, and a non-zero
// gap. A page with no block is not a finding — whether a source was book-scale
// is the declared route's job (ingestion.md, Ingestion receipt), not a shape the
// tool can infer.
func lintWikiCoverage(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	for _, p := range pages {
		c, present, err := contextwiki.CoverageBlock(p.Frontmatter)
		if !present {
			continue
		}
		if err != nil {
			b.add(p.Path, ctxLintWarning, "coverage block is malformed: %v", err)
			continue
		}
		if sum := c.OK + c.Part + c.Gap + c.NoOp; sum != c.Units {
			b.add(p.Path, ctxLintWarning, "coverage does not add up: ok+part+gap+no_op = %d, units = %d", sum, c.Units)
		}
		if c.Gap > 0 {
			b.add(p.Path, ctxLintWarning, "coverage leaves %d unit(s) as gap: the run is incomplete — distil them or disposition them", c.Gap)
		}
		// The block is a claim about the artifact as it is now. A claim edit
		// that narrowed a citation span opens a gap the block cannot see, so the
		// counters are recomputed and a disagreement is reported instead of
		// leaving `gap: 0` standing over uncited units.
		if artifact := coverageArtifactRef(p); artifact != "" {
			report, _, _, err := buildCoverageReport(contextWikiCoverageCmd, p.Path, artifact)
			if err == nil {
				if msg := coverageMismatch(c, report.Counts); msg != "" {
					b.add(p.Path, ctxLintWarning, "%s", msg)
				}
				if n := owedPartCount(report.Open); n > 0 {
					b.add(p.Path, ctxLintWarning, "coverage leaves %d unit(s) as PART with content still owed: cite the rest of each, or disposition them no-op or not-conceptual", n)
				}
			}
		}
	}
}

// owedPartCount counts the PART units still owed text. A unit whose matter is
// missing is reported by lintWikiMatter, so it is left out here.
func owedPartCount(open []distill.OpenUnit) int {
	n := 0
	for _, o := range open {
		if o.Unit.State == distill.StatePart && len(o.Missing) == 0 {
			n++
		}
	}
	return n
}

// coverageMismatch names the disagreement between a page's coverage block and
// the counters recomputed from the citations, or "" when they agree.
func coverageMismatch(c contextwiki.Coverage, got distill.Counts) string {
	if got == (distill.Counts{Units: c.Units, OK: c.OK, Part: c.Part, Gap: c.Gap, NoOp: c.NoOp}) {
		return ""
	}
	return fmt.Sprintf("coverage block disagrees with the recomputed counters: block units=%d ok=%d part=%d gap=%d no_op=%d, recomputed units=%d ok=%d part=%d gap=%d no_op=%d — re-run `sdt context wiki coverage --write`",
		c.Units, c.OK, c.Part, c.Gap, c.NoOp, got.Units, got.OK, got.Part, got.Gap, got.NoOp)
}

// coverageArtifactRef returns the converted artifact a page's coverage block
// describes: the first converted-source entry among its links and sources, or
// "" when the page names none (a block without an artifact cannot be checked).
func coverageArtifactRef(p *contextwiki.Page) string {
	for _, ref := range p.Sources {
		if strings.HasPrefix(ref, "refs/converted/") {
			return ref
		}
	}
	// A page may name the artifact only in `links`; the raw frontmatter is the
	// one place both lists are visible as text.
	for _, line := range strings.Split(p.Frontmatter, "\n") {
		ref := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		if strings.HasPrefix(ref, "refs/converted/") {
			return ref
		}
	}
	return ""
}

// lintWikiConcepts checks the concept half of a book-scale run's coverage
// record: a malformed block, the counters' identity, a pending candidate, a
// `from` note that cannot be read, and counters that disagree with that note.
// A page with no block is not a finding.
func lintWikiConcepts(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	for _, p := range pages {
		c, present, err := contextwiki.ConceptsBlock(p.Frontmatter)
		if !present {
			continue
		}
		if err != nil {
			b.add(p.Path, ctxLintWarning, "concepts block is malformed: %v", err)
			continue
		}
		if sum := c.Paged + c.Merged + c.Inline + c.Declined + c.Pending; sum != c.Candidates {
			b.add(p.Path, ctxLintWarning, "concepts do not add up: paged+merged+inline+declined+pending = %d, candidates = %d", sum, c.Candidates)
		}
		if c.Pending > 0 {
			b.add(p.Path, ctxLintWarning, "concept coverage leaves %d candidate(s) pending: the run is incomplete — page, inline or decline them", c.Pending)
		}
		notePath, nerr := resolveInventoryNote(c.From)
		if nerr != nil {
			b.add(p.Path, ctxLintWarning, "concepts from %q: %v", c.From, nerr)
			continue
		}
		note, nerr := readInventoryNote(notePath)
		if nerr != nil {
			b.add(p.Path, ctxLintWarning, "concepts from %q is unreadable: %v", c.From, nerr)
			continue
		}
		if diffs := conceptCounterDiffs(c, note.Inventory); len(diffs) > 0 {
			b.add(p.Path, ctxLintWarning, "concepts block disagrees with %s: %s", c.From, strings.Join(diffs, ", "))
		}
	}
}

// conceptCounterDiffs names every counter the block and the note disagree on.
func conceptCounterDiffs(c contextwiki.Concepts, n inventoryCounts) []string {
	pairs := []struct {
		name string
		got  int
		want int
	}{
		{"candidates", c.Candidates, n.Candidates},
		{"paged", c.Paged, n.Paged},
		{"merged", c.Merged, n.Merged},
		{"inline", c.Inline, n.Inline},
		{"declined", c.Declined, n.Declined},
		{taskFileStatusPending, c.Pending, n.Pending},
	}
	var diffs []string
	for _, p := range pairs {
		if p.got != p.want {
			diffs = append(diffs, fmt.Sprintf("%s=%d (note %d)", p.name, p.got, p.want))
		}
	}
	return diffs
}

// lintWikiMarkdownLD validates optional markdown-ld JSON blocks.
func lintWikiMarkdownLD(b *wikiIssueBuilder, pages []*contextwiki.Page) {
	for _, p := range pages {
		if !p.HasLD && !strings.Contains(p.Body, "\"@context\"") && !strings.Contains(p.Body, "\"@type\"") {
			continue
		}
		var v any
		if err := json.Unmarshal([]byte(markdownLDJSON(p.Body)), &v); err != nil {
			b.add(p.Path, ctxLintWarning, "markdown-ld JSON is not well-formed")
			continue
		}
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if name, ok := m["name"].(string); ok && name != "" && name != p.Title {
			b.add(p.Path, ctxLintWarning, "markdown-ld name %q does not match title %q", name, p.Title)
		}
	}
}

var ctxWikiMarkdownLDPrag = regexp.MustCompile(`<!--\s*markdown-ld\s*-->`)

// lintWikiMarkers validates the immutable source dirs that carry a required
// marker (ingestion/ pending, kind: reference). Archived sources are deliberately excluded
// from lint: it holds large immutable external captures that are not required
// to follow the marker contract.
func lintWikiMarkers(b *wikiIssueBuilder) {
	dirs := []struct {
		dir, wantStatus string
	}{
		{sdtIngestionDir, contextwiki.MarkerPending},
	}
	for _, d := range dirs {
		entries, err := os.ReadDir(d.dir)
		if err != nil {
			if os.IsNotExist(err) {
				b.add(d.dir, ctxLintWarning, "directory missing: %s", d.dir)
				continue
			}
			b.add(d.dir, ctxLintCritical, "cannot read %s: %v", d.dir, err)
			continue
		}
		for _, e := range entries {
			if e.IsDir() || filepath.Ext(e.Name()) != sdtMarkdownExt {
				continue
			}
			f := filepath.Join(d.dir, e.Name())
			p, err := contextwiki.ParsePage(d.dir, f)
			if err != nil {
				b.add(f, ctxLintCritical, "unreadable: %v", err)
				continue
			}
			base := filepath.Base(d.dir)
			if p.Kind != contextwiki.KindReference {
				b.add(f, ctxLintCritical, "marker `kind` %q must be %q in %s/", p.Kind, contextwiki.KindReference, base)
			}
			if p.Status != d.wantStatus {
				b.add(f, ctxLintCritical, "marker `status` %q must be %q in %s/", p.Status, d.wantStatus, base)
			}
		}
	}
}

// lineAt returns the content of the line containing byte offset i.
func lineAt(s string, i int) string {
	start := strings.LastIndex(s[:i], "\n") + 1
	end := strings.Index(s[i:], "\n")
	if end < 0 {
		end = len(s)
	} else {
		end = i + end
	}
	return s[start:end]
}

// markdownLDJSON locates the markdown-ld pragma and returns the outermost
// balanced JSON object from just past it; without a pragma it scans the whole
// body (gated by an @context/@type hint in the caller).
func markdownLDJSON(body string) string {
	from := 0
	if m := ctxWikiMarkdownLDPrag.FindStringIndex(body); m != nil {
		from = m[1]
	}
	return extractJSONAt(body, from)
}

// extractJSONAt scans s from the given byte offset for the first '{' and
// returns the outermost balanced JSON object; falls back to trimmed s.
func extractJSONAt(s string, from int) string {
	i := strings.Index(s[from:], "{")
	if i < 0 {
		return s
	}
	i += from
	s = s[i:]
	depth := 0
	for j, r := range s {
		switch r {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[:j+1]
			}
		}
	}
	return s
}

var contextWikiLintCmd = &cobra.Command{
	Use:   projectStepLint,
	Short: "Validate the wiki knowledge graph and source markers",
	Long: `Validate the knowledge pipeline: wiki/ pages (schema, closed relation
verbs, link resolution, unique titles, depends_on cycles, supersede semantics,
claim citations, tags, concept budget, optional markdown-ld JSON), plus the
immutable source markers under ingestion/ (status: pending). refs/ is excluded
from lint (immutable external captures).

wiki/ is scanned recursively (wiki/<context>/<slug>.md allowed): a page's id
must equal its relative subpath minus ".md" (wiki/backend/auth.md → id:
backend/auth).

Exit codes: 0 clean, 1 warnings only, 2 errors.

Examples:
  sdt context wiki lint
  sdt context wiki lint --format json`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		resetCtxRefDigestCache()
		issues := lintWikiLint()
		if issues == nil {
			issues = []ctxLintIssue{}
		}
		sort.Slice(issues, func(i, j int) bool {
			if issues[i].Priority != issues[j].Priority {
				prio := map[string]int{ctxLintCritical: 0, ctxLintWarning: 1, ctxLintSuggestion: 2}
				return prio[issues[i].Priority] < prio[issues[j].Priority]
			}
			return issues[i].Path < issues[j].Path
		})
		switch getFormat(cmd) {
		case fmtJSON:
			out, err := json.MarshalIndent(issues, "", "  ")
			exitWithError(cmd, err)
			outputBytes(cmd, out)
		case fmtYAML:
			out, err := yaml.Marshal(issues)
			exitWithError(cmd, err)
			outputBytes(cmd, out)
		default:
			for _, it := range issues {
				outputString(cmd, it.String()+"\n")
			}
		}
		errCount, warnCount := 0, 0
		for _, it := range issues {
			switch it.Priority {
			case ctxLintCritical:
				errCount++
			case ctxLintWarning:
				warnCount++
			}
		}
		if errCount > 0 {
			exit(exitWikiError)
			return
		}
		if warnCount > 0 {
			exit(exitWikiWarn)
		}
	},
}

var contextWikiCmd = &cobra.Command{
	Use:   ctxTypeWiki,
	Short: "Knowledge graph operations (wiki lint)",
	Long: `Knowledge-pipeline commands for the wiki/ knowledge graph under context/.

  lint       recursive schema/graph validation plus the source markers
  units      the heading/unit spans of an artifact
  coverage   the citation coverage record and receipt block
  inventory  concept-inventory counters, rows and scope
  claims     broad citation spans
  reference  the conditional reference bridge
  frontier   the read-only graph frontier score
  orphans    concept pages with no relation and no index link
  comprehension  the two-page-per-book sample
  audit      the generated receipt with page/claim and inventory totals
  receipt    receipt lint`,
}

func init() {
	contextWikiCmd.AddCommand(contextWikiLintCmd)
	contextCmd.AddCommand(contextWikiCmd)
}
