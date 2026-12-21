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
		{"no quotation marks", row("c-aaaaaaaa", "A system is", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "quotation marks"},
		{"one quotation mark", row("c-aaaaaaaa", "\"A system is", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, "quotation marks"},
		{"punctuation after the words", row("c-aaaaaaaa", "\"its weakest link\"", "A", "refs/x.md@abcdef12:3-4", "r"), quotationRead, ""},
		{"third row", row("c-aaaaaaaa", "\"A system is\"", "A", "refs/x.md@abcdef12:3-4", "r") + "| c-aaaaaaaa | \"only as strong\" | A | refs/x.md@abcdef12:3-4 | r |\n| c-aaaaaaaa | \"weakest link\" | A | refs/x.md@abcdef12:3-4 | r |\n", quotationRead, "at most 2"},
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
