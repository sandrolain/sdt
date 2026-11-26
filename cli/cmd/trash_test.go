//go:build !wasm

package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/corpus"
)

// TestWorkspaceTrashLayout pins the merged trash layout while keeping the
// default ignore scope limited to generated docs and temporary files.
func TestWorkspaceTrashLayout(t *testing.T) {
	runInTempDir(t)
	ensureWorkDirs(false)

	if _, err := os.Stat(sdtTrashDir); err != nil {
		t.Errorf("the trash is part of the layout and must be created with it: %v", err)
	}
	if _, err := os.Stat("context/deprecated"); !os.IsNotExist(err) {
		t.Errorf("context/deprecated must not exist (err=%v)", nil)
	}
	for _, d := range agentVerifyWorkDirs {
		if strings.Contains(d, "deprecated") {
			t.Errorf("the verify list still names %s", d)
		}
	}
	if !strings.Contains(strings.Join(agentVerifyWorkDirs, " "), sdtTrashDir) {
		t.Errorf("the verify list must name %s", sdtTrashDir)
	}
	if strings.Contains(strings.Join(gitIgnoreWorkEntries, " "), sdtTrashDir) {
		t.Errorf("the minimal ignore scope must not include %s/", sdtTrashDir)
	}
	if !strings.Contains(strings.Join(gitIgnoreWorkEntries, " "), "context/tmp") ||
		!strings.Contains(strings.Join(gitIgnoreWorkEntries, " "), "context/sdtdocs") {
		t.Error("the minimal ignore scope must include context/tmp and context/sdtdocs")
	}

	readme := sdtWorkReadmeContent()
	if strings.Contains(readme, "context/deprecated") {
		t.Error("the generated workspace README still names the removed graveyard")
	}
	if !strings.Contains(readme, "context/trash") {
		t.Error("the generated workspace README must name the trash")
	}
}

// TestTrashIsExcludedFromTheCorpus pins the served-knowledge side of the
// exclusion, which is the one that decides whether `context search` can answer
// with a discarded document.
func TestTrashIsExcludedFromTheCorpus(t *testing.T) {
	if !corpus.ExcludedPath("context/trash/notes/x.md") {
		t.Error("a trashed document must be excluded from the served corpus")
	}
	if !corpus.ExcludedPath(sdtTrashDir) {
		t.Error("the trash directory must be excluded")
	}
	if corpus.ExcludedPath("context/notes/x.md") {
		t.Error("a live document must stay served")
	}
}
