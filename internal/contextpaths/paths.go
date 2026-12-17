// Package contextpaths owns the canonical project-root-relative context paths.
package contextpaths

const (
	Root             = "context"
	Analysis         = Root + "/analysis"
	Assets           = Root + "/assets"
	AssetFigures     = Assets + "/figures"
	Architecture     = Root + "/architecture"
	Briefing         = Root + "/briefing"
	Decisions        = Root + "/decisions"
	Ingestion        = Root + "/ingestion"
	IngestionRuns    = Ingestion + "/runs"
	Instructions     = Root + "/instructions"
	Learning         = Root + "/learning"
	Teaching         = Root + "/teaching"
	TeachingCases    = Teaching + "/cases"
	LearningEvals    = Learning + "/evals"
	LearningPractice = Learning + "/practice"
	Notes            = Root + "/notes"
	Objectives       = Root + "/objectives"
	Plan             = Root + "/plan"
	Prompts          = Root + "/prompts"
	Proposals        = Root + "/proposals"
	Questions        = Root + "/questions"
	Refs             = Root + "/.refs"
	LegacyRefs       = Root + "/refs"
	Research         = Root + "/research"
	Renders          = Root + "/renders"
	TechnicalRenders = Renders + "/technical"
	Roles            = Root + "/roles"
	Scripts          = Root + "/scripts"
	Sources          = Root + "/sources"
	Tasks            = Root + "/tasks"
	Tmp              = Root + "/.tmp"
	LegacyTmp        = Root + "/tmp"
	Trash            = Root + "/.trash"
	LegacyTrash      = Root + "/trash"
	Wiki             = Root + "/wiki"
	SDTDocs          = Root + "/sdtdocs"
	Worklog          = Root + "/worklog"
	MaterialRenders  = Renders + "/materials"
	Diagrams         = Root + "/diagrams"
	LegacyPlans      = Root + "/plans"
)

// All returns the canonical context paths in stable order for parity checks.
func All() []string {
	return []string{
		Root, Analysis, Architecture, Assets, AssetFigures, Briefing, Decisions,
		Diagrams, Ingestion, IngestionRuns, Instructions, Learning, LearningEvals, LearningPractice, LegacyPlans,
		LegacyRefs, LegacyTmp, LegacyTrash, MaterialRenders, Notes, Plan, Prompts,
		Objectives, Proposals, Questions, Refs, Research, Renders, Roles, Scripts, SDTDocs,
		Sources, Tasks, TechnicalRenders, Teaching, TeachingCases, Tmp, Trash, Wiki, Worklog,
	}
}
