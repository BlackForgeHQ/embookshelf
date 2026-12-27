// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/blackforge/embookshelf/internal/coverstore"
	"github.com/blackforge/embookshelf/internal/fileproc"
	"github.com/blackforge/embookshelf/internal/jobs"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/sse"
)

// BookDropService orchestrates the bookdrop ingest pipeline. It sits between
// handlers (which mutate state on user actions) and workers (which apply
// processor results). All state transitions go through here so SSE events,
// cover-file side effects, and the state machine stay in one place.
type BookDropService struct {
	bdrop  *repo.BookDropRepo
	libs   *repo.LibraryRepo
	books  *repo.BookRepo
	covers *coverstore.Store
	hub    *sse.Hub
	// libStore is the deep seam Approve uses for everything library-aware:
	// fetching the Library row, building the Placer, opening Sources for
	// audio re-extract. nil disables Approve (it cannot place without it).
	libStore LibraryStore
	// enq is the worker-pool handoff shared by Intake/Accept's ingest
	// dispatch and Approve's Auto-enrich dispatch. One enqueuer backs
	// both, because both just need to name the job and hand it off.
	enq jobs.Enqueuer

	// bookdropPath is the staging directory the watcher polls and Wipe
	// targets. Empty disables Wipe (no path configured = nothing to wipe).
	bookdropPath string

	// wipeMu serialises Wipe against the intake paths so an upload or a
	// watcher tick fired mid-wipe can't insert a row pointing at bytes
	// about to vanish. Wipe takes the write-lock; Intake and Accept take
	// the read-lock for the whole write-and-insert sequence.
	wipeMu sync.RWMutex

	// intake overrides the insert seam used by Intake and Accept. nil
	// means "use bdrop"; tests set it to a fake so the intake sequence
	// runs against a temp dir with no database.
	intake bookdropInserter

	// undispatched holds the ids of items whose ingest job could not be
	// queued. The watcher finds their files again on its next tick, and
	// Intake uses this to tell an item that is owed a job from one that is
	// waiting for its turn. Redispatch covers a restart in between.
	undispatched sync.Map

	// enrichPolicy answers "is Auto-enrich enabled on this instance?" for
	// Approve. nil means no policy source, which reads as off.
	enrichPolicy autoEnrichPolicy
}

// autoEnrichPolicy is the slice of AppSettingsRepo the approve path
// reads — one flag, one method. Narrow so the decision is exercisable
// without the settings table.
type autoEnrichPolicy interface {
	GetBool(ctx context.Context, key string) (bool, error)
}

// WithAutoEnrichPolicy wires the setting that decides whether Approve
// triggers Auto-enrich. It is the only optional half of that decision —
// the service always holds an enqueuer — so a nil policy reads as off.
func (s *BookDropService) WithAutoEnrichPolicy(p autoEnrichPolicy) *BookDropService {
	s.enrichPolicy = p
	return s
}

func NewBookDropService(
	bdrop *repo.BookDropRepo,
	libs *repo.LibraryRepo,
	books *repo.BookRepo,
	covers *coverstore.Store,
	hub *sse.Hub,
	enq jobs.Enqueuer,
) *BookDropService {
	return &BookDropService{
		bdrop:  bdrop,
		libs:   libs,
		books:  books,
		covers: covers,
		hub:    hub,
		enq:    enq,
	}
}

// WithLibraryStore wires the LibraryStore used by Approve. main.go
// builds the default (NewLibraryStore); tests can inject a fake to
// capture placement decisions and audio re-extract without touching
// disk, the resolver, or a backend.
func (s *BookDropService) WithLibraryStore(ls LibraryStore) *BookDropService {
	s.libStore = ls
	return s
}

// WithBookDropPath wires the staging directory used by Wipe. main.go
// passes cfg.BookDropPath at boot.
func (s *BookDropService) WithBookDropPath(path string) *BookDropService {
	s.bookdropPath = path
	return s
}

func (s *BookDropService) List(ctx context.Context) ([]model.BookDropItem, error) {
	return s.bdrop.List(ctx)
}

func (s *BookDropService) Get(ctx context.Context, id string) (model.BookDropItem, error) {
	return s.bdrop.GetByID(ctx, id)
}

// BeginProcessing marks the item as being read and reports whether it is
// this worker's to read. false means somebody already concluded it, and
// the job has nothing left to do.
func (s *BookDropService) BeginProcessing(ctx context.Context, id string) (bool, error) {
	return s.move(ctx, id, model.BookDropBegin, 10, "")
}

// move makes one transition and broadcasts it if the item moved.
func (s *BookDropService) move(ctx context.Context, id string, t model.BookDropTransition, progress int, errorMsg string) (bool, error) {
	moved, err := s.bdrop.Transition(ctx, id, t, progress, errorMsg)
	if moved {
		s.broadcast(id)
	}
	return moved, err
}

// RecordExtraction stores what the worker read from the file and hands
// the item over for review. Cover write failures are logged but non-fatal
// — we still record the metadata and let the queue UI fall back to
// no-thumbnail.
//
// An item somebody concluded while it was being read stays as they left
// it, and the cover saved for it a moment ago goes again.
func (s *BookDropService) RecordExtraction(ctx context.Context, id string, meta fileproc.Metadata) error {
	item := model.BookDropItem{
		ID:               id,
		EditableMetadata: meta.EditableMetadata,
		HasCover:         len(meta.CoverBytes) > 0,
		CoverMime:        meta.CoverMime,
		DurationSeconds:  meta.DurationSeconds,
		Narrator:         meta.Narrator,
	}
	if item.HasCover && s.covers != nil {
		if err := s.covers.SaveBookDrop(id, meta.CoverBytes); err != nil {
			slog.Warn("save bookdrop cover", "id", id, "err", err)
			item.HasCover = false
		}
	}
	if !item.HasCover {
		item.CoverMime = ""
	}

	moved, err := s.bdrop.MarkReady(ctx, item)
	if err != nil {
		return err
	}
	if moved {
		s.broadcast(id)
		return nil
	}
	if now, err := s.bdrop.GetByID(ctx, id); err == nil && now.State.IsTerminal() {
		s.deleteStagedCover(id)
	}
	return nil
}

// PutPreapprovalCover writes raw cover bytes for a BookDrop item that
// doesn't yet carry a cover. Used by the BookDrop preview UI to push
// a client-rendered PDF page-1 raster (see ADR-0015). Caller must
// ensure item.HasCover is false; this method does not re-check.
func (s *BookDropService) PutPreapprovalCover(ctx context.Context, id string, raw []byte, mime string) error {
	if s.covers == nil {
		return errors.New("cover store not configured")
	}
	if err := s.covers.SaveBookDrop(id, raw); err != nil {
		return fmt.Errorf("save cover bytes: %w", err)
	}
	if err := s.bdrop.SetCoverPresence(ctx, id, true, mime); err != nil {
		return fmt.Errorf("mark has_cover: %w", err)
	}
	s.broadcast(id)
	return nil
}

// SetContentHash persists the sha256 computed by the ingest worker.
// Plan B Task 9 / 11.
func (s *BookDropService) SetContentHash(ctx context.Context, id string, hash []byte) error {
	return s.bdrop.SetContentHash(ctx, id, hash)
}

// Fail records why the file could not be read. An item somebody concluded
// in the meantime keeps their conclusion.
func (s *BookDropService) Fail(ctx context.Context, id string, err error) error {
	msg := err.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	_, e := s.move(ctx, id, model.BookDropFail, 0, msg)
	return e
}

// ErrBookDropNotReviewable is returned when an item is no longer in a state
// the request can act on: already imported or rejected, still being read,
// or being approved by somebody else.
var ErrBookDropNotReviewable = errors.New("bookdrop item is not up for review")

// Approve creates a books row from the extracted metadata and flips the item
// into 'imported'. If the bookdrop item has a cover on disk, promote it into
// the book namespace before returning.
//
// The item is claimed before its file is touched, so of two approvals one
// imports and the other gets ErrBookDropNotReviewable. If the import fails the
// item goes back to how it was found, for another try.
func (s *BookDropService) Approve(ctx context.Context, id, libraryID string) (model.Book, error) {
	item, err := s.bdrop.GetByID(ctx, id)
	if err != nil {
		return model.Book{}, err
	}
	// Asked of the row just read, and not only by the claim below: an item
	// that became ready in between was read here without its metadata.
	if !model.BookDropClaim.Admits(item.State) {
		return model.Book{}, fmt.Errorf("approve: %w (state %q)", ErrBookDropNotReviewable, item.State)
	}

	if libraryID == "" {
		libs, err := s.libs.List(ctx)
		if err != nil {
			return model.Book{}, err
		}
		if len(libs) == 0 {
			return model.Book{}, fmt.Errorf("no library configured — create one before approving imports")
		}
		libraryID = libs[0].ID
	}

	// Library access goes through LibraryStore. Approve never branches
	// on local-vs-S3 itself; the LibraryHandle's Placer is whichever
	// adapter was wired at construction (LocalPlacer or BackendPlacer).
	if s.libStore == nil {
		return model.Book{}, errors.New("approve: library store not configured")
	}
	handle, hErr := s.libStore.For(ctx, libraryID)
	if hErr != nil {
		return model.Book{}, fmt.Errorf("approve: library lookup: %w", hErr)
	}
	if handle.Placer == nil {
		if handle.PlacerErr != nil {
			return model.Book{}, fmt.Errorf("approve: no placer for library %s: %w", libraryID, handle.PlacerErr)
		}
		return model.Book{}, fmt.Errorf("approve: no placer for library %s", libraryID)
	}

	claimed, err := s.move(ctx, id, model.BookDropClaim, item.Progress, item.ErrorMsg)
	if err != nil {
		return model.Book{}, err
	}
	if !claimed {
		return model.Book{}, fmt.Errorf("approve: %w", ErrBookDropNotReviewable)
	}
	book, err := s.importClaimed(ctx, item, handle)
	if err != nil {
		release := model.BookDropTransition{To: item.State, From: []model.BookDropState{model.BookDropProcessing}}
		// The caller hanging up is one way to get here, and the item must
		// still be let go.
		if _, rErr := s.move(context.WithoutCancel(ctx), id, release, item.Progress, item.ErrorMsg); rErr != nil {
			slog.Error("approve: release item", "id", id, "err", rErr)
		}
		return book, err
	}
	s.requestAutoEnrich(context.WithoutCancel(ctx), book.ID)
	return book, nil
}

// importClaimed puts the item's file into the library and creates the book
// around it. The caller holds the item (BookDropClaim).
//
// An error means there is no book, and the staged file is still there for
// another try. It goes only once the book has its bytes, and from then on
// nothing fails the import: an item handed back beside a book that exists
// would be approved into a second one.
func (s *BookDropService) importClaimed(ctx context.Context, item model.BookDropItem, handle *LibraryHandle) (model.Book, error) {
	book := bookFromStaged(item)
	book.LibraryID = handle.Library.ID

	res, perr := handle.Placer.Place(ctx, PlaceSource{
		Path:   item.Path,
		Format: item.Format,
		Author: book.Author,
		Title:  book.Title,
	})
	if perr != nil {
		return model.Book{}, fmt.Errorf("approve: place: %w", perr)
	}
	book.Path = res.Location
	if res.FolderPath != "" {
		fp := res.FolderPath
		book.FolderPath = &fp
	}
	if res.Location == "" {
		return model.Book{}, errors.New("approve: placer returned no location")
	}

	// The book and the files row that places its bytes commit together.
	// A book without one cannot be opened — nothing reads books.path for
	// bytes — so a files row that cannot be written fails the approve,
	// a location another book already holds included.
	//
	// The caller hanging up no longer matters here: a statement cut off
	// mid-commit would leave no way to tell whether there is a book.
	ctx = context.WithoutCancel(ctx)
	created, err := s.books.CreatePlaced(ctx, book, model.File{
		Location:    res.Location,
		Size:        res.Size,
		Mtime:       res.Mtime,
		ContentHash: item.ContentHash,
	})
	if err != nil {
		// An upload can land on a key that another approval took meanwhile,
		// and then the object is the other book's too.
		if handle.IsObjectStore() && errors.Is(err, repo.ErrFileLocationTaken) {
			slog.Warn("approve: left the upload where another file is on record", "id", item.ID, "location", res.Location)
		} else if uErr := handle.unplace(ctx, res.Location); uErr != nil {
			slog.Warn("approve: take back the placed file", "id", item.ID, "location", res.Location, "err", uErr)
		}
		return model.Book{}, fmt.Errorf("approve: create book: %w", err)
	}
	if err := os.Remove(item.Path); err != nil && !os.IsNotExist(err) {
		slog.Warn("approve: remove the staged file", "id", item.ID, "path", item.Path, "err", err)
	}

	if item.HasCover {
		s.promoteBookDropCover(ctx, item, created.ID)
	}

	// Audio metadata is captured at ingest now (bookdrop_items.duration_seconds,
	// .narrator, .chapters). Approve just copies the bookdrop fields onto the
	// books row — no Source open, no second processor pass. Failure is logged
	// but never fatal.
	if fileproc.IsAudioFormat(created.Format) {
		if item.DurationSeconds != nil || item.Narrator != "" || len(item.Chapters) > 0 {
			if err := s.books.UpdateAudio(ctx, created.ID,
				item.DurationSeconds, item.Narrator, item.Chapters,
			); err != nil {
				slog.Warn("update audio metadata", "book_id", created.ID, "err", err)
			} else {
				created.DurationSeconds = item.DurationSeconds
				created.Narrator = item.Narrator
				created.Chapters = item.Chapters
			}
		}
	}

	if _, err := s.bdrop.MarkImported(ctx, item.ID, created.ID); err != nil {
		slog.Error("approve: the book is in the library, but its item still reads as processing",
			"id", item.ID, "book_id", created.ID, "err", err)
	}
	s.broadcast(item.ID)
	return created, nil
}

// requestAutoEnrich asks the worker pool to gap-fill the new book's
// metadata from external providers, subject to the instance setting
// (ADR-0012).
//
// The decision lives inside Approve because it is part of what approving
// a book means, not part of what one caller happens to do afterwards.
// It used to sit in the HTTP handler, so the queue, the CLI and any bulk
// import silently got no enrichment at all and could not see the policy
// that governed it.
//
// Dispatch rather than call: Auto-enrich is a provider fan-out or an
// ISBN chain — seconds of upstream I/O — and running it here would hold
// the caller for the whole of it. Queued, it also survives a restart and
// retries a provider that was briefly down, neither of which an inline
// call could do.
//
// Every failure is logged and swallowed. The books row is committed by
// the time this runs; losing the gap-fill must not lose the import.
func (s *BookDropService) requestAutoEnrich(ctx context.Context, bookID string) {
	if s.enrichPolicy == nil {
		return
	}
	on, err := s.enrichPolicy.GetBool(ctx, repo.SettingMetadataAutoEnrich)
	if err != nil {
		// Degrade closed, as the provider fan-out does: enriching a book
		// whose owner may have opted out is worse than not enriching one.
		slog.Warn("auto-enrich policy read", "book", bookID, "err", err)
		return
	}
	if !on {
		return
	}
	if err := s.enq.Enqueue(ctx, jobs.BookDropAutoEnrichArgs{BookID: bookID}); err != nil {
		slog.Warn("dispatch auto-enrich", "book", bookID, "err", err)
	}
}

// promoteBookDropCover hashes the staged cover, moves it under the
// hash-keyed namespace, and writes the digest to books.cover_hash.
// Best-effort by contract: every failure is logged and swallowed so
// the import succeeds even when the cover side-effects don't. The
// boot-time covers backfill picks up books still missing a hash.
//
// Must be called only when item.HasCover is true and s.covers is wired.
// (Approve guards both before calling.)
func (s *BookDropService) promoteBookDropCover(ctx context.Context, item model.BookDropItem, bookID string) {
	if s.covers == nil {
		return
	}
	hash, err := s.covers.PromoteBookDrop(item.ID, item.CoverMime)
	if err != nil {
		slog.Warn("approve cover: promote", "bookdrop_id", item.ID, "book_id", bookID, "err", err)
		return
	}
	if err := s.books.SetCoverHash(ctx, bookID, hash); err != nil {
		slog.Warn("approve cover: set hash", "book_id", bookID, "err", err)
	}
}

// ClearProcessed drops every bookdrop row in a terminal state from the
// DB, then best-effort sweeps any pre-approval cover bytes still on disk
// (Reject already deletes them on the reject path, and Approve promotes
// them into the book namespace, so this is mostly a belt-and-suspenders
// cleanup for rows where one of those side effects failed).
//
// bookdrop.cleared is broadcast once after the batch — the queue UI
// refetches a single list, no need for per-row events.
//
// Note: the source files under BOOKDROP_PATH are NOT touched. An
// imported row's path is already referenced by a books row, and a
// rejected file that the user wants physically removed has to leave
// through the filesystem. The bookdrop watcher will re-discover any
// file that's still on disk with a deleted row on its next tick.
func (s *BookDropService) ClearProcessed(ctx context.Context) (int, error) {
	ids, err := s.bdrop.DeleteProcessed(ctx)
	if err != nil {
		return 0, err
	}
	if s.covers != nil {
		for _, id := range ids {
			if err := s.covers.DeleteBookDrop(id); err != nil {
				slog.Warn("clear processed cover", "id", id, "err", err)
			}
		}
	}
	if len(ids) > 0 && s.hub != nil {
		_ = s.hub.Publish(sse.BookDropCleared{})
	}
	return len(ids), nil
}

// BookDropFilesPreview is the staging-directory snapshot the wipe
// dialog renders before the user confirms.
type BookDropFilesPreview struct {
	// Count is the number of regular files under BOOKDROP_PATH that
	// would be deleted (i.e. excluding files referenced by 'processing'
	// rows).
	Count int `json:"count"`
	// Bytes is the total size in bytes of the files that would be deleted.
	Bytes int64 `json:"bytes"`
	// SkippedInFlight is the number of files left alone because a row
	// in 'processing' state currently references them.
	SkippedInFlight int `json:"skippedInFlight"`
}

// PreviewFiles walks BOOKDROP_PATH and returns the count + bytes that
// Wipe would remove, plus the count of in-flight files it would skip.
// The walk holds the wipe RLock so it stays consistent with the watcher.
func (s *BookDropService) PreviewFiles(ctx context.Context) (BookDropFilesPreview, error) {
	out := BookDropFilesPreview{}
	if s.bookdropPath == "" {
		return out, nil
	}
	skip, err := s.processingPathSet(ctx)
	if err != nil {
		return out, err
	}
	s.wipeMu.RLock()
	defer s.wipeMu.RUnlock()
	walkErr := filepath.WalkDir(s.bookdropPath, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			if errors.Is(werr, fs.ErrNotExist) {
				return nil
			}
			return werr
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if pathInSet(path, skip) {
			out.SkippedInFlight++
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		out.Count++
		out.Bytes += info.Size()
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, fs.ErrNotExist) {
		return out, walkErr
	}
	return out, nil
}

func pathInSet(path string, set map[string]struct{}) bool {
	if _, ok := set[path]; ok {
		return true
	}
	if abs, err := filepath.Abs(path); err == nil {
		if _, ok := set[abs]; ok {
			return true
		}
	}
	return false
}

// BookDropWipeResult reports what Wipe actually did.
type BookDropWipeResult struct {
	Deleted         int   `json:"deleted"`
	Freed           int64 `json:"freed"`
	SkippedInFlight int   `json:"skippedInFlight"`
	OrphanRows      int   `json:"orphanRows"`
}

// WipeFiles recursively removes every regular file under BOOKDROP_PATH,
// skipping any file whose path is referenced by a 'processing' bookdrop
// row. After the file sweep it drops every non-'processing' bookdrop row
// whose path no longer exists on disk and broadcasts bookdrop.cleared.
//
// Empty subdirectories left behind are removed too — the staging area is
// expected to be (mostly) flat. The root BOOKDROP_PATH itself is never
// removed.
//
// Wipe holds the write-lock for the duration so the watcher's enqueue
// path can't race a fresh 'processing' row against a delete.
func (s *BookDropService) WipeFiles(ctx context.Context) (BookDropWipeResult, error) {
	res := BookDropWipeResult{}
	if s.bookdropPath == "" {
		return res, errors.New("bookdrop path not configured")
	}

	s.wipeMu.Lock()
	defer s.wipeMu.Unlock()

	skip, err := s.processingPathSet(ctx)
	if err != nil {
		return res, err
	}

	root := s.bookdropPath

	// First pass: delete files. In-flight files (those referenced by a
	// 'processing' row) and unreadable files are left alone — the DB
	// sweep below relies on os.Stat to find genuine orphans, so the
	// survival decision is made implicitly by what's still on disk.
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			if errors.Is(werr, fs.ErrNotExist) {
				return nil
			}
			return werr
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if pathInSet(path, skip) {
			res.SkippedInFlight++
			return nil
		}
		info, ierr := d.Info()
		var size int64
		if ierr == nil {
			size = info.Size()
		}
		if rmErr := os.Remove(path); rmErr != nil {
			slog.Warn("wipe bookdrop file", "path", path, "err", rmErr)
			return nil
		}
		res.Deleted++
		res.Freed += size
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, fs.ErrNotExist) {
		return res, walkErr
	}

	// Second pass: remove now-empty subdirectories under root. Skip the
	// root itself. Walks bottom-up.
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil || !d.IsDir() || path == root {
			return nil
		}
		// os.Remove on a dir succeeds only if empty.
		if rmErr := os.Remove(path); rmErr != nil {
			// Best-effort — if it has surviving in-flight files inside,
			// it stays.
			_ = rmErr
		}
		return nil
	})

	// DB sweep: drop every non-'processing' row whose path no longer
	// exists on disk. Stat'ing each path is robust against path-format
	// mismatches between the watcher's relative paths and the wipe's
	// absolute walk results — survived membership alone wasn't enough.
	rows, lerr := s.bdrop.ListNonProcessing(ctx)
	if lerr != nil {
		return res, lerr
	}
	for _, row := range rows {
		if _, statErr := os.Stat(row.Path); statErr == nil {
			// File still there (e.g. surviving in-flight or unreadable
			// during walk) — leave the row alone.
			continue
		}
		if derr := s.bdrop.DeleteByID(ctx, row.ID); derr != nil {
			slog.Warn("wipe bookdrop row", "id", row.ID, "err", derr)
			continue
		}
		res.OrphanRows++
		if s.covers != nil {
			if err := s.covers.DeleteBookDrop(row.ID); err != nil {
				slog.Warn("wipe bookdrop cover", "id", row.ID, "err", err)
			}
		}
	}

	if s.hub != nil {
		_ = s.hub.Publish(sse.BookDropCleared{})
	}

	return res, nil
}

func (s *BookDropService) processingPathSet(ctx context.Context) (map[string]struct{}, error) {
	paths, err := s.bdrop.ProcessingPaths(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		// Normalise to absolute so set membership matches the absolute
		// paths returned by filepath.WalkDir.
		if abs, aerr := filepath.Abs(p); aerr == nil {
			out[abs] = struct{}{}
			continue
		}
		out[p] = struct{}{}
	}
	return out, nil
}

// Reject dismisses an item, one that is still being read included.
// Rejecting a rejected item is a no-op; an imported one is a book by now
// and answers ErrBookDropNotReviewable.
func (s *BookDropService) Reject(ctx context.Context, id string) error {
	moved, err := s.move(ctx, id, model.BookDropReject, 100, "")
	if err != nil {
		return err
	}
	if !moved {
		item, err := s.bdrop.GetByID(ctx, id)
		if err != nil {
			return err
		}
		if item.State != model.BookDropRejected {
			return fmt.Errorf("reject: %w", ErrBookDropNotReviewable)
		}
		return nil
	}
	// Clean up the pre-approval cover so a rejected file doesn't squat on disk.
	s.deleteStagedCover(id)
	return nil
}

func (s *BookDropService) deleteStagedCover(id string) {
	if s.covers == nil {
		return
	}
	if err := s.covers.DeleteBookDrop(id); err != nil {
		slog.Warn("delete bookdrop cover", "id", id, "err", err)
	}
}

// Redispatch queues every item a previous process left without a
// conclusion. Its job may still be in the queue as well: whichever runs
// second finds the item concluded and stops.
func (s *BookDropService) Redispatch(ctx context.Context) error {
	ids, err := s.bdrop.ListStranded(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		s.dispatch(ctx, id)
	}
	return nil
}

func (s *BookDropService) broadcast(id string) {
	if s.hub == nil {
		return
	}
	_ = s.hub.Publish(sse.BookDropUpdated{ID: id})
}

// bookFromStaged is the book an approved item becomes, before it has a
// library or a place in one. The filename stands in for a missing title
// here as well as at ingest, because an item that failed extraction never
// got that far and is approvable all the same.
func bookFromStaged(item model.BookDropItem) model.Book {
	book := model.Book{
		Format:    item.Format,
		Path:      item.Path,
		HasCover:  item.HasCover,
		CoverMime: item.CoverMime,
	}
	book.ApplyEditable(item.EditableMetadata)
	book.Title = cmp.Or(strings.TrimSpace(book.Title), StagedTitle(item.Path), "Untitled")
	return book
}
