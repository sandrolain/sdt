package cmd

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

// citationSpanRegexp matches a citation that names its lines: group 1 the source,
// group 2 the first line, group 3 the last one when the citation gives a range.
var citationSpanRegexp = regexp.MustCompile(`(refs/[A-Za-z0-9_./-]+)@[0-9a-f]{6,}:([0-9]+)(?:-([0-9]+))?`)

// headingOnlySpans returns the cited spans that cover nothing but headings and
// blank lines, so cannot carry the sentence that cites them. A source that
// cannot be read, or a range outside it, is left to the citation checks.
func headingOnlySpans(body string, read func(ref string) ([]string, bool)) []string {
	var found []string
	seen := map[string]bool{}
	for _, m := range citationSpanRegexp.FindAllStringSubmatch(stripInlineCode(stripFencedCode(body)), -1) {
		ref, span := m[1], m[2]
		end := m[2]
		if m[3] != "" {
			end = m[3]
			span += "-" + m[3]
		}
		first, errFirst := strconv.Atoi(m[2])
		last, errLast := strconv.Atoi(end)
		lines, ok := read(ref)
		if errFirst != nil || errLast != nil || !ok || first < 1 || last < first || last > len(lines) || seen[ref+":"+span] {
			continue
		}
		if onlyHeadings(lines[first-1 : last]) {
			seen[ref+":"+span] = true
			found = append(found, ref+":"+span)
		}
	}
	return found
}

// lintWikiSpans warns about the citations of a page that land on headings only.
func lintWikiSpans(b *wikiIssueBuilder, path, body string) {
	for _, span := range headingOnlySpans(body, readCorpusLines) {
		b.add(path, ctxLintWarning, "citation %s covers only headings and blank lines", span)
	}
}

func onlyHeadings(lines []string) bool {
	for _, line := range lines {
		if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "#") {
			return false
		}
	}
	return true
}

// readCorpusLines reads a cited source as lines, numbered as citations number them.
func readCorpusLines(ref string) ([]string, bool) {
	path, err := resolveCorpusFile(ref)
	if err != nil {
		return nil, false
	}
	data, err := os.ReadFile(path) //#nosec G304 -- corpus path resolved under context/
	if err != nil {
		return nil, false
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"), true
}
