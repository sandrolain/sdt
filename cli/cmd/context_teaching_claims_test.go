package cmd

import (
	"os"
	"strings"
	"testing"
)

const teachingClaimsPage = `---
kind: wiki
id: architecture/alpha
title: Alpha
type: concept
status: draft
summary: s
relations: {}
tags: [test]
sources: []
---

## Claims

1. {#claim-1} <!-- c-aaaaaaaa --> First statement.
2. {#claim-2} <!-- c-bbbbbbbb --> Second statement.
`

const teachingClaimsPackage = `---
kind: teaching
id: architecture/alpha
concept: architecture/alpha
summary: s
status: draft
matter: present
claims: {c-bbbbbbbb: "000000000000", c-cccccccc: "111111111111"}
privacy: none
---

## Matter

kept body
`

const teachingClaimsPath = "context/teaching/architecture/alpha.md"

func teachingClaimsFixture(t *testing.T) {
	t.Helper()
	setupContextProject(t)
	writeCtxDoc(t, "context/wiki/architecture/alpha.md", teachingClaimsPage)
	writeCtxDoc(t, teachingClaimsPath, teachingClaimsPackage)
}

func readTeachingPackage(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(teachingClaimsPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTeachingClaimsDryRun(t *testing.T) {
	teachingClaimsFixture(t)
	out := string(execute(t, contextTeachingClaimsCmd, nil, "architecture/alpha"))
	for _, want := range []string{"added    c-aaaaaaaa", "changed  c-bbbbbbbb recorded 000000000000", "removed  c-cccccccc"} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}
	if readTeachingPackage(t) != teachingClaimsPackage {
		t.Error("a comparison changed the package")
	}
}

func TestTeachingClaimsWriteKeepsChangedDigestUntilNamed(t *testing.T) {
	teachingClaimsFixture(t)
	execute(t, contextTeachingClaimsCmd, nil, "architecture/alpha", "--write")
	got := readTeachingPackage(t)
	for _, want := range []string{"c-aaaaaaaa:", `c-bbbbbbbb: "000000000000"`, `c-cccccccc: "111111111111"`, "privacy: none", "kept body"} {
		if !strings.Contains(got, want) {
			t.Errorf("package is missing %q:\n%s", want, got)
		}
	}

	execute(t, contextTeachingClaimsCmd, nil, "architecture/alpha", "--write", "--claim", "c-bbbbbbbb")
	got = readTeachingPackage(t)
	if strings.Contains(got, "000000000000") || !strings.Contains(got, "c-cccccccc") {
		t.Errorf("named claim was not replaced, or a removed entry was deleted:\n%s", got)
	}
	out := string(execute(t, contextTeachingClaimsCmd, nil, "architecture/alpha", "--format", "json"))
	if strings.Contains(out, `"changed"`) || strings.Contains(out, `"added"`) {
		t.Errorf("map is not current:\n%s", out)
	}
}

func TestTeachingClaimsRefusals(t *testing.T) {
	for name, args := range map[string][]string{
		"claim without write": {"architecture/alpha", "--claim", "c-bbbbbbbb"},
		"claim not changed":   {"architecture/alpha", "--write", "--claim", "c-aaaaaaaa"},
		"path escape":         {"../alpha"},
		"case document":       {"cases/unit"},
		"no page":             {"architecture/missing"},
	} {
		teachingClaimsFixture(t)
		t.Run(name, func(t *testing.T) {
			shouldExitWithCode(t, 1, func() string {
				return string(execute(t, contextTeachingClaimsCmd, nil, args...))
			})
		})
	}
	teachingClaimsFixture(t)
	writeCtxDoc(t, "context/wiki/architecture/beta.md", strings.ReplaceAll(teachingClaimsPage, "alpha", "beta"))
	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextTeachingClaimsCmd, nil, "architecture/beta"))
	})
}

func TestTeachingClaimsReachableFromKnowledgeRoot(t *testing.T) {
	cmd, _, err := NewKnowledgeRoot(KnowledgeDependencies{}).Find([]string{"context", "teaching", "claims"})
	if err != nil || cmd.Name() != "claims" {
		t.Fatalf("sdtkb context teaching claims is not reachable: %v, %v", cmd, err)
	}
}
