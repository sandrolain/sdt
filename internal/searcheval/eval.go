// Package searcheval parses search evaluation cases and computes retrieval measures.
package searcheval

import (
	"fmt"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
)

// Classes of case, in the order reports print them.
const (
	ClassCorpus = "corpus"
	ClassWiki   = "wiki"
)

// Ranking modes a floor can name.
const (
	ModeLexical  = "lexical"
	ModeSemantic = "semantic"
)

// Case is one query with the documents that answer it.
type Case struct {
	Name   string   `yaml:"name"`
	Class  string   `yaml:"class"`
	Query  string   `yaml:"query"`
	Type   string   `yaml:"type,omitempty"`
	Accept []string `yaml:"accept"`
}

// Floors holds the lowest accepted hit@3 by class, then by mode.
type Floors map[string]map[string]float64

// File is the content of one case file.
type File struct {
	Floor Floors `yaml:"floor,omitempty"`
	Cases []Case `yaml:"cases"`
}

// CaseResult is the outcome of one case; Rank 0 means no accepted document.
type CaseResult struct {
	Class string
	Rank  int
	MS    float64
	Empty bool
}

// Stats are the measures of a group of cases.
type Stats struct {
	Cases    int     `json:"cases" yaml:"cases"`
	HitAt3   float64 `json:"hit_at_3" yaml:"hit_at_3"`
	MRR10    float64 `json:"mrr_at_10" yaml:"mrr_at_10"`
	Empty    int     `json:"empty_answers" yaml:"empty_answers"`
	MedianMS float64 `json:"median_ms" yaml:"median_ms"`
}

// Summary holds the measures by class and over all cases.
type Summary struct {
	ByClass map[string]Stats
	Total   Stats
}

// Read parses one case file and rejects unknown keys and incomplete cases.
func Read(data []byte, name string) (File, error) {
	var f File
	if err := yaml.UnmarshalWithOptions(data, &f, yaml.Strict()); err != nil {
		return f, fmt.Errorf("%s: %w", name, err)
	}
	if len(f.Cases) == 0 {
		return f, fmt.Errorf("%s: no cases", name)
	}
	if err := f.Floor.validate(); err != nil {
		return f, fmt.Errorf("%s: %w", name, err)
	}
	for _, c := range f.Cases {
		if err := c.validate(); err != nil {
			return f, fmt.Errorf("%s: case %q: %w", name, c.Name, err)
		}
	}
	return f, nil
}

func knownClass(class string) bool { return class == ClassCorpus || class == ClassWiki }

func (f Floors) validate() error {
	for class, modes := range f {
		if !knownClass(class) {
			return fmt.Errorf("floor: unknown class %q", class)
		}
		for mode, v := range modes {
			if mode != ModeLexical && mode != ModeSemantic {
				return fmt.Errorf("floor %s: unknown mode %q", class, mode)
			}
			if !(v >= 0 && v <= 1) {
				return fmt.Errorf("floor %s/%s outside 0..1", class, mode)
			}
		}
	}
	return nil
}

func (c Case) validate() error {
	if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Query) == "" || len(c.Accept) == 0 {
		return fmt.Errorf("name, query and accept must be non-empty")
	}
	if !knownClass(c.Class) {
		return fmt.Errorf("unknown class %q", c.Class)
	}
	for _, p := range c.Accept {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("accept contains an empty path")
		}
	}
	return nil
}

// Merge joins case files in the given order; a case name or a floor set twice
// is an error.
func Merge(files []File) ([]Case, Floors, error) {
	var cases []Case
	floors, names := Floors{}, map[string]bool{}
	for _, f := range files {
		for _, c := range f.Cases {
			if names[c.Name] {
				return nil, nil, fmt.Errorf("duplicate case name %q", c.Name)
			}
			names[c.Name] = true
			cases = append(cases, c)
		}
		for class, modes := range f.Floor {
			if floors[class] == nil {
				floors[class] = map[string]float64{}
			}
			for mode, v := range modes {
				if _, ok := floors[class][mode]; ok {
					return nil, nil, fmt.Errorf("duplicate floor %s/%s", class, mode)
				}
				floors[class][mode] = v
			}
		}
	}
	return cases, floors, nil
}

// Rank returns the 1-based position of the first accepted path among the
// distinct documents, or 0 when none is accepted.
func Rank(accept, documents []string) int {
	for i, path := range Distinct(documents) {
		if slices.Contains(accept, path) {
			return i + 1
		}
	}
	return 0
}

// Distinct keeps the first occurrence of each path: a search returns sections,
// so one document can appear more than once.
func Distinct(documents []string) []string {
	out := make([]string, 0, len(documents))
	for _, path := range documents {
		if !slices.Contains(out, path) {
			out = append(out, path)
		}
	}
	return out
}

// Measure computes the measures of each class and of all cases together.
func Measure(results []CaseResult) Summary {
	groups := map[string][]CaseResult{}
	for _, r := range results {
		groups[r.Class] = append(groups[r.Class], r)
	}
	s := Summary{ByClass: map[string]Stats{}, Total: measure(results)}
	for class, group := range groups {
		s.ByClass[class] = measure(group)
	}
	return s
}

func measure(results []CaseResult) Stats {
	s := Stats{Cases: len(results)}
	if len(results) == 0 {
		return s
	}
	times := make([]float64, 0, len(results))
	hits, reciprocal := 0, 0.0
	for _, r := range results {
		if r.Rank > 0 && r.Rank <= 3 {
			hits++
		}
		if r.Rank > 0 && r.Rank <= 10 {
			reciprocal += 1 / float64(r.Rank)
		}
		if r.Empty {
			s.Empty++
		}
		times = append(times, r.MS)
	}
	n := float64(len(results))
	s.HitAt3, s.MRR10, s.MedianMS = float64(hits)/n, reciprocal/n, median(times)
	return s
}

func median(values []float64) float64 {
	x := slices.Sorted(slices.Values(values))
	m := len(x) / 2
	if len(x)%2 == 1 {
		return x[m]
	}
	return (x[m-1] + x[m]) / 2
}
