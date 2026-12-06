package main

import (
	"strings"
	"testing"
)

func TestChecksForFullCIGroups(t *testing.T) {
	cases := map[string][]string{
		"test":     {"format", "modules", "entry-metadata", "delivery-tool-test", "vet", "test", "coverage"},
		"build":    {"build"},
		"lint":     {"lint"},
		"web":      {"web"},
		"vuln":     {"govulncheck"},
		"security": {"govulncheck", "gosec", "trivy"},
	}
	for group, want := range cases {
		t.Run(group, func(t *testing.T) {
			checks := checksForGroup(group)
			got := make([]string, len(checks))
			for i, check := range checks {
				got[i] = check.Name
			}
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("checks = %v, want %v", got, want)
			}
		})
	}
	if checksForGroup("unknown") != nil {
		t.Fatal("unknown group was accepted")
	}
}

func TestCommandForEveryFullCICheck(t *testing.T) {
	for _, check := range fullChecks {
		if _, err := commandFor(Check{Name: check.name}); err != nil {
			t.Errorf("command for %s: %v", check.name, err)
		}
	}
	if _, err := commandFor(Check{Name: "unknown"}); err == nil {
		t.Fatal("unknown check was accepted")
	}
}

func TestRunAtRequiresAFullNamedCIGroup(t *testing.T) {
	for _, args := range [][]string{{}, {"--full"}, {"--group", "test"}} {
		if err := runAt(args, nil, nil, t.TempDir()); err == nil {
			t.Errorf("runAt(%v) unexpectedly succeeded", args)
		}
	}
}
