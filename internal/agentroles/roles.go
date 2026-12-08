// Package agentroles owns the closed role identifiers accepted by ACP task configuration.
package agentroles

const (
	ProjectManager = "pm"
	Backend        = "backend"
	Frontend       = "frontend"
	Architect      = "architect"
	Reviewer       = "reviewer"
	Quality        = "qa"
	DevOps         = "devops"
	Documentation  = "docs"
	Editor         = "editor"
)

var slugs = [...]string{ProjectManager, Backend, Frontend, Architect, Reviewer, Quality, DevOps, Documentation, Editor}

func Contains(slug string) bool {
	for _, candidate := range slugs {
		if candidate == slug {
			return true
		}
	}
	return false
}

func Slugs() []string { return append([]string(nil), slugs[:]...) }
