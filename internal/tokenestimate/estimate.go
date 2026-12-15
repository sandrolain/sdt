package tokenestimate

import (
	"fmt"
	"regexp"
)

const (
	FamilyCL100K = "cl100k"
	FamilyP50K   = "p50k"
	FamilyLlama  = "llama"
	DefaultModel = "gpt-4"
)

var tokenModels = map[string]string{
	"gpt-4":         FamilyCL100K,
	"gpt-4o":        FamilyCL100K,
	"gpt-3.5":       FamilyCL100K,
	"gpt-3.5-turbo": FamilyCL100K,
	"gpt-2":         FamilyP50K,
	"claude":        FamilyCL100K,
	"claude-3":      FamilyCL100K,
	FamilyLlama:     FamilyLlama,
	"llama-2":       FamilyLlama,
	"llama-3":       FamilyLlama,
	"gemini":        FamilyCL100K,
	"mistral":       FamilyCL100K,
}

var cl100kRe = regexp.MustCompile(`(?i:'[sdmt]|'ll|'ve|'re)|[^\r\n\p{L}\p{N}]?\p{L}+|\p{N}{1,3}| ?[^\s\p{L}\p{N}]+[\r\n]*|\s*[\r\n]+|\s+`)
var p50kRe = regexp.MustCompile(`'s|'t|'re|'ve|'m|'ll|'d| ?\p{L}+| ?\p{N}+| ?[^\s\p{L}\p{N}]+|\s+`)

// Count returns an approximate token count for the selected tokenizer family.
func Count(text, family string) int {
	switch family {
	case FamilyP50K:
		return len(p50kRe.FindAllString(text, -1))
	case FamilyLlama:
		base := len(cl100kRe.FindAllString(text, -1))
		return base + base/20
	default:
		return len(cl100kRe.FindAllString(text, -1))
	}
}

// ResolveModelFamily chooses the estimator family, falling back to cl100k.
func ResolveModelFamily(model string) string {
	if family, ok := tokenModels[model]; ok {
		return family
	}
	return FamilyCL100K
}

// ModelKnown reports whether the model has an explicit alias in the register.
func ModelKnown(model string) bool {
	_, ok := tokenModels[model]
	return ok
}

// Note describes the estimate's limitation and any model fallback.
func Note(model string) string {
	if !ModelKnown(model) {
		return fmt.Sprintf("unknown model %q; using the cl100k regex approximation; not provider-exact", model)
	}
	return "approximate regex tokenization; not provider-exact"
}
