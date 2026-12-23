package learn

import "testing"

// TestNormalizeFoldsWhatAGraderMustIgnore pins the normalisation: case, repeated
// whitespace and trailing punctuation are not differences in an answer.
func TestNormalizeFoldsWhatAGraderMustIgnore(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"  Deployment   Frequency. ", "deployment frequency"},
		{"two failures!", "two failures"},
		{"A\tB\nC", "a b c"},
		{"", ""},
	} {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestGradeExact covers the exact rule: normalised equality, accepted
// alternatives, and an empty answer as wrong rather than ungradable.
func TestGradeExact(t *testing.T) {
	cases := []struct{ name, expected, answer, want string }{
		{"equal", "deployment frequency", "Deployment Frequency.", GradeCorrect},
		{"alternative", "deployment frequency; lead time", "lead time", GradeCorrect},
		{"no alternative", "deployment frequency; lead time", "change failure rate", GradeIncorrect},
		{"empty answer", "deployment frequency", "   ", GradeIncorrect},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := GradeAnswer(RuleExact, tc.expected, tc.answer, ItemTypeRecall).Grade; got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestGradeNumeric covers the numeric rule: percentage points, relative
// tolerance, the result after a derivation, and a key with no number.
func TestGradeNumeric(t *testing.T) {
	cases := []struct{ name, expected, answer, want string }{
		{"percentage points", "2/36 = 5.56% (±0.1 percentage points)", "5.6%", GradeCorrect},
		{"percentage too far", "5.56%", "5.8%", GradeIncorrect},
		{"relative tolerance", "36", "36.3", GradeCorrect},
		{"relative too far", "36", "40", GradeIncorrect},
		{"comma decimal", "5,56%", "5.6%", GradeCorrect},
		{"no number in the answer", "36", "many", GradeUngradable},
		{"no number in the key", "several", "3", GradeUngradable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := GradeAnswer(RuleNumeric, tc.expected, tc.answer, ItemTypeApply).Grade; got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestGradeKeywords proves keyword matches are information only, so they cannot
// decide a verdict after the equality check.
func TestGradeKeywords(t *testing.T) {
	const expected = "names the window and the zero days"
	cases := []struct{ name, answer, want string }{
		{"full", "names the window and the zero days", GradeCorrect},
		{"half", "names the window", GradeUngradable},
		{"one word", "window", GradeUngradable},
		{"nothing", "no idea", GradeUngradable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			answer := GradeAnswer(RuleKeywords, expected, tc.answer, ItemTypeDiagnose)
			if answer.Grade != tc.want {
				t.Errorf("grade = %q, want %q (coverage %.2f)", answer.Grade, tc.want, answer.Coverage)
			}
			if answer.Rule != RuleKeywords {
				t.Errorf("rule = %q, want %q", answer.Rule, RuleKeywords)
			}
		})
	}
	if got := GradeAnswer(RuleKeywords, "a b", "different", ItemTypeDiagnose).Grade; got != GradeUngradable {
		t.Errorf("a key with no significant word must be ungradable, got %q", got)
	}
	if got := GradeAnswer(RuleKeywords, "a b", "a b", ItemTypeDiagnose).Grade; got != GradeCorrect {
		t.Errorf("equal key with no significant word = %q, want correct", got)
	}
	if got := GradeAnswer(RuleKeywords, "no", "No.", ItemTypeDiagnose).Grade; got != GradeCorrect {
		t.Errorf("equal normalized key = %q, want correct", got)
	}
	if got := GradeAnswer(RuleKeywords, "no", "no, it cannot wait", ItemTypeDiagnose).Grade; got != GradeUngradable {
		t.Errorf("unequal key with no significant word = %q, want ungradable", got)
	}
	if got := GradeAnswer(RuleKeywords, "alpha beta; gamma delta", "alpha beta", ItemTypeDiagnose).Grade; got != GradeCorrect {
		t.Errorf("accepted alternative = %q, want correct", got)
	}
}

// TestGradeManualIsUngradable proves the one rule that never decides.
func TestGradeManualIsUngradable(t *testing.T) {
	if got := GradeAnswer(RuleManual, "any", "any", ItemTypeTransfer).Grade; got != GradeUngradable {
		t.Errorf("manual grading = %q, want %q", got, GradeUngradable)
	}
}

func TestGradeChoiceAnswerIsOrderIndependentAndUsesDeclaredScoring(t *testing.T) {
	ids := []string{"a", "b", "c"}
	expected := `["a","b"]`
	if got := GradeChoiceAnswer(expected, `["b","a"]`, "exact-set", ids); got.Grade != GradeCorrect {
		t.Fatalf("choice ordering changed an exact answer: %+v", got)
	}
	cases := []struct {
		answer string
		grade  string
		score  float64
	}{
		{`["a","b"]`, GradeCorrect, 1},
		{`["a"]`, GradePartiallyCorrect, 0.5},
		{`["a","c"]`, GradeIncorrect, 0},
		{`["a","b","c"]`, GradePartiallyCorrect, 0.5},
	}
	for _, tc := range cases {
		got := GradeChoiceAnswer(expected, tc.answer, "partial-credit", ids)
		if got.Grade != tc.grade || got.Coverage != tc.score {
			t.Errorf("answer %s got grade=%s score=%v, want grade=%s score=%v", tc.answer, got.Grade, got.Coverage, tc.grade, tc.score)
		}
	}
}

func TestGradeChoiceAnswerRefusesMalformedAndUnknownIds(t *testing.T) {
	for _, answer := range []string{`not-json`, `"a"`, `["unknown"]`, `["a","a"]`} {
		if got := GradeChoiceAnswer(`["a"]`, answer, "exact-set", []string{"a", "b"}); got.Grade != GradeUngradable {
			t.Errorf("answer %q grade = %s, want ungradable", answer, got.Grade)
		}
	}
}

// TestAutoRulePicksFromTheItem pins the automatic choice: a number on both sides is
// numeric, a recall or diagnose item with no number is exact, everything else is
// graded by coverage.
func TestAutoRulePicksFromTheItem(t *testing.T) {
	cases := []struct{ name, expected, answer, itemType, want string }{
		{"numbers", "5.56%", "5.6%", ItemTypeApply, RuleNumeric},
		{"recall prose", "deployment frequency", "deployment frequency", ItemTypeRecall, RuleKeywords},
		{"diagnose prose", "names the window", "the window", ItemTypeDiagnose, RuleKeywords},
		{"apply prose", "names the window and the zero days", "names the window and the zero days", ItemTypeApply, RuleKeywords},
		{"transfer prose", "names ownership", "ownership", ItemTypeTransfer, RuleKeywords},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AutoRule(tc.expected, tc.answer, tc.itemType); got != tc.want {
				t.Errorf("AutoRule = %q, want %q", got, tc.want)
			}
			graded := GradeAnswer(RuleAuto, tc.expected, tc.answer, tc.itemType)
			if graded.Rule != tc.want {
				t.Errorf("GradeAnswer(auto).Rule = %q, want %q", graded.Rule, tc.want)
			}
			if tc.want == RuleKeywords && graded.Coverage == 0 {
				t.Errorf("auto free-text coverage = 0, want a populated coverage")
			}
		})
	}
	if got := GradeAnswer("invented", "x", "x", ItemTypeRecall).Grade; got != GradeUngradable {
		t.Errorf("an unknown rule must be ungradable, got %q", got)
	}
}

func TestGradeAnswerVerdictsRequireProof(t *testing.T) {
	cases := []struct {
		name, rule, expected, answer, itemType, wantGrade, wantRule string
	}{
		{"negated key", RuleAuto, "not 10", "10", ItemTypeApply, GradeUngradable, RuleKeywords},
		{"paraphrase", RuleKeywords, "deployment frequency", "how often we deploy", ItemTypeApply, GradeUngradable, RuleKeywords},
		{"auto recall mismatch", RuleAuto, "deployment frequency", "how often we deploy", ItemTypeRecall, GradeUngradable, RuleKeywords},
		{"declared exact mismatch", RuleExact, "deployment frequency", "how often we deploy", ItemTypeRecall, GradeIncorrect, RuleExact},
		{"negation and extra numbers", RuleNumeric, "10", "not 10 but 60", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"one side has a unit", RuleNumeric, "10", "10 hours", ItemTypeApply, GradeCorrect, RuleNumeric},
		{"key without the answer's unit", RuleAuto, "10 days", "10", ItemTypeApply, GradeCorrect, RuleNumeric},
		{"key names its result in words", RuleAuto, "rate = 5.56%", "5.6%", ItemTypeApply, GradeCorrect, RuleNumeric},
		{"blank answer", RuleAuto, "refuse new patients early", "  ", ItemTypeApply, GradeIncorrect, RuleAuto},
		{"prose key without a unit", RuleNumeric, "the limit is 10", "10 hours", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"key is an inequality", RuleAuto, "x != 10", "10", ItemTypeApply, GradeUngradable, RuleKeywords},
		{"outside tolerance", RuleNumeric, "10", "9", ItemTypeApply, GradeIncorrect, RuleNumeric},
		{"units differ", RuleNumeric, "10 days", "240 hours", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"singular plural unit", RuleNumeric, "1 day", "1 days", ItemTypeApply, GradeCorrect, RuleNumeric},
		{"short unit plural stays distinct", RuleNumeric, "5 gb", "5 gbs", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"m and ms differ", RuleNumeric, "5 ms", "5 m", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"derivation uses final result", RuleNumeric, "5/0.5 = 10", "10", ItemTypeApply, GradeCorrect, RuleNumeric},
		{"range", RuleNumeric, "10", "10-12", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"ambiguous grouped number", RuleNumeric, "10", "1,000", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"ambiguous dot grouping", RuleNumeric, "10", "40.000", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"ambiguous decimal grouping", RuleNumeric, "10", "5.125", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"auto prose mismatch", RuleAuto, "The answer is 42 apples", "43", ItemTypeApply, GradeUngradable, RuleKeywords},
		{"numeric prose single number", RuleNumeric, "The answer is 42 apples", "42", ItemTypeApply, GradeCorrect, RuleNumeric},
		{"percent absent outside tolerance", RuleNumeric, "5.56%", "0.0556", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"percent absent inside tolerance", RuleNumeric, "5.56%", "5.6", ItemTypeApply, GradeCorrect, RuleNumeric},
		{"percentage point tolerance", RuleNumeric, "5.56%", "5.6%", ItemTypeApply, GradeCorrect, RuleNumeric},
		{"answer parenthetical is not stripped", RuleNumeric, "10", "10 (or maybe 20)", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"currency and unit word", RuleNumeric, "10", "$10 million", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"currency and percent", RuleNumeric, "10", "$10%", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"magnitude word key", RuleNumeric, "10 million", "10", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"magnitude word answer", RuleNumeric, "10", "10 million", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"prose key different unit", RuleNumeric, "wait at most 10 days", "10 hours", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"prose key matching unit", RuleNumeric, "wait at most 10 days", "10 days", ItemTypeApply, GradeCorrect, RuleNumeric},
		{"prose key omitted answer unit", RuleNumeric, "wait at most 10 days", "10", ItemTypeApply, GradeCorrect, RuleNumeric},
		{"prose key wrong value matching unit", RuleNumeric, "wait at most 10 days", "9 days", ItemTypeApply, GradeIncorrect, RuleNumeric},
		{"valid arithmetic answer prefix", RuleNumeric, "10", "5/0.5 = 10", ItemTypeApply, GradeCorrect, RuleNumeric},
		{"not equal prefix", RuleNumeric, "10", "!= 10", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"greater equal prefix", RuleNumeric, "10", ">= 10", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"less equal prefix", RuleNumeric, "10", "<= 10", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"prose equality prefix", RuleNumeric, "10", "x is not = 10", ItemTypeApply, GradeUngradable, RuleNumeric},
		{"auto apply negated answer", RuleAuto, "refuse new patients early", "do not refuse new patients early", ItemTypeApply, GradeUngradable, RuleKeywords},
		{"auto recall negated answer", RuleAuto, "refuse new patients early", "do not refuse new patients early", ItemTypeRecall, GradeUngradable, RuleKeywords},
		{"keywords negated answer", RuleKeywords, "refuse new patients early", "do not refuse new patients early", ItemTypeApply, GradeUngradable, RuleKeywords},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := GradeAnswer(tc.rule, tc.expected, tc.answer, tc.itemType)
			if got.Grade != tc.wantGrade || got.Rule != tc.wantRule {
				t.Errorf("got grade=%q rule=%q, want grade=%q rule=%q", got.Grade, got.Rule, tc.wantGrade, tc.wantRule)
			}
		})
	}
}

// TestGradingRuleVocabulary proves the rule list and the predicate agree.
func TestGradingRuleVocabulary(t *testing.T) {
	for _, r := range GradingRules() {
		if !KnownGradingRule(r) {
			t.Errorf("GradingRules() lists %q but KnownGradingRule refuses it", r)
		}
	}
	if KnownGradingRule("fuzzy") {
		t.Error("an invented rule must not be known")
	}
}
