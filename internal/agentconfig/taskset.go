package agentconfig

import (
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sandrolain/sdt/internal/contextpaths"
	"time"

	"github.com/sandrolain/sdt/internal/agentroles"
)

const TaskSetSchemaVersion = 1

type TaskSet struct {
	SchemaVersion    int                        `json:"schema_version" yaml:"schema_version"`
	Limits           TaskSetLimits              `json:"limits" yaml:"limits"`
	PermissionPolicy []DelegationPermissionRule `json:"permission_policy,omitempty" yaml:"permission_policy,omitempty"`
	Source           *TaskSetSource             `json:"source,omitempty" yaml:"source,omitempty"`
	AgentContext     []PlanSnapshotFile         `json:"agent_context,omitempty" yaml:"agent_context,omitempty"`
	Tasks            []TaskSetTask              `json:"tasks" yaml:"tasks"`
}

type TaskSetLimits struct {
	MaxParallel int    `json:"max_parallel" yaml:"max_parallel"`
	MaxAttempts int    `json:"max_attempts" yaml:"max_attempts"`
	MaxDuration string `json:"max_duration" yaml:"max_duration"`
}

type TaskSetTask struct {
	ID           string   `json:"id" yaml:"id"`
	Role         string   `json:"role" yaml:"role"`
	Brief        string   `json:"brief" yaml:"brief"`
	Capabilities []string `json:"capabilities,omitempty" yaml:"capabilities,omitempty"`
	DependsOn    []string `json:"depends_on,omitempty" yaml:"depends_on,omitempty"`
}

// NormalizeTaskSet validates the approved mandate and gives its unordered lists
// a stable representation before revision hashing or persistence.
func NormalizeTaskSet(set TaskSet) (TaskSet, error) {
	if set.SchemaVersion != TaskSetSchemaVersion {
		return TaskSet{}, fmt.Errorf("task set schema_version must be %d", TaskSetSchemaVersion)
	}
	if err := normalizeTaskSetLimits(&set.Limits); err != nil {
		return TaskSet{}, err
	}
	if err := validatePermissionPolicy(set.PermissionPolicy); err != nil {
		return TaskSet{}, fmt.Errorf("task set permission_policy: %w", err)
	}
	if err := validateTaskSetSource(set.Source); err != nil {
		return TaskSet{}, err
	}
	if _, err := ValidateAgentContextFiles(set.AgentContext); err != nil {
		return TaskSet{}, err
	}
	if err := normalizeTaskSetTasks(set.Tasks); err != nil {
		return TaskSet{}, err
	}
	sort.Slice(set.PermissionPolicy, func(i, j int) bool {
		a, b := set.PermissionPolicy[i], set.PermissionPolicy[j]
		return strings.Join([]string{a.Capability, a.Operation, a.Scope}, "\x00") < strings.Join([]string{b.Capability, b.Operation, b.Scope}, "\x00")
	})
	sort.Slice(set.AgentContext, func(i, j int) bool { return set.AgentContext[i].Path < set.AgentContext[j].Path })
	return set, nil
}

func validateTaskSetSource(source *TaskSetSource) error {
	if source == nil {
		return nil
	}
	if strings.TrimSpace(source.Project) == "" || strings.TrimSpace(source.Group) == "" {
		return fmt.Errorf("task set source project and group are required")
	}
	if !safeSnapshotPath(source.Plan) || !strings.HasPrefix(filepath.ToSlash(source.Plan), contextpaths.Plan+"/") {
		return fmt.Errorf("task set source plan must be a project-relative context/plan path")
	}
	if len(source.Revision) != 64 {
		return fmt.Errorf("task set source revision must be a SHA-256 digest")
	}
	if _, err := hex.DecodeString(source.Revision); err != nil {
		return fmt.Errorf("task set source revision must be a SHA-256 digest")
	}
	return nil
}

func normalizeTaskSetLimits(limits *TaskSetLimits) error {
	if limits.MaxParallel < 1 {
		return fmt.Errorf("task set limits.max_parallel must be positive")
	}
	if limits.MaxAttempts < 1 {
		return fmt.Errorf("task set limits.max_attempts must be positive")
	}
	duration, err := time.ParseDuration(limits.MaxDuration)
	if err != nil || duration <= 0 {
		return fmt.Errorf("task set limits.max_duration must be a positive duration")
	}
	limits.MaxDuration = duration.String()
	return nil
}

func normalizeTaskSetTasks(tasks []TaskSetTask) error {
	if len(tasks) == 0 || len(tasks) > 500 {
		return fmt.Errorf("task set must contain between 1 and 500 tasks")
	}
	ids := make(map[string]struct{}, len(tasks))
	for i := range tasks {
		task := &tasks[i]
		task.ID = strings.TrimSpace(task.ID)
		task.Role = strings.TrimSpace(task.Role)
		task.Brief = strings.TrimSpace(task.Brief)
		if !safeTaskSetID(task.ID) {
			return fmt.Errorf("task set task id %q must use 1-80 letters, digits, underscores, or hyphens", task.ID)
		}
		if _, exists := ids[task.ID]; exists {
			return fmt.Errorf("task set repeats task id %q", task.ID)
		}
		ids[task.ID] = struct{}{}
		if !agentroles.Contains(task.Role) {
			return fmt.Errorf("task set task %q uses unknown role %q", task.ID, task.Role)
		}
		if task.Brief == "" {
			return fmt.Errorf("task set task %q requires a brief", task.ID)
		}
		if err := normalizeUniqueStrings(&task.Capabilities, "capability", task.ID, false); err != nil {
			return err
		}
		if err := normalizeUniqueStrings(&task.DependsOn, "dependency", task.ID, true); err != nil {
			return err
		}
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].ID < tasks[j].ID })
	for _, task := range tasks {
		for _, dependency := range task.DependsOn {
			if _, exists := ids[dependency]; !exists {
				return fmt.Errorf("task set task %q depends on unknown task %q", task.ID, dependency)
			}
			if dependency == task.ID {
				return fmt.Errorf("task set task %q cannot depend on itself", task.ID)
			}
		}
	}
	if err := validateTaskSetAcyclic(tasks); err != nil {
		return err
	}
	return nil
}

func normalizeUniqueStrings(values *[]string, label, taskID string, allowEmpty bool) error {
	seen := make(map[string]struct{}, len(*values))
	for i := range *values {
		(*values)[i] = strings.TrimSpace((*values)[i])
		value := (*values)[i]
		if value == "" && !allowEmpty {
			return fmt.Errorf("task set task %q has an empty %s", taskID, label)
		}
		if _, exists := seen[value]; exists {
			return fmt.Errorf("task set task %q repeats %s %q", taskID, label, value)
		}
		seen[value] = struct{}{}
	}
	sort.Strings(*values)
	return nil
}

func safeTaskSetID(value string) bool {
	if len(value) < 1 || len(value) > 80 {
		return false
	}
	for _, char := range value {
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

func validateTaskSetAcyclic(tasks []TaskSetTask) error {
	dependencies := make(map[string][]string, len(tasks))
	for _, task := range tasks {
		dependencies[task.ID] = task.DependsOn
	}
	state := make(map[string]uint8, len(tasks))
	var visit func(string) error
	visit = func(id string) error {
		switch state[id] {
		case 1:
			return fmt.Errorf("task set dependency cycle includes task %q", id)
		case 2:
			return nil
		}
		state[id] = 1
		for _, dependency := range dependencies[id] {
			if err := visit(dependency); err != nil {
				return err
			}
		}
		state[id] = 2
		return nil
	}
	for _, task := range tasks {
		if err := visit(task.ID); err != nil {
			return err
		}
	}
	return nil
}
