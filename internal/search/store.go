package search

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/util"

	"github.com/sandrolain/sdt/internal/mdindex"
)

// storeDir is the on-disk bleve directory name under .sdt/cache.
const storeDir = "bleve"

// storeMetaVersion invalidates stored meta when the meta schema changes.
const storeMetaVersion = 2

// storeBatchSize is how many documents a fresh build writes at once: one write
// per document costs a disk sync each.
const storeBatchSize = 200

// storeLockWait is how long a search waits for another process to finish writing
// the store: shorter than indexing a large corpus in memory.
var storeLockWait = 3 * time.Second

// storeMetaFile is the sidecar holding the store schema guard and the document
// set the store holds, next to the store directory under .sdt/cache.
var storeMetaFile = filepath.Join(mdindex.CacheDir, "bleve.meta.json")

// storeMeta is the version/schema guard written beside the store, plus what the
// store really holds: entry ID -> the mdindex Entry.Hash it was indexed from. A
// mismatch against the current mapping means the store must be rebuilt, never
// migrated.
type storeMeta struct {
	Version int               `json:"version"`
	Schema  string            `json:"schema"`
	Docs    map[string]string `json:"docs"`
}

// Sentinels the callers branch on. ErrNoStore means no usable store exists or
// the stored one is outdated (callers fall back to an in-memory build);
// ErrStoreBusy means the single writer lock was not acquired.
var (
	ErrNoStore   = errors.New("search: no persistent store")
	ErrStoreBusy = errors.New("search: store write locked")
)

// StorePath returns the on-disk bleve directory under <root>/.sdt/cache.
func StorePath(root string) string {
	return filepath.Join(root, mdindex.CacheDir, storeDir)
}

// storeSchemaFingerprint hashes the current index mapping (the exact schema the
// store is built with), so a mapping change invalidates the cached store.
func storeSchemaFingerprint() (string, error) {
	m, err := buildIndexMapping()
	if err != nil {
		return "", fmt.Errorf("search: mapping: %w", err)
	}
	b, err := util.MarshalJSON(m)
	if err != nil {
		return "", fmt.Errorf("search: fingerprint: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// loadStoreMeta reads the sidecar guard; a missing or invalid file returns
// (nil, nil) so callers treat the store as needing a rebuild.
func loadStoreMeta(root string) (*storeMeta, error) {
	data, err := os.ReadFile(filepath.Join(root, storeMetaFile)) //#nosec G304 -- derived cache path
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m storeMeta
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, nil
	}
	if m.Version != storeMetaVersion {
		return nil, nil
	}
	return &m, nil
}

// saveStoreMeta records the schema guard and the document set of the store it
// describes. It is written after the store directory is swapped into place.
func saveStoreMeta(root, schema string, docs map[string]string) error {
	data, err := json.MarshalIndent(storeMeta{Version: storeMetaVersion, Schema: schema, Docs: docs}, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(root, storeMetaFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil { //#nosec G306 -- derived cache file
		return err
	}
	return os.Rename(tmp, path)
}

// usableMeta returns the stored meta when the store can serve as a base: the
// schema guard matches the current mapping and the store directory opens. Any
// other state returns nil, meaning the store must be rebuilt from scratch.
func usableMeta(root string) (*storeMeta, error) {
	meta, err := loadStoreMeta(root)
	if err != nil || meta == nil {
		return nil, err
	}
	fp, err := storeSchemaFingerprint()
	if err != nil {
		return nil, err
	}
	if fp != meta.Schema {
		return nil, nil
	}
	idx, err := bleve.OpenUsing(StorePath(root), map[string]interface{}{"read_only": true})
	if err != nil {
		return nil, nil // missing or corrupt store: rebuild
	}
	//nolint:errcheck // read-only probe; nothing to flush
	idx.Close()
	return meta, nil
}

// storeDelta compares entries with what the store holds: changed are the IDs
// missing from the store or whose hash differs, removed are the IDs the store
// holds that no entry carries. A nil meta yields a full build (every entry).
func storeDelta(meta *storeMeta, entries []*mdindex.Entry) (changed, removed []string) {
	var docs map[string]string
	if meta != nil {
		docs = meta.Docs
	}
	present := make(map[string]bool, len(entries))
	for _, e := range entries {
		present[e.ID] = true
		if h, ok := docs[e.ID]; !ok || h != e.Hash {
			changed = append(changed, e.ID)
		}
	}
	for id := range docs {
		if !present[id] {
			removed = append(removed, id)
		}
	}
	return changed, removed
}

// LoadOrRebuild returns the serving index for entries (the manifest scan the
// caller already refreshed). It first brings the persistent store up to date
// with RebuildStore, which is a no-op when the store is current and best-effort
// after a short wait on a busy lock. The store is served only when it then matches entries;
// an outdated store is never served, the in-memory index built from entries is
// returned instead.
//
// This is the single entry point CLI and viewer call to serve corpus search.
func LoadOrRebuild(root string, entries []*mdindex.Entry) (*Index, error) {
	deadline := time.Now().Add(storeLockWait)
	for errors.Is(RebuildStore(root, entries), ErrStoreBusy) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	// Busy or failed: OpenStore refuses an outdated store.
	if ix, err := OpenStore(root, entries); err == nil {
		return ix, nil
	}
	return NewFromEntries(entries)
}

// OpenStore opens the persistent bleve store under <root>/.sdt/cache/bleve
// read-only and returns a serving index whose documents come from the store.
// entries supply the serving registry/sections (already on disk, never
// re-indexed here). The store is only served when its schema guard matches the
// current mapping and it holds exactly the documents of entries; otherwise it
// returns (nil, ErrNoStore) so the caller falls back to an in-memory build.
func OpenStore(root string, entries []*mdindex.Entry) (*Index, error) {
	meta, err := usableMeta(root)
	if err != nil {
		return nil, err
	}
	if meta == nil {
		return nil, ErrNoStore
	}
	if changed, removed := storeDelta(meta, entries); len(changed)+len(removed) > 0 {
		return nil, ErrNoStore
	}
	idx, err := bleve.OpenUsing(StorePath(root), map[string]interface{}{"read_only": true})
	if err != nil {
		return nil, ErrNoStore // corrupt or busy store: fall back / rebuild
	}
	ix, err := buildFromEntries(idx, entries, false)
	if err != nil {
		//nolint:errcheck // best-effort close after a half-built serving index
		idx.Close()
		return nil, err
	}
	return ix, nil
}

// RebuildStore brings the persistent store under <root>/.sdt/cache/bleve in line
// with entries. A usable store is updated with the documents whose hash differs
// from its meta and the ones it no longer holds are removed; without a usable
// store it is built from scratch. A store already in line is left alone: no
// lock, no write. Otherwise the single-writer lock is taken, the delta is
// recomputed under it (another process may have updated the store meanwhile),
// the store is swapped in and only then the meta is recorded. A busy lock
// returns ErrStoreBusy and leaves the store as it was.
func RebuildStore(root string, entries []*mdindex.Entry) error {
	if _, err := os.Stat(root); err != nil {
		return fmt.Errorf("search: store root: %w", err)
	}
	meta, err := usableMeta(root)
	if err != nil {
		return err
	}
	if meta != nil && !hasDelta(meta, entries) {
		return nil
	}
	release, ok := mdindex.RefreshLock(root)
	if !ok {
		return ErrStoreBusy
	}
	defer release()

	if meta, err = usableMeta(root); err != nil {
		return err
	}
	if meta != nil && !hasDelta(meta, entries) {
		return nil
	}
	cacheDir := filepath.Join(root, mdindex.CacheDir)
	if err := os.MkdirAll(cacheDir, 0o750); err != nil { //#nosec G301 -- derived cache dir
		return err
	}
	removeStaleBuildDirs(cacheDir)
	tmp, err := os.MkdirTemp(cacheDir, storeDir+".tmp-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // clean up on every early return

	fp, err := storeSchemaFingerprint()
	if err != nil {
		return err
	}
	docs, err := rebuildInto(root, tmp, meta, entries)
	if err != nil {
		return err
	}
	if err := swapStoreDir(tmp, StorePath(root)); err != nil {
		return err
	}
	return saveStoreMeta(root, fp, docs)
}

// hasDelta reports whether the store must change to hold exactly entries.
func hasDelta(meta *storeMeta, entries []*mdindex.Entry) bool {
	changed, removed := storeDelta(meta, entries)
	return len(changed)+len(removed) > 0
}

// removeStaleBuildDirs removes bleve.tmp-* build directories left by processes
// that died, untouched for an hour. Only that name pattern is removed, and
// symlinks are never followed.
func removeStaleBuildDirs(cacheDir string) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-time.Hour)
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), storeDir+".tmp-") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		//nolint:errcheck // best-effort removal of a dead build directory
		os.RemoveAll(filepath.Join(cacheDir, e.Name()))
	}
}

// rebuildInto writes the store for entries into dir (the temp build directory)
// and returns the document set it holds. With a usable base meta the base store
// is copied and the delta applied to the copy; otherwise it is built fresh.
func rebuildInto(root, dir string, meta *storeMeta, entries []*mdindex.Entry) (map[string]string, error) {
	if meta != nil {
		// Copy the base store to the temp dir, then apply doc-level deltas on
		// the copy (the live directory is never opened read-write). A failed
		// copy degrades to a fresh build.
		if cerr := copyDir(StorePath(root), dir); cerr == nil {
			changed, removed := storeDelta(meta, entries)
			return applyDelta(dir, entries, meta.Docs, changed, removed)
		}
		// A partial copy would poison a fresh build below: reset the dir.
		if rerr := os.RemoveAll(dir); rerr != nil {
			return nil, rerr
		}
		if merr := os.MkdirAll(dir, 0o700); merr != nil {
			return nil, merr
		}
	}
	m, err := buildIndexMapping()
	if err != nil {
		return nil, err
	}
	idx, err := bleve.New(dir, m)
	if err != nil {
		return nil, fmt.Errorf("search: store new: %w", err)
	}
	defer func() {
		//nolint:errcheck // best-effort close; content is already persisted
		idx.Close()
	}()
	docs := make(map[string]string, len(entries))
	batch := idx.NewBatch()
	planObjective := planObjectivesByID(entries)
	for _, e := range entries {
		if err := e.LoadBody(); err != nil {
			continue // unreadable doc is skipped, never fatal, and not recorded
		}
		if err := batch.Index(e.ID, docForEntry(e, planObjective)); err != nil {
			return nil, fmt.Errorf("search: store index %s: %w", e.ID, err)
		}
		docs[e.ID] = e.Hash
		if batch.Size() >= storeBatchSize {
			if err := idx.Batch(batch); err != nil {
				return nil, fmt.Errorf("search: store batch: %w", err)
			}
			batch.Reset()
		}
	}
	if err := idx.Batch(batch); err != nil {
		return nil, fmt.Errorf("search: store batch: %w", err)
	}
	return docs, nil
}

// applyDelta opens dir read-write and applies the removed and changed doc
// deltas to it (the copy of a valid base store). docs is the base document set,
// updated to the set the store holds afterwards. A changed doc whose body can no
// longer be read is dropped from the store rather than left outdated.
func applyDelta(dir string, entries []*mdindex.Entry, docs map[string]string, changed, removed []string) (map[string]string, error) {
	idx, err := bleve.OpenUsing(dir, nil)
	if err != nil {
		return nil, fmt.Errorf("search: store open delta: %w", err)
	}
	defer func() {
		//nolint:errcheck // persistence happened when the index flushed on Close
		idx.Close()
	}()
	byID := make(map[string]*mdindex.Entry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}
	planObjective := planObjectivesByID(entries)
	for _, id := range removed {
		if err := idx.Delete(id); err != nil {
			return nil, fmt.Errorf("search: store delete %s: %w", id, err)
		}
		delete(docs, id)
	}
	for _, id := range changed {
		e := byID[id]
		delete(docs, id)
		if err := idx.Delete(id); err != nil {
			return nil, fmt.Errorf("search: store delete %s: %w", id, err)
		}
		if err := e.LoadBody(); err != nil {
			continue // unreadable doc stays out of the store, never fatal
		}
		if err := idx.Index(id, docForEntry(e, planObjective)); err != nil {
			return nil, fmt.Errorf("search: store index %s: %w", id, err)
		}
		docs[id] = e.Hash
	}
	return docs, nil
}

// swapStoreDir atomically replaces dst with src on the same filesystem: src is
// renamed into place and the previous dst moved aside then removed. A reader
// opening during the swap sees no store and falls back; an already-open handle
// keeps serving the old inode until closed.
func swapStoreDir(src, dst string) error {
	aside := dst + ".old"
	if err := os.Rename(dst, aside); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		_ = os.Rename(aside, dst) //nolint:errcheck // best-effort restore
		return err
	}
	//nolint:errcheck // best-effort cleanup of the replaced store
	os.RemoveAll(aside)
	return nil
}

// copyDir copies the directory tree at src into a fresh dst.
func copyDir(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		s := filepath.Join(src, e.Name())
		d := filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := copyDir(s, d); err != nil {
				return err
			}
			continue
		}
		if err := copyFile(s, d); err != nil {
			return err
		}
	}
	return nil
}

// copyFile copies one regular file preserving its mode.
func copyFile(src, dst string) error {
	in, err := os.Open(src) //#nosec G304 -- derived cache tree copy
	if err != nil {
		return err
	}
	defer func() {
		//nolint:errcheck // read-only source
		in.Close()
	}()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm()) //#nosec G304 -- derived cache tree copy
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close() //nolint:errcheck // propagate the write error instead
		return err
	}
	return out.Close()
}
