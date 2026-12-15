package toolbox

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/tokenestimate"
	"github.com/spf13/cobra"
)

// Tokenizer family identifiers used by CountTokens and tokenModels.
const (
	familyCL100K = tokenestimate.FamilyCL100K
	familyP50K   = tokenestimate.FamilyP50K
	familyLlama  = tokenestimate.FamilyLlama
	defaultModel = tokenestimate.DefaultModel
)

// CountTokens returns an approximate token count for the given text and model family.
func CountTokens(text, family string) int {
	return tokenestimate.Count(text, family)
}

// resolveModelFamily returns the tokenizer family for the given model name,
// falling back to "cl100k" for unknown models.
func resolveModelFamily(model string) string {
	return tokenestimate.ResolveModelFamily(model)
}

func tokenEstimateNote(model string) string {
	return tokenestimate.Note(model)
}

// TokensResult is the structured output for the tokens command.
type TokensResult struct {
	Tokens int    `json:"tokens"          yaml:"tokens"`
	Chars  int    `json:"chars"           yaml:"chars"`
	Model  string `json:"model"           yaml:"model"`
	Family string `json:"tokenizer_family" yaml:"tokenizer_family"`
	Note   string `json:"note"            yaml:"note"`
}

var tokensCmd = &cobra.Command{
	Use:   "tokens",
	Short: "Count approximate LLM tokens for the given text",
	Long: `Count approximate LLM tokens for the given text.

Uses a regex approximation of the cl100k_base (GPT-4 / Claude) or p50k_base
(GPT-2) tokenizer without requiring vocabulary data files. Counts are estimates,
not provider-exact token counts. Unknown model names use the cl100k approximation
and are identified in the output.

Supported model aliases (used to select tokenizer family):
  gpt-4, gpt-4o, gpt-3.5, gpt-3.5-turbo   → cl100k_base
  claude, claude-3, gemini, mistral         → cl100k_base
  gpt-2                                     → p50k_base
  llama, llama-2, llama-3                   → llama (cl100k + 5%)

Examples:
  echo "Hello, world!" | sdtx tokens
  sdtx tokens --model gpt-4 --file prompt.txt
  sdtx tokens --model claude --format json`,
	Run: func(cmd *cobra.Command, args []string) {
		model := getStringFlag(cmd, "model", false)
		if model == "" {
			model = defaultModel
		}
		family := resolveModelFamily(model)
		text := getInputString(cmd, args)
		count := CountTokens(text, family)
		chars := utf8.RuneCountInString(text)
		note := tokenEstimateNote(model)

		result := TokensResult{
			Tokens: count,
			Chars:  chars,
			Model:  model,
			Family: family,
			Note:   note,
		}

		format := getFormat(cmd)
		switch format {
		case fmtJSON:
			out, err := json.MarshalIndent(result, "", "  ")
			exitWithError(cmd, err)
			outputBytes(cmd, out)
		case fmtYAML:
			out, err := yaml.Marshal(result)
			exitWithError(cmd, err)
			outputBytes(cmd, out)
		default:
			outputString(cmd, fmt.Sprintf("Estimated tokens: %d (%s)", count, note))
		}
	},
}

func init() {
	tokensCmd.Flags().String("model", defaultModel, "Model name to select tokenizer family (gpt-4, gpt-3.5, claude, llama, gpt-2, ...)")
	rootCmd.AddCommand(tokensCmd)
}
