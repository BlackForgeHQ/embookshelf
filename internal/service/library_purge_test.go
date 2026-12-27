// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/repo/repotest"
	"github.com/blackforge/embookshelf/internal/storage"
	"github.com/blackforge/embookshelf/internal/storage/local"
)

// purgeFixture is a LibraryService over a real database, with every backend
// id resolving to store.
type purgeFixture struct {
	svc      *LibraryService
	libs     *repo.LibraryRepo
	files    *repo.FileRepo
	backends *repo.StorageBackendRepo
}

func newPurgeFixture(t *testing.T, store storage.Storage) purgeFixture {
	t.Helper()
	d := repotest.New(t)
	f := purgeFixture{
		libs: repo.NewLibraryRepo(d), files: repo.NewFileRepo(d), backends: repo.NewStorageBackendRepo(d),
	}
	f.svc = NewLibraryService(f.libs, repo.NewBookRepo(d), LibraryServiceDeps{
		Backends: f.backends,
		LibStore: NewLibraryStore(LibraryStoreDeps{
			Libs: f.libs, Files: f.files, Resolver: storage.ConstantResolver{S: store},
		}),
	}, nil)
	return f
}

func (f purgeFixture) library(t *testing.T, slug, root, kind string) model.Library {
	t.Helper()
	backend, err := f.backends.Create(t.Context(), kind, map[string]any{"root": root})
	if err != nil {
		t.Fatalf("create backend: %v", err)
	}
	lib, err := f.libs.CreateLibrary(t.Context(), slug, slug, root, &backend.ID)
	if err != nil {
		t.Fatalf("CreateLibrary: %v", err)
	}
	return lib
}

func (f purgeFixture) file(t *testing.T, lib model.Library, location string) {
	t.Helper()
	if _, err := f.files.Insert(t.Context(), model.File{LibraryID: lib.ID, Location: location, Format: "EPUB"}); err != nil {
		t.Fatalf("insert files row %q: %v", location, err)
	}
}

// touch writes a file and returns its path.
func touch(t *testing.T, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func onDisk(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// The storage-v2 backfill gave every older local library a backend row, and
// a local backend is rooted at "/". Purging one listed that backend and
// deleted what it found: the whole filesystem.
func TestPurgeDeletesOnlyTheLibrarysOwnFiles(t *testing.T) {
	disk := t.TempDir()
	root := filepath.Join(disk, "books")
	fs, err := local.New("/")
	if err != nil {
		t.Fatal(err)
	}
	f := newPurgeFixture(t, fencedFS{fs, t, disk})
	lib := f.library(t, "migrated", root, "local")

	owned := []string{
		touch(t, root, "Frank Herbert", "Dune", "dune.epub"),
		touch(t, root, "Frank Herbert", "Dune", "metadata.embookshelf.json"),
		touch(t, root, "loose.epub"),
		touch(t, root, "loose.embookshelf.json"),
		touch(t, root, "Old", "legacy.epub"),
	}
	kept := []string{
		touch(t, root, "Old", "notes.txt"),
		touch(t, root, "never-imported.epub"),
		touch(t, disk, "elsewhere", "claimed.epub"),
		touch(t, disk, "books-2", "neighbour.epub"),
	}
	f.file(t, lib, "Frank Herbert/Dune/dune.epub")
	f.file(t, lib, "loose.epub")
	f.file(t, lib, filepath.Join(root, "Old", "legacy.epub"))
	// Rows that point out of the library, whichever way they are spelled.
	f.file(t, lib, filepath.Join(disk, "elsewhere", "claimed.epub"))
	f.file(t, lib, "../books-2/neighbour.epub")

	if _, err := f.svc.DeleteLibrary(t.Context(), lib.ID, true); err != nil {
		t.Fatalf("DeleteLibrary: %v", err)
	}
	for _, p := range owned {
		if onDisk(p) {
			t.Errorf("%s survived the purge", p)
		}
	}
	for _, p := range kept {
		if !onDisk(p) {
			t.Errorf("%s is not the library's, and the purge deleted it", p)
		}
	}
	if onDisk(filepath.Join(root, "Frank Herbert")) {
		t.Error("the purge left an empty folder behind")
	}
	if rows, err := f.backends.List(t.Context()); err != nil || len(rows) != 0 {
		t.Errorf("backend rows = %d, %v, want none", len(rows), err)
	}
}

func TestDeletingALibraryWithoutPurgeLeavesItsFiles(t *testing.T) {
	root := t.TempDir()
	fs, err := local.New("/")
	if err != nil {
		t.Fatal(err)
	}
	f := newPurgeFixture(t, fencedFS{fs, t, root})
	lib := f.library(t, "kept", root, "local")
	book := touch(t, root, "book.epub")
	f.file(t, lib, "book.epub")
	if _, err := f.svc.DeleteLibrary(t.Context(), lib.ID, false); err != nil {
		t.Fatalf("DeleteLibrary: %v", err)
	}
	if !onDisk(book) {
		t.Error("a delete without purge deleted a book file")
	}
}

// An object-store library owns its whole prefix, unless another library is
// in it.
func TestPurgeOfAnObjectStoreLibrary(t *testing.T) {
	bucket := t.TempDir()
	fs, err := local.New(bucket)
	if err != nil {
		t.Fatal(err)
	}
	f := newPurgeFixture(t, bucketFS{fs})
	lib := f.library(t, "remote", "", "s3")
	object := touch(t, bucket, "Author", "Title", "stray.epub")

	other, err := f.libs.CreateLibrary(t.Context(), "Other", "other", "", lib.BackendID)
	if err != nil {
		t.Fatalf("CreateLibrary: %v", err)
	}
	if _, err := f.svc.DeleteLibrary(t.Context(), lib.ID, true); err == nil {
		t.Fatal("purged a prefix that another library shares")
	}
	if _, err := f.libs.GetByID(t.Context(), lib.ID); err != nil || !onDisk(object) {
		t.Fatalf("a refused purge deleted something: library %v, object there %v", err, onDisk(object))
	}

	if _, err := f.libs.DeleteLibrary(t.Context(), other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.DeleteLibrary(t.Context(), lib.ID, true); err != nil {
		t.Fatalf("DeleteLibrary: %v", err)
	}
	if onDisk(object) {
		t.Error("the library's prefix was not emptied")
	}
}

// fencedFS is the "/"-rooted filesystem with everything outside fence out of
// reach, so that a purge gone wrong fails its test and not the machine.
type fencedFS struct {
	storage.Storage
	t     *testing.T
	fence string
}

func (f fencedFS) inside(op, key string) bool {
	if strings.HasPrefix(filepath.Clean("/"+key)+"/", f.fence+"/") {
		return true
	}
	f.t.Errorf("%s reached %q, outside %s", op, key, f.fence)
	return false
}

func (f fencedFS) Delete(ctx context.Context, key string) error {
	if !f.inside("Delete", key) {
		return storage.ErrNotFound
	}
	return f.Storage.Delete(ctx, key)
}

func (f fencedFS) List(ctx context.Context, prefix string) (storage.Iterator, error) {
	if !f.inside("List", prefix) {
		return nil, storage.ErrNotFound
	}
	return f.Storage.List(ctx, prefix)
}

// bucketFS is a directory that says it is an object store.
type bucketFS struct{ storage.Storage }

func (bucketFS) Capabilities() storage.Capability { return storage.CapObjectStore }
