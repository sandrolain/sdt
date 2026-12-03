package agentcontract

import "testing"

import "strings"

func TestContractRegisterIsCompleteAndIndependent(t *testing.T) {
	all := List()
	if len(all) != 8 {
		t.Fatalf("got %d contracts, want 8", len(all))
	}
	seen := map[string]bool{}
	for _, c := range all {
		if c.ID == "" || seen[c.ID] {
			t.Fatalf("empty or duplicate id %q", c.ID)
		}
		seen[c.ID] = true
		if c.Title == "" || c.Mission == "" || len(c.Responsibilities) == 0 || len(c.Inputs) == 0 || len(c.Outputs) == 0 || len(c.Roles) == 0 || len(c.Profiles) == 0 || len(c.Evidence) == 0 {
			t.Errorf("incomplete contract %q", c.ID)
		}
	}
	all[0].Roles[0] = "mutated"
	again, _ := Lookup("project-analyst")
	if again.Roles[0] == "mutated" {
		t.Fatal("List exposed mutable canonical data")
	}
}

func TestLookupRejectsUnknownID(t *testing.T) {
	if _, err := Lookup("unknown"); err == nil {
		t.Fatal("unknown contract accepted")
	}
}

func TestCapabilityEvidenceNeedsEvidenceForPositiveClaims(t *testing.T) {
	if err := (CapabilityEvidence{Adapter: "acp", Capability: "read-only", Status: CapabilitySupported}).Validate(); err == nil {
		t.Fatal("supported claim without evidence accepted")
	}
	for _, status := range []CapabilityStatus{CapabilityPartial, CapabilityUnsupported, CapabilityUnverified} {
		item := CapabilityEvidence{Adapter: "acp", Capability: "read-only", Status: status}
		if status == CapabilityPartial {
			item.Evidence = "limited"
		}
		if err := item.Validate(); err != nil {
			t.Errorf("%s: %v", status, err)
		}
	}
}

func TestACPCapabilityReportDoesNotOverclaimEnforcement(t *testing.T) {
	got := ACPBaseline()
	if len(got) == 0 {
		t.Fatal("empty ACP capability report")
	}
	for _, item := range got {
		if err := item.Validate(); err != nil {
			t.Errorf("invalid capability report entry: %v", err)
		}
	}
	for _, id := range []string{"nested-agent-control"} {
		found := false
		for _, item := range got {
			if item.Capability == id && item.Status == CapabilityUnverified {
				found = true
			}
		}
		if !found {
			t.Errorf("%s must remain unverified", id)
		}
	}
	for _, id := range []string{"read-only-enforcement", "path-scoped-enforcement", "tester-probe-isolation", "resolved-model-identity", "review-revision-binding"} {
		found := false
		for _, item := range got {
			if item.Capability == id && item.Status == CapabilityPartial && item.Evidence != "" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s must be partial with evidence", id)
		}
	}
}

func TestReviewRequiresRevisionAndDistinctResolvedModels(t *testing.T) {
	base := ReviewIdentity{AuthorModel: "vendor/model-a", ReviewerModel: "vendor/model-b", Revision: "sha256:abc"}
	if !ReviewAvailable(base) {
		t.Fatal("distinct known models and revision should permit review")
	}
	for _, candidate := range []ReviewIdentity{{ReviewerModel: base.ReviewerModel, Revision: base.Revision}, {AuthorModel: base.AuthorModel, ReviewerModel: base.AuthorModel, Revision: base.Revision}, {AuthorModel: base.AuthorModel, ReviewerModel: base.ReviewerModel}} {
		if ReviewAvailable(candidate) {
			t.Errorf("incomplete or non-independent review accepted: %#v", candidate)
		}
	}
}

func TestContractsContainNoVendorSpecificIdentifiers(t *testing.T) {
	for _, contract := range List() {
		joined := strings.ToLower(contract.ID + " " + contract.Mission + " " + strings.Join(contract.Responsibilities, " ") + " " + strings.Join(contract.Excluded, " "))
		for _, vendor := range []string{"codex", "openai", "anthropic", "gemini", "claude"} {
			if strings.Contains(joined, vendor) {
				t.Errorf("contract %q contains vendor-specific text %q", contract.ID, vendor)
			}
		}
	}
}
