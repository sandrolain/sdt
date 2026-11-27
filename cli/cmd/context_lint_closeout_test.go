package cmd

import (
	"strings"
	"testing"
)

func TestLintCloseoutSignalReview(t *testing.T) {
	placeholder := "_" + closeoutMarker("Signal review") + "_"
	cases := []struct {
		name string
		kind string
		body string
		want int
	}{
		{
			name: "generated placeholder",
			kind: ctxTypeWorklog,
			body: "### Closeout — 2026-01-01 — plan\n- **Signal review**: " + placeholder + "\n",
			want: 1,
		},
		{
			name: "none is complete",
			kind: ctxTypeWorklog,
			body: "### Closeout — 2026-01-01 — plan\n- **Signal review**: none\n",
		},
		{
			name: "routed value is complete",
			kind: ctxTypeWorklog,
			body: "### Closeout — 2026-01-01 — plan\n- **Signal review**: routed: analysis/follow-up.md\n",
		},
		{
			name: "unrelated prose is ignored",
			kind: ctxTypeWorklog,
			body: "## Signal review\n- **Signal review**: " + placeholder + "\n",
		},
		{
			name: "only closeout fields are inspected",
			kind: ctxTypeWorklog,
			body: "### Closeout — 2026-01-01 — first\n- **Signal review**: none\n### Notes\n- **Signal review**: " + placeholder + "\n",
		},
		{
			name: "multiple closeouts each report placeholders",
			kind: ctxTypeWorklog,
			body: "### Closeout — 2026-01-01 — first\n- **Signal review**: " + placeholder + "\n### Closeout — 2026-01-02 — second\n- **Signal review**: " + placeholder + "\n",
			want: 2,
		},
		{
			name: "other kinds are ignored",
			kind: ctxTypeAnalysis,
			body: "### Closeout — 2026-01-01 — plan\n- **Signal review**: " + placeholder + "\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := lintCloseoutSignalReview("worklog.md", tc.body, tc.kind)
			if len(got) != tc.want {
				t.Fatalf("got %d findings, want %d: %#v", len(got), tc.want, got)
			}
			for _, issue := range got {
				if issue.Priority != ctxLintSuggestion {
					t.Errorf("priority = %q, want SUGGESTION", issue.Priority)
				}
				if !strings.Contains(issue.Message, "routed destination or `none`") {
					t.Errorf("message does not advise routing or none: %q", issue.Message)
				}
			}
		})
	}
}
