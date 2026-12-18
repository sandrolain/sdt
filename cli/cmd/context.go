package cmd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/ctxvocab"
)

const (
	ctxTypePlan         = "plan"
	ctxTypeAnalysis     = "analysis"
	ctxTypeWorklog      = "worklog"
	ctxTypeNotes        = "notes"
	ctxTypeTasks        = "tasks"
	ctxTypeTmp          = "tmp"
	ctxTypeArchitecture = "architecture"
	ctxTypeDecision     = "decision"
	ctxTypeQuestions    = "questions"
	ctxTypeProposal     = "proposal"
	ctxTypePrompt       = "prompt"
	ctxTypeResearch     = "research"
	ctxTypeWiki         = "wiki"
	ctxTypeBriefing     = "briefing"
	// ctxTypeSource is one external source — a repository, article, spec, book,
	// dataset or package — with its pin, licence and custody status
	// (`source.md`). It is a document, not a second store: the catalogue is the
	// corpus (`analysis/20261102-155254-…`).
	ctxTypeSource            = "source"
	ctxSourceStatusCandidate = "candidate"
	ctxSourceStatusCurated   = "curated"
	ctxSourceStatusUsed      = "used"
	ctxSourceStatusRetired   = "retired"
	// ctxSourceStatusGone is the terminal custody word of a source sheet: the
	// material is no longer at its address, or no longer on disk, and `restore`
	// says how it returns. Named once because the registry, the deprecate verb and
	// the sheet lint all read the same word.
	ctxSourceStatusGone = "gone"
	// ctxTypeLesson is the teaching composition over one wiki concept: the
	// worked example, the items and the curricular order. The page keeps the
	// knowledge; the lesson never restates its objectives (`learning.md`).
	ctxTypeLesson = "lesson"
	// ctxTypeAssessment is the item bank of one concept: the frozen questions and
	// their keys, kept out of the lesson that is served from it. Its id carries
	// the concept id plus the kind suffix (`architecture/four-key-metrics.assessment`),
	// and its `concept` field repeats the concept, which is what a reader resolves
	// when it wants the items of a page.
	ctxTypeAssessment = "assessment"
	// ctxAssessmentSuffix is the extension an assessment id carries after its
	// concept id. The file it names sits beside the lesson, so the two documents of
	// one concept are neighbours rather than a directory apart.
	ctxAssessmentSuffix = ".assessment"
	// ctxTypeTheme is the thematic grouping above the lesson: one document listing
	// the lessons whose concepts belong together, and saying why. It carries no
	// claim, no objective and no item — it references what exists (`course.md`).
	ctxTypeTheme = "theme"
	// ctxTypeSyllabus is the level above the theme: who the course is for, from
	// which level to which level, to what outcome, and in what order the themes run.
	ctxTypeSyllabus = "syllabus"
	// ctxThemeSuffix and ctxSyllabusSuffix are file-name modifiers that tell the
	// two levels apart from a lesson inside the same directory tree. They are not
	// part of the id: the directory (`themes/`, `syllabi/`) already names the level,
	// which is what separates them from `assessment`, whose id carries its suffix
	// because it sits beside its lesson.
	ctxThemeSuffix    = ".theme"
	ctxSyllabusSuffix = ".syllabus"
	// ctxTypePractice is the case bank a concept needs to become concrete: one or
	// more transformed cases, each naming the concepts it serves. It lives under
	// `learning/practice/`, carries no claim (it is practice, not knowledge), and
	// cites the span it was transformed from (decision 0046).
	ctxTypePractice = "practice"
	// ctxPracticeSuffix is the file-name modifier that tells a practice note apart
	// from a lesson in the same learning tree. It is not part of the id: the
	// `practice/` directory already names the kind.
	ctxPracticeSuffix = ".practice"
	// ctxTypeTeaching is the author-facing matter of one wiki concept, re-expressed
	// at extraction: examples, cases, pitfalls, exercises and item seeds, each
	// pointing at the source span it was transformed from and never quoting it. A
	// package lives at `teaching/<concept-id>.md` and a shared case document at
	// `teaching/cases/<source-unit>.md`: one kind, two paths. It carries no claim
	// and is never read as evidence for one.
	ctxTypeTeaching = "teaching"
	// ctxTeachingCasesPrefix is the id prefix of a shared case document.
	ctxTeachingCasesPrefix = "cases/"
	// ctxTypeSupersedes is the forward-only relation field: a document names
	// the older document it replaces (the reverse is computed, never written).
	ctxTypeSupersedes = "supersedes"
	// ctxNoteTypeDeadEnd marks a notes entry as a rejected/dead-end approach
	// tied to an objective; reindex surfaces it in that objective's bucket.
	ctxNoteTypeDeadEnd = "dead-end"
)

var contextNow = time.Now

var contextRunEditor = contextRunEditorDefault

var ctxTaskLineRegexp = regexp.MustCompile(`^- \[([ x~!])\] (.*)$`)

// ctxWikiIDRegexp is the wiki page id grammar: kebab-case segments joined by
// "/" (a page id equals its relative subpath, e.g. "backend/auth").

var ctxWikiIDRegexp = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*(/[a-z0-9]+(-[a-z0-9]+)*)*$`)

// ctxSummaryPlaceholder is emitted as the `summary` value when --summary is
// omitted, so the generated file is lint-parseable and the agent knows to fill
// it in.

const ctxSummaryPlaceholder = "<one-line summary — MANDATORY, fill in>"

// The two intake values a syllabus must state in prose: who the course is for,
// and what the learner can do at its end. They are MANDATORY-fill for the same
// reason the summary is — a course nobody addresses and nothing concludes is a
// level that cannot be sold, checked or taught.
const (
	ctxSyllabusAudiencePlaceholder = "<who this course is for — MANDATORY, fill in>"
	ctxSyllabusOutcomePlaceholder  = "<what the learner can do at the end — MANDATORY, fill in>"
	ctxSyllabusLevelPlaceholder    = "<introductory|intermediate|advanced>"
)

// ctxResearchSubjectPlaceholder is emitted as the `subject` value for a new
// research document (the question the research run answers).

const ctxResearchSubjectPlaceholder = "<research subject — the question this run answers, fill in>"

// ctxDefaultStatusFor / ctxHasUpdatedFor come from the shared type registry
// (context_types.go): the documented status used when `context new` bootstraps
// a type and whether the instruction contract requires an `updated` field.

func sanitizeSlug(s string) string {
	return ctxvocab.Slug(s)
}

// ctxSlugSuffixRegexp matches a slug carrying a document suffix modifier.
// `.slide` and `.map` are file-name suffixes over an existing kind, not part of
// the kebab-case slug grammar, so they must survive sanitization.
var ctxSlugSuffixRegexp = regexp.MustCompile(`(?i)^(.+)\.(slide|map)$`)

// ctxSlugWithSuffix sanitizes a slug while preserving a trailing `.slide` or
// `.map` modifier: `--slug deck.slide` yields `<date>-deck.slide.md`.
func ctxSlugWithSuffix(raw string) string {
	if m := ctxSlugSuffixRegexp.FindStringSubmatch(strings.TrimSpace(raw)); m != nil {
		if base := sanitizeSlug(m[1]); base != "" {
			return base + "." + strings.ToLower(m[2])
		}
	}
	return sanitizeSlug(raw)
}

// sanitizeSlugList normalizes a list of slugs, dropping empties and duplicates
// while preserving order.
func sanitizeSlugList(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range in {
		s := sanitizeSlug(v)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// contextDir returns the working directory for a context type.

func contextDir(typ string) (string, bool) {
	t, ok := ctxTypeLookup(typ)
	if !ok {
		return "", false
	}
	return t.dir, true
}

func contextTimePrefix(format, slug string) string {
	p := contextNow().Format(format)
	if slug != "" {
		p += "-" + slug
	}
	return p
}

// contextPath computes the full path of a context work file without touching the
// filesystem. It is deterministic for a given time and slug. The tasks type
// needs the plan reference (plan filename or standalone slug) and the plan
// phase number in `phase`.

func contextPath(typ, slug, phase, stream, plan string) (string, error) {
	t, ok := ctxTypeLookup(typ)
	if !ok || !t.pathSupported {
		return "", fmt.Errorf("unknown type %q (use %s)", typ, ctxTypeHelpText(ctxPathTypes()))
	}
	switch t.scheme {
	case ctxSchemeDated:
		return filepath.Join(t.dir, contextTimePrefix("20060102-150405", slug)+sdtMarkdownExt), nil
	case ctxSchemeBare:
		return filepath.Join(t.dir, slug+sdtMarkdownExt), nil
	case ctxSchemePhase:
		return taskFileForRef(phase, stream, plan), nil
	case ctxSchemeTmpBySlug:
		if slug == "" {
			return "", errors.New("--slug is required for type tmp")
		}
		return filepath.Join(t.dir, slug), nil
	case ctxSchemeSubpath:
		if slug == "" {
			return "", fmt.Errorf("--slug is required for type %s", t.kind)
		}
		if !ctxWikiIDRegexp.MatchString(slug) {
			return "", fmt.Errorf("invalid %s id %q (kebab-case segments joined by %q)", t.kind, slug, string(filepath.Separator))
		}
		return filepath.Join(t.dir, filepath.FromSlash(slug)+t.suffix+sdtMarkdownExt), nil
	case ctxSchemeDecision:
		return "", errors.New("decision type is append-only; create via `sdt context new --type decision`")
	}
	return "", fmt.Errorf("type %q has no path scheme", typ)
}

// ── context path ───────────────────────────────────────────────────────────────

// deprecatedNotice writes the one line a legacy verb emits when it still works:
// the notice goes to stderr so a structured result on stdout stays
// machine-readable. A verb is absorbed, never removed without a release of
// notice, and this is that notice.
// deprecatedFlagNotice is the same notice for a flag that lost its job to a
// value flag: it names the flag and the spelling that replaced it.
func deprecatedFlagNotice(cmd *cobra.Command, flag, replacement string) {
	//nolint:errcheck // a stderr notice cannot fail the command
	fmt.Fprintf(cmd.ErrOrStderr(), "Note: `--%s` is deprecated; use `%s`\n", flag, replacement)
}

func deprecatedNotice(cmd *cobra.Command, replacement string) {
	//nolint:errcheck // a stderr notice cannot fail the command
	fmt.Fprintf(cmd.ErrOrStderr(), "Note: `%s` is deprecated; use %s\n", cmd.CommandPath(), replacement)
}

var contextCmd = &cobra.Command{
	Use:     gitIgnoreModeContext,
	Aliases: []string{"ctx"},
	Short:   "Context Tools (context/ work files)",
	Long: `Manage the agent working files under context/: the documents, their state, and
the derived indexes.

  new · edit · set · unset · get · touch    create a document, edit its frontmatter or body
  rename · rm · clean                       move, retire or discard one
  list · worklog · search · map · status · resume     worklog reports, corpus contents and execution state
  path · template · docs · migrate-dirs     a document path, a type contract, command docs, storage migration
  doctor · verify · refresh · roles         health, contract, rerender, generated role assets
  task · check · checklist · close · deprecate
                                            run a plan: checklists, item states, the close
  relations · uid                           typed parent links and document identity
  reindex · lint · memo · todo · wiki · teaching · ingest · metadata · snapshot · budget
                                            keep the derived surfaces and the registers true`,
	// A verb that does not exist must say so. Without this, cobra hands the
	// unknown token to the parent, which prints its help and exits 0 — so a
	// mistyped `sdt context srch` looks exactly like a successful one.
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return unknownCommandError(invokedName(cmd.Root()), args[0], suggestionsFor(cmd, args[0]))
		}
		return cmd.Help()
	},
}

func contextRunEditorDefault(path string) error {
	editor := os.Getenv("EDITOR")
	if editor == "" {
		return errors.New("EDITOR is not set")
	}
	//#nosec G204,G702 -- editor comes from $EDITOR, path is an SDT work file
	cmd := exec.Command(editor, path)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func init() {
	contextPathCmd.Flags().String("type", "", "Type: "+ctxTypeHelpText(ctxPathTypes()))
	contextPathCmd.Flags().String("slug", "", "Slug (sanitized)")
	contextPathCmd.Flags().String("phase", "", "Phase for type tasks (plan phase number, e.g. 1 or 1a)")
	contextPathCmd.Flags().String("stream", "", "Split-file label for type tasks (kebab-case)")
	contextPathCmd.Flags().String("plan", "", "Plan reference for type tasks (plan file or standalone slug)")
	contextPathCmd.Flags().String("number", "", "Number for type decision (4-digit NNNN)")

	contextNewCmd.Flags().String("type", "", "Type: "+ctxTypeHelpText(ctxNewTypes()))
	contextNewCmd.Flags().String("title", "", "Title (slug derived from it when --slug omitted)")
	contextNewCmd.Flags().String("slug", "", "Slug (sanitized; overrides --title-derived slug)")
	contextNewCmd.Flags().String("summary", "", "Summary for the frontmatter (default: MANDATORY-fill placeholder)")
	contextNewCmd.Flags().String("context", "", "What triggered this entry")
	contextNewCmd.Flags().String("objective", "", "Group key (kebab-case slug; analysis, notes or plan)")
	contextNewCmd.Flags().String("status", "", "Initial status (validated against the type's vocabulary; default: the type's default)")
	contextNewCmd.Flags().StringArray("source", nil, "Source reference(s) written to `sources` and `links` (repeatable; a plan defaults its objective from the first analysis source)")
	contextNewCmd.Flags().StringArray("todo", nil, "Register id(s) this document answers, written to `todos` (repeatable; a plan inherits them from its analysis and gets the closing item)")
	contextNewCmd.Flags().String("agent", "", "Provenance: agent/tool that produced the entry (notes/worklog)")
	contextNewCmd.Flags().String("role", "", "Provenance: role that produced the entry (notes/worklog)")
	contextNewCmd.Flags().String("note-type", "", "Notes subtype, e.g. dead-end (notes only)")
	contextNewCmd.Flags().StringArray("topic", nil, "Controlled topic slug (repeatable)")
	contextNewCmd.Flags().StringArray("category", nil, "Analysis category slug from context/categories.yaml (repeatable)")
	contextNewCmd.Flags().StringArray("entity", nil, "Entity slug the document mentions (repeatable)")
	contextNewCmd.Flags().Bool("prior-art", false, "Analysis: search and propose related documents in a Prior art section")
	contextNewCmd.Flags().Bool("prior-art-links", false, "Analysis: also pre-fill `links` with the top prior-art candidates")
	contextNewCmd.Flags().Bool("semantic", false, "Prior-art: use the semantic (embeddings) branch; degrades to lexical when unavailable")
	contextNewCmd.Flags().String("semantic-model", "", "Embedding model for --semantic (default BASE8M)")
	contextNewCmd.Flags().String("number", "", "Override for the decision number (default: next NNNN from decisions/)")
	contextNewCmd.Flags().Bool("force", false, "Overwrite existing file")
	contextNewCmd.Flags().Bool("edit", false, "Open the file in $EDITOR after creation")
	contextNewCmd.Flags().Bool("reindex-lint", false, "Regenerate the index and lint after writing the document")
	contextNewCmd.Flags().String("batch", "", "Create every document in a YAML list (one entry per page)")
	contextNewCmd.Flags().Bool("dry-run", false, "With --batch, validate and print the paths without writing")

	contextListCmd.Flags().String("type", "", "Type: "+ctxListHelpText())
	contextListCmd.Flags().String("agent", "", "Filter by frontmatter `agent` provenance")
	contextListCmd.Flags().String("role", "", "Filter by frontmatter `role` provenance")
	contextListCmd.Flags().StringArray("category", nil, "Filter by frontmatter `categories` (repeatable; any-match)")
	contextListCmd.Flags().String("status", "", "Filter by frontmatter status")
	contextListCmd.Flags().String("after", "", "Match documents dated on/after (YYYY-MM-DD, RFC3339, now, now-<N><unit>)")
	contextListCmd.Flags().String("before", "", "Match documents dated on/before (same forms as --after)")
	contextListCmd.Flags().String("last", "", "Match documents in the last window, e.g. 6h, 7d, 3w (exclusive with --after)")
	contextListCmd.Flags().String("since", "", "Alias of --after")
	contextListCmd.Flags().String("until", "", "Alias of --before")
	contextListCmd.Flags().String("date", "", "Reference timestamp: created (default) or updated")
	contextListCmd.Flags().StringArray("where", nil, "Generic frontmatter filter key=value or key!=value (repeatable; AND-ed)")

	contextLintCmd.Flags().Bool("security", false, "Also scan for prompt-injection, credential and invisible-Unicode patterns (advisory WARNING)")
	contextLintCmd.Flags().Bool("custody", false, "Also print the custody report: four counts over cited refs/ artifacts and source sheets (cited without a sheet, gone with a live capture_path, sha256 disagreement, gone without restore)")
	contextLintCmd.Flags().Bool("all", false, "Ignore the lint baseline and print every finding")
	contextLintCmd.Flags().Bool("baseline-write", false, "Record the current findings as the baseline and report the delta accepted")
	contextLintCmd.Flags().String("baseline-review", "", "Review one baseline finding by its ID")
	contextLintCmd.Flags().String("baseline-status", "", "Review status: unreviewed|to fix|justified exception")
	contextLintCmd.Flags().String("baseline-rationale", "", "Rationale required for a justified exception")
	contextLintCmd.Flags().String("baseline-scope", "", "Affected scope required for a justified exception")
	contextLintCmd.Flags().String("changes-since", "", "Show baseline changes since an RFC3339 timestamp")
	contextLintCmd.Flags().Bool("suggestions", false, "Also show the suggestions the baseline already accepted")
	contextLintCmd.Flags().Bool("fix", false, "Repair the mechanical findings (an H1 the title already carries, a derivable `objective`) before reporting")
	contextLintCmd.Flags().Bool("fix-terminal", false, "Let `--fix` also rewrite completed and archived documents (off by default)")
	contextLintCmd.Flags().Int("stale-days", ctxStaleInProgressDays, "Days before an `in-progress` task file is reported as stale (advisory SUGGESTION)")
	contextLintCmd.Flags().Int("limit", ctxLintDefaultLimit, "Maximum issues printed in text output (0: every issue); the totals and the exit code are unaffected")

	contextResumeCmd.Flags().String("plan", "", "Plan reference to report (default: every active plan)")
	contextResumeCmd.Flags().Int("stale-days", ctxStaleInProgressDays, "Days before an `in-progress` task file is reported as stale")

	contextDeviationCmd.AddCommand(contextDeviationAddCmd, contextDeviationListCmd)
	contextDeviationAddCmd.Flags().String("kind", ctxDeviationDefaultKind, "Deviation kind: "+ctxDeviationKindHelp())
	contextDeviationAddCmd.Flags().String("id", "", "Checklist id of the phase item the deviation concerns (marked, never deleted)")
	contextDeviationAddCmd.Flags().String("reason", "", "Why the plan was departed from (recorded with the item)")
	addProvenanceFlags(contextDeviationAddCmd)
	for _, c := range []*cobra.Command{contextDeviationAddCmd, contextDeviationListCmd} {
		c.Flags().String("plan", "", "Plan reference (plan file; default: latest active plan; custom slug for standalone)")
		c.Flags().String("phase", "", "Phase number from the plan, e.g. 1 or 1a (optional; targets the ## Phase section)")
		c.Flags().String("stream", "", "Split-file label (kebab-case); selects <slug-plan>-<stream>.md")
	}
	addCascadeFlag(contextDeviationAddCmd)
	contextSearchCmd.Flags().String("type", "", "Filter by frontmatter kind")
	contextSearchCmd.Flags().String("status", "", "Filter by frontmatter status (default: active; use --all for any)")
	contextSearchCmd.Flags().String("objective", "", "Filter by frontmatter objective")
	contextSearchCmd.Flags().String("topic", "", "Filter by controlled topic")
	contextSearchCmd.Flags().String("category", "", "Filter by frontmatter category")
	contextSearchCmd.Flags().String("after", "", "Dated on/after (YYYY-MM-DD, RFC3339, now, now-<N><unit>)")
	contextSearchCmd.Flags().String("before", "", "Dated on/before (same forms as --after)")
	contextSearchCmd.Flags().String("last", "", "Dated in the last window, e.g. 6h, 7d, 3w (exclusive with --after)")
	contextSearchCmd.Flags().String("date", "", "Reference timestamp: created (default) or updated")
	contextSearchCmd.Flags().StringArray("where", nil, "Generic frontmatter filter key=value or key!=value (repeatable; AND-ed)")
	contextSearchCmd.Flags().String("since", "", "Alias of --after")
	contextSearchCmd.Flags().String("until", "", "Alias of --before")
	contextSearchCmd.Flags().Int("limit", 10, "Maximum results (1-100)")
	contextSearchCmd.Flags().Bool("all", false, "Include superseded/archived documents")
	contextSearchCmd.Flags().Bool("semantic", false, "Fuse lexical with semantic (embeddings) via RRF; degrades to lexical if unavailable")
	contextSearchCmd.Flags().String("semantic-model", "", "Embedding model for --semantic (default BASE8M)")
	contextShowCmd.Flags().String("section", "", "Print only the section with this id/heading")
	contextShowCmd.Flags().String("lines", "", "Print only this line range (from:to, 1-based)")

	contextTaskAddCmd.Flags().String("summary", "", "Summary for the checklist frontmatter (default: derived from the phase)")
	contextTaskAddCmd.Flags().String("plan", "", "Plan reference (plan file; default: latest active plan; custom slug for standalone)")
	contextTaskListCmd.Flags().String("plan", "", "Plan reference (plan file; default: latest active plan; custom slug for standalone)")
	contextTaskDoneCmd.Flags().String("plan", "", "Plan reference (plan file; default: latest active plan; custom slug for standalone)")
	contextTaskBlockCmd.Flags().String("plan", "", "Plan reference (plan file; default: latest active plan; custom slug for standalone)")
	contextTaskWipCmd.Flags().String("plan", "", "Plan reference (plan file; default: latest active plan; custom slug for standalone)")
	contextTaskReviewCmd.Flags().StringArray("finding", nil, "Finding claim to record under `### Findings` (repeatable; pair by position with --verdict)")
	contextTaskReviewCmd.Flags().StringArray("verdict", nil, "Verdict for the matching --finding: "+ctxReviewVerdictHelp+" (repeatable)")
	contextTaskReviewCmd.Flags().String("plan", "", "Plan reference (plan file; default: latest active plan; custom slug for standalone)")
	contextTaskBlockCmd.Flags().String("reason", "", "Reason for blocking")
	contextTaskAddCmd.Flags().String("phase", "", "Phase number from the plan, e.g. 1 or 1a (optional; targets the ## Phase section)")
	contextTaskListCmd.Flags().String("phase", "", "Phase number from the plan, e.g. 1 or 1a (optional; filters to that section)")
	contextTaskDoneCmd.Flags().String("phase", "", "Phase number from the plan, e.g. 1 or 1a (optional; targets the ## Phase section)")
	contextTaskBlockCmd.Flags().String("phase", "", "Phase number from the plan, e.g. 1 or 1a (optional; targets the ## Phase section)")
	contextTaskWipCmd.Flags().String("phase", "", "Phase number from the plan, e.g. 1 or 1a (optional; targets the ## Phase section)")
	contextTaskReviewCmd.Flags().String("phase", "", "Phase number from the plan, e.g. 1 or 1a (optional; targets the ## Phase section)")
	contextTaskAddCmd.Flags().String("stream", "", "Split-file label (kebab-case); selects <slug-plan>-<stream>.md")
	contextTaskListCmd.Flags().String("stream", "", "Split-file label (kebab-case); selects <slug-plan>-<stream>.md")
	contextTaskDoneCmd.Flags().String("stream", "", "Split-file label (kebab-case); selects <slug-plan>-<stream>.md")
	contextTaskBlockCmd.Flags().String("stream", "", "Split-file label (kebab-case); selects <slug-plan>-<stream>.md")
	contextTaskWipCmd.Flags().String("stream", "", "Split-file label (kebab-case); selects <slug-plan>-<stream>.md")
	for _, c := range []*cobra.Command{contextTaskDoneCmd, contextTaskBlockCmd, contextTaskWipCmd} {
		c.Flags().Bool("all", false, "Select every item of the phase, or the whole file without --phase (batch)")
		c.Flags().String("grep", "", "Select the items whose text contains this substring (batch)")
		addProvenanceFlags(c)
	}
	addProvenanceFlags(contextStatusSetCmd)
	addProvenanceFlags(contextDeprecateCmd)
	addProvenanceFlags(contextTaskAddCmd)
	addProvenanceFlags(contextTaskReviewCmd)
	contextTaskReviewCmd.Flags().String("stream", "", "Split-file label (kebab-case); selects <slug-plan>-<stream>.md")
	contextTaskClaimCmd.Flags().String("plan", "", "Plan reference (plan file; default: latest active plan; custom slug for standalone)")
	contextTaskClaimCmd.Flags().String("phase", "", "Phase number from the plan, e.g. 1 or 1a (optional; targets the ## Phase section)")
	contextTaskClaimCmd.Flags().String("stream", "", "Split-file label (kebab-case); selects <slug-plan>-<stream>.md")
	contextTaskReleaseCmd.Flags().String("plan", "", "Plan reference (plan file; default: latest active plan; custom slug for standalone)")
	contextTaskReleaseCmd.Flags().String("phase", "", "Phase number from the plan, e.g. 1 or 1a (optional; targets the ## Phase section)")
	contextTaskReleaseCmd.Flags().String("stream", "", "Split-file label (kebab-case); selects <slug-plan>-<stream>.md")

	contextTemplateCmd.Flags().String("type", "", "Type: "+ctxTypeHelpText(ctxTemplateTypes()))

	contextTaskProgressCmd.Flags().String("plan", "", "Plan reference (plan file; default: latest active plan)")
	contextTaskProgressCmd.Flags().String("stream", "", "Split-file label (kebab-case)")

	contextCloseCmd.Flags().Bool("allow-unfinished", false, "Close despite unfinished children/tasks (requires --reason)")
	addContextExpectedRevisionFlag(contextCloseCmd)
	contextCloseCmd.Flags().String("reason", "", "Why the document is closed early (required with --allow-unfinished)")
	for _, fld := range closeoutHumanFields {
		contextCloseCmd.Flags().String(fld.Flag, "", fld.Label+" recorded in the closeout")
	}
	addProvenanceFlags(contextCloseCmd)
	addCascadeFlag(contextCloseCmd)

	addCascadeFlag(contextTaskAddCmd)
	addCascadeFlag(contextTaskDoneCmd)
	addCascadeFlag(contextTaskBlockCmd)
	addCascadeFlag(contextTaskWipCmd)
	addCascadeFlag(contextTaskReviewCmd)

	contextTaskCmd.AddCommand(contextTaskListCmd, contextTaskAddCmd, contextTaskDoneCmd, contextTaskBlockCmd, contextTaskWipCmd, contextTaskReviewCmd, contextTaskProgressCmd, contextDeviationCmd, contextTaskClaimCmd, contextTaskReleaseCmd)
	contextCmd.AddCommand(contextPathCmd, contextNewCmd, contextListCmd, contextWorklogCmd, contextTaskCmd, contextCheckCmd, contextChecklistCmd, contextTouchCmd, contextCloseCmd, contextReindexCmd, contextLintCmd, contextResumeCmd, contextStatusCmd, contextBudgetCmd, contextDeprecateCmd, contextRmCmd, contextCleanCmd, contextTemplateCmd, contextSearchCmd, contextShowCmd, contextUIDCmd, contextRelationsCmd, contextMemoCmd, contextTodoCmd)
	rootCmd.AddCommand(contextCmd)
}
