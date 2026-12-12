//go:build !wasm

package cmd

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"
)

// ctxCleanTarget reports the files removed from one target and the paths whose
// removal or inspection failed. Directories are never counted as removed files.
type ctxCleanTarget struct {
	Dir      string            `json:"dir" yaml:"dir"`
	Files    []string          `json:"files" yaml:"files"`
	Count    int               `json:"count" yaml:"count"`
	Failures []ctxCleanFailure `json:"failures,omitempty" yaml:"failures,omitempty"`
}

type ctxCleanFailure struct {
	Path  string `json:"path" yaml:"path"`
	Error string `json:"error" yaml:"error"`
}

// ctxCleanResult is the reported outcome. Every requested target appears, empty
// included, so "nothing was there" is distinguishable from "the target was not
// reached".
type ctxCleanResult struct {
	Targets []ctxCleanTarget `json:"targets" yaml:"targets"`
	DryRun  bool             `json:"dryRun,omitempty" yaml:"dryRun,omitempty"`
}

// ctxCleanTargets maps the flags to the directories to empty, in a stable order.
// It reads the flags only: whether a target exists is a question for the plan
// below, and answering it here would let an absent directory look like a refused
// invocation.
func ctxCleanTargets(cmd *cobra.Command) []string {
	var dirs []string
	if getBoolFlag(cmd, "trash", false) {
		dirs = append(dirs, sdtTrashDir)
	}
	if getBoolFlag(cmd, "tmp", false) {
		dirs = append(dirs, sdtTmpDir)
	}
	return dirs
}

// ctxCleanPlan lists the files a target holds, sorted, relative to the corpus
// root, and retains per-entry scan errors so one unreadable path does not hide
// the rest. A missing target is an empty plan rather than an error.
func ctxCleanPlan(dir string, cutoff time.Time) ([]string, []ctxCleanFailure, error) {
	var files []string
	var failures []ctxCleanFailure
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path != dir || !os.IsNotExist(err) {
				failures = append(failures, ctxCleanFailure{Path: filepath.ToSlash(path), Error: err.Error()})
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !cutoff.IsZero() {
			info, ierr := d.Info()
			if ierr != nil {
				failures = append(failures, ctxCleanFailure{Path: filepath.ToSlash(path), Error: ierr.Error()})
				return nil
			}
			if !info.ModTime().Before(cutoff) {
				return nil
			}
		}
		files = append(files, filepath.ToSlash(path))
		return nil
	})
	if err != nil {
		return nil, failures, err
	}
	sort.Strings(files)
	return files, failures, nil
}

// ctxCleanRemove is a seam for deterministic per-item failure coverage.
var ctxCleanRemove = os.Remove

// ctxCleanRemovePlanned attempts every file and, for an unfiltered sweep,
// removes empty nested directories while retaining dir itself. File failures
// stay attached to their path; a later failure cannot hide earlier successes.
func ctxCleanRemovePlanned(dir string, files []string, cutoff time.Time) ([]string, []ctxCleanFailure) {
	removed := make([]string, 0, len(files))
	var failures []ctxCleanFailure
	for _, file := range files {
		if err := ctxCleanRemove(file); err != nil {
			failures = append(failures, ctxCleanFailure{Path: file, Error: err.Error()})
			continue
		}
		removed = append(removed, file)
	}
	if !cutoff.IsZero() {
		return removed, failures
	}

	dirs, dirFailures := ctxCleanDirectories(dir)
	failures = append(failures, dirFailures...)
	for _, path := range dirs {
		entries, err := os.ReadDir(path)
		if os.IsNotExist(err) || (err == nil && len(entries) > 0) {
			continue
		}
		if err != nil {
			failures = append(failures, ctxCleanFailure{Path: path, Error: err.Error()})
			continue
		}
		if err := ctxCleanRemove(path); err != nil && !os.IsNotExist(err) {
			failures = append(failures, ctxCleanFailure{Path: path, Error: err.Error()})
		}
	}
	return removed, failures
}

func ctxCleanDirectories(dir string) ([]string, []ctxCleanFailure) {
	var dirs []string
	var failures []ctxCleanFailure
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path != dir || !os.IsNotExist(err) {
				failures = append(failures, ctxCleanFailure{Path: filepath.ToSlash(path), Error: err.Error()})
			}
			return nil
		}
		if d.IsDir() && path != dir {
			dirs = append(dirs, path)
		}
		return nil
	})
	if err != nil {
		failures = append(failures, ctxCleanFailure{Path: filepath.ToSlash(dir), Error: err.Error()})
	}
	sort.SliceStable(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	return dirs, failures
}

func outputCleanResult(cmd *cobra.Command, res ctxCleanResult) {
	switch getFormat(cmd) {
	case fmtJSON:
		out, err := json.MarshalIndent(res, "", "  ")
		exitWithError(cmd, err)
		outputBytes(cmd, out)
	case fmtYAML:
		out, err := yaml.Marshal(res)
		exitWithError(cmd, err)
		outputBytes(cmd, out)
	default:
		var b strings.Builder
		for _, tg := range res.Targets {
			if res.DryRun {
				fmt.Fprintf(&b, "%s: would remove %d file(s)\n", tg.Dir, tg.Count)
			} else {
				fmt.Fprintf(&b, "%s: removed %d file(s)\n", tg.Dir, tg.Count)
			}
			for _, f := range tg.Files {
				fmt.Fprintf(&b, "  %s\n", f)
			}
			for _, failure := range tg.Failures {
				fmt.Fprintf(&b, "  failed %s: %s\n", failure.Path, failure.Error)
			}
		}
		outputString(cmd, b.String())
	}
}

var contextCleanCmd = &cobra.Command{
	Use:   materialStatusClean,
	Short: "Empty the discard areas: context/.trash and context/.tmp",
	Long: `Empty a discard area. ` + "`context rm`" + ` moves a document into ` + "`context/.trash`" + ` and
` + "`context/.tmp`" + ` collects scratch; nothing else removes either, so they grow until
this command is run.

WHEN — the discard areas have served their purpose: the work you might have
wanted back is behind you, and the scratch from a finished task is noise. Run it
alone or per directory as the argument to ` + "`sdt init --force`" + `, whose obsolete
files land in the same trash.

WHEN NOT — something might still be needed: ` + "`--dry-run`" + ` lists exactly what would
go and removes nothing, and a single file can be recovered from
` + "`context/.trash`" + ` until then. There is no rotation, no age threshold and no
recycle bin behind the recycle bin.

RETURNS — per target, files removed (or that would be) relative to the corpus
root, their count, and any paths that could not be removed or inspected with the
underlying reason. A failure does not stop later attempts; after the full report,
any partial failure exits 3. A missing or empty target reports nothing removed
and exits 0.

**A target is required.** An invocation with neither ` + "`--trash`" + ` nor ` + "`--tmp`" + ` is
refused before anything is read, and naming the target **is** the confirmation:
there is no second flag to pass, because choosing what to destroy is the whole
decision. Pass both to empty both in one run. Destruction never happens by
omission.

EXAMPLE — ` + "`sdt context clean --trash --dry-run`" + `
          ` + "`sdt context clean --trash --tmp`" + ``,
	Example: `  sdt context clean --trash --dry-run
  sdt context clean --trash
  sdt context clean --trash --tmp --format json`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		if getBoolFlag(cmd, "census", false) {
			runCleanCensus(cmd)
			return
		}
		dirs := ctxCleanTargets(cmd)
		if len(dirs) == 0 {
			exitWithError(cmd, fmt.Errorf("a target is required: pass --trash, --tmp, or both — this command never empties a directory it was not asked to"))
			return
		}
		dryRun := getBoolFlag(cmd, "dry-run", false)
		cutoff, err := ctxCleanCutoff(getStringFlag(cmd, "older-than", false))
		exitWithError(cmd, err)
		res := ctxCleanResult{Targets: make([]ctxCleanTarget, 0, len(dirs)), DryRun: dryRun}
		for _, dir := range dirs {
			files, planFailures, err := ctxCleanPlan(dir, cutoff)
			exitWithError(cmd, err)
			if files == nil {
				files = []string{}
			}
			target := ctxCleanTarget{Dir: dir, Files: files, Count: len(files), Failures: planFailures}
			res.Targets = append(res.Targets, target)
			if dryRun {
				continue
			}
			removed, failures := ctxCleanRemovePlanned(dir, files, cutoff)
			res.Targets[len(res.Targets)-1].Files = removed
			res.Targets[len(res.Targets)-1].Count = len(removed)
			res.Targets[len(res.Targets)-1].Failures = append(planFailures, failures...)
		}
		outputCleanResult(cmd, res)
		for _, target := range res.Targets {
			if len(target.Failures) > 0 {
				exitWithJunk(cmd, "context-clean-partial")
				return
			}
		}
	},
}

func init() {
	f := contextCleanCmd.Flags()
	f.Bool("trash", false, "Empty context/.trash")
	f.Bool("tmp", false, "Empty context/.tmp")
	f.Bool("dry-run", false, "List what would be removed without removing it")
	f.String("older-than", "", "Only files last modified before this: a duration (30d, 12h, 3w) or an RFC3339 timestamp")
	f.Bool("census", false, "Report the residue classes (tmp, orphan tasks, stale generated) instead of emptying a target")
	f.Bool("apply", false, "With --census: remove the files the census reported")
}
