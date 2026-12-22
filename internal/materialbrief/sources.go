package materialbrief

import (
	"fmt"
	"slices"
	"strings"
)

// ClaimFields is what a brief needs to know about one live wiki claim to judge its sources: the
// digest of the claim and of each optional field ("" when the claim has none).
type ClaimFields struct {
	Digest            string
	MechanismDigest   string
	CounterCaseDigest string
}

// Lookups gives VerifySources access to the live corpus without importing it.
type Lookups struct {
	// Claim resolves `page-id#c-xxxxxxxx` parts to the live claim, or false when it is gone.
	Claim func(page, claimID string) (ClaimFields, bool)
	// Case resolves a `cases/<unit>#<case-id>` reference, or false when it is gone.
	Case func(ref string) (CaseFields, bool)
	// Quotations returns the quotations the page holds now; nil means they cannot be checked.
	Quotations func(page string) []Quotation
}

// CaseFields is what a brief needs to know about one live teaching case.
type CaseFields struct {
	Digest   string
	Data     string
	Expected string
}

// VerifySources compares a brief's sources with the live corpus and returns one finding per
// difference: a claim, mechanism, counter-case or case whose pinned version is not the live
// digest, and an exercise that no longer holds its case's data and expected answer.
func (b Brief) VerifySources(l Lookups) []string {
	var findings []string
	cases := map[string]CaseFields{}
	for _, s := range b.Sources {
		var want string
		switch s.Kind {
		case SourceClaim, SourceMechanism, SourceCounterCase:
			page, id, ok := strings.Cut(s.Ref, "#")
			if !ok {
				findings = append(findings, fmt.Sprintf("%s source %q is not a page#claim reference", s.Kind, s.Ref))
				continue
			}
			live, found := l.Claim(page, id)
			if !found {
				findings = append(findings, fmt.Sprintf("%s source %s no longer resolves to a claim", s.Kind, s.Ref))
				continue
			}
			want = map[string]string{SourceClaim: live.Digest, SourceMechanism: live.MechanismDigest, SourceCounterCase: live.CounterCaseDigest}[s.Kind]
		case SourceCase:
			live, found := l.Case(s.Ref)
			if !found {
				findings = append(findings, fmt.Sprintf("case source %s no longer resolves to a case", s.Ref))
				continue
			}
			cases[s.Ref], want = live, live.Digest
		default:
			continue
		}
		if want == "" {
			findings = append(findings, fmt.Sprintf("%s source %s: the claim carries no such field any more", s.Kind, s.Ref))
		} else if want != s.Version {
			findings = append(findings, fmt.Sprintf("%s source %s is stale: pinned %s, live %s", s.Kind, s.Ref, s.Version, want))
		}
	}
	if l.Quotations != nil {
		for _, q := range b.Quotations {
			page, _, _ := strings.Cut(q.Claim, "#")
			if !slices.Contains(l.Quotations(page), q) {
				findings = append(findings, fmt.Sprintf("quotation %s is no longer held identically by the page", q.Claim))
			}
		}
	}
	for i, d := range b.ExerciseData {
		live, ok := cases[d.Source]
		if ok && (strings.Join(d.Data, "\n") != live.Data || d.Expected != live.Expected) {
			findings = append(findings, fmt.Sprintf("exercise_data[%d]: data or expected differ from the recorded case %s", i, d.Source))
		}
	}
	return findings
}
