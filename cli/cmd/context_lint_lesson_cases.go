package cmd

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sandrolain/sdt/internal/contextteaching"
)

// ── lesson case checks ────────────────────────────────────────────────────────
//
// A concept with a teaching package takes its worked example and its transfer
// from the package's cases (instructions/lesson.md): each section cites one case,
// a different one, or says its example is invented because no unused case is
// left. A concept with no package is not judged here, and neither is
// teachability: `learn check` never reads these findings.

var (
	// lessonCaseRegexp is a citation line: `case: cases/<unit>#<case-id>`.
	lessonCaseRegexp = regexp.MustCompile("(?m)^\\s*(?:[-*]\\s+)?case:\\s*`?(cases/[a-z0-9][a-z0-9/_.-]*#[a-z0-9][a-z0-9_.-]*)`?\\s*$")
	// lessonInventedRegexp marks an example the lesson made up, with the
	// mechanism it keeps.
	lessonInventedRegexp = regexp.MustCompile(`(?m)^\s*(?:[-*]\s+)?invented:\s*\S`)
)

// lessonCitedCases returns the case references a section cites.
func lessonCitedCases(section string) []string {
	var refs []string
	for _, m := range lessonCaseRegexp.FindAllStringSubmatch(section, -1) {
		refs = append(refs, m[1])
	}
	return refs
}

// lintLessonCases checks a lesson's two teaching sections against the cases of
// its concept's package.
func lintLessonCases(path, content, kind string) []ctxLintIssue {
	if kind != ctxTypeLesson {
		return nil
	}
	rel, err := filepath.Rel(sdtLearningDir, path)
	if err != nil {
		return nil
	}
	// An unreadable package is the package's own finding.
	view, err := learnMatterOf(strings.TrimSuffix(filepath.ToSlash(rel), sdtMarkdownExt))
	if err != nil || view == nil {
		return nil
	}
	var issues []ctxLintIssue
	add := func(format string, args ...any) {
		issues = append(issues, ctxLintIssue{Path: path, Priority: ctxLintWarning, Message: fmt.Sprintf(format, args...)})
	}
	cases := map[string]contextteaching.Case{}
	usable := map[string]bool{}
	for _, c := range view.Cases {
		cases[c.Ref] = c
		if !c.Missing {
			usable[c.Ref] = true
		}
	}
	_, sections := markdownSections(documentBody(content))
	worked := ""
	for _, name := range []string{lessonWorkedSection, lessonTransferSection} {
		section := sections[name]
		if strings.TrimSpace(section) == "" {
			continue
		}
		refs := lessonCitedCases(section)
		switch {
		case len(refs) > 1:
			add("`## %s` cites more than one case", name)
		case len(refs) == 1:
			c, ok := cases[refs[0]]
			switch {
			case !ok:
				add("`## %s` cites %s, which is not a case of the concept's package", name, refs[0])
			case c.Missing:
				add("`## %s` cites %s, which does not resolve", name, refs[0])
			case refs[0] == worked:
				add("`## Worked example` and `## Transfer` cite the same case %s", refs[0])
			}
		case !lessonInventedRegexp.MatchString(section):
			add("`## %s` cites no case (`case: cases/<unit>#<case-id>`) and is not marked `invented: <mechanism>`", name)
		case len(usable) > 1 || len(usable) == 1 && !usable[worked]:
			add("`## %s` is invented while the package holds an unused case", name)
		}
		if name == lessonWorkedSection && len(refs) == 1 {
			worked = refs[0]
		}
	}
	return issues
}

// lessonCaseSpan returns the source span of the case a worked example cites, or
// "" when it cites none that resolves.
func lessonCaseSpan(example string, view *contextteaching.View) string {
	refs := lessonCitedCases(example)
	if view == nil || len(refs) != 1 {
		return ""
	}
	for _, c := range view.Cases {
		if c.Ref == refs[0] && !c.Missing {
			return c.Span
		}
	}
	return ""
}
