package cmd

import (
	"os"
	"strings"
	"testing"
)

func writeLegacyFrontmatterConfig(t *testing.T, value string) {
	t.Helper()
	data, err := os.ReadFile(sdtConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(data), "instructions:\n", "instructions:\n  frontmatter: "+value+"\n", 1)
	if updated == string(data) {
		t.Fatal("generated config has no instructions block")
	}
	if err := os.WriteFile(sdtConfigFile, []byte(updated), 0o600); err != nil { //#nosec G306 -- test fixture
		t.Fatal(err)
	}
}

// TestFrontmatterFamiliesAreAlwaysOn pins the always-on behavior, including
// when an old project config stores an empty family list.
func TestFrontmatterFamiliesAreAlwaysOn(t *testing.T) {
	setupContextProject(t)
	writeLegacyFrontmatterConfig(t, "[]")
	writeCtxDoc(t, "context/analysis/ax.md",
		"---\nkind: analysis\nsummary: s\nlinks: none\nmaturity: stable\nevidence_class: nonsense\nrigor: P9\n---\nbody\n")

	out := string(execute(t, contextLintCmd, nil, "--format", "json"))
	for _, want := range []string{"`maturity`", "`evidence_class`", "`rigor`", "missing `objective`"} {
		if !strings.Contains(out, want) {
			t.Errorf("always-on family finding missing (%q):\n%s", want, out)
		}
	}

	// The base keys remain mandatory.
	writeCtxDoc(t, "context/notes/base.md", "---\nkind: notes\n---\nbody\n")
	shouldExitWithCode(t, 1, func() string {
		out = string(execute(t, contextLintCmd, nil, "--format", "json"))
		return out
	})
	if !strings.Contains(out, "mandatory `summary`") {
		t.Errorf("a base key stopped being mandatory:\n%s", out)
	}
}

// TestPartialLegacyFrontmatterListDoesNotDisableChecks proves a saved subset
// cannot turn off checks that it does not name.
func TestPartialLegacyFrontmatterListDoesNotDisableChecks(t *testing.T) {
	setupContextProject(t)
	writeLegacyFrontmatterConfig(t, "[maturity]")
	writeCtxDoc(t, "context/analysis/ax.md",
		"---\nkind: analysis\nsummary: s\nlinks: none\nmaturity: stable\nevidence_class: nonsense\nrigor: P9\n---\nbody\n")

	out := string(execute(t, contextLintCmd, nil, "--format", "json"))
	for _, want := range []string{"`maturity` \\\"stable\\\" is outside the vocabulary", "`evidence_class` \\\"nonsense\\\" is outside the vocabulary", "`rigor` \\\"P9\\\" is outside the dial"} {
		if !strings.Contains(out, want) {
			t.Errorf("legacy family list suppressed an always-on finding (%q):\n%s", want, out)
		}
	}
}

func TestWarrantCheckRunsWhenMaturityIsEstablished(t *testing.T) {
	setupContextProject(t)
	writeCtxDoc(t, "context/notes/w.md",
		"---\nkind: notes\nsummary: s\nagent: a\nmaturity: established\n---\nbody\n")
	out := string(execute(t, contextLintCmd, nil, "--format", "json"))
	if !strings.Contains(out, "without `warrant`") {
		t.Errorf("the always-on warrant check produced no finding:\n%s", out)
	}
}

// TestLegacyFrontmatterFamilyValuesAreIgnored proves stale and unknown legacy
// values are ignored by init, refresh and lint.
func TestLegacyFrontmatterFamilyValuesAreIgnored(t *testing.T) {
	runInTempDir(t)
	execute(t, agentInitCmd, nil, "--project", "p", "--yes")
	writeLegacyFrontmatterConfig(t, "[maturty]")

	execute(t, agentRefreshCmd, nil)
	execute(t, agentInitCmd, nil, "--project", "p", "--yes", "--force")

	config, err := os.ReadFile(sdtConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(config), "frontmatter:") {
		t.Errorf("rewritten config retained the removed family selector:\n%s", config)
	}

	writeCtxDoc(t, "context/notes/n.md", "---\nkind: notes\nsummary: s\nagent: a\n---\nbody\n")
	out := string(execute(t, contextLintCmd, nil, "--format", "json"))
	if strings.Contains(out, "unknown frontmatter family") {
		t.Errorf("lint treated a legacy family value as an error:\n%s", out)
	}
}

// TestVocabPrintsFrontmatterFamilies proves the discovery surface lists every
// family as always on and retains its covered keys.
func TestVocabPrintsFrontmatterFamilies(t *testing.T) {
	setupContextProject(t)
	out := string(execute(t, contextVocabCmd, nil))
	if !strings.Contains(out, "frontmatter lint families (always on)") {
		t.Fatalf("vocab does not identify always-on families:\n%s", out)
	}
	if !strings.Contains(out, "maturity [always on]") || !strings.Contains(out, "`maturity`, `superseded_by`") {
		t.Errorf("vocab does not report always-on family keys:\n%s", out)
	}
}
