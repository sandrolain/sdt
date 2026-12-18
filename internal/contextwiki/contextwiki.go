// Package contextwiki is the shared wiki knowledge-graph builder used by both
// the sdt CLI (context wiki lint) and the sdtviewer binary (ADR-0003). It
// parses wiki pages, resolves id/title targets, validates relations and
// computes inbound neighbors so lint and visualization never drift.
package contextwiki

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	yaml "go.yaml.in/yaml/v3"

	"github.com/sandrolain/sdt/internal/contextpaths"
	"github.com/sandrolain/sdt/internal/corpus"
	"github.com/sandrolain/sdt/internal/frontmatter"
)

// Closed vocabulary and schema-frozen constants for wiki page frontmatter.
// Extending the verb set is a schema change: a verb outside Verbs fails lint.
const (
	// Kind is the frontmatter kind of a wiki page.
	Kind = "wiki"
	// KindReference is the kind marker on the immutable source dirs
	// (pending ingestion and archived sources).
	KindReference = "reference"
	// Status lifecycle values for wiki pages and reference markers.
	StatusDraft    = "draft"
	StatusActive   = "active"
	StatusArchived = "archived"
	// MarkerPending is the expected status inside ingestion/.
	MarkerPending = "pending"
	// VerifiedTrue / VerifiedFalse are the accepted `verified` field values.
	VerifiedTrue  = "true"
	VerifiedFalse = "false"
	// MarkdownExt is the corpus file extension.
	MarkdownExt = ".md"
	// MapSuffix marks a document as a semantic map (`.map.md`).
	MapSuffix = ".map.md"
	// MermaidSuffix marks a standalone mermaid diagram document (`.mmd`).
	MermaidSuffix = ".mmd"
	// SlideSuffix marks a document as a slide deck (`.slide.md`), a suffix
	// modifier over an existing document kind (the `.map.md` precedent).
	SlideSuffix = ".slide.md"
	// WikiDirPrefix is the corpus-relative wiki directory prefix.
	WikiDirPrefix = contextpaths.Wiki + "/"
	// frontmatterDelim delimits a YAML frontmatter block.
	frontmatterDelim = "---"
	// fmStart is the opening frontmatter delimiter including its newline.
	fmStart = "---\n"
)

// Verbs is the closed relation vocabulary.
var Verbs = map[string]bool{
	"supersedes":     true,
	"depends_on":     true,
	"refers_to":      true,
	"refines":        true,
	"implements":     true,
	"conflicts_with": true,
	"part_of":        true,
	"contains":       true,
	"specializes":    true,
	"generalizes":    true,
}

// Types are the closed wiki page `type` values.
var Types = map[string]bool{"concept": true, "entity": true, "decision": true, "pattern": true, "module": true}

// Statuses are the closed wiki page `status` values.
var Statuses = map[string]bool{StatusDraft: true, StatusActive: true, StatusArchived: true}

// Budget defaults (schema-frozen): a page over either threshold is a split
// signal, never an error.
const (
	BudgetLines  = 120
	BudgetClaims = 20
)

var (
	// LinkRegexp matches a [[target|label]] wikilink occurrence.
	LinkRegexp = regexp.MustCompile(`\[\[([^\]|]+)(?:\|([^\]]+))?\]\]`)
	// ClaimRegexp matches a claim anchor in the page body.
	ClaimRegexp = regexp.MustCompile(`\{#claim-\d+\}`)
	// CitationRegexp matches a source citation on the claim line.
	CitationRegexp = regexp.MustCompile(`refs/[a-zA-Z0-9_./-]+`)
	// TagRegexp is the strict tag form (lowercase a-z 0-9 - /).
	TagRegexp = regexp.MustCompile(`^[a-z0-9]+(?:[-/][a-z0-9]+)*$`)
	// MarkdownLDPrag matches the optional markdown-ld pragma.
	MarkdownLDPrag = regexp.MustCompile(`<!--\s*markdown-ld\s*-->`)
)

// IsMapDoc reports whether a corpus path is a map document (`.map.md`).
func IsMapDoc(path string) bool {
	return strings.HasSuffix(filepath.ToSlash(path), MapSuffix)
}

// IsMermaidDoc reports whether a corpus path is a standalone mermaid diagram
// document (`.mmd`).
func IsMermaidDoc(path string) bool {
	return strings.HasSuffix(filepath.ToSlash(path), MermaidSuffix)
}

// IsSlideDoc reports whether a corpus path is a slide deck (`.slide.md`), a
// suffix modifier over an existing document kind. The id is derived by
// DocID (which strips only ".md"), so a deck carries its own id
// ("context/notes/plan.slide.md" -> "context/notes/plan.slide").
func IsSlideDoc(path string) bool {
	return strings.HasSuffix(filepath.ToSlash(path), SlideSuffix)
}

// DocID returns the canonical document id for a corpus path: for wiki pages
// the dir-relative path minus ".md" (matching Page.FileID, e.g.
// "context/wiki/topic.map.md" -> "topic.map"); otherwise the slash path minus
// ".md" ("context/notes/plan.map.md" -> "context/notes/plan.map").
func DocID(path string) string {
	p := strings.TrimSuffix(filepath.ToSlash(path), MarkdownExt)
	if strings.HasPrefix(p, WikiDirPrefix) {
		return strings.TrimPrefix(p, WikiDirPrefix)
	}
	return p
}

// MermaidID returns the canonical id for a standalone mermaid document, the
// slash path minus ".mmd" ("context/wiki/flow.mmd" -> "context/wiki/flow").
func MermaidID(path string) string {
	return strings.TrimSuffix(filepath.ToSlash(path), MermaidSuffix)
}

// Page is one parsed wiki knowledge-graph node.
type Page struct {
	Path        string
	Base        string
	FileID      string
	Frontmatter string // full outer frontmatter incl. ---- delimiters
	Body        string
	Kind        string
	ID          string
	Title       string
	Type        string
	Status      string
	Summary     string
	Verified    string
	Aliases     []string            // the concept's other names, as written
	Relations   map[string][]string // verb → raw [[id|label]] targets
	Tags        []string
	Sources     []string
	Links       []Link // every [[...]] occurrence
	ClaimCount  int
	LineCount   int
	HasLD       bool // markdown-ld pragma present
}

// Link is a [[...]] occurrence; Verb is "" for plain links.
type Link struct {
	Raw    string
	Verb   string
	Target string
}

// Active reports whether the page status is active.
func (p *Page) Active() bool { return p.Status == StatusActive }

// ExplicitTitle reports whether the frontmatter declares an explicit title.
func (p *Page) ExplicitTitle() bool { return FrontmatterTitle(p.Frontmatter) != "" }

// NormalizeAlias is an alias's comparison identity: surrounding space dropped
// and the case folded, so a page declaring "Event Sourcing" and a reader asking
// for "event sourcing" name the same synonym. The frontmatter keeps the form the
// author wrote; only the comparison is normalised.
func NormalizeAlias(alias string) string {
	return strings.ToLower(strings.TrimSpace(alias))
}

// SplitFrontmatter returns the full outer "---\n...\n---" block (or "" when
// absent) and the body after it. A trailing newline after the closing
// delimiter belongs to the frontmatter block.
func SplitFrontmatter(content string) (fm string, body string) {
	if !strings.HasPrefix(content, fmStart) {
		return "", content
	}
	rest := content[len(fmStart):]
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return content, ""
	}
	end := len(fmStart) + idx + len("\n---")
	if end < len(content) && content[end] == '\n' {
		end++
	}
	return content[:end], content[end:]
}

// FrontmatterField returns the value of a top-level YAML frontmatter key, or ""
// when absent or malformed. A single wrapping pair of quotes is stripped so
// callers never see YAML quoting.
func FrontmatterField(content, key string) string {
	return trimYAMLQuotes(frontmatterRawField(content, key))
}

// FrontmatterTitle returns the decoded top-level YAML title, or "" when
// absent or malformed.
func FrontmatterTitle(content string) string {
	raw := frontmatterRawField(content, "title")
	if raw == "" {
		return ""
	}
	values, shape, err := frontmatter.ParseListValue(raw)
	if err == nil && shape == frontmatter.ShapeScalar && len(values) == 1 {
		return values[0]
	}
	return trimYAMLQuotes(raw)
}

func frontmatterRawField(content, key string) string {
	lines := strings.Split(content, "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[0]) != frontmatterDelim {
		return ""
	}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == frontmatterDelim {
			return ""
		}
		if strings.HasPrefix(line, key+":") {
			return strings.TrimSpace(strings.TrimPrefix(line, key+":"))
		}
	}
	return ""
}

// trimYAMLQuotes removes one wrapping pair of double or single quotes.
func trimYAMLQuotes(value string) string {
	if len(value) >= 2 {
		first, last := value[0], value[len(value)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
			return value[1 : len(value)-1]
		}
	}
	return value
}

// FrontmatterList parses a YAML list frontmatter field, accepting both a block
// sequence (a line `key:` followed by `  - item` lines) and an inline flow list
// (`key: [a, b]`). A scalar value is read as a one-item list. Returns nil when
// the key is absent. The parsing is delegated to internal/frontmatter so the
// reader and the writer never disagree about the same file.
func FrontmatterList(content, key string) []string {
	value := frontmatterListValue(content, key)
	if value == "" {
		return nil
	}
	items, _, err := frontmatter.ParseListValue(value)
	if err != nil {
		return nil
	}
	return items
}

// frontmatterListValue extracts the raw YAML value text of a top-level key from
// a document: the inline text after the colon, or the block sequence lines.
func frontmatterListValue(content, key string) string {
	lines := strings.Split(content, "\n")
	if len(lines) < 2 || strings.TrimSpace(strings.TrimRight(lines[0], "\r")) != frontmatterDelim {
		return ""
	}
	for i := 1; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], "\r")
		if strings.TrimSpace(line) == frontmatterDelim {
			return ""
		}
		if !strings.HasPrefix(line, key+":") {
			continue
		}
		inline := strings.TrimSpace(strings.TrimPrefix(line, key+":"))
		if inline != "" {
			return inline
		}
		var out []string
		for j := i + 1; j < len(lines); j++ {
			next := strings.TrimRight(lines[j], "\r")
			trim := strings.TrimSpace(next)
			if trim == frontmatterDelim {
				break
			}
			if strings.HasPrefix(trim, "-") {
				out = append(out, trim)
				continue
			}
			if next != "" && !strings.HasPrefix(next, " ") && !strings.HasPrefix(next, "\t") {
				break // a new top-level key ends the list
			}
		}
		return strings.Join(out, "\n")
	}
	return ""
}

// FrontmatterValues parses the top-level scalar and block-list fields of a
// document's YAML frontmatter into a key -> values map. A scalar becomes a
// one-element slice; block-list items keep their order. An absent frontmatter
// or absent field is simply missing from the map (a caller never sees an empty
// slice). Nested maps (e.g. relations) and inline flow collections are skipped.
// The input must be a document or frontmatter block that starts with the "---"
// delimiter; content without frontmatter yields nil.
func FrontmatterValues(content string) map[string][]string {
	if !strings.HasPrefix(content, fmStart) {
		return nil
	}
	rest := content[len(fmStart):]
	idx := strings.Index(rest, "\n"+frontmatterDelim)
	if idx < 0 {
		return nil
	}
	out := map[string][]string{}
	cur := ""
	for _, line := range strings.Split(rest[:idx], "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			cur = ""
			key, val, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			val = trimYAMLQuotes(strings.TrimSpace(val))
			if val == "" {
				cur = key
				continue
			}
			out[key] = []string{val}
			continue
		}
		if cur == "" {
			continue
		}
		trim := strings.TrimSpace(line)
		if item, ok := strings.CutPrefix(trim, "- "); ok {
			out[cur] = append(out[cur], trimYAMLQuotes(strings.TrimSpace(item)))
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ParseFrontmatterMap reads a YAML block-map frontmatter field
// (key:\n  verb:\n    - item). Returns nil when absent; a map when present.
// An inline value on the key line is reported via the bool.
func ParseFrontmatterMap(fm, key string) (map[string][]string, bool) {
	out := map[string][]string{}
	in := false
	cur := ""
	for _, line := range strings.Split(fm, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if !in {
			if strings.HasPrefix(line, key+":") {
				val := strings.TrimSpace(strings.TrimPrefix(line, key+":"))
				if val != "" {
					// Inline flow map (`{verb: "[[id]]"}`): the writer
					// (`context set`, a hand edit) can produce it, so the
					// reader must see the same edges. A malformed value keeps
					// the old signal (inline present, no map) rather than
					// silently pretending the page has none.
					return parseInlineFlowMap(val), true
				}
				in = true
			}
			continue
		}
		if len(line) == len(strings.TrimLeft(line, " ")) {
			break // next top-level key
		}
		cur = appendBlockMapRelation(out, cur, line, trim)
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, false
}

func appendBlockMapRelation(out map[string][]string, current, line, trim string) string {
	indent := len(line) - len(strings.TrimLeft(line, " "))
	if indent == 2 {
		verb, value, ok := strings.Cut(trim, ":")
		if !ok {
			return ""
		}
		verb, value = strings.TrimSpace(verb), strings.TrimSpace(value)
		if value == "" {
			return verb
		}
		if target, ok := parseYAMLStringScalar(value); ok && strings.TrimSpace(target) != "" {
			out[verb] = []string{strings.TrimSpace(target)}
		}
		return ""
	}
	if indent >= 4 && current != "" && strings.HasPrefix(trim, "-") {
		out[current] = append(out[current], strings.TrimSpace(strings.TrimPrefix(trim, "-")))
	}
	return current
}

func parseYAMLStringScalar(value string) (string, bool) {
	var target any
	if err := yaml.Unmarshal([]byte(value), &target); err != nil {
		return "", false
	}
	s, ok := target.(string)
	return s, ok
}

// parseInlineFlowMap reads a YAML flow map value (`{verb: "[[id]]"}` or
// `{verb: ["[[a]]", "[[b]]"]}`) into the same verb -> targets shape the block
// reader returns. A value that does not parse yields nil, mirroring the block
// reader's tolerance: the caller still knows the key was present.
func parseInlineFlowMap(value string) map[string][]string {
	var raw map[string]any
	if err := yaml.Unmarshal([]byte(value), &raw); err != nil || len(raw) == 0 {
		return nil
	}
	out := make(map[string][]string, len(raw))
	for verb, v := range raw {
		switch tv := v.(type) {
		case string:
			out[verb] = []string{tv}
		case []any:
			items := make([]string, 0, len(tv))
			for _, item := range tv {
				if s, ok := item.(string); ok {
					items = append(items, s)
				}
			}
			if len(items) > 0 {
				out[verb] = items
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// contentLines counts the lines a reader sees, the way `sdt read --count` and
// `SplitLines` in internal/search do: a trailing newline ends the last line
// rather than opening an empty one, and an unterminated final line still exists.
// For a newline-terminated file this equals `wc -l`; the old count("\n")+1 was
// one above it because it counted the trailing newline as a line of its own.
func contentLines(content string) int {
	if content == "" {
		return 0
	}
	lines := strings.Count(content, "\n")
	if !strings.HasSuffix(content, "\n") {
		lines++
	}
	return lines
}

// ParseContent builds a Page for the given full file content and file id
// (the dir-relative path minus ".md"). path is only used for Page.Path/Base.
func ParseContent(content, path, fileID string) *Page {
	fm, body := SplitFrontmatter(content)
	p := &Page{
		Path:        path,
		Base:        filepath.Base(path),
		FileID:      fileID,
		Frontmatter: fm,
		Body:        body,
		Kind:        FrontmatterField(fm, "kind"),
		ID:          FrontmatterField(fm, "id"),
		Title:       FrontmatterTitle(fm),
		Type:        FrontmatterField(fm, "type"),
		Status:      FrontmatterField(fm, "status"),
		Summary:     FrontmatterField(fm, "summary"),
		Verified:    FrontmatterField(fm, "verified"),
		Aliases:     FrontmatterList(fm, "aliases"),
		Tags:        FrontmatterList(fm, "tags"),
		Sources:     FrontmatterList(fm, "sources"),
		LineCount:   contentLines(content),
		ClaimCount:  len(ClaimRegexp.FindAllString(body, -1)),
		HasLD:       MarkdownLDPrag.MatchString(body),
	}
	if rels, inline := ParseFrontmatterMap(fm, "relations"); rels != nil || inline {
		p.Relations = rels
	}
	if strings.TrimSpace(p.Title) == "" {
		p.Title = fileID // plain link resolution falls back to the slug
	}
	for _, m := range LinkRegexp.FindAllStringSubmatch(fm+"\n"+body, -1) {
		l := Link{Raw: m[0], Target: strings.TrimSpace(m[1])}
		if i := strings.Index(l.Target, "::"); i >= 0 {
			l.Verb = strings.TrimSpace(l.Target[:i])
			l.Target = strings.TrimSpace(l.Target[i+2:])
		}
		p.Links = append(p.Links, l)
	}
	return p
}

// ParsePage reads and parses a wiki file. dir is the directory the file lives
// in; the FileID is the dir-relative path minus ".md" (flat files keep their
// basename slug, nested pages their relative subpath).
func ParsePage(dir, path string) (*Page, error) {
	data, err := os.ReadFile(path) //#nosec G304 -- corpus path from the walker/caller
	if err != nil {
		return nil, err
	}
	content := string(data)
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		rel = filepath.Base(path)
	}
	fileID := filepath.ToSlash(strings.TrimSuffix(rel, MarkdownExt))
	return ParseContent(content, path, fileID), nil
}

// Builder is the loaded wiki corpus: every page plus id/title indexes used for
// target resolution, inbound computation and cycle detection.
type Builder struct {
	Pages   []*Page
	ByID    map[string]*Page
	ByTitle map[string][]*Page
}

// LoadError reports one unresolvable resource during LoadWiki.
type LoadError struct {
	Path string
	Err  error
}

// LoadWiki walks dir recursively for .md pages, parses each into a Page and
// builds the id/title indexes. A root-level scan error (missing or unreadable
// directory) is returned as walkErr; unreadable page files are reported in
// errs. The Builder is always returned, potentially partial.
func LoadWiki(dir string) (bld *Builder, errs []LoadError, walkErr error) {
	bld = &Builder{ByID: map[string]*Page{}, ByTitle: map[string][]*Page{}}
	var rel []string
	walkErr = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != dir && corpus.ExcludedDirName(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(d.Name()) != MarkdownExt {
			return nil
		}
		if relPath, rerr := filepath.Rel(dir, path); rerr == nil && corpus.ExcludedPath(relPath) {
			return nil
		}
		r, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = append(rel, r)
		return nil
	})
	if walkErr != nil {
		return bld, nil, walkErr
	}
	sort.Strings(rel)
	for _, r := range rel {
		path := filepath.Join(dir, r)
		p, err := ParsePage(dir, path)
		if err != nil {
			errs = append(errs, LoadError{Path: path, Err: err})
			continue
		}
		bld.add(p)
	}
	return bld, errs, nil
}

// CleanTag reports whether a tag matches the strict form.
func CleanTag(t string) bool { return TagRegexp.MatchString(t) }

// Resolve resolves a relation/link target by id (primary), then by a unique
// matching title.
func (b *Builder) Resolve(target string) *Page {
	s := strings.TrimSpace(target)
	if p, ok := b.ByID[s]; ok {
		return p
	}
	if list := b.ByTitle[s]; len(list) == 1 {
		return list[0]
	}
	return nil
}

// Inbound maps each page id to the ids of pages referencing it through
// relations or typed body links.
func (b *Builder) Inbound() map[string][]string {
	inbound := map[string][]string{}
	for _, p := range b.Pages {
		for _, targets := range p.Relations {
			for _, raw := range targets {
				if m := LinkRegexp.FindStringSubmatch(raw); m != nil {
					if t := b.Resolve(strings.TrimSpace(m[1])); t != nil {
						inbound[t.ID] = append(inbound[t.ID], p.ID)
					}
				}
			}
		}
		for _, l := range p.Links {
			if l.Verb == "" {
				continue
			}
			if t := b.Resolve(l.Target); t != nil {
				inbound[t.ID] = append(inbound[t.ID], p.ID)
			}
		}
	}
	return inbound
}

// Cycles detects depends_on dependency loops with a pure-Go DFS. Returns the
// paths of pages participating in a cycle.
func (b *Builder) Cycles() map[string]bool {
	adj := map[string][]string{}
	pathOf := map[string]string{}
	for _, p := range b.Pages {
		pathOf[p.ID] = p.Path
		for _, t := range p.Relations["depends_on"] {
			if m := LinkRegexp.FindStringSubmatch(t); m != nil {
				if tgt := b.ByID[strings.TrimSpace(m[1])]; tgt != nil {
					adj[p.ID] = append(adj[p.ID], tgt.ID)
				}
			}
		}
	}
	onStack := map[string]bool{}
	visited := map[string]bool{}
	inCycle := map[string]bool{}
	var dfs func(id string)
	dfs = func(id string) {
		if onStack[id] {
			inCycle[id] = true
			return
		}
		if visited[id] {
			return
		}
		visited[id] = true
		onStack[id] = true
		for _, n := range adj[id] {
			dfs(n)
		}
		onStack[id] = false
	}
	for _, p := range b.Pages {
		dfs(p.ID)
	}
	res := map[string]bool{}
	for id := range inCycle {
		if ph, ok := pathOf[id]; ok {
			res[ph] = true
		}
	}
	return res
}

// Coverage is the countable coverage record a book-scale source's index page
// declares (wiki.md, *The coverage record*): the source's own chapter-and-section
// units, classified by whether a page cites them.
type Coverage struct {
	Units int
	OK    int
	Part  int
	Gap   int
	NoOp  int
}

// CoverageKeys are the five keys a coverage block declares, in the order the
// record reads them; a block missing one of them is malformed.
var CoverageKeys = []string{"units", "ok", "part", "gap", "no_op"}

// CoverageBlock reads the `coverage:` block from a page frontmatter (the full
// block incl. its `---` delimiters, or the bare frontmatter text). present
// reports whether the key is declared at all — a page without one is not a
// finding, since whether a source was book-scale is the declared route's job.
// err is non-nil when the block is there and does not parse as the five
// non-negative integer keys (inline value, unknown or repeated key, non-integer,
// negative, missing key). The sum identity and a non-zero Gap are not errors
// here: they are the caller's findings.
func CoverageBlock(fm string) (Coverage, bool, error) {
	block := strings.TrimPrefix(fm, fmStart)
	lines := strings.Split(block, "\n")
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") || line[0] == ' ' || line[0] == '\t' {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) != "coverage" {
			continue
		}
		if strings.TrimSpace(val) != "" {
			return Coverage{}, true, fmt.Errorf("`coverage` must be a block of keys, got the inline value %q", strings.TrimSpace(val))
		}
		return parseCoverageBlock(lines[i+1:])
	}
	return Coverage{}, false, nil
}

// Concepts is the concept-coverage record a book-scale source's index page
// declares next to the unit `coverage:` block (wiki.md, *The coverage record*):
// the inventory's candidate counts, read from the checked inventory note.
type Concepts struct {
	From       string
	Candidates int
	Paged      int
	Merged     int
	Inline     int
	Declined   int
	Pending    int
}

// ConceptKeys are the six count keys a concepts block declares, in the order
// the record reads them; `from` names the inventory note and is also required.
var ConceptKeys = []string{"candidates", "paged", "merged", "inline", "declined", "pending"}

// ConceptsBlock reads the `concepts:` block from a page frontmatter (the full
// block incl. its `---` delimiters, or the bare frontmatter text). present
// reports whether the key is declared at all. err is non-nil when the block is
// there and does not parse as `from` plus the six non-negative integer keys
// (inline value, unknown or repeated key, non-integer, negative, missing key).
// The identity and a non-zero Pending are the caller's findings.
func ConceptsBlock(fm string) (Concepts, bool, error) {
	block := strings.TrimPrefix(fm, fmStart)
	lines := strings.Split(block, "\n")
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") || line[0] == ' ' || line[0] == '\t' {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) != "concepts" {
			continue
		}
		if strings.TrimSpace(val) != "" {
			return Concepts{}, true, fmt.Errorf("`concepts` must be a block of keys, got the inline value %q", strings.TrimSpace(val))
		}
		return parseConceptsBlock(lines[i+1:])
	}
	return Concepts{}, false, nil
}

// parseConceptsBlock reads the indented key/value lines after `concepts:`,
// requiring `from` and all six count keys exactly once.
func parseConceptsBlock(lines []string) (Concepts, bool, error) {
	c := Concepts{}
	seen := map[string]bool{}
	for _, line := range lines {
		sub := strings.TrimSpace(line)
		if sub == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			break
		}
		k, v, ok := strings.Cut(sub, ":")
		if !ok {
			return Concepts{}, true, fmt.Errorf("concepts entry %q is not a `key: value` pair", sub)
		}
		k = strings.TrimSpace(k)
		if seen[k] {
			return Concepts{}, true, fmt.Errorf("concepts key %q is declared twice", k)
		}
		if k == "from" {
			c.From = trimYAMLQuotes(strings.TrimSpace(v))
			if c.From == "" {
				return Concepts{}, true, fmt.Errorf("concepts from must name the inventory note")
			}
			seen[k] = true
			continue
		}
		n, convErr := strconv.Atoi(trimYAMLQuotes(strings.TrimSpace(v)))
		if convErr != nil || n < 0 {
			return Concepts{}, true, fmt.Errorf("concepts %s must be a non-negative integer, got %q", k, strings.TrimSpace(v))
		}
		if err := c.set(k, n); err != nil {
			return Concepts{}, true, err
		}
		seen[k] = true
	}
	var missing []string
	if !seen["from"] {
		missing = append(missing, "from")
	}
	for _, k := range ConceptKeys {
		if !seen[k] {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return Concepts{}, true, fmt.Errorf("concepts block is missing %s", strings.Join(missing, ", "))
	}
	return c, true, nil
}

// set assigns one declared concepts count key; an unknown key is malformed.
func (c *Concepts) set(key string, n int) error {
	switch key {
	case "candidates":
		c.Candidates = n
	case "paged":
		c.Paged = n
	case "merged":
		c.Merged = n
	case "inline":
		c.Inline = n
	case "declined":
		c.Declined = n
	case "pending":
		c.Pending = n
	default:
		return fmt.Errorf("unknown concepts key %q (want from, %s)", key, strings.Join(ConceptKeys, ", "))
	}
	return nil
}

// MatterBlock reads the `matter:` block a book-scale source's index page
// declares beside `coverage:`: one non-negative count per key, every key exactly
// once. present and err behave as in CoverageBlock.
func MatterBlock(fm string, keys []string) (map[string]int, bool, error) {
	lines := strings.Split(strings.TrimPrefix(fm, fmStart), "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == "" || line[0] == ' ' || line[0] == '\t' {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) != "matter" {
			continue
		}
		if strings.TrimSpace(val) != "" {
			return nil, true, fmt.Errorf("`matter` must be a block of keys, got the inline value %q", strings.TrimSpace(val))
		}
		counts, err := parseCountBlock("matter", keys, lines[i+1:])
		return counts, true, err
	}
	return nil, false, nil
}

// parseCountBlock reads indented `key: count` lines up to the next top-level key.
func parseCountBlock(name string, keys, lines []string) (map[string]int, error) {
	out := map[string]int{}
	for _, line := range lines {
		sub := strings.TrimSpace(line)
		if sub == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			break
		}
		k, v, ok := strings.Cut(sub, ":")
		k = strings.TrimSpace(k)
		if _, seen := out[k]; !ok || seen || !slices.Contains(keys, k) {
			return nil, fmt.Errorf("%s entry %q is not a new key of %s", name, sub, strings.Join(keys, ", "))
		}
		n, err := strconv.Atoi(trimYAMLQuotes(strings.TrimSpace(v)))
		if err != nil || n < 0 {
			return nil, fmt.Errorf("%s %s must be a non-negative integer, got %q", name, k, strings.TrimSpace(v))
		}
		out[k] = n
	}
	for _, k := range keys {
		if _, ok := out[k]; !ok {
			return nil, fmt.Errorf("%s block is missing %s", name, k)
		}
	}
	return out, nil
}

// parseCoverageBlock reads the indented `key: value` lines that follow a
// `coverage:` key, up to the next top-level key or the end of the block, and
// requires all five keys exactly once.
func parseCoverageBlock(lines []string) (Coverage, bool, error) {
	c := Coverage{}
	seen := map[string]bool{}
	for _, line := range lines {
		sub := strings.TrimSpace(line)
		if sub == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			break // next top-level key
		}
		k, v, ok := strings.Cut(sub, ":")
		if !ok {
			return Coverage{}, true, fmt.Errorf("coverage entry %q is not a `key: value` pair", sub)
		}
		k = strings.TrimSpace(k)
		if seen[k] {
			return Coverage{}, true, fmt.Errorf("coverage key %q is declared twice", k)
		}
		n, convErr := strconv.Atoi(trimYAMLQuotes(strings.TrimSpace(v)))
		if convErr != nil || n < 0 {
			return Coverage{}, true, fmt.Errorf("coverage %s must be a non-negative integer, got %q", k, strings.TrimSpace(v))
		}
		if err := c.set(k, n); err != nil {
			return Coverage{}, true, err
		}
		seen[k] = true
	}
	var missing []string
	for _, k := range CoverageKeys {
		if !seen[k] {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return Coverage{}, true, fmt.Errorf("coverage block is missing %s", strings.Join(missing, ", "))
	}
	return c, true, nil
}

// set assigns one declared coverage key; an unknown key is malformed.
func (c *Coverage) set(key string, n int) error {
	switch key {
	case "units":
		c.Units = n
	case "ok":
		c.OK = n
	case "part":
		c.Part = n
	case "gap":
		c.Gap = n
	case "no_op":
		c.NoOp = n
	default:
		return fmt.Errorf("unknown coverage key %q (want %s)", key, strings.Join(CoverageKeys, ", "))
	}
	return nil
}

func (b *Builder) add(p *Page) {
	b.Pages = append(b.Pages, p)
	if p.ID != "" {
		b.ByID[p.ID] = p
	}
	b.ByTitle[p.Title] = append(b.ByTitle[p.Title], p)
}
