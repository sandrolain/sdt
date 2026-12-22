package cmd

import (
	"slices"
	"testing"
)

// scopeFixture writes one document per state sharing a token, so the scope of a
// search can be read off its result set.
func scopeFixture(t *testing.T) {
	t.Helper()
	runInTempDir(t)
	for _, d := range []struct{ path, kind, status string }{
		{"plan/done", "plan", "completed"},
		{"plan/dropped", "plan", "abandoned"},
		{"analysis/current", "analysis", "active"},
		{"analysis/old", "analysis", "archived"},
		{"decisions/0001-kept", "decision", "accepted"},
		{"decisions/0002-refused", "decision", "rejected"},
		{"decisions/0003-replaced", "decision", "superseded"},
		{"decisions/0004-deprecated", "decision", "deprecated"},
		{"sources/lost", "source", "gone"},
		{"sources/withdrawn", "source", "retired"},
		{"notes/plain", "notes", ""},
		{"wiki/draft", "wiki", "draft"},
	} {
		status := ""
		if d.status != "" {
			status = "status: " + d.status + "\n"
		}
		writeCtxDoc(t, "context/"+d.path+".md",
			"---\nkind: "+d.kind+"\ntitle: page\nsummary: page\n"+status+"---\n\n## Body\n\nquasar\n")
	}
}

var (
	scopeLive = []string{
		"context/analysis/current.md", "context/decisions/0001-kept.md", "context/notes/plain.md",
		"context/plan/done.md", "context/wiki/draft.md",
	}
	scopeRetired = []string{
		"context/analysis/old.md", "context/decisions/0002-refused.md", "context/decisions/0003-replaced.md",
		"context/decisions/0004-deprecated.md", "context/plan/dropped.md", "context/sources/lost.md",
		"context/sources/withdrawn.md",
	}
)

func TestContextSearchDefaultExcludesOnlyRetired(t *testing.T) {
	scopeFixture(t)
	everything := slices.Sorted(slices.Values(slices.Concat(scopeLive, scopeRetired)))
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"default", nil, scopeLive},
		{"all", []string{"--all"}, everything},
		{"type", []string{"--type", "decision"}, []string{"context/decisions/0001-kept.md"}},
		{"explicit retired status", []string{"--status", "archived"}, []string{"context/analysis/old.md"}},
		{"explicit live status", []string{"--status", "completed"}, []string{"context/plan/done.md"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctxSearchIndex = nil
			args := append([]string{"quasar", "--format", "json", "--limit", "50"}, tc.args...)
			got := searchHitPaths(t, execute(t, contextSearchCmd, nil, args...))
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("got  %v\nwant %v", got, tc.want)
			}
		})
	}
}

// TestRetiredStatusesFollowTheRegistry: the list hides a document from every
// default search, so it must hold each type's retired word and no live one.
func TestRetiredStatusesFollowTheRegistry(t *testing.T) {
	retired := ctxRetiredStatuses()
	live := []string{"active", "draft", "current", "accepted", "completed", "proposed", "postponed", "resolved"}
	known := map[string]bool{}
	for _, tp := range contextTypeList {
		if tp.retiredStatus != "" && !slices.Contains(retired, tp.retiredStatus) {
			t.Errorf("%s: retired status %q is not in the list", tp.kind, tp.retiredStatus)
		}
		live = append(live, tp.defaultStatus)
		for _, s := range tp.statuses {
			known[s] = true
		}
	}
	for _, s := range retired {
		if slices.Contains(live, s) {
			t.Errorf("%q is a live status", s)
		}
		if !known[s] {
			t.Errorf("%q belongs to no type", s)
		}
	}
	if !slices.IsSorted(retired) || len(slices.Compact(slices.Clone(retired))) != len(retired) {
		t.Errorf("the list must be sorted and without repeats: %v", retired)
	}
}
