package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sandrolain/sdt/internal/contextteaching"
)

// ── teaching document checks ──────────────────────────────────────────────────
//
// A teaching package carries the matter of one concept, re-expressed at
// extraction, and a shared case document carries the cases packages point at.
// The shape and the pointers are mechanical and checked here; the wording is not,
// so a copied phrase or a surface that changed too little is left to the review
// gates the instruction module names (instructions/teaching.md).

// lintTeaching validates a teaching document against its schema and the corpus.
func lintTeaching(path, content, kind string) []ctxLintIssue {
	if kind != ctxTypeTeaching {
		return nil
	}
	doc, err := contextteaching.Parse(content)
	if err != nil {
		return []ctxLintIssue{{Path: path, Priority: ctxLintWarning, Message: "teaching document is unreadable: " + err.Error()}}
	}
	var issues []ctxLintIssue
	if doc.IsCases {
		if msg := caseQuotationIssue(content); msg != "" {
			issues = append(issues, ctxLintIssue{Path: path, Priority: ctxLintWarning, Message: msg})
		}
	}
	for _, f := range contextteaching.Check(doc, teachingLintEnv{}) {
		prio := ctxLintWarning
		if f.Severity == contextteaching.Suggestion {
			prio = ctxLintSuggestion
		}
		issues = append(issues, ctxLintIssue{Path: path, Priority: prio, Message: f.Message})
	}
	return issues
}

// teachingLintEnv answers the corpus questions a teaching document raises from the
// working tree: the claims of a wiki page and the cases of a case document.
type teachingLintEnv struct{ root string }

// conceptIDRe is the closed shape of a concept id: a corpus id, never a path.
var conceptIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9/_.-]*$`)

// corpusID reports whether id is a corpus id that is safe to join into a path.
func corpusID(id string) bool {
	return conceptIDRe.MatchString(id) && !strings.Contains(id, "..")
}

func (e teachingLintEnv) PageClaims(concept string) (map[string]string, bool) {
	if !corpusID(concept) {
		return nil, false
	}
	data, err := os.ReadFile(filepath.Join(e.root, sdtWikiDir, filepath.FromSlash(concept)+sdtMarkdownExt)) //#nosec G304 G703 -- concept matched the corpus-id shape above
	if err != nil {
		return nil, false
	}
	return contextteaching.ClaimDigests(documentBody(string(data))), true
}

func (e teachingLintEnv) CaseDoc(caseDoc string) (string, bool) {
	if !corpusID(caseDoc) || !strings.HasPrefix(caseDoc, contextteaching.CasesPrefix) {
		return "", false
	}
	data, err := os.ReadFile(filepath.Join(e.root, sdtTeachingDir, filepath.FromSlash(caseDoc)+sdtMarkdownExt)) //#nosec G304 G703 -- caseDoc matched the corpus-id shape above
	if err != nil {
		return "", false
	}
	return string(data), true
}

var _ contextteaching.Env = teachingLintEnv{}
