package agentconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

const PlanSnapshotSchemaVersion = 1

type PlanSnapshot struct {
	SchemaVersion int                `json:"schema_version" yaml:"schema_version"`
	Source        PlanSnapshotSource `json:"source" yaml:"source"`
	Files         []PlanSnapshotFile `json:"files" yaml:"files"`
	Items         []PlanSnapshotItem `json:"items" yaml:"items"`
}

type PlanSnapshotSource struct {
	Project  string `json:"project" yaml:"project"`
	Group    string `json:"group" yaml:"group"`
	Plan     string `json:"plan" yaml:"plan"`
	Revision string `json:"revision" yaml:"revision"`
}

type PlanSnapshotFile struct {
	Path   string `json:"path" yaml:"path"`
	SHA256 string `json:"sha256" yaml:"sha256"`
}

type PlanSnapshotItem struct {
	ID          string `json:"id" yaml:"id"`
	Source      string `json:"source" yaml:"source"`
	ChecklistID string `json:"checklist_id" yaml:"checklist_id"`
	Phase       string `json:"phase,omitempty" yaml:"phase,omitempty"`
	Text        string `json:"text" yaml:"text"`
	Status      string `json:"status" yaml:"status"`
}

type TaskSetSource struct {
	Project  string `json:"project" yaml:"project"`
	Group    string `json:"group" yaml:"group"`
	Plan     string `json:"plan" yaml:"plan"`
	Revision string `json:"revision" yaml:"revision"`
}

// ValidatePlanSnapshot checks the versioned export shape and its content-derived
// identities before the corpus-independent agent imports any work from it.
func ValidatePlanSnapshot(snapshot PlanSnapshot) error {
	if snapshot.SchemaVersion != PlanSnapshotSchemaVersion {
		return fmt.Errorf("plan snapshot schema_version must be %d", PlanSnapshotSchemaVersion)
	}
	if err := validateSnapshotIdentity(snapshot.Source); err != nil {
		return err
	}
	fileSet, err := validateSnapshotFiles(snapshot.Source, snapshot.Files)
	if err != nil {
		return err
	}
	return validateSnapshotItems(snapshot.Source, fileSet, snapshot.Items)
}

func validateSnapshotIdentity(source PlanSnapshotSource) error {
	if strings.TrimSpace(source.Project) == "" || strings.TrimSpace(source.Group) == "" {
		return fmt.Errorf("plan snapshot source project and group are required")
	}
	if !safeSnapshotPath(source.Plan) || !strings.HasPrefix(filepath.ToSlash(source.Plan), "context/plan/") {
		return fmt.Errorf("plan snapshot source plan must be a project-relative context/plan path")
	}
	if !validSnapshotDigest(source.Revision) {
		return fmt.Errorf("plan snapshot source revision must be a SHA-256 digest")
	}
	return nil
}

func validateSnapshotFiles(source PlanSnapshotSource, input []PlanSnapshotFile) (map[string]struct{}, error) {
	if len(input) == 0 {
		return nil, fmt.Errorf("plan snapshot must include source file digests")
	}
	files := append([]PlanSnapshotFile(nil), input...)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	fileSet := make(map[string]struct{}, len(files))
	for i, file := range files {
		path := filepath.ToSlash(file.Path)
		validLocation := strings.HasPrefix(path, "context/plan/") || strings.HasPrefix(path, "context/tasks/")
		if !safeSnapshotPath(file.Path) || !validLocation {
			return nil, fmt.Errorf("plan snapshot source file %q has an invalid path", file.Path)
		}
		if i > 0 && files[i-1].Path == file.Path {
			return nil, fmt.Errorf("plan snapshot repeats source file %q", file.Path)
		}
		if !validSnapshotDigest(file.SHA256) {
			return nil, fmt.Errorf("plan snapshot source file %q has an invalid SHA-256 digest", file.Path)
		}
		fileSet[file.Path] = struct{}{}
	}
	if _, ok := fileSet[source.Plan]; !ok {
		return nil, fmt.Errorf("plan snapshot source files omit the plan document")
	}
	if got := PlanSnapshotRevision(source.Project, source.Group, source.Plan, files); got != source.Revision {
		return nil, fmt.Errorf("plan snapshot source revision does not match its file digests")
	}
	return fileSet, nil
}

func validateSnapshotItems(source PlanSnapshotSource, fileSet map[string]struct{}, items []PlanSnapshotItem) error {
	if len(items) == 0 {
		return fmt.Errorf("plan snapshot contains no checklist items")
	}
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if _, ok := fileSet[item.Source]; !ok {
			return fmt.Errorf("plan snapshot item %q references an unlisted source file", item.ID)
		}
		if !safeTaskSetID(item.ID) || item.ID != PlanSnapshotItemID(source.Project, source.Group, item.Source, item.ChecklistID) {
			return fmt.Errorf("plan snapshot item %q has an invalid stable identity", item.ID)
		}
		if !strings.HasPrefix(item.ChecklistID, "c") || len(item.ChecklistID) < 2 {
			return fmt.Errorf("plan snapshot item %q has no checklist anchor", item.ID)
		}
		if strings.TrimSpace(item.Text) == "" {
			return fmt.Errorf("plan snapshot item %q has empty text", item.ID)
		}
		if err := validateSnapshotItemStatus(item); err != nil {
			return err
		}
		if _, exists := seen[item.ID]; exists {
			return fmt.Errorf("plan snapshot repeats item ID %q", item.ID)
		}
		seen[item.ID] = struct{}{}
	}
	return nil
}

func validateSnapshotItemStatus(item PlanSnapshotItem) error {
	switch item.Status {
	case "todo", "wip", "blocked", "done":
		return nil
	default:
		return fmt.Errorf("plan snapshot item %q has an invalid status", item.ID)
	}
}

func validSnapshotDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func PlanSnapshotItemID(project, group, source, checklistID string) string {
	content := strings.Join([]string{project, group, filepath.ToSlash(source), checklistID}, "\x00")
	digest := sha256.Sum256([]byte(content))
	return "plan-" + hex.EncodeToString(digest[:])
}

func PlanSnapshotRevision(project, group, plan string, files []PlanSnapshotFile) string {
	ordered := append([]PlanSnapshotFile(nil), files...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Path < ordered[j].Path })
	content, err := json.Marshal(struct {
		SchemaVersion int                `json:"schema_version"`
		Project       string             `json:"project"`
		Group         string             `json:"group"`
		Plan          string             `json:"plan"`
		Files         []PlanSnapshotFile `json:"files"`
	}{PlanSnapshotSchemaVersion, project, group, filepath.ToSlash(plan), ordered})
	if err != nil {
		panic(err)
	}
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:])
}

func safeSnapshotPath(value string) bool {
	if strings.TrimSpace(value) == "" || filepath.IsAbs(value) || strings.Contains(value, "\\") {
		return false
	}
	clean := filepath.ToSlash(filepath.Clean(value))
	return clean == value && clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}
