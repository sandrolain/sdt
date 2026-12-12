package cmd

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const (
	repoArchiveLimit   = 64 << 20
	repoFileLimit      = 10000
	repoTimeout        = 3 * time.Minute
	repoGitHooksConfig = "core.hooksPath=/dev/null"
	repoOutputKey      = "output"
	repoOperationKey   = "operation"
	repoDiffName       = "diff"
)

var repoCommitPattern = regexp.MustCompile(`^(?:[0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`)

type repoCaptureReceipt struct {
	Source      string   `json:"source" yaml:"source"`
	URL         string   `json:"url" yaml:"url"`
	Commit      string   `json:"commit" yaml:"commit"`
	CapturePath string   `json:"capture_path" yaml:"capture_path"`
	Files       int      `json:"files" yaml:"files"`
	Bytes       int64    `json:"bytes" yaml:"bytes"`
	CapturedAt  string   `json:"captured_at" yaml:"captured_at"`
	Limitations []string `json:"limitations" yaml:"limitations"`
}

var repoCmd = &cobra.Command{
	Use:   "repo",
	Short: "Capture and inspect pinned public repository sources",
	Long:  "Capture a public repository source sheet at its pinned commit, inspect a pinned tree, or restore a missing capture. Repository files are treated as data and are never executed.",
}

var repoCaptureCmd = &cobra.Command{Use: "capture <source-sheet>", Short: "Capture the pinned commit from a source sheet", Long: "Fetch the source sheet's public HTTPS repository URL at its full commit pin and archive it under context/.refs/_repositories/. The transfer and archive are limited to 64 MiB and 10,000 files. Submodules, checkout filters, symlinks and special files are not materialized. Git archive attributes may exclude or substitute files; the receipt lists these limits. Repository content is never executed.", Args: cobra.ExactArgs(1), RunE: runRepoCapture}
var repoRestoreCmd = &cobra.Command{Use: "restore <source-sheet>", Short: "Restore a missing pinned repository capture", Long: "Restore a source sheet whose status is gone using only its public URL and full commit pin. The validated destination must not already exist. The free-form restore field is never executed; capture limitations are included in the receipt.", Args: cobra.ExactArgs(1), RunE: runRepoRestore}
var repoStatusCmd = &cobra.Command{Use: ctxMapStatus, Short: "Show the current repository's concise working-tree status", Args: cobra.NoArgs, RunE: runRepoLocal}
var repoDiffCmd = &cobra.Command{Use: repoDiffName, Short: "Show the current repository's diff against HEAD", Args: cobra.NoArgs, RunE: runRepoLocal}
var repoHistoryCmd = &cobra.Command{Use: "history", Short: "Show recent local repository history", Args: cobra.NoArgs, RunE: runRepoHistory}
var repoStashCmd = &cobra.Command{Use: "stash", Short: "Apply an exact stash entry by reference", Args: cobra.NoArgs}
var repoStashApplyCmd = &cobra.Command{Use: "apply <stash-ref>", Short: "Apply one explicitly named stash entry", Args: cobra.ExactArgs(1), RunE: runRepoStashApply}
var repoInspectCmd = &cobra.Command{
	Use: "inspect <source-sheet> [path]", Short: "Inspect files and history at the source sheet's pinned commit", Long: "Fetch the pinned public commit into a temporary bare repository, then list its tree, print one file, search tracked text files, or show bounded history. Output and temporary transfer are capped; no checkout or repository code execution occurs.", Args: cobra.RangeArgs(1, 2), RunE: runRepoInspect,
}

func init() {
	repoInspectCmd.Flags().String("search", "", "Search tracked text files for this literal")
	repoInspectCmd.Flags().Int("history", 0, "Show up to this many commits ending at the pinned commit (maximum 100)")
	repoHistoryCmd.Flags().Int("count", 20, "Maximum commits to show (1-100)")
	repoStashApplyCmd.Flags().Bool("confirm", false, "Confirm applying this stash entry to the current working tree")
	repoStashCmd.AddCommand(repoStashApplyCmd)
	repoCmd.AddCommand(repoCaptureCmd, repoRestoreCmd, repoInspectCmd, repoStatusCmd, repoDiffCmd, repoHistoryCmd, repoStashCmd)
	rootCmd.AddCommand(repoCmd)
}

type repoSource struct{ ref, path, url, commit, status string }

func readRepoSource(ref string) (repoSource, string, error) {
	_, root, err := findProjectConfigAt()
	if err != nil {
		return repoSource{}, "", err
	}
	if ref == "." || ref == ".." || filepath.IsAbs(ref) || filepath.Base(ref) != ref || strings.ContainsAny(ref, "/\\\x00") {
		return repoSource{}, "", fmt.Errorf("source sheet must be a filename or slug under context/sources")
	}
	name := ref
	if !strings.HasSuffix(name, sdtMarkdownExt) {
		name += sdtMarkdownExt
	}
	path := filepath.Join(root, "context", "sources", name)
	if err := validateRepoDestination(root, path); err != nil {
		return repoSource{}, "", err
	}
	data, err := os.ReadFile(path) // #nosec G304 -- Source sheet path is supplied explicitly by the user.
	if err != nil {
		return repoSource{}, "", fmt.Errorf("read source sheet %q: %w", ref, err)
	}
	content := string(data)
	source := repoSource{ref: name, path: path, url: parseFrontmatterField(content, ctxSourceURLKey), commit: parseFrontmatterField(content, "commit"), status: parseFrontmatterField(content, ctxMapStatus)}
	if source.url == "" || source.commit == "" {
		return repoSource{}, "", fmt.Errorf("source sheet %q must declare url and commit", name)
	}
	if !repoCommitPattern.MatchString(source.commit) {
		return repoSource{}, "", fmt.Errorf("source sheet %q has an invalid full commit id", name)
	}
	return source, root, nil
}

func repoURLParts(raw string) (host, owner, name string, err error) {
	u, parseErr := url.Parse(raw)
	if parseErr != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", "", "", fmt.Errorf("repository URL must be a public HTTPS URL without credentials, query, or fragment")
	}
	host = strings.ToLower(u.Host)
	if host != "github.com" && host != "gitlab.com" {
		return "", "", "", fmt.Errorf("repository host %q is not supported (use github.com or gitlab.com)", u.Host)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 2 {
		return "", "", "", fmt.Errorf("repository URL must identify exactly one owner and repository")
	}
	name = strings.TrimSuffix(parts[1], ".git")
	for _, part := range []string{parts[0], name} {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "\\\x00") {
			return "", "", "", fmt.Errorf("repository URL contains an invalid owner or repository name")
		}
	}
	return host, parts[0], name, nil
}

func repoGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	full := []string{"-c", repoGitHooksConfig, "-c", "core.autocrlf=false", "-c", "core.attributesFile=/dev/null"}
	if dir != "" {
		full = append(full, "-C", dir)
	}
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, "git", full...) //#nosec G204 -- Fixed Git executable and constructed fixed argv; no shell.
	cmd.Env = repoGitEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &stdout, limit: repoArchiveLimit}
	cmd.Stderr = &limitedWriter{w: &stderr, limit: 1 << 20}
	err := cmd.Run()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

func repoGitEnv() []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "GIT_") {
			env = append(env, entry)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1", "GIT_LFS_SKIP_SMUDGE=1")
}

func repoGitFetch(ctx context.Context, bare, rawURL, commit string, depth int) error {
	if depth < 1 {
		depth = 1
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := []string{"-c", repoGitHooksConfig, "-c", "core.autocrlf=false", "-c", "core.attributesFile=/dev/null", "-C", bare, "-c", "protocol.file.allow=never", "fetch", fmt.Sprintf("--depth=%d", depth), "--no-tags", "--no-recurse-submodules", rawURL, commit}
	process := exec.CommandContext(ctx, "git", args...) //#nosec G204 -- Fixed fetch argv uses the validated source URL and pinned full commit; no shell.
	process.Env = repoGitEnv()
	var stdout, stderr bytes.Buffer
	process.Stdout = &limitedWriter{w: &stdout, limit: 1 << 20}
	process.Stderr = &limitedWriter{w: &stderr, limit: 1 << 20}
	if err := process.Start(); err != nil {
		return err
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	done := make(chan error, 1)
	go func() { done <- process.Wait() }()
	for {
		select {
		case err := <-done:
			if err != nil {
				return fmt.Errorf("git fetch: %w: %s", err, strings.TrimSpace(stderr.String()))
			}
			return nil
		case <-ctx.Done():
			if waitErr := <-done; waitErr != nil {
				return fmt.Errorf("git fetch stopped: %w", errors.Join(ctx.Err(), waitErr))
			}
			return fmt.Errorf("git fetch stopped: %w", ctx.Err())
		case <-ticker.C:
			files, size, err := repoDirectoryUsage(bare)
			if err != nil {
				cancel()
				if waitErr := <-done; waitErr != nil {
					return fmt.Errorf("measure repository transfer: %w", errors.Join(err, waitErr))
				}
				return fmt.Errorf("measure repository transfer: %w", err)
			}
			if files > repoFileLimit || size > repoArchiveLimit {
				cancel()
				if waitErr := <-done; waitErr != nil {
					return fmt.Errorf("repository transfer exceeds limits (%d files, %d bytes; maximum %d files and %d bytes): %w", files, size, repoFileLimit, repoArchiveLimit, waitErr)
				}
				return fmt.Errorf("repository transfer exceeds limits (%d files, %d bytes; maximum %d files and %d bytes)", files, size, repoFileLimit, repoArchiveLimit)
			}
		}
	}
}

func repoDirectoryUsage(root string) (int, int64, error) {
	files := 0
	var size int64
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files++
		size += info.Size()
		return nil
	})
	return files, size, err
}

func repoTemporary(root string, fn func(string) error) (retErr error) {
	tmpRoot := filepath.Join(root, "context", ".tmp")
	if err := validateRepoDestination(root, tmpRoot); err != nil {
		return err
	}
	if err := os.MkdirAll(tmpRoot, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(tmpRoot, "repo-")
	if err != nil {
		return err
	}
	defer func() { retErr = errors.Join(retErr, os.RemoveAll(tmp)) }()
	return fn(tmp)
}

func repoArchivePath(root string, source repoSource) (string, error) {
	host, owner, name, err := repoURLParts(source.url)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "context", ".refs", "_repositories", host, owner, name, strings.ToLower(source.commit)), nil
}

func validateRepoDestination(root, dest string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	dest, err = filepath.Abs(dest)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, dest)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("repository destination escapes the project")
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	current := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("repository destination crosses a symlink: %s", filepath.ToSlash(current))
		}
	}
	return nil
}

func captureRepo(cmd *cobra.Command, source repoSource, root string) (repoCaptureReceipt, error) {
	dest, err := repoArchivePath(root, source)
	if err != nil {
		return repoCaptureReceipt{}, err
	}
	if err := validateRepoDestination(root, dest); err != nil {
		return repoCaptureReceipt{}, err
	}
	if _, err := os.Lstat(dest); err == nil {
		return repoCaptureReceipt{}, fmt.Errorf("capture destination already exists: %s", filepath.ToSlash(strings.TrimPrefix(dest, root+string(filepath.Separator))))
	} else if !errors.Is(err, os.ErrNotExist) {
		return repoCaptureReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), repoTimeout)
	defer cancel()
	var receipt repoCaptureReceipt
	err = repoTemporary(root, func(tmp string) error {
		bare := filepath.Join(tmp, "source.git")
		if _, err := repoGit(ctx, "", "init", "--bare", bare); err != nil {
			return err
		}
		if err := repoGitFetch(ctx, bare, source.url, source.commit, 1); err != nil {
			return fmt.Errorf("fetch pinned repository source: %w", err)
		}
		resolved, err := repoGit(ctx, bare, "rev-parse", "FETCH_HEAD^{commit}")
		if err != nil {
			return err
		}
		if !strings.EqualFold(strings.TrimSpace(string(resolved)), source.commit) {
			return fmt.Errorf("remote resolved a different commit than the source pin")
		}
		archive, err := repoGitArchive(ctx, bare, source.commit)
		if err != nil {
			return err
		}
		files, size, err := extractRepoArchive(archive, dest)
		if err != nil {
			return err
		}
		receipt = repoCaptureReceipt{Source: source.ref, URL: source.url, Commit: strings.ToLower(source.commit), CapturePath: filepath.ToSlash(strings.TrimPrefix(dest, root+string(filepath.Separator))), Files: files, Bytes: size, CapturedAt: time.Now().UTC().Format(time.RFC3339), Limitations: []string{"submodules are not captured", "Git archive attributes may omit or substitute files", "symlinks and special files are refused", "checkout filters and repository code are not run"}}
		meta, err := json.MarshalIndent(receipt, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dest, ".sdt-source.json"), append(meta, '\n'), 0o600); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		if cleanupErr := os.RemoveAll(dest); cleanupErr != nil {
			return repoCaptureReceipt{}, errors.Join(err, cleanupErr)
		}
		return repoCaptureReceipt{}, err
	}
	return receipt, nil
}

func repoGitArchive(ctx context.Context, bare, commit string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=/dev/null", "--git-dir", bare, "-c", "core.attributesFile=/dev/null", "archive", "--format=tar", commit) //#nosec G204 -- Fixed Git argv, pinned full commit only.
	cmd.Env = repoGitEnv()
	var out bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &out, limit: repoArchiveLimit}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git archive: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
}

type limitedWriter struct {
	w     io.Writer
	limit int64
	n     int64
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.n+int64(len(p)) > w.limit {
		return 0, fmt.Errorf("repository archive exceeds %d bytes", w.limit)
	}
	n, err := w.w.Write(p)
	w.n += int64(n)
	return n, err
}

//nolint:gocognit // Keep the archive safety checks together in one auditable extraction loop.
func extractRepoArchive(data []byte, dest string) (int, int64, error) {
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return 0, 0, err
	}
	r := tar.NewReader(bytes.NewReader(data))
	files := 0
	var total int64
	created := make([]string, 0)
	cleanup := func() error {
		var cleanupErrors []error
		for i := len(created) - 1; i >= 0; i-- {
			if err := os.Remove(created[i]); err != nil && !errors.Is(err, os.ErrNotExist) {
				cleanupErrors = append(cleanupErrors, err)
			}
		}
		if err := os.RemoveAll(dest); err != nil {
			cleanupErrors = append(cleanupErrors, err)
		}
		return errors.Join(cleanupErrors...)
	}
	fail := func(err error) (int, int64, error) { return 0, 0, errors.Join(err, cleanup()) }
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fail(err)
		}
		name := filepath.Clean(filepath.FromSlash(h.Name))
		if name == "." || filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) || strings.ContainsRune(name, 0) {
			return fail(fmt.Errorf("repository archive contains an unsafe path"))
		}
		target := filepath.Join(dest, name)
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0o750); err != nil {
				return fail(err)
			}
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return fail(fmt.Errorf("repository archive contains a non-regular file %q", name))
		}
		files++
		if files > repoFileLimit || h.Size < 0 || total+h.Size > repoArchiveLimit {
			return fail(fmt.Errorf("repository capture exceeds file or expanded-size limit"))
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return fail(err)
		}
		mode := os.FileMode(0o644)
		if h.Mode&0o111 != 0 {
			mode = 0o755
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode) // #nosec G304 -- Target is derived from a validated relative path under a new capture directory.
		if err != nil {
			return fail(err)
		}
		created = append(created, target)
		n, copyErr := io.CopyN(f, r, h.Size)
		closeErr := f.Close()
		if copyErr != nil || closeErr != nil || n != h.Size {
			return fail(fmt.Errorf("write repository file %q: %w", name, errors.Join(copyErr, closeErr)))
		}
		total += n
	}
	if files == 0 {
		return fail(fmt.Errorf("repository archive is empty"))
	}
	return files, total, nil
}

func runRepoCapture(cmd *cobra.Command, args []string) error {
	source, root, err := readRepoSource(args[0])
	if err != nil {
		return err
	}
	receipt, err := captureRepo(cmd, source, root)
	if err != nil {
		return err
	}
	return outputTask(cmd, receipt)
}

func runRepoRestore(cmd *cobra.Command, args []string) error {
	source, root, err := readRepoSource(args[0])
	if err != nil {
		return err
	}
	receipt, err := restoreRepo(cmd, source, root)
	if err != nil {
		return err
	}
	return outputTask(cmd, receipt)
}

func restoreRepo(cmd *cobra.Command, source repoSource, root string) (repoCaptureReceipt, error) {
	if source.status != "gone" {
		return repoCaptureReceipt{}, fmt.Errorf("restore requires source status gone; current status is %q", source.status)
	}
	receipt, err := captureRepo(cmd, source, root)
	if err != nil {
		return repoCaptureReceipt{}, err
	}
	return receipt, nil
}

func runRepoInspect(cmd *cobra.Command, args []string) error {
	source, root, err := readRepoSource(args[0])
	if err != nil {
		return err
	}
	history := getIntFlag(cmd, "history", false)
	search := getStringFlag(cmd, "search", false)
	ctx, cancel := context.WithTimeout(cmd.Context(), repoTimeout)
	defer cancel()
	path := ""
	if len(args) == 2 {
		path = args[1]
	}
	output, err := inspectRepo(ctx, source, root, path, search, history)
	if err != nil {
		host, owner, name, urlErr := repoURLParts(source.url)
		if urlErr != nil {
			return errors.Join(err, urlErr)
		}
		return fmt.Errorf("inspect %s/%s/%s at %s: %w", host, owner, name, source.commit, err)
	}
	if getFormat(cmd) != formatText {
		mode := "tree"
		if path != "" {
			mode = "file: " + path
		}
		if search != "" {
			mode = "search: " + search
		}
		if history > 0 {
			mode = fmt.Sprintf("history: %d", history)
		}
		return outputTask(cmd, map[string]string{ctxTypeSource: source.ref, ctxSourceURLKey: source.url, "commit": strings.ToLower(source.commit), "mode": mode, repoOutputKey: output})
	}
	outputString(cmd, output)
	return nil
}

//nolint:gocognit,gocyclo // Inspection modes share one temporary repository and bounded, fixed Git operations.
func inspectRepo(ctx context.Context, source repoSource, root, path, search string, history int) (string, error) {
	if _, _, _, err := repoURLParts(source.url); err != nil {
		return "", err
	}
	if !repoCommitPattern.MatchString(source.commit) {
		return "", fmt.Errorf("source sheet has an invalid full commit id")
	}
	if history < 0 || history > 100 {
		return "", fmt.Errorf("--history must be between 0 and 100")
	}
	if ((path != "") && (history > 0 || search != "")) || (history > 0 && search != "") {
		return "", fmt.Errorf("choose one inspection mode: path, --search or --history")
	}
	if path != "" {
		clean := filepath.ToSlash(filepath.Clean(path))
		if clean == "." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") || strings.Contains(clean, "\\") {
			return "", fmt.Errorf("inspection path must stay inside the repository")
		}
		path = clean
	}
	var result strings.Builder
	err := repoTemporary(root, func(tmp string) error {
		bare := filepath.Join(tmp, "source.git")
		if _, err := repoGit(ctx, "", "init", "--bare", bare); err != nil {
			return err
		}
		depth := history
		if depth < 1 {
			depth = 1
		}
		if err := repoGitFetch(ctx, bare, source.url, source.commit, depth); err != nil {
			return err
		}
		if path != "" {
			out, err := repoGit(ctx, bare, "show", source.commit+":"+path)
			if err != nil {
				return err
			}
			result.Write(out)
			return nil
		}
		if search != "" {
			archive, err := repoGitArchive(ctx, bare, source.commit)
			if err != nil {
				return err
			}
			files, _, err := extractRepoArchive(archive, filepath.Join(tmp, "tree"))
			if err != nil {
				return err
			}
			treeRoot, err := os.OpenRoot(filepath.Join(tmp, "tree"))
			if err != nil {
				return err
			}
			if files > repoFileLimit {
				if closeErr := treeRoot.Close(); closeErr != nil {
					return closeErr
				}
				return fmt.Errorf("repository tree exceeds search limit")
			}
			walkErr := filepath.WalkDir(filepath.Join(tmp, "tree"), func(p string, d os.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if d.IsDir() {
					return nil
				}
				rel, err := filepath.Rel(filepath.Join(tmp, "tree"), p)
				if err != nil {
					return err
				}
				f, err := treeRoot.Open(rel)
				if err != nil {
					return err
				}
				data, readErr := io.ReadAll(io.LimitReader(f, repoArchiveLimit+1))
				closeErr := f.Close()
				if readErr != nil || closeErr != nil {
					return errors.Join(readErr, closeErr)
				}
				if int64(len(data)) > repoArchiveLimit {
					return fmt.Errorf("repository file exceeds search limit")
				}
				if bytes.Contains(data, []byte(search)) {
					fmt.Fprintf(&result, "%s\n", filepath.ToSlash(rel))
				}
				return nil
			})
			return errors.Join(walkErr, treeRoot.Close())
		}
		if history > 0 {
			out, err := repoGit(ctx, bare, "log", fmt.Sprintf("--max-count=%d", history), "--format=%H %s", source.commit)
			if err != nil {
				return err
			}
			result.Write(out)
			return nil
		}
		out, err := repoGit(ctx, bare, "ls-tree", "-r", "--name-only", source.commit)
		if err != nil {
			return err
		}
		result.Write(out)
		return nil
	})
	if err != nil {
		return "", err
	}
	return result.String(), nil
}

func runRepoLocal(cmd *cobra.Command, _ []string) error {
	var args []string
	if cmd.Name() == ctxMapStatus {
		args = []string{ctxMapStatus, "--short", "--branch"}
	} else {
		args = []string{repoDiffName, "--binary", "HEAD", "--"}
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()
	out, err := repoGit(ctx, "", args...)
	if err != nil {
		return err
	}
	if len(out) > repoArchiveLimit {
		return fmt.Errorf("git output exceeds the %d-byte limit", repoArchiveLimit)
	}
	if getFormat(cmd) != formatText {
		return outputTask(cmd, map[string]string{repoOperationKey: cmd.Name(), repoOutputKey: string(out)})
	}
	outputString(cmd, string(out))
	return nil
}

func runRepoHistory(cmd *cobra.Command, _ []string) error {
	count := getIntFlag(cmd, "count", false)
	if count < 1 || count > 100 {
		return fmt.Errorf("--count must be between 1 and 100")
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()
	out, err := repoGit(ctx, "", "log", fmt.Sprintf("--max-count=%d", count), "--format=%H %s")
	if err != nil {
		return err
	}
	if getFormat(cmd) != formatText {
		return outputTask(cmd, map[string]string{repoOperationKey: "history", repoOutputKey: string(out)})
	}
	outputString(cmd, string(out))
	return nil
}

var repoStashRefPattern = regexp.MustCompile(`^stash@\{[0-9]{1,5}\}$`)

func runRepoStashApply(cmd *cobra.Command, args []string) error {
	if !getBoolFlag(cmd, "confirm", false) {
		return fmt.Errorf("--confirm is required: applying a stash writes to the current working tree")
	}
	if !repoStashRefPattern.MatchString(args[0]) {
		return fmt.Errorf("stash reference must have the form stash@{N}; arbitrary Git arguments are not accepted")
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()
	out, err := repoGit(ctx, "", "stash", "apply", args[0])
	if err != nil {
		return err
	}
	if getFormat(cmd) != formatText {
		return outputTask(cmd, map[string]string{repoOperationKey: "stash apply", "stash_ref": args[0], repoOutputKey: string(out)})
	}
	outputString(cmd, string(out))
	return nil
}
