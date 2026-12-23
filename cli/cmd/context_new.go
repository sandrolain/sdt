package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"
)

var ctxDecisionNumberRegexp = regexp.MustCompile(`^\d{4}$`)

// ctxObjectiveRegexp is the kebab-case slug grammar for the optional
// `objective` grouping key carried by analysis documents.

var ctxObjectiveRegexp = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func validateDecisionNumber(n string) error {
	if !ctxDecisionNumberRegexp.MatchString(n) {
		return fmt.Errorf("decision number must be exactly 4 digits, got %q", n)
	}
	return nil
}

// nextDecisionNumber scans context/decisions/ and returns the 4-digit NNNN that
// follows the highest existing file, or "0001" when the directory is empty or
// does not exist yet.

func nextDecisionNumber() (string, error) {
	entries, err := os.ReadDir(sdtDecisionsDir)
	if os.IsNotExist(err) {
		return "0001", nil
	}
	if err != nil {
		return "", err
	}
	maxN := 0
	for _, e := range entries {
		base := strings.TrimSuffix(e.Name(), sdtMarkdownExt)
		parts := strings.SplitN(base, "-", 2)
		if len(parts) < 2 || len(parts[0]) != 4 {
			continue
		}
		n, nerr := strconv.Atoi(parts[0])
		if nerr != nil {
			continue
		}
		if n > maxN {
			maxN = n
		}
	}
	return fmt.Sprintf("%04d", maxN+1), nil
}

func contextDecisionFrontmatter(number, title, summary, project, created, status string) string {
	if summary == "" {
		summary = ctxSummaryPlaceholder
	}
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("kind: decision\n")
	b.WriteString("uid: " + newUID() + "\n")
	b.WriteString("number: " + number + "\n")
	if title != "" {
		b.WriteString("title: " + yamlScalar(title) + "\n")
	}
	b.WriteString("summary: " + yamlScalar(summary) + "\n")
	b.WriteString("status: " + status + "\n")
	b.WriteString("created: " + created + "\n")
	b.WriteString("links:\n")
	if project != "" {
		b.WriteString("project: " + yamlScalar(project) + "\n")
	}
	b.WriteString("---\n")
	return b.String()
}

// ── context new ────────────────────────────────────────────────────────────────

// getContextBody returns the file body from --input/--file/--inb64 or piped
// stdin. On a terminal with no input flags it returns "" without blocking.

func getContextBody(cmd *cobra.Command, args []string) string {
	f := cmd.Flags()
	if f.Lookup("input").Changed || f.Lookup("file").Changed || f.Lookup("inb64").Changed {
		return getInputString(cmd, args)
	}
	if stdinIsTTY() {
		return ""
	}
	return getInputString(cmd, args)
}

type contextNewResult struct {
	Path       string                `json:"path" yaml:"path"`
	Type       string                `json:"type" yaml:"type"`
	Created    string                `json:"created" yaml:"created"`
	Project    string                `json:"project,omitempty" yaml:"project,omitempty"`
	Status     string                `json:"status" yaml:"status"`
	Validation *ctxReindexLintReport `json:"validation,omitempty" yaml:"validation,omitempty"`
	// DryRun and Content are set only by --dry-run: nothing was written, Status
	// is what a real run would report and Content is the file it would hold.
	DryRun  bool   `json:"dryRun,omitempty" yaml:"dryRun,omitempty"`
	Content string `json:"content,omitempty" yaml:"content,omitempty"`
}

func outputContextNew(cmd *cobra.Command, res contextNewResult) {
	switch getFormat(cmd) {
	case fmtJSON:
		out, err := json.MarshalIndent(res, "", "  ")
		exitWithError(cmd, err)
		outputBytes(cmd, out)
	case fmtYAML:
		out, err := yaml.Marshal(res)
		exitWithError(cmd, err)
		outputBytes(cmd, out)
	default:
		outputString(cmd, res.Path+"\n")
		if res.DryRun {
			outputString(cmd, res.Content)
		}
		if res.Validation != nil {
			outputContextReindexLint(cmd, *res.Validation)
		}
	}
}

// yamlScalar quotes s when the plain form would not parse as a valid YAML
// block scalar (e.g. contains ": ", " #", leading/trailing space, newline, or
// starts with a special indicator). Plain form is kept for ordinary values so
// generated frontmatter stays readable.

func yamlScalar(s string) string {
	if s == "" {
		return `""`
	}
	special := strings.ContainsAny(s, ":#\n\t")
	indicatorPrefix := strings.HasPrefix(s, "-") || strings.HasPrefix(s, "?") ||
		strings.HasPrefix(s, "[") || strings.HasPrefix(s, "]") ||
		strings.HasPrefix(s, "{") || strings.HasPrefix(s, "}") ||
		strings.HasPrefix(s, ",") || strings.HasPrefix(s, "&") ||
		strings.HasPrefix(s, "*") || strings.HasPrefix(s, "!") ||
		strings.HasPrefix(s, "|") || strings.HasPrefix(s, ">") ||
		strings.HasPrefix(s, "%") || strings.HasPrefix(s, "@") ||
		strings.HasPrefix(s, "`") || strings.HasPrefix(s, `"`) ||
		strings.HasPrefix(s, "'")
	if !special && !indicatorPrefix && s == strings.TrimSpace(s) {
		return s
	}
	return strconv.Quote(s)
}

// contextFrontmatter builds the YAML frontmatter for a freshly created
// context/ work file, matching the per-type instruction contracts
// (context/instructions/*.md). summary falls back to ctxSummaryPlaceholder so
// the file stays lint-parseable; title/component are emitted only where the
// type requires them and the value is non-empty.

func contextFrontmatter(typ, title, summary, note, project, component, created, objective, id, agent, role, noteType, statusOverride string, topics, entities, categories []string) string {
	if summary == "" {
		summary = ctxSummaryPlaceholder
	}
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("kind: " + typ + "\n")
	b.WriteString("uid: " + newUID() + "\n")
	writeFrontmatterIdentity(&b, typ, id, title)
	b.WriteString("summary: " + yamlScalar(summary) + "\n")
	if typ == ctxTypeResearch {
		b.WriteString("subject: " + yamlScalar(ctxResearchSubjectPlaceholder) + "\n")
	}
	// A syllabus states its intake in frontmatter: who it is for, the level pair
	// it moves the learner between, and the outcome it promises (`course.md`).
	if typ == ctxTypeSyllabus {
		b.WriteString("audience: " + yamlScalar(ctxSyllabusAudiencePlaceholder) + "\n")
		b.WriteString("from_level: " + ctxSyllabusLevelPlaceholder + "\n")
		b.WriteString("to_level: " + ctxSyllabusLevelPlaceholder + "\n")
		b.WriteString("outcome: " + yamlScalar(ctxSyllabusOutcomePlaceholder) + "\n")
	}
	// A teaching package names the wiki concept it serves and records the claim
	// digests it was extracted against (empty until the first extraction). A shared
	// case document lives under `cases/` and serves no single concept.
	if typ == ctxTypeTeaching && !strings.HasPrefix(id, ctxTeachingCasesPrefix) {
		b.WriteString(ctxFrontmatterConcept + ": " + yamlScalar(id) + "\n")
		b.WriteString("matter: present\n")
		b.WriteString("claims: {}\n")
	}
	if note != "" {
		b.WriteString("context: " + yamlScalar(note) + "\n")
	}
	if (typ == ctxTypeAnalysis || typ == ctxTypeNotes || typ == ctxTypePlan) && objective != "" {
		b.WriteString("objective: " + yamlScalar(objective) + "\n")
	}
	if typ == ctxTypeNotes && noteType != "" {
		b.WriteString("note_type: " + yamlScalar(noteType) + "\n")
	}
	if agent != "" {
		b.WriteString("agent: " + yamlScalar(agent) + "\n")
	}
	if role != "" {
		b.WriteString("role: " + yamlScalar(role) + "\n")
	}
	writeFrontmatterList(&b, "topics", topics)
	writeFrontmatterList(&b, "entities", entities)
	writeFrontmatterList(&b, "categories", categories)
	st := statusOverride
	if st == "" {
		if def, ok := ctxDefaultStatusFor(typ); ok {
			st = def
		}
	}
	if st != "" {
		b.WriteString("status: " + st + "\n")
	}
	if typ == ctxTypeArchitecture && component != "" {
		b.WriteString("component: " + yamlScalar(component) + "\n")
	}
	if typ == ctxTypeBriefing && component != "" {
		b.WriteString("subject: " + yamlScalar(component) + "\n")
	}
	b.WriteString("created: " + created + "\n")
	if ctxHasUpdatedFor(typ) {
		b.WriteString("updated: " + created + "\n")
	}
	if project != "" {
		b.WriteString("project: " + yamlScalar(project) + "\n")
	}
	b.WriteString("---\n")
	return b.String()
}

// writeFrontmatterIdentity emits the identifying fields a kind carries: the
// subpath `id` (wiki, lesson), the `concept` a lesson teaches, and the title for
// every kind whose contract names one. It is one function so contextFrontmatter
// stays under the complexity the linter allows.
func writeFrontmatterIdentity(b *strings.Builder, typ, id, title string) {
	// A subpath kind's id is the concept id, plus the kind suffix where the kind
	// lives beside another kind's document: `<concept>.assessment` sits next to
	// `<concept>.md`, and both name the same concept.
	if t, ok := ctxTypeLookup(typ); ok && t.scheme == ctxSchemeSubpath {
		b.WriteString("id: " + yamlScalar(ctxTypeID(t, id)) + "\n")
	}
	// A lesson names the page it teaches in `concept`, next to its own id: the two
	// are equal by construction, and the duplicate is what lets a lesson read
	// alone say which concept it belongs to. An assessment repeats the concept the
	// same way, which is the lookups a reader uses to find the items of a page.
	if typ == ctxTypeLesson || typ == ctxTypeAssessment {
		b.WriteString(ctxFrontmatterConcept + ": " + yamlScalar(id) + "\n")
	}
	if !containsItem([]string{ctxTypeAnalysis, ctxTypeProposal, ctxTypePrompt, ctxTypeResearch, ctxTypeWiki, ctxTypeLesson, ctxTypeAssessment, ctxTypeTheme, ctxTypeSyllabus, ctxTypeTeaching, ctxTypeSource}, typ) {
		return
	}
	if title != "" {
		b.WriteString("title: " + yamlScalar(title) + "\n")
	}
}

// writeFrontmatterList emits a YAML block-list field (topics/entities/…),
// skipping it entirely when the list is nil.

func writeFrontmatterList(b *strings.Builder, key string, values []string) {
	if values == nil {
		return
	}
	b.WriteString(key + ":\n")
	for _, v := range values {
		b.WriteString("  - " + yamlScalar(v) + "\n")
	}
}

// sanitizeReferenceList trims references, drops empties and de-duplicates them
// while preserving order (the --source input for `context new`).

func sanitizeReferenceList(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range in {
		ref := strings.TrimSpace(v)
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out
}

// injectReferenceList adds a frontmatter list field (sources/links) to
// generated content that has none, preserving the rest of the frontmatter. It
// is only used on a just-generated file (never on an existing document).

func injectReferenceList(content, field string, refs []string) string {
	if len(refs) == 0 {
		return content
	}
	if !strings.HasPrefix(content, "---\n") {
		return content
	}
	end := strings.Index(content[4:], "\n---\n")
	if end < 0 {
		return content
	}
	end += 4
	fm := content[:end]
	rest := content[end:]
	if strings.Contains(fm, "\n"+field+":") {
		// Decision frontmatter declares an empty links list by default. Fill
		// that generated placeholder instead of treating it as an existing
		// reference list.
		needle := "\n" + field + ":\n"
		if strings.Contains(fm, needle) && !strings.Contains(fm, needle+"  -") {
			var b strings.Builder
			b.WriteString(strings.Replace(fm, needle, needle+referenceListLines(refs), 1))
			b.WriteString(rest)
			return b.String()
		}
		if strings.HasSuffix(fm, "\n"+field+":") {
			var b strings.Builder
			b.WriteString(fm)
			b.WriteString("\n" + referenceListLines(refs))
			b.WriteString(rest)
			return b.String()
		}
		return content
	}
	var b strings.Builder
	b.WriteString(fm)
	b.WriteString("\n" + field + ":\n")
	b.WriteString(referenceListLines(refs))
	b.WriteString(rest)
	return b.String()
}

func referenceListLines(refs []string) string {
	var b strings.Builder
	for _, r := range refs {
		b.WriteString("  - " + r + "\n")
	}
	return b.String()
}

// ctxObjectiveFromSource reads the `objective` frontmatter of a referenced
// context document (resolved relative to context/), returning "" when the
// reference does not resolve or carries no objective.

func ctxObjectiveFromSource(ref string) string {
	abs, ok := ctxResolvePath(sdtWorkDir, ref)
	if !ok {
		return ""
	}
	data, err := os.ReadFile(abs) //#nosec G304 -- path resolved within context/
	if err != nil {
		return ""
	}
	return parseFrontmatterField(string(data), "objective")
}

func contextDefaultBody(typ string) string {
	switch typ {
	case ctxTypeProposal:
		return "## Problem statement\n\n## Goals\n\n## Non-goals\n\n## Constraints\n\n## Current state\n\n## Proposed design\n\n## Alternatives considered\n\n## Impact and migration\n\n## Validation/evidence\n\n## Decision outcome\n\n## Follow-up\n"
	case ctxTypePrompt:
		return "## Purpose\n\n## Prompt\n\n## Runs\n\n| Date | Model/tool | Scope | Status | Results |\n|---|---|---|---|---|\n"
	case ctxTypeResearch:
		return "## Subject\n\n## Method\n\n## Findings\n\n## Evidence\n\n## Limits and open points\n\n## Feeds\n"
	case ctxTypeWiki:
		return "## Summary\n\n## Claims\n\n## Notes\n"
	case ctxTypeTeaching:
		return "## Matter\n\n| id | kind | claim | span | datum |\n|---|---|---|---|---|\n\n## Item seeds\n\n| id | claim | type | prompt | expected | rubric | distractor | rooted_in |\n|---|---|---|---|---|---|---|---|\n"
	case ctxTypeLesson:
		return "## Prerequisites\n\n## Worked example\n\n## Transfer\n"
	case ctxTypeTheme:
		return "## Thread\n\n## Lessons\n\n"
	case ctxTypeSyllabus:
		return "## Thread\n\n## Themes\n\n"
	case ctxTypeAssessment:
		return "## Items\n\n| id | objective | type | prompt | expected | rubric | distractor | claim | grading | provenance | frozen | hash | key_hash |\n|---|---|---|---|---|---|---|---|---|---|---|---|---|\n"
	case ctxTypePlan:
		return "## Review\n\n### Findings\n"
	case ctxTypeBriefing:
		return "> Derive, don't trust: pair every volatile fact below with the command that derives it, so a reader re-derives it instead of trusting a copy. End with a dated, second-verified delta.\n\n## Artifacts\n\n## Map\n\n## Roles\n\n## Rules\n\n## Derived facts\n\n## Delta\n\n2026-10-11 — <replace this dated example with the first second-verified change>\n"
	case ctxTypeSource:
		return "## Why it matters\n\n## What was taken\n\n## What was rejected\n\n## Custody notes\n"
	default:
		return ""
	}
}

var contextNewCmd = &cobra.Command{
	Use:   "new",
	Short: "Create a context/ work file with frontmatter",
	Long: `Create a plan, analysis, worklog, notes, questions, proposal, prompt,
research, architecture, decision, wiki, lesson, assessment, theme or syllabus
file under context/ with the correct naming and the full per-type YAML
frontmatter (kind, summary, context, status, created, updated, project plus
per-type fields). The body comes from --input/--file or piped stdin. Existing
files are preserved unless --force is set; --edit opens the file in $EDITOR
after creation.

The slug is derived from --title when --slug is omitted; --summary is optional
and falls back to a MANDATORY-fill placeholder so the file passes lint. For
decision type the next NNNN number is auto-assigned (override with --number).
--objective attaches a kebab-case grouping key (analysis, notes or plan; on a
notes entry it ties a dead-end to its objective); a plan defaults its objective
from the analysis named by --source. --status sets the initial lifecycle state,
validated against the type's vocabulary (the type's default when omitted; a type
without a status rejects the flag). --source records a derivation reference in
` + "`sources`" + ` and ` + "`links`" + ` (repeatable). Wiki pages
accept subpath ids (` + "`--slug backend/auth`" + `) and carry ` + "`id`" + ` equal to that
subpath; a lesson does the same, carries ` + "`concept`" + ` equal to its id and defaults
` + "`--source`" + ` to ` + "`wiki/<id>.md`" + `. A theme and a syllabus take a subpath slug too
and keep the bare id (` + "`--slug themes/delivery-metrics`" + ` lands at
` + "`context/learning/themes/delivery-metrics.theme.md`" + ` with id
` + "`themes/delivery-metrics`" + `); the suffix names the level on the file, the directory
already names it. --agent and --role record who produced a
notes/worklog entry;
--note-type sets the notes subtype (e.g. ` + "`dead-end`" + `). The
command prints the created file path (--format text|json|yaml). Use
--reindex-lint to regenerate the index and lint after the file is written.
--dry-run runs the same validation and prints the path followed by the file
content without writing anything; ` + "`uid`" + ` and ` + "`created`" + ` are assigned again
on the real run.

Examples:
  sdt context new --type worklog --title "review deps" --input "reviewed deps"
  sdt context new --type plan --title "ship memory" --force
  sdt context new --type analysis --title "memory backend" --objective memory --input "..."
  sdt context new --type analysis --title "to investigate" --status draft
  sdt context new --type architecture --title "config loading" --summary "config loading component"
  sdt context new --type decision --title "Auth choice" --summary "Use JWT for auth"
	sdt context new --type questions --title "open api questions"
	sdt context new --type proposal --title "add prompt provenance"
	sdt context new --type prompt --title "deepsearch prompt"
	sdt context new --type research --title "deepsearch vector backends"`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		if batch := getStringFlag(cmd, "batch", false); batch != "" {
			runContextNewBatch(cmd, batch)
			return
		}
		typ := getStringFlag(cmd, "type", true)
		if t, ok := ctxTypeLookup(typ); !ok || !t.newSupported {
			exitWithError(cmd, fmt.Errorf("new supports type %s, got %q", ctxTypeHelpText(ctxNewTypes()), typ))
		}
		rawSlug := getStringFlag(cmd, "slug", false)
		slug := ctxSlugWithSuffix(rawSlug)
		if ctxTypeTakesSubpathSlug(typ) && rawSlug != "" {
			cleaned, err := ctxCleanSlug(rawSlug, true)
			exitWithError(cmd, err)
			slug = cleaned
		}
		title := getStringFlag(cmd, "title", false)
		if slug == "" && title != "" {
			slug = sanitizeSlug(title)
		}
		if (typ == ctxTypeArchitecture || typ == ctxTypeDecision || typ == ctxTypeProposal || typ == ctxTypePrompt || typ == ctxTypeResearch || typ == ctxTypeWiki || typ == ctxTypeLesson || typ == ctxTypeAssessment || typ == ctxTypeTheme || typ == ctxTypeSyllabus || typ == ctxTypeTeaching) && slug == "" {
			exitWithError(cmd, fmt.Errorf("--title or --slug is required for type %s", typ))
		}
		note := getStringFlag(cmd, "context", false)
		summary := getStringFlag(cmd, "summary", false)
		objective := getStringFlag(cmd, "objective", false)
		sources := sanitizeReferenceList(getStringArrayFlag(cmd, "source", false))
		// A lesson is the teaching composition over exactly one wiki page: its id
		// mirrors the concept and it cites that page. The source defaults to the
		// page so the derivation is never a thing the author has to remember, and
		// a --source naming another page is refused rather than silently kept.
		if typ == ctxTypeLesson {
			pageRef := "wiki/" + slug + sdtMarkdownExt
			if len(sources) == 0 {
				sources = []string{pageRef}
			} else if !slices.Contains(sources, pageRef) {
				exitWithError(cmd, fmt.Errorf("--type lesson cites its concept page: --source must include %q, got %s", pageRef, strings.Join(sources, ", ")))
			}
		}
		// --todo records the register entries this work answers. A plan inherits them
		// from its analysis source when it carries none of its own, so the obligation
		// travels with the work rather than being retyped.
		todoIDs := sanitizeSlugList(getStringArrayFlag(cmd, "todo", false))
		if len(todoIDs) > 0 && typ != ctxTypeAnalysis && typ != ctxTypePlan {
			exitWithError(cmd, fmt.Errorf("--todo is only supported for --type analysis or plan, got %q", typ))
		}
		if len(todoIDs) == 0 && typ == ctxTypePlan && len(sources) > 0 {
			if abs, ok := ctxResolvePath(sdtWorkDir, sources[0]); ok {
				todoIDs = sanitizeSlugList(todoIDsFromDocument(abs))
			}
		}
		exitWithError(cmd, validateTodoIDs(todoIDs))
		agent := getStringFlag(cmd, "agent", false)
		role := getStringFlag(cmd, "role", false)
		noteType := getStringFlag(cmd, "note-type", false)
		statusOverride := getStringFlag(cmd, "status", false)
		topics := sanitizeSlugList(getStringArrayFlag(cmd, "topic", false))
		entities := sanitizeSlugList(getStringArrayFlag(cmd, "entity", false))
		rawCategories := getStringArrayFlag(cmd, "category", false)
		if objective != "" {
			if typ != ctxTypeAnalysis && typ != ctxTypeNotes && typ != ctxTypePlan {
				exitWithError(cmd, fmt.Errorf("--objective is only supported for --type analysis, notes or plan, got %q", typ))
			}
			if !ctxObjectiveRegexp.MatchString(objective) {
				exitWithError(cmd, fmt.Errorf("--objective must be a kebab-case slug (lowercase alphanumeric and '-'), got %q", objective))
			}
		}
		// A plan inherits the objective of the analysis it sources when
		// --objective is omitted.
		if objective == "" && typ == ctxTypePlan && len(sources) > 0 {
			objective = ctxObjectiveFromSource(sources[0])
		}
		if statusOverride != "" {
			st, ok := ctxTypeLookup(typ)
			if !ok || len(st.statuses) == 0 {
				exitWithError(cmd, fmt.Errorf("--status is not supported for --type %s (no status vocabulary)", typ))
			}
			if !ctxStatusInVocab(st, statusOverride) {
				exitWithError(cmd, fmt.Errorf("invalid status %q for type %s (use %s)", statusOverride, typ, ctxStatusVocab(st)))
			}
		}
		var categories []string
		if len(rawCategories) > 0 {
			if typ != ctxTypeAnalysis {
				exitWithError(cmd, fmt.Errorf("--category is only supported for --type analysis, got %q", typ))
			}
			catReg, catErr := loadCategoryRegister()
			if catErr != nil {
				catReg = &ctxCategoryRegister{Categories: map[string][]string{}, Aliases: map[string]string{}}
			}
			seenCat := map[string]bool{}
			for _, raw := range rawCategories {
				c := strings.TrimSpace(raw)
				if !ctxTopicSlugRegexp.MatchString(c) {
					exitWithError(cmd, fmt.Errorf("--category must be a kebab-case slug (lowercase alphanumeric and '-'), got %q", raw))
				}
				if canon, ok := catReg.canonical(c); ok {
					c = canon
				}
				if seenCat[c] {
					continue
				}
				seenCat[c] = true
				categories = append(categories, c)
			}
		}
		if noteType != "" {
			if typ != ctxTypeNotes {
				exitWithError(cmd, fmt.Errorf("--note-type is only supported for --type notes, got %q", typ))
			}
			if !ctxObjectiveRegexp.MatchString(noteType) {
				exitWithError(cmd, fmt.Errorf("--note-type must be a kebab-case slug (lowercase alphanumeric and '-'), got %q", noteType))
			}
		}
		force := getBoolFlag(cmd, "force", false)
		edit := getBoolFlag(cmd, "edit", false)
		numberOverride := getStringFlag(cmd, "number", false)
		body := getContextBody(cmd, args)
		created := contextNow().UTC().Format(time.RFC3339)

		project := ""
		if cfg, err := findProjectConfig(); err == nil && cfg != nil {
			project = cfg.Project
		}

		var path string
		var content string
		// Typed parent relation (plan→analysis): the child scalar and the
		// parent's reverse list are stamped once the content is built.
		var relParentPath, relChildUID string
		if typ == ctxTypeDecision {
			decNum := numberOverride
			if decNum == "" {
				var numerr error
				decNum, numerr = nextDecisionNumber()
				exitWithError(cmd, numerr)
			}
			if err := validateDecisionNumber(decNum); err != nil {
				exitWithError(cmd, err)
			}
			path = filepath.Join(sdtDecisionsDir, decNum+"-"+slug+".md")
			decStatus := statusOverride
			if decStatus == "" {
				decStatus, _ = ctxDefaultStatusFor(ctxTypeDecision)
			}
			content = contextDecisionFrontmatter(decNum, title, summary, project, created, decStatus)
			if len(sources) > 0 {
				content = injectReferenceList(content, ctxFrontmatterLinks, sources)
				content = injectReferenceList(content, ctxFrontmatterSources, sources)
			}
		} else {
			var err error
			path, err = contextPath(typ, slug, "", "", "")
			exitWithError(cmd, err)
			component := ""
			if typ == ctxTypeArchitecture || typ == ctxTypeBriefing {
				component = slug
			}
			content = contextFrontmatter(typ, title, summary, note, project, component, created, objective, slug, agent, role, noteType, statusOverride, topics, entities, categories)
			// Prior-art prefill (analyses only, opt-in): propose related
			// documents in the body and, with --prior-art-links, in `links`.
			if typ == ctxTypeAnalysis && getBoolFlag(cmd, "prior-art", false) {
				hits, perr := collectPriorArt(cmd, priorArtQuery(objective, title, topics), path, 8)
				if perr != nil {
					exitWithError(cmd, perr)
				}
				if sec := priorArtSection(hits); sec != "" {
					body = sec + "\n" + body
				}
				if getBoolFlag(cmd, "prior-art-links", false) {
					links := priorArtLinks(hits, 5)
					if len(links) > 0 {
						content = injectLinks(content, links)
					}
				}
			}
			if body == "" {
				body = contextDefaultBody(typ)
				if typ == ctxTypeTeaching && strings.HasPrefix(slug, ctxTeachingCasesPrefix) {
					body = "## Cases\n"
				}
			}
			// --source records the derivation in both `sources` and `links`
			// (never rewriting an existing block set by prior-art prefill).
			if len(sources) > 0 {
				content = injectReferenceList(content, ctxFrontmatterLinks, sources)
				content = injectReferenceList(content, ctxFrontmatterSources, sources)
			}
			// The ids are written on both halves, and the plan carries the item that
			// closes them: the analysis records why the work exists, the plan carries
			// the obligation while it runs.
			if len(todoIDs) > 0 {
				content = injectReferenceList(content, ctxFrontmatterTodos, todoIDs)
				if typ == ctxTypePlan {
					body += todoClosureSection(todoIDs)
				}
			}
		}

		// Stamp the typed parent id on the child and remember the parent so its
		// reverse list can be updated after the child is written.
		if parentKind := ctxParentKind(typ); parentKind != "" {
			if parentPath, parentUID := ctxSourceParent(content, parentKind); parentUID != "" {
				content, _ = stampChildParent(content, typ, parentUID)
				relParentPath = parentPath
				relChildUID = parseFrontmatterField(content, ctxFrontmatterUID)
			}
		}

		status := statusCreated
		var existing []byte
		if _, err := os.Stat(path); err == nil {
			if !force {
				exitWithError(cmd, fmt.Errorf("%s already exists (use --force to overwrite)", path))
			}
			existing, err = os.ReadFile(path) //#nosec G304 -- path resolved under context/
			exitWithError(cmd, err)
			status = statusUpdated
		} else if !os.IsNotExist(err) {
			exitWithError(cmd, err)
		}
		if body != "" {
			content += "\n" + strings.TrimRight(body, "\n") + "\n"
		}
		// Stamp checklist anchors on a new plan so `sdt context check` can
		// address its items by id from the start (F4).
		if typ == ctxTypePlan {
			content, _ = stampChecklistIDs(content)
		}

		// Everything above only reads: a dry run stops before the first write,
		// which also skips the TODO handoff, the parent link, --edit and
		// --reindex-lint.
		if getBoolFlag(cmd, "dry-run", false) {
			outputContextNew(cmd, contextNewResult{
				Path:    path,
				Type:    typ,
				Created: created,
				Project: project,
				Status:  status,
				DryRun:  true,
				Content: content,
			})
			return
		}

		var writeErr error
		if status == statusUpdated {
			writeErr = writeContextDocFile(path, existing, content)
		} else {
			writeErr = createContextDocFile(path, content)
		}
		if writeErr != nil {
			exitWithError(cmd, writeErr)
		}
		// An analysis explicitly takes ownership of its TODOs once the document
		// is persisted. Keep the IDs on the document so context todo done can
		// safely retry the handoff if updating the register fails here.
		if typ == ctxTypeAnalysis && len(todoIDs) > 0 {
			closeTodosFor(cmd, []string{path})
		}
		if relParentPath != "" {
			if err := linkChildToParent(relParentPath, relChildUID, ctxChildrenField(ctxParentKind(typ))); err != nil {
				exitWithError(cmd, err)
			}
		}

		if edit {
			if err := contextRunEditor(path); err != nil {
				exitWithError(cmd, err)
			}
		}

		result := contextNewResult{
			Path:    path,
			Type:    typ,
			Created: created,
			Project: project,
			Status:  status,
		}
		var validationErr error
		if getBoolFlag(cmd, "reindex-lint", false) {
			report, err := runContextReindexLint(cmd)
			report.DocumentPath = path
			result.Validation = &report
			validationErr = err
		}
		outputContextNew(cmd, result)
		exitWithError(cmd, validationErr)
	},
}

// ── context list ───────────────────────────────────────────────────────────────
