// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/blackforge/embookshelf/internal/jobs"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/repo/repotest"
	"github.com/blackforge/embookshelf/internal/scan"
	"github.com/blackforge/embookshelf/internal/sidecar"
	"github.com/blackforge/embookshelf/internal/storage"
	"github.com/blackforge/embookshelf/internal/storage/local"
)

// These tests follow one book through everything that moves it, over a
// real database and real files, because each of the bugs they pin was two
// records of the same location disagreeing. A fake of either side would
// have agreed with whatever the test believed.

// movedBook is a PDF in its own folder with everything a book can grow
// beside it: a Markdown rendition, a narration and a sidecar.
type movedBook struct {
	t       *testing.T
	root    string
	lib     model.Library
	id      string
	books   *repo.BookRepo
	files   *repo.FileRepo
	orphans *repo.PendingOrphanRepo
	store   storage.Storage
	libs    LibraryStore
	ops     *BookOps
	feed    *MarkdownFeed
	svc     *LibraryService
}

type refusingEnqueuer struct{}

func (refusingEnqueuer) Enqueue(context.Context, jobs.Args) error {
	return errors.New("nothing should be asking for a conversion")
}

func newMovedBook(t *testing.T, objectStore bool) *movedBook {
	t.Helper()
	d := repotest.New(t)
	ctx := context.Background()
	m := &movedBook{
		t: t, root: t.TempDir(),
		books: repo.NewBookRepo(d), files: repo.NewFileRepo(d), orphans: repo.NewPendingOrphanRepo(d),
	}
	libRepo := repo.NewLibraryRepo(d)
	renditions := repo.NewBookMarkdownRenditionRepo(d)

	libPath, rootedAt := m.root, "/"
	if objectStore {
		libPath, rootedAt = "", m.root
	}
	disk, err := local.New(rootedAt)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	m.store = disk
	if objectStore {
		m.store = copyingBackend{disk}
	}
	if m.lib, err = libRepo.CreateLibrary(ctx, "Moved", "moved", libPath, nil); err != nil {
		t.Fatalf("CreateLibrary: %v", err)
	}
	m.libs = NewLibraryStore(LibraryStoreDeps{
		Libs: libRepo, Files: m.files, Renditions: renditions, Folders: m.files, Orphans: m.orphans,
		Resolver: storage.ConstantResolver{S: m.store},
	})
	m.ops = NewBookOps(m.libs, m.files)
	m.feed = NewMarkdownFeed(renditions, m.ops, refusingEnqueuer{})
	m.svc = NewLibraryService(libRepo, m.books, LibraryServiceDeps{LibStore: m.libs}, NewMetadataWriter(MetadataWriterDeps{
		Books: m.books, LibStore: m.libs, Files: m.files, Sidecar: sidecar.NewWriter(),
		Renamer: NewFolderRenamer(FolderRenamerDeps{Files: m.files, Orphans: m.orphans}),
	}))

	const folder = "Abe/Dunes"
	m.write(folder+"/dunes.pdf", "pdf")
	at := folder
	book, err := m.books.CreatePlaced(ctx, model.Book{
		LibraryID: m.lib.ID, Title: "Dunes", Author: "Abe", Format: "PDF",
		Path: folder + "/dunes.pdf", FolderPath: &at,
	}, model.File{Location: folder + "/dunes.pdf", Size: 3, Mtime: time.Now(), ContentHash: sha256Of("pdf")})
	if err != nil {
		t.Fatalf("CreatePlaced: %v", err)
	}
	m.id = book.ID
	md := m.derive(DerivedMarkdown, "# text")
	if err := renditions.Start(ctx, m.id); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := renditions.MarkReady(ctx, m.id, md.Location, md.Size, model.PageCoverage{}, sha256Of("pdf"), "v1"); err != nil {
		t.Fatalf("MarkReady: %v", err)
	}
	m.derive(DerivedNarration, "first narration")
	return m
}

func sha256Of(content string) []byte {
	h := sha256.Sum256([]byte(content))
	return h[:]
}

func (m *movedBook) write(rel, content string) {
	m.t.Helper()
	full := filepath.Join(m.root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		m.t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		m.t.Fatalf("write: %v", err)
	}
}

func (m *movedBook) book() model.Book {
	m.t.Helper()
	b, err := m.books.GetByID(context.Background(), "", m.id)
	if err != nil {
		m.t.Fatalf("GetByID: %v", err)
	}
	return b
}

func (m *movedBook) derive(kind DerivedKind, content string) DerivedRecord {
	m.t.Helper()
	rec, err := m.ops.RecordDerived(context.Background(), m.book(), tempMP3(m.t, content), kind)
	if err != nil {
		m.t.Fatalf("RecordDerived %s: %v", kind, err)
	}
	return rec
}

func (m *movedBook) retitle(title string) {
	m.t.Helper()
	if err := m.svc.UpdateBookMetadata(context.Background(), m.id, func(b *model.Book) { b.Title = title }); err != nil {
		m.t.Fatalf("UpdateBookMetadata: %v", err)
	}
}

func (m *movedBook) scan() {
	m.t.Helper()
	handle, err := m.libs.For(context.Background(), m.lib.ID)
	if err != nil {
		m.t.Fatalf("For: %v", err)
	}
	if _, err := scan.Reconcile(context.Background(), scan.ReconcileInput{
		LibraryID: m.lib.ID, Walk: handle.Walk, Store: handle.Storage, Files: m.files,
	}); err != nil {
		m.t.Fatalf("Reconcile: %v", err)
	}
}

// sweep is the orphan sweeper with the grace window over.
func (m *movedBook) sweep() {
	m.t.Helper()
	ctx := context.Background()
	due, err := m.orphans.SelectDue(ctx, time.Now().Add(48*time.Hour), 100)
	if err != nil {
		m.t.Fatalf("SelectDue: %v", err)
	}
	for _, o := range due {
		if o.Referenced {
			continue
		}
		if err := m.store.Delete(ctx, o.Key); err != nil && !errors.Is(err, storage.ErrNotFound) {
			m.t.Fatalf("sweep %s: %v", o.Key, err)
		}
	}
}

// onDisk is every file in the library, library-relative.
func (m *movedBook) onDisk() []string {
	m.t.Helper()
	var out []string
	if err := filepath.WalkDir(m.root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(m.root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return err
	}); err != nil {
		m.t.Fatalf("walk: %v", err)
	}
	slices.Sort(out)
	return out
}

func (m *movedBook) wantOnDisk(want ...string) {
	m.t.Helper()
	slices.Sort(want)
	if got := m.onDisk(); !slices.Equal(got, want) {
		m.t.Errorf("on disk:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// wantReadable asserts every record of the book leads to its bytes.
func (m *movedBook) wantReadable() {
	m.t.Helper()
	ctx := context.Background()
	rows, err := m.files.ListByBook(ctx, m.id)
	if err != nil {
		m.t.Fatalf("ListByBook: %v", err)
	}
	for _, f := range rows {
		if _, err := os.Stat(filepath.Join(m.root, f.Location)); err != nil {
			m.t.Errorf("files row %s names %q: %v", f.Format, f.Location, err)
		}
	}
	if text, err := m.feed.Text(ctx, m.book(), 1<<10); err != nil || text != "# text" {
		m.t.Errorf("markdown text = %q, err %v", text, err)
	}
}

func eachStore(t *testing.T, run func(t *testing.T, m *movedBook)) {
	for name, objectStore := range map[string]bool{"local": false, "object store": true} {
		t.Run(name, func(t *testing.T) { run(t, newMovedBook(t, objectStore)) })
	}
}

// A retitle moves the folder, and everything in it stays reachable once
// the old keys are swept. The Markdown rendition has no files row, so the
// move used to leave its tracking row naming the swept key: still
// "ready", never stale, and unreadable.
func TestRetitleKeepsEverythingTheBookOwnsReadable(t *testing.T) {
	eachStore(t, func(t *testing.T, m *movedBook) {
		m.retitle("The Dunes")
		m.sweep()

		m.wantReadable()
		m.wantOnDisk(
			"Abe/The Dunes/dunes.pdf",
			"Abe/The Dunes/Dunes.md",
			"Abe/The Dunes/Dunes.mp3",
			"Abe/The Dunes/metadata.embookshelf.json",
		)
	})
}

// A folder renamed outside the app, found by a scan, and then edited. The
// scan used to move only the files row, so the edit wrote its sidecar into
// the old folder, renamed that, and pointed the rows at it.
func TestEditAfterAnOutsideRenameFollowsTheBook(t *testing.T) {
	eachStore(t, func(t *testing.T, m *movedBook) {
		if err := os.Rename(filepath.Join(m.root, "Abe/Dunes"), filepath.Join(m.root, "Abe/By Hand")); err != nil {
			t.Fatalf("rename: %v", err)
		}
		m.scan()
		if got := m.book(); got.FolderPath == nil || *got.FolderPath != "Abe/By Hand" || got.Path != "Abe/By Hand/dunes.pdf" {
			t.Fatalf("after the scan the book says it is at %v, %q", got.FolderPath, got.Path)
		}
		m.wantReadable()

		m.retitle("The Dunes")
		m.sweep()

		m.wantReadable()
		m.wantOnDisk(
			"Abe/The Dunes/dunes.pdf",
			"Abe/The Dunes/Dunes.md",
			"Abe/The Dunes/Dunes.mp3",
			"Abe/The Dunes/metadata.embookshelf.json",
		)
	})
}

// Regeneration replaces the previous generation (ADR-0025 §4) even when
// the title it was named after has changed.
func TestRegeneratingAfterARetitleReplacesThePreviousGeneration(t *testing.T) {
	eachStore(t, func(t *testing.T, m *movedBook) {
		stale := m.book()
		m.retitle("The Dunes")
		m.sweep()

		narration := m.derive(DerivedNarration, "second narration")
		if b, err := os.ReadFile(filepath.Join(m.root, narration.Location)); err != nil || string(b) != "second narration" {
			t.Errorf("narration at %q = %q, err %v", narration.Location, b, err)
		}
		m.derive(DerivedMarkdown, "# text")
		// A job that read the book before the rename. Its first EPUB still
		// goes to the folder the book is in now.
		epub, err := m.ops.RecordDerived(context.Background(), stale, tempMP3(t, "epub"), DerivedEPUB)
		if err != nil {
			t.Fatalf("RecordDerived: %v", err)
		}
		if got := filepath.Dir(epub.Location); got != "Abe/The Dunes" {
			t.Errorf("a job holding the old book wrote into %q", got)
		}

		rows, err := m.files.ListByBook(context.Background(), m.id)
		if err != nil || len(rows) != 3 {
			t.Errorf("files rows = %+v (err %v), want one per format", rows, err)
		}
		m.wantReadable()
		m.wantOnDisk(
			"Abe/The Dunes/dunes.pdf",
			"Abe/The Dunes/Dunes.md",
			"Abe/The Dunes/Dunes.mp3",
			"Abe/The Dunes/Dunes.epub",
			"Abe/The Dunes/metadata.embookshelf.json",
		)
	})
}

// Deleting a book takes what the app wrote for it and leaves what it did
// not.
func TestDeleteBookTakesItsRenditionAndSidecar(t *testing.T) {
	eachStore(t, func(t *testing.T, m *movedBook) {
		m.retitle("The Dunes")
		m.write("Abe/The Dunes/notes.txt", "the user's own")

		if err := m.svc.DeleteBook(context.Background(), m.book()); err != nil {
			t.Fatalf("DeleteBook: %v", err)
		}
		m.sweep()
		m.wantOnDisk("Abe/The Dunes/notes.txt")
	})
}

// A file moved by hand can land beside another book. What the app does to
// a whole folder, or to the one sidecar in it, would then be done to that
// book too.
func TestABookInASharedFolderLeavesItsNeighbourAlone(t *testing.T) {
	eachStore(t, func(t *testing.T, m *movedBook) {
		m.write("Abe/Dunes/other.epub", "other")
		if _, err := m.books.CreatePlaced(context.Background(), model.Book{
			LibraryID: m.lib.ID, Title: "Other", Author: "Abe", Format: "EPUB",
		}, model.File{Location: "Abe/Dunes/other.epub", Mtime: time.Now()}); err != nil {
			t.Fatalf("CreatePlaced: %v", err)
		}

		m.write("Abe/Dunes/metadata.embookshelf.json", "the neighbour's")
		m.retitle("The Dunes")
		m.sweep()
		m.wantReadable()
		if b, err := os.ReadFile(filepath.Join(m.root, "Abe/Dunes/metadata.embookshelf.json")); err != nil || string(b) != "the neighbour's" {
			t.Errorf("the folder's sidecar now reads %q (%v)", b, err)
		}

		if err := m.svc.DeleteBook(context.Background(), m.book()); err != nil {
			t.Fatalf("DeleteBook: %v", err)
		}
		m.sweep()
		m.wantOnDisk("Abe/Dunes/other.epub", "Abe/Dunes/metadata.embookshelf.json")
	})
}

// addLoose puts a book's file straight at the library root, where books
// from before ADR-0003 are.
func (m *movedBook) addLoose(title, author, format, location string) model.Book {
	m.t.Helper()
	m.write(location, location)
	b, err := m.books.CreatePlaced(context.Background(), model.Book{
		LibraryID: m.lib.ID, Title: title, Author: author, Format: format, Path: location,
	}, model.File{Location: location, Mtime: time.Now()})
	if err != nil {
		m.t.Fatalf("CreatePlaced %s: %v", location, err)
	}
	return b
}

// The guess {Author}/{Title} for a loose book can be another book's real
// folder. Its generated EPUB used to overwrite that book's own file and take
// over its files row.
func TestAFirstGenerationNeverLandsOnAnotherFile(t *testing.T) {
	eachStore(t, func(t *testing.T, m *movedBook) {
		ctx := context.Background()
		m.write("Frank Herbert/Dune/Dune.epub", "the neighbour's only copy")
		at := "Frank Herbert/Dune"
		neighbour, err := m.books.CreatePlaced(ctx, model.Book{
			LibraryID: m.lib.ID, Title: "Dune", Author: "Frank Herbert", Format: "EPUB", FolderPath: &at,
		}, model.File{Location: at + "/Dune.epub", Mtime: time.Now()})
		if err != nil {
			t.Fatalf("CreatePlaced: %v", err)
		}
		loose := m.addLoose("Dune", "Frank Herbert", "PDF", "dune.pdf")

		for kind, want := range map[DerivedKind]string{
			DerivedEPUB:      "Frank Herbert/Dune (2)/Dune.epub",
			DerivedNarration: "Frank Herbert/Dune (2)/Dune.mp3",
		} {
			rec, err := m.ops.RecordDerived(ctx, loose, tempMP3(t, string(kind)), kind)
			if err != nil {
				t.Fatalf("RecordDerived %s: %v", kind, err)
			}
			if rec.Location != want {
				t.Errorf("%s went to %q, want %q", kind, rec.Location, want)
			}
		}
		if b, err := os.ReadFile(filepath.Join(m.root, at, "Dune.epub")); err != nil || string(b) != "the neighbour's only copy" {
			t.Errorf("the neighbour's file now reads %q (%v)", b, err)
		}
		if rows, err := m.files.ListByBook(ctx, neighbour.ID); err != nil || len(rows) != 1 {
			t.Errorf("the neighbour has %d files rows (%v), want 1", len(rows), err)
		}

		// In the book's own folder a name can still be taken, by a file the
		// catalog does not know.
		m.write("Abe/Dunes/Dunes.epub", "the user's own")
		if rec := m.derive(DerivedEPUB, "generated"); rec.Location != "Abe/Dunes/Dunes (2).epub" {
			t.Errorf("the generated EPUB went to %q", rec.Location)
		}
	})
}

// refusingInsert is a files table that takes no new rows.
type refusingInsert struct{ DerivedFiles }

func (refusingInsert) Insert(context.Context, model.File) (model.File, error) {
	return model.File{}, errors.New("no such book")
}

func TestADerivedFileNobodyRecordedIsTakenBack(t *testing.T) {
	eachStore(t, func(t *testing.T, m *movedBook) {
		before := m.onDisk()
		ops := NewBookOps(m.libs, refusingInsert{m.files})
		if _, err := ops.RecordDerived(context.Background(), m.book(), tempMP3(t, "epub"), DerivedEPUB); err == nil {
			t.Fatal("RecordDerived succeeded without a files row")
		}
		m.wantOnDisk(before...)
	})
}

// Loose books have one folder between them, the library root, and used to
// write one sidecar into it between them too.
func TestEachLooseBookKeepsItsOwnSidecar(t *testing.T) {
	m := newMovedBook(t, false)
	ctx := context.Background()
	writer := NewMetadataWriter(MetadataWriterDeps{Books: m.books, LibStore: m.libs, Sidecar: sidecar.NewWriter()})
	a, b := m.addLoose("First", "X", "MOBI", "a.mobi"), m.addLoose("Second", "Y", "MOBI", "b.mobi")
	for _, book := range []model.Book{a, b} {
		if _, err := writer.Write(ctx, book.ID, become(book), TriggerManualEdit); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}
	for name, want := range map[string]string{"a.embookshelf.json": "First", "b.embookshelf.json": "Second"} {
		if raw, err := os.ReadFile(filepath.Join(m.root, name)); err != nil || !strings.Contains(string(raw), want) {
			t.Errorf("%s = %q (%v), want %s in it", name, raw, err, want)
		}
	}

	// Deleting one takes its own and leaves the other's.
	if err := m.svc.DeleteBook(ctx, a); err != nil {
		t.Fatalf("DeleteBook: %v", err)
	}
	if onDisk(filepath.Join(m.root, "a.embookshelf.json")) || !onDisk(filepath.Join(m.root, "b.embookshelf.json")) {
		t.Errorf("after deleting the first book: %v", m.onDisk())
	}

	// An edit with the renamer gives the book a folder, and the sidecar goes
	// along under the folder's name for it.
	if err := m.svc.UpdateBookMetadata(ctx, b.ID, func(b *model.Book) { b.Title = "Second Edition" }); err != nil {
		t.Fatalf("UpdateBookMetadata: %v", err)
	}
	for _, want := range []string{"Y/Second Edition/b.mobi", "Y/Second Edition/metadata.embookshelf.json"} {
		if !onDisk(filepath.Join(m.root, want)) {
			t.Errorf("no %s after the edit: %v", want, m.onDisk())
		}
	}
	if onDisk(filepath.Join(m.root, "b.embookshelf.json")) {
		t.Error("the loose sidecar stayed behind")
	}
}

// A file moved up into the author's folder. That folder cannot be renamed
// to one inside itself, and it is not this book's to rename.
func TestABookInItsAuthorsFolderStaysThere(t *testing.T) {
	eachStore(t, func(t *testing.T, m *movedBook) {
		if err := os.Rename(filepath.Join(m.root, "Abe/Dunes/dunes.pdf"), filepath.Join(m.root, "Abe/dunes.pdf")); err != nil {
			t.Fatalf("rename: %v", err)
		}
		m.scan()
		m.retitle("The Dunes")
		m.sweep()

		if got := m.book().Path; got != "Abe/dunes.pdf" {
			t.Errorf("the book says it is at %q", got)
		}
		if _, err := os.Stat(filepath.Join(m.root, "Abe/dunes.pdf")); err != nil {
			t.Errorf("the file moved: %v", err)
		}
	})
}
