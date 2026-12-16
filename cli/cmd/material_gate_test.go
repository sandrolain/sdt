//go:build !wasm

package cmd

import (
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/metacomp"
)

func TestMaterialSentenceFindingsFlagsLongProse(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("parola ", 26)) + "."
	lines := []string{"Una frase breve.", long}
	findings := materialSentenceFindings(lines)
	if len(findings) != 1 || findings[0].Line != 2 {
		t.Fatalf("want one finding on line 2, got %+v", findings)
	}
	if !strings.Contains(findings[0].Message, "26 words") {
		t.Fatalf("message should count the words, got %q", findings[0].Message)
	}
}

func TestMaterialSentenceFindingsSkipsNonProseAndDecimals(t *testing.T) {
	lines := []string{
		"# " + strings.Repeat("titolo ", 30),
		"| " + strings.Repeat("cella ", 30) + "|",
		"<!-- " + strings.Repeat("commento ", 30) + "-->",
		"```mermaid",
		strings.Repeat("nodo ", 30),
		"```",
		"Il tasso è 2 / 36 = 0,0556, cioè 5,56%: un numero solo.",
		"- " + strings.Repeat("voce ", 10) + "breve.",
	}
	if findings := materialSentenceFindings(lines); len(findings) != 0 {
		t.Fatalf("non-prose lines and decimals must not be flagged, got %+v", findings)
	}
}

func TestMaterialCriticBlock(t *testing.T) {
	cases := []struct {
		name string
		doc  metacomp.Document
		want bool
	}{
		{"unresolved verdict blocks", metacomp.Document{"review": map[string]any{"cycle": map[string]any{
			"critic": "da rivedere a fondo", "reader": "pronta"}}}, true},
		{"motivated override releases it", metacomp.Document{"review": map[string]any{"cycle": map[string]any{
			"critic":          "da rivedere a fondo",
			"critic_override": map[string]any{"reason": "accettata da Sandro dopo la lettura pilota"}}}}, false},
		{"empty override reason still blocks", metacomp.Document{"review": map[string]any{"cycle": map[string]any{
			"critic":          "da rivedere",
			"critic_override": map[string]any{"reason": "  "}}}}, true},
		{"both verdicts pronta pass", metacomp.Document{"review": map[string]any{"cycle": map[string]any{
			"critic": "pronta", "reader": "Pronta"}}}, false},
		{"a reader verdict short of pronta blocks", metacomp.Document{"review": map[string]any{"cycle": map[string]any{
			"critic": "pronta", "reader": "da rivedere leggermente"}}}, true},
		{"a pending run blocks delivery", metacomp.Document{"review": map[string]any{"cycle": map[string]any{
			"critic": "to run", "reader": "to run"}}}, true},
		{"a passed critic without a reader verdict blocks", metacomp.Document{"review": map[string]any{"cycle": map[string]any{
			"critic": "pronta"}}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := materialCriticBlock(tc.doc) != ""
			if got != tc.want {
				t.Fatalf("materialCriticBlock blocked=%t, want %t", got, tc.want)
			}
		})
	}
}

func TestLearnRecordBasis(t *testing.T) {
	cases := map[string]string{"": "inferred", "inferred": "inferred", " observed ": "observed"}
	for in, want := range cases {
		got, err := learnRecordBasis(in)
		if err != nil || got != want {
			t.Fatalf("learnRecordBasis(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := learnRecordBasis("guessed"); err == nil {
		t.Fatal("an unknown basis must fail, not fall back to inferred")
	}
}

func TestMaterialCheckRefusesAuthoringProcessWording(t *testing.T) {
	lines := []string{
		"*Esempio didattico inventato. Il meccanismo preservato è quello della claim su un termine.*",
		"*Inferenza della guida.*",
		"Questo caso è inventato: Marta e i movimenti sono di fantasia.",
	}
	var flagged []int
	for i, line := range lines {
		if len(materialLineFindings(line, false)) > 0 || registerFlagged(line) {
			flagged = append(flagged, i)
		}
	}
	if len(flagged) != 2 || flagged[0] != 0 || flagged[1] != 1 {
		t.Fatalf("process wording on lines 0 and 1 must be flagged, the reader label must not: got %v", flagged)
	}
}

func registerFlagged(line string) bool {
	lower := strings.ToLower(line)
	for _, phrase := range materialRegisterPhrases {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}
