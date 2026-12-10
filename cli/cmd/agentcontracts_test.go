package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/agentcli"
	"github.com/sandrolain/sdt/internal/agentcontract"
)

func TestAgentContractsCLIFormatsAndUnknownID(t *testing.T) {
	runInTempDir(t)
	for _, format := range []string{"text", "json", "yaml"} {
		out, err := executeStandalone(t, agentcli.NewRootCmd(), nil, "contracts", "list", "--format", format)
		if err != nil {
			t.Fatalf("sdtagent contracts list (%s): %v", format, err)
		}
		if len(out) == 0 {
			t.Errorf("empty %s output", format)
		}
		if format == "json" {
			var got []agentcontract.Contract
			if err := json.Unmarshal(out, &got); err != nil || len(got) != 8 {
				t.Errorf("invalid JSON contract list: %v", err)
			}
		}
	}
	shown, err := executeStandalone(t, agentcli.NewRootCmd(), nil, "contracts", "show", "project-reviewer")
	if err != nil {
		t.Fatalf("sdtagent contracts show: %v", err)
	}
	if !strings.Contains(string(shown), "revision") {
		t.Fatal("review contract omits its revision evidence")
	}
}

func TestAgentContractsRegisterRolesAndProfiles(t *testing.T) {
	roles := map[string]bool{}
	for _, role := range roleSlugs() {
		roles[role] = true
	}
	profiles := map[string]bool{}
	for _, profile := range agentProfileSlugs() {
		profiles[profile] = true
	}
	for _, contract := range agentcontract.List() {
		for _, role := range contract.Roles {
			if !roles[role] {
				t.Errorf("%s maps unknown role %q", contract.ID, role)
			}
		}
		for _, profile := range contract.Profiles {
			if !profiles[profile] {
				t.Errorf("%s maps unknown profile %q", contract.ID, profile)
			}
		}
	}
}

func TestAgentContractsCapabilityReportIsHonest(t *testing.T) {
	runInTempDir(t)
	out, err := executeStandalone(t, agentcli.NewRootCmd(), nil, "contracts", "capabilities", "acp", "--format", "json")
	if err != nil {
		t.Fatalf("sdtagent contracts capabilities: %v", err)
	}
	if !strings.Contains(string(out), "read-only-enforcement") || !strings.Contains(string(out), "unverified") || !strings.Contains(string(out), "partial") {
		t.Fatalf("capability report omits enforcement state or evidence: %s", out)
	}
	if _, err := executeStandalone(t, agentcli.NewRootCmd(), nil, "contracts", "capabilities", "unregistered"); err == nil {
		t.Fatal("unknown adapter was accepted")
	}
}
