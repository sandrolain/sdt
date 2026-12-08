package cmd

import "github.com/sandrolain/sdt/internal/agentconfig"

func validateDelegationConfig(cfg DelegationConfig) error {
	return agentconfig.ValidateDelegation(cfg)
}

// delegationCandidates retains declaration order while requiring both the SDT
// role and every capability the task marks indispensable.
func delegationCandidates(cfg DelegationConfig, role string, requiredCapabilities []string) []DelegationAgentConfig {
	var candidates []DelegationAgentConfig
	for _, candidate := range cfg.Agents {
		if !delegationContains(candidate.Roles, role) {
			continue
		}
		eligible := true
		for _, required := range requiredCapabilities {
			if !delegationContains(candidate.Capabilities, required) {
				eligible = false
				break
			}
		}
		if eligible {
			candidates = append(candidates, candidate)
		}
	}
	return candidates
}

func delegationContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
