// Package distill holds the countable half of a book-scale ingestion: it
// enumerates the units of a converted artifact from its own headings and
// classifies them against the citations the destination pages carry.
//
// The package is deliberately model-free and read-only. It answers "what does
// the artifact contain, and which of it is cited?" — never "is the page good?".
// That split is why it can sit behind a CLI check (sdt context wiki units /
// coverage) instead of a per-run script.
package distill

import (
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/sandrolain/sdt/internal/mdstruct"
)

// Unit kinds. A container heading groups units; a section is countable prose,
// including prose that opens a chapter or part. Front-back is navigation or
// narrative front/back matter, still enumerated and dispositioned.
const (
	UnitContainer = "container"
	UnitSection   = "section"
	UnitFrontBack = "front-back"
)

// Coverage states, the doctrine's three classifications.
const (
	StateOK   = "OK"
	StatePart = "PART"
	StateGap  = "GAP"
)

// Dispositions for a non-OK unit.
const (
	DispositionGap           = "gap"
	DispositionNoOp          = "no-op"
	DispositionNotConceptual = "not-conceptual"
)

// Unit is one heading span of the artifact.
type Unit struct {
	// Line and End are 1-based inclusive line numbers in the artifact as read
	// (frontmatter included), so a claim's `:n-m` citation maps directly.
	Line  int    `json:"line" yaml:"line"`
	End   int    `json:"end" yaml:"end"`
	Level int    `json:"level" yaml:"level"`
	Kind  string `json:"kind" yaml:"kind"`
	Title string `json:"title" yaml:"title"`
	// Opens marks a chapter or part heading, including one whose prose makes it
	// a countable section instead of a container.
	Opens bool `json:"opens,omitempty" yaml:"opens,omitempty"`
	// State and Disposition are filled by Classify.
	State       string `json:"state,omitempty" yaml:"state,omitempty"`
	Disposition string `json:"disposition,omitempty" yaml:"disposition,omitempty"`
	// Navigation marks front and back matter by its own title or its chapter's:
	// it holds nothing to teach. Unlike Kind it never covers a case study, or a
	// section that merely precedes the first container.
	Navigation bool `json:"navigation,omitempty" yaml:"navigation,omitempty"`
	// Matter is the unit's teaching-matter declaration.
	Matter Matter `json:"matter" yaml:"matter"`
	// Chapter is the container title this unit sits under ("" before the first
	// container).
	Chapter string `json:"chapter,omitempty" yaml:"chapter,omitempty"`
}

// Stats are the countable facts about an artifact, the numbers a receipt quotes.
type Stats struct {
	// RawHeadings counts heading-like lines including those inside code fences.
	RawHeadings int `json:"raw_headings" yaml:"raw_headings"`
	// OutsideFences counts headings outside fenced code blocks.
	OutsideFences int `json:"outside_fences" yaml:"outside_fences"`
	// Units counts non-container headings within the requested levels.
	Units int `json:"units" yaml:"units"`
	// Headings23 counts levels 2-3 outside fences, the routing test's proxy.
	Headings23 int `json:"section_headings" yaml:"section_headings"`
	// Lines counts the artifact body (frontmatter excluded).
	Lines int `json:"lines" yaml:"lines"`
	// Chapterless reports a source with no structural chapter, whose front and
	// back matter is told by heading title alone.
	Chapterless bool `json:"chapterless,omitempty" yaml:"chapterless,omitempty"`
	// ByLevel counts outside-fence headings per level.
	ByLevel map[int]int `json:"by_level" yaml:"by_level"`
}

// Options tune enumeration.
type Options struct {
	// MaxLevel is the deepest heading counted as a unit (default 3).
	MaxLevel int
	// Containers marks a heading that groups units rather than being one.
	Containers *regexp.Regexp
	// FrontBack marks navigation, narrative front/back matter and case studies.
	FrontBack *regexp.Regexp
}

// DefaultContainers is the corpus convention for structural headings. A
// chapter or part with prose before its next counted heading becomes a section;
// the other matches remain containers. Everything else is a unit, including
// front matter, appendices, acknowledgments, index entries and case studies.
var DefaultContainers = regexp.MustCompile(`^(Part\s+[IVXLC]+.*|Chapter\s+\d+.*|Index|Preface|Foreword|Acknowledgments|About the Authors|Colophon|Revision History|Dedication)$`)

// DefaultFrontBack marks front/back matter and case-study narrative.
var DefaultFrontBack = regexp.MustCompile(`^(Index\b|Preface\b|Foreword\b|Acknowledgments\b|About the Authors\b|Colophon\b|Revision History\b|Praise for\b|Dedication\b|Case Study\b|Sysops Squad Saga\b)`)

// navigationHeading is the part of DefaultFrontBack that carries no content.
var navigationHeading = regexp.MustCompile(`^(Index\b|Preface\b|Foreword\b|Acknowledgments\b|About the Authors\b|Colophon\b|Revision History\b|Praise for\b|Dedication\b)`)

var rawHeading = regexp.MustCompile(`^#{1,6}\s`)

// Parse enumerates the units of a converted artifact. Headings inside fenced
// code blocks are never units (a shell comment is not a section); the raw count
// is still reported so the difference is visible.
func Parse(source string, opt Options) ([]Unit, Stats) {
	if opt.MaxLevel <= 0 {
		opt.MaxLevel = 3
	}
	if opt.Containers == nil {
		opt.Containers = DefaultContainers
	}
	if opt.FrontBack == nil {
		opt.FrontBack = DefaultFrontBack
	}

	lines := strings.Split(source, "\n")
	stats := Stats{RawHeadings: countRawHeadings(lines), ByLevel: map[int]int{}}

	sections := mdstruct.SplitSections(source)
	// mdstruct ends a section at the next heading of any level (a good split
	// unit for prose). A coverage span is different: a unit owns its
	// subsections, so it runs to the next heading at its own level or higher.
	for i := range sections {
		if sections[i].Level == 0 {
			continue
		}
		end := len(strings.Split(source, "\n"))
		for j := i + 1; j < len(sections); j++ {
			if sections[j].Level > 0 && sections[j].Level <= sections[i].Level {
				end = sections[j].StartLine - 1
				break
			}
		}
		sections[i].EndLine = end
	}
	units := make([]Unit, 0, len(sections))
	chapter := ""
	frontBackChapter := false
	for i, s := range sections {
		if s.Level == 0 || s.Heading == "" {
			continue // preamble
		}
		if s.Level > opt.MaxLevel {
			continue
		}
		stats.OutsideFences++
		stats.ByLevel[s.Level]++
		if s.Level == 2 || s.Level == 3 {
			stats.Headings23++
		}
		kind, opens := unitKind(s, i, sections, lines, opt, chapter, frontBackChapter)
		if opens && kind != UnitContainer {
			s.EndLine = nextCountedHeading(sections, i, opt.MaxLevel, len(lines)) - 1
		}
		u := Unit{
			Line:    s.StartLine,
			End:     s.EndLine,
			Level:   s.Level,
			Kind:    kind,
			Title:   s.Heading,
			Opens:   opens,
			Chapter: chapter,
		}
		if opens {
			u.Chapter = ""
			chapter = s.Heading
			frontBackChapter = opt.FrontBack.MatchString(s.Heading)
		}
		units = append(units, u)
		if kind != UnitContainer {
			stats.Units++
		}
	}
	stats.Lines = BodyLines(source)
	stats.Chapterless = chapterless(sections, opt)
	markMatter(units, source, stats.Chapterless, opt.FrontBack)
	return units, stats
}

// unitKind decides whether a heading opens a chapter, and whether it is itself
// countable prose or only a container. Non-container headings retain the
// existing chapterless and front/back classification rules.
func unitKind(s mdstruct.Section, index int, sections []mdstruct.Section, lines []string, opt Options, chapter string, frontBackChapter bool) (kind string, opens bool) {
	kind = UnitSection
	if opt.Containers.MatchString(s.Heading) {
		opens = true
		boundary := nextCountedHeading(sections, index, opt.MaxLevel, len(lines))
		if opt.FrontBack.MatchString(s.Heading) || !hasNonBlankLine(lines, s.StartLine, boundary) {
			return UnitContainer, opens
		}
		return UnitSection, opens
	}
	if chapter == "" || frontBackChapter || opt.FrontBack.MatchString(s.Heading) {
		return UnitFrontBack, false
	}
	return kind, false
}

// countRawHeadings counts heading-like lines, fenced ones included.
func countRawHeadings(lines []string) int {
	count := 0
	for _, line := range lines {
		if rawHeading.MatchString(line) {
			count++
		}
	}
	return count
}

// nextCountedHeading returns the line of the next outside-fence heading at or
// above the configured depth, or one past the source when there is none.
func nextCountedHeading(sections []mdstruct.Section, current, maxLevel, lineCount int) int {
	for i := current + 1; i < len(sections); i++ {
		if sections[i].Level > 0 && sections[i].Level <= maxLevel {
			return sections[i].StartLine
		}
	}
	return lineCount + 1
}

// hasNonBlankLine reports whether a heading owns prose before the next counted
// heading. The range excludes the heading line and boundary.
func hasNonBlankLine(lines []string, headingLine, boundary int) bool {
	for line := headingLine + 1; line < boundary && line <= len(lines); line++ {
		if strings.TrimSpace(lines[line-1]) != "" {
			return true
		}
	}
	return false
}

// markMatter settles the navigation flags, by position in a chaptered source
// and by title alone in a chapterless one.
func markMatter(units []Unit, source string, byTitle bool, frontBack *regexp.Regexp) {
	if byTitle {
		if hasDocumentTitle(units) {
			settleDocumentTitle(units, source)
			units = units[1:]
		}
		classifyByTitle(units, frontBack)
		return
	}
	markNavigation(units)
}

// chapterless reports whether no heading, at any level, is a structural
// chapter: a container that is not itself front or back matter.
func chapterless(sections []mdstruct.Section, opt Options) bool {
	return !slices.ContainsFunc(sections, func(s mdstruct.Section) bool {
		return s.Level > 0 && opt.Containers.MatchString(s.Heading) && !opt.FrontBack.MatchString(s.Heading)
	})
}

// hasDocumentTitle reports a first heading that is the only one of level 1, so
// it names the whole document. One titled as a container is matter, not a name.
func hasDocumentTitle(units []Unit) bool {
	return len(units) > 1 && units[0].Level == 1 && units[0].Kind != UnitContainer &&
		!slices.ContainsFunc(units[1:], func(u Unit) bool { return u.Level == 1 })
}

// settleDocumentTitle cuts the title unit down to the prose it has of its own.
// Without any it is front matter with nothing to owe; with some it is a
// section, whatever the title says. Either way the title says nothing about what is below it.
func settleDocumentTitle(units []Unit, source string) {
	title := &units[0]
	title.End = units[1].Line - 1
	own := strings.Split(source, "\n")[title.Line:title.End]
	title.Kind = UnitSection
	if strings.TrimSpace(strings.Join(own, "")) == "" {
		title.Kind = UnitFrontBack
	}
}

// classifyByTitle classifies a chapterless source, where position says nothing:
// a unit is front or back matter, or navigation, by its own title or that of a
// heading above it. A heading's reach ends at the next one of its level or
// higher.
func classifyByTitle(units []Unit, frontBack *regexp.Regexp) {
	var above []Unit
	for i := range units {
		u := &units[i]
		for len(above) > 0 && above[len(above)-1].Level >= u.Level {
			above = above[:len(above)-1]
		}
		matter := frontBack.MatchString(u.Title)
		navigation := navigationHeading.MatchString(u.Title)
		chapter := ""
		for _, a := range above {
			matter = matter || frontBack.MatchString(a.Title)
			navigation = navigation || a.Navigation
			if a.Opens {
				chapter = a.Title
			}
		}
		u.Navigation = navigation
		if u.Kind != UnitContainer {
			u.Chapter = chapter
			u.Kind = UnitSection
			if matter {
				u.Kind = UnitFrontBack
			}
		}
		above = append(above, *u)
	}
}

// markNavigation flags navigation by title or by the active chapter heading.
func markNavigation(units []Unit) {
	chapter := false
	for i := range units {
		u := &units[i]
		own := navigationHeading.MatchString(u.Title)
		if u.Opens {
			chapter = own
			u.Navigation = own
			continue
		}
		u.Navigation = own || chapter
	}
}

// Range is a cited span, inclusive and 1-based.
type Range struct {
	Start int
	End   int
	Ref   string
}

// Classify sets State on every countable unit from the cited ranges. A unit
// is OK when every substantive line (non-blank, outside fenced code, not a
// heading) is cited, PART when some are, GAP when none are. A heading states
// nothing to cite, so it counts only in a unit with no other line. Container
// units keep an empty state.
func Classify(units []Unit, ranges []Range, source string) []Unit {
	merged := MergeRanges(ranges)
	lines := strings.Split(source, "\n")
	out := make([]Unit, len(units))
	copy(out, units)
	covered := make([]bool, len(lines)+1)
	for _, r := range merged {
		for i := r.Start; i <= r.End && i < len(covered); i++ {
			if i >= 1 {
				covered[i] = true
			}
		}
	}
	for i := range out {
		u := &out[i]
		if u.Kind == UnitContainer {
			continue
		}
		u.State = unitState(*u, lines, covered)
	}
	return out
}

// unitState classifies one unit from its cited lines.
func unitState(u Unit, lines []string, covered []bool) string {
	substantive, cited := 0, 0
	headings, citedHeadings := 0, 0
	inFence := fenceStateAt(lines, u.Line)
	for n := u.Line; n <= u.End && n <= len(lines); n++ {
		text := strings.TrimSpace(lines[n-1])
		if isFenceDelimiter(text) {
			inFence = !inFence
			continue
		}
		if inFence || text == "" {
			continue
		}
		if rawHeading.MatchString(text) {
			headings++
			if covered[n] {
				citedHeadings++
			}
			continue
		}
		substantive++
		if covered[n] {
			cited++
		}
	}
	if substantive == 0 {
		substantive, cited = headings, citedHeadings
	}
	switch cited {
	case 0:
		return StateGap
	case substantive:
		return StateOK
	default:
		return StatePart
	}
}

// MergeRanges sorts and merges overlapping or adjacent ranges.
func MergeRanges(ranges []Range) []Range {
	if len(ranges) == 0 {
		return nil
	}
	sorted := make([]Range, len(ranges))
	copy(sorted, ranges)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Start != sorted[j].Start {
			return sorted[i].Start < sorted[j].Start
		}
		return sorted[i].End < sorted[j].End
	})
	out := []Range{sorted[0]}
	for _, r := range sorted[1:] {
		last := &out[len(out)-1]
		if r.Start <= last.End+1 {
			if r.End > last.End {
				last.End = r.End
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// Counts summarises a classified unit list for the coverage block.
type Counts struct {
	Units int `json:"units" yaml:"units"`
	OK    int `json:"ok" yaml:"ok"`
	Part  int `json:"part" yaml:"part"`
	Gap   int `json:"gap" yaml:"gap"`
	NoOp  int `json:"no_op" yaml:"no_op"`
}

// Count classifies the block arithmetic. A GAP unit dispositioned
// not-conceptual/no-op lands in NoOp, so the identity closes.
func Count(units []Unit) Counts {
	c := Counts{}
	for _, u := range units {
		if u.Kind == UnitContainer {
			continue
		}
		c.Units++
		switch u.State {
		case StateOK:
			c.OK++
		case StatePart:
			c.Part++
		default:
			switch u.Disposition {
			case DispositionNotConceptual, DispositionNoOp:
				c.NoOp++
			default:
				c.Gap++
			}
		}
	}
	return c
}

// BodyLines counts the artifact body lines, excluding a leading frontmatter
// block, the way sdt doc2md reports `lines`.
func BodyLines(source string) int {
	lines := strings.Split(source, "\n")
	start := 0
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				start = i + 1
				break
			}
		}
	}
	body := lines[start:]
	for len(body) > 0 && strings.TrimSpace(body[0]) == "" {
		body = body[1:]
	}
	if n := len(body); n > 0 && body[n-1] == "" {
		body = body[:n-1]
	}
	return len(body)
}

func isFenceDelimiter(trimmed string) bool {
	return strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")
}

// fenceStateAt reports whether the line at 1-based n is inside a fenced code
// block, so a unit that starts before a fence is measured correctly.
func fenceStateAt(lines []string, n int) bool {
	in := false
	for i := 0; i < n-1 && i < len(lines); i++ {
		if isFenceDelimiter(strings.TrimSpace(lines[i])) {
			in = !in
		}
	}
	return in
}
