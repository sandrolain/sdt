package cmd

import (
	"fmt"
	"strings"
)

// Frontmatter lint families are always enabled. The register keeps their keys
// and descriptions together for the vocabulary command.

type frontmatterFamily struct {
	Slug    string
	Summary string
	Keys    []string
}

var frontmatterFamilyRegister = []frontmatterFamily{
	{Slug: "maturity", Summary: "the trust axis and its successor",
		Keys: []string{ctxFrontmatterMaturity, ctxFrontmatterSupersededBy}},
	{Slug: "warrant", Summary: "the evidence that earned a promotion",
		Keys: []string{ctxFrontmatterWarrant}},
	{Slug: "evidence", Summary: "how a claim is known",
		Keys: []string{ctxFrontmatterEvidenceClass}},
	{Slug: "verified", Summary: "when and against what a codebase-adjacent claim was last checked",
		Keys: []string{ctxFrontmatterVerifiedAt, ctxFrontmatterVerifiedAgnst}},
	{Slug: "rigor", Summary: "the review dial a plan is held to",
		Keys: []string{ctxFrontmatterRigor}},
	{Slug: ctxLearningObjectives, Summary: "the grouping key and the objective checklist",
		Keys: []string{ctxFrontmatterObjective}},
	{Slug: "learning", Summary: "the objectives, difficulty and review time carried by a lesson",
		Keys: []string{ctxLearningObjectives, ctxLearningDifficulty, ctxLearningMinutes}},
	{Slug: ctxFrontmatterPrivacy, Summary: "whether a resource contains no, personal or real-world data and its clearance basis",
		Keys: []string{ctxFrontmatterPrivacy, "privacy_clearance"}},
}

// frontmatterFamilyNotes lists the always-on families with the keys each one
// covers, for `sdt context vocab`.
func frontmatterFamilyNotes() []string {
	out := make([]string, 0, len(frontmatterFamilyRegister))
	for _, f := range frontmatterFamilyRegister {
		out = append(out, fmt.Sprintf("%s [always on] — %s (`%s`)", f.Slug, f.Summary, strings.Join(f.Keys, "`, `")))
	}
	return out
}
