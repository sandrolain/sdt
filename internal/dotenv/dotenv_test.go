package dotenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSupportedValuesAndSkipsMalformedLines(t *testing.T) {
	entries, err := Parse("# comment\nA=one\nexport B=\"two words\" # note\nC='three words'\ninvalid\n=empty-key\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{{Key: "A", Value: "one"}, {Key: "B", Value: "two words"}, {Key: "C", Value: "three words"}}
	if len(entries) != len(want) {
		t.Fatalf("entries = %#v, want %#v", entries, want)
	}
	for i := range want {
		if entries[i] != want[i] {
			t.Errorf("entry %d = %#v, want %#v", i, entries[i], want[i])
		}
	}
}

func TestParseReportsOversizedLine(t *testing.T) {
	if _, err := Parse("KEY=" + strings.Repeat("x", 70*1024)); err == nil {
		t.Fatal("oversized line did not return scanner error")
	}
}

func TestReadAndFindNearest(t *testing.T) {
	if err := os.MkdirAll("context/.tmp", 0o750); err != nil {
		t.Fatal(err)
	}
	base, err := os.MkdirTemp("context/.tmp", "dotenv-test-")
	if err != nil {
		t.Fatal(err)
	}
	base, err = filepath.Abs(base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(base); err != nil {
			t.Errorf("remove test directory: %v", err)
		}
	})
	root := filepath.Join(base, "project")
	nested := filepath.Join(root, "nested")
	if err := os.MkdirAll(nested, 0o750); err != nil {
		t.Fatal(err)
	}
	rootEnv := filepath.Join(root, ".env")
	if err := os.WriteFile(rootEnv, []byte("ROOT=one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nestedEnv := filepath.Join(nested, ".env")
	if err := os.WriteFile(nestedEnv, []byte("NESTED=two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(nested); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })
	if got, ok := FindNearest(); !ok || got != nestedEnv {
		t.Fatalf("nearest path = %q, %t; want %q", got, ok, nestedEnv)
	}
	entries, err := Read(nestedEnv)
	if err != nil || len(entries) != 1 || entries[0] != (Entry{Key: "NESTED", Value: "two"}) {
		t.Fatalf("Read = %#v, %v", entries, err)
	}
	if err := os.Remove(nestedEnv); err != nil {
		t.Fatal(err)
	}
	if got, ok := FindNearest(); !ok || got != rootEnv {
		t.Fatalf("parent path = %q, %t; want %q", got, ok, rootEnv)
	}
	if _, err := Read(filepath.Join(base, "missing.env")); err == nil {
		t.Fatal("Read accepted a missing file")
	}
}
