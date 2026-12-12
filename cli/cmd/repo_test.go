package cmd

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func makeRepoTar(t *testing.T, entries ...struct {
	name string
	kind byte
	body string
}) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, entry := range entries {
		h := &tar.Header{Name: entry.name, Typeflag: entry.kind, Mode: 0o644, Size: int64(len(entry.body))}
		if entry.kind == tar.TypeDir || entry.kind == tar.TypeSymlink {
			h.Size = 0
		}
		if entry.kind == tar.TypeSymlink {
			h.Linkname = entry.body
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if entry.body != "" && entry.kind != tar.TypeSymlink {
			if _, err := w.Write([]byte(entry.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestRepoURLPartsRequiresSupportedPublicRepositoryURL(t *testing.T) {
	host, owner, name, err := repoURLParts("https://github.com/acme/widget.git")
	if err != nil || host != "github.com" || owner != "acme" || name != "widget" {
		t.Fatalf("repoURLParts = %q %q %q, %v", host, owner, name, err)
	}
	for _, raw := range []string{
		"http://github.com/acme/widget",
		"https://user:secret@github.com/acme/widget",
		"https://github.com/acme/widget?token=x",
		"https://example.com/acme/widget",
		"https://github.com/acme/widget/tree/main",
	} {
		if _, _, _, err := repoURLParts(raw); err == nil {
			t.Errorf("repoURLParts(%q) unexpectedly succeeded", raw)
		}
	}
}

func TestExtractRepoArchiveWritesRegularFiles(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "capture")
	archive := makeRepoTar(t,
		struct {
			name string
			kind byte
			body string
		}{"docs", tar.TypeDir, ""},
		struct {
			name string
			kind byte
			body string
		}{"docs/readme.md", tar.TypeReg, "captured"},
	)
	files, size, err := extractRepoArchive(archive, dest)
	if err != nil {
		t.Fatal(err)
	}
	if files != 1 || size != int64(len("captured")) {
		t.Fatalf("receipt = %d files, %d bytes", files, size)
	}
	data, err := os.ReadFile(filepath.Join(dest, "docs", "readme.md"))
	if err != nil || string(data) != "captured" {
		t.Fatalf("captured file = %q, %v", data, err)
	}
}

func TestExtractRepoArchiveRejectsTraversalAndLinks(t *testing.T) {
	for _, entry := range []struct {
		name string
		kind byte
		body string
	}{
		{"../outside", tar.TypeReg, "bad"},
		{"link", tar.TypeSymlink, "../outside"},
	} {
		dest := filepath.Join(t.TempDir(), "capture")
		archive := makeRepoTar(t, entry)
		if _, _, err := extractRepoArchive(archive, dest); err == nil {
			t.Errorf("archive entry %q unexpectedly succeeded", entry.name)
		}
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Errorf("failed extraction left destination %q: %v", dest, err)
		}
	}
}

func TestRepoStashReferenceIsExact(t *testing.T) {
	for _, ref := range []string{"stash@{0}", "stash@{99999}"} {
		if !repoStashRefPattern.MatchString(ref) {
			t.Errorf("valid stash ref %q rejected", ref)
		}
	}
	for _, ref := range []string{"stash", "stash@{0}; reset --hard", "stash@{-1}", "stash@{100000}"} {
		if repoStashRefPattern.MatchString(ref) {
			t.Errorf("unsafe stash ref %q accepted", ref)
		}
	}
}

func TestRepoStashApplyRequiresExplicitConfirmation(t *testing.T) {
	if err := repoStashApplyCmd.Flags().Set("confirm", "false"); err != nil {
		t.Fatal(err)
	}
	defer repoStashApplyCmd.Flags().Set("confirm", "false")
	if err := runRepoStashApply(repoStashApplyCmd, []string{"stash@{0}"}); err == nil || !strings.Contains(err.Error(), "--confirm") {
		t.Fatalf("unconfirmed stash apply error = %v", err)
	}
	if err := repoStashApplyCmd.Flags().Set("confirm", "true"); err != nil {
		t.Fatal(err)
	}
	if err := runRepoStashApply(repoStashApplyCmd, []string{"stash@{0}; reset --hard"}); err == nil {
		t.Fatal("arbitrary stash command was accepted")
	}
}

func TestValidateRepoDestinationRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(root, "context")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := validateRepoDestination(root, filepath.Join(root, "context", ".refs")); err == nil {
		t.Fatal("destination through a symlink was accepted")
	}
}

func TestRepoDirectoryUsageCountsBytesAndFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nested", "b"), []byte("de"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, size, err := repoDirectoryUsage(root)
	if err != nil {
		t.Fatal(err)
	}
	if files != 2 || size != 5 {
		t.Fatalf("usage = %d files, %d bytes", files, size)
	}
}

func TestRepoGitHelperProcess(t *testing.T) {
	if os.Getenv("SDT_REPO_GIT_HELPER") != "1" {
		return
	}
	args := os.Args
	for i, arg := range args {
		if arg == "--" {
			args = args[i+1:]
			break
		}
	}
	contains := func(want string) bool {
		for _, arg := range args {
			if arg == want {
				return true
			}
		}
		return false
	}
	valueAfter := func(want string) string {
		for i, arg := range args {
			if arg == want && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	switch {
	case contains("init"):
		_ = os.MkdirAll(filepath.Join(valueAfter("--bare"), "objects", "pack"), 0o700)
	case contains("fetch"):
		bare := valueAfter("-C")
		pack := filepath.Join(bare, "objects", "pack", "fixture.pack")
		_ = os.MkdirAll(filepath.Dir(pack), 0o700)
		_ = os.WriteFile(pack, []byte("pack"), 0o600)
		if n, _ := strconv.ParseInt(os.Getenv("SDT_REPO_GIT_FETCH_SIZE"), 10, 64); n > 0 {
			_ = os.Truncate(pack, n)
		}
		if wait, _ := strconv.Atoi(os.Getenv("SDT_REPO_GIT_FETCH_WAIT_MS")); wait > 0 {
			time.Sleep(time.Duration(wait) * time.Millisecond)
		}
	case contains("rev-parse"):
		_, _ = os.Stdout.WriteString(strings.Repeat("a", 40) + "\n")
	case contains("show"):
		_, _ = os.Stdout.WriteString("safe source\n")
	case contains("ls-tree"):
		_, _ = os.Stdout.WriteString("README.md\n")
	case contains("log"):
		_, _ = os.Stdout.WriteString(strings.Repeat("a", 40) + " first commit\n")
	case contains("archive"):
		data, err := os.ReadFile(os.Getenv("SDT_REPO_GIT_ARCHIVE"))
		if err != nil {
			os.Exit(2)
		}
		_, _ = os.Stdout.Write(data)
	default:
		os.Exit(2)
	}
	os.Exit(0)
}

func installRepoGitShim(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("test Git shim uses a POSIX executable")
	}
	temp := t.TempDir()
	binDir := filepath.Join(temp, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	testBinary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapper := "#!/bin/sh\nSDT_REPO_GIT_HELPER=1 exec " + testBinary + " -test.run=^TestRepoGitHelperProcess$ -- \"$@\"\n"
	gitPath := filepath.Join(binDir, "git")
	if err := os.WriteFile(gitPath, []byte(wrapper), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return temp
}

func TestRepoCaptureAndRestoreUsePinnedReceiptAndRefuseDuplicates(t *testing.T) {
	temp := installRepoGitShim(t)
	archive := makeRepoTar(t, struct {
		name string
		kind byte
		body string
	}{"README.md", tar.TypeReg, "safe source"})
	archivePath := filepath.Join(temp, "archive.tar")
	if err := os.WriteFile(archivePath, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SDT_REPO_GIT_ARCHIVE", archivePath)
	commit := strings.Repeat("a", 40)
	source := repoSource{ref: "fixture.md", url: "https://github.com/acme/widget", commit: commit, status: "gone"}
	root := filepath.Join(temp, "capture-project")
	if err := os.MkdirAll(filepath.Join(root, "context", ".tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	receipt, err := restoreRepo(cmd, source, root)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Commit != commit || receipt.Files != 1 || receipt.Bytes != int64(len("safe source")) {
		t.Fatalf("restore receipt = %+v", receipt)
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(receipt.CapturePath), ".sdt-source.json"))
	if err != nil {
		t.Fatal(err)
	}
	var recorded repoCaptureReceipt
	if err := json.Unmarshal(data, &recorded); err != nil {
		t.Fatal(err)
	}
	if recorded.URL != source.url || recorded.Commit != commit || recorded.CapturePath != receipt.CapturePath {
		t.Fatalf("provenance = %+v", recorded)
	}
	if _, err := restoreRepo(cmd, source, root); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate restore error = %v", err)
	}
	source.status = "used"
	if _, err := restoreRepo(cmd, source, filepath.Join(temp, "another-project")); err == nil || !strings.Contains(err.Error(), "status gone") {
		t.Fatalf("restore with non-gone status error = %v", err)
	}
}

func TestRepoGitFetchEnforcesTransferLimitAndCancellation(t *testing.T) {
	temp := installRepoGitShim(t)
	bare := filepath.Join(temp, "source.git")
	if err := os.MkdirAll(filepath.Join(bare, "objects", "pack"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SDT_REPO_GIT_FETCH_SIZE", strconv.FormatInt(repoArchiveLimit+1, 10))
	t.Setenv("SDT_REPO_GIT_FETCH_WAIT_MS", "1000")
	commit := strings.Repeat("a", 40)
	err := repoGitFetch(context.Background(), bare, "https://github.com/acme/widget", commit, 1)
	if err == nil || !strings.Contains(err.Error(), "exceeds limits") {
		t.Fatalf("over-limit fetch error = %v", err)
	}

	t.Setenv("SDT_REPO_GIT_FETCH_SIZE", "0")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err = repoGitFetch(ctx, bare, "https://github.com/acme/widget", commit, 1)
	if err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Fatalf("cancelled fetch error = %v", err)
	}
}

func TestRepoInspectUsesPinnedFileTreeSearchAndHistory(t *testing.T) {
	temp := installRepoGitShim(t)
	archive := makeRepoTar(t, struct {
		name string
		kind byte
		body string
	}{"README.md", tar.TypeReg, "safe source"})
	archivePath := filepath.Join(temp, "archive.tar")
	if err := os.WriteFile(archivePath, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SDT_REPO_GIT_ARCHIVE", archivePath)
	root := filepath.Join(temp, "project")
	if err := os.MkdirAll(filepath.Join(root, "context", ".tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	source := repoSource{ref: "fixture.md", url: "https://github.com/acme/widget", commit: strings.Repeat("a", 40)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	checks := []struct {
		name, path, search string
		history            int
		want               string
	}{
		{"tree", "", "", 0, "README.md\n"},
		{"file", "README.md", "", 0, "safe source\n"},
		{"search", "", "safe", 0, "README.md\n"},
		{"history", "", "", 2, strings.Repeat("a", 40) + " first commit\n"},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			got, err := inspectRepo(ctx, source, root, check.path, check.search, check.history)
			if err != nil {
				t.Fatal(err)
			}
			if got != check.want {
				t.Fatalf("inspect output = %q, want %q", got, check.want)
			}
		})
	}
	if _, err := inspectRepo(ctx, source, root, "../outside", "", 0); err == nil {
		t.Fatal("repository path traversal was accepted")
	}
}
