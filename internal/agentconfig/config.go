// Package agentconfig decodes and validates the ACP agent settings shared by sdt and sdtagent.
package agentconfig

type DelegationConfig struct {
	Agents           []DelegationAgentConfig    `json:"agents,omitempty" yaml:"agents"`
	MaxAttempts      int                        `json:"max_attempts,omitempty" yaml:"max_attempts"`
	MaxDuration      string                     `json:"max_duration,omitempty" yaml:"max_duration"`
	Trace            bool                       `json:"trace,omitempty" yaml:"trace"`
	Groups           []DelegationGroupConfig    `json:"groups,omitempty" yaml:"groups"`
	PermissionPolicy []DelegationPermissionRule `json:"permission_policy,omitempty" yaml:"permission_policy"`
}

type DelegationAgentConfig struct {
	Name              string   `json:"name" yaml:"name"`
	Adapter           string   `json:"adapter,omitempty" yaml:"adapter"`
	ContractID        string   `json:"contract,omitempty" yaml:"contract"`
	MutationScope     []string `json:"mutation_scope,omitempty" yaml:"mutation_scope"`
	ProbeRoot         string   `json:"probe_root,omitempty" yaml:"probe_root"`
	Command           []string `json:"command" yaml:"command"`
	Model             string   `json:"model" yaml:"model"`
	Roles             []string `json:"roles" yaml:"roles"`
	Capabilities      []string `json:"capabilities,omitempty" yaml:"capabilities"`
	AvailabilityGroup string   `json:"availability_group,omitempty" yaml:"availability_group"`
	Concurrency       int      `json:"concurrency,omitempty" yaml:"concurrency"`
	Cooldown          string   `json:"cooldown,omitempty" yaml:"cooldown"`
}

type DelegationGroupConfig struct {
	Name        string `json:"name" yaml:"name"`
	Concurrency int    `json:"concurrency" yaml:"concurrency"`
}

type DelegationPermissionRule struct {
	Capability string `json:"capability" yaml:"capability"`
	Operation  string `json:"operation,omitempty" yaml:"operation"`
	Scope      string `json:"scope,omitempty" yaml:"scope"`
	Decision   string `json:"decision" yaml:"decision"`
	ValidFor   string `json:"valid_for,omitempty" yaml:"valid_for"`
}

const PermissionDecisionAsk = "ask"
