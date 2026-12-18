//nolint:goconst // the declared-key set is inherently a table of string keys
package cmd

import (
	"sort"

	"github.com/sandrolain/sdt/internal/contextwiki"
)

// ctxDeclaredKeys is the set of top-level frontmatter keys the corpus contract
// declares: the registry-driven fields written by `context new`/`context task`
// plus the CLI-managed and cross-cutting keys. A key outside this set is not an
// error — `sdt context set` is free with respect to keys — but lint surfaces it
// as a SUGGESTION so the schema stays discoverable without being closed.
var ctxDeclaredKeys = map[string]bool{
	// Identity and type.
	ctxFrontmatterKind: true, ctxFrontmatterUID: true, ctxFrontmatterNumber: true, ctxDocTitleKey: true,
	"summary": true, "context": true, ctxFrontmatterObjective: true, "phase": true, "phases": true,
	ctxFrontmatterTopics: true, "entities": true, "categories": true,
	// Lifecycle.
	ctxMapStatus: true, "created": true, statusUpdated: true,
	// Optional axes orthogonal to `status`: the cross-kind trust ladder and its
	// companions, and the last-verified-against-source stamp.
	ctxFrontmatterMaturity: true, ctxFrontmatterSupersededBy: true, ctxFrontmatterWarrant: true,
	ctxFrontmatterVerifiedAt: true, ctxFrontmatterVerifiedAgnst: true,
	// Wave rigour dial (plans).
	ctxFrontmatterRigor: true,
	// Relations.
	ctxFrontmatterLinks: true, "sources": true, "supersedes": true, ctxFrontmatterContradicts: true,
	ctxKeyAnalysisID: true, ctxKeyPlanID: true, ctxKeyPlansIDs: true, ctxKeyTasksIDs: true,
	"derived_from": true, "results": true, ctxFrontmatterEvidence: true,
	// Wave dependency (plans): prescribed by plan.md, so a wave that declares it
	// must not be told its own frontmatter is undeclared.
	ctxFrontmatterDependsOn: true,
	// Provenance and annotations.
	ctxFrontmatterAgent: true, "model": true, "session": true, "role": true, "note_type": true,
	"claimed_by": true, "claimed_at": true, "inventory": true,
	// A lesson names the concept page it teaches; the key is written by
	// `context new --type lesson`, so it is declared here.
	ctxFrontmatterConcept: true,
	// An analysis records the todos it answers and a plan inherits them; the
	// key is written by `context new --todo` and closed by `context close`.
	"todos": true,
	"via":   true, "project": true, "group": true, "id": true, "tier": true,
	// A syllabus states its intake in frontmatter — who it is for, the level pair
	// it moves the learner between, and the outcome it promises — because a course
	// that cannot say who it addresses cannot be taught or checked (`course.md`).
	"audience": true, "from_level": true, "to_level": true, "outcome": true,
	// A practice note names the concepts it serves, the span it was transformed
	// from and how it changed the surface — the three fields `context new --type
	// practice` writes (`practice.md`).
	"concepts": true, "source_span": true, "transformation": true,
	// A teaching package says whether the source gave it any matter and records
	// the claim digests it was extracted against, so a rewritten claim marks it
	// stale (`teaching.md`).
	"matter": true, "claims": true,
	// A teaching document and a practice note declare what may travel.
	"privacy": true, "privacy_clearance": true,
	// Index/viewer generated markers.
	"_generated": true, "position": true, "order": true,
	// Document-type-specific fields used by existing templates/docs.
	"component": true, "procedure": true, "subject": true, "image": true,
	"tasks": true, "summary_sources_note": true, ctxFrontmatterDeferredReason: true,
	ctxFrontmatterEvidenceClass: true,
	// Kept-document provenance (outside the work-file lint path but
	// declared here so the set is complete for any caller).
	"url": true, "saved_at": true, "sha256": true, "converter": true, "converted_at": true,
	"date": true, "description": true, "keywords": true, "author": true,
	// Source sheets (`kind: source`, `context/instructions/source.md`): the pin,
	// licence, custody, access and quality fields of a catalogue entry. Declared
	// as one block because the kind's contract names them as its schema.
	"resource": true, "publisher": true, "authors": true, "year": true, "language": true,
	"commit": true, "tag": true, "bytes": true, "captured_at": true, "capture_path": true,
	"extract": true, "swhid": true,
	"license": true, "license_marker": true, "attribution": true,
	"restore": true, "checked_at": true, "check": true, "acquired_by": true, "acquired_for": true,
	"used_by": true, "verdict": true, "access": true, "primary": true, "duplicate_of": true,
}

// lintUndeclaredFrontmatterKeys raises an advisory SUGGESTION for every
// top-level frontmatter key outside ctxDeclaredKeys. Dwelling kinds (notes,
// worklog, reference) are included: the schema is discoverable everywhere.
func lintUndeclaredFrontmatterKeys(path, content string) []ctxLintIssue {
	values := contextwiki.FrontmatterValues(content)
	if len(values) == 0 {
		return nil
	}
	var unknown []string
	for key := range values {
		if !ctxDeclaredKeys[key] {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	issues := make([]ctxLintIssue, 0, len(unknown))
	for _, key := range unknown {
		issues = append(issues, ctxLintIssue{
			Path:     path,
			Priority: ctxLintSuggestion,
			Message:  "undeclared frontmatter key `" + key + "`",
		})
	}
	return issues
}
