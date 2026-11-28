package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/agentcontract"
)

func TestAgentContractsCLIFormatsAndUnknownID(t *testing.T) {
	runInTempDir(t)
	for _, format := range []string{"text", "json", "yaml"} {
		out := execute(t, agentContractsListCmd, nil, "--format", format)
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
	shown := execute(t, agentContractsShowCmd, nil, "project-reviewer")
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
	out := execute(t, agentContractsCapabilitiesCmd, nil, "acp", "--format", "json")
	if !strings.Contains(string(out), "read-only-enforcement") || !strings.Contains(string(out), "unverified") || !strings.Contains(string(out), "partial") {
		t.Fatalf("capability report omits enforcement state or evidence: %s", out)
	}
	if err := agentContractsCapabilitiesCmd.RunE(agentContractsCapabilitiesCmd, []string{"unregistered"}); err == nil {
		t.Fatal("unknown adapter was accepted")
	}
}
