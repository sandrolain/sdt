package distill

import (
	"reflect"
	"testing"
)

var matterTestKinds = []string{"case", "pitfall", "figure"}

func TestMatterCellRoundTrip(t *testing.T) {
	for _, cell := range []string{
		"—",
		"none",
		"case, pitfall",
		"case; dropped figure: decorative",
		"none; dropped figure: decorative",
	} {
		if got := ParseMatter(cell).String(); got != cell {
			t.Errorf("ParseMatter(%q).String() = %q", cell, got)
		}
	}
	if ParseMatter("").Declared {
		t.Error("an empty cell declared matter")
	}
	want := Matter{Declared: true, Kinds: []string{"case"}, Dropped: []DroppedMatter{{Kind: "figure", Reason: "decorative"}}}
	if got := ParseMatter("case; dropped figure: decorative"); !reflect.DeepEqual(got, want) {
		t.Errorf("parsed %+v, want %+v", got, want)
	}
}

func TestMatterValidate(t *testing.T) {
	cases := map[string]struct {
		m  Matter
		ok bool
	}{
		"held and dropped": {Matter{Kinds: []string{"case"}, Dropped: []DroppedMatter{{"figure", "noise"}}}, true},
		"unknown kind":     {Matter{Kinds: []string{"story"}}, false},
		"named twice":      {Matter{Kinds: []string{"case"}, Dropped: []DroppedMatter{{"case", "x"}}}, false},
		"no reason":        {Matter{Dropped: []DroppedMatter{{"case", " "}}}, false},
		"separator":        {Matter{Dropped: []DroppedMatter{{"case", "a; b"}}}, false},
	}
	for name, tc := range cases {
		if err := tc.m.Validate(matterTestKinds); (err == nil) != tc.ok {
			t.Errorf("%s: error = %v, want ok=%v", name, err, tc.ok)
		}
	}
}

func TestApplyMatterState(t *testing.T) {
	declared := Matter{Declared: true, Kinds: []string{"case"}}
	covered := []MatterRow{{Kind: "case", Range: Range{Start: 12, End: 13}}}
	cases := map[string]struct {
		state, disposition string
		matter             Matter
		rows               []MatterRow
		kind               string
		navigation         bool
		want               string
	}{
		"ok covered":               {state: StateOK, matter: declared, rows: covered, want: StateOK},
		"ok missing":               {state: StateOK, matter: declared, want: StatePart},
		"wrong kind":               {state: StateOK, matter: declared, rows: []MatterRow{{Kind: "pitfall", Range: Range{Start: 12, End: 13}}}, want: StatePart},
		"row outside":              {state: StateOK, matter: declared, rows: []MatterRow{{Kind: "case", Range: Range{Start: 30, End: 31}}}, want: StatePart},
		"closed not-conceptual":    {state: StateGap, disposition: DispositionNotConceptual, matter: declared, want: StatePart},
		"closed no-op":             {state: StateGap, disposition: DispositionNoOp, matter: declared, want: StatePart},
		"closed covered":           {state: StateGap, disposition: DispositionNotConceptual, matter: declared, rows: covered, want: StateGap},
		"owed gap stays":           {state: StateGap, disposition: DispositionGap, matter: declared, want: StateGap},
		"undeclared":               {state: StateOK, want: StateOK},
		"none":                     {state: StateOK, matter: Matter{Declared: true}, want: StateOK},
		"dropped only":             {state: StateOK, matter: Matter{Declared: true, Dropped: []DroppedMatter{{"case", "x"}}}, want: StateOK},
		"navigation never changes": {state: StateOK, matter: declared, navigation: true, want: StateOK},
		"case study changes":       {state: StateOK, matter: declared, kind: UnitFrontBack, want: StatePart},
	}
	for name, tc := range cases {
		units := []Unit{{Line: 10, End: 20, Kind: tc.kind, Navigation: tc.navigation, State: tc.state, Disposition: tc.disposition, Matter: tc.matter}}
		if got := ApplyMatter(units, tc.rows)[0].State; got != tc.want {
			t.Errorf("%s: state = %s, want %s", name, got, tc.want)
		}
	}
}

func TestCountMatter(t *testing.T) {
	units := []Unit{
		{Matter: Matter{Declared: true, Dropped: []DroppedMatter{{"figure", "x"}}}},
		{},
		{Kind: UnitContainer},
		{Navigation: true},
	}
	got := CountMatter(units, []MatterRow{{Kind: "case"}, {Kind: "case"}})
	if got.Kinds["case"] != 2 || got.Dropped != 1 || got.Undeclared != 1 {
		t.Errorf("counts = %+v", got)
	}
}

func TestParseNavigationUnits(t *testing.T) {
	units, _ := Parse("# Title\n## Intro\n## Case Study: one\n# Chapter 1. A\n## B\n# Index\n## Entries\n", Options{})
	got := map[string]bool{}
	for _, u := range units {
		if u.Kind != UnitContainer {
			got[u.Title] = OwesMatter(u)
		}
	}
	want := map[string]bool{"Title": true, "Intro": true, "Case Study: one": true, "B": true, "Entries": false}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("units owing matter = %v, want %v", got, want)
	}
}

func TestOpenUnits(t *testing.T) {
	declared := Matter{Declared: true, Kinds: []string{"case"}}
	dropped := Matter{Declared: true, Dropped: []DroppedMatter{{"case", "x"}}}
	cases := map[string]struct {
		unit Unit
		rows []MatterRow
		open bool
	}{
		"part gap is open":          {unit: Unit{State: StatePart, Disposition: DispositionGap}, open: true},
		"part no-op is not open":    {unit: Unit{State: StatePart, Disposition: DispositionNoOp}},
		"part not-conceptual":       {unit: Unit{State: StatePart, Disposition: DispositionNotConceptual}},
		"gap no-op is not open":     {unit: Unit{State: StateGap, Disposition: DispositionNoOp}},
		"gap owed is open":          {unit: Unit{State: StateGap, Disposition: DispositionGap}, open: true},
		"ok is not open":            {unit: Unit{State: StateOK, Disposition: "—"}},
		"missing on no-op is open":  {unit: Unit{State: StateGap, Disposition: DispositionNoOp, Matter: declared}, open: true},
		"missing on ok is open":     {unit: Unit{State: StateOK, Disposition: "—", Matter: declared}, open: true},
		"dropped kind not open":     {unit: Unit{State: StateOK, Disposition: "—", Matter: dropped}},
		"covered matter not open":   {unit: Unit{State: StateOK, Disposition: "—", Matter: declared}, rows: []MatterRow{{Kind: "case", Range: Range{Start: 10, End: 12}}}},
		"navigation owes no matter": {unit: Unit{State: StateOK, Disposition: "—", Matter: declared, Navigation: true}},
		"container is never open":   {unit: Unit{Kind: UnitContainer, State: StatePart, Disposition: DispositionGap}},
	}
	for name, tc := range cases {
		tc.unit.Line, tc.unit.End = 10, 20
		got := OpenUnits([]Unit{tc.unit}, tc.rows)
		if (len(got) == 1) != tc.open {
			t.Errorf("%s: open = %v, want %v", name, len(got) == 1, tc.open)
		}
	}
}

func TestOpenUnitsNamesMissingKinds(t *testing.T) {
	units := []Unit{{Line: 10, End: 20, State: StatePart, Disposition: DispositionNoOp,
		Matter: Matter{Declared: true, Kinds: []string{"case", "pitfall"}}}}
	got := OpenUnits(units, []MatterRow{{Kind: "pitfall", Range: Range{Start: 12, End: 13}}})
	if len(got) != 1 || !reflect.DeepEqual(got[0].Missing, []string{"case"}) {
		t.Errorf("open = %+v, want one unit missing case", got)
	}
}
