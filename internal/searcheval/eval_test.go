package searcheval

import (
	"reflect"
	"testing"
)

func TestMeasure(t *testing.T) {
	results := []CaseResult{
		{Class: ClassWiki, Rank: 1, MS: 2},
		{Class: ClassWiki, Rank: 0, MS: 8, Empty: true},
		{Class: ClassWiki, Rank: 4, MS: 6},
		{Class: ClassCorpus, Rank: 2, MS: 100},
	}
	before := append([]CaseResult(nil), results...)
	got := Measure(results)
	if !reflect.DeepEqual(results, before) {
		t.Errorf("Measure modified its input: %+v", results)
	}
	want := Summary{
		ByClass: map[string]Stats{
			ClassWiki:   {Cases: 3, HitAt3: 1.0 / 3, MRR10: 1.25 / 3, Empty: 1, MedianMS: 6},
			ClassCorpus: {Cases: 1, HitAt3: 1, MRR10: 0.5, MedianMS: 100},
		},
		Total: Stats{Cases: 4, HitAt3: 0.5, MRR10: 1.75 / 4, Empty: 1, MedianMS: 7},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Measure = %+v, want %+v", got, want)
	}
	if empty := Measure(nil); empty.Total != (Stats{}) {
		t.Errorf("no cases = %+v", empty)
	}
}

func TestRankCountsDistinctDocuments(t *testing.T) {
	docs := []string{"a", "a", "b", "c"}
	for _, tc := range []struct {
		accept []string
		want   int
	}{{[]string{"b"}, 2}, {[]string{"c", "b"}, 2}, {[]string{"z"}, 0}} {
		if got := Rank(tc.accept, docs); got != tc.want {
			t.Errorf("Rank(%v) = %d, want %d", tc.accept, got, tc.want)
		}
	}
}

func TestMerge(t *testing.T) {
	one := File{Floor: Floors{ClassWiki: {ModeLexical: .5}}, Cases: []Case{{Name: "one"}}}
	two := File{Floor: Floors{ClassWiki: {ModeSemantic: .6}}, Cases: []Case{{Name: "two"}}}
	cases, floors, err := Merge([]File{one, two})
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 2 || cases[0].Name != "one" || cases[1].Name != "two" {
		t.Errorf("cases = %+v", cases)
	}
	if want := (Floors{ClassWiki: {ModeLexical: .5, ModeSemantic: .6}}); !reflect.DeepEqual(floors, want) {
		t.Errorf("floors = %+v", floors)
	}
	for name, files := range map[string][]File{
		"name across files": {{Cases: one.Cases}, {Cases: one.Cases}},
		"name in one file":  {{Cases: []Case{{Name: "x"}, {Name: "x"}}}},
		"floor":             {{Floor: one.Floor}, {Floor: one.Floor}},
	} {
		if _, _, err := Merge(files); err == nil {
			t.Errorf("duplicate %s accepted", name)
		}
	}
}

func TestReadStrictRejectsInvalidInput(t *testing.T) {
	bad := []string{
		"unknown: true\ncases: []\n",
		"cases: []\n",
		"cases:\n  - name: ''\n    class: wiki\n    query: q\n    accept: [context/wiki/a.md]\n",
		"cases:\n  - name: n\n    class: nope\n    query: q\n    accept: [context/wiki/a.md]\n",
		"cases:\n  - name: n\n    class: wiki\n    query: ''\n    accept: [context/wiki/a.md]\n",
		"cases:\n  - name: n\n    class: wiki\n    query: q\n    accept: []\n",
		"floor:\n  wiki: {unknown: 0.5}\ncases:\n  - name: n\n    class: wiki\n    query: q\n    accept: [context/wiki/a.md]\n",
		"floor:\n  wiki: {lexical: 1.1}\ncases:\n  - name: n\n    class: wiki\n    query: q\n    accept: [context/wiki/a.md]\n",
	}
	for i, input := range bad {
		if _, err := Read([]byte(input), "cases.yaml"); err == nil {
			t.Errorf("input %d accepted", i)
		}
	}
	good := "floor:\n  wiki: {lexical: 0.5}\ncases:\n  - name: n\n    class: wiki\n    query: q\n    accept: [a.md]\n"
	if f, err := Read([]byte(good), "cases.yaml"); err != nil || len(f.Cases) != 1 || f.Floor[ClassWiki][ModeLexical] != .5 {
		t.Errorf("valid file = %+v, %v", f, err)
	}
}
