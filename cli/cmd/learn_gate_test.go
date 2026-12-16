package cmd

import "testing"

// Rule 7 (instructions/learning.md): an expected answer must share a significant word with the
// item's prompt or the worked example. The check is lexical, so it is tested on both sides.
func TestLearnItemDerivable(t *testing.T) {
	example := "The lead time for changes measures how long a commit takes to reach production."
	cases := []struct {
		name string
		item learnLessonItem
		want bool
	}{
		{"answer word in the prompt", learnLessonItem{Prompt: "Name the lead time.", Expected: "lead time"}, true},
		{"answer word only in the example", learnLessonItem{Prompt: "What is measured?", Expected: "production"}, true},
		{"no shared significant word", learnLessonItem{Prompt: "What is measured?", Expected: "throughput"}, false},
		{"no significant word to judge", learnLessonItem{Prompt: "Pick one.", Expected: "B"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := learnItemDerivable(tc.item, example); got != tc.want {
				t.Fatalf("learnItemDerivable=%t, want %t", got, tc.want)
			}
		})
	}
}
