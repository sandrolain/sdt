package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/contextpaths"
	"github.com/spf13/cobra"
)

type contextDirsMigrationEntry struct {
	Legacy string `json:"legacy" yaml:"legacy"`
	Hidden string `json:"hidden" yaml:"hidden"`
	State  string `json:"state" yaml:"state"`
}

const (
	contextDirsStateConflict     = "conflict"
	contextDirsStatePlanned      = "planned"
	contextDirsStateMoved        = "moved"
	contextDirsStateAlreadyMoved = "already_migrated"
	contextDirsStateAbsent       = "absent"
)

type contextDirsMigrationResult struct {
	Applied   bool                        `json:"applied" yaml:"applied"`
	Entries   []contextDirsMigrationEntry `json:"entries" yaml:"entries"`
	Conflicts []string                    `json:"conflicts,omitempty" yaml:"conflicts,omitempty"`
}

type contextDirsMigrationPlan struct {
	root      string
	entries   []contextDirsMigrationEntry
	conflicts []string
}

var contextDirsRename = os.Rename

var contextMigrateDirsCmd = &cobra.Command{
	Use:   "migrate-dirs",
	Short: "Move context storage into dot-prefixed directories",
	Long: `Preview or apply the migration of context/tmp, context/trash, and
context/refs to context/.tmp, context/.trash, and context/.refs. Preview is the
default. Existing data is moved as whole directories; file contents, manifests,
and logical refs/ citations are not rewritten. If either root in a pair exists
at both paths, the complete migration stops before any move.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		root := sdtProjectRoot()
		if root == "" {
			return fmt.Errorf("no project root found; initialize the project before migrating context directories")
		}
		plan, err := planContextDirsMigration(root)
		if err != nil {
			return err
		}
		result := contextDirsMigrationResult{Entries: plan.entries, Conflicts: plan.conflicts}
		if len(plan.conflicts) > 0 {
			outputContextDirsMigration(cmd, result)
			return fmt.Errorf("migration stopped: %d conflict(s); no directories moved", len(plan.conflicts))
		}
		if !getBoolFlag(cmd, "apply", false) {
			outputContextDirsMigration(cmd, result)
			return nil
		}
		if err := applyContextDirsMigration(plan); err != nil {
			return err
		}
		result.Applied = true
		for i := range result.Entries {
			switch result.Entries[i].State {
			case contextDirsStatePlanned:
				result.Entries[i].State = contextDirsStateMoved
			}
		}
		outputContextDirsMigration(cmd, result)
		return nil
	},
}

func init() {
	contextMigrateDirsCmd.Flags().Bool("apply", false, "move the directories; without this flag, print a dry-run")
	contextCmd.AddCommand(contextMigrateDirsCmd)
}

func planContextDirsMigration(root string) (contextDirsMigrationPlan, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return contextDirsMigrationPlan{}, fmt.Errorf("resolve project root: %w", err)
	}
	plan := contextDirsMigrationPlan{root: absRoot}
	for _, pair := range [][2]string{
		{contextpaths.LegacyTmp, sdtTmpDir},
		{contextpaths.LegacyTrash, sdtTrashDir},
		{contextpaths.LegacyRefs, sdtRefsDir},
	} {
		legacy := filepath.Join(absRoot, filepath.FromSlash(pair[0]))
		hidden := filepath.Join(absRoot, filepath.FromSlash(pair[1]))
		legacyInfo, legacyErr := os.Lstat(legacy)
		if legacyErr != nil && !errors.Is(legacyErr, os.ErrNotExist) {
			return contextDirsMigrationPlan{}, fmt.Errorf("inspect legacy root %s: %w", pair[0], legacyErr)
		}
		hiddenInfo, hiddenErr := os.Lstat(hidden)
		if hiddenErr != nil && !errors.Is(hiddenErr, os.ErrNotExist) {
			return contextDirsMigrationPlan{}, fmt.Errorf("inspect destination root %s: %w", pair[1], hiddenErr)
		}
		legacyExists := legacyErr == nil
		hiddenExists := hiddenErr == nil
		entry := contextDirsMigrationEntry{Legacy: pair[0], Hidden: pair[1]}
		switch {
		case legacyExists && hiddenExists:
			entry.State = contextDirsStateConflict
			plan.conflicts = append(plan.conflicts, pair[0]+" and "+pair[1]+" both exist")
		case legacyExists && (legacyInfo.Mode()&os.ModeSymlink != 0 || !legacyInfo.IsDir()):
			entry.State = contextDirsStateConflict
			plan.conflicts = append(plan.conflicts, pair[0]+" is not a real directory")
		case hiddenExists && (hiddenInfo.Mode()&os.ModeSymlink != 0 || !hiddenInfo.IsDir()):
			entry.State = contextDirsStateConflict
			plan.conflicts = append(plan.conflicts, pair[1]+" is not a real directory")
		case legacyExists:
			entry.State = contextDirsStatePlanned
		case hiddenExists:
			entry.State = contextDirsStateAlreadyMoved
		default:
			entry.State = contextDirsStateAbsent
		}
		plan.entries = append(plan.entries, entry)
	}
	return plan, nil
}

func applyContextDirsMigration(plan contextDirsMigrationPlan) error {
	if len(plan.conflicts) > 0 {
		return fmt.Errorf("migration stopped: %s", strings.Join(plan.conflicts, "; "))
	}
	var moved []contextDirsMigrationEntry
	for _, entry := range plan.entries {
		if entry.State != contextDirsStatePlanned {
			continue
		}
		legacy := filepath.Join(plan.root, filepath.FromSlash(entry.Legacy))
		hidden := filepath.Join(plan.root, filepath.FromSlash(entry.Hidden))
		if _, err := os.Lstat(hidden); err == nil {
			return rollbackContextDirsMigration(plan.root, moved, fmt.Errorf("destination appeared during migration: %s", entry.Hidden))
		} else if !errors.Is(err, os.ErrNotExist) {
			return rollbackContextDirsMigration(plan.root, moved, fmt.Errorf("inspect destination %s: %w", entry.Hidden, err))
		}
		if err := contextDirsRename(legacy, hidden); err != nil {
			return rollbackContextDirsMigration(plan.root, moved, fmt.Errorf("move %s to %s: %w", entry.Legacy, entry.Hidden, err))
		}
		moved = append(moved, entry)
	}
	return nil
}

func rollbackContextDirsMigration(root string, moved []contextDirsMigrationEntry, cause error) error {
	var rollbackErrors []string
	for i := len(moved) - 1; i >= 0; i-- {
		entry := moved[i]
		legacy := filepath.Join(root, filepath.FromSlash(entry.Legacy))
		hidden := filepath.Join(root, filepath.FromSlash(entry.Hidden))
		if err := contextDirsRename(hidden, legacy); err != nil {
			rollbackErrors = append(rollbackErrors, fmt.Sprintf("%s → %s: %v", entry.Hidden, entry.Legacy, err))
		}
	}
	if len(rollbackErrors) > 0 {
		return fmt.Errorf("%w; rollback incomplete: %s", cause, strings.Join(rollbackErrors, "; "))
	}
	return fmt.Errorf("%w; prior moves rolled back", cause)
}

func outputContextDirsMigration(cmd *cobra.Command, result contextDirsMigrationResult) {
	switch getFormat(cmd) {
	case fmtJSON:
		out, err := json.MarshalIndent(result, "", "  ")
		exitWithError(cmd, err)
		outputBytes(cmd, out)
	case fmtYAML:
		out, err := yaml.Marshal(result)
		exitWithError(cmd, err)
		outputBytes(cmd, out)
	default:
		var b strings.Builder
		for _, entry := range result.Entries {
			verb := entry.State
			switch entry.State {
			case contextDirsStatePlanned:
				verb = "would move"
			case contextDirsStateMoved:
				verb = "moved"
			case contextDirsStateAlreadyMoved:
				verb = "already migrated"
			}
			fmt.Fprintf(&b, "%s: %s → %s\n", verb, entry.Legacy, entry.Hidden)
		}
		for _, conflict := range result.Conflicts {
			fmt.Fprintf(&b, "conflict: %s\n", conflict)
		}
		if result.Applied {
			b.WriteString("migration applied\n")
		} else {
			b.WriteString("dry-run: pass --apply to move directories\n")
		}
		outputString(cmd, b.String())
	}
}
