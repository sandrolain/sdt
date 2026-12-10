//go:build unix

package agentcli

import (
	"fmt"
	"path/filepath"

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/sandrolain/sdt/internal/projectconfig"
)

type coordinatorProjectConfig struct {
	Project     string                       `yaml:"project"`
	Group       string                       `yaml:"group"`
	Agent       coordinatorAgentConfig       `yaml:"agent"`
	Delegation  agentconfig.DelegationConfig `yaml:"delegation"`
	Coordinator coordinatorScheduleConfig    `yaml:"coordinator"`
}

type coordinatorAgentConfig struct {
	Command []string `yaml:"command"`
	Model   string   `yaml:"model"`
	Models  []string `yaml:"models"`
}

type coordinatorScheduleConfig struct {
	Schedules []coordinatorSchedule `yaml:"schedules"`
}

type coordinatorSchedule struct {
	ID      string `yaml:"id"`
	Plan    string `yaml:"plan"`
	Phase   string `yaml:"phase"`
	WorkID  string `yaml:"work_id"`
	Role    string `yaml:"role"`
	DueAt   string `yaml:"due_at"`
	Every   string `yaml:"every"`
	Expires string `yaml:"expires"`
}

func loadCoordinatorProject(start string) (*coordinatorProjectConfig, string, error) {
	root, err := projectconfig.FindRoot(start)
	if err != nil {
		return nil, "", fmt.Errorf("coordinator service requires a valid project .sdt.yaml: %w", err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, "", err
	}
	var config coordinatorProjectConfig
	if err := projectconfig.Load(root, &config); err != nil {
		return nil, "", err
	}
	if config.Project == "" || config.Group == "" {
		return nil, "", fmt.Errorf("coordinator service requires project and group in .sdt.yaml")
	}
	return &config, root, nil
}

func coordinatorStore(root string) *delegation.Store {
	return delegation.NewOrchestrationStore(root)
}
