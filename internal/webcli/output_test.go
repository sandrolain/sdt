package webcli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOutputDirectoryNeverReplacesDifferentDocuments(t *testing.T) {
	root := t.TempDir()
	directory := newOutputDirectory(root)
	for _, step := range []struct{ name, body, want string }{
		{"report.pdf", "one", "report.pdf"},
		{"report.pdf", "one", "report.pdf"},
		{"report.pdf", "two", "report-2.pdf"},
		{"..", "three", "download.bin"},
	} {
		path, err := directory.writeDocument(step.name, []byte(step.body))
		if err != nil || path != filepath.Join(root, step.want) {
			t.Fatalf("writeDocument(%q, %q) = %q, %v; want %q", step.name, step.body, path, err, step.want)
		}
	}
}

func TestOutputDirectoryKeepsPageNamesApart(t *testing.T) {
	directory := newOutputDirectory(t.TempDir())
	if first, second := directory.reservePage("a-b.md"), directory.reservePage("A-b.md"); first != "a-b.md" || second != "A-b-2.md" {
		t.Fatalf("page names = %q, %q", first, second)
	}
	path, err := directory.writeDocument("a-B.md", []byte("server"))
	if err != nil || filepath.Base(path) != "a-B-3.md" {
		t.Fatalf("document path = %q, %v", path, err)
	}
}

func TestReplaceFileRefreshesAndKeepsMode(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "page.md")
	writeOriginal(t, path)
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := replaceFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != "new" {
		t.Fatalf("page = %q, %v", body, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v, %v", info.Mode(), err)
	}
	if err := os.Mkdir(filepath.Join(root, "dir.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := replaceFile(filepath.Join(root, "dir.md"), []byte("new")); err == nil {
		t.Fatal("replacing a directory succeeded")
	}
	if left, err := filepath.Glob(filepath.Join(root, ".sdtweb-*")); err != nil || len(left) != 0 {
		t.Fatalf("temporary files left: %v, %v", left, err)
	}
}
