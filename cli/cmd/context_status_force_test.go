package cmd

import (
	"path/filepath"
	"testing"
	"time"
)

// TestContextStatusForceCompletionRequiresReason keeps the override honest: a
// forced completion of a plan with open work is refused without a reason, and
// the document stays untouched.
func TestContextStatusForceCompletionRequiresReason(t *testing.T) {
	dir := runInTempDir(t)
	stubContextNow(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	analysis := writeCascadeAnalysis(t, dir, "20260101-000000-a", ctxWikiStatusActive)
	plan := writeCascadePlan(t, dir, "20260101-000000-a-plan", ctxWikiStatusActive, analysis, false)
	writeCascadeTask(t, dir, "20260101-000000-a-plan-phase-1", taskFileStatusInProgress, plan, " ")

	shouldExitWithCode(t, 1, func() string {
		return string(execute(t, contextStatusSetCmd, nil, plan, "--status", "completed", "--force"))
	})
	if got := frontmatterField(mustReadFile(t, filepath.Join(dir, plan)), ctxMapStatus); got != ctxWikiStatusActive {
		t.Fatalf("refused forced completion must not write, got status %q", got)
	}
}
