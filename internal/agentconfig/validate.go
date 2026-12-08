package agentconfig

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/sandrolain/sdt/internal/agentcontract"
	"github.com/sandrolain/sdt/internal/agentroles"
)

// ValidateDelegation rejects settings that could produce ambiguous routing or
// silently remove an aggregate task bound.
func ValidateDelegation(cfg DelegationConfig) error {
	if len(cfg.Agents) == 0 {
		if cfg.MaxAttempts != 0 || cfg.MaxDuration != "" || len(cfg.Groups) != 0 || len(cfg.PermissionPolicy) != 0 {
			return fmt.Errorf("delegation limits, groups, and permission policy require at least one agent")
		}
		return nil
	}
	if cfg.MaxAttempts < 1 {
		return fmt.Errorf("delegation.max_attempts must be positive")
	}
	if !positiveDuration(cfg.MaxDuration) {
		return fmt.Errorf("delegation.max_duration must be a positive duration")
	}
	groups, err := validateGroups(cfg.Groups)
	if err != nil {
		return err
	}
	if err := validateAgents(cfg.Agents, groups); err != nil {
		return err
	}
	return validatePermissionPolicy(cfg.PermissionPolicy)
}

func validateGroups(values []DelegationGroupConfig) (map[string]struct{}, error) {
	groups := make(map[string]struct{}, len(values))
	for _, group := range values {
		if strings.TrimSpace(group.Name) == "" {
			return nil, fmt.Errorf("delegation group name is required")
		}
		if group.Concurrency < 1 {
			return nil, fmt.Errorf("delegation group %q concurrency must be positive", group.Name)
		}
		if _, exists := groups[group.Name]; exists {
			return nil, fmt.Errorf("duplicate delegation group %q", group.Name)
		}
		groups[group.Name] = struct{}{}
	}
	return groups, nil
}

func validateAgents(agents []DelegationAgentConfig, groups map[string]struct{}) error {
	names := make(map[string]struct{}, len(agents))
	for i, agent := range agents {
		prefix := fmt.Sprintf("delegation.agents[%d]", i)
		if err := validateAgent(agent, prefix, groups, names); err != nil {
			return err
		}
		names[agent.Name] = struct{}{}
	}
	return nil
}

func validateAgent(agent DelegationAgentConfig, prefix string, groups, names map[string]struct{}) error {
	if strings.TrimSpace(agent.Name) == "" {
		return fmt.Errorf("%s name is required", prefix)
	}
	if agent.Adapter != "" && agent.Adapter != "acp" {
		return fmt.Errorf("%s adapter %q is not available (supported: acp)", prefix, agent.Adapter)
	}
	if agent.ContractID != "" {
		if _, err := agentcontract.Lookup(agent.ContractID); err != nil {
			return fmt.Errorf("%s contract: %w", prefix, err)
		}
	}
	if err := validateAgentScopes(agent, prefix); err != nil {
		return err
	}
	if _, exists := names[agent.Name]; exists {
		return fmt.Errorf("duplicate delegation agent %q", agent.Name)
	}
	if len(agent.Command) == 0 || strings.TrimSpace(agent.Command[0]) == "" {
		return fmt.Errorf("%s command must contain an executable", prefix)
	}
	if strings.TrimSpace(agent.Model) == "" {
		return fmt.Errorf("%s model is required", prefix)
	}
	if err := validateAgentRoles(agent, prefix); err != nil {
		return err
	}
	if agent.Concurrency < 1 {
		return fmt.Errorf("%s concurrency must be positive", prefix)
	}
	if !positiveDuration(agent.Cooldown) {
		return fmt.Errorf("%s cooldown must be a positive duration for indeterminate recovery probes", prefix)
	}
	if agent.AvailabilityGroup != "" {
		if _, ok := groups[agent.AvailabilityGroup]; !ok {
			return fmt.Errorf("%s references unknown availability group %q", prefix, agent.AvailabilityGroup)
		}
	}
	return validateCapabilities(agent, prefix)
}

func validateAgentScopes(agent DelegationAgentConfig, prefix string) error {
	if agent.ProbeRoot != "" {
		if agent.ContractID != "project-tester-reviewer" {
			return fmt.Errorf("%s probe_root requires contract project-tester-reviewer", prefix)
		}
		if err := validateScope(agent.ProbeRoot); err != nil {
			return fmt.Errorf("%s probe_root: %w", prefix, err)
		}
	}
	seen := make(map[string]struct{}, len(agent.MutationScope))
	for _, scope := range agent.MutationScope {
		if err := validateScope(scope); err != nil {
			return fmt.Errorf("%s mutation_scope: %w", prefix, err)
		}
		if _, exists := seen[scope]; exists {
			return fmt.Errorf("%s repeats mutation scope %q", prefix, scope)
		}
		seen[scope] = struct{}{}
	}
	return nil
}

func validateAgentRoles(agent DelegationAgentConfig, prefix string) error {
	if len(agent.Roles) == 0 {
		return fmt.Errorf("%s must declare at least one role", prefix)
	}
	seen := make(map[string]struct{}, len(agent.Roles))
	for _, role := range agent.Roles {
		if !agentroles.Contains(role) {
			return fmt.Errorf("%s declares unknown role %q", prefix, role)
		}
		if _, exists := seen[role]; exists {
			return fmt.Errorf("%s repeats role %q", prefix, role)
		}
		seen[role] = struct{}{}
	}
	if len(agent.Capabilities) == 0 {
		return fmt.Errorf("%s must declare at least one capability", prefix)
	}
	return nil
}

func validateCapabilities(agent DelegationAgentConfig, prefix string) error {
	seen := make(map[string]struct{}, len(agent.Capabilities))
	for _, capability := range agent.Capabilities {
		if strings.TrimSpace(capability) == "" {
			return fmt.Errorf("%s capabilities cannot be empty", prefix)
		}
		if _, exists := seen[capability]; exists {
			return fmt.Errorf("%s repeats capability %q", prefix, capability)
		}
		seen[capability] = struct{}{}
	}
	return nil
}

func validatePermissionPolicy(rules []DelegationPermissionRule) error {
	seen := make(map[string]struct{}, len(rules))
	for _, rule := range rules {
		if strings.TrimSpace(rule.Capability) == "" {
			return fmt.Errorf("delegation permission rule capability is required")
		}
		if err := validatePermissionRule(rule); err != nil {
			return err
		}
		key := strings.Join([]string{rule.Capability, rule.Operation, rule.Scope}, "\x00")
		if _, exists := seen[key]; exists {
			return fmt.Errorf("duplicate delegation permission mandate for capability %q, operation %q, and scope %q", rule.Capability, rule.Operation, rule.Scope)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validatePermissionRule(rule DelegationPermissionRule) error {
	switch rule.Decision {
	case "allow", "deny", PermissionDecisionAsk:
	default:
		return fmt.Errorf("delegation permission rule for %q has invalid decision %q", rule.Capability, rule.Decision)
	}
	if rule.Decision == PermissionDecisionAsk {
		return nil
	}
	if strings.TrimSpace(rule.Operation) == "" || strings.TrimSpace(rule.Scope) == "" {
		return fmt.Errorf("automatic delegation permission rule for %q requires exact operation and scope", rule.Capability)
	}
	if !positiveDuration(rule.ValidFor) {
		return fmt.Errorf("automatic delegation permission rule for %q requires a positive valid_for duration", rule.Capability)
	}
	return nil
}

func validateScope(scope string) error {
	if strings.TrimSpace(scope) == "" || filepath.IsAbs(scope) {
		return fmt.Errorf("must be a non-empty project-relative path")
	}
	clean := filepath.Clean(scope)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("must stay inside the project workspace")
	}
	return nil
}

func positiveDuration(value string) bool {
	duration, err := time.ParseDuration(value)
	return err == nil && duration > 0
}
