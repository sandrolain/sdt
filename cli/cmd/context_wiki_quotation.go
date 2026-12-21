package cmd

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/sandrolain/sdt/internal/contextwiki"
)

// Decision 0060: a wiki page may quote its source explicitly, in its `## Quotations`
// table, within these limits. The lint checks what is mechanical: the claim exists,
// the text is in the cited lines, the size, and that author and reason are given.
// Whether a reason holds, and whether the same words appear outside the table, are
// left to the reviewer (instructions/teaching.md).
const (
	quotationHeading  = "## Quotations"
	quotationMaxWords = 25
	quotationMaxRows  = 2
	quotationColumns  = 5
)

var quotationReplacer = strings.NewReplacer("“", `"`, "”", `"`, "‘", "'", "’", "'")

// quotationTable returns the data rows of the page's `## Quotations` table.
func quotationTable(body string) (rows [][]string, found bool) {
	in := false
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == quotationHeading:
			in, found = true, true
		case in && strings.HasPrefix(t, "## "):
			in = false
		case in && strings.HasPrefix(t, "|"):
			cells := strings.Split(strings.Trim(t, "|"), "|")
			for i := range cells {
				cells[i] = strings.TrimSpace(cells[i])
			}
			if quotationHeaderOrRule(cells) {
				continue
			}
			rows = append(rows, cells)
		}
	}
	return rows, found
}

func quotationHeaderOrRule(cells []string) bool {
	if len(cells) > 0 && strings.EqualFold(cells[0], "claim") {
		return true
	}
	for _, c := range cells {
		if strings.Trim(c, "-: ") != "" {
			return false
		}
	}
	return true
}

// quotationText normalises curly marks and spacing, so only the words are compared.
func quotationText(s string) string {
	return strings.Join(strings.Fields(quotationReplacer.Replace(s)), " ")
}

// quotationMarked returns the text between the marks that enclose a quote cell.
func quotationMarked(cell string) (string, bool) {
	s := quotationText(cell)
	for _, pair := range [][2]string{{`"`, `"`}, {"'", "'"}, {"«", "»"}} {
		if len(s) >= len(pair[0])+len(pair[1]) && strings.HasPrefix(s, pair[0]) && strings.HasSuffix(s, pair[1]) {
			return strings.TrimSpace(s[len(pair[0]) : len(s)-len(pair[1])]), true
		}
	}
	return s, false
}

// containsWholeWords reports whether quote occurs in text without cutting a word
// at either end.
func containsWholeWords(text, quote string) bool {
	t, q := []rune(text), []rune(quote)
	for i := 0; i+len(q) <= len(t); i++ {
		end := i + len(q)
		if string(t[i:end]) == quote && !insideWord(t, i) && !insideWord(t, end) {
			return true
		}
	}
	return false
}

// insideWord reports whether cutting t before index i would split a word; an
// apostrophe or hyphen between two letters belongs to the word.
func insideWord(t []rune, i int) bool {
	if i <= 0 || i >= len(t) {
		return false
	}
	wordRune := func(k int) bool {
		if k < 0 || k >= len(t) {
			return false
		}
		return unicode.IsLetter(t[k]) || unicode.IsDigit(t[k])
	}
	joiner := func(k int) bool { return (t[k] == '\'' || t[k] == '-') && wordRune(k-1) && wordRune(k+1) }
	return (wordRune(i-1) || joiner(i-1)) && (wordRune(i) || joiner(i))
}

// quotationFindings checks the `## Quotations` table of a wiki page; claimIDs are
// the claim ids the page carries and read returns a cited source as lines.
func quotationFindings(body string, claimIDs map[string]bool, read func(ref string) ([]string, bool)) []string {
	rows, found := quotationTable(body)
	if !found {
		return nil
	}
	var out []string
	if len(rows) > quotationMaxRows {
		out = append(out, fmt.Sprintf("a page quotes at most %d times; the table has %d rows", quotationMaxRows, len(rows)))
	}
	for i, r := range rows {
		n := i + 1
		if len(r) != quotationColumns {
			out = append(out, fmt.Sprintf("quotation %d has %d columns, the table needs %d (claim, quote, author, span, why)", n, len(r), quotationColumns))
			continue
		}
		claim, author, span, why := r[0], r[2], r[3], r[4]
		quote, marked := quotationMarked(r[1])
		if !claimIDs[claim] {
			out = append(out, fmt.Sprintf("quotation %d names claim %s, which the page does not carry", n, claim))
		}
		if author == "" {
			out = append(out, fmt.Sprintf("quotation %d names no author", n))
		}
		if why == "" {
			out = append(out, fmt.Sprintf("quotation %d gives no reason: say what rewording would lose", n))
		}
		if w := len(strings.Fields(quote)); w > quotationMaxWords {
			out = append(out, fmt.Sprintf("quotation %d runs to %d words, at most %d", n, w, quotationMaxWords))
		}
		switch {
		case quote == "":
			out = append(out, fmt.Sprintf("quotation %d is empty", n))
			continue
		case !marked:
			out = append(out, fmt.Sprintf("quotation %d is not in quotation marks", n))
			continue
		}
		if msg := quotationInSpan(n, quote, span, read); msg != "" {
			out = append(out, msg)
		}
	}
	return out
}

// quotationInSpan checks that the quotation is a run of the cited lines.
func quotationInSpan(n int, quote, span string, read func(string) ([]string, bool)) string {
	m := citationSpanRegexp.FindStringSubmatch(span)
	if m == nil {
		return fmt.Sprintf("quotation %d: the span must name its lines (refs/<file>@<sha>:<from>-<to>)", n)
	}
	first, errFirst := strconv.Atoi(m[2])
	last, errLast := first, error(nil)
	if m[3] != "" {
		last, errLast = strconv.Atoi(m[3])
	}
	if errFirst != nil || errLast != nil {
		return fmt.Sprintf("quotation %d: the span must name its lines (refs/<file>@<sha>:<from>-<to>)", n)
	}
	lines, ok := read(m[1])
	if !ok || first < 1 || last < first || last > len(lines) {
		return fmt.Sprintf("quotation %d: cited lines %s:%d-%d cannot be read", n, m[1], first, last)
	}
	if !containsWholeWords(quotationText(strings.Join(lines[first-1:last], " ")), quote) {
		return fmt.Sprintf("quotation %d: the text was not found in the cited lines %s:%d-%d", n, m[1], first, last)
	}
	return ""
}

// lintWikiQuotations adds the findings of a page's quotation table.
func lintWikiQuotations(b *wikiIssueBuilder, path, body string) {
	ids := map[string]bool{}
	for _, m := range contextwiki.ClaimIDRegexp.FindAllStringSubmatch(body, -1) {
		ids[m[1]] = true
	}
	for _, msg := range quotationFindings(body, ids, readCorpusLines) {
		b.add(path, ctxLintWarning, "%s", msg)
	}
}

// caseQuotationIssue reports a case document that carries a quotation table: a
// quotation would make the source recognisable, so a case never quotes.
func caseQuotationIssue(body string) string {
	if _, found := quotationTable(body); found {
		return "a teaching case never quotes: remove the `## Quotations` section"
	}
	return ""
}
