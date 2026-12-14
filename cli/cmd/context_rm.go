//go:build !wasm

package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/contextwrite"
	"github.com/spf13/cobra"
)

// ctxRmResult is the reported outcome of one discard. Referrers is always
// emitted, empty included, so "nothing named it" stays distinguishable from "the
// report did not run" — the same reason the search verbs carry their counters.
type ctxRmResult struct {
	Path             string   `json:"path" yaml:"path"`
	Kind             string   `json:"kind" yaml:"kind"`
	Moved            string   `json:"moved" yaml:"moved"`
	Referrers        []string `json:"referrers" yaml:"referrers"`
	ReferrersScanned bool     `json:"referrersScanned,omitempty" yaml:"referrersScanned,omitempty"`
	DryRun           bool     `json:"dryRun,omitempty" yaml:"dryRun,omitempty"`
}

func ctxTmpBundleCandidate(ref string) (string, bool) {
	if strings.TrimSpace(ref) == "" {
		return "", false
	}
	ref = filepath.Clean(ref)
	if filepath.IsAbs(ref) || ref == sdtTmpDir || strings.HasPrefix(ref, sdtTmpDir+string(filepath.Separator)) {
		return ref, true
	}
	if ref == gitIgnoreModeTmp {
		return sdtTmpDir, true
	}
	tmpPrefix := gitIgnoreModeTmp + string(filepath.Separator)
	if strings.HasPrefix(ref, tmpPrefix) {
		return filepath.Join(sdtTmpDir, strings.TrimPrefix(ref, tmpPrefix)), true
	}
	return "", false
}

func ctxValidateTmpBundleSource(root, source string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("temporary root is a symlink: %s", root)
	}
	lexicalRel, err := filepath.Rel(root, source)
	if err != nil || lexicalRel == "." || lexicalRel == ".." || strings.HasPrefix(lexicalRel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("bundle must be inside %s and cannot be the root", sdtTmpDir)
	}
	for dir := source; ; dir = filepath.Dir(dir) {
		entry, statErr := os.Lstat(dir)
		if statErr != nil {
			return statErr
		}
		if entry.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("temporary bundle path crosses a symlink: %s", dir)
		}
		if dir == root {
			break
		}
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("resolve temporary root: %w", err)
	}
	pathReal, err := filepath.EvalSymlinks(source)
	if err != nil {
		return fmt.Errorf("resolve temporary bundle: %w", err)
	}
	rel, err := filepath.Rel(rootReal, pathReal)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("bundle must be inside %s and cannot be the root", sdtTmpDir)
	}
	return nil
}

func ctxTmpBundlePath(ref string) (string, bool, error) {
	candidate, ok := ctxTmpBundleCandidate(ref)
	if !ok {
		return "", false, nil
	}
	absolute, err := filepath.Abs(candidate)
	if err != nil {
		return "", false, err
	}
	info, err := os.Lstat(absolute)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if target, targetErr := os.Stat(absolute); targetErr == nil && target.IsDir() {
			return "", true, fmt.Errorf("temporary bundle path is a symlink: %s", absolute)
		}
		return "", false, nil
	}
	if !info.IsDir() {
		return "", false, nil
	}
	if err := ctxValidateTmpBundleSource(sdtTmpDir, absolute); err != nil {
		return "", true, err
	}
	return absolute, true, nil
}

func ctxBundleDestination(src string) (string, error) {
	root, err := filepath.Abs(sdtTmpDir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, src)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("bundle must be inside %s and cannot be the root", sdtTmpDir)
	}
	dst := filepath.Join(sdtTrashDir, rel)
	contextRoot, err := filepath.Abs(sdtWorkDir)
	if err != nil {
		return "", err
	}
	for dir := filepath.Dir(dst); ; dir = filepath.Dir(dir) {
		if info, statErr := os.Lstat(dir); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("trash destination crosses a symlink: %s", dir)
		} else if statErr != nil && !os.IsNotExist(statErr) {
			return "", statErr
		}
		if dir == contextRoot || dir == filepath.Dir(dir) {
			break
		}
	}
	if _, err := os.Lstat(dst); err == nil {
		return "", fmt.Errorf("trash destination already exists: %s", dst)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return dst, nil
}

func ctxValidateBundleTree(root string) error {
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("temporary bundle contains a symlink: %s", path)
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return fmt.Errorf("temporary bundle contains a non-regular file: %s", path)
		}
		return nil
	})
}

// ctxRefTokenRegexp matches any of refs as a whole token, so a reference is not
// reported for a path that merely begins the same way (`...-old.md.bak` is not a
// reference to `...-old.md`).
func ctxRefTokenRegexp(refs []string) *regexp.Regexp {
	quoted := make([]string, 0, len(refs))
	for _, r := range refs {
		if r = strings.TrimSpace(r); r != "" {
			quoted = append(quoted, regexp.QuoteMeta(r))
		}
	}
	return regexp.MustCompile(`(^|[^A-Za-z0-9_./-])(` + strings.Join(quoted, "|") + `)($|[^A-Za-z0-9_./-])`)
}

// ctxReferrers lists the corpus documents that name path, tried in both spellings
// the corpus uses: the stored corpus-relative form (`notes/x.md`) and the on-disk
// one (`context/notes/x.md`).
//
// The match is deliberately shape-agnostic and is NOT the rewriter's. A rewriter
// only needs to see what it can edit — frontmatter block-list items and
// double-bracket wiki links — so it does not see the inline list
// `sdt context set links "['a.md']"` writes, which is the spelling the CLI itself
// produces. A report built on the rewriter's discovery would be silent about
// exactly the most common kind of reference.
func ctxReferrers(path string) ([]string, error) {
	pat := ctxRefTokenRegexp([]string{
		strings.TrimPrefix(filepath.ToSlash(path), "./"),
		ctxCorpusRef(path),
	})
	skip := map[string]bool{path: true}
	hits, err := ctxScanCorpusRefs(skip, func(_, content string) bool {
		return pat.MatchString(content)
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(hits)
	return hits, nil
}

// ctxTrashDestination returns where a discarded document goes: the same relative
// path under the trash, so which kind it was stays visible, with a timestamp
// inserted on a collision rather than an overwrite. Losing a file to a name clash
// inside a discard area would be the silent data loss the soft delete exists to
// avoid.
func ctxTrashDestination(path string) (string, error) {
	rel := filepath.ToSlash(path)
	if i := strings.LastIndex(rel, "/"+sdtWorkDir+"/"); i >= 0 {
		rel = rel[i+len(sdtWorkDir)+2:]
	} else {
		rel = strings.TrimPrefix(rel, sdtWorkDir+"/")
	}
	rel = strings.TrimPrefix(rel, "./")
	if rel == "" || rel == path || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("%s is not inside %s", path, sdtWorkDir)
	}
	dst := filepath.Join(sdtTrashDir, rel)
	if _, err := os.Stat(dst); err == nil {
		ext := filepath.Ext(dst)
		dst = strings.TrimSuffix(dst, ext) + "-" + contextNow().Format("20060102-150405") + ext
	}
	return dst, nil
}

// ctxMoveFile moves src to dst, creating the parent directory. A rename fails
// with EXDEV when the destination is another filesystem — possible when a project
// mounts the trash elsewhere — and only that case falls back to a copy and
// remove; any other failure is reported as it is, rather than retried as a
// different operation.
func ctxMoveFile(src, dst string, expected []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil { //#nosec G301 -- user work dir
		return err
	}
	root, err := contextProjectRoot(src)
	if err != nil {
		return err
	}
	return contextwrite.Move(root, src, dst, contextwrite.Digest(expected))
}

func outputRmResult(cmd *cobra.Command, res ctxRmResult) {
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
		verb := "moved"
		if res.DryRun {
			verb = "would move"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s %s → %s\n", verb, res.Path, res.Moved)
		if !res.ReferrersScanned {
			b.WriteString("  document references were not scanned for this bundle\n")
		} else {
			switch len(res.Referrers) {
			case 0:
				b.WriteString("  no document references it\n")
			default:
				fmt.Fprintf(&b, "  %d document(s) still reference it:\n", len(res.Referrers))
				for _, r := range res.Referrers {
					fmt.Fprintf(&b, "    %s\n", r)
				}
			}
		}
		outputString(cmd, b.String())
	}
}

var contextRmCmd = &cobra.Command{
	Use:   "rm <ref>",
	Short: "Discard a document by moving it into context/.trash",
	Long: `Discard a document: move the file into ` + "`context/.trash`" + `, leaving its bytes
untouched.

WHEN — the file itself must go: a wrong capture, a scratch document, something the
session created and should not have. This is an **editing** command, not a
management one; ` + "`sdt context deprecate`" + ` is the command for "keep it, stop
trusting it".

For a complete disposable capture bundle, pass a directory below ` + "`context/.tmp/`" + `.
The directory moves to the matching path below ` + "`context/.trash/`" + `; symlinks and an
existing destination are refused before the move. A rejected bundle remains in
place. Install the optional local staged-path guard with
` + "`git config core.hooksPath .githooks`" + `; CI checks introduced committed paths.
Both checks detect additions under ` + "`context/.tmp/`" + ` and ` + "`context/.trash/`" + `, including
force-added files. Git hooks can be bypassed with ` + "`--no-verify`" + `; CI blocks
integration, not local commits.

WHEN NOT — the document is still worth reading: ` + "`deprecate`" + ` retires it in place
and no reference breaks. You want the corpus left consistent and are willing to
spend the round trips: this command moves the file and **reports** the documents
that referenced it rather than repairing them.

RETURNS — the path, the type, where the file went, and the documents that named
it, so the caller can decide what to do about them. The report is the point: a
reference into the trash would survive until the first ` + "`clean --trash`" + ` and then
break with nothing to notice it, so the repair is left where the decision is.

The move is recoverable by construction — the file is one directory away — which
is why there is no confirmation flag to pass. A name already present in the trash
is not overwritten: the file lands with a timestamp instead.

EXAMPLE — ` + "`sdt context rm notes/20260101-000000-scratch`" + `
          ` + "`sdt context rm --type notes --slug scratch --dry-run`" + `
          ` + "`sdt context rm tmp/research/<run-id>`" + ``,
	Example: `  sdt context rm notes/20260101-000000-scratch
  sdt context rm analysis/20260101-000000-abandoned --dry-run
  sdt context rm tmp/research/20261204-091500-topic
  sdt context rm --type notes --slug scratch --format json`,
	Args: cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		if len(args) == 1 {
			bundle, ok, bundleErr := ctxTmpBundlePath(args[0])
			exitWithError(cmd, bundleErr)
			if ok {
				dst, err := ctxBundleDestination(bundle)
				exitWithError(cmd, err)
				if err := ctxValidateBundleTree(bundle); err != nil {
					exitWithError(cmd, err)
				}
				sourceRef, err := filepath.Rel(ctxCwd(), bundle)
				exitWithError(cmd, err)
				res := ctxRmResult{Path: filepath.ToSlash(sourceRef), Kind: "bundle", Moved: filepath.ToSlash(dst), Referrers: []string{}}
				if getBoolFlag(cmd, "dry-run", false) {
					res.DryRun = true
					outputRmResult(cmd, res)
					return
				}
				if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil { //#nosec G301 -- user work dir
					exitWithError(cmd, err)
				}
				if err := os.Rename(bundle, dst); err != nil {
					exitWithError(cmd, err)
				}
				outputRmResult(cmd, res)
				return
			}
		}
		doc, err := resolveContextDoc(cmd, args)
		exitWithError(cmd, err)
		dst, err := ctxTrashDestination(doc.Path)
		exitWithError(cmd, err)
		referrers, err := ctxReferrers(doc.Path)
		exitWithError(cmd, err)
		if referrers == nil {
			referrers = []string{}
		}

		res := ctxRmResult{Path: doc.Path, Kind: doc.Type.kind, Moved: dst, Referrers: referrers, ReferrersScanned: true}
		if getBoolFlag(cmd, "dry-run", false) {
			res.DryRun = true
			outputRmResult(cmd, res)
			return
		}
		data, readErr := os.ReadFile(doc.Path) //#nosec G304 -- user work file
		exitWithError(cmd, readErr)
		if err := ctxMoveFile(doc.Path, dst, data); err != nil {
			exitWithError(cmd, err)
			return
		}
		// The document set changed, so the generated index is regenerated: an
		// entry that outlived its file would be a broken link nobody authored.
		if _, err := ctxRegenerateIndex(); err != nil {
			exitWithError(cmd, err)
		}
		outputRmResult(cmd, res)
	},
}

func init() {
	contextRmCmd.Flags().Bool("dry-run", false, "Report the move and the referrers without moving anything")
	addContextStatusRefFlags(contextRmCmd)
}
