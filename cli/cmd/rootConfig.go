//go:build !wasm

package cmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/usage"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// ProjectConfig holds the project identity, the search scope and the delivery
// gate declared in .sdt.yaml.
type ProjectConfig struct {
	Project string `json:"project" yaml:"project"`
	Group   string `json:"group"   yaml:"group"`
	// SkipDirs is the project's declared content-verb scope: glob patterns,
	// relative to the project root, pruned from the working tree. An empty list
	// selects the shipped defaults; a non-empty list replaces them.
	SkipDirs []string `json:"skipDirs,omitempty" yaml:"skipDirs,omitempty"`
	// Gate is the project's own delivery ladder: the commands `sdt agent gate`
	// runs, in order, stopping at the first failure. SDT never assumes a
	// toolchain; a project with no `gate:` has no gate, and the command says so.
	Gate []GateStep `json:"gate,omitempty" yaml:"gate,omitempty"`
	// Instructions is the generated set's own configuration: which optional
	// profiles to write and which frontmatter families the lint checks.
	Instructions InstructionsConfig `json:"instructions,omitempty" yaml:"instructions,omitempty"`
	// Research is the declared search-provider order: priority first. Each entry names a
	// provider and may override its endpoint and carry one credential reference. An absent
	// block means the default order (tavily, firecrawl, exa, searxng), where a paid
	// provider is used only when its key is set.
	Research []ResearchProviderConfig `json:"research,omitempty" yaml:"research,omitempty"`
	// Usage is the counted-usage log's own switch. Its default is on: the log
	// holds no content, so only an explicit `enabled: false` or SDT_USAGE=off
	// stops it.
	Usage UsageConfig `json:"usage,omitempty" yaml:"usage,omitempty"`
	// Coordinator is an explicit schedule register for bounded work items.
	Coordinator ProjectCoordinatorConfig `json:"coordinator,omitempty" yaml:"coordinator,omitempty"`
	// Delegation declares ACP agents and the aggregate task limits used by the
	// asynchronous task runner.
	Delegation DelegationConfig   `json:"delegation,omitempty" yaml:"delegation,omitempty"`
	Search     SearchConfig       `json:"search,omitempty" yaml:"search,omitempty"`
	Agent      ProjectAgentConfig `json:"agent,omitempty" yaml:"agent,omitempty"`
}

type ProjectCoordinatorConfig struct {
	Schedules []ProjectCoordinatorSchedule `json:"schedules,omitempty" yaml:"schedules,omitempty"`
}

// ProjectCoordinatorSchedule names one existing plan checklist item and role.
// It contains no executable command or free-form task brief.
type ProjectCoordinatorSchedule struct {
	ID      string `json:"id" yaml:"id"`
	Plan    string `json:"plan" yaml:"plan"`
	Phase   string `json:"phase" yaml:"phase"`
	WorkID  string `json:"work_id" yaml:"work_id"`
	Role    string `json:"role" yaml:"role"`
	DueAt   string `json:"due_at" yaml:"due_at"`
	Every   string `json:"every,omitempty" yaml:"every,omitempty"`
	Expires string `json:"expires,omitempty" yaml:"expires,omitempty"`
}

// SearchConfig is the viewer's project-level search configuration.
type SearchConfig struct {
	Semantic      bool   `json:"semantic" yaml:"semantic"`
	SemanticBuild *bool  `json:"semantic_build" yaml:"semantic_build"`
	Model         string `json:"model" yaml:"model"`
}

// ProjectAgentConfig declares the viewer agent and optional ACP wire capture.
type ProjectAgentConfig struct {
	Command                  []string `json:"command" yaml:"command"`
	Model                    string   `json:"model" yaml:"model"`
	Models                   []string `json:"models" yaml:"models"`
	Log                      string   `json:"log" yaml:"log"`
	CoordinatorNotifications string   `json:"coordinator_notifications,omitempty" yaml:"coordinator_notifications,omitempty"`
}

// DelegationConfig is the project's ordered ACP agent pool and task limits.
type DelegationConfig struct {
	Agents           []DelegationAgentConfig    `json:"agents,omitempty" yaml:"agents"`
	VerifyOnResult   []string                   `json:"verify_on_result,omitempty" yaml:"verify_on_result"`
	MaxAttempts      int                        `json:"max_attempts,omitempty" yaml:"max_attempts"`
	MaxDuration      string                     `json:"max_duration,omitempty" yaml:"max_duration"`
	Trace            bool                       `json:"trace,omitempty" yaml:"trace"`
	Groups           []DelegationGroupConfig    `json:"groups,omitempty" yaml:"groups"`
	PermissionPolicy []DelegationPermissionRule `json:"permission_policy,omitempty" yaml:"permission_policy"`
}

// DelegationAgentConfig is one ordered candidate in delegation.agents.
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

// DelegationGroupConfig configures a shared provider/account capacity group.
type DelegationGroupConfig struct {
	Name        string `json:"name" yaml:"name"`
	Concurrency int    `json:"concurrency" yaml:"concurrency"`
}

// DelegationPermissionRule maps a request capability to allow, deny, or ask.
type DelegationPermissionRule struct {
	Capability string `json:"capability" yaml:"capability"`
	Operation  string `json:"operation,omitempty" yaml:"operation"`
	Scope      string `json:"scope,omitempty" yaml:"scope"`
	Decision   string `json:"decision" yaml:"decision"`
	ValidFor   string `json:"valid_for,omitempty" yaml:"valid_for"`
}

// UsageConfig is the `usage:` block. Arguments and CPU default off; Enabled and
// Memory are pointers so absent keys preserve their default-on behavior.
type UsageConfig struct {
	Enabled   *bool `json:"enabled,omitempty" yaml:"enabled"`
	Arguments bool  `json:"arguments,omitempty" yaml:"arguments"`
	Memory    *bool `json:"memory,omitempty" yaml:"memory"`
	CPU       bool  `json:"cpu,omitempty" yaml:"cpu"`
}

// ResearchProviderConfig is one `research:` entry.
type ResearchProviderConfig struct {
	Provider string `json:"provider" yaml:"provider"`
	Endpoint string `json:"endpoint,omitempty" yaml:"endpoint"`
	Key      string `json:"key,omitempty" yaml:"key"`
	KeyEnv   string `json:"key_env,omitempty" yaml:"key_env"`
	KeyFile  string `json:"key_file,omitempty" yaml:"key_file"`
}

// InstructionsConfig is the `instructions:` block. A new init defaults to every
// registered profile; a config with no stored profile list keeps legacy core-only
// behavior in readers.
type InstructionsConfig struct {
	// Profiles is the resolved generation selection, in register order.
	Profiles []string `json:"profiles,omitempty" yaml:"profiles"`
	// Frontmatter names the optional frontmatter families the lint checks.
	Frontmatter []string `json:"frontmatter,omitempty" yaml:"frontmatter"`
}

// GateStep is one rung of the project-declared delivery gate. Run is a shell
// command line, executed with /bin/sh -c inside the project root.
type GateStep struct {
	Name    string `json:"name" yaml:"name"`
	Run     string `json:"run"  yaml:"run"`
	Exclude string `json:"exclude,omitempty" yaml:"exclude"`
}

// configOwnedKeys are the top-level keys buildProjectConfigContent renders
// itself. A rewrite replaces them and carries every other top-level block of the
// previous file over verbatim, so `agent init --force` cannot erase a key SDT
// does not know about.
var configOwnedKeys = map[string]bool{
	"project":      true,
	"group":        true,
	"skipDirs":     true,
	"gate":         true,
	"instructions": true,
	"research":     true,
	"usage":        true,
	"delegation":   true,
	"search":       true,
	"agent":        true,
}

// buildProjectConfigContent renders every supported property in a .sdt.yaml file.
// Empty skipDirs and research lists retain their shipped defaults; unknown blocks
// from previous are appended unchanged.
func buildProjectConfigContent(cfg *ProjectConfig, previous string) string {
	lines := []string{fmt.Sprintf("project: %s", yamlScalar(cfg.Project)), fmt.Sprintf("group: %s", yamlScalar(cfg.Group))}
	if cfg.SkipDirs == nil {
		cfg.SkipDirs = []string{}
	}
	if cfg.Gate == nil {
		cfg.Gate = []GateStep{}
	}
	if cfg.Instructions.Profiles == nil {
		cfg.Instructions.Profiles = agentProfileSlugs()
	}
	if cfg.Instructions.Frontmatter == nil {
		cfg.Instructions.Frontmatter = []string{}
	}
	if cfg.Research == nil {
		cfg.Research = []ResearchProviderConfig{}
	}
	if cfg.Delegation.Agents == nil {
		cfg.Delegation.Agents = []DelegationAgentConfig{}
	}
	if cfg.Delegation.VerifyOnResult == nil {
		cfg.Delegation.VerifyOnResult = []string{}
	}
	if cfg.Delegation.Groups == nil {
		cfg.Delegation.Groups = []DelegationGroupConfig{}
	}
	if cfg.Delegation.PermissionPolicy == nil {
		cfg.Delegation.PermissionPolicy = []DelegationPermissionRule{}
	}
	if cfg.Agent.Command == nil {
		cfg.Agent.Command = []string{}
	}
	if cfg.Agent.Models == nil {
		cfg.Agent.Models = []string{}
	}
	if cfg.Search.SemanticBuild == nil {
		cfg.Search.SemanticBuild = boolPointer(true)
	}
	if cfg.Usage.Enabled == nil {
		cfg.Usage.Enabled = boolPointer(true)
	}
	if cfg.Usage.Memory == nil {
		cfg.Usage.Memory = boolPointer(true)
	}
	lines = append(lines,
		"# Empty uses the shipped directory exclusions; a non-empty list replaces them.",
		yamlBlock("skipDirs", cfg.SkipDirs),
		"# An empty gate means no delivery gate is declared.",
		yamlBlock("gate", cfg.Gate),
		yamlBlock("instructions", cfg.Instructions),
		"# Empty uses the shipped research provider order.",
		yamlBlock("research", cfg.Research),
		"# Defaults: enabled and memory on; argument capture and CPU metrics off.",
		yamlBlock("usage", cfg.Usage),
		yamlBlock("delegation", cfg.Delegation),
		yamlBlock("search", cfg.Search),
		"# command is argv executed directly without a shell; an empty list disables the viewer agent.",
		yamlBlock("agent", cfg.Agent),
	)
	content := strings.Join(lines, "\n") + "\n"
	if foreign := foreignConfigBlocks(previous); foreign != "" {
		content += "\n" + foreign
	}
	return content
}

func yamlBlock(key string, value any) string {
	data, err := yaml.Marshal(map[string]any{key: value})
	if err != nil {
		return key + ": null"
	}
	return strings.TrimSpace(string(data))
}

func boolPointer(value bool) *bool { return &value }

// normalizeProfileList returns the selection in register order with core
// included, tolerating a hand-edited config.
func normalizeProfileList(profiles []string) []string {
	resolved, err := resolveProfiles(profiles)
	if err != nil {
		return []string{agentProfileCore}
	}
	return resolved
}

// foreignConfigBlocks returns the top-level YAML blocks of previous whose key is
// not rendered by buildProjectConfigContent. A block starts at a column-zero
// `key:` line and carries its comment lines, its indented body and its blank
// lines: the text is carried verbatim, so a nested comment survives too. Leading
// comments before the first key are always kept.
func foreignConfigBlocks(previous string) string {
	if strings.TrimSpace(previous) == "" {
		return ""
	}
	var preamble, kept, current, carry []string
	seenKey := false
	flush := func() {
		if len(current) == 0 {
			return
		}
		// Trailing blank and column-zero comment lines document the *next*
		// key, not the block they follow: carry them forward.
		body := current
		i := len(body)
		for i > 0 {
			line := body[i-1]
			if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
				i--
				continue
			}
			break
		}
		carry = append([]string{}, body[i:]...)
		if body = trimTrailingBlank(body[:i]); len(body) > 0 {
			if key, ok := blockKey(body); ok && !configOwnedKeys[key] {
				kept = append(kept, strings.TrimLeft(strings.Join(body, "\n"), "\n"))
			}
		}
		current = nil
	}
	for _, line := range strings.Split(strings.TrimRight(previous, "\n"), "\n") {
		if isTopLevelKeyLine(line) {
			flush()
			current = append(append([]string{}, carry...), line)
			carry = nil
			seenKey = true
			continue
		}
		if !seenKey {
			preamble = append(preamble, line)
			continue
		}
		current = append(current, line)
	}
	flush()
	parts := make([]string, 0, 1+len(kept))
	if p := strings.TrimSpace(strings.Join(preamble, "\n")); p != "" {
		parts = append(parts, p)
	}
	parts = append(parts, kept...)
	return strings.Join(parts, "\n\n")
}

// blockKey reports the top-level key a block declares: the first column-zero
// `key:` line, past the comment lines that document it.
func blockKey(lines []string) (string, bool) {
	for _, line := range lines {
		if isTopLevelKeyLine(line) {
			return line[:strings.IndexByte(line, ':')], true
		}
	}
	return "", false
}

// isTopLevelKeyLine reports whether line declares a YAML key at column zero.
func isTopLevelKeyLine(line string) bool {
	if line == "" || line == "-" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' {
		return false
	}
	i := strings.IndexByte(line, ':')
	if i <= 0 {
		return false
	}
	return !strings.ContainsRune(line[:i], ' ') && !strings.ContainsRune(line[:i], '\t')
}

// trimTrailingBlank drops trailing blank lines from a block.
func trimTrailingBlank(lines []string) []string {
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return lines[:end]
}

// findProjectConfig walks up from the current working directory looking for
// a .sdt.yaml file. Returns nil, nil when no file is found.
func findProjectConfig() (*ProjectConfig, error) {
	cfg, _, err := findProjectConfigAt()
	return cfg, err
}

// findProjectConfigAt walks up like findProjectConfig and also reports the
// directory the file was found in. The directory is what a project-root-relative
// pattern resolves against, so a caller that needs one cannot use the config
// alone. Returns nil, "", nil when no file is found; a malformed file degrades to
// nil rather than failing, as every other config read in this codebase does.
func findProjectConfigAt() (*ProjectConfig, string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, "", err
	}
	for {
		path := filepath.Join(dir, ".sdt.yaml")
		data, err := os.ReadFile(path) //#nosec G304 -- user-controlled project root
		if err == nil {
			var cfg ProjectConfig
			if uerr := yaml.Unmarshal(data, &cfg); uerr == nil {
				return &cfg, dir, nil
			}
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			// A nested repository must not silently inherit an unrelated parent project's config.
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return nil, "", nil
}

// usageRoot resolves where the counted log lives, or "" when it is off: the
// environment switch, the project's own `usage.enabled: false`, and a missing
// project all mean nothing is written.
func usageRoot() string {
	if strings.EqualFold(os.Getenv(usage.EnvOff), "off") {
		return ""
	}
	cfg, root, err := findProjectConfigAt()
	if err != nil || root == "" {
		return ""
	}
	if cfg != nil && cfg.Usage.Enabled != nil && !*cfg.Usage.Enabled {
		return ""
	}
	return root
}

// getProjectAndGroup resolves project and group from (in priority order):
//  1. --project / --group explicit flags
//  2. .sdt.yaml found walking up from CWD
//
// Returns empty strings when neither source provides a value.
func getProjectAndGroup(cmd *cobra.Command) (project, group string) {
	if f := cmd.Flags().Lookup("project"); f != nil && f.Changed {
		if v, err := cmd.Flags().GetString("project"); err == nil {
			project = v
		}
	}
	if f := cmd.Flags().Lookup("group"); f != nil && f.Changed {
		if v, err := cmd.Flags().GetString("group"); err == nil {
			group = v
		}
	}
	if project == "" || group == "" {
		cfg, err := findProjectConfig()
		if err != nil {
			cfg = nil
		}
		if cfg != nil {
			if project == "" {
				project = cfg.Project
			}
			if group == "" {
				group = cfg.Group
			}
		}
	}
	return
}

func loadFileConfig() {
	viper.SetConfigName(sdtConfigFile)
	viper.SetConfigType("yaml")
	viper.AddConfigPath(".")
	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			// Config file was found but another error was produced
			exitWithError(nil, err)
		}
	}
}

func getInputString(cmd *cobra.Command, args []string) string {
	flags := cmd.Flags()

	if flags.Lookup("file").Changed {
		file := getStringFlag(cmd, "file", false)

		exist, err := fileExists(file)
		exitWithError(cmd, err)
		if !exist {
			exitWithError(cmd, fmt.Errorf(`file "%s" not exist`, file))
		}

		//#nosec G304 -- implementation of generic utility
		res, err := os.ReadFile(file)
		exitWithError(cmd, err)
		return string(res)
	}

	if flags.Lookup("input").Changed {
		return getStringFlag(cmd, "input", true)
	}

	if flags.Lookup("inb64").Changed {
		return string(getBytesBase64Flag(cmd, "inb64", true))
	}

	if len(args) > 0 {
		return strings.Join(args[:], "")
	}
	res, err := io.ReadAll(cmd.InOrStdin())
	exitWithError(cmd, err)
	return string(res)
}

func getInputBytes(cmd *cobra.Command, args []string) []byte {
	flags := cmd.Flags()

	if flags.Lookup("file").Changed {
		file := getStringFlag(cmd, "file", false)

		exist, err := fileExists(file)
		exitWithError(cmd, err)
		if !exist {
			exitWithError(cmd, fmt.Errorf(`file "%s" not exist`, file))
		}
		//#nosec G304 -- implementation of generic utility
		res, err := os.ReadFile(file)
		exitWithError(cmd, err)
		return res
	}

	if flags.Lookup("input").Changed {
		return []byte(getStringFlag(cmd, "input", true))
	}

	if flags.Lookup("inb64").Changed {
		return getBytesBase64Flag(cmd, "inb64", true)
	}

	if len(args) > 0 {
		return []byte(strings.Join(args[:], ""))
	}

	res, err := io.ReadAll(cmd.InOrStdin())
	exitWithError(cmd, err)
	return res
}

func ExecuteByArgs(args []string, in []byte) ([]byte, error) {
	inr := bytes.NewReader(in)
	rootCmd.SetIn(inr)

	origOut := rootCmd.OutOrStdout()

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs(args)

	err := rootCmd.Execute()
	rootCmd.SetIn(nil)
	rootCmd.SetOut(origOut)
	if err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}
