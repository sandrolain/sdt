package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sandrolain/sdt/internal/contextteaching"
)

// learnMatterOf reads the teaching package of a concept, the matter a lesson is
// built from. A concept with no package has none, which is not an error.
func learnMatterOf(concept string) (*contextteaching.View, error) {
	if !corpusID(concept) {
		return nil, nil
	}
	path := filepath.Join(sdtTeachingDir, filepath.FromSlash(concept)+sdtMarkdownExt)
	data, err := os.ReadFile(path) //#nosec G304 G703 -- concept matched the corpus-id shape above
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("teaching package %s: %w", filepath.ToSlash(path), err)
	}
	view, err := contextteaching.Resolve(string(data), teachingLintEnv{})
	if err != nil {
		return nil, fmt.Errorf("teaching package %s: %w", filepath.ToSlash(path), err)
	}
	return view, nil
}

// addMatter attaches the concept's matter to the bundle, or says why it cannot.
func (b *learnLessonBundle) addMatter() {
	view, err := learnMatterOf(b.Concept)
	if err != nil {
		b.Missing = append(b.Missing, err.Error())
		return
	}
	b.Matter = view
}

// matterText renders the matter for a human reader: what there is to draw on,
// and whether it still rests on the claims the page holds.
func matterText(out *strings.Builder, v *contextteaching.View) {
	if v == nil {
		return
	}
	fmt.Fprintf(out, "  matter: %s · %d row(s) · %d seed(s) · %d case(s)\n", v.Matter, len(v.Rows), len(v.Seeds), len(v.Cases))
	if len(v.StaleClaims) > 0 {
		fmt.Fprintf(out, "  stale claims: %s\n", strings.Join(v.StaleClaims, ", "))
	}
	for _, r := range v.Rows {
		fmt.Fprintf(out, "  [%s] %s %s\n", r.ID, r.Kind, r.Datum)
	}
	for _, s := range v.Seeds {
		fmt.Fprintf(out, "  seed %s (%s, claim %s) %s\n        expected: %s\n", s.ID, s.Type, s.Claim, s.Prompt, s.Expected)
	}
	for _, c := range v.Cases {
		state := c.Digest
		if c.Missing {
			state = "missing"
		}
		fmt.Fprintf(out, "  case %s %s\n", c.Ref, state)
	}
}
