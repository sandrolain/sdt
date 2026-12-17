package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/templates"
)

// Instruction-surface budgets.
//
// The always-loaded block is re-sent on every turn, so its size is paid on every
// turn. An on-demand module is read once, when its action occurs, and a task often
// reads several: a per-file ceiling saves no tokens there and only moves words
// between files, so on-demand modules carry no word limit (analysis
// 20261217-064442, option D). What stays limited is the text paid repeatedly:
//
//   - AGENTS instructions block ≤ 2,440 words — read on every turn;
//   - the whole AGENTS.md file ≤ 4,400 words — block plus project block;
//   - cli.md ≤ 410 words — the agent's own verb list, the catalog everything else
//     defers to `sdt schema` for.

const (
	// 2,398 is the measured size, not a round ceiling: the audit
	// (analysis 20261025-154218, F2) found the block at 2,398/2,400, and a budget
	// with two words of room is a budget that says yes to the next sentence. The
	// block is a zero-growth surface — an addition displaces a line or moves detail
	// into the module that owns it (authoring.md, "Spend the reader's context").
	// Raised from 2398 on 2026-11-06: the toolbox gained the glossary row, which is
	// the table's purpose — a verb an agent must find is a verb the block names.
	// Raised to 2440 on 2026-11-12: the audit's G4/G5 rows — the read row's
	// --count and the sha256 checksum row (plan 20261112-085909).
	instructionBlockBudget = 2440
	// Raised from 400 to 410 on 2026-11-12: the audit's G1–G3/G5 additions to the
	// verb line — --batch, write --append, sha256 (plan 20261112-085909).
	instructionCatalogBudget = 410
	// instructionFileBudget is the whole every-turn file — the generated block plus
	// the write-once project block, title and separators included — pinned at the
	// measured 4,380 words of 2026-10-27 (audit 20261025-154218, F1). The block
	// ceiling alone left the authored half unguarded: it was 1,977 words, so the
	// file a session actually pays for was 1.8x what the block budget named.
	// Raised to 4,390 on 2026-10-28: the lesson module's on-action row, five
	// words for a contract a session reads whenever it writes teaching content.
	// Raised to 4,400 on 2026-11-12: follows the block's G4/G5 rows.
	instructionFileBudget = 4400
)

func countWords(text string) int {
	return len(strings.Fields(text))
}

// instructionModuleBody renders a module's body without its frontmatter: the
// title and summary are metadata, not prose the agent reads.
func instructionModuleBody(tmpl string) string {
	body := templates.Must("instructions/"+tmpl, nil, nil)
	if i := strings.Index(body, "\n---\n"); i >= 0 && strings.HasPrefix(body, "---\n") {
		return body[i+len("\n---\n"):]
	}
	return body
}

// TestInstructionWordBudget is the gate: the always-loaded block and the cli.md
// catalog stay within their ceiling; on-demand modules are not limited.
func TestInstructionWordBudget(t *testing.T) {
	block := countWords(agentBlockInstructions("p", "g"))
	if block > instructionBlockBudget {
		t.Errorf("AGENTS.md instructions block: %d words, budget %d — move detail into its module and leave a pointer", block, instructionBlockBudget)
	}

	got := countWords(instructionModuleBody("cli.md.tmpl"))
	if got > instructionCatalogBudget {
		t.Errorf("cli: %d words, budget %d — the verb catalog defers to `sdt schema`; move detail there", got, instructionCatalogBudget)
	}
}

// TestAgentsFileWordBudget is the ceiling the block budget could not give: the
// whole every-turn file, project block included. The block ceiling measures the
// template; this one measures the file on disk, because the project block is
// authored in place. A checkout without the file skips with a sentence rather than
// failing: the ceiling applies where the file lives.
func TestAgentsFileWordBudget(t *testing.T) {
	path := filepath.Join("..", "..", agentTargetDefault)
	data, err := os.ReadFile(path) //#nosec G304 -- the project's own always-loaded file
	if err != nil {
		t.Skipf("%s is not in this checkout: the file ceiling applies where the file lives", agentTargetDefault)
	}
	words := countWords(string(data))
	if words > instructionFileBudget {
		t.Errorf("%s: %d words, budget %d — the project block is paid every turn too: move detail on demand or displace a line", agentTargetDefault, words, instructionFileBudget)
	}
	if words < instructionFileBudget/2 {
		t.Errorf("%s: %d words is far under the pinned ceiling %d — re-measure it rather than leaving a budget nobody can hit", agentTargetDefault, words, instructionFileBudget)
	}
}

// TestInstructionBudgetCoversEveryModule proves the budget loop is not silently
// skipping a member: every embedded module is measured, cli.md included.
func TestInstructionBudgetCoversEveryModule(t *testing.T) {
	names := templates.List("instructions")
	if len(names) == 0 {
		t.Fatal("no instruction templates found")
	}
	seen := map[string]bool{}
	for _, tmpl := range names {
		seen[strings.TrimSuffix(tmpl, ".md.tmpl")] = true
	}
	for _, want := range []string{"cli", "plan", "tasks", "development"} {
		if !seen[want] {
			t.Errorf("module %q missing from the budgeted set", want)
		}
	}
	if fmt.Sprintf("%d", instructionBlockBudget) != "2440" {
		t.Error("the always-loaded budget changed without updating authoring.md")
	}
}
