package cmd

import (
	"strings"
	"testing"
)

const quotationHeader = "## Quotations\n\n| claim | quote | author | span | why |\n|---|---|---|---|---|\n"

func quotationRead(ref string) ([]string, bool) {
	if ref != "refs/x.md" {
		return nil, false
	}
	return strings.Split("# Title\n\nA system is\nonly as strong as its weakest link.\nSecond   line here.\n", "\n"), true
}

// quotationMarkupRead is a source with markdown in it: emphasis, a two-line
// blockquote, a link, a code span, an escaped pipe, a list item, a heading,
// an indented code line and an escaped star.
func quotationMarkupRead(ref string) ([]string, bool) {
	if ref != "refs/m.md" {
		return nil, false
	}
	return []string{
		"Teams *really* should listen.",
		"Strong **claim** here and some _soft_ words.",
		"> A system is only as strong",
		"> as its weakest link.",
		"A [linked phrase](https://example.com) here.",
		"Use `go test` for it.",
		"pipes a | b",
		"1. a *numbered* item with snake_case_name",
		"## A *heading* words",
		"    indented code 2 * 3 * 4 and a < b",
		"Escaped \\* star and snake_case_name too.",
		"Plain claim here too.",
	}, true
}

func TestQuotationFindings(t *testing.T) {
	ids := map[string]bool{"c-aaaaaaaa": true}
	row := func(claim, quote, author, span, why string) string {
		return quotationHeader + "| " + claim + " | " + quote + " | " + author + " | " + span + " | " + why + " |\n"
	}
	long := strings.TrimSpace(strings.Repeat("word ", 26))
	longSource := func(string) ([]string, bool) { return []string{long}, true }
	cases := []struct {
		name, body string
		read       func(string) ([]string, bool)
		want       string // substring of the single expected finding; "" means none
	}{
		{"no table", "## Claims\n\nNothing here.\n", quotationRead, ""},
		{"valid, curly quotes", row("c-aaaaaaaa", "“only as strong as its weakest link”", "A. Writer", "refs/x.md@abcdef12:3-4", "the image is the point"), quotationRead, ""},
		{"valid across lines and spaces", row("c-aaaaaaaa", "\"A system is only as strong\"", "A. Writer", "refs/x.md@abcdef12:3-4", "reason"), quotationRead, ""},
		{"unknown claim", row("c-bbbbbbbb", "\"A system is\"", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "claim c-bbbbbbbb"},
		{"text not in the lines", row("c-aaaaaaaa", "\"a system is never strong\"", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "not found"},
		{"text outside the cited lines", row("c-aaaaaaaa", "\"Second line here\"", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "not found"},
		{"too long", row("c-aaaaaaaa", "\""+long+"\"", "A", "refs/x.md@abcdef12:1", "r"), longSource, "26 words"},
		{"empty reason", row("c-aaaaaaaa", "\"A system is\"", "A", "refs/x.md@abcdef12:3-4", " "), quotationRead, "reason"},
		{"empty author", row("c-aaaaaaaa", "\"A system is\"", " ", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "author"},
		{"span without lines", row("c-aaaaaaaa", "\"A system is\"", "A", "refs/x.md@abcdef12", "r"), quotationRead, "span"},
		{"source unreadable", row("c-aaaaaaaa", "\"A system is\"", "A", "refs/y.md@abcdef12:3-4", "r"), quotationRead, "cannot be read"},
		{"wrong column count", quotationHeader + "| c-aaaaaaaa | \"A system is\" |\n", quotationRead, "needs 5"},
		{"empty quote", row("c-aaaaaaaa", "\"\"", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "is empty"},
		{"blank quote cell", row("c-aaaaaaaa", " ", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "is empty"},
		{"starts inside a word", row("c-aaaaaaaa", "\"trong as its weakest\"", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "not found"},
		{"ends inside a word", row("c-aaaaaaaa", "\"as strong as its weak\"", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "not found"},
		{"markup that renders to nothing", row("c-aaaaaaaa", "\"<div>invented words</div>\"", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "not found"},
		{"no quotation marks", row("c-aaaaaaaa", "A system is", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "quotation marks"},
		{"one quotation mark", row("c-aaaaaaaa", "\"A system is", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "quotation marks"},
		{"punctuation after the words", row("c-aaaaaaaa", "\"its weakest link\"", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, ""},
		{"third row", row("c-aaaaaaaa", "\"A system is\"", "A", "refs/x.md@abcdef12:3-4", "r") + "| c-aaaaaaaa | \"only as strong\" | A | refs/x.md@abcdef12:3-4 | r |\n| c-aaaaaaaa | \"weakest link\" | A | refs/x.md@abcdef12:3-4 | r |\n", quotationRead, "at most 2"},
		{"emphasis in the quote", row("c-aaaaaaaa", "\"Plain *claim* here\"", "A", "refs/m.md@abcdef12:12", "r"), quotationMarkupRead, ""},
		{"emphasis in the source", row("c-aaaaaaaa", "\"Strong claim here\"", "A", "refs/m.md@abcdef12:2", "r"), quotationMarkupRead, ""},
		{"underscore emphasis", row("c-aaaaaaaa", "\"some soft words\"", "A", "refs/m.md@abcdef12:2", "r"), quotationMarkupRead, ""},
		{"two-line blockquote", row("c-aaaaaaaa", "\"A system is only as strong as its weakest link\"", "A", "refs/m.md@abcdef12:3-4", "r"), quotationMarkupRead, ""},
		{"link text", row("c-aaaaaaaa", "\"A linked phrase here\"", "A", "refs/m.md@abcdef12:5", "r"), quotationMarkupRead, ""},
		{"link destination", row("c-aaaaaaaa", "\"A linked phrase here https://example.com\"", "A", "refs/m.md@abcdef12:5", "r"), quotationMarkupRead, "not found"},
		{"code span", row("c-aaaaaaaa", "\"Use go test for it\"", "A", "refs/m.md@abcdef12:6", "r"), quotationMarkupRead, ""},
		{"escaped pipe", row("c-aaaaaaaa", "\"pipes a \\| b\"", "A", "refs/m.md@abcdef12:7", "r"), quotationMarkupRead, ""},
		{"list item", row("c-aaaaaaaa", "\"a numbered item with snake_case_name\"", "A", "refs/m.md@abcdef12:8", "r"), quotationMarkupRead, ""},
		{"heading", row("c-aaaaaaaa", "\"A heading words\"", "A", "refs/m.md@abcdef12:9", "r"), quotationMarkupRead, ""},
		{"indented code line", row("c-aaaaaaaa", "\"indented code 2 * 3 * 4 and a < b\"", "A", "refs/m.md@abcdef12:10", "r"), quotationMarkupRead, ""},
		{"escaped star", row("c-aaaaaaaa", "\"Escaped * star and snake_case_name too\"", "A", "refs/m.md@abcdef12:11", "r"), quotationMarkupRead, ""},
		{"altered word in emphasis", row("c-aaaaaaaa", "\"Teams truly should\"", "A", "refs/m.md@abcdef12:1", "r"), quotationMarkupRead, "not found"},
		{"word cut at start in emphasis", row("c-aaaaaaaa", "\"eams really should\"", "A", "refs/m.md@abcdef12:1", "r"), quotationMarkupRead, "not found"},
		{"word cut at end in emphasis", row("c-aaaaaaaa", "\"Teams really shoul\"", "A", "refs/m.md@abcdef12:1", "r"), quotationMarkupRead, "not found"},
		{"markup text outside the cited lines", row("c-aaaaaaaa", "\"Strong claim here\"", "A", "refs/m.md@abcdef12:1", "r"), quotationMarkupRead, "not found"},
		{"quote with an escaped pipe in a cell", row("c-aaaaaaaa", "\"pipes a \\| c\"", "A", "refs/m.md@abcdef12:7", "r"), quotationMarkupRead, "not found"},
		{"table ends at the next section", row("c-aaaaaaaa", "\"A system is\"", "A", "refs/x.md@abcdef12:3-4", "r") + "\n## Other\n\n| a | b |\n|---|---|\n| 1 | 2 |\n", quotationRead, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := quotationFindings(tc.body, ids, tc.read)
			switch {
			case tc.want == "" && len(got) != 0:
				t.Errorf("unexpected findings %v", got)
			case tc.want != "" && (len(got) != 1 || !strings.Contains(got[0], tc.want)):
				t.Errorf("got %v, want one finding containing %q", got, tc.want)
			}
		})
	}
}

func TestContainsWholeWords(t *testing.T) {
	const text = "we don't ship well-known bugs - ever"
	for quote, want := range map[string]bool{
		"don't ship": true, "well-known bugs": true, "bugs - ever": true,
		"we don": false, "t ship": false, "ship well": false, "known bugs": false,
	} {
		if got := containsWholeWords(text, quote); got != want {
			t.Errorf("containsWholeWords(%q) = %v, want %v", quote, got, want)
		}
	}
}

func TestCaseQuotationIssue(t *testing.T) {
	if got := caseQuotationIssue("## Cases\n\ntext\n"); got != "" {
		t.Errorf("clean case flagged: %s", got)
	}
	if got := caseQuotationIssue("## Cases\n\n## Quotations\n\nrow\n"); !strings.Contains(got, "never quotes") {
		t.Errorf("got %q", got)
	}
}
