package filesystem

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestReadWriteAndAtomicReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.txt")
	if err := Write(path, []byte("old"), false, false, nil); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("replacement"), false, false, nil); err == nil {
		t.Fatal("write replaced an existing file without overwrite")
	}
	if err := WriteAtomic(path, []byte("new"), 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil || string(got) != "new" {
		t.Fatalf("Read = %q, %v", got, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v, %v", info, err)
	}
}

func TestWriteAppendOverwriteAndGuard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "append.txt")
	if err := Write(path, []byte("a"), false, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("b"), false, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("c"), true, false, nil); err != nil {
		t.Fatal(err)
	}
	data, err := Read(path)
	if err != nil || string(data) != "c" {
		t.Fatalf("content = %q, %v", data, err)
	}
	if err := Write(path, []byte("x"), true, false, func(string) error { return os.ErrPermission }); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("guard error = %v", err)
	}
	if err := Write(t.TempDir(), nil, true, false, nil); err == nil {
		t.Fatal("Write accepted a directory")
	}
}

func TestSelectAndNumberLines(t *testing.T) {
	got, start, err := SelectLines("one\r\ntwo\nthree\n", "-2:")
	if err != nil || start != 2 || !reflect.DeepEqual(got, []string{"two", "three"}) {
		t.Fatalf("SelectLines = %#v, %d, %v", got, start, err)
	}
	if got := NumberLines(got, start); !reflect.DeepEqual(got, []string{"2: two", "3: three"}) {
		t.Fatalf("NumberLines = %#v", got)
	}
}

func TestLineSelectionErrors(t *testing.T) {
	for _, spec := range []string{"bad", "0:1", "2:1", "9:10", "-x:"} {
		if _, _, err := SelectLines("one\ntwo", spec); err == nil {
			t.Errorf("SelectLines accepted %q", spec)
		}
	}
	if from, to, err := ParseLineRange("1:2"); err != nil || from != 1 || to != 2 {
		t.Fatalf("ParseLineRange = %d, %d, %v", from, to, err)
	}
}

func TestReplaceLiteralGuardsAndAll(t *testing.T) {
	if _, _, _, err := ReplaceLiteral("abc abc", "abc", "x", false); err == nil {
		t.Fatal("ambiguous literal was accepted")
	}
	got, count, replaces, err := ReplaceLiteral("abc abc", "abc", "x", true)
	if err != nil || got != "x x" || count != 2 || replaces != 2 {
		t.Fatalf("ReplaceLiteral = %q, %d, %d, %v", got, count, replaces, err)
	}
	if _, _, _, err := ReplaceLiteral("anything", "", "x", true); err == nil {
		t.Fatal("empty literal was accepted")
	}
}
