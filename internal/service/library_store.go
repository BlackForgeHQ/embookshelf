// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/scan"
	"github.com/blackforge/embookshelf/internal/sidecar"
	"github.com/blackforge/embookshelf/internal/storage"
)

// Delivery modes for BookSource.Kind and the EMBOOKSHELF_PRESIGN_FALLBACK
// env var. The env var name predates the inversion; the string values
// here are the canonical delivery-mode identifiers.
const (
	BookDeliveryPresign = "presign"
	BookDeliveryStream  = "stream"
	BookDeliveryLocal   = "local"
)

// LibraryStore turns a libraryID into a ready-to-use view of that
// Library: the row, the Storage it lives in, the Placer that knows how
// to write into it, and the delivery decision for serving its bytes to
// clients.
//
// Deep seam: callers asking "give me access to library X" — Approve,
// the file-serve handler, audio re-extract, and (eventually) library
// scan + files backfill — all route through For. The Library + its
// Backend (CONTEXT.md: Library is "pinned to one Backend via
// libraries.backend_id") travel together because they always do.
//
// Stateless. Each For() does a fresh LibraryRepo lookup + Resolver
// call. Library mutations are admin-rare; the per-call cost is one
// indexed PK lookup. Cache only on profiling signal.
type LibraryStore interface {
	For(ctx context.Context, libraryID string) (*LibraryHandle, error)
}

// LibraryHandle bundles the Library row with the seams it pins to
// (Storage, Placer) plus the delivery glue. Methods deliver the
// answers callers actually want — relativize, open, deliver — so they
// do not reach back into Resolver / Storage themselves.
//
// Storage may be nil when the Resolver could not resolve the library's
// backend (transient backend error; library still useful for metadata
// reads). Placer may be nil for libraries that have no path AND no
// backend. Callers that require either field check for nil.
type LibraryHandle struct {
	Library model.Library
	Storage storage.Storage
	Placer  Placer

	// PlacerErr holds the reason Placer is nil. Callers that require a
	// Placer (Approve) surface this so admins see the real cause —
	// missing backend, deleted backend_id, library with no path —
	// instead of an opaque "no placer" message.
	PlacerErr error

	files           bookFileLister
	renditions      renditionReader
	folders         FolderSharer
	orphans         PendingOrphansEnqueuer
	presignTTL      time.Duration
	presignFallback string

	// sandboxRoots yields the Book file sandbox's allow-list. Nil admits
	// nothing: the sandbox fails closed.
	sandboxRoots func(context.Context) []string
}

// BookFileLister is the slice of FileRepo a handle actually needs to
// find a book's bytes. Narrow so the delivery logic is testable without
// a database — and exported because it is LibraryStoreDeps' Files seam:
// two adapters make it real, the Postgres FileRepo in production and
// servicetest's in-memory rows in tests (#338).
type BookFileLister interface {
	ListByBook(ctx context.Context, bookID string) ([]model.File, error)
}

// bookFileLister is the historical in-package spelling.
type bookFileLister = BookFileLister

// LibraryByIDReader is the one LibraryRepo read For makes.
type LibraryByIDReader interface {
	GetByID(ctx context.Context, id string) (model.Library, error)
}

// IsObjectStore reports whether this library's bytes live in a remote
// object store rather than on the local filesystem. Names the question
// once: the in-file metadata embed (ADR-0001), the folder-rename
// strategy (ADR-0005) and byte deletion (whether the orphan queue is
// involved at all, also ADR-0005) branch on it. Those are policies — what
// this library's kind means for a decision — and each is stated where its
// ADR lives.
//
// The mechanical questions do not come here. Every question about *keys*
// — walking, resolving a location, writing one — goes through the keys
// seam (library_keys.go),
// and every question about *serving* bytes goes through FileSource; both
// ask this once on their caller's behalf. A caller reading the capability
// to derive a key or a delivery mode is answering a question that already
// has an answer, and will answer it differently.
//
// Asked of the adapter, not of libraries.backend_id. That column was
// the previous answer and it was wrong for exactly one install shape:
// the storage-v2 backfill gave every pre-existing *local* library a
// kind=local backend row, so a non-NULL backend_id meant "a backend row
// exists" to the migrator and "is not local" to this tier. A migrated
// local library therefore took every object-store branch — the key rule
// handed a "/"-rooted local backend a library-relative key, the in-file
// embed switched itself off, and a folder rename enqueued pending
// orphans that CONTEXT says local backends do not produce (#202).
//
// A nil Storage answers false: a library whose backend could not be
// resolved is not an object store, it is unusable, and every caller
// guards Storage separately.
func (h *LibraryHandle) IsObjectStore() bool {
	if h.Storage == nil {
		return false
	}
	return h.Storage.Capabilities()&storage.CapObjectStore != 0
}

// keys is the handle's key-arithmetic seam (#346): every question
// about keys goes through this one pure value — see library_keys.go,
// where the rules and their tests live. The single place the handle
// asks IsObjectStore to answer a question about *keys*.
func (h *LibraryHandle) keys() libraryKeys {
	return libraryKeys{lib: h.Library, objectStore: h.IsObjectStore()}
}

// bookFiles is the handle's files-table seam (#346): the four lookups
// and their one absence policy live in book_files.go.
func (h *LibraryHandle) bookFiles() bookFiles {
	return bookFiles{lister: h.files}
}

// delivery is the handle's delivery seam (#346): how bytes reach a
// client, over the keys seam and the presign config — book_delivery.go.
func (h *LibraryHandle) delivery() bookDelivery {
	return bookDelivery{
		store:           h.Storage,
		keys:            h.keys(),
		presignTTL:      h.presignTTL,
		presignFallback: h.presignFallback,
	}
}

// libraryLocalRoot is the one reading of "where does this library live on
// disk". Two columns say it — storage-v2's root and the legacy path — and
// which one is populated depends on how old the row is, so the preference
// order is a fact about the schema rather than about any one caller. Empty
// means the library has no filesystem of its own: an s3 library, whose
// prefix the backend encodes and whose root column is deliberately blank
// (repo.LibraryRepo.CreateLibrary).
//
// A free function and not only a handle method because the sandbox roots
// ask it of every library in a listing, where building a handle apiece
// would resolve N backends to read two columns.
func libraryLocalRoot(lib model.Library) string {
	if lib.Root != nil && *lib.Root != "" {
		return *lib.Root
	}
	return lib.Path
}

// LibraryLister is the slice of the library catalog the sandbox roots
// need. Narrow so the roots are testable without a database; both of
// its users — the LibraryStore's handles and book deletion — pass the
// LibraryRepo.
type LibraryLister interface {
	List(ctx context.Context) ([]model.Library, error)
}

// BookFileRoots is the allow-list half of the Book file sandbox: the
// directories a book file may be served from. Two sources,
// and only two — the BookDrop staging area, and every library that lives
// on a filesystem. A library with no local root (s3-backed) contributes
// nothing, which is how an object-store install ends up with a sandbox
// that admits only BookDrop.
//
// The counterpart to SandboxPath. It was written twice — once here in
// the service tier, once character-for-character in the HTTP layer — and
// a third time in the comic reader before CBZ moved onto the storage
// seam. One implementation is the property the sandbox is named for.
//
// Degrades rather than fails: a listing error yields the roots we do
// have. The sandbox fails closed, so the worst case is a refused serve,
// never a widened gate. A nil lister is the same case —
// an install with no library catalog wired keeps BookDrop and nothing
// else.
func BookFileRoots(ctx context.Context, bookDropPath string, libs LibraryLister) []string {
	roots := make([]string, 0, 4)
	if bookDropPath != "" {
		roots = append(roots, bookDropPath)
	}
	if libs == nil {
		return roots
	}
	list, err := libs.List(ctx)
	if err != nil {
		slog.Warn("book file sandbox: list libraries for roots", "err", err)
		return roots
	}
	for _, lib := range list {
		if root := libraryLocalRoot(lib); root != "" {
			roots = append(roots, root)
		}
	}
	return roots
}

// LocalPath resolves a library-relative location to an absolute path on
// a local library. Empty for object-store-backed libraries, which have
// no filesystem to resolve against, and for a local library with no root
// configured, which has nothing to resolve against yet.
func (h *LibraryHandle) LocalPath(location string) string {
	return h.keys().localPath(location)
}

// StorageKey turns a files.location into the key this library's Storage
// actually answers to.
//
// Exported because the job tier needs it too. While it was private,
// internal/task re-derived it and the copy was missing both branches
// below — it joined the root on unconditionally, so a legacy absolute
// location asked for /lib/root/lib/root/… and hashed nothing, on every
// boot, forever (#201).
//
// files.location is relative to the library root (CONTEXT, "Files row"),
// but a local install's LocalFS is rooted at "/" and expects absolute
// keys — it is deliberately not rooted per library, because the scan
// worker and bookdrop ingest hand it absolute paths. Nothing reconciled
// the two, so every read of a locally-placed book asked the filesystem
// for "/Author/Title/book.epub" and got nothing.
//
// The symptom was quiet in one direction and loud in the other: reading
// a book failed outright, while reading-guide generation degrades an
// unreadable book to a metadata-only guide by design, so every EPUB on a
// local library silently produced the weaker guide ADR-0024 §2 reserves
// for formats with no extractable text.
//
// Backend-backed libraries are untouched: their keys are already the
// object keys, and the backend encodes its own prefix — which is what
// LocalPath returning "" for them means here, rather than a second
// reading of the same capability bit.
func (h *LibraryHandle) StorageKey(location string) string {
	return h.keys().storageKey(location)
}

// OpenBook returns the book's bytes, wherever they live. Callers that
// want content — Send-to-Kindle, device push, the text and narration
// readers — use this and never learn the delivery vocabulary;
// BookSource stays for the file-serve handler, which genuinely needs a
// routing answer.
//
// Deliberately never presigns: a presigned URL is an answer for the
// browser, useless to a caller that needs the bytes in-process.
//
// The returned Source must be closed.
func (h *LibraryHandle) OpenBook(ctx context.Context, book model.Book) (storage.Source, error) {
	located, err := h.LocateBook(ctx, book)
	if err != nil {
		return nil, err
	}
	return located.Open()
}

// LocatedBook is a book's bytes, found but not yet opened: their
// Bytes identity (CONTEXT.md) and a way to open them.
//
// The two halves are separate because a cache needs the first without
// the second — a warm comic serves page 400 from the identity alone,
// which on an object-store library is a network round trip saved per
// page. Both come out of the one files lookup.
type LocatedBook struct {
	Identity string
	open     func() (storage.Source, error)
}

// Open opens the located bytes. The returned Source must be closed.
func (b LocatedBook) Open() (storage.Source, error) { return b.open() }

// LocateBook finds a book's bytes. Three outcomes and no others:
//
//   - a files row: the bytes are in Storage, under that row's key;
//   - no files row: not placed, an os.ErrNotExist. books.path is never
//     read for bytes — every book is created with its files row
//     (BookDropService.Approve), and the storage-v2 backfill gave one to
//     every book that predates it (#402);
//   - a files lookup that failed: that error, never read as not placed.
func (h *LibraryHandle) LocateBook(ctx context.Context, book model.Book) (LocatedBook, error) {
	f, err := h.placedFile(ctx, book)
	if err != nil {
		return LocatedBook{}, err
	}
	if h.Storage == nil {
		return LocatedBook{}, errNoStorage
	}
	key := h.StorageKey(f.Location)
	return LocatedBook{
		Identity: fileIdentity(f),
		open: func() (storage.Source, error) {
			src, oerr := h.Storage.Open(ctx, key)
			if oerr != nil {
				return nil, fmt.Errorf("open %s: %w", key, oerr)
			}
			return src, nil
		},
	}, nil
}

// placedFile is the book's own files row, the one record of where its
// bytes are: no row is not placed (os.ErrNotExist), and a lookup that
// failed stays an error of its own.
func (h *LibraryHandle) placedFile(ctx context.Context, book model.Book) (model.File, error) {
	f, found, err := h.bookFiles().primary(ctx, book)
	if err != nil {
		return model.File{}, fmt.Errorf("list book files: %w", err)
	}
	if !found {
		return model.File{}, fmt.Errorf("book %s has no files row: %w", book.ID, os.ErrNotExist)
	}
	return f, nil
}

// fileIdentity is the Bytes identity of a files row.
//
// The content hash when there is one, because that is the only identity
// that cannot be wrong: a replaced file is a different key, so a cache
// can never hand out its predecessor's pages, and a deleted one takes
// its key out of circulation.
//
// files.content_hash is nil only in the window between a scan finding a
// file and the boot-time hashing pass reaching it (task.RunFilesBackfill).
// For that window the identity falls back to the row's own id plus the
// size and mtime the scan tracks — the same facts every scanner uses to
// decide a file changed. Weaker, and its prefix says so.
func fileIdentity(f model.File) string {
	if len(f.ContentHash) > 0 {
		return "sha256:" + hex.EncodeToString(f.ContentHash)
	}
	return fmt.Sprintf("file:%s:%d:%d", f.ID, f.Size, f.Mtime.UnixNano())
}

// sandbox is the Book file sandbox, applied by the handle to every
// filesystem path it hands out (a "local" delivery answer). The roots
// are computed per call and only here, so a read through Storage never
// lists the libraries.
func (h *LibraryHandle) sandbox(ctx context.Context, path string) (string, error) {
	var roots []string
	if h.sandboxRoots != nil {
		roots = h.sandboxRoots(ctx)
	}
	return SandboxPath(path, roots)
}

// errNoStorage is the one spelling of "this handle resolved no
// Storage" — a transient backend failure at For time; the library is
// still useful for metadata reads, and every byte-touching method
// refuses with this rather than its own sentence (#346).
var errNoStorage = errors.New("library handle: no storage")

// ErrNoOrphanQueue says an object-store byte delete had no pending-
// orphans queue to defer into, so the bytes were left behind. Rides the
// bytes-step warning path of DeleteBookAndBytes / DeleteNarrationAndBytes
// — never fails the row delete.
var ErrNoOrphanQueue = errors.New("no orphan queue wired; bytes not scheduled for deletion")

// BookDeleteGrace is how long a deleted book's bytes linger on a
// backend-backed library before the sweeper removes them. Comfortably
// longer than any presigned URL this application issues, so a download
// already in flight when the row went finishes rather than 404s.
const BookDeleteGrace = time.Hour

// DeleteBookAndBytes deletes a book and the bytes it owned, in the only
// order that works, by taking the row delete as the middle step. The
// bytes are its files rows', its Markdown rendition and its sidecar;
// anything else in the folder is the user's (ADR-0003 §12).
//
// The ordering is forced by the schema and it is not free to choose:
// deleting the books row cascades its files rows, so the keys have to be
// snapshotted while the row that names them still exists, and the bytes
// removed only once it is gone. Both halves were well covered on their
// own and neither can enforce the sequence alone, so it lived as prose
// plus one correct caller — which is a rule, not a type. Handing the row
// delete in makes the wrong order unwritable: a caller supplies *what*
// deletes the row and this method decides *when*, so there is no
// arrangement of the two calls left for it to get wrong.
//
// Two errors because the caller does two different things with them.
// err is the row delete's, and it is fatal: it is the authoritative step,
// nothing after it has run, and re-issuing the request is a legitimate
// retry. bytesErr is the cleanup's, and it is a warning: the row is
// already gone, so failing the call would tell the user their delete did
// not happen when it did — while swallowing it would let a stranded
// half-gigabyte of narration read as a clean delete (ADR-0025 §6). A
// failed snapshot lands in bytesErr too: it costs the list, not the
// delete, so the row still goes and the bytes wait for an operator.
func (h *LibraryHandle) DeleteBookAndBytes(
	ctx context.Context,
	book model.Book,
	deleteRow func(context.Context) error,
) (bytesErr error, err error) {
	locations, listErr := h.ownedLocations(ctx, book)
	if err := deleteRow(ctx); err != nil {
		return nil, err
	}
	return errors.Join(listErr, h.DeleteBookBytes(ctx, book.ID, locations)), nil
}

// ownedLocations is every location a book's delete takes with it. Beside
// its files rows a book owns two files that have none: the Markdown
// rendition and the sidecar. What could be found is returned along with
// the error for what could not.
func (h *LibraryHandle) ownedLocations(ctx context.Context, book model.Book) ([]string, error) {
	files, filesErr := h.bookFiles().all(ctx, book.ID)
	var owned []string
	for _, f := range files {
		if f.Location != "" {
			owned = append(owned, f.Location)
		}
	}
	markdown, mdErr := h.markdownLocation(ctx, book.ID)
	if markdown != "" {
		owned = append(owned, markdown)
	}
	var sideErr error
	if primary, placed := primaryOf(files, book); placed {
		var side string
		if side, sideErr = h.sidecarFor(ctx, book.ID, primary.Location); sideErr == nil {
			owned = append(owned, side)
		}
	}
	return owned, errors.Join(filesErr, mdErr, sideErr)
}

// sidecarFor is where the sidecar of the book whose own file is at location
// belongs: at the top of the book's folder, or, when the folder is not the
// book's alone, paired with the file. The library root is never one book's.
// Everything that writes, moves or deletes a sidecar asks this.
//
// ponytail: two loose books whose files differ only in extension share one
// paired name. An edit moves a loose book into its own folder, so they meet
// only until then.
func (h *LibraryHandle) sidecarFor(ctx context.Context, bookID, location string) (string, error) {
	rel, inside := h.relative(location)
	folder := folderOf(rel)
	if !inside || folder == "" {
		return sidecar.LegacyKeyFor(location), nil
	}
	shared, err := h.folderShared(ctx, bookID, folder)
	if err != nil {
		return "", err
	}
	if shared {
		return sidecar.LegacyKeyFor(location), nil
	}
	return sidecar.KeyFor(location), nil
}

// folderShared reports whether a library-relative folder holds files of a
// book other than bookID.
func (h *LibraryHandle) folderShared(ctx context.Context, bookID, folder string) (bool, error) {
	if h.folders == nil {
		return false, nil
	}
	return h.folders.FolderShared(ctx, h.Library.ID, bookID, folder)
}

// relative is a files.location in its library-relative form. A row from
// before storage-v2 can hold an absolute one (ADR-0030); false says it is
// not inside this library.
func (h *LibraryHandle) relative(location string) (string, bool) {
	if !path.IsAbs(location) {
		return location, true
	}
	rel, err := newLibRoot(libraryLocalRoot(h.Library)).rel(location)
	return rel, err == nil
}

// BookFile returns one of a book's files rows by id. Used by callers
// that hold a pointer to a specific rendition rather than a format.
func (h *LibraryHandle) BookFile(ctx context.Context, bookID, fileID string) (model.File, bool) {
	return h.bookFiles().byID(ctx, bookID, fileID)
}

// PrimaryFile returns the book's own files row — the one whose format
// matches books.format, the same choice the primary-hash lookup makes.
//
// found separates "this book has no files rows at all" — a book that is
// not placed — from an error,
// which is a lookup that broke and must not be read as an absent file.
// The hash lookup folds both into nil because a hash is advisory
// there; a caller deciding where to read bytes from cannot.
func (h *LibraryHandle) PrimaryFile(ctx context.Context, book model.Book) (model.File, bool, error) {
	return h.bookFiles().primary(ctx, book)
}

// primaryContentHash is the hash of the book's own file — the one
// whose format matches books.format, i.e. the thing a narration is made
// from rather than the narration itself. Unexported since #346:
// NewPrimaryHash is its one consumer, and every tier reaches the hash
// through that constructor so the degrade policy stays shared.
func (h *LibraryHandle) primaryContentHash(ctx context.Context, book model.Book) []byte {
	return h.bookFiles().primaryHash(ctx, book)
}

// NewPrimaryHash is the "which bytes is this book, right now" lookup —
// the provenance side of every derived artifact, and the current side
// of every model.Stale comparison. One constructor so every tier shares
// the degrade policy: an unresolvable library degrades to "no hash"
// (the callers' documented empty-hash tolerance) but says so — silently
// absorbing an infrastructure failure into "reads as fresh" is the
// quiet failure ADR-0033 §5 exists to refuse (#297).
func NewPrimaryHash(store LibraryStore) func(context.Context, model.Book) []byte {
	return func(ctx context.Context, book model.Book) []byte {
		handle, err := store.For(ctx, book.LibraryID)
		if err != nil {
			slog.Warn("primary hash: resolve library", "book", book.ID, "err", err)
			return nil
		}
		return handle.primaryContentHash(ctx, book)
	}
}

// DeleteBookBytes removes the objects a book owned, given keys that were
// read before the row was deleted. Deleting a book goes through
// DeleteBookAndBytes, which is what guarantees that; this stays exported
// for the callers that already hold one specific key — the narration
// sweep holds the single files row a run generated.
//
// Exists because deleting a book used to unlink only books.path — the
// legacy single-path field — so a book on a backend-backed library left
// its objects behind entirely, and a book with more than one file left
// all but one. Tolerable while a book was one 2 MB EPUB; not once a
// generated narration is half a gigabyte (ADR-0025 §6).
//
// Local libraries delete inline. Backend-backed ones enqueue the keys
// for the orphan sweeper instead (ADR-0005), because the bytes may still
// be serving a presigned URL. Best-effort per key: one unreachable
// object does not strand the rest, and every failure is reported in the
// returned error. Callers treat that error as a warning — the row is
// already gone and lying about it would be worse.
func (h *LibraryHandle) DeleteBookBytes(ctx context.Context, bookID string, locations []string) error {
	if len(locations) == 0 {
		return nil
	}

	if h.IsObjectStore() {
		if h.orphans == nil {
			// Without an orphan queue the byte delete cannot be deferred
			// safely, and answering nil here was a silent leak of
			// everything the book owned (#346). Callers treat this error
			// as a warning beside the authoritative row delete — the
			// delete still succeeds, the leak is on the record (#297's
			// warn-not-absorb direction).
			slog.Warn("delete book bytes: no orphan queue; object-store bytes left behind",
				"book", bookID, "library", h.Library.ID, "keys", len(locations))
			return fmt.Errorf("book %s: %w", bookID, ErrNoOrphanQueue)
		}
		id := bookID
		rows := make([]repo.PendingOrphanInsert, 0, len(locations))
		eligible := time.Now().Add(BookDeleteGrace)
		for _, key := range locations {
			rows = append(rows, repo.PendingOrphanInsert{
				LibraryID:  h.Library.ID,
				Key:        key,
				EligibleAt: eligible,
				Reason:     repo.ReasonOrphanBookDelete,
				BookID:     &id,
			})
		}
		if err := h.orphans.Insert(ctx, rows); err != nil {
			return fmt.Errorf("enqueue orphans for book %s: %w", bookID, err)
		}
		return nil
	}

	if h.Storage == nil {
		// The same stated-degrade rule as the orphan arm: a handle whose
		// backend did not resolve cannot delete anything, and answering
		// nil would report bytes cleaned that are still there (#346).
		return fmt.Errorf("book %s: %w", bookID, errNoStorage)
	}
	var failures []error
	for _, location := range locations {
		// Through storageKey, not the raw location: a local install's
		// LocalFS is rooted at "/" and answers to absolute keys, so
		// handing it the library-relative files.location asked the
		// filesystem to delete "/Author/Title/book.epub" and quietly
		// removed nothing. The same reason OpenBook goes through it.
		key := h.StorageKey(location)
		if derr := h.Storage.Delete(ctx, key); derr != nil && !errors.Is(derr, storage.ErrNotFound) {
			failures = append(failures, fmt.Errorf("delete %s: %w", key, derr))
		}
	}
	return errors.Join(failures...)
}

// DeleteNarrationAndBytes removes one of a book's files rows and the bytes
// it named, in the only order that works, by taking the row delete as its
// middle step.
//
// The narration counterpart to DeleteBookAndBytes, and a separate
// operation rather than a call to it because the book outlives its
// narration: DeleteBookAndBytes snapshots every location the book owns,
// which here would take the EPUB the narration was made from.
//
// A row whose location cannot be read is reported rather than passed over.
// That silence is exactly how the audio came to outlive the narration: a
// lookup that answers "not found" and a cleanup that declines look
// identical to a caller, and one of them means half a gigabyte is still
// being paid for.
func (h *LibraryHandle) DeleteNarrationAndBytes(
	ctx context.Context,
	bookID, fileID string,
	deleteRow func(context.Context) error,
) (bytesErr error, err error) {
	f, found := h.BookFile(ctx, bookID, fileID)
	if err := deleteRow(ctx); err != nil {
		return nil, err
	}
	if !found || f.Location == "" {
		return fmt.Errorf("narration file %s of book %s has no readable location; its bytes are left behind",
			fileID, bookID), nil
	}
	return h.DeleteBookBytes(ctx, bookID, []string{f.Location}), nil
}

// Relativize is gone with its only caller. The scan worker walked from
// the library root and un-absolutized each entry against it; Walk below
// does the rooting itself, from the prefix it listed under rather than
// from the root as spelled, and nothing else ever asked. ADR-0030's
// Consequences named Relativize and relativeToRoot as live producers of
// absolute locations, "the very rows a migration would have had to clean up"
// — libRoot.rel is now the single relativizer, and this one is retired
// rather than reimplemented.

// ErrNoWalkRoot says a local library has no root configured, so there
// is nothing for Walk to start from.
//
// A named error rather than an empty result because those two are not
// the same answer anywhere it matters: an empty walk means every file
// in the library is gone, and the scan worker acts on that by
// soft-flagging every row for the purge sweeper. "Unconfigured" is a
// state to report to an admin, and it has to be impossible to mistake
// for "the library is empty".
var ErrNoWalkRoot = errors.New("library has no local root to walk")

// Walk lists everything in the library, as entries whose Location is
// library-relative — the vocabulary files.location is stored in
// (CONTEXT, "Files row") — and whose Key is what this library's Storage
// answers to for those bytes.
//
// The rooting question is answered here, once, for both kinds of
// backend. An object store owns its own per-library prefix, so the walk
// starts at the top of it and its keys are already library-relative. A
// local backend is rooted at "/" for the whole instance (ADR-0030 §1),
// so the walk starts at the library's own root and every key comes back
// as a whole filesystem path with the leading slash off — which is what
// a "/"-rooted backend reports even though it also answers to the
// absolute form (storagetest, KeyShapesNameTheSameObject).
//
// Callers used to make that choice for themselves, and the scan worker
// made it wrong in the one direction that is silent: an S3 library has
// no root by design, that read as "not configured", and library scan
// skipped every one of them while reporting success (#203).
//
// The relative form is derived by stripping the prefix the walk
// actually listed under, not by matching the library root as an admin
// happened to spell it. The backend cleans the prefix before listing,
// so a root that is spelled with a redundant separator does not match
// what comes back, and the old string-prefix rule fell through to
// emitting the absolute path — at which point every entry reads New,
// every row reads Missing, and the whole library is flagged for the
// purge sweeper. A walk that promises library-relative locations has to
// promise it for every spelling of the root.
//
// The listing is materialised: its one consumer diffs it against the
// whole files table, so streaming buys nothing. A walk that could not read
// some folders returns the rest and a *scan.PartialWalk naming them; any
// other error means the listing broke off and says nothing about what it
// did not reach.
//
// The iteration is here rather than behind a helper in the scan package
// because there was never a second caller to justify one: what scan
// exported was a channel pair plus an invariant that both had to be
// drained, and its only consumer drained them straight into this slice.
// Cancellation is not lost with the channels — storage iterators check
// ctx themselves, and the error comes back with the partial listing.
func (h *LibraryHandle) Walk(ctx context.Context) ([]scan.WalkEntry, error) {
	if h.Storage == nil {
		return nil, errNoStorage
	}
	prefix, ok := h.keys().root()
	if !ok {
		return nil, ErrNoWalkRoot
	}
	base := walkBase(prefix)

	it, err := h.Storage.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	defer func() { _ = it.Close() }()

	var walked []scan.WalkEntry
	for {
		obj, err := it.Next(ctx)
		if errors.Is(err, io.EOF) {
			return walked, nil
		}
		var unread *storage.UnreadError
		if errors.As(err, &unread) {
			partial := &scan.PartialWalk{Err: unread}
			for _, key := range unread.Keys {
				place := scan.WalkEntry{Key: key}
				if key != base {
					place.Location = trimWalkBase(key, base)
				}
				partial.Unread = append(partial.Unread, place)
			}
			return walked, partial
		}
		if err != nil {
			return walked, err
		}
		walked = append(walked, scan.WalkEntry{
			// The location is rooted here, by the one place that knows
			// what the walk listed under; the key is what the backend
			// answered with, carried through untouched so a reader never
			// re-derives it (ADR-0030 §2).
			Location: trimWalkBase(obj.Key, base),
			Key:      obj.Key,
			Size:     obj.Size,
			Mtime:    obj.ModTime,
			ETag:     obj.ETag,
		})
	}
}

// Open opens a Source at a library-relative location — a Markdown
// rendition row's, or any other location this library's placements
// recorded.
//
// Through StorageKey, always: the local backend is rooted at "/"
// (ADR-0030), so a bare location would be read relative to nowhere and
// miss. Backend-backed libraries pass through unchanged — their keys are
// already object keys. Mirrors what OpenBook does for files rows. The
// handle used to carry two opens — this one under the name OpenMarkdown
// and a zero-caller twin that skipped StorageKey, which is exactly the
// rooting mistake this one exists to prevent (#337).
func (h *LibraryHandle) Open(ctx context.Context, location string) (storage.Source, error) {
	if h.Storage == nil {
		return nil, errNoStorage
	}
	return h.Storage.Open(ctx, h.StorageKey(location))
}

// unplace takes back a file the Placer put at a location, and the folders
// made for it: the book it was for does not exist.
func (h *LibraryHandle) unplace(ctx context.Context, location string) error {
	if h.Storage == nil {
		return errNoStorage
	}
	key := h.StorageKey(location)
	if err := h.Storage.Delete(ctx, key); err != nil {
		return err
	}
	if !h.IsObjectStore() {
		pruneEmptyFolders(newLibRoot(filepath.Clean(libraryLocalRoot(h.Library))), filepath.Dir(filepath.Clean(key)))
	}
	return nil
}

// Exists reports whether there is a file at a library-relative location.
// An error is a question that got no answer, never a no.
func (h *LibraryHandle) Exists(ctx context.Context, location string) (bool, error) {
	if h.Storage == nil {
		return false, errNoStorage
	}
	if _, ok := h.keys().root(); !ok {
		return false, ErrNoPlaceRoot
	}
	_, err := h.Storage.Head(ctx, h.StorageKey(location))
	if errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// ErrNoPlaceRoot says a local library has no root configured, so there
// is nowhere for PlaceAt to write.
//
// Named, and checked before a byte moves, because the alternative is
// silent and destructive: the local backend is rooted at "/", so a
// placement that let an unrooted location through would write a book's
// file to the filesystem root and record a files row pointing at it.
var ErrNoPlaceRoot = errors.New("library has no local root to place into")

// PlaceAt writes a local file to a location this library already has a
// name for, and consumes the source.
//
// This is placement for a book that exists. Placer is placement for a
// book that does not, and the difference is not a mode — it is which
// question is being answered. Placer *names* the destination: it derives
// {Author}/{Title}/ from the source's metadata, walks a " (2)" suffix
// until it finds a folder nobody owns, and keeps the source's basename.
// PlaceAt is handed the name and only has to write it. Pointed at an
// existing book, every one of Placer's naming decisions is wrong: the
// collision suffix drops the file into a sibling "Title (2)" folder that
// a later Library scan reads as a second book — the exact outcome
// ADR-0025 exists to prevent — and the basename would be the temp file's,
// embookshelf-audiobook-1234567.mp3.
//
// So the collision suffix is deliberately out of scope here rather than
// switched off by a flag. Landing on the same key twice is the point:
// regeneration is destructive by design (ADR-0025 §4), and a second run
// that suffixed instead would accumulate half-gigabyte renditions.
//
// Nor does it route through the Placer seam to reuse the adapter bodies,
// which is the tempting version of this. PlacerBuilder still picks its
// adapter from libraries.backend_id — the column IsObjectStore exists
// because it answers "a backend row exists", not "is not local" (#202) —
// so a migrated local library gets a BackendPlacer over a "/"-rooted
// LocalFS, and a library-relative key would land at the filesystem root.
// Approve lives with that; a write path being built today should not
// inherit it. The mechanics are not duplicated either way: an object
// store and a local library differ only in what their keys are rooted at,
// which the keys seam already answers, and both write through the one Put.
//
// Going through the backend rather than moving the file by hand is also
// what makes the failure clean. Both adapters write all-or-nothing —
// LocalFS through a temp file in the destination directory that it
// removes on any failure, S3 in a single PutObject — so a placement that
// fails leaves no partial artifact at the book's own key and no stray
// temp beside it. The source is left alone on failure: it is the
// caller's, to retry with or to reap.
//
// Destructive on srcPath on success, like Placer.Place: after it returns
// the caller must treat srcPath as gone. Size and Mtime are the source's,
// captured before the bytes move out of reach, so the caller does not
// re-stat. On a local library that used to be exact — a rename carries
// the source's mtime across and a write does not — so the recorded mtime
// is now approximate there too, as it has always been for an upload. The
// cost is bounded and self-correcting: scan/differ compares size plus
// mtime-to-the-second and falls back to hashing, so at worst the next
// scan reads the file once and settles the row.
func (h *LibraryHandle) PlaceAt(ctx context.Context, location, srcPath, format string) (PlaceResult, error) {
	if h.Storage == nil {
		return PlaceResult{}, errNoStorage
	}
	if _, ok := h.keys().root(); !ok {
		return PlaceResult{}, ErrNoPlaceRoot
	}
	info, err := os.Stat(srcPath)
	if err != nil {
		return PlaceResult{}, fmt.Errorf("stat source: %w", err)
	}
	f, err := os.Open(srcPath)
	if err != nil {
		return PlaceResult{}, fmt.Errorf("open source: %w", err)
	}
	defer func() { _ = f.Close() }()

	opts := []storage.PutOption{}
	if mime := storageMIMEForFormat(format); mime != "" {
		opts = append(opts, storage.WithContentType(mime))
	}
	if _, err := h.Storage.Put(ctx, h.StorageKey(location), f, opts...); err != nil {
		return PlaceResult{}, fmt.Errorf("put %s: %w", location, err)
	}

	_ = f.Close()
	if err := os.Remove(srcPath); err != nil {
		slog.Warn("place: remove source after write", "path", srcPath, "err", err)
	}
	return PlaceResult{
		Location:   location,
		FolderPath: path.Dir(location),
		Size:       info.Size(),
		Mtime:      info.ModTime(),
	}, nil
}

// BookSource returns the delivery decision for serving a book through
// this library: FileSource for the book's own files row (placedFile).
// The three delivery modes and when each applies are FileSource's.
func (h *LibraryHandle) BookSource(ctx context.Context, book model.Book) (BookSource, error) {
	f, err := h.placedFile(ctx, book)
	if err != nil {
		return BookSource{}, err
	}
	return h.FileSource(ctx, f.Location)
}

// FileSource is the delivery decision for one stored location, which
// is the whole of the decision — BookSource above is this plus the
// question of which of a book's files is the primary one. The policy —
// presign vs stream vs local, and why one selector must not mean two
// delivery policies — lives on the delivery seam (book_delivery.go).
func (h *LibraryHandle) FileSource(ctx context.Context, location string) (BookSource, error) {
	src, err := h.delivery().fileSource(ctx, location)
	if err != nil {
		return BookSource{}, err
	}
	return h.sandboxedLocal(ctx, src)
}

// sandboxedLocal gates a "local" delivery answer through the Book file
// sandbox; the other kinds name a Storage key, not a filesystem path,
// and pass through.
func (h *LibraryHandle) sandboxedLocal(ctx context.Context, src BookSource) (BookSource, error) {
	if src.Kind != BookDeliveryLocal {
		return src, nil
	}
	abs, err := h.sandbox(ctx, src.Path)
	if err != nil {
		return BookSource{}, err
	}
	src.Path = abs
	return src, nil
}

// BookSource describes how a book file should be delivered.
//
//   - Kind=="local"   → stream Path through the app server (filesystem path).
//   - Kind=="presign" → 302 redirect to URL, valid for TTL.
//   - Kind=="stream"  → open Key on Storage and pipe through the app.
type BookSource struct {
	Kind    string
	Path    string
	URL     string
	TTL     time.Duration
	Storage storage.Storage
	Key     string
}

// Presigner is the storage tier's extension interface, re-exported for
// the callers that historically found it here. Declared in storage
// since #345, beside the adapter that satisfies it, with a compile-time
// assertion — drift used to be silent, because a failed type assertion
// fell through to streaming and read as a performance regression.
type Presigner = storage.Presigner

// LibraryStoreDeps groups everything LibraryStore needs to build a
// LibraryHandle. PresignTTL and PresignFallback feed BookSource; pass
// zero values to disable presign (handle will always pick local).
// Libs and Files are the narrow interfaces the store actually reads —
// the Postgres repos in production, servicetest fakes in tests. Hand
// them concrete values through a nil check where the concrete type is a
// pointer: a typed nil stored in an interface field is a non-nil
// interface, and the absence guards below would silently stop working.
type LibraryStoreDeps struct {
	Libs      LibraryByIDReader
	Resolver  storage.Resolver
	NewPlacer PlacerBuilder
	Files     BookFileLister
	// Renditions says where a book's Markdown rendition is, the one file
	// of a book that has no files row (ADR-0033 §4). Optional: when nil,
	// no book has one.
	Renditions renditionReader
	// Folders says whether a book's folder is its own, before the sidecar
	// in it is deleted. Optional: when nil, every folder is.
	Folders FolderSharer
	// Orphans defers byte deletion on backend-backed libraries. Optional:
	// when nil, DeleteBookBytes degrades to leaving the bytes for a human
	// rather than deleting something a presigned URL may still be serving.
	Orphans         PendingOrphansEnqueuer
	PresignTTL      time.Duration
	PresignFallback string
	// BookDropPath and Libraries are the Book file sandbox's roots
	// (BookFileRoots), which every handle applies to the filesystem
	// paths it opens or hands out. Both optional; with neither, the
	// sandbox admits nothing.
	BookDropPath string
	Libraries    LibraryLister
}

// NewLibraryStore builds the default LibraryStore — stateless,
// fresh-lookup-per-call.
func NewLibraryStore(deps LibraryStoreDeps) LibraryStore {
	return &defaultLibraryStore{deps: deps}
}

type defaultLibraryStore struct {
	deps LibraryStoreDeps
}

func (s *defaultLibraryStore) For(ctx context.Context, libraryID string) (*LibraryHandle, error) {
	if s.deps.Libs == nil {
		return nil, errors.New("library store: no library repo")
	}
	lib, err := s.deps.Libs.GetByID(ctx, libraryID)
	if err != nil {
		return nil, fmt.Errorf("library store: lookup: %w", err)
	}

	var store storage.Storage
	if s.deps.Resolver != nil {
		backendID := ""
		if lib.BackendID != nil {
			backendID = *lib.BackendID
		}
		// Resolve failure is non-fatal: caller checks Storage for nil
		// before reaching for bytes. Library-only callers (e.g. just
		// reading the row) still get a usable handle.
		if st, rerr := s.deps.Resolver.Resolve(backendID); rerr == nil {
			store = st
		}
	}

	var placer Placer
	var placerErr error
	if s.deps.NewPlacer != nil {
		// Placer build failure is non-fatal at handle construction —
		// metadata-only callers still get a usable handle. The error is
		// captured so write-path callers (Approve) surface the real
		// reason instead of "no placer".
		if p, perr := s.deps.NewPlacer(lib); perr == nil {
			placer = p
		} else {
			placerErr = perr
		}
	} else {
		placerErr = errors.New("no placer builder configured")
	}

	// Assign through a nil check: a nil *repo.FileRepo stored in the
	// interface field would be a non-nil interface, and every
	// h.files == nil guard below would silently stop working.
	var files bookFileLister
	if s.deps.Files != nil {
		files = s.deps.Files
	}

	// Through a nil check for the same reason as files: a nil
	// *repo.LibraryRepo in the interface is a non-nil interface.
	var libs LibraryLister
	if s.deps.Libraries != nil {
		libs = s.deps.Libraries
	}
	bookDrop := s.deps.BookDropPath

	return &LibraryHandle{
		Library:         lib,
		Storage:         store,
		Placer:          placer,
		PlacerErr:       placerErr,
		files:           files,
		renditions:      s.deps.Renditions,
		folders:         s.deps.Folders,
		orphans:         s.deps.Orphans,
		presignTTL:      s.deps.PresignTTL,
		presignFallback: s.deps.PresignFallback,
		sandboxRoots: func(ctx context.Context) []string {
			return BookFileRoots(ctx, bookDrop, libs)
		},
	}, nil
}

// primaryFile finds the canonical files row for a book — the row whose
// format matches books.format. Falls back to the first row when no
// format match exists; returns an error when there are no rows yet
// (pre-files-backfill installs).
func primaryFile(ctx context.Context, files bookFileLister, book model.Book) (model.File, error) {
	f, found, err := lookUpPrimaryFile(ctx, files, book)
	if err != nil {
		return model.File{}, err
	}
	if !found {
		return model.File{}, fmt.Errorf("no files row for book %s", book.ID)
	}
	return f, nil
}

// lookUpPrimaryFile reads a book's rows and picks the primary one. One
// copy, because the two callers differ only in what they make of "the
// book has no files row" — an error for primaryFile, a state for
// PrimaryFile.
func lookUpPrimaryFile(
	ctx context.Context, files bookFileLister, book model.Book,
) (model.File, bool, error) {
	list, err := files.ListByBook(ctx, book.ID)
	if err != nil {
		return model.File{}, false, err
	}
	f, found := primaryOf(list, book)
	return f, found, nil
}

// primaryOf is the choice itself: the row whose format matches the book,
// else whatever row there is. repo.FileRepo.Move makes the same choice in
// SQL, to keep books.folder_path on it.
func primaryOf(files []model.File, book model.Book) (model.File, bool) {
	for _, f := range files {
		if f.Format == book.Format {
			return f, true
		}
	}
	if len(files) > 0 {
		return files[0], true
	}
	return model.File{}, false
}
