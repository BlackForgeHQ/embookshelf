// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/blackforge/embookshelf/internal/config"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
)

// LibraryKind selects the storage flavour for a new library.
type LibraryKind string

const (
	LibraryKindLocal LibraryKind = "local"
	LibraryKindS3    LibraryKind = "s3"
)

// ErrS3NotConfigured is returned when the caller requests kind=s3 but
// EMBOOKSHELF_S3_BUCKET is not set in the environment.
var ErrS3NotConfigured = errors.New("s3 libraries require EMBOOKSHELF_S3_BUCKET to be set")

// ErrDataPathNotConfigured is returned when the caller requests
// kind=local but no data root is configured. It is config's own error
// under this package's name, not a second one for the same fact: the
// handler that maps this to a 4xx and the config type that decides what
// "not configured" means must not be able to drift apart.
var ErrDataPathNotConfigured = config.ErrDataRootUnset

// CoverDeleter is the slice of *coverstore.Store book deletion needs:
// drop the cover art belonging to a book id. Narrow so the deletion
// sequence is testable without a cover directory on disk.
type CoverDeleter interface {
	DeleteBook(id string) error
}

// LibraryServiceDeps groups the optional deps the service needs beyond its
// repo. Used to keep the constructor stable across callers.
type LibraryServiceDeps struct {
	Backends *repo.StorageBackendRepo
	SharedS3 config.SharedS3Config
	// DataPath is the root under which managed local-library folders
	// live. Per ADR 0002, kind=local libraries derive their filesystem
	// path as `${DataPath}/libraries/{slug}/` — which the root itself
	// derives, via Library. Required for local library creation; an
	// unset root returns ErrDataPathNotConfigured.
	DataPath config.DataRoot
	// LibStore resolves a book's Library into the LibraryHandle that
	// knows where its bytes live. Nil degrades DeleteBook to a row-only
	// delete — the catalog is still correct, the bytes are left for a
	// human, and the returned error says so — and refuses a purge.
	LibStore LibraryStore
	// Covers removes a deleted book's cover art. Nil skips the step.
	Covers CoverDeleter
}

// LibraryService is the Library lifecycle module: create a Library and
// its storage (ADR-0002's managed local folder, or a Backend row and its
// prefix), delete one and optionally purge what it held, and the two
// book-scoped operations that are more than a query — the metadata write
// pipeline and book deletion, each of which owns a sequence no caller
// should have to reassemble.
//
// It is deliberately not a front door to the book catalog. Reading books
// is the book repo's job and callers hold it directly; a delegating
// method here would only be a second seam in front of the first, wide
// enough to look like the interface but with nothing behind it.
type LibraryService struct {
	repo   *repo.LibraryRepo
	books  *repo.BookRepo
	deps   LibraryServiceDeps
	writer *MetadataWriter
}

// NewLibraryService builds the service. The MetadataWriter is a
// positional argument, not an optional setter: an edit that reaches the
// books row and nothing else is a half-written edit, so there is no
// configuration in which this service should be constructed without the
// ADR-0001 pipeline behind it. It used to be installed post-construction
// by WithMetadataWriter, which only the composition root ever called —
// every test therefore drove a direct-repo fallback that never ran in
// production.
func NewLibraryService(
	r *repo.LibraryRepo,
	b *repo.BookRepo,
	deps LibraryServiceDeps,
	w *MetadataWriter,
) *LibraryService {
	return &LibraryService{repo: r, books: b, deps: deps, writer: w}
}

func (s *LibraryService) List(ctx context.Context) ([]model.Library, error) {
	return s.repo.List(ctx)
}

// Create inserts a new library. Kind selects the storage flavour:
//
//   - local (or ""): the service derives path = ${DataPath}/libraries/{slug}/
//     and mkdirs it. No backend row is created; backend_id stays NULL and
//     the loader falls back to the LocalFS-at-/ default. Returns
//     ErrDataPathNotConfigured when DataPath is empty.
//   - s3: the service derives prefix = libraries/{slug}/, INSERTs a
//     storage_backends row from cfg.SharedS3, and points the library at
//     that backend.
func (s *LibraryService) Create(ctx context.Context, name string, kind LibraryKind) (model.Library, error) {
	name = strings.TrimSpace(name)
	slug := slugify(name)

	switch kind {
	case "", LibraryKindLocal:
		path, err := s.deps.DataPath.Library(slug)
		if err != nil {
			// ErrDataRootUnset, which is ErrDataPathNotConfigured.
			return model.Library{}, err
		}
		if err := os.MkdirAll(path, 0o755); err != nil {
			return model.Library{}, fmt.Errorf("create library directory: %w", err)
		}
		return s.repo.CreateLibrary(ctx, name, slug, path, nil)

	case LibraryKindS3:
		if !s.deps.SharedS3.Configured() {
			return model.Library{}, ErrS3NotConfigured
		}
		prefix := "libraries/" + slug + "/"
		cfg := map[string]any{
			"bucket":            s.deps.SharedS3.Bucket,
			"region":            s.deps.SharedS3.Region,
			"endpoint":          s.deps.SharedS3.Endpoint,
			"prefix":            prefix,
			"access_key_id":     s.deps.SharedS3.AccessKeyID,
			"secret_access_key": s.deps.SharedS3.SecretAccessKey,
			"force_path_style":  s.deps.SharedS3.ForcePathStyle,
		}
		backend, err := s.deps.Backends.Create(ctx, "s3", cfg)
		if err != nil {
			return model.Library{}, fmt.Errorf("create s3 backend row: %w", err)
		}
		lib, err := s.repo.CreateLibrary(ctx, name, slug, "", &backend.ID)
		if err != nil {
			// Best-effort cleanup of the orphaned backend row.
			_ = s.deps.Backends.Delete(ctx, backend.ID)
			return model.Library{}, err
		}
		return lib, nil

	default:
		return model.Library{}, fmt.Errorf("unknown library kind %q", kind)
	}
}

// TouchScan stamps the library row with scan-completion aggregates.
func (s *LibraryService) TouchScan(ctx context.Context, id string, fileCount, discovered int) error {
	return s.repo.TouchScan(ctx, id, fileCount, discovered)
}

// GetByID returns a single library by id.
func (s *LibraryService) GetByID(ctx context.Context, id string) (model.Library, error) {
	return s.repo.GetByID(ctx, id)
}

// DeleteLibrary removes a library and everything the catalog holds about it,
// and returns the ids of the books that went. With purge, the library's
// files go too.
//
// What there is to purge is settled before the row goes, because the row is
// what says so; a library whose files cannot be named is not deleted. Past
// that point a file that will not go is logged and left for an operator.
func (s *LibraryService) DeleteLibrary(ctx context.Context, id string, purge bool) ([]string, error) {
	removeFiles := func(context.Context) {}
	if purge {
		var err error
		if removeFiles, err = s.planPurge(ctx, id); err != nil {
			return nil, fmt.Errorf("library purge: %w", err)
		}
	}
	bookIDs, err := s.repo.DeleteLibrary(ctx, id)
	if err != nil {
		return nil, err
	}
	removeFiles(context.WithoutCancel(ctx))
	return bookIDs, nil
}

// planPurge answers which files are the library's own, and returns what
// deletes them.
//
// An object-store library owns the prefix its backend is rooted at, so it
// owns whatever is in there. A local one does not own its folder: a library
// older than ADR-0002 points at a path its admin chose, and the backend
// under it is rooted at "/". It owns the files its books have on record and
// the sidecars beside them; anything else is the user's, as it is when one
// book is deleted (ADR-0003 §12).
func (s *LibraryService) planPurge(ctx context.Context, id string) (func(context.Context), error) {
	if s.deps.LibStore == nil {
		return nil, errNoStorage
	}
	handle, err := s.deps.LibStore.For(ctx, id)
	if err != nil {
		return nil, err
	}
	if handle.Storage == nil {
		return nil, errNoStorage
	}

	var remove func(context.Context)
	if handle.IsObjectStore() {
		libs, err := s.repo.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, other := range libs {
			if other.ID != id && other.BackendID != nil && handle.Library.BackendID != nil &&
				*other.BackendID == *handle.Library.BackendID {
				return nil, fmt.Errorf("library %q keeps its files in the same place", other.Name)
			}
		}
		remove = handle.deletePrefix
	} else {
		locations, err := s.repo.FileLocations(ctx, id)
		if err != nil {
			return nil, err
		}
		remove = func(ctx context.Context) { handle.deleteOwned(ctx, locations) }
	}
	return func(ctx context.Context) {
		remove(ctx)
		if handle.Library.BackendID == nil || s.deps.Backends == nil {
			return
		}
		// Libraries migrated from the same path share one local backend row.
		err := s.deps.Backends.Delete(ctx, *handle.Library.BackendID)
		if err != nil && !errors.Is(err, repo.ErrStorageBackendInUse) {
			slog.Warn("library purge: delete backend row", "id", *handle.Library.BackendID, "err", err)
		}
	}, nil
}

// slugify collapses a human-readable name into a URL-safe slug:
// lowercase ASCII alphanumerics pass through, everything else (spaces,
// punctuation, non-ASCII) becomes a single '-'. Leading/trailing dashes are
// trimmed. Not perfect for non-Latin scripts — admins picking those names
// will see an empty slug and can retry with something portable.
func slugify(name string) string {
	lower := strings.ToLower(name)
	var b strings.Builder
	b.Grow(len(lower))
	dash := true
	for _, r := range lower {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// UpdateBookMetadata applies an edit to a book. A nil error means the whole plan
// landed: the books row, and the sidecar and in-file copies the trigger
// asked for. A *Degraded means the row landed and a copy did not, which
// is the user's business — see Degraded. The write pipeline's own facts
// (Outcome) have no caller on this path and are not passed on.
func (s *LibraryService) UpdateBookMetadata(ctx context.Context, bookID string, edit func(*model.Book)) error {
	_, err := s.writer.Write(ctx, bookID, edit, TriggerManualEdit)
	return err
}

// DeleteBook hard-deletes a book and everything that belonged to it.
//
// The row delete and the bytes go together through
// LibraryHandle.DeleteBookAndBytes, which owns the order they happen in:
// deleting the books row cascades its files rows, so the keys have to be
// snapshotted before the row goes and the bytes removed after it has.
// This method used to state that sequence itself, and being the one
// correct statement of it is what made it a rule rather than a type —
// the invariant is the handle's now, and nothing here can re-order it.
//
// The row is authoritative and the only step that fails the call: FKs on
// shelf_books, annotations, user_book_progress and reading_sessions
// cascade with it. Everything after it — the bytes and the cover art —
// is best-effort and comes back as a *Degraded
// instead. Failing the request over a stranded object would tell the
// user their delete did not happen when it did, and the row is already
// gone by then; leaving the byte loss unreported is the other half of
// the mistake, and returning it as an error is what stops a caller
// reading a stranded half-gigabyte of narration as a clean delete.
//
// Takes the Book rather than an id because the caller has already loaded
// it to authorize the request, and the library (hence which Storage)
// comes off the row.
func (s *LibraryService) DeleteBook(ctx context.Context, book model.Book) error {
	deg := newDegraded(degradeRemoved)
	deleteRow := func(ctx context.Context) error { return s.books.Delete(ctx, book.ID) }

	// A library we could not reach is a degraded cleanup, never a blocked
	// delete: resolving the handle is read-only, and a library whose
	// backend is briefly unreachable must not pin a book in the catalog.
	// The row still goes; the bytes wait for an operator.
	handle := s.bookHandle(ctx, book, deg)
	if handle == nil {
		if err := deleteRow(ctx); err != nil {
			return err
		}
	} else {
		bytesErr, err := handle.DeleteBookAndBytes(ctx, book, deleteRow)
		if err != nil {
			return err
		}
		if bytesErr != nil {
			deg.fail("book files", bytesErr)
		}
	}

	// Past this line the row is gone and nothing below can be retried by
	// re-issuing the request, which is why each step reports itself.
	if s.deps.Covers != nil {
		if err := s.deps.Covers.DeleteBook(book.ID); err != nil {
			deg.fail("cover art", err)
		}
	}
	return deg.orNil()
}

// bookHandle resolves the book's library, recording a failure as a
// degraded cleanup rather than a blocked delete.
//
// A nil handle means "this install could not tell us where the bytes
// live" — no LibraryStore wired, or a library whose backend would not
// resolve. The delete proceeds; the bytes wait for an operator.
func (s *LibraryService) bookHandle(ctx context.Context, book model.Book, deg *Degraded) *LibraryHandle {
	if s.deps.LibStore == nil {
		return nil
	}
	handle, err := s.deps.LibStore.For(ctx, book.LibraryID)
	if err != nil {
		deg.fail("book files", fmt.Errorf("library handle: %w", err))
		return nil
	}
	return handle
}
