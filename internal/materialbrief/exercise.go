package materialbrief

import (
	"regexp"
	"strings"
)

var (
	exerciseNumberRegexp = regexp.MustCompile(`\d+(?:[.,]\d+)*`)
	exerciseListMarker   = regexp.MustCompile(`(?m)^[ \t]*(?:\d+[.)]|[-*+])[ \t]+`)
	exerciseSpaceRegexp  = regexp.MustCompile(`\s+`)
)

// ExerciseFindings reports how the learner-facing text of an exercise strays from the data the
// brief holds for it. It is the structural companion of the lexical derivability rule of
// `learn check`: that rule asks whether the expected answer shares a word with the prompt; this
// one asks whether the prompt carries only the brief's data and not the answer.
//
// Two findings exist, and both are checked against every exercise of the brief, because a guide
// has one exercise and the brief may describe several candidates:
//
//   - the expected answer appears in the prompt, so the exercise gives its own solution;
//   - the prompt uses a number that no data entry of the brief carries, so the exercise relies on
//     data the brief never recorded.
//
// List markers are not numbers. A number counts as carried when the same digits appear in some
// data entry, in any exercise of the brief.
func (b Brief) ExerciseFindings(prompt string) []string {
	if len(b.ExerciseData) == 0 {
		return []string{"the brief has no exercise_data to check the exercise against"}
	}
	var findings []string
	flat := normalizeExerciseText(prompt)
	for _, d := range b.ExerciseData {
		expected := normalizeExerciseText(d.Expected)
		if expected != "" && strings.Contains(flat, expected) {
			findings = append(findings, "the prompt contains the expected answer of "+quoteExercise(d.Exercise)+": "+d.Expected)
		}
	}
	carried := map[string]bool{}
	for _, d := range b.ExerciseData {
		for _, entry := range d.Data {
			for _, n := range exerciseNumbers(entry) {
				carried[n] = true
			}
		}
	}
	seen := map[string]bool{}
	for _, n := range exerciseNumbers(exerciseListMarker.ReplaceAllString(prompt, "")) {
		if !carried[n] && !seen[n] {
			seen[n] = true
			findings = append(findings, "the prompt uses the number "+n+", which no exercise_data entry of the brief carries")
		}
	}
	return findings
}

func exerciseNumbers(text string) []string {
	raw := exerciseNumberRegexp.FindAllString(text, -1)
	out := make([]string, 0, len(raw))
	for _, n := range raw {
		out = append(out, strings.NewReplacer(".", "", ",", "").Replace(n))
	}
	return out
}

func normalizeExerciseText(text string) string {
	t := strings.ToLower(strings.TrimSpace(text))
	t = strings.NewReplacer("*", "", "_", "", "`", "").Replace(t)
	t = exerciseSpaceRegexp.ReplaceAllString(t, " ")
	return strings.TrimRight(t, ".;: ")
}

func quoteExercise(name string) string { return "\"" + strings.TrimSpace(name) + "\"" }

// ExerciseSection is the heading a guide's exercise sits under; the delivery and bind gates check it.
const ExerciseSection = "Esercizio"

// GatesExercise reports whether the brief's exercise must rest on its data at the gates: from the
// revision that ties exercises to recorded cases. Earlier revisions were written without that rule.
func (b Brief) GatesExercise() bool { return isRevisionAtLeast(b.Revision, mechanismRevision) }
