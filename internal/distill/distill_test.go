package distill

import (
	"testing"
)

const sample = `---
source: example
---

# Book Title

# Preface

## Why Read This

# Part I. Mechanics

# Chapter 1. First

## Section A

Line one.

## Section B

Line two.

` + "```bash" + `
# not a heading
` + "```" + `

# Index

## Entries
`

func TestParseSkipsFencedHeadingsAndCountsContainers(t *testing.T) {
	units, stats := Parse(sample, Options{})
	if stats.RawHeadings != 10 {
		t.Errorf("raw headings = %d, want 10 (the fenced `# not a heading` included)", stats.RawHeadings)
	}
	if stats.OutsideFences != 9 {
		t.Errorf("outside fences = %d, want 9", stats.OutsideFences)
	}
	if stats.Units != 5 {
		t.Errorf("units = %d, want 5", stats.Units)
	}
	if stats.Headings23 != 4 {
		t.Errorf("headings 2-3 = %d, want 4", stats.Headings23)
	}
	kinds := map[string]int{}
	for _, u := range units {
		kinds[u.Kind]++
	}
	if kinds[UnitContainer] != 4 || kinds[UnitSection] != 2 || kinds[UnitFrontBack] != 3 {
		t.Errorf("kinds = %v", kinds)
	}
}

func TestParseChapterAndFrontBackPropagation(t *testing.T) {
	units, _ := Parse(sample, Options{})
	var sectionB Unit
	for _, u := range units {
		if u.Title == "Section B" {
			sectionB = u
		}
		if u.Title == "Entries" && u.Kind != UnitFrontBack {
			t.Errorf("a section inside the Index must be front-back, got %q", u.Kind)
		}
	}
	if sectionB.Chapter != "Chapter 1. First" {
		t.Errorf("Section B chapter = %q", sectionB.Chapter)
	}
	if sectionB.Line == 0 || sectionB.End < sectionB.Line {
		t.Errorf("span = %d-%d", sectionB.Line, sectionB.End)
	}
}

func TestParseChapterOpeningSections(t *testing.T) {
	cases := map[string]struct {
		source string
		kind   string
	}{
		"chapter with no sections remains container": {
			source: "# Chapter 1. First\n\n",
			kind:   UnitContainer,
		},
		"chapter without prose before section remains container": {
			source: "# Chapter 1. First\n\n## Section\nText.\n",
			kind:   UnitContainer,
		},
		"chapter followed immediately by section remains container": {
			source: "# Chapter 1. First\n## Section\nText.\n",
			kind:   UnitContainer,
		},
		"preface with prose remains container": {
			source: "# Preface\nIntro text.\n\n## Section\nText.\n",
			kind:   UnitContainer,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			units, _ := Parse(tc.source, Options{})
			if units[0].Kind != tc.kind || !units[0].Opens {
				t.Errorf("opening unit = %+v, want kind %q and Opens", units[0], tc.kind)
			}
		})
	}
}

func TestParseChapterIntroductionOwnsProse(t *testing.T) {
	source := "# Chapter 1. First\nIntroduction.\n\n#### Deep heading\nDeep prose.\n\n## Section A\nSection text.\n"
	units, stats := Parse(source, Options{})
	if stats.Units != 2 {
		t.Errorf("units = %d, want 2", stats.Units)
	}
	opening, section := units[0], units[1]
	if opening.Kind != UnitSection || !opening.Opens || opening.Chapter != "" {
		t.Errorf("opening = %+v, want countable chapter opener", opening)
	}
	if opening.End != section.Line-1 {
		t.Errorf("opening span ends at %d, want %d", opening.End, section.Line-1)
	}
	if section.Chapter != opening.Title {
		t.Errorf("section chapter = %q, want %q", section.Chapter, opening.Title)
	}
}

func TestParsePartIntroductionAndImmediateChapter(t *testing.T) {
	t.Run("part introduction", func(t *testing.T) {
		units, _ := Parse("# Part I. Mechanics\nPart introduction.\n\n# Chapter 1. First\n## Section\nText.\n", Options{})
		if units[0].Kind != UnitSection || !units[0].Opens || units[0].End != units[1].Line-1 {
			t.Errorf("part = %+v, want countable opener ending before chapter", units[0])
		}
		if units[1].Kind != UnitContainer || !units[1].Opens || units[1].Chapter != "" || units[2].Chapter != units[1].Title {
			t.Errorf("chapter/section = %+v, %+v", units[1], units[2])
		}
	})

	t.Run("chapter immediately follows part", func(t *testing.T) {
		units, _ := Parse("# Part I. Mechanics\n# Chapter 1. First\n## Section\nText.\n", Options{})
		if units[0].Kind != UnitContainer || !units[0].Opens || units[1].Chapter != "" || units[2].Chapter != units[1].Title {
			t.Errorf("part/chapter/section = %+v, %+v, %+v", units[0], units[1], units[2])
		}
	})
}

func TestParseChapterAfterPrefaceResetsNavigation(t *testing.T) {
	units, _ := Parse("# Preface\nIntroductory prose.\n\n# Chapter 1. First\nChapter prose.\n\n## Section\nText.\n", Options{})
	if units[0].Kind != UnitContainer || units[0].Kind == UnitSection {
		t.Errorf("preface = %+v, want container", units[0])
	}
	for _, u := range units {
		if u.Title == "Chapter 1. First" && u.Navigation {
			t.Errorf("chapter after Preface is navigation: %+v", u)
		}
		if u.Title == "Section" && (u.Navigation || u.Chapter != "Chapter 1. First") {
			t.Errorf("section after Preface = %+v", u)
		}
	}
}

func TestChapterIntroductionFencesClassifyAndOpen(t *testing.T) {
	source := "# Chapter 1. First\nIntroduction.\n\n#### Deep heading\nDeep prose.\n\n```md\n# fenced heading\n```\n\n## Section A\nSection text.\n"
	units, stats := Parse(source, Options{})
	opening := units[0]
	if opening.Kind != UnitSection || opening.End != units[1].Line-1 {
		t.Fatalf("opening = %+v, want section ending before next counted heading", opening)
	}
	if stats.OutsideFences != 2 || stats.RawHeadings != 4 {
		t.Errorf("heading stats = outside %d, raw %d; want 2 and 4", stats.OutsideFences, stats.RawHeadings)
	}
	states := []struct {
		name   string
		ranges []Range
		want   string
	}{
		{"gap", nil, StateGap},
		{"part", []Range{{Start: opening.Line + 1, End: opening.Line + 1}}, StatePart},
		{"ok", []Range{{Start: opening.Line, End: opening.End}}, StateOK},
	}
	for _, tc := range states {
		t.Run(tc.name, func(t *testing.T) {
			classified := Classify(units, tc.ranges, source)
			if classified[0].State != tc.want {
				t.Errorf("state = %q, want %q", classified[0].State, tc.want)
			}
			if tc.want == StateGap {
				open := OpenUnits(classified, nil)
				if len(open) != 2 || open[0].Unit.Title != opening.Title {
					t.Errorf("open units = %+v, want chapter introduction and section", open)
				}
			}
		})
	}
}

func TestClassifyOKPartGap(t *testing.T) {
	units, _ := Parse(sample, Options{})
	var a, b Unit
	for _, u := range units {
		switch u.Title {
		case "Section A":
			a = u
		case "Section B":
			b = u
		}
	}
	ranges := []Range{
		{Start: a.Line, End: a.End},  // A fully cited
		{Start: b.Line, End: b.Line}, // B cited on its heading only
	}
	out := Classify(units, ranges, sample)
	states := map[string]string{}
	for _, u := range out {
		states[u.Title] = u.State
	}
	if states["Section A"] != StateOK {
		t.Errorf("A = %q, want OK", states["Section A"])
	}
	if states["Section B"] != StateGap {
		t.Errorf("B = %q, want GAP: a heading is not content", states["Section B"])
	}
	if states["Why Read This"] != StateGap {
		t.Errorf("uncited = %q, want GAP", states["Why Read This"])
	}
}

func TestClassifyHeadingsAreNotContent(t *testing.T) {
	source := "# Chapter 1. First\n\n## Section\n\nOne.\n\n#### Detail\n\nTwo.\n\n## Bare\n\n## Coded\n\n```sh\n# comment\n```\n"
	const section, one, detail, two, bare, coded = 3, 5, 7, 9, 11, 13
	line := func(n int) Range { return Range{Start: n, End: n} }
	cases := []struct {
		name   string
		title  string
		ranges []Range
		want   string
	}{
		{"every body line cited, no heading", "Section", []Range{line(one), line(two)}, StateOK},
		{"one body line cited", "Section", []Range{line(one)}, StatePart},
		{"own and nested headings cited with one body line", "Section", []Range{line(section), line(one), line(detail)}, StatePart},
		{"only headings cited", "Section", []Range{line(section), line(detail)}, StateGap},
		{"heading-only unit, heading cited", "Bare", []Range{line(bare)}, StateOK},
		{"heading-only unit, uncited", "Bare", nil, StateGap},
		{"only code below, heading cited", "Coded", []Range{line(coded)}, StateOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			units, _ := Parse(source, Options{})
			for _, u := range Classify(units, tc.ranges, source) {
				if u.Title == tc.title && u.State != tc.want {
					t.Errorf("%s = %q, want %q", tc.title, u.State, tc.want)
				}
			}
		})
	}
}

func TestCount(t *testing.T) {
	units := []Unit{
		{Kind: UnitSection, State: StateOK},
		{Kind: UnitSection, State: StatePart},
		{Kind: UnitSection, State: StateGap, Disposition: DispositionNotConceptual},
		{Kind: UnitSection, State: StateGap},
		{Kind: UnitContainer},
	}
	c := Count(units)
	if c.Units != 4 || c.OK != 1 || c.Part != 1 || c.NoOp != 1 || c.Gap != 1 {
		t.Errorf("counts = %+v", c)
	}
	if c.OK+c.Part+c.Gap+c.NoOp != c.Units {
		t.Errorf("identity does not close: %+v", c)
	}
}

func TestMergeRanges(t *testing.T) {
	got := MergeRanges([]Range{{5, 8, "a"}, {1, 2, "a"}, {3, 4, "a"}, {10, 10, "a"}})
	if len(got) != 2 || got[0].Start != 1 || got[0].End != 8 || got[1].Start != 10 {
		t.Errorf("merged = %+v", got)
	}
}

func TestParseCitations(t *testing.T) {
	body := "Claim (refs/converted/x.md@abcdef12:10-12) and (refs/converted/x.md@abcdef12:20).\n" +
		"Example `refs/converted/x.md@abcdef12:30` is code.\n" +
		"```\nrefs/converted/x.md@abcdef12:40\n```\n"
	cites := ParseCitations(body)
	if len(cites) != 2 {
		t.Fatalf("citations = %+v", cites)
	}
	if cites[0].Line != 10 || cites[0].End != 12 {
		t.Errorf("range = %+v", cites[0])
	}
	if cites[1].Line != 20 || cites[1].Whole {
		t.Errorf("single = %+v", cites[1])
	}
}

func TestBodyLinesExcludesFrontmatter(t *testing.T) {
	if got := BodyLines("---\na: b\n---\n\none\ntwo\n"); got != 2 {
		t.Errorf("body lines = %d, want 2", got)
	}
}
