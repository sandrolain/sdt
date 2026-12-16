package materialbrief

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// ExerciseCase is one recorded exercise case of a practice note: the data a learner works with and
// the answer the exercise expects. It lives in the practice note, outside the guide and outside the
// prompt that writes it, so the answer never travels with the question.
type ExerciseCase struct {
	ID       string
	Title    string
	Data     []string
	Expected string
}

// Digest is the fingerprint a brief pins as the version of its `case` source: twelve hex characters
// over the title, the data in order and the expected answer. A reworded datum moves it; the id does not.
func (c ExerciseCase) Digest() string {
	h := sha256.New()
	for _, part := range append(append([]string{c.Title}, c.Data...), c.Expected) {
		h.Write([]byte(strings.Join(strings.Fields(part), " ")))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

var (
	exerciseHeadingRegexp = regexp.MustCompile(`^###\s+(.+?)\s*\{#(exercise-[0-9]+)\}\s*$`)
	exerciseItemRegexp    = regexp.MustCompile(`^[-*+]\s+(data|expected)\s*:\s*(.+)$`)
)

// ParseExerciseCases reads the `## Exercise data` section of a practice note. Each case is a `###`
// heading carrying its `{#exercise-N}` id, followed by `- data:` items and one `- expected:` item.
// A note with no such section yields none.
func ParseExerciseCases(doc string) []ExerciseCase {
	var cases []ExerciseCase
	in := false
	var current *ExerciseCase
	flush := func() {
		if current != nil {
			cases = append(cases, *current)
			current = nil
		}
	}
	for _, line := range strings.Split(doc, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "## "):
			flush()
			in = trimmed == "## Exercise data"
		case !in:
		case exerciseHeadingRegexp.MatchString(trimmed):
			flush()
			m := exerciseHeadingRegexp.FindStringSubmatch(trimmed)
			current = &ExerciseCase{ID: m[2], Title: m[1]}
		case current != nil:
			if m := exerciseItemRegexp.FindStringSubmatch(trimmed); m != nil {
				if m[1] == "data" {
					current.Data = append(current.Data, strings.TrimSpace(m[2]))
				} else {
					current.Expected = strings.TrimSpace(m[2])
				}
			}
		}
	}
	flush()
	return cases
}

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
	// Practice returns the text of the practice note `practice/<id>`.
	Practice func(ref string) (string, error)
}

// VerifySources compares a brief's revision-3 sources with the live corpus and returns one finding
// per difference: a claim, mechanism or counter-case whose pinned version is not the live digest,
// an exercise whose case is missing or no longer holds the brief's data and expected answer. Earlier
// revisions are not held to these checks; they were written before the sources existed.
func (b Brief) VerifySources(l Lookups) []string {
	if !isRevisionAtLeast(b.Revision, mechanismRevision) {
		return nil
	}
	var findings []string
	versions := map[string]string{}
	for _, s := range b.Sources {
		versions[s.Kind+"\x00"+s.Ref] = s.Version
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
			want := map[string]string{SourceClaim: live.Digest, SourceMechanism: live.MechanismDigest, SourceCounterCase: live.CounterCaseDigest}[s.Kind]
			if want == "" {
				findings = append(findings, fmt.Sprintf("%s source %s: the claim carries no such field any more", s.Kind, s.Ref))
			} else if want != s.Version {
				findings = append(findings, fmt.Sprintf("%s source %s is stale: pinned %s, live %s", s.Kind, s.Ref, s.Version, want))
			}
		}
	}
	for i, d := range b.ExerciseData {
		note, id, ok := strings.Cut(d.Source, "#")
		if !ok {
			continue
		}
		text, err := l.Practice(note)
		if err != nil {
			findings = append(findings, fmt.Sprintf("exercise_data[%d]: %v", i, err))
			continue
		}
		var found *ExerciseCase
		for _, c := range ParseExerciseCases(text) {
			if c.ID == id {
				c := c
				found = &c
			}
		}
		switch {
		case found == nil:
			findings = append(findings, fmt.Sprintf("exercise_data[%d]: %s holds no exercise case %s", i, note, id))
		case found.Digest() != versions[SourceCase+"\x00"+d.Source]:
			findings = append(findings, fmt.Sprintf("exercise_data[%d]: case %s is stale: pinned %s, live %s", i, d.Source, versions[SourceCase+"\x00"+d.Source], found.Digest()))
		case strings.Join(found.Data, "\n") != strings.Join(d.Data, "\n") || found.Expected != d.Expected:
			findings = append(findings, fmt.Sprintf("exercise_data[%d]: data or expected differ from the recorded case %s", i, d.Source))
		}
	}
	return findings
}
