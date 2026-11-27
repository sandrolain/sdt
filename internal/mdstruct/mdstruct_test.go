package mdstruct

import (
	"strings"
	"testing"
)

func TestSplitSectionsBasic(t *testing.T) {
	doc := "intro line\n\n## One\n\nbody one\n\n### One A\n\nbody a\n\n## Two\n\nbody two\n"
	secs := SplitSections(doc)
	if len(secs) != 4 {
		t.Fatalf("expected 4 sections, got %d: %+v", len(secs), secs)
	}
	if secs[0].Heading != "" || secs[0].Level != 0 {
		t.Errorf("expected a level-0 preamble, got %+v", secs[0])
	}
	want := []struct {
		id      string
		heading string
		level   int
	}{
		{"section", "", 0},
		{"one", "One", 2},
		{"one-a", "One A", 3},
		{"two", "Two", 2},
	}
	for i, w := range want {
		if secs[i].ID != w.id || secs[i].Heading != w.heading || secs[i].Level != w.level {
			t.Errorf("section %d = %+v, want id=%q heading=%q level=%d", i, secs[i], w.id, w.heading, w.level)
		}
	}
	if secs[1].StartLine != 3 || secs[1].EndLine != 6 {
		t.Errorf("unexpected One line range: %d-%d", secs[1].StartLine, secs[1].EndLine)
	}
}

func TestSplitSectionsIgnoresFencedHeadings(t *testing.T) {
	doc := "## Real\n\n" + "```go\n// ## Not a heading\nfunc f() {}\n```\n\n## Also real\n\nbody\n"
	secs := SplitSections(doc)
	if len(secs) != 2 {
		t.Fatalf("expected 2 sections, got %d: %+v", len(secs), secs)
	}
	if secs[0].ID != "real" || secs[1].ID != "also-real" {
		t.Errorf("unexpected ids: %q, %q", secs[0].ID, secs[1].ID)
	}
	if !strings.Contains(secs[0].Body, "## Not a heading") {
		t.Errorf("fenced heading line must stay in the body:\n%s", secs[0].Body)
	}
}

func TestSplitSectionsRepeatedHeadingOrdinal(t *testing.T) {
	doc := "## Notes\n\na\n\n## Notes\n\nb\n"
	secs := SplitSections(doc)
	if secs[0].ID != "notes" || secs[1].ID != "notes-2" {
		t.Errorf("expected notes / notes-2, got %q / %q", secs[0].ID, secs[1].ID)
	}
}

func TestSplitSectionsNoHeadingAndEmpty(t *testing.T) {
	secs := SplitSections("just a body\nsecond line")
	if len(secs) != 1 || secs[0].Level != 0 || !strings.Contains(secs[0].Body, "second line") {
		t.Errorf("unexpected single-section split: %+v", secs)
	}
	if got := SplitSections(""); len(got) != 0 {
		t.Errorf("empty document must split to no sections, got %+v", got)
	}
}

func TestSplitSectionsNoTrailingNewline(t *testing.T) {
	doc := "## A\n\nbody without trailing newline"
	secs := SplitSections(doc)
	if len(secs) != 1 {
		t.Fatalf("expected 1 section, got %d", len(secs))
	}
	if secs[0].EndLine != 3 {
		t.Errorf("expected EndLine 3, got %d", secs[0].EndLine)
	}
	if !strings.Contains(secs[0].Body, "body without trailing newline") {
		t.Errorf("body lost:\n%q", secs[0].Body)
	}
}

func TestCompactDropsWholeSectionsWithManifest(t *testing.T) {
	doc := "intro\n\n## Keep\n\nkeep body\n\n## Drop me\n\ndropped body\n\n## Keep too\n\ntoo body\n"
	out, m := Compact(doc, func(s Section) bool { return s.ID == "drop-me" })
	if strings.Contains(out, "dropped body") {
		t.Errorf("dropped body must not survive:\n%s", out)
	}
	if !strings.Contains(out, "keep body") || !strings.Contains(out, "too body") || !strings.Contains(out, "intro") {
		t.Errorf("kept content missing:\n%s", out)
	}
	if len(m.DroppedSections) != 1 {
		t.Fatalf("expected 1 dropped section, got %+v", m.DroppedSections)
	}
	d := m.DroppedSections[0]
	if d.ID != "drop-me" || d.Heading != "Drop me" || d.Hash == "" {
		t.Errorf("unexpected dropped entry: %+v", d)
	}
	if m.OriginalLines <= m.CompactedLines {
		t.Errorf("compaction should reduce lines: %d -> %d", m.OriginalLines, m.CompactedLines)
	}
	if len(m.KeptSections) != 3 { // preamble + two kept headings
		t.Errorf("expected 3 kept sections, got %v", m.KeptSections)
	}
}

func TestCompactKeepsPreambleEvenIfSelected(t *testing.T) {
	doc := "intro\n\n## A\n\na\n"
	out, m := Compact(doc, func(s Section) bool { return true })
	if !strings.Contains(out, "intro") {
		t.Errorf("preamble must always be kept:\n%s", out)
	}
	if len(m.DroppedSections) != 1 || m.DroppedSections[0].ID != "a" {
		t.Errorf("only the heading section should drop: %+v", m.DroppedSections)
	}
}

func TestHeadingAnchor(t *testing.T) {
	cases := map[string]string{
		"Wave 1 — start here": "wave-1-start-here",
		"## Heading anchors":  "heading-anchors",
		"Multiple   spaces":   "multiple-spaces",
		"Path/like.name":      "path-like-name",
		"":                    "",
	}
	for in, want := range cases {
		if got := HeadingAnchor(in); got != want {
			t.Errorf("HeadingAnchor(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSplitSectionsBoundaryIsFlat pins the documented rule: a section ends at
// the next heading at any level, so a subsection is its own section and the
// parent's body stops before it.
func TestSplitSectionsBoundaryIsFlat(t *testing.T) {
	doc := "## Parent\n\nparent body\n\n### Child\n\nchild body\n\n## Next\n\nnext body\n"
	secs := SplitSections(doc)
	if len(secs) != 3 {
		t.Fatalf("expected 3 sections, got %d: %+v", len(secs), secs)
	}
	if got := secs[0].Body; got != "## Parent\n\nparent body\n\n" {
		t.Errorf("parent body = %q, want it to stop before the subsection", got)
	}
	if strings.Contains(secs[0].Body, "child body") {
		t.Error("the parent absorbed its subsection's body")
	}
	if got := secs[1].Body; got != "### Child\n\nchild body\n\n" {
		t.Errorf("child body = %q", got)
	}
}

// TestSplitSectionsFourBacktickFenceHoldsThreeBacktickLines pins CommonMark's
// length rule: a four-backtick block is the way to show a fence inside a fence,
// so its inner three-backtick lines are content and the headings around it are
// real sections.
func TestSplitSectionsFourBacktickFenceHoldsThreeBacktickLines(t *testing.T) {
	doc := "## Real\n\n````markdown\n```go\n## not a heading\nfunc f() {}\n```\n````\n\n## Also real\n\nbody\n"
	secs := SplitSections(doc)
	if len(secs) != 2 {
		t.Fatalf("expected 2 sections, got %d: %+v", len(secs), secs)
	}
	if secs[0].ID != "real" || secs[1].ID != "also-real" {
		t.Errorf("unexpected ids: %q, %q", secs[0].ID, secs[1].ID)
	}
	for _, want := range []string{"````markdown", "## not a heading", "````"} {
		if !strings.Contains(secs[0].Body, want) {
			t.Errorf("the whole block must stay in the body, %q missing:\n%s", want, secs[0].Body)
		}
	}
	if strings.Contains(secs[0].Body, "Also real") {
		t.Error("the block swallowed the section after it")
	}
}

// TestSplitSectionsFenceFamiliesDoNotCloseEachOther keeps the two marker
// characters apart: a tilde run inside a backtick block is text, and the block
// closes on its own character only.
func TestSplitSectionsFenceFamiliesDoNotCloseEachOther(t *testing.T) {
	doc := "## Real\n\n```\n~~~\n## not a heading\n~~~\n`````\n\n## Also real\n\nbody\n"
	secs := SplitSections(doc)
	if len(secs) != 2 {
		t.Fatalf("expected 2 sections, got %d: %+v", len(secs), secs)
	}
	if !strings.Contains(secs[0].Body, "## not a heading") {
		t.Errorf("the fenced heading must stay in the body:\n%s", secs[0].Body)
	}
}

func TestSplitSlideSectionsIncludesUntitledSlidesAndIgnoresFencedRulers(t *testing.T) {
	doc := "# Opening claim\n\nopening body\n\n---\n\nuntitled body\n\n<!--\npresenter note\n---\n-->\n<!-- _class: lead -->\n\n```markdown\n<!--\n---\n# not a slide heading\n```\n\n---\n\n## Final claim\n\nfinal body\n"
	sections := SplitSlideSections(doc)
	if len(sections) != 3 {
		t.Fatalf("got %d slides, want 3: %+v", len(sections), sections)
	}
	want := []struct {
		id, heading       string
		level, start, end int
	}{
		{"slide-1", "Opening claim", 1, 1, 4},
		{"slide-2", "", 0, 6, 20},
		{"slide-3", "Final claim", 2, 22, 25},
	}
	for i, expected := range want {
		got := sections[i]
		if got.ID != expected.id || got.Heading != expected.heading || got.Level != expected.level {
			t.Errorf("slide %d identity = %+v, want id=%q heading=%q level=%d", i+1, got, expected.id, expected.heading, expected.level)
		}
		if got.StartLine != expected.start || got.EndLine != expected.end {
			t.Errorf("slide %d lines = %d-%d, want %d-%d", i+1, got.StartLine, got.EndLine, expected.start, expected.end)
		}
	}
	if !strings.Contains(sections[1].Body, "<!--\n---\n# not a slide heading") {
		t.Errorf("fenced ruler or heading was lost from the untitled slide: %q", sections[1].Body)
	}
	for _, comment := range []string{"presenter note\n---", "<!-- _class: lead -->"} {
		if !strings.Contains(sections[1].Body, comment) {
			t.Errorf("slide note/directive %q was lost: %q", comment, sections[1].Body)
		}
	}
}

func TestSplitSlideSectionsRecognizesSupportedRulersAndSetextIsNotBoundary(t *testing.T) {
	for _, ruler := range []string{"***", "___", "- - -", "---"} {
		t.Run(ruler, func(t *testing.T) {
			doc := "## First\n\nfirst body\n\n" + ruler + "\n\nsecond body\n"
			sections := SplitSlideSections(doc)
			if len(sections) != 2 || sections[0].ID != "slide-1" || sections[1].ID != "slide-2" {
				t.Fatalf("ruler %q produced sections %+v", ruler, sections)
			}
		})
	}
	setext := SplitSlideSections("A paragraph\n---\ncontinued body\n")
	if len(setext) != 1 || !strings.Contains(setext[0].Body, "A paragraph\n---") {
		t.Errorf("setext heading was treated as a slide boundary: %+v", setext)
	}
}

func TestSplitSlideSectionsIgnoresIndentedCodeRulers(t *testing.T) {
	for _, ruler := range []string{"    ---", "    ***", "\t___"} {
		t.Run(strings.ReplaceAll(ruler, "\t", "tab"), func(t *testing.T) {
			doc := "first body\n\n" + ruler + "\n    code body\n\n---\n\nsecond body\n"
			sections := SplitSlideSections(doc)
			if len(sections) != 2 {
				t.Fatalf("indented code ruler %q split the deck: %+v", ruler, sections)
			}
			if sections[0].ID != "slide-1" || !strings.Contains(sections[0].Body, ruler) || !strings.Contains(sections[0].Body, "code body") {
				t.Errorf("indented code content was not preserved in slide 1: %+v", sections[0])
			}
			if sections[1].ID != "slide-2" || !strings.Contains(sections[1].Body, "second body") {
				t.Errorf("actual separator did not start slide 2: %+v", sections[1])
			}
		})
	}
}

func TestSplitSlideSectionsKeepsSlideNumbersAcrossEmptySlides(t *testing.T) {
	doc := "first body\n\n---\n\n---\n\nthird body\n"
	sections := SplitSlideSections(doc)
	if len(sections) != 2 {
		t.Fatalf("got %+v, want two non-empty sections", sections)
	}
	if sections[0].ID != "slide-1" || sections[1].ID != "slide-3" {
		t.Errorf("empty slide changed deck numbering: %q, %q", sections[0].ID, sections[1].ID)
	}
}

// TestUnclosedFence names the fence that runs to end of file, with the line and
// the marker an error needs, and stays silent when every fence closes.
func TestUnclosedFence(t *testing.T) {
	cases := []struct {
		name   string
		doc    string
		line   int
		marker string
	}{
		{"backticks", "## A\n\n```go\nbody\n", 3, "```"},
		{"four backticks", "````\n```\nstill open\n", 1, "````"},
		{"tildes", "text\n\n~~~\nbody\n", 3, "~~~"},
		{"closed", "```\nbody\n```\n", 0, ""},
		{"closed by a longer run", "````\n```\n`````\n", 0, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			open := UnclosedFence(c.doc)
			if c.marker == "" {
				if open != nil {
					t.Fatalf("expected every fence closed, got %+v", open)
				}
				return
			}
			if open == nil {
				t.Fatalf("expected an open fence at line %d, got none", c.line)
			}
			if open.Line != c.line || open.Marker != c.marker {
				t.Errorf("open fence = %+v, want line %d marker %q", open, c.line, c.marker)
			}
		})
	}
}

// TestScanFencesMarksDelimitersAndContent pins what the mask means: a delimiter
// is inside the block, and the first line after the close is not.
func TestScanFencesMarksDelimitersAndContent(t *testing.T) {
	lines := []string{"before", "````", "```", "inside", "````", "after"}
	inside, open := ScanFences(lines)
	if open != nil {
		t.Fatalf("unexpected open fence: %+v", open)
	}
	want := []bool{false, true, true, true, true, false}
	for i := range want {
		if inside[i] != want[i] {
			t.Errorf("inside[%d] = %v, want %v (%q)", i, inside[i], want[i], lines[i])
		}
	}
}
