package cmd

import (
	"io"
	"os"
	"strings"
	"testing"
)

const chapterlessArtifact = `---
source: test
---

# Preface

Why.

# Soil

Loose soil drains well.

# Watering

Water when dry.
`

// runChapterlessCoverage runs the coverage command and returns stdout and stderr.
func runChapterlessCoverage(t *testing.T, page string) (string, string) {
	t.Helper()
	setupContextProject(t)
	writeCtxDoc(t, "context/.refs/converted/book-abcdef123456.md", chapterlessArtifact)
	writeCtxDoc(t, "context/wiki/sources/book.md", page)

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = old }()
	out := execute(t, contextWikiCoverageCmd, nil,
		"sources/book", "--artifact", "refs/converted/book-abcdef123456.md", "--format", "text")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	errOut, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out), string(errOut)
}

func TestWikiCoverageChapterlessSectionsAreOwed(t *testing.T) {
	out, errOut := runChapterlessCoverage(t, covRunIndexPage)
	if !strings.Contains(out, "gap=2") {
		t.Errorf("want two owed gaps:\n%s", out)
	}
	if strings.Contains(errOut, "not-conceptual") {
		t.Errorf("unexpected warning:\n%s", errOut)
	}
}

func TestWikiCoverageWarnsOnStoredNotConceptual(t *testing.T) {
	page := covRunIndexPage + "- L9 · Soil · CLOSED · not-conceptual · —\n"
	out, errOut := runChapterlessCoverage(t, page)
	if !strings.Contains(out, "gap=1") {
		t.Errorf("the stored disposition must be kept:\n%s", out)
	}
	if !strings.Contains(errOut, `L9 "Soil" is marked not-conceptual`) {
		t.Errorf("missing warning:\n%s", errOut)
	}
}
