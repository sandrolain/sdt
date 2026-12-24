// Package contextteaching reads and checks the `teaching` kind: the author-facing
// matter of one wiki concept (a package at `teaching/<concept-id>.md`) and the
// shared case documents it points to (`teaching/cases/<source-unit>.md`).
//
// The package is pure: it takes a document's text and an Env that answers the two
// questions only the corpus can answer (which claims a page holds, which cases a
// case document holds). The lint verb in the CLI supplies the Env. Nothing here
// can see wording, so it cannot tell a quotation from a re-expression; that
// judgement belongs to the review gates the instructions name.
package contextteaching

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/learn"
)

// Severity is the weight of a finding. The CLI maps both to its own priorities.
type Severity string

const (
	// Warning is a defect the document must fix before it is relied on.
	Warning Severity = "warning"
	// Suggestion is a weaker signal the author may decide to leave.
	Suggestion Severity = "suggestion"
)

// Issue is one finding about a teaching document.
type Issue struct {
	Severity Severity
	Message  string
}

// CasesPrefix is the id prefix of a shared case document.
const CasesPrefix = "cases/"

const kindCase = "case"

// Matter kinds, the closed vocabulary of a package's `## Matter` table.
var MatterKinds = []string{"example", kindCase, "analogy", "alternative", "pitfall", "exercise", "figure", "gloss"}

// SeedTypes is the ladder an item seed sits on, the same one an assessment uses.
var SeedTypes = []string{"recall", "diagnose", "apply", "transfer"}

// Columns of the two package tables, in order.
var (
	MatterColumns = []string{"id", "kind", "claim", "span", "datum"}
	SeedColumns   = []string{"id", "claim", "type", "prompt", "expected", "rubric", "distractor", "rooted_in"}
)

// CounterCase is the `rooted_in` value of a seed whose distractor comes from the
// claim's own counter-case rather than from a matter row.
const CounterCase = "counter_case"

// StatusActive is the lifecycle state at which a document is relied on, and the
// state the stricter rules apply to.
const StatusActive = "active"

// Matter presence values of a package.
const (
	MatterPresent = "present"
	MatterNone    = "none"
)

var (
	claimIDRe  = regexp.MustCompile(`^c-[a-z0-9]{8}$`)
	spanRe     = regexp.MustCompile(`^refs/[A-Za-z0-9_./-]+@[0-9a-f]{6,}:[0-9]+(?:-[0-9]+)?$`)
	conceptRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9/_.-]*$`)
	caseRefRe  = regexp.MustCompile(`^case:\s*(cases/[a-z0-9][a-z0-9/_.-]*)#([a-z0-9][a-z0-9_.-]*)\s+—\s+shows:\s*(\S.*)$`)
	caseIDRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)
	caseHeadRe = regexp.MustCompile(`^###\s+(\S.*)$`)
)

// Env answers what only the corpus knows.
type Env interface {
	// PageClaims returns the claims of a wiki page as claim id → digest, and
	// whether the page exists.
	PageClaims(concept string) (claims map[string]string, ok bool)
	// CaseDoc returns the content of a case document, and whether it exists.
	CaseDoc(caseDoc string) (content string, ok bool)
}

// Doc is a parsed teaching document.
type Doc struct {
	ID               string
	Concept          string
	Status           string
	Matter           string
	Privacy          string
	PrivacyCleared   bool
	Claims           map[string]string
	IsCases          bool
	sections         map[string]string
	hasMatterSection bool
}

type frontmatterShape struct {
	ID               string            `yaml:"id"`
	Concept          string            `yaml:"concept"`
	Status           string            `yaml:"status"`
	Matter           string            `yaml:"matter"`
	Privacy          string            `yaml:"privacy"`
	PrivacyClearance map[string]any    `yaml:"privacy_clearance"`
	Claims           map[string]string `yaml:"claims"`
}

// Parse reads a teaching document. A document with no frontmatter, or one that
// does not parse, returns an error: the caller reports it as a finding.
func Parse(content string) (*Doc, error) {
	if !strings.HasPrefix(content, "---\n") {
		return nil, fmt.Errorf("no frontmatter")
	}
	rest := content[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return nil, fmt.Errorf("unterminated frontmatter")
	}
	var fm frontmatterShape
	if err := yaml.Unmarshal([]byte(rest[:end]), &fm); err != nil {
		return nil, fmt.Errorf("frontmatter: %w", err)
	}
	body := rest[end+4:]
	d := &Doc{
		ID: fm.ID, Concept: fm.Concept, Status: fm.Status, Matter: fm.Matter,
		Privacy: fm.Privacy, Claims: fm.Claims,
		IsCases:  strings.HasPrefix(fm.ID, CasesPrefix),
		sections: sections(body),
	}
	if fm.PrivacyClearance != nil {
		d.PrivacyCleared = fm.PrivacyClearance["status"] == "cleared"
	}
	_, d.hasMatterSection = d.sections["Matter"]
	return d, nil
}

// sections maps each `##` heading to its body.
func sections(body string) map[string]string {
	out := map[string]string{}
	var current string
	var buf []string
	flush := func() {
		if current != "" {
			out[current] = strings.Join(buf, "\n")
		}
		buf = buf[:0]
	}
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "## ") {
			flush()
			current = strings.TrimSpace(strings.TrimPrefix(t, "## "))
			continue
		}
		if current != "" {
			buf = append(buf, line)
		}
	}
	flush()
	return out
}

// table returns the header and the rows of the first pipe table in a section.
func table(section string) (header []string, rows [][]string) {
	for _, line := range strings.Split(section, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "|") {
			continue
		}
		parts := strings.Split(t, "|")
		cells := make([]string, 0, len(parts))
		for i, p := range parts {
			if (i == 0 || i == len(parts)-1) && strings.TrimSpace(p) == "" {
				continue
			}
			cells = append(cells, strings.TrimSpace(p))
		}
		if len(cells) == 0 || strings.Trim(cells[0], "-: ") == "" {
			continue
		}
		if header == nil {
			header = cells
			continue
		}
		rows = append(rows, cells)
	}
	return header, rows
}

func sameColumns(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func in(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Check validates a parsed document against the schema and the corpus.
func Check(d *Doc, env Env) []Issue {
	var issues []Issue
	add := func(sev Severity, format string, args ...any) {
		issues = append(issues, Issue{Severity: sev, Message: fmt.Sprintf(format, args...)})
	}
	issues = append(issues, checkPrivacy(d)...)
	if d.IsCases {
		return append(issues, checkCases(d)...)
	}
	if d.Concept == "" || d.Concept != d.ID || !conceptRe.MatchString(d.Concept) {
		add(Warning, "a teaching package's `concept` must equal its `id` (a corpus id), got concept %q, id %q", d.Concept, d.ID)
	}
	if d.Matter != MatterPresent && d.Matter != MatterNone {
		add(Warning, "`matter` must be %q or %q, got %q", MatterPresent, MatterNone, d.Matter)
	}
	pageClaims, pageOK := map[string]string(nil), false
	if env != nil && d.Concept != "" {
		pageClaims, pageOK = env.PageClaims(d.Concept)
	}
	if d.Status == StatusActive && env != nil && !pageOK {
		add(Warning, "active package for concept %q: the wiki page does not exist", d.Concept)
	}
	issues = append(issues, checkStale(d, pageClaims, pageOK)...)
	issues = append(issues, checkUnrecorded(d, pageClaims, pageOK)...)

	matterIDs, mIssues := checkMatter(d, env)
	issues = append(issues, mIssues...)
	issues = append(issues, checkSeeds(d, matterIDs, pageClaims, pageOK)...)
	issues = append(issues, checkSeedCoverage(d, pageClaims)...)
	return issues
}

func checkPrivacy(d *Doc) []Issue {
	if d.Status != StatusActive {
		return nil
	}
	if d.Privacy == "" {
		return []Issue{{Warning, "an active teaching document declares no `privacy` (none, personal or real)"}}
	}
	if d.Privacy != "none" && !d.PrivacyCleared {
		return []Issue{{Warning, "`privacy` " + d.Privacy + " requires `privacy_clearance.status: cleared`"}}
	}
	return nil
}

// checkStale compares the claim digests a package recorded with the live page.
func checkStale(d *Doc, page map[string]string, pageOK bool) []Issue {
	var issues []Issue
	ids := make([]string, 0, len(d.Claims))
	for id := range d.Claims {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if !claimIDRe.MatchString(id) {
			issues = append(issues, Issue{Warning, fmt.Sprintf("`claims` key %q is not a claim id (c-xxxxxxxx)", id)})
			continue
		}
		if !pageOK {
			continue
		}
		live, ok := page[id]
		switch {
		case !ok:
			issues = append(issues, Issue{Warning, fmt.Sprintf("claim %s is recorded but the page no longer holds it", id)})
		case live != d.Claims[id]:
			issues = append(issues, Issue{Warning, fmt.Sprintf("package is stale: claim %s changed on the page (recorded %s, now %s)", id, d.Claims[id], live)})
		}
	}
	return issues
}

// checkUnrecorded warns an active package whose rows or seeds rest on a page
// claim its `claims` map does not record: nothing would notice it moving.
// A claim the page does not hold is reported by checkStale or the row check.
func checkUnrecorded(d *Doc, page map[string]string, pageOK bool) []Issue {
	if d.Status != StatusActive || !pageOK {
		return nil
	}
	used := map[string]bool{}
	for _, r := range tableRows(d, "Matter", MatterColumns) {
		used[r[2]] = true
	}
	for _, r := range tableRows(d, "Item seeds", SeedColumns) {
		used[r[1]] = true
	}
	var missing []string
	for id := range used {
		_, recorded := d.Claims[id]
		if _, held := page[id]; held && !recorded {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	return []Issue{{Warning, fmt.Sprintf("claim(s) %s used by the package are not recorded in `claims`: run `sdt context teaching claims %s --write`", strings.Join(missing, ", "), d.Concept)}}
}

func checkMatter(d *Doc, env Env) (ids map[string]bool, issues []Issue) {
	ids = map[string]bool{}
	add := func(sev Severity, format string, args ...any) {
		issues = append(issues, Issue{Severity: sev, Message: fmt.Sprintf(format, args...)})
	}
	if !d.hasMatterSection {
		add(Warning, "a teaching package carries no `## Matter` section")
		return ids, issues
	}
	header, rows := table(d.sections["Matter"])
	if header == nil {
		add(Warning, "`## Matter` has no table (columns %s)", strings.Join(MatterColumns, " | "))
		return ids, issues
	}
	if !sameColumns(header, MatterColumns) {
		add(Warning, "`## Matter` columns are %s, want %s", strings.Join(header, " | "), strings.Join(MatterColumns, " | "))
		return ids, issues
	}
	if d.Matter == MatterNone && len(rows) > 0 {
		add(Warning, "`matter: none` but `## Matter` carries %d row(s)", len(rows))
	}
	if d.Matter == MatterPresent && d.Status == StatusActive && len(rows) == 0 {
		add(Warning, "an active package with `matter: present` has no matter row; set `matter: none` if the source gave none")
	}
	for i, r := range rows {
		if len(r) != len(MatterColumns) {
			add(Warning, "matter row %d has %d cell(s), want %d", i+1, len(r), len(MatterColumns))
			continue
		}
		id, kind, claim, span, datum := r[0], r[1], r[2], r[3], r[4]
		label := id
		if label == "" {
			label = fmt.Sprintf("row %d", i+1)
		}
		switch {
		case id == "":
			add(Warning, "matter row %d has no id", i+1)
		case ids[id]:
			add(Warning, "matter id %q appears twice", id)
		default:
			ids[id] = true
		}
		if !in(MatterKinds, kind) {
			add(Warning, "matter %q kind %q is outside the vocabulary (%s)", label, kind, strings.Join(MatterKinds, " | "))
		}
		if !spanRe.MatchString(span) {
			add(Warning, "matter %q span %q is not a `refs/<file>@<sha>:<a>-<b>` locator (a span is a pointer, never a quotation)", label, span)
		}
		if datum == "" {
			add(Warning, "matter %q has no datum", label)
		}
		if claim != "" && !claimIDRe.MatchString(claim) {
			add(Warning, "matter %q claim %q is not a claim id (c-xxxxxxxx)", label, claim)
		}
		if kind == kindCase {
			issues = append(issues, checkCaseRef(label, datum, env)...)
		}
	}
	return ids, issues
}

// checkCaseRef validates a `case` row's datum: `case: cases/<unit>#<id> — shows: <text>`.
func checkCaseRef(label, datum string, env Env) []Issue {
	m := caseRefRe.FindStringSubmatch(datum)
	if m == nil {
		return []Issue{{Warning, fmt.Sprintf("matter %q is a case: its datum must read `case: cases/<unit>#<case-id> — shows: <what it shows for this concept>`", label)}}
	}
	if env == nil {
		return nil
	}
	content, ok := env.CaseDoc(m[1])
	switch ids := CaseIDs(content); {
	case !ok:
		return []Issue{{Warning, fmt.Sprintf("matter %q points at %s, which does not exist", label, m[1])}}
	case !ids[m[2]]:
		return []Issue{{Warning, fmt.Sprintf("matter %q points at case %q, which %s does not hold", label, m[2], m[1])}}
	}
	return nil
}

// checkSeedCoverage names the claims of an active package's page that no seed
// asks about: a concept whose assessment would have to be written from nothing.
func checkSeedCoverage(d *Doc, page map[string]string) []Issue {
	if d.Status != StatusActive {
		return nil
	}
	seeded := map[string]bool{}
	if header, rows := table(d.sections["Item seeds"]); sameColumns(header, SeedColumns) {
		for _, r := range rows {
			if len(r) == len(SeedColumns) {
				seeded[r[1]] = true
			}
		}
	}
	var missing []string
	for id := range page {
		if !seeded[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	return []Issue{{Severity: Suggestion, Message: "no item seed for claim(s) " + strings.Join(missing, ", ")}}
}

func checkSeeds(d *Doc, matterIDs map[string]bool, page map[string]string, pageOK bool) []Issue {
	var issues []Issue
	add := func(sev Severity, format string, args ...any) {
		issues = append(issues, Issue{Severity: sev, Message: fmt.Sprintf(format, args...)})
	}
	section, ok := d.sections["Item seeds"]
	if !ok {
		return nil // seeds are optional; the section is a scaffold
	}
	header, rows := table(section)
	if header == nil {
		return nil
	}
	if !sameColumns(header, SeedColumns) {
		add(Warning, "`## Item seeds` columns are %s, want %s", strings.Join(header, " | "), strings.Join(SeedColumns, " | "))
		return issues
	}
	seen := map[string]bool{}
	for i, r := range rows {
		if len(r) != len(SeedColumns) {
			add(Warning, "seed row %d has %d cell(s), want %d", i+1, len(r), len(SeedColumns))
			continue
		}
		id, claim, typ, prompt, expected, distractor, rooted := r[0], r[1], r[2], r[3], r[4], r[6], r[7]
		label := id
		if label == "" {
			label = fmt.Sprintf("row %d", i+1)
		}
		if id == "" || seen[id] {
			add(Warning, "seed %q has no id or repeats one", label)
		}
		seen[id] = true
		if !claimIDRe.MatchString(claim) {
			add(Warning, "seed %q claim %q is not a claim id (c-xxxxxxxx)", label, claim)
		} else if pageOK {
			if _, found := page[claim]; !found {
				add(Warning, "seed %q rests on claim %s, which the page does not hold", label, claim)
			}
		}
		if !in(SeedTypes, typ) {
			add(Warning, "seed %q type %q is not one of %s", label, typ, strings.Join(SeedTypes, ", "))
		}
		if prompt == "" || expected == "" {
			add(Warning, "seed %q needs a prompt and an expected answer", label)
		}
		if expected != "" && strings.EqualFold(expected, distractor) {
			add(Warning, "seed %q uses its expected answer as the distractor", label)
		}
		// A seed with no distractor has nothing to root: the lesson supplies one.
		if (distractor != "" || rooted != "") && rooted != CounterCase && !matterIDs[rooted] {
			add(Warning, "seed %q is rooted in %q: neither a matter row of this package nor `counter_case`", label, rooted)
		}
	}
	return append(issues, checkSeedAlternatives(rows)...)
}

// checkSeedAlternatives names the seeds whose expected answer the grader would
// read as several alternatives. It can be meant, so it is a suggestion.
func checkSeedAlternatives(rows [][]string) []Issue {
	var split []string
	for _, r := range rows {
		if len(r) == len(SeedColumns) && len(learn.KeyAlternatives(r[4])) > 1 {
			split = append(split, r[0])
		}
	}
	if len(split) == 0 {
		return nil
	}
	return []Issue{{Severity: Suggestion, Message: "the expected answer of seed(s) " + strings.Join(split, ", ") + " has a `;`, which separates alternatives: any one part is graded correct. Keep it only between complete answers"}}
}

var changedAxes = []string{"names", "numbers", "setting"}

// checkCases validates a shared case document.
func checkCases(d *Doc) []Issue {
	var issues []Issue
	add := func(format string, args ...any) {
		issues = append(issues, Issue{Warning, fmt.Sprintf(format, args...)})
	}
	body, ok := d.sections["Cases"]
	if !ok {
		return append(issues, Issue{Warning, "a case document carries no `## Cases` section"})
	}
	cases := splitCases(body)
	if len(cases) == 0 && d.Status == StatusActive {
		add("an active case document holds no case (`### <case-id>`)")
	}
	seen := map[string]bool{}
	for _, c := range cases {
		if seen[c.id] {
			add("case %q appears twice", c.id)
		}
		seen[c.id] = true
		issues = append(issues, checkCase(c)...)
	}
	return issues
}

type caseEntry struct {
	id     string
	fields map[string]string
}

func splitCases(body string) []caseEntry {
	var out []caseEntry
	var cur *caseEntry
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if m := caseHeadRe.FindStringSubmatch(t); m != nil {
			out = append(out, caseEntry{id: strings.TrimSpace(m[1]), fields: map[string]string{}})
			cur = &out[len(out)-1]
			continue
		}
		if cur == nil || !strings.HasPrefix(t, "- ") {
			continue
		}
		k, v, found := strings.Cut(strings.TrimPrefix(t, "- "), ":")
		if found {
			cur.fields[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	return out
}

var caseRequired = []string{"mechanism preserved", "changed", "span", "decision", "information", "stop"}

func checkCase(c caseEntry) []Issue {
	var issues []Issue
	add := func(format string, args ...any) {
		issues = append(issues, Issue{Warning, fmt.Sprintf(format, args...)})
	}
	if !caseIDRe.MatchString(c.id) {
		add("case %q is not a slug (a package points at it as `cases/<unit>#<case-id>`)", c.id)
	}
	for _, f := range caseRequired {
		if c.fields[f] == "" {
			add("case %q has no `%s`", c.id, f)
		}
	}
	if sp := c.fields["span"]; sp != "" && !spanRe.MatchString(sp) {
		add("case %q span %q is not a `refs/<file>@<sha>:<a>-<b>` locator", c.id, sp)
	}
	if ch := strings.ToLower(c.fields["changed"]); ch != "" {
		n := 0
		for _, axis := range changedAxes {
			if strings.Contains(ch, axis) {
				n++
			}
		}
		if n < 2 {
			add("case %q `changed` names %d of names, numbers, setting; a transformation changes at least two", c.id, n)
		}
	}
	if (c.fields["data"] == "") != (c.fields["expected"] == "") {
		add("case %q carries only one of `data` and `expected`; an exercise has both", c.id)
	}
	return issues
}

// ClaimDigests returns a page body's claims as id → digest, the shape Env.PageClaims
// answers with. Claims without an id are left out: nothing can point at them.
func ClaimDigests(body string) map[string]string {
	out := map[string]string{}
	for _, c := range contextwiki.Claims(body) {
		if c.ID != "" {
			out[c.ID] = c.Digest
		}
	}
	return out
}

// MatterRow is the part of a package's `## Matter` row a coverage audit reads.
type MatterRow struct {
	Kind string
	Span string
}

// MatterRows returns the rows of a package's `## Matter` table, or nothing when
// the document is not a readable package.
func MatterRows(content string) []MatterRow {
	d, err := Parse(content)
	if err != nil || d.IsCases {
		return nil
	}
	header, rows := table(d.sections["Matter"])
	if !sameColumns(header, MatterColumns) {
		return nil
	}
	var out []MatterRow
	for _, r := range rows {
		if len(r) == len(MatterColumns) {
			out = append(out, MatterRow{Kind: r[1], Span: r[3]})
		}
	}
	return out
}

// CaseIDs returns the case ids (`### <id>` headings) a case document's body holds.
func CaseIDs(content string) map[string]bool {
	out := map[string]bool{}
	d, err := Parse(content)
	if err != nil {
		return out
	}
	for _, c := range splitCases(d.sections["Cases"]) {
		out[c.id] = true
	}
	return out
}
