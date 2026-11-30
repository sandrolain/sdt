package cmd

import (
	"bufio"
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func newTestAgentInitWizard(input string) (*agentInitWizard, *bytes.Buffer) {
	cmd := &cobra.Command{}
	stderr := new(bytes.Buffer)
	cmd.SetErr(stderr)
	return &agentInitWizard{cmd: cmd, interactive: true, reader: bufio.NewReader(strings.NewReader(input))}, stderr
}

func TestAgentInitWizardKeepsAndClearsValues(t *testing.T) {
	wizard, _ := newTestAgentInitWizard("\n!clear\n")
	if got := wizard.value("keep", "stored"); got != "stored" {
		t.Fatalf("blank answer = %q, want stored value", got)
	}
	if got := wizard.value("clear", "stored"); got != "" {
		t.Fatalf("clear answer = %q, want empty value", got)
	}
}

func TestConfigureAgentInitPromptsCoreSections(t *testing.T) {
	wizard, _ := newTestAgentInitWizard(strings.Join([]string{
		"ui,security", "maturity", // instruction profiles and frontmatter
		"n", "y", "n", "y", // usage logging
		"y", "n", "CUSTOM", // search
		"y", ` ["opencode", "acp"] `, "legacy/model", "model/a, model/b", "context/tmp/wire-{timestamp}-{session}.jsonl", // project agent
		"n", "n", "n", "n", // default research, skipDirs, gate and delegation
	}, "\n") + "\n")
	cfg := defaultProjectConfig()
	if err := configureAgentInit(wizard, cfg, false); err != nil {
		t.Fatal(err)
	}
	if strings.Join(cfg.Instructions.Profiles, ",") != "core,ui,security" || strings.Join(cfg.Instructions.Frontmatter, ",") != "maturity" {
		t.Fatalf("instruction selection = %+v", cfg.Instructions)
	}
	if cfg.Usage.Enabled == nil || *cfg.Usage.Enabled || !cfg.Usage.Arguments || cfg.Usage.Memory == nil || *cfg.Usage.Memory || !cfg.Usage.CPU {
		t.Fatalf("usage selection = %+v", cfg.Usage)
	}
	if !cfg.Search.Semantic || cfg.Search.SemanticBuild == nil || *cfg.Search.SemanticBuild || cfg.Search.Model != "CUSTOM" {
		t.Fatalf("search selection = %+v", cfg.Search)
	}
	if strings.Join(cfg.Agent.Command, " ") != "opencode acp" || cfg.Agent.Model != "legacy/model" || strings.Join(cfg.Agent.Models, ",") != "model/a,model/b" || cfg.Agent.Log != "context/tmp/wire-{timestamp}-{session}.jsonl" {
		t.Fatalf("agent selection = %+v", cfg.Agent)
	}
	if len(cfg.Research) != 0 || len(cfg.SkipDirs) != 0 || len(cfg.Gate) != 0 || len(cfg.Delegation.Agents) != 0 {
		t.Fatalf("unselected advanced sections changed: %+v", cfg)
	}
}

func TestProjectAgentRerunPrefillsBothModelForms(t *testing.T) {
	wizard, stderr := newTestAgentInitWizard("\n\n\n\n\n")
	cfg := defaultProjectConfig()
	cfg.Agent = ProjectAgentConfig{
		Command: []string{"agent", "--mode", "work mode"},
		Model:   "legacy/model",
		Models:  []string{"provider/first", "provider/second"},
		Log:     "context/tmp/acp-{session}.jsonl",
	}
	if err := configureProjectAgentPrompt(wizard, cfg); err != nil {
		t.Fatal(err)
	}
	if strings.Join(cfg.Agent.Command, "|") != "agent|--mode|work mode" || cfg.Agent.Model != "legacy/model" || strings.Join(cfg.Agent.Models, ",") != "provider/first,provider/second" || cfg.Agent.Log != "context/tmp/acp-{session}.jsonl" {
		t.Fatalf("blank rerun answers changed the existing agent config: %+v", cfg.Agent)
	}
	for _, want := range []string{`["agent","--mode","work mode"]`, "legacy/model", "provider/first, provider/second", "context/tmp/acp-{session}.jsonl"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("existing agent value %q was not shown as a prompt default:\n%s", want, stderr.String())
		}
	}
}

func TestProjectAgentRerunPreservesPartialDeclarationWithoutCommand(t *testing.T) {
	wizard, stderr := newTestAgentInitWizard("\n\n\n\n\n")
	cfg := defaultProjectConfig()
	cfg.Agent.Model = "legacy/model"
	cfg.Agent.Log = "context/tmp/acp-{session}.jsonl"
	if err := configureProjectAgentPrompt(wizard, cfg); err != nil {
		t.Fatalf("rerun should preserve a declaration without an executable: %v", err)
	}
	if len(cfg.Agent.Command) != 0 || cfg.Agent.Model != "legacy/model" || cfg.Agent.Log != "context/tmp/acp-{session}.jsonl" {
		t.Fatalf("blank rerun answers changed partial agent declaration: %+v", cfg.Agent)
	}
	for _, want := range []string{"legacy/model", "context/tmp/acp-{session}.jsonl"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("existing agent value %q was not prefilled:\n%s", want, stderr.String())
		}
	}
}

func TestDelegationPromptCollectsAllAgentProperties(t *testing.T) {
	wizard, _ := newTestAgentInitWizard(strings.Join([]string{
		"2", "45m", "y", "test", // delegation-level fields
		"",                           // no capacity groups
		"worker", "", "", "", "", "", // agent name and optional adapter/contract/scope fields
		`["opencode", "acp"]`, "provider/model", "backend", "file-read,file-write", "", "1", "10m",
		"", "", // no more agents or permission rules
	}, "\n") + "\n")
	cfg, err := wizard.delegation(DelegationConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxAttempts != 2 || cfg.MaxDuration != "45m" || !cfg.Trace || strings.Join(cfg.VerifyOnResult, ",") != "test" {
		t.Fatalf("delegation-level values = %+v", cfg)
	}
	if len(cfg.Agents) != 1 {
		t.Fatalf("agents = %+v", cfg.Agents)
	}
	got := cfg.Agents[0]
	if got.Name != "worker" || strings.Join(got.Command, " ") != "opencode acp" || got.Model != "provider/model" || strings.Join(got.Roles, ",") != "backend" || strings.Join(got.Capabilities, ",") != "file-read,file-write" || got.Concurrency != 1 || got.Cooldown != "10m" {
		t.Fatalf("agent values = %+v", got)
	}
}

func TestHasDelegationConfigIncludesNonAgentSettings(t *testing.T) {
	for name, cfg := range map[string]DelegationConfig{
		"verify steps":      {VerifyOnResult: []string{"test"}},
		"attempt limit":     {MaxAttempts: 2},
		"duration limit":    {MaxDuration: "45m"},
		"trace":             {Trace: true},
		"capacity groups":   {Groups: []DelegationGroupConfig{{Name: "provider", Concurrency: 2}}},
		"permission policy": {PermissionPolicy: []DelegationPermissionRule{{Capability: "file-write", Decision: "ask"}}},
	} {
		t.Run(name, func(t *testing.T) {
			if !hasDelegationConfig(cfg) {
				t.Fatal("non-agent delegation settings must activate the rerun prompts")
			}
		})
	}
	if hasDelegationConfig(DelegationConfig{}) {
		t.Fatal("an empty delegation block must remain opt-in")
	}
}
