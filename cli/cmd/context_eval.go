package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/ctxquery"
	"github.com/sandrolain/sdt/internal/search"
	"github.com/sandrolain/sdt/internal/searcheval"
	"github.com/sandrolain/sdt/internal/semantic"
)

const (
	contextEvalModeBoth = "both"
	// contextEvalLimit is the default of `context search`. It is part of the
	// measure: the lexical list enters the fusion, so its length moves the
	// semantic ranking.
	contextEvalLimit = 10
)

// contextEvalLoadSemantic is a variable so a test can make the model unavailable.
var contextEvalLoadSemantic = loadSemanticIndex

type contextEvalMode struct {
	Mode     string                      `json:"mode" yaml:"mode"`
	Measured bool                        `json:"measured" yaml:"measured"`
	Reason   string                      `json:"reason,omitempty" yaml:"reason,omitempty"`
	ByClass  map[string]searcheval.Stats `json:"by_class,omitempty" yaml:"by_class,omitempty"`
	Total    searcheval.Stats            `json:"total" yaml:"total"`
}

type contextEvalCase struct {
	Name  string   `json:"name" yaml:"name"`
	Class string   `json:"class" yaml:"class"`
	Mode  string   `json:"mode" yaml:"mode"`
	Query string   `json:"query" yaml:"query"`
	Rank  int      `json:"rank" yaml:"rank"`
	First []string `json:"first_documents" yaml:"first_documents"`
	MS    float64  `json:"ms" yaml:"ms"`
}

type contextEvalInvalid struct {
	Name    string   `json:"name" yaml:"name"`
	Missing []string `json:"missing" yaml:"missing"`
}

type contextEvalReport struct {
	FloorsChecked bool                 `json:"floors_checked" yaml:"floors_checked"`
	Modes         []contextEvalMode    `json:"modes" yaml:"modes"`
	Cases         []contextEvalCase    `json:"cases" yaml:"cases"`
	Invalid       []contextEvalInvalid `json:"invalid" yaml:"invalid"`
	Failures      []string             `json:"failures" yaml:"failures"`
}

var contextEvalCmd = &cobra.Command{
	Use:   "eval [file...]",
	Short: "Measure corpus search against known answers (read-only)",
	Long: `Run search cases whose answers are known and report how often search finds them.

WHEN — before and after changing ranking, filters or the embedding model.
WHEN NOT — you want to find a document: use sdt context search.

RETURNS — per mode and class: hit@3 (share of cases with an accepted document in
the first three), MRR@10, empty answers and the median time; then the cases that
missed the first three. Each query runs as sdt context search runs it, with its
default limit and statuses. A file holds cases and optional hit@3 floors; with no
argument every ` + "`*.yaml`" + ` under ` + "`context/evals/search/`" + ` runs:

  floor:
    wiki: {lexical: 0.50, semantic: 0.60}
  cases:
    - name: aggregate-size
      class: wiki              # corpus | wiki
      query: how large should an aggregate be
      type: wiki               # optional, as --type
      accept: [context/wiki/aggregate.md]

--all lifts the status filter, as in search, and leaves the floors unchecked.
Exit 1 when a floor is not met, an accepted document does not exist, or
--mode semantic has no model. No document is written.

EXAMPLE — sdt context eval
          sdt context eval --mode lexical --format json`,
	Args: cobra.ArbitraryArgs,
	Run: func(cmd *cobra.Command, args []string) {
		exitWithError(cmd, runContextEval(cmd, args))
	},
}

func runContextEval(cmd *cobra.Command, args []string) error {
	mode := getStringFlag(cmd, "mode", false)
	modes := []string{mode}
	switch mode {
	case searcheval.ModeLexical, searcheval.ModeSemantic:
	case contextEvalModeBoth:
		modes = []string{searcheval.ModeLexical, searcheval.ModeSemantic}
	default:
		return fmt.Errorf("--mode must be lexical, semantic or both, got %q", mode)
	}
	files, err := contextEvalFiles(args)
	if err != nil {
		return err
	}
	cases, floors, err := contextEvalLoad(files)
	if err != nil {
		return err
	}
	report := contextEvalReport{
		FloorsChecked: !getBoolFlag(cmd, "all", false),
		Modes:         []contextEvalMode{}, Cases: []contextEvalCase{}, Failures: []string{},
	}
	cases, report.Invalid = contextEvalSplit(cases)
	if len(cases) > 0 {
		if err := contextEvalMeasure(cmd, modes, cases, &report); err != nil {
			return err
		}
	}
	if report.FloorsChecked {
		report.Failures = contextEvalFailures(report.Modes, floors)
	}
	if err := outputContextEval(cmd, report, len(files) == 0); err != nil {
		return err
	}
	return contextEvalVerdict(mode, report)
}

// contextEvalFiles returns the named files, or every case file of the project.
func contextEvalFiles(args []string) ([]string, error) {
	if len(args) > 0 {
		return args, nil
	}
	files := []string{}
	for _, pattern := range []string{"*.yaml", "*.yml"} {
		found, err := filepath.Glob(filepath.Join("context", "evals", "search", pattern))
		if err != nil {
			return nil, err
		}
		files = append(files, found...)
	}
	slices.Sort(files)
	return files, nil
}

func contextEvalLoad(files []string) ([]searcheval.Case, searcheval.Floors, error) {
	parsed := make([]searcheval.File, 0, len(files))
	for _, file := range files {
		data, err := os.ReadFile(file) //#nosec G304 -- named by the caller or found under the eval directory
		if err != nil {
			return nil, nil, err
		}
		f, err := searcheval.Read(data, file)
		if err != nil {
			return nil, nil, err
		}
		parsed = append(parsed, f)
	}
	return searcheval.Merge(parsed)
}

// contextEvalSplit sets aside the cases naming a document that does not exist:
// they would count as misses of the search, and the defect is in the case.
func contextEvalSplit(cases []searcheval.Case) ([]searcheval.Case, []contextEvalInvalid) {
	valid, invalid := []searcheval.Case{}, []contextEvalInvalid{}
	for _, c := range cases {
		missing := []string{}
		for _, p := range c.Accept {
			if _, err := os.Stat(filepath.FromSlash(p)); err != nil {
				missing = append(missing, p)
			}
		}
		if len(missing) > 0 {
			invalid = append(invalid, contextEvalInvalid{Name: c.Name, Missing: missing})
			continue
		}
		valid = append(valid, c)
	}
	return valid, invalid
}

func contextEvalMeasure(cmd *cobra.Command, modes []string, cases []searcheval.Case, report *contextEvalReport) error {
	ix := ctxBuildSearchIndex(cmd)
	for _, mode := range modes {
		var sem *semantic.Index
		if mode == searcheval.ModeSemantic {
			loaded, err := contextEvalLoadSemantic(cmd, ix)
			if err == nil && !loaded.Available() {
				err = errors.New("the embedding model is not available")
			}
			if err != nil {
				report.Modes = append(report.Modes, contextEvalMode{Mode: mode, Reason: err.Error()})
				continue
			}
			sem = loaded
		}
		results := make([]searcheval.CaseResult, 0, len(cases))
		for _, c := range cases {
			out, result, err := contextEvalRun(cmd, ix, sem, c)
			if err != nil {
				return fmt.Errorf("case %q: %w", c.Name, err)
			}
			out.Mode = mode
			results = append(results, result)
			report.Cases = append(report.Cases, out)
		}
		s := searcheval.Measure(results)
		report.Modes = append(report.Modes, contextEvalMode{Mode: mode, Measured: true, ByClass: s.ByClass, Total: s.Total})
	}
	return nil
}

// contextEvalRun answers one case as `context search` would; sem is nil in the
// lexical mode.
func contextEvalRun(cmd *cobra.Command, ix *search.Index, sem *semantic.Index, c searcheval.Case) (contextEvalCase, searcheval.CaseResult, error) {
	// The scope `context search` applies when only --type and --all are given.
	filter := ctxquery.Filter{Kinds: stringList(c.Type)}
	if !getBoolFlag(cmd, "all", false) {
		filter.Statuses = ctxSearchDefaultStatuses(filter.Kinds)
	}
	q := search.HybridQuery{Q: c.Query, Max: contextEvalLimit, Filter: &filter}
	var (
		res search.Results
		err error
	)
	start := time.Now()
	if sem != nil {
		res, err = ix.SearchHybrid(cmd.Context(), q, search.HybridOptions{Semantic: sem})
	} else {
		res, err = ix.SearchQuery(q)
	}
	ms := float64(time.Since(start).Microseconds()) / 1000
	if err != nil {
		return contextEvalCase{}, searcheval.CaseResult{}, err
	}
	docs := make([]string, 0, len(res.Results))
	for _, r := range res.Results {
		docs = append(docs, r.Path)
	}
	docs = searcheval.Distinct(docs)
	rank := searcheval.Rank(c.Accept, docs)
	return contextEvalCase{Name: c.Name, Class: c.Class, Query: c.Query, Rank: rank, First: docs[:min(3, len(docs))], MS: ms},
		searcheval.CaseResult{Class: c.Class, Rank: rank, MS: ms, Empty: len(docs) == 0}, nil
}

// contextEvalFailures compares the measured modes with their floors. A floor no
// case measures is a failure too: it would otherwise guard nothing in silence.
func contextEvalFailures(modes []contextEvalMode, floors searcheval.Floors) []string {
	failures := []string{}
	for _, m := range modes {
		if !m.Measured {
			continue
		}
		for _, class := range []string{searcheval.ClassCorpus, searcheval.ClassWiki} {
			floor, ok := floors[class][m.Mode]
			if !ok {
				continue
			}
			s, measured := m.ByClass[class]
			switch {
			case !measured:
				failures = append(failures, fmt.Sprintf("%s %s has a floor but no measured case", m.Mode, class))
			case s.HitAt3 < floor:
				failures = append(failures, fmt.Sprintf("%s %s hit@3 %.2f below floor %.2f", m.Mode, class, s.HitAt3, floor))
			}
		}
	}
	return failures
}

func contextEvalVerdict(mode string, r contextEvalReport) error {
	if len(r.Invalid) > 0 {
		return fmt.Errorf("%d case(s) name a document that does not exist", len(r.Invalid))
	}
	if len(r.Failures) > 0 {
		return fmt.Errorf("%d search floor(s) not met", len(r.Failures))
	}
	if mode == searcheval.ModeSemantic && len(r.Modes) > 0 && !r.Modes[0].Measured {
		return fmt.Errorf("semantic mode not measured: %s", r.Modes[0].Reason)
	}
	return nil
}
