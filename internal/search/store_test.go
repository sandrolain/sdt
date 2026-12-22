package search

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/search/query"

	"github.com/sandrolain/sdt/internal/mdindex"
)

// scanEntries scans the corpus at root and returns the sorted entry set.
func scanEntries(t *testing.T, root string) (*mdindex.ScanResult, []*mdindex.Entry) {
	t.Helper()
	res, err := mdindex.Scan(root, nil)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	return res, res.Manifest.EntriesSorted()
}

// reopen builds the serving index from the store (falling back to MemOnly when
// no store exists), mirroring what a caller does after RebuildStore.
func reopen(t *testing.T, root string) *Index {
	t.Helper()
	res, err := mdindex.Scan(root, nil)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	ix, err := OpenStore(root, res.Manifest.EntriesSorted())
	if err == ErrNoStore {
		ix, err = NewFromEntries(res.Manifest.EntriesSorted())
	}
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return ix
}

func TestStoreRebuildAndOpen(t *testing.T) {
	root := corpus(t)
	_, entries := scanEntries(t, root)
	// No store yet.
	if _, err := OpenStore(root, entries); err != ErrNoStore {
		t.Fatalf("OpenStore without store: err=%v want ErrNoStore", err)
	}
	// Full rebuild, then open.
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if _, err := os.Stat(StorePath(root)); err != nil {
		t.Fatalf("store dir missing after rebuild: %v", err)
	}
	ix := reopen(t, root)
	defer ix.Close()
	if len(ix.registry) != 9 {
		t.Errorf("stored registry has %d docs, want 9", len(ix.registry))
	}
	res, err := ix.Search("x9y8z7", "", "", "", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 1 || res.Results[0].Path != "context/wiki/alpha.md" {
		t.Errorf("store search: %+v", res)
	}
}

func TestStoreIncrementalDelta(t *testing.T) {
	root := corpus(t)
	scan1, entries := scanEntries(t, root)
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("initial rebuild: %v", err)
	}
	// Change one doc (new unique term + summary) and remove another.
	alpha := filepath.Join(root, "context/wiki/alpha.md")
	content, err := os.ReadFile(alpha)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.ReplaceAll(string(content), "unique-term-x9y8z7", "unique-term-zz9")
	if err := os.WriteFile(alpha, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "context/wiki/beta.md")); err != nil {
		t.Fatal(err)
	}

	scan2, err := mdindex.Scan(root, scan1.Manifest)
	if err != nil {
		t.Fatalf("rescan: %v", err)
	}
	if len(scan2.Changed) != 1 || scan2.Changed[0] != "context/wiki/alpha.md" {
		t.Fatalf("changed = %v, want alpha only", scan2.Changed)
	}
	if len(scan2.Removed) != 1 || scan2.Removed[0] != "context/wiki/beta.md" {
		t.Fatalf("removed = %v, want beta only", scan2.Removed)
	}
	if err := RebuildStore(root, scan2.Manifest.EntriesSorted()); err != nil {
		t.Fatalf("delta rebuild: %v", err)
	}

	ix := reopen(t, root)
	defer ix.Close()
	if len(ix.registry) != 8 {
		t.Errorf("stored registry has %d docs, want 8", len(ix.registry))
	}
	// The new token is searchable, the superseded one is gone.
	if res, _ := ix.Search("zz9", "", "", "", "", "", "", 0); res.Total != 1 {
		t.Errorf("new token total = %d, want 1", res.Total)
	}
	if res, _ := ix.Search("x9y8z7", "", "", "", "", "", "", 0); res.Total != 0 {
		t.Errorf("old token total = %d, want 0 (doc changed)", res.Total)
	}
	// Removed doc is gone but the rest still ranks.
	if res, _ := ix.Search("tokens", "", "", "", "", "", "", 0); res.Total != 2 {
		t.Errorf("tokens total = %d, want 2 (alpha + notes)", res.Total)
	}
}

func TestStoreSchemaMismatchFallsBack(t *testing.T) {
	root := corpus(t)
	_, entries := scanEntries(t, root)
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	// Forge an incompatible schema guard.
	path := filepath.Join(root, mdindex.CacheDir, "bleve.meta.json")
	garbage, _ := json.Marshal(map[string]any{"version": 1, "schema": "stale-schema"})
	if err := os.WriteFile(path, garbage, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(root, entries); err != ErrNoStore {
		t.Fatalf("OpenStore with stale schema: err=%v want ErrNoStore", err)
	}
	// The same stale meta forces RebuildStore to a fresh build, not a copy.
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("rebuild after schema change: %v", err)
	}
	if ix := reopen(t, root); ix == nil || len(ix.registry) != 9 {
		t.Errorf("store unusable after rebuild: %v", ix)
	} else {
		ix.Close()
	}
}

func TestStoreCorruptDirFallsBack(t *testing.T) {
	root := corpus(t)
	_, entries := scanEntries(t, root)
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	// Corrupt the on-disk store: the internal bolt file becomes garbage.
	boltPath := filepath.Join(StorePath(root), "index_meta.json")
	if err := os.WriteFile(boltPath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(root, entries); err != ErrNoStore {
		t.Fatalf("OpenStore on corrupt store: err=%v want ErrNoStore", err)
	}
}

func TestStoreLockContention(t *testing.T) {
	root := corpus(t)
	_, entries := scanEntries(t, root)
	release, ok := mdindex.RefreshLock(root)
	if !ok {
		t.Fatal("could not take the refresh lock")
	}
	defer release()
	if err := RebuildStore(root, entries); err != ErrStoreBusy {
		t.Fatalf("RebuildStore under lock: err=%v want ErrStoreBusy", err)
	}
}

func TestStoreSwapKeepsOpenReaders(t *testing.T) {
	root := corpus(t)
	scan1, entries := scanEntries(t, root)
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	ix := reopen(t, root)
	res, err := ix.Search("x9y8z7", "", "", "", "", "", "", 0)
	if err != nil || res.Total != 1 {
		t.Fatalf("pre-swap search: %+v err=%v", res, err)
	}
	// A concurrent rebuild replaces the store under the open handle.
	scan2, err := mdindex.Scan(root, scan1.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := RebuildStore(root, scan2.Manifest.EntriesSorted()); err != nil {
		t.Fatalf("second rebuild: %v", err)
	}
	// The already-open handle keeps serving the old inode.
	res, err = ix.Search("x9y8z7", "", "", "", "", "", "", 0)
	if err != nil || res.Total != 1 {
		t.Errorf("post-swap search on old handle: %+v err=%v", res, err)
	}
	ix.Close()
}

func TestLoadOrRebuild(t *testing.T) {
	charSince := func(ix *Index, term string) int64 {
		t.Helper()
		res, err := ix.Search(term, "", "", "", "", "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		return res.Total
	}

	t.Run("no store no deltas builds and serves the store", func(t *testing.T) {
		root := corpus(t)
		_, entries := scanEntries(t, root)
		ix, err := LoadOrRebuild(root, entries)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ix.Close() }()
		if !storeDirExists(t, root) {
			t.Fatal("store not built on first use")
		}
		if n := charSince(ix, "unique-term-x9y8z7"); n != 1 {
			t.Errorf("stored search failed: %d", n)
		}
	})

	t.Run("deltas build and serve the store", func(t *testing.T) {
		root := corpus(t)
		_, entries := scanEntries(t, root)
		ix, err := LoadOrRebuild(root, entries)
		if err != nil {
			t.Fatal(err)
		}
		_ = ix.Close()
		if !storeDirExists(t, root) {
			t.Fatal("store not persisted")
		}
		// Second call with no deltas: serve the stored index.
		ix2, err := LoadOrRebuild(root, entries)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ix2.Close() }()
		if charSince(ix2, "unique-term-x9y8z7") != 1 {
			t.Errorf("stored index search failed")
		}
	})

	t.Run("corrupt store with no deltas gets rebuilt", func(t *testing.T) {
		root := corpus(t)
		_, entries := scanEntries(t, root)
		if _, err := LoadOrRebuild(root, entries); err != nil {
			t.Fatal(err)
		}
		boltPath := filepath.Join(StorePath(root), "index_meta.json")
		if err := os.WriteFile(boltPath, []byte("garbage"), 0o644); err != nil {
			t.Fatal(err)
		}
		ix, err := LoadOrRebuild(root, entries)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ix.Close() }()
		if !storeDirExists(t, root) {
			t.Fatal("store not rebuilt after corruption")
		}
		if charSince(ix, "unique-term-x9y8z7") != 1 {
			t.Errorf("rebuilt store search failed")
		}
	})

	t.Run("failing rebuild serves in-memory", func(t *testing.T) {
		root := corpus(t)
		_, entries := scanEntries(t, root)
		// Block the cache dir so the rebuild cannot write; the read-only path
		// still serves an in-memory build.
		cacheDir := filepath.Join(root, mdindex.CacheDir)
		_ = os.Chmod(cacheDir, 0o500)
		defer func() { _ = os.Chmod(cacheDir, 0o700) }()
		ix, err := LoadOrRebuild(root, entries)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ix.Close() }()
		if n := charSince(ix, "unique-term-x9y8z7"); n != 1 {
			t.Errorf("in-memory fallback search failed: %d", n)
		}
	})
}

// storeDirExists reports whether a store directory is present on disk.
func storeDirExists(t *testing.T, root string) bool {
	t.Helper()
	st, err := os.Stat(StorePath(root))
	return err == nil && st.IsDir()
}

func TestStoreHelperErrors(t *testing.T) {
	t.Run("copyDir missing source", func(t *testing.T) {
		root := t.TempDir()
		if err := copyDir(filepath.Join(root, "nope"), filepath.Join(root, "dst")); err == nil {
			t.Fatal("copyDir on missing source must fail")
		}
	})
	t.Run("copyFile non-file source", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "srcdir")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := copyFile(dir, filepath.Join(root, "out")); err == nil {
			t.Fatal("copyFile on a directory must fail")
		}
	})
	t.Run("rebuild missing root", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "absent")
		if err := RebuildStore(root, nil); err == nil {
			t.Fatal("RebuildStore on missing root must fail")
		}
	})
	t.Run("unreadable doc is skipped", func(t *testing.T) {
		root := corpus(t)
		_, entries := scanEntries(t, root)
		// Corrupt one doc so its body load fails; the build must still succeed.
		bad := filepath.Join(root, "context/wiki/gamma.md")
		if err := os.WriteFile(bad, nil, 0o000); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(bad, 0o644) }()
		if err := RebuildStore(root, entries); err != nil {
			t.Fatalf("rebuild with one unreadable doc: %v", err)
		}
		if docs, _ := readMetaJSON(t, root)["docs"].(map[string]any); docs["context/wiki/gamma.md"] != nil {
			t.Errorf("unreadable doc must not be recorded in meta.docs")
		}
	})
}

// readMetaJSON returns the raw bleve.meta.json fields so tests can assert the
// persisted state without depending on the Go struct.
func readMetaJSON(t *testing.T, root string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, storeMetaFile))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// storedBodyHits counts the stored documents whose Body holds every word of
// q, read straight from the on-disk bleve store (no substring fallback).
func storedBodyHits(t *testing.T, root string, words ...string) uint64 {
	t.Helper()
	idx, err := bleve.OpenUsing(StorePath(root), map[string]interface{}{"read_only": true})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = idx.Close() }()
	q := bleve.NewMatchQuery(strings.Join(words, " "))
	q.SetField("Body")
	q.SetOperator(query.MatchQueryOperatorAnd)
	res, err := idx.Search(bleve.NewSearchRequest(q))
	if err != nil {
		t.Fatal(err)
	}
	return res.Total
}

func TestStoreLeftoverLockFileDoesNotBlockUpdate(t *testing.T) {
	root := corpus(t)
	scan1, entries := scanEntries(t, root)
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("initial rebuild: %v", err)
	}
	alpha := filepath.Join(root, "context/wiki/alpha.md")
	content, err := os.ReadFile(alpha)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.ReplaceAll(string(content), "unique-term-x9y8z7", "unique-term-leftover")
	if err := os.WriteFile(alpha, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(root, mdindex.CacheDir, "refresh.lock")
	if err := os.WriteFile(lock, []byte("2020-01-01T00:00:00Z\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	scan2, err := mdindex.Scan(root, scan1.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := RebuildStore(root, scan2.Manifest.EntriesSorted()); err != nil {
		t.Fatalf("rebuild with a leftover lock file: %v", err)
	}
	if n := storedBodyHits(t, root, "leftover"); n != 1 {
		t.Errorf("changed doc not stored despite leftover lock: hits=%d", n)
	}
}

func TestLoadOrRebuildServesCurrentWhileLockedThenPersists(t *testing.T) {
	root := corpus(t)
	scan1, _ := scanEntries(t, root)
	if err := RebuildStore(root, scan1.Manifest.EntriesSorted()); err != nil {
		t.Fatalf("initial rebuild: %v", err)
	}
	// Add a document whose two query words are not adjacent in its body.
	newDoc := filepath.Join(root, "context/wiki/delta.md")
	body := "---\nkind: wiki\ntitle: Delta\n---\n\nOpening words, then filler, and kiwibird at the end.\n"
	if err := os.WriteFile(newDoc, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	release, ok := mdindex.RefreshLock(root)
	if !ok {
		t.Fatal("could not take the lock")
	}
	scan2, err := mdindex.Scan(root, scan1.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	ix, err := LoadOrRebuild(root, scan2.Manifest.EntriesSorted())
	if err != nil {
		t.Fatalf("LoadOrRebuild while locked: %v", err)
	}
	res, err := ix.Search("kiwibird opening", "", "", "", "", "", "", 0)
	if err != nil || res.Total != 1 {
		t.Errorf("doc added under lock not served at once: total=%d err=%v", res.Total, err)
	}
	_ = ix.Close()
	release()

	// No further change on disk: the next call must persist the document.
	entries := scan2.Manifest.EntriesSorted()
	ix2, err := LoadOrRebuild(root, entries)
	if err != nil {
		t.Fatalf("LoadOrRebuild after release: %v", err)
	}
	_ = ix2.Close()
	if n := storedBodyHits(t, root, "kiwibird", "opening"); n != 1 {
		t.Errorf("store does not hold the doc added under lock: hits=%d", n)
	}
	stored, err := OpenStore(root, entries)
	if err != nil {
		t.Fatalf("OpenStore after release: %v", err)
	}
	_ = stored.Close()
	docs, _ := readMetaJSON(t, root)["docs"].(map[string]any)
	if _, ok := docs["context/wiki/delta.md"]; !ok {
		t.Errorf("meta.docs lacks the new document: %v", docs)
	}
}

func TestStoreVersion1MetaRebuildsOnce(t *testing.T) {
	root := corpus(t)
	_, entries := scanEntries(t, root)
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	m := readMetaJSON(t, root)
	m["version"] = 1
	data, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(root, storeMetaFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("rebuild from v1 meta: %v", err)
	}
	if v := readMetaJSON(t, root)["version"]; v != float64(2) {
		t.Fatalf("meta version after rebuild = %v, want 2", v)
	}
	before, err := os.Stat(StorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("second rebuild: %v", err)
	}
	after, err := os.Stat(StorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("a second rebuild of a current v2 store must not rewrite it")
	}
}

func TestStoreUnchangedCorpusNotRewritten(t *testing.T) {
	root := corpus(t)
	_, entries := scanEntries(t, root)
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	before, err := os.Stat(StorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("no-op rebuild: %v", err)
	}
	after, err := os.Stat(StorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("unchanged corpus rewrote the store directory")
	}
}

func TestStoreRemovesOldTmpDirsOnly(t *testing.T) {
	root := corpus(t)
	_, entries := scanEntries(t, root)
	cacheDir := filepath.Join(root, mdindex.CacheDir)
	mk := func(name string, age time.Duration) string {
		t.Helper()
		dir := filepath.Join(cacheDir, name)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "index_meta.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		past := time.Now().Add(-age)
		if err := os.Chtimes(dir, past, past); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	oldTmp := mk("bleve.tmp-111", 2*time.Hour)
	recentTmp := mk("bleve.tmp-222", time.Minute)
	unrelated := mk("unrelated-old", 2*time.Hour)
	if err := RebuildStore(root, entries); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if _, err := os.Stat(oldTmp); !os.IsNotExist(err) {
		t.Errorf("old bleve.tmp-* dir must be removed: %v", err)
	}
	for _, keep := range []string{recentTmp, unrelated} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("%s must be kept: %v", keep, err)
		}
	}
}

// TestLoadOrRebuildWaitsForAWriter: a writer that finishes soon is waited for,
// so the store is updated instead of an index being built in memory.
func TestLoadOrRebuildWaitsForAWriter(t *testing.T) {
	root := t.TempDir()
	writeStoreWaitDoc(t, root)
	refresh, err := mdindex.EnsureFresh(root)
	if err != nil {
		t.Fatal(err)
	}
	entries := refresh.Manifest.EntriesSorted()
	release, ok := mdindex.RefreshLock(root)
	if !ok {
		t.Fatal("lock")
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		release()
	}()
	if _, err := LoadOrRebuild(root, entries); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(root, entries); err != nil {
		t.Fatalf("the store was not updated after the wait: %v", err)
	}
}

func writeStoreWaitDoc(t *testing.T, root string) {
	t.Helper()
	p := filepath.Join(root, "context", "notes", "wait.md")
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("---\nkind: notes\nsummary: wait\n---\n\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
