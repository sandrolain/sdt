package distill

import "testing"

const flatSource = `# Tending a Window Herb Box

## Choosing soil

Loose soil drains well.

## Index

### Entries

soil

## Watering

Water when the top is dry.
`

const flatPrefaceSource = `# Preface

## Why this leaflet

Because.

# Choosing soil

Loose soil drains well.

## Case Study of one box

A box.

### Its soil

Sand.

# Index

## Entries

# Watering

Water when the top is dry.
`

type unitClass struct {
	kind       string
	navigation bool
	chapter    string
}

func classesByTitle(source string) (map[string]unitClass, Stats) {
	units, stats := Parse(source, Options{})
	got := map[string]unitClass{}
	for _, u := range units {
		got[u.Title] = unitClass{u.Kind, u.Navigation, u.Chapter}
	}
	return got, stats
}

func TestParseChapterlessClassifiesByTitle(t *testing.T) {
	cases := map[string]struct {
		source string
		want   map[string]unitClass
	}{
		"sections under a title": {flatSource, map[string]unitClass{
			"Tending a Window Herb Box": {UnitFrontBack, false, ""},
			"Choosing soil":             {UnitSection, false, ""},
			"Index":                     {UnitContainer, true, ""},
			"Entries":                   {UnitFrontBack, true, "Index"},
			"Watering":                  {UnitSection, false, ""},
		}},
		"front matter ends at its level": {flatPrefaceSource, map[string]unitClass{
			"Preface":               {UnitContainer, true, ""},
			"Why this leaflet":      {UnitFrontBack, true, "Preface"},
			"Choosing soil":         {UnitSection, false, ""},
			"Case Study of one box": {UnitFrontBack, false, ""},
			"Its soil":              {UnitFrontBack, false, ""},
			"Index":                 {UnitContainer, true, ""},
			"Entries":               {UnitFrontBack, true, "Index"},
			"Watering":              {UnitSection, false, ""},
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, stats := classesByTitle(tc.source)
			if !stats.Chapterless {
				t.Error("stats.Chapterless = false")
			}
			for title, want := range tc.want {
				if got[title] != want {
					t.Errorf("%q = %+v, want %+v", title, got[title], want)
				}
			}
		})
	}
}

func TestParseChapteredKeepsPositionalRule(t *testing.T) {
	got, stats := classesByTitle("# Title\n\n# Preface\n\n# Introduction\n\n# Chapter 1. Soil\n\n## Loam\n")
	if stats.Chapterless {
		t.Error("stats.Chapterless = true")
	}
	for title, kind := range map[string]string{"Title": UnitFrontBack, "Introduction": UnitFrontBack, "Loam": UnitSection} {
		if got[title].kind != kind {
			t.Errorf("%q kind = %q, want %q", title, got[title].kind, kind)
		}
	}
}

func TestParseDocumentTitleSaysNothingAboutSections(t *testing.T) {
	cases := map[string]struct {
		source    string
		titleKind string
		titleEnd  int
	}{
		"bare title":       {"# Index Tuning Basics\n\n## Keys\n\nA.\n", UnitFrontBack, 2},
		"title with prose": {"# Preface to Tuning\n\nIntro.\n\n## Keys\n\nA.\n", UnitSection, 4},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			units, _ := Parse(tc.source, Options{})
			title, keys := units[0], units[1]
			if title.Kind != tc.titleKind || title.End != tc.titleEnd || title.Navigation {
				t.Errorf("title = %+v", title)
			}
			if keys.Kind != UnitSection || keys.Navigation {
				t.Errorf("section = %+v", keys)
			}
		})
	}
}
