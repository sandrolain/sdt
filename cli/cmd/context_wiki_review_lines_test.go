package cmd

import (
	"strings"
	"testing"
)

func TestReceiptLintReviewLines(t *testing.T) {
	const bookHead = "source: refs/x.md\nroute: book-scale\n"
	const singleHead = "source: refs/x.md\nroute: single-pass\n"
	const passed = "reader_check: pass (concepts: a, b)\nsource_review: fail (cases: cases/u#one)\n"
	cases := []struct {
		name, block, want string
	}{
		{"recorded", bookHead + passed, ""},
		{"book-scale owes both", bookHead, "missing reader_check|missing source_review"},
		{"single-pass may omit", singleHead, ""},
		{"single-pass may leave them pending", singleHead + "reader_check: pending\nsource_review: pending\n", ""},
		{"pending is owed on book-scale", bookHead + "reader_check: pending\nsource_review: pending\n", "reader_check is pending|source_review is pending"},
		{"vocabulary", singleHead + "reader_check: mostly (concepts: a)\n", `reader_check "mostly" is not one of`},
		{"detail", singleHead + "reader_check: pass\nsource_review: pass (concepts: a)\n", "reader_check names no `(concepts: …)`|source_review names no `(cases: …)`"},
		{"empty", singleHead + "source_review:\n", "missing source_review"},
		{"single-pass with a case owes the source review", singleHead + "matter: example=1 case=2\n", "missing source_review"},
		{"single-pass with a case leaves it pending", singleHead + "matter: example=0 case=1\nsource_review: pending\n", "source_review is pending"},
		{"single-pass with a case and a review", singleHead + "matter: case=1\nsource_review: pass (cases: cases/u#one)\n", ""},
		{"single-pass without cases", singleHead + "matter: example=2 case=0\n", ""},
		{"single-pass with a case still may skip the reader", singleHead + "matter: case=1\nreader_check: pending\nsource_review: pass (cases: cases/u#one)\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, f := range lintReceiptBlock("p", 1, tc.block) {
				if strings.Contains(f.Message, "reader_check") || strings.Contains(f.Message, "source_review") {
					got = append(got, f.Message)
				}
			}
			all := strings.Join(got, "\n")
			if tc.want == "" && all != "" {
				t.Errorf("unexpected: %s", all)
			}
			for _, want := range strings.Split(tc.want, "|") {
				if !strings.Contains(all, want) {
					t.Errorf("want %q in %q", want, all)
				}
			}
		})
	}
}

func TestReceiptBlockLeavesReviewsPending(t *testing.T) {
	block := receiptBlock(wikiCoverageReport{})
	for _, want := range []string{"reader_check: pending\n", "source_review: pending\n"} {
		if !strings.Contains(block, want) {
			t.Errorf("missing %q in:\n%s", want, block)
		}
	}
}
