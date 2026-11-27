//go:build !wasm

package cmd

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestContextNewDecisionPreservesSources(t *testing.T) {
	runInTempDir(t)

	first := "analysis/20261115-100000-first.md"
	second := "analysis/20261115-110000-second.md"
	out := string(execute(t, contextNewCmd, nil,
		"--type", "decision", "--title", "Source provenance", "--slug", "source-provenance",
		"--summary", "Keep decision sources", "--number", "0042",
		"--source", first, "--source", second, "--source", first,
	))
	path := strings.TrimSpace(out)
	if want := filepath.Join("context", "decisions", "0042-source-provenance.md"); path != want {
		t.Fatalf("created path = %q, want %q", path, want)
	}
	content := mustReadFile(t, path)
	want := []string{first, second}
	for _, field := range []string{ctxFrontmatterSources, ctxFrontmatterLinks} {
		if got := parseFrontmatterList(content, field); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v\n%s", field, got, want, content)
		}
	}
	if got := frontmatterField(content, "number"); got != "0042" {
		t.Errorf("number = %q, want 0042", got)
	}
	if got := frontmatterField(content, "summary"); got != "Keep decision sources" {
		t.Errorf("summary = %q, want preserved summary", got)
	}
}

func TestContextNewDecisionWithoutSourcesKeepsDefaults(t *testing.T) {
	runInTempDir(t)

	out := strings.TrimSpace(string(execute(t, contextNewCmd, nil,
		"--type", "decision", "--title", "No source", "--slug", "no-source", "--number", "0043",
	)))
	content := mustReadFile(t, out)
	for _, field := range []string{ctxFrontmatterSources, ctxFrontmatterLinks} {
		if got := parseFrontmatterList(content, field); len(got) != 0 {
			t.Errorf("%s = %v, want no references", field, got)
		}
	}
}
