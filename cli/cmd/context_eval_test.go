package cmd

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/search"
	"github.com/sandrolain/sdt/internal/semantic"
)

const evalCasesPath = "context/evals/search/cases.yaml"

// evalFixture writes a corpus whose lexical answers are known by hand: each
// token names exactly one reachable document, except those the cases miss.
func evalFixture(t *testing.T, cases string) {
	t.Helper()
	runInTempDir(t)
	for _, d := range []struct{ kind, slug, status, body string }{
		{"wiki", "live", "active", "quasar"},
		{"wiki", "draft", "draft", "nebula"},
		{"wiki", "old", "archived", "pulsar"},
		{"analysis", "one", "active", "meteor"},
		{"analysis", "two", "active", "comet"},
	} {
		writeCtxDoc(t, "context/"+d.kind+"/"+d.slug+".md",
			"---\nkind: "+d.kind+"\nid: "+d.slug+"\ntitle: "+d.slug+"\nstatus: "+d.status+"\nsummary: page\n---\n\n## Body\n\n"+d.body+"\n")
	}
	if cases != "" {
		writeCtxDoc(t, evalCasesPath, cases)
	}
}

func evalCase(name, class, query, accept string) string {
	c := "  - name: " + name + "\n    class: " + class + "\n    query: " + query + "\n"
	if class == "wiki" {
		c += "    type: wiki\n"
	}
	return c + "    accept: [" + accept + "]\n"
}

// evalStandardCases gives wiki 2 of 3 (the archived page is out of reach) and
// corpus 1 of 2 (the query names the other analysis).
func evalStandardCases() string {
	return "cases:\n" +
		evalCase("live", "wiki", "quasar", "context/wiki/live.md") +
		evalCase("draft", "wiki", "nebula", "context/wiki/draft.md") +
		evalCase("old", "wiki", "pulsar", "context/wiki/old.md") +
		evalCase("one", "corpus", "meteor", "context/analysis/one.md") +
		evalCase("wrong", "corpus", "comet", "context/analysis/one.md")
}

// runEval runs the command and returns its output with the exit code, 0 when
// the command never asked to exit.
func runEval(t *testing.T, args ...string) (string, int) {
	t.Helper()
	ctxSearchIndex = nil
	code := 0
	orig := exit
	exit = func(c int) { code = c }
	defer func() { exit = orig }()
	return string(execute(t, contextEvalCmd, nil, args...)), code
}

func stubEvalSemantic(t *testing.T, ix *semantic.Index, err error) {
	t.Helper()
	orig := contextEvalLoadSemantic
	contextEvalLoadSemantic = func(*cobra.Command, *search.Index) (*semantic.Index, error) { return ix, err }
	t.Cleanup(func() { contextEvalLoadSemantic = orig })
}

func assertContains(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("output misses %q:\n%s", want, out)
		}
	}
}

func TestContextEvalTextReportsMeasuresAndMisses(t *testing.T) {
	evalFixture(t, evalStandardCases())
	out, code := runEval(t, "--mode", "lexical")
	if code != 0 {
		t.Fatalf("a miss without a floor must not fail, exit %d", code)
	}
	assertContains(t, out,
		"lexical  corpus  cases 2  hit@3 0.50  MRR@10 0.500  empty 0",
		"lexical  wiki    cases 3  hit@3 0.67  MRR@10 0.667  empty 1",
		"lexical  total   cases 5  hit@3 0.60  MRR@10 0.600  empty 1",
		"miss  lexical  old  rank -  first -",
		"miss  lexical  wrong  rank -  first context/analysis/two.md",
	)
	if c, w, tot := strings.Index(out, "  corpus "), strings.Index(out, "  wiki "), strings.Index(out, "  total "); c > w || w > tot {
		t.Errorf("rows must come as corpus, wiki, total:\n%s", out)
	}
}

func TestContextEvalStructuredOutputIsOneDocument(t *testing.T) {
	evalFixture(t, evalStandardCases()+evalCase("gone", "wiki", "quasar", "context/wiki/gone.md"))
	stubEvalSemantic(t, nil, errors.New("no cached model"))
	for format, decode := range map[string]func([]byte, any) error{
		"json": json.Unmarshal,
		"yaml": func(b []byte, v any) error { return yaml.Unmarshal(b, v) },
	} {
		t.Run(format, func(t *testing.T) {
			out, code := runEval(t, "--format", format)
			if code != 1 {
				t.Errorf("an invalid case must exit 1, got %d", code)
			}
			var r contextEvalReport
			if err := decode([]byte(out), &r); err != nil {
				t.Fatalf("not one document: %v\n%s", err, out)
			}
			if len(r.Modes) != 2 || !r.FloorsChecked {
				t.Fatalf("report header = %+v", r)
			}
			lex, sem := r.Modes[0], r.Modes[1]
			if !lex.Measured || lex.Total.Cases != 5 || lex.Total.HitAt3 != 0.6 || lex.ByClass["corpus"].HitAt3 != 0.5 {
				t.Errorf("lexical summary = %+v", lex)
			}
			if sem.Measured || sem.Reason != "no cached model" {
				t.Errorf("semantic must carry its real reason: %+v", sem)
			}
			if len(r.Cases) != 5 || r.Cases[0].Rank != 1 || len(r.Cases[0].First) == 0 {
				t.Errorf("cases = %+v", r.Cases)
			}
			want := []contextEvalInvalid{{Name: "gone", Missing: []string{"context/wiki/gone.md"}}}
			if !reflect.DeepEqual(r.Invalid, want) {
				t.Errorf("invalid = %+v", r.Invalid)
			}
		})
	}
}

func TestContextEvalMissingDocumentFailsAndIsNotMeasured(t *testing.T) {
	evalFixture(t, "cases:\n"+
		evalCase("live", "wiki", "quasar", "context/wiki/live.md")+
		evalCase("gone", "wiki", "quasar", "context/wiki/gone.md"))
	out, code := runEval(t, "--mode", "lexical")
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	assertContains(t, out, "invalid  gone  missing context/wiki/gone.md", "wiki    cases 1  hit@3 1.00")
}

func TestContextEvalFloors(t *testing.T) {
	for _, tc := range []struct {
		name, floor string
		code        int
		want        string
	}{
		{"met", "floor:\n  wiki: {lexical: 0.66}\n", 0, "hit@3 0.67"},
		{"not met", "floor:\n  wiki: {lexical: 0.70}\n", 1, "fail  lexical wiki hit@3 0.67 below floor 0.70"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evalFixture(t, tc.floor+evalStandardCases())
			out, code := runEval(t, "--mode", "lexical")
			if code != tc.code {
				t.Errorf("exit = %d, want %d", code, tc.code)
			}
			assertContains(t, out, tc.want)
		})
	}
	t.Run("class without cases", func(t *testing.T) {
		evalFixture(t, "floor:\n  corpus: {lexical: 0.10}\ncases:\n"+evalCase("live", "wiki", "quasar", "context/wiki/live.md"))
		out, code := runEval(t, "--mode", "lexical")
		if code != 1 {
			t.Errorf("a floor nothing measures must fail, exit %d", code)
		}
		assertContains(t, out, "fail  lexical corpus has a floor but no measured case")
	})
}

func TestContextEvalAllLiftsStatusesAndSkipsFloors(t *testing.T) {
	evalFixture(t, "floor:\n  corpus: {lexical: 1.0}\n"+evalStandardCases())
	out, code := runEval(t, "--mode", "lexical", "--all")
	if code != 0 {
		t.Errorf("--all must not check floors, exit %d", code)
	}
	assertContains(t, out, "wiki    cases 3  hit@3 1.00", "floors not checked (--all)")
}

func TestContextEvalSemanticUnavailable(t *testing.T) {
	cases := "cases:\n" + evalCase("live", "wiki", "quasar", "context/wiki/live.md")
	for _, tc := range []struct {
		name, mode, reason string
		ix                 *semantic.Index
		err                error
		code               int
	}{
		{"error in both", "both", "no cached model", nil, errors.New("no cached model"), 0},
		{"error in semantic", "semantic", "no cached model", nil, errors.New("no cached model"), 1},
		{"unusable index in both", "both", "the embedding model is not available", &semantic.Index{}, nil, 0},
		{"unusable index in semantic", "semantic", "the embedding model is not available", &semantic.Index{}, nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evalFixture(t, cases)
			stubEvalSemantic(t, tc.ix, tc.err)
			out, code := runEval(t, "--mode", tc.mode)
			if code != tc.code {
				t.Errorf("exit = %d, want %d", code, tc.code)
			}
			assertContains(t, out, "semantic: not measured ("+tc.reason+")")
			if tc.mode == "both" {
				assertContains(t, out, "lexical  wiki ")
			}
		})
	}
}

// TestContextEvalSemanticUsesTheIndex: the query shares no word with the page,
// so only the embeddings can return it.
func TestContextEvalSemanticUsesTheIndex(t *testing.T) {
	probeSemanticModel(t)
	evalFixture(t, "cases:\n"+evalCase("space", "wiki", "astronomy", "context/wiki/live.md"))
	out, code := runEval(t, "--semantic-model", "BASE2M")
	if code != 0 {
		t.Errorf("exit = %d", code)
	}
	assertContains(t, out,
		"lexical  wiki    cases 1  hit@3 0.00  MRR@10 0.000  empty 1",
		"semantic wiki    cases 1  hit@3 1.00")
}

func TestContextEvalInputErrors(t *testing.T) {
	t.Run("no case file", func(t *testing.T) {
		evalFixture(t, "")
		out, code := runEval(t)
		if code != 0 {
			t.Errorf("exit = %d", code)
		}
		assertContains(t, out, "no eval cases under context/evals/search")
	})
	t.Run("no case file in json", func(t *testing.T) {
		evalFixture(t, "")
		out, _ := runEval(t, "--format", "json")
		if !json.Valid([]byte(out)) {
			t.Errorf("invalid JSON: %s", out)
		}
	})
	t.Run("unknown mode", func(t *testing.T) {
		evalFixture(t, evalStandardCases())
		if out, code := runEval(t, "--mode", "fuzzy"); code != 1 || out != "" {
			t.Errorf("exit = %d, output %q", code, out)
		}
	})
	t.Run("duplicate name in one file", func(t *testing.T) {
		one := evalCase("same", "wiki", "quasar", "context/wiki/live.md")
		evalFixture(t, "cases:\n"+one+one)
		if _, code := runEval(t, "--mode", "lexical"); code != 1 {
			t.Errorf("exit = %d, want 1", code)
		}
	})
	t.Run("missing explicit file", func(t *testing.T) {
		evalFixture(t, "")
		if _, code := runEval(t, "nope.yaml"); code != 1 {
			t.Errorf("exit = %d, want 1", code)
		}
	})
}

func contextTree(t *testing.T) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir("context", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p) //#nosec G304 -- test fixture
		tree[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestContextEvalWritesNothingUnderContext(t *testing.T) {
	evalFixture(t, evalStandardCases())
	before := contextTree(t)
	runEval(t, "--mode", "lexical")
	if after := contextTree(t); !reflect.DeepEqual(before, after) {
		t.Errorf("context/ changed: %v -> %v", before, after)
	}
}

func searchHitPaths(t *testing.T, out []byte) []string {
	t.Helper()
	var res struct {
		Results []ctxSearchHit `json:"results"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	paths := []string{}
	for _, h := range res.Results {
		paths = append(paths, h.Path)
	}
	return paths
}

// TestContextEvalAnswersAsSearchDoes: the evaluation is worth something only if
// it ranks what a user would get from the same query.
func TestContextEvalAnswersAsSearchDoes(t *testing.T) {
	for _, args := range [][]string{nil, {"--all"}} {
		evalFixture(t, evalStandardCases())
		out, _ := runEval(t, append([]string{"--mode", "lexical", "--format", "json"}, args...)...)
		var r contextEvalReport
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatal(err)
		}
		for _, c := range r.Cases {
			ctxSearchIndex = nil
			search := append([]string{c.Query, "--format", "json"}, args...)
			if c.Class == "wiki" {
				search = append(search, "--type", "wiki")
			}
			if got := searchHitPaths(t, execute(t, contextSearchCmd, nil, search...)); !reflect.DeepEqual(got, c.First) {
				t.Errorf("search %v = %v, eval = %v", search, got, c.First)
			}
		}
	}
}
