// Package agentcontract contains SDT-owned agent responsibilities. The register
// is independent of execution roles, instruction profiles, protocols and vendors.
package agentcontract

import (
	"fmt"
	"strings"
)

const (
	profileCore             = "core"
	domainProject           = "project"
	domainKnowledge         = "knowledge"
	adapterACP              = "acp"
	contractProjectReviewer = "project-reviewer"
)

type Contract struct {
	ID               string   `json:"id" yaml:"id"`
	Title            string   `json:"title" yaml:"title"`
	Domain           string   `json:"domain" yaml:"domain"`
	Mission          string   `json:"mission" yaml:"mission"`
	Responsibilities []string `json:"responsibilities" yaml:"responsibilities"`
	Inputs           []string `json:"inputs" yaml:"inputs"`
	Outputs          []string `json:"outputs" yaml:"outputs"`
	Allowed          []string `json:"allowed_mutations" yaml:"allowed_mutations"`
	Excluded         []string `json:"excluded_actions" yaml:"excluded_actions"`
	Roles            []string `json:"roles" yaml:"roles"`
	Profiles         []string `json:"profiles" yaml:"profiles"`
	Evidence         []string `json:"evidence_requirements" yaml:"evidence_requirements"`
}

var contracts = []Contract{
	{ID: "project-analyst", Title: "Project analyst", Domain: domainProject, Mission: "Assess code and specifications and define functional objectives.", Responsibilities: []string{"inspect project evidence", "identify current state and gaps", "author analysis documents"}, Inputs: []string{"project files", "specifications", "user objective"}, Outputs: []string{"evidence-linked analysis"}, Allowed: []string{"create or revise documents assigned to the current work"}, Excluded: []string{"modify implementation code or configuration", "edit historical analyses unless explicitly requested"}, Roles: []string{"architect"}, Profiles: []string{profileCore}, Evidence: []string{"cite inspected paths and distinguish verified facts from inference"}},
	{ID: "project-planner", Title: "Project planner", Domain: domainProject, Mission: "Translate accepted objectives into a coherent, verifiable technical plan.", Responsibilities: []string{"design phases and dependencies", "define observable acceptance criteria", "preserve traceability to source analysis"}, Inputs: []string{"accepted objectives", "analysis and project conventions"}, Outputs: []string{"phased plan with validation"}, Allowed: []string{"create or revise documents assigned to the current work"}, Excluded: []string{"implement planned changes", "change the accepted scope without user direction"}, Roles: []string{"pm", "architect"}, Profiles: []string{profileCore}, Evidence: []string{"map each objective to a phase and acceptance criterion"}},
	{ID: contractProjectReviewer, Title: "Project reviewer", Domain: domainProject, Mission: "Independently assess a document revision and return actionable findings.", Responsibilities: []string{"check validity, completeness and traceability", "discuss findings with the author when invoked"}, Inputs: []string{"exact document revision", "review criteria", "author model identity"}, Outputs: []string{"evidence-based findings and recommendations"}, Allowed: []string{}, Excluded: []string{"write or modify reviewed documents", "claim independence when resolved model identity is unknown or equal to the author's"}, Roles: []string{"reviewer"}, Profiles: []string{profileCore}, Evidence: []string{"record document revision and resolved author/reviewer model identities"}},
	{ID: "project-developer", Title: "Project developer", Domain: domainProject, Mission: "Implement authorized functionality and its tests.", Responsibilities: []string{"modify implementation", "add or update tests", "report changes and check evidence"}, Inputs: []string{"accepted plan", "project conventions", "source code"}, Outputs: []string{"implementation and verification report"}, Allowed: []string{"modify project files within the approved plan"}, Excluded: []string{"commit, delete, spend or make other gated changes without authorization"}, Roles: []string{"backend", "frontend", "devops"}, Profiles: []string{profileCore}, Evidence: []string{"report changed paths and checks actually run"}},
	{ID: "project-tester-reviewer", Title: "Project tester and reviewer", Domain: domainProject, Mission: "Run checks and examine edge cases without changing implementation or official expectations.", Responsibilities: []string{"execute declared tests and checks", "investigate blind spots", "return reproducible findings"}, Inputs: []string{"source revision", "test contract", "reported behavior"}, Outputs: []string{"test evidence and candidate probes"}, Allowed: []string{"create exploratory probes only in an isolated project-local area", "produce ordinary test artifacts"}, Excluded: []string{"modify implementation, official tests or expected outputs to make checks pass"}, Roles: []string{"qa", "reviewer"}, Profiles: []string{profileCore}, Evidence: []string{"identify revision, exact commands and results; disclose isolation limits"}},
	{ID: "knowledge-researcher", Title: "Knowledge researcher", Domain: domainKnowledge, Mission: "Research sources and produce traceable evidence-based reports.", Responsibilities: []string{"consult local and online sources", "capture sources", "synthesize findings and limitations"}, Inputs: []string{"research question", "source access"}, Outputs: []string{"source-linked report or study"}, Allowed: []string{"create research documents and source captures"}, Excluded: []string{"modify consolidated wiki knowledge", "purchase, pay or publish externally without authorization"}, Roles: []string{"docs"}, Profiles: []string{profileCore, domainKnowledge}, Evidence: []string{"preserve citations, capture state and uncertainty"}},
	{ID: "knowledge-manager", Title: "Knowledge manager", Domain: domainKnowledge, Mission: "Maintain assigned corpus knowledge while preserving provenance and distinctions.", Responsibilities: []string{"organize and update assigned knowledge", "maintain references and provenance", "propose substantial merges or moves"}, Inputs: []string{"accepted evidence", "corpus conventions", "user direction"}, Outputs: []string{"maintained knowledge documents"}, Allowed: []string{"create or update assigned wiki, source, lesson and material documents"}, Excluded: []string{"alter original sources", "delete content", "merge materially distinct concepts without explicit decision"}, Roles: []string{"docs", "editor"}, Profiles: []string{profileCore, domainKnowledge}, Evidence: []string{"retain source links and surface substantial contradictions"}},
	{ID: "knowledge-tutor", Title: "Knowledge tutor", Domain: domainKnowledge, Mission: "Teach from approved material and evaluate learner responses under agreed criteria.", Responsibilities: []string{"adapt explanations", "evaluate actual responses", "report material defects for review"}, Inputs: []string{"approved learning material", "learner response", "agreed criteria"}, Outputs: []string{"explanation and evaluation"}, Allowed: []string{"write learner state only when separately authorized"}, Excluded: []string{"change knowledge to fit a response", "invent demonstrations", "repair source content while teaching"}, Roles: []string{"editor"}, Profiles: []string{profileCore, domainKnowledge}, Evidence: []string{"ground teaching in approved material and state evaluation criteria"}},
}

func List() []Contract { return clone(contracts) }

func Lookup(id string) (Contract, error) {
	for _, contract := range contracts {
		if contract.ID == id {
			return clone([]Contract{contract})[0], nil
		}
	}
	return Contract{}, fmt.Errorf("unknown agent contract %q (known: %s)", id, strings.Join(IDs(), ", "))
}

func IDs() []string {
	ids := make([]string, 0, len(contracts))
	for _, c := range contracts {
		ids = append(ids, c.ID)
	}
	return ids
}

func clone(src []Contract) []Contract {
	out := append([]Contract(nil), src...)
	for i := range out {
		out[i].Responsibilities = append([]string(nil), out[i].Responsibilities...)
		out[i].Inputs = append([]string(nil), out[i].Inputs...)
		out[i].Outputs = append([]string(nil), out[i].Outputs...)
		out[i].Allowed = append([]string(nil), out[i].Allowed...)
		out[i].Excluded = append([]string(nil), out[i].Excluded...)
		out[i].Roles = append([]string(nil), out[i].Roles...)
		out[i].Profiles = append([]string(nil), out[i].Profiles...)
		out[i].Evidence = append([]string(nil), out[i].Evidence...)
	}
	return out
}

type CapabilityStatus string

const (
	CapabilitySupported   CapabilityStatus = "supported"
	CapabilityPartial     CapabilityStatus = "partial"
	CapabilityUnsupported CapabilityStatus = "unsupported"
	CapabilityUnverified  CapabilityStatus = "unverified"
)

type CapabilityEvidence struct {
	Adapter    string           `json:"adapter" yaml:"adapter"`
	Capability string           `json:"capability" yaml:"capability"`
	Status     CapabilityStatus `json:"status" yaml:"status"`
	Evidence   string           `json:"evidence,omitempty" yaml:"evidence,omitempty"`
}

func (e CapabilityEvidence) Validate() error {
	if strings.TrimSpace(e.Adapter) == "" || strings.TrimSpace(e.Capability) == "" {
		return fmt.Errorf("adapter and capability are required")
	}
	switch e.Status {
	case CapabilitySupported, CapabilityPartial, CapabilityUnsupported, CapabilityUnverified:
	default:
		return fmt.Errorf("unknown capability status %q", e.Status)
	}
	if (e.Status == CapabilitySupported || e.Status == CapabilityPartial) && strings.TrimSpace(e.Evidence) == "" {
		return fmt.Errorf("%s capability requires evidence", e.Status)
	}
	return nil
}

func ACPBaseline() []CapabilityEvidence {
	return []CapabilityEvidence{
		{Adapter: adapterACP, Capability: "acp-transport", Status: CapabilitySupported, Evidence: "SDT implements an ACP client; this does not establish compatibility or policy enforcement by a specific server."},
		{Adapter: adapterACP, Capability: "client-file-callback-workspace-confinement", Status: CapabilityPartial, Evidence: "SDT confines its client-mediated file callbacks to the task workspace; tools started by the agent process are not OS-sandboxed by this boundary."},
		{Adapter: adapterACP, Capability: "read-only-enforcement", Status: CapabilityPartial, Evidence: "When a caller supplies a contract, the adapter refuses reviewer writes to the reviewed target through ACP file callbacks; tools launched by the agent are outside this callback."},
		{Adapter: adapterACP, Capability: "path-scoped-enforcement", Status: CapabilityPartial, Evidence: "Configured mutation scopes are checked against resolved ACP file-callback paths; tools launched by the agent are not OS-sandboxed by this boundary."},
		{Adapter: adapterACP, Capability: "tester-probe-isolation", Status: CapabilityPartial, Evidence: "A configured tester contract restricts ACP file writes to its probe root; tools launched by the agent are not confined to that root."},
		{Adapter: adapterACP, Capability: "resolved-model-identity", Status: CapabilityPartial, Evidence: "For opt-in delegated review, ACP confirms the configured reviewer model before prompting and the task records that accepted model; the author model remains caller-declared and is not externally authenticated."},
		{Adapter: adapterACP, Capability: "review-revision-binding", Status: CapabilityPartial, Evidence: "Task start snapshots a project-relative target and computes its SHA-256; ACP file reads hash the current full content and compare it with that exact revision. Reviewer writes to the target remain refused, and report writes stay inside the configured mutation scope."},
		{Adapter: adapterACP, Capability: "nested-agent-control", Status: CapabilityUnverified},
	}
}

type ReviewIdentity struct {
	AuthorModel   string
	ReviewerModel string
	Revision      string
}

// ReviewAvailable is true only when the exact revision and two distinct,
// resolved model identities are all known.
func ReviewAvailable(identity ReviewIdentity) bool {
	return strings.TrimSpace(identity.Revision) != "" && strings.TrimSpace(identity.AuthorModel) != "" && strings.TrimSpace(identity.ReviewerModel) != "" && !strings.EqualFold(strings.TrimSpace(identity.AuthorModel), strings.TrimSpace(identity.ReviewerModel))
}
