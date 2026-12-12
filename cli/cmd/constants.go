package cmd

import "github.com/sandrolain/sdt/internal/agentroles"

const (
	// Subcommand names used in multiple command files.
	cmdDec     = "dec"
	cmdReplace = "replace"
	cmdVerify  = "verify"
	cmdValid   = "valid"

	// Type identifiers shared by config and schema commands.
	affirmativeYes               = "yes"
	materialReviewRecorded       = "recorded"
	materialReviewNotRun         = "not run"
	materialTechnicalSourceCheck = "source-check"
	materialStatusClean          = "clean"
	materialRoleReader           = "reader"
	materialRoleCritic           = "critic"
	cmdExtract                   = "extract"
	typeString                   = "string"
	typeInt                      = "int"
	typeStringArray              = "stringArray"

	// PEM block type headers.
	pemTypeRSAPrivateKey = "RSA PRIVATE KEY"
	pemTypePrivateKey    = "PRIVATE KEY"
	pemTypePublicKey     = "PUBLIC KEY"

	// cmdNameHTTP is the `Use:` token two commands share: `sdt http` and
	// `sdt time http`. Named once so the same token is not three string literals.
	cmdNameHTTP = "http"

	// SDT project config file name.
	sdtConfigFile = ".sdt.yaml"

	// context/ working directory layout created by sdt init.
	sdtWorkDir         = "context"
	readmeFile         = "README.md"
	sdtPlanDir         = "context/plan"
	sdtAnalysisDir     = "context/analysis"
	sdtWorklogDir      = "context/worklog"
	sdtNotesDir        = "context/notes"
	sdtTasksDir        = "context/tasks"
	sdtTmpDir          = "context/.tmp"
	sdtTrashDir        = "context/.trash"
	sdtDocsDir         = "context/sdtdocs"
	sdtDocsReadme      = "context/sdtdocs/README.md"
	sdtInstrDir        = "context/instructions"
	sdtWorkReadme      = "context/README.md"
	sdtContextIndex    = "context/index.md"
	sdtArchitectureDir = "context/architecture"
	sdtDecisionsDir    = "context/decisions"
	sdtQuestionsDir    = "context/questions"
	sdtProposalsDir    = "context/proposals"
	sdtPromptsDir      = "context/prompts"
	sdtResearchDir     = "context/research"
	sdtScriptsDir      = "context/scripts"
	sdtRolesDir        = "context/roles"
	sdtScriptsIndex    = "context/scripts/index.md"
	sdtWikiDir         = "context/wiki"
	sdtLearningDir     = "context/learning"
	sdtBriefingDir     = "context/briefing"
	sdtSourcesDir      = "context/sources"
	sdtIngestionDir    = "context/ingestion"
	sdtRefsDir         = "context/.refs"
	sdtConvertedDir    = "context/.refs/converted"

	// The tagged section names in AGENTS.md.
	agentSectionNameInstructions = "instructions"
	agentSectionNameProject      = "project"

	// verbResume is the shared Use: token of the resume verbs.
	verbResume = "resume"

	// File result statuses.
	statusCreated  = "created"
	statusSkipped  = "skipped"
	statusError    = "error"
	statusWritten  = "written"
	statusUpdated  = "updated"
	statusRemoved  = "removed"
	statusArchived = "archived"
	statusDryRun   = "dry-run"

	// Document statuses.
	statusPostponed = "postponed"
	statusRejected  = "rejected"

	// Cobra command Use strings shared across files.
	useInit         = "init"
	useList         = "list"
	useShow         = "show"
	useCheck        = "check"
	cmdDocs         = "docs"
	useDoneID       = "done <id>"
	useAgent        = "agent"
	inputStringFlag = "input"
	inputBase64Flag = "inb64"

	// Role slugs, the closed register namespace. Kept as constants so the same
	// literal is never repeated across register/templates/derivation.
	roleSlugPM        = agentroles.ProjectManager
	roleSlugBackend   = agentroles.Backend
	roleSlugFrontend  = agentroles.Frontend
	roleSlugArchitect = agentroles.Architect
	roleSlugReviewer  = agentroles.Reviewer
	roleSlugQA        = agentroles.Quality
	roleSlugDevops    = agentroles.DevOps
	roleSlugDocs      = agentroles.Documentation
	roleSlugEditor    = agentroles.Editor

	// Context work file task status values.
	taskStatusTodo      = "todo"
	taskStatusDone      = "done"
	taskStatusWip       = "wip"
	taskStatusBlocked   = "blocked"
	taskStatusBlock     = "block"
	ctxFrontmatterDelim = "---"

	// Context work file frontmatter keys. These name the same field wherever it
	// is read, written, linted or used as a query term, so a single literal per
	// key keeps the field name from drifting between those call sites.
	ctxFrontmatterKind        = "kind"
	ctxFrontmatterNumber      = "number"
	ctxFrontmatterObjective   = "objective"
	ctxFrontmatterTopics      = "topics"
	ctxFrontmatterAgent       = "agent"
	ctxFrontmatterContradicts = "contradicts"

	// Reverse parent→children list fields complementing ctxKeyAnalysisID and
	// ctxKeyPlanID.
	ctxKeyPlansIDs = "plans_ids"
	ctxKeyTasksIDs = "tasks_ids"

	// ctxBackfillVerb names the one-shot backfill subcommand shared by the uid,
	// relations and checklist command groups.
	ctxBackfillVerb = "backfill"

	// Task FILE frontmatter status values (tasks.md contract). At least three
	// states are always available: pending (to work on), in-progress,
	// completed; archived closes the file. `active` is the legacy value
	// accepted by lint for pre-change task files.
	taskFileStatusPending    = "pending"
	taskFileStatusInProgress = "in-progress"
	taskFileStatusCompleted  = "completed"
	taskFileStatusArchived   = "archived"
	taskFileStatusLegacy     = "active"

	// Frontmatter provenance keys recorded by a state-mutating command when the
	// matching --agent/--model/--session flag is given (F20).
	ctxFieldAgent   = "agent"
	ctxFieldModel   = "model"
	ctxFieldSession = "session"

	// Open-questions file status values (questions.md contract). `active` is
	// the legacy value; the three intermediate states mature the register, and
	// `resolved` is terminal. A question is "unresolved" for any status except
	// resolved.
	questionStatusResolved      = "resolved"
	questionStatusInvestigating = "investigating"
	questionStatusBlocked       = "blocked"
	questionStatusDeferred      = "deferred"

	// Canonical string literal for boolean-flag defaults.
	flagValueFalse = "false"
)
