package learn

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Item types the lesson contract uses, weakest first. They live here so the
// scheduler and the grader name the same vocabulary the lesson table carries.
const (
	ItemTypeRecall   = "recall"
	ItemTypeDiagnose = "diagnose"
	ItemTypeApply    = "apply"
	ItemTypeTransfer = "transfer"
)

// Choice interactions and score policies shared by the lesson parser and grader.
const (
	InteractionSingleChoice      = "single-choice"
	InteractionMultipleChoice    = "multiple-choice"
	InteractionTrueFalse         = "true-false"
	InteractionChoiceExplanation = "choice-explanation"
	ScoringExactSet              = "exact-set"
	ScoringPartialCredit         = "partial-credit"
)

// Grading rules are the closed vocabulary an item may name. `auto` picks one from
// the item's shape; `manual` never grades.
const (
	RuleAuto     = "auto"
	RuleExact    = "exact"
	RuleNumeric  = "numeric"
	RuleKeywords = "keywords"
	RuleManual   = "manual"
)

// Answer is the graded verdict of one answer: the grade, the rule that produced
// it, the key it was checked against and — for keyword grading — the share of the
// key the answer covered.
type Answer struct {
	Grade    string  `json:"grade" yaml:"grade"`
	Rule     string  `json:"rule" yaml:"rule"`
	Expected string  `json:"expected" yaml:"expected"`
	Rubric   string  `json:"rubric,omitempty" yaml:"rubric,omitempty"`
	Coverage float64 `json:"coverage,omitempty" yaml:"coverage,omitempty"`
}

// GradingRules returns the closed grading vocabulary.
func GradingRules() []string {
	return []string{RuleAuto, RuleExact, RuleNumeric, RuleKeywords, RuleManual}
}

// KnownGradingRule reports whether a rule is in the vocabulary.
func KnownGradingRule(rule string) bool {
	for _, r := range GradingRules() {
		if r == rule {
			return true
		}
	}
	return false
}

// GradeAnswer grades one answer against an item's frozen key. It is deterministic:
// the same inputs always produce the same verdict, and a rule that cannot decide
// says `ungradable` rather than guessing.
func GradeAnswer(rule, expected, answer, itemType string) Answer {
	if strings.TrimSpace(rule) == "" {
		rule = RuleAuto
	}
	out := Answer{Rule: rule, Expected: expected}
	if rule == RuleManual || !KnownGradingRule(rule) {
		out.Grade = GradeUngradable
		return out
	}
	if strings.TrimSpace(answer) == "" {
		out.Grade = GradeIncorrect
		return out
	}
	auto := rule == RuleAuto
	if auto {
		rule = AutoRule(expected, answer, itemType)
	}
	out.Rule = rule
	if auto && rule == RuleKeywords {
		out.Coverage = gradeKeywords(expected, answer)
		if equalAnswer(expected, answer) {
			out.Grade = GradeCorrect
		} else {
			out.Grade = GradeUngradable
		}
		return out
	}
	if equalAnswer(expected, answer) {
		out.Grade = GradeCorrect
		return out
	}
	switch rule {
	case RuleExact:
		out.Grade = GradeIncorrect
	case RuleNumeric:
		out.Grade = gradeNumeric(expected, answer)
	case RuleKeywords:
		out.Coverage = gradeKeywords(expected, answer)
		out.Grade = GradeUngradable
	}
	return out
}

func equalAnswer(expected, answer string) bool {
	return slices.Contains(KeyAlternatives(expected), Normalize(answer))
}

// KeyAlternatives returns the normalized answers a free-text key accepts. A `;`
// separates them and any one is a full answer, so a key that uses it between the
// parts of one answer accepts half of it.
func KeyAlternatives(expected string) []string {
	var out []string
	for _, alternative := range strings.Split(expected, ";") {
		if alt := Normalize(alternative); alt != "" {
			out = append(out, alt)
		}
	}
	return out
}

// GradeChoiceAnswer grades a JSON array of selected option ids. Selection order
// is immaterial; malformed, duplicate and unknown ids are ungradable.
func GradeChoiceAnswer(expectedJSON, answerJSON, scoring string, optionIDs []string) Answer {
	if scoring == "" {
		scoring = ScoringExactSet
	}
	out := Answer{Rule: scoring, Expected: expectedJSON}
	var expected, selected []string
	if json.Unmarshal([]byte(expectedJSON), &expected) != nil || len(expected) == 0 ||
		json.Unmarshal([]byte(answerJSON), &selected) != nil {
		out.Grade = GradeUngradable
		return out
	}
	known := make(map[string]bool, len(optionIDs))
	for _, id := range optionIDs {
		if id == "" || known[id] {
			out.Grade = GradeUngradable
			return out
		}
		known[id] = true
	}
	want := make(map[string]bool, len(expected))
	for _, id := range expected {
		if !known[id] || want[id] {
			out.Grade = GradeUngradable
			return out
		}
		want[id] = true
	}
	got := make(map[string]bool, len(selected))
	for _, id := range selected {
		if !known[id] || got[id] {
			out.Grade = GradeUngradable
			return out
		}
		got[id] = true
	}
	if scoring == ScoringExactSet {
		if sameStringSet(want, got) {
			out.Grade = GradeCorrect
		} else {
			out.Grade = GradeIncorrect
		}
		return out
	}
	if scoring != "partial-credit" {
		out.Grade = GradeUngradable
		return out
	}
	correct := 0
	for id := range got {
		if want[id] {
			correct++
		}
	}
	score := float64(correct-(len(got)-correct)) / float64(len(want))
	if score < 0 {
		score = 0
	}
	if score > 1 {
		score = 1
	}
	out.Coverage = score
	switch {
	case score == 1:
		out.Grade = GradeCorrect
	case score > 0:
		out.Grade = GradePartiallyCorrect
	default:
		out.Grade = GradeIncorrect
	}
	return out
}

func sameStringSet(left, right map[string]bool) bool {
	if len(left) != len(right) {
		return false
	}
	for value := range left {
		if !right[value] {
			return false
		}
	}
	return true
}

// AutoRule selects numeric grading only when the key itself is a number form.
func AutoRule(expected, answer, itemType string) string {
	if isNumberForm(expected) {
		return RuleNumeric
	}
	return RuleKeywords
}

// Normalize folds the differences a grader must ignore: case, surrounding and
// repeated whitespace, and trailing punctuation.
func Normalize(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Join(strings.Fields(s), " ")
	return strings.TrimRight(s, ".,;:!?")
}

var numberFormPattern = regexp.MustCompile(`^(\p{Sc})?(-?\d+(?:[.,]\d+)?)(?:\s*(%|\p{L}+))?$`)
var numericTokenPattern = regexp.MustCompile(`-?\d+(?:[.,]\d+)?`)
var ambiguousNumberPattern = regexp.MustCompile(`^-?\d+[.,]\d{3}$`)

type numberForm struct {
	value float64
	unit  string
}

func parseNumberForm(s string) (numberForm, bool) {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "="); i >= 0 {
		prefix := strings.TrimSpace(s[:i])
		if !arithmeticPrefix(prefix) {
			return numberForm{}, false
		}
		s = strings.TrimSpace(s[i+1:])
	}
	s = strings.TrimRightFunc(s, func(r rune) bool { return unicode.IsPunct(r) && r != '%' })
	m := numberFormPattern.FindStringSubmatch(s)
	if m == nil || ambiguousGroupedNumber(m[2]) {
		return numberForm{}, false
	}
	if m[1] != "" && (m[3] == "%" || m[3] != "") {
		return numberForm{}, false
	}
	if isMagnitude(m[3]) {
		return numberForm{}, false
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(m[2], ",", "."), 64)
	if err != nil {
		return numberForm{}, false
	}
	unit := strings.ToLower(m[3])
	if m[1] != "" {
		unit = m[1]
	}
	return numberForm{value: v, unit: unit}, true
}

func parseKeyNumberForm(s string) (numberForm, bool) {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, ")") {
		if i := strings.LastIndex(s, "("); i >= 0 {
			s = strings.TrimSpace(s[:i])
		}
	}
	// A key may name its result in words (`rate = 5.56%`); an answer may not,
	// because the words can negate it.
	if i := strings.LastIndex(s, "="); i > 0 && !strings.ContainsRune("!<>~", rune(s[i-1])) {
		s = s[i+1:]
	}
	return parseNumberForm(s)
}

func arithmeticPrefix(s string) bool {
	hasDigit := false
	for _, r := range s {
		if unicode.IsDigit(r) {
			hasDigit = true
			continue
		}
		if strings.ContainsRune(" ., %+-*/×÷x()", r) {
			continue
		}
		return false
	}
	return hasDigit && s != "" && !strings.ContainsRune("!<>~", rune(s[len(s)-1]))
}

func isMagnitude(s string) bool {
	switch strings.ToLower(s) {
	case "k", "thousand", "million", "billion", "mila", "mille", "milione", "milioni", "miliardo", "miliardi":
		return true
	default:
		return false
	}
}

func ambiguousGroupedNumber(s string) bool {
	return ambiguousNumberPattern.MatchString(s) && !strings.HasPrefix(strings.TrimLeft(s, "-"), "0")
}

func isNumberForm(s string) bool {
	_, ok := parseKeyNumberForm(s)
	return ok
}

// gradeNumeric compares parsed number forms, refusing ambiguous units and prose.
func gradeNumeric(expected, answer string) string {
	want, wantOK := parseKeyNumberForm(expected)
	prose := !wantOK
	if prose {
		want, wantOK = singleNumberFromProse(expected)
	}
	if !wantOK {
		return GradeUngradable
	}
	got, gotOK := parseNumberForm(answer)
	if !gotOK {
		return GradeUngradable
	}
	// A bare number key accepts any unit; a prose key has to name the answer's.
	if got.unit != "" && (prose || want.unit != "") && !sameUnit(want.unit, got.unit) {
		return GradeUngradable
	}
	percentMismatch := (want.unit == "%") != (got.unit == "%")
	tolerance := math.Abs(want.value) * 0.01
	if want.unit == "%" || got.unit == "%" {
		tolerance = 0.1
	}
	if tolerance == 0 {
		tolerance = 0.01
	}
	if math.Abs(got.value-want.value) <= tolerance {
		return GradeCorrect
	}
	if percentMismatch {
		return GradeUngradable
	}
	return GradeIncorrect
}

func singleNumberFromProse(s string) (numberForm, bool) {
	if containsMagnitude(s) {
		return numberForm{}, false
	}
	matches := numericTokenPattern.FindAllString(s, -1)
	if len(matches) != 1 || ambiguousGroupedNumber(matches[0]) {
		return numberForm{}, false
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(matches[0], ",", "."), 64)
	form := numberForm{value: v}
	if err != nil {
		return numberForm{}, false
	}
	if i := strings.Index(s, matches[0]); i >= 0 {
		rest := strings.TrimSpace(s[i+len(matches[0]):])
		if fields := strings.FieldsFunc(strings.ToLower(rest), func(r rune) bool { return !unicode.IsLetter(r) }); len(fields) > 0 {
			form.unit = fields[0]
		}
	}
	return form, true
}

func containsMagnitude(s string) bool {
	for _, field := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if isMagnitude(field) {
			return true
		}
	}
	return false
}

func sameUnit(a, b string) bool {
	if a == b {
		return true
	}
	return singularUnit(a) == singularUnit(b)
}

func singularUnit(s string) string {
	if len([]rune(s)) >= 4 && strings.HasSuffix(s, "s") {
		return strings.TrimSuffix(s, "s")
	}
	return s
}

// gradeKeywords compares the share of the key's significant words the answer
// carries. A key with no significant word cannot be graded this way.
func gradeKeywords(expected, answer string) float64 {
	if normalizedExpected, normalizedAnswer := Normalize(expected), Normalize(answer); normalizedExpected != "" && normalizedExpected == normalizedAnswer {
		return 1
	}
	words := keywordsOf(expected)
	if len(words) == 0 {
		return 0
	}
	tokens := strings.Fields(Normalize(answer))
	found := 0
	for _, word := range words {
		if tokenMatches(tokens, word) {
			found++
		}
	}
	coverage := float64(found) / float64(len(words))
	return coverage
}

// tokenMatches reports whether any answer token carries a key word. Prefixes match
// in both directions, so a plural and its singular are the same word.
func tokenMatches(tokens []string, word string) bool {
	for _, token := range tokens {
		if token == word || strings.HasPrefix(token, word) || strings.HasPrefix(word, token) {
			return true
		}
	}
	return false
}

// keywordsOf returns the distinct significant words of a key: longer than three
// runes, lower-cased, punctuation dropped.
func keywordsOf(expected string) []string {
	fields := strings.FieldsFunc(strings.ToLower(expected), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	seen := map[string]bool{}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if len([]rune(f)) <= 3 || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}
