package cmd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/research"
	"github.com/spf13/cobra"
)

var agentInitResearchProviderSlugs = []string{
	research.ProviderTavily,
	research.ProviderFirecrawl,
	research.ProviderExa,
	research.ProviderSearxng,
}

type agentInitWizard struct {
	cmd         *cobra.Command
	interactive bool
	reader      *bufio.Reader
}

func newAgentInitWizard(cmd *cobra.Command, yes bool) *agentInitWizard {
	return &agentInitWizard{cmd: cmd, interactive: !yes && stdinIsTTY(), reader: bufio.NewReader(cmd.InOrStdin())}
}

func (w *agentInitWizard) value(label, def string) string {
	if !w.interactive {
		return def
	}
	w.cmd.PrintErrf("%s [%s] (Enter keeps; !clear empties): ", label, def)
	line, err := w.reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return def
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return def
	}
	if line == "!clear" {
		return ""
	}
	return line
}

func (w *agentInitWizard) boolean(label string, def bool) bool {
	if !w.interactive {
		return def
	}
	value := "n"
	if def {
		value = "y"
	}
	answer := strings.ToLower(w.value(label+" (y/n)", value))
	switch answer {
	case "y", "yes", "true", "1":
		return true
	case "n", "no", "false", "0":
		return false
	default:
		return def
	}
}

func (w *agentInitWizard) integer(label string, def int) int {
	answer := w.value(label, strconv.Itoa(def))
	if answer == "" {
		return 0
	}
	n, err := strconv.Atoi(answer)
	if err != nil || n < 0 {
		w.cmd.PrintErrf("invalid non-negative integer %q; keeping %d\n", answer, def)
		return def
	}
	return n
}

func (w *agentInitWizard) list(label string, def []string) []string {
	answer := w.value(label+" (comma-separated)", strings.Join(def, ", "))
	if answer == "" {
		return []string{}
	}
	parts := strings.Split(answer, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if value := strings.TrimSpace(part); value != "" {
			out = append(out, value)
		}
	}
	return out
}

func (w *agentInitWizard) argv(label string, def []string) ([]string, error) {
	encoded, err := json.Marshal(def) // JSON arrays are valid YAML flow sequences.
	if err != nil {
		return nil, fmt.Errorf("encode default command array: %w", err)
	}
	answer := w.value(label+" (YAML/JSON string array)", string(encoded))
	if answer == "" {
		return []string{}, nil
	}
	var argv []string
	if err := yaml.Unmarshal([]byte(answer), &argv); err != nil {
		return nil, fmt.Errorf("%s must be a YAML/JSON string array: %w", label, err)
	}
	return argv, nil
}

func configureAgentInit(wizard *agentInitWizard, cfg *ProjectConfig, profilesFlag bool) error {
	if !wizard.interactive {
		return nil
	}
	if err := configureInstructionPrompts(wizard, cfg, profilesFlag); err != nil {
		return err
	}
	configureUsageSearchPrompts(wizard, cfg)
	if err := configureProjectAgentPrompt(wizard, cfg); err != nil {
		return err
	}
	if err := configureResearchPrompt(wizard, cfg); err != nil {
		return err
	}
	configureSkipDirsAndGatePrompts(wizard, cfg)
	if err := configureDelegationPrompt(wizard, cfg); err != nil {
		return err
	}
	return validateDelegationConfig(cfg.Delegation)
}

func configureInstructionPrompts(wizard *agentInitWizard, cfg *ProjectConfig, profilesFlag bool) error {
	if !profilesFlag {
		profiles, err := resolveProfiles(wizard.list("Instruction profiles (available: "+strings.Join(agentProfileSlugs(), ", ")+")", cfg.Instructions.Profiles))
		if err != nil {
			return err
		}
		cfg.Instructions.Profiles = profiles
	}
	cfg.Instructions.Frontmatter = wizard.list("Optional instructions.frontmatter families (available: "+strings.Join(frontmatterFamilySlugs(), ", ")+")", cfg.Instructions.Frontmatter)
	if err := validateFrontmatterFamilies(cfg.Instructions.Frontmatter); err != nil {
		return err
	}
	return nil
}

func configureUsageSearchPrompts(wizard *agentInitWizard, cfg *ProjectConfig) {
	cfg.Usage.Enabled = boolPointer(wizard.boolean("Enable command usage logging", cfg.Usage.Enabled == nil || *cfg.Usage.Enabled))
	cfg.Usage.Arguments = wizard.boolean("Capture bounded command arguments (default off)", cfg.Usage.Arguments)
	cfg.Usage.Memory = boolPointer(wizard.boolean("Record process memory metrics", cfg.Usage.Memory == nil || *cfg.Usage.Memory))
	cfg.Usage.CPU = wizard.boolean("Record process CPU metrics (default off)", cfg.Usage.CPU)

	cfg.Search.Semantic = wizard.boolean("Enable semantic search (default off)", cfg.Search.Semantic)
	cfg.Search.SemanticBuild = boolPointer(wizard.boolean("Build the semantic search index on demand", cfg.Search.SemanticBuild == nil || *cfg.Search.SemanticBuild))
	cfg.Search.Model = wizard.value("Search model override", cfg.Search.Model)
}

func configureProjectAgentPrompt(wizard *agentInitWizard, cfg *ProjectConfig) error {
	agentEnabled := len(cfg.Agent.Command) > 0 || cfg.Agent.Model != "" || len(cfg.Agent.Models) > 0 || cfg.Agent.Log != ""
	if wizard.boolean("Configure the project ACP agent", agentEnabled) {
		hadCommand := len(cfg.Agent.Command) > 0 && strings.TrimSpace(cfg.Agent.Command[0]) != ""
		command, err := wizard.argv("Project agent command", cfg.Agent.Command)
		if err != nil {
			return err
		}
		if (len(command) == 0 || strings.TrimSpace(command[0]) == "") && hadCommand {
			return fmt.Errorf("project agent command must contain an executable")
		}
		cfg.Agent.Command = command
		cfg.Agent.Model = wizard.value("Project agent single-model id", cfg.Agent.Model)
		cfg.Agent.Models = wizard.list("Project agent model ids", cfg.Agent.Models)
		cfg.Agent.Log = wizard.value("ACP wire-log path (blank disables; supports {timestamp} and {session})", cfg.Agent.Log)
	} else {
		cfg.Agent = ProjectAgentConfig{Command: []string{}, Models: []string{}}
	}
	return nil
}

func configureResearchPrompt(wizard *agentInitWizard, cfg *ProjectConfig) error {
	if wizard.boolean("Configure research providers", len(cfg.Research) > 0) {
		providers := cfg.Research
		if len(providers) == 0 {
			providers = make([]ResearchProviderConfig, 0, len(agentInitResearchProviderSlugs))
			for _, name := range agentInitResearchProviderSlugs {
				providers = append(providers, ResearchProviderConfig{Provider: name})
			}
		}
		order := make([]string, 0, len(providers))
		for _, provider := range providers {
			order = append(order, provider.Provider)
		}
		order = wizard.list("Research provider order ("+strings.Join(agentInitResearchProviderSlugs, ", ")+")", order)
		known := map[string]ResearchProviderConfig{}
		for _, provider := range providers {
			known[provider.Provider] = provider
		}
		configured := make([]ResearchProviderConfig, 0, len(order))
		for _, name := range order {
			if !slices.Contains(agentInitResearchProviderSlugs, name) {
				return fmt.Errorf("unknown research provider %q (known: %s)", name, strings.Join(agentInitResearchProviderSlugs, ", "))
			}
			provider := known[name]
			provider.Provider = name
			provider.Endpoint = wizard.value(name+" endpoint override", provider.Endpoint)
			provider.KeyEnv = wizard.value(name+" credential environment variable", provider.KeyEnv)
			provider.KeyFile = wizard.value(name+" credential file path", provider.KeyFile)
			configured = append(configured, provider)
		}
		cfg.Research = configured
	} else {
		cfg.Research = []ResearchProviderConfig{}
	}
	return nil
}

func configureSkipDirsAndGatePrompts(wizard *agentInitWizard, cfg *ProjectConfig) {
	if wizard.boolean("Configure custom skipDirs (empty keeps shipped defaults)", len(cfg.SkipDirs) > 0) {
		cfg.SkipDirs = wizard.list("skipDirs patterns", cfg.SkipDirs)
	} else {
		cfg.SkipDirs = []string{}
	}

	if wizard.boolean("Configure a delivery gate", len(cfg.Gate) > 0) {
		cfg.Gate = wizard.gates(cfg.Gate)
	} else {
		cfg.Gate = []GateStep{}
	}
}

func configureDelegationPrompt(wizard *agentInitWizard, cfg *ProjectConfig) error {
	if wizard.boolean("Configure delegated agents", hasDelegationConfig(cfg.Delegation)) {
		delegation, err := wizard.delegation(cfg.Delegation)
		if err != nil {
			return err
		}
		cfg.Delegation = delegation
	} else {
		cfg.Delegation = DelegationConfig{Agents: []DelegationAgentConfig{}, VerifyOnResult: []string{}, Groups: []DelegationGroupConfig{}, PermissionPolicy: []DelegationPermissionRule{}}
	}
	return nil
}

func hasDelegationConfig(cfg DelegationConfig) bool {
	return len(cfg.Agents) > 0 || len(cfg.VerifyOnResult) > 0 || cfg.MaxAttempts != 0 || cfg.MaxDuration != "" || cfg.Trace || len(cfg.Groups) > 0 || len(cfg.PermissionPolicy) > 0
}

func (w *agentInitWizard) gates(existing []GateStep) []GateStep {
	out := make([]GateStep, 0, len(existing))
	for i, step := range existing {
		name := w.value(fmt.Sprintf("Gate step %d name (!clear removes)", i+1), step.Name)
		run := w.value(fmt.Sprintf("Gate step %d command", i+1), step.Run)
		exclude := w.value(fmt.Sprintf("Gate step %d exclude pattern", i+1), step.Exclude)
		if name != "" && run != "" {
			out = append(out, GateStep{Name: name, Run: run, Exclude: exclude})
		}
	}
	for i := len(existing) + 1; ; i++ {
		name := w.value(fmt.Sprintf("Additional gate step %d name (blank ends)", i), "")
		if name == "" {
			break
		}
		run := w.value(fmt.Sprintf("Gate step %d command", i), "")
		if run == "" {
			w.cmd.PrintErrln("gate step skipped because its command is empty")
			continue
		}
		exclude := w.value(fmt.Sprintf("Gate step %d exclude pattern", i), "")
		out = append(out, GateStep{Name: name, Run: run, Exclude: exclude})
	}
	return out
}

func (w *agentInitWizard) delegation(existing DelegationConfig) (DelegationConfig, error) {
	cfg := existing
	cfg.MaxAttempts = w.integer("delegation.max_attempts", cfg.MaxAttempts)
	cfg.MaxDuration = w.value("delegation.max_duration", cfg.MaxDuration)
	cfg.Trace = w.boolean("delegation.trace", cfg.Trace)
	cfg.VerifyOnResult = w.list("delegation.verify_on_result", cfg.VerifyOnResult)

	cfg.Groups = append([]DelegationGroupConfig{}, existing.Groups...)
	groups := cfg.Groups[:0]
	for i, group := range cfg.Groups {
		group.Name = w.value(fmt.Sprintf("Delegation group %d name", i+1), group.Name)
		if group.Name == "" {
			continue
		}
		group.Concurrency = w.integer(fmt.Sprintf("Delegation group %d concurrency", i+1), group.Concurrency)
		groups = append(groups, group)
	}
	cfg.Groups = groups
	for i := len(cfg.Groups) + 1; ; i++ {
		name := w.value(fmt.Sprintf("Additional delegation group %d name (blank ends)", i), "")
		if name == "" {
			break
		}
		cfg.Groups = append(cfg.Groups, DelegationGroupConfig{Name: name, Concurrency: w.integer("Group concurrency", 1)})
	}

	cfg.Agents = append([]DelegationAgentConfig{}, existing.Agents...)
	agents := cfg.Agents[:0]
	for i, current := range cfg.Agents {
		agent, err := w.delegationAgent(current, i+1)
		if err != nil {
			return DelegationConfig{}, err
		}
		if agent.Name != "" {
			agents = append(agents, agent)
		}
	}
	cfg.Agents = agents
	for i := len(cfg.Agents) + 1; ; i++ {
		name := w.value(fmt.Sprintf("Additional delegated agent %d name (blank ends)", i), "")
		if name == "" {
			break
		}
		agent, err := w.delegationAgent(DelegationAgentConfig{Name: name, Roles: []string{}, Capabilities: []string{}, Command: []string{}}, i)
		if err != nil {
			return DelegationConfig{}, err
		}
		cfg.Agents = append(cfg.Agents, agent)
	}

	cfg.PermissionPolicy = append([]DelegationPermissionRule{}, existing.PermissionPolicy...)
	rules := cfg.PermissionPolicy[:0]
	for i, current := range cfg.PermissionPolicy {
		rule := w.permissionRule(current, i+1)
		if rule.Capability != "" {
			rules = append(rules, rule)
		}
	}
	cfg.PermissionPolicy = rules
	for i := len(cfg.PermissionPolicy) + 1; ; i++ {
		capability := w.value(fmt.Sprintf("Additional permission rule %d capability (blank ends)", i), "")
		if capability == "" {
			break
		}
		cfg.PermissionPolicy = append(cfg.PermissionPolicy, w.permissionRule(DelegationPermissionRule{Capability: capability}, i))
	}
	return cfg, validateDelegationConfig(cfg)
}

func (w *agentInitWizard) delegationAgent(agent DelegationAgentConfig, index int) (DelegationAgentConfig, error) {
	var err error
	agent.Name = w.value(fmt.Sprintf("Delegated agent %d name", index), agent.Name)
	agent.Adapter = w.value(fmt.Sprintf("Delegated agent %d adapter (blank uses default)", index), agent.Adapter)
	agent.ContractID = w.value(fmt.Sprintf("Delegated agent %d contract id", index), agent.ContractID)
	agent.ProbeRoot = w.value(fmt.Sprintf("Delegated agent %d probe root", index), agent.ProbeRoot)
	agent.MutationScope = w.list(fmt.Sprintf("Delegated agent %d mutation scopes", index), agent.MutationScope)
	agent.Command, err = w.argv(fmt.Sprintf("Delegated agent %d command", index), agent.Command)
	if err != nil {
		return DelegationAgentConfig{}, err
	}
	agent.Model = w.value(fmt.Sprintf("Delegated agent %d model", index), agent.Model)
	agent.Roles = w.list(fmt.Sprintf("Delegated agent %d roles", index), agent.Roles)
	agent.Capabilities = w.list(fmt.Sprintf("Delegated agent %d capabilities", index), agent.Capabilities)
	agent.AvailabilityGroup = w.value(fmt.Sprintf("Delegated agent %d availability group", index), agent.AvailabilityGroup)
	agent.Concurrency = w.integer(fmt.Sprintf("Delegated agent %d concurrency", index), agent.Concurrency)
	agent.Cooldown = w.value(fmt.Sprintf("Delegated agent %d cooldown", index), agent.Cooldown)
	return agent, nil
}

func (w *agentInitWizard) permissionRule(rule DelegationPermissionRule, index int) DelegationPermissionRule {
	rule.Capability = w.value(fmt.Sprintf("Permission rule %d capability", index), rule.Capability)
	rule.Operation = w.value(fmt.Sprintf("Permission rule %d operation", index), rule.Operation)
	rule.Scope = w.value(fmt.Sprintf("Permission rule %d scope", index), rule.Scope)
	rule.Decision = w.value(fmt.Sprintf("Permission rule %d decision (allow, deny, ask)", index), rule.Decision)
	rule.ValidFor = w.value(fmt.Sprintf("Permission rule %d valid_for duration", index), rule.ValidFor)
	return rule
}
