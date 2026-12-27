// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/sidecar"
	"github.com/blackforge/embookshelf/internal/storage"
)

// FolderRenamer moves a Book's bytes so its location matches its
// metadata. It is its own module, not a step of the write pipeline: it
// owns the migrate-vs-rename dispatch, the collision probing, the
// persist, and the S3 rollback policy, and the pipeline only ever sees
// a RenameOutcome.
//
// It lived inside the pipeline as four methods on the writer, which
// kept a boolean and a string under a comment explaining that a false
// meant either "declined" or "broke" and the two could not be told
// apart at that seam. That is a module saying its return type is wrong,
// and it is why an edit that renamed nothing at all looked exactly like
// an edit whose rename failed (#211, #212).
//
// It moves bytes and reports which files rows moved; what the database
// makes of that is RenameFileStore.Move's, the one write of where a book
// lives. The two rename arms differ only in how the bytes go. Local: the
// adapter's move is one atomic rename(2), so a refused write is undone by
// renaming back. Backend (S3): the adapter copies and hands back the live
// sources, whose deletes are deferred to the sweeper in the same
// transaction (ADR-0005).
//
// On any failure the on-disk / backend state is left consistent with the
// pre-rename world; the DB metadata is already committed (the sidecar
// carries it on S3) and the caller can retry.

// RenameRollbackGrace is the grace window applied to half-rename
// new keys that need to be reaped after a phase-1 copy or DB-tx
// failure. Short by design: no client ever held a presigned URL for
// these keys (DB never referenced them), so there's nothing to wait
// for. ADR-0005 §3.4.
const RenameRollbackGrace = 5 * time.Minute

// RenameFileStore is the slice of *repo.FileRepo the renamer needs: read
// a Book's files rows, ask whether its folder is its own, and record that
// the files moved.
type RenameFileStore interface {
	ListByBook(ctx context.Context, bookID string) ([]model.File, error)
	FolderSharer
	Move(ctx context.Context, moved []repo.FileLocationUpdate, orphans []repo.PendingOrphanInsert) error
}

// FolderSharer says whether a folder holds files of a Book other than the
// one named. What the app does to a Book's folder, or to the one sidecar
// in it, it may do only when the answer is no.
type FolderSharer interface {
	FolderShared(ctx context.Context, libraryID, bookID, folder string) (bool, error)
}

// PendingOrphansEnqueuer is the slice of *repo.PendingOrphanRepo the
// renamer needs for ADR-0005: old keys after a successful S3 rename,
// half-rename garbage after a failed one.
type PendingOrphansEnqueuer interface {
	Insert(ctx context.Context, rows []repo.PendingOrphanInsert) error
}

// FolderRenamerDeps groups the renamer's own dependencies. Orphans is
// nil-tolerant: without an orphan queue the S3 arm fails closed and
// local renames are unaffected.
type FolderRenamerDeps struct {
	Files RenameFileStore
	// Orphans is the queue used by the S3 rename rollback path
	// (ADR-0005). Nil disables backend rename — a degraded renamer
	// behaves like the pre-ADR-0005 build.
	Orphans PendingOrphansEnqueuer
	// Grace is the eligible_at delta applied to the *old* keys enqueued
	// after a successful S3 rename. Defaults to 1h when zero. Operators
	// set this to ≥ 2 × PresignTTL.
	Grace time.Duration
}

type FolderRenamer struct {
	deps FolderRenamerDeps
}

func NewFolderRenamer(deps FolderRenamerDeps) *FolderRenamer {
	return &FolderRenamer{deps: deps}
}

// RenameOutcome is what a Relocate attempt did.
//
// Three answers, not two. Declined is the ordinary case — nothing to
// move, the target is already correct, a degraded deployment with no
// orphan queue — and it is not a failure. Err is a rename that broke:
// the bytes are where they were, the DB says what it said, and the book
// is still readable at its old path.
type RenameOutcome struct {
	// Done reports that the bytes moved and the DB agrees.
	Done bool
	// Folder is where the book ended up. Set only when Done, and it can
	// differ from the folder that was asked for: a collision with
	// another Book sharing Author+Title gets a numbered suffix.
	Folder string
	// Declined says why nothing was attempted, for a log line that is
	// not a warning. Empty when something was attempted.
	Declined string
	// Err is a rename that broke partway. Nil when nothing broke.
	Err error
}

// renameDone reports a completed rename and where it landed.
func renameDone(folder string) RenameOutcome {
	return RenameOutcome{Done: true, Folder: folder}
}

// renameDeclined reports that nothing was attempted, and why.
func renameDeclined(why string) RenameOutcome {
	return RenameOutcome{Declined: why}
}

// renameBroke reports a rename that started and failed. The specific
// cause is already logged where it happened; this carries it to the
// caller so a decline and a break are not the same answer.
func renameBroke(err error) RenameOutcome {
	return RenameOutcome{Err: err}
}

// Relocate is the module's one entry point: it moves the Book to
// newFolder. Where the Book is now is not the caller's to say — its
// primary files row decides — and neither is the dispatch. A Book whose
// file sits loose at the library root has never had a folder, and gets
// the lazy migration of ADR-0003 §5; a foldered one gets the rename arm
// its backend calls for.
func (r *FolderRenamer) Relocate(
	ctx context.Context,
	b model.Book,
	handle *LibraryHandle,
	newFolder string,
) RenameOutcome {
	if handle == nil || handle.Storage == nil {
		return renameDeclined("library has no storage")
	}
	files, err := r.deps.Files.ListByBook(ctx, b.ID)
	if err != nil {
		slog.Warn("folder renamer: list files", "book_id", b.ID, "err", err)
		return renameBroke(err)
	}
	primary, placed := primaryOf(files, b)
	if !placed {
		return renameDeclined("book has no files row, so there is nothing to move")
	}

	// The root deliberately reads Library.Path, not localRoot()'s
	// Root-then-Path preference. The two columns disagree and ADR-0030
	// files that as its own problem; switching which one the rename
	// reads under cover of this refactor would move books for reasons
	// nobody asked for. libRoot holds whichever root it is given — it
	// does not settle that question.
	location, root := primary.Location, backendRoot()
	if !handle.IsObjectStore() {
		root = newLibRoot(handle.Library.Path)
		if root.empty() {
			return renameDeclined("library has no root configured")
		}
		// A legacy row holds an absolute location (ADR-0030). It is
		// inside this library or it is not this library's to move.
		if filepath.IsAbs(location) {
			if location, err = root.rel(location); err != nil {
				slog.Warn("folder renamer: locate book", "book_id", b.ID, "err", err)
				return renameBroke(err)
			}
		}
	}

	oldFolder := folderOf(location)
	if oldFolder == "" {
		if handle.IsObjectStore() {
			// S3 BackendPlacer has always written {Author}/{Title}
			// prefixes (ADR-0003 §7), so a key with no folder is a
			// pre-storage_v2 row or data corruption rather than a
			// flat-layout book.
			return renameDeclined("object-store book has no flat layout to migrate")
		}
		return r.migrateToFolderLayout(ctx, b, root, files, newFolder)
	}

	// Both arms move the folder whole, so it has to be this Book's alone.
	// The app only ever places a Book in a folder of its own, but a file
	// moved by hand can be in an author's folder or beside another Book.
	if strings.HasPrefix(newFolder, oldFolder+"/") {
		return renameDeclined("the book's folder holds the one it would move to")
	}
	shared, err := r.deps.Files.FolderShared(ctx, b.LibraryID, b.ID, oldFolder)
	if err != nil {
		slog.Warn("folder renamer: look for other books in the folder", "book_id", b.ID, "err", err)
		return renameBroke(err)
	}
	if shared {
		return renameDeclined("the book's folder holds another book's files")
	}
	if handle.IsObjectStore() {
		return r.renameBackend(ctx, b, handle, files, oldFolder, newFolder)
	}
	return r.renameLocal(ctx, b, handle, root, files, oldFolder, newFolder)
}

// renameLocal is the local-fs arm. The Book owns a folder and it moves
// whole, through Storage.MovePrefix — one atomic rename(2) inside the
// local adapter, carrying the sidecar and any companion files for free.
func (r *FolderRenamer) renameLocal(
	ctx context.Context,
	b model.Book,
	handle *LibraryHandle,
	root libRoot,
	files []model.File,
	oldFolder, newFolder string,
) RenameOutcome {
	// Build a unique destination dir if the target already exists —
	// a collision with another Book that happens to share Author+Title.
	// Collision probing is policy and stays here; only the move itself
	// is the adapter's. The source folder is excepted so a no-op rename
	// does not bump itself to " (2)".
	oldAbs := root.abs(oldFolder)
	finalAbs, finalFolder, err := root.freeDir(newFolder, oldAbs)
	if err != nil {
		// Nothing has moved yet. The old code trimmed the prefix by hand
		// and, when it did not match, persisted the absolute path as
		// books.folder_path (#323).
		slog.Warn("folder renamer: resolve target folder",
			"book_id", b.ID, "folder", newFolder, "err", err)
		return renameBroke(err)
	}

	// Through the adapter, not os.Rename: a local library's LocalFS is
	// rooted at "/" (ADR-0030 §1), so these absolute paths are exactly
	// the keys it answers to.
	if err := handle.Storage.MovePrefix(ctx, oldAbs, finalAbs); err != nil {
		slog.Warn("folder renamer: move",
			"book_id", b.ID, "from", oldAbs, "to", finalAbs, "err", err)
		return renameBroke(err)
	}

	moved := movedWithFolder(files, oldFolder, finalFolder, root)
	if err := r.deps.Files.Move(ctx, moved, nil); err != nil {
		slog.Warn("folder renamer: record move",
			"book_id", b.ID, "folder", finalFolder, "err", err)
		// The rows still name the old folder, so the files go back to it.
		// Outside the request: a client that hung up is one way to get here.
		if back := handle.Storage.MovePrefix(context.WithoutCancel(ctx), finalAbs, oldAbs); back != nil {
			slog.Error("folder renamer: move back; the next library scan finds the files by hash",
				"book_id", b.ID, "from", finalAbs, "to", oldAbs, "err", back)
		}
		return renameBroke(err)
	}
	return renameDone(finalFolder)
}

// movedWithFolder is the files rows a folder move carried, at their new
// locations. A row outside the old folder did not move and is left out.
// root is the library's, for the legacy rows that hold an absolute
// location; an object store has none.
func movedWithFolder(files []model.File, oldFolder, newFolder string, root libRoot) []repo.FileLocationUpdate {
	out := make([]repo.FileLocationUpdate, 0, len(files))
	for _, f := range files {
		location := f.Location
		if !root.empty() {
			location = strings.TrimPrefix(location, root.dir+"/")
		}
		if rest, ok := strings.CutPrefix(location, oldFolder+"/"); ok {
			out = append(out, repo.FileLocationUpdate{FileID: f.ID, Location: newFolder + "/" + rest})
		}
	}
	return out
}

// folderOf is the library-relative folder a location is in, or "" when
// the file sits loose at the library root.
func folderOf(location string) string {
	if folder := path.Dir(location); folder != "." {
		return folder
	}
	return ""
}

// renameBackend is the S3 (any non-local Storage) arm, per ADR-0005.
// Pipeline:
//
//  1. Resolve a non-colliding new prefix via backendRoot().freeDirBackend.
//  2. Storage.MovePrefix the old folder onto it. The adapter owns the
//     list, the per-key copy and its retry budget; it hands back the
//     destinations it wrote and the sources it left alive.
//  3. On failure, schedule MoveResult.Written with RenameRollbackGrace
//     and bail.
//  4. RenameFileStore.Move: one transaction for the files rows, what
//     follows from them, and the pending_orphans (MoveResult.Reclaim,
//     Grace).
//
// Inline phase-2 deletes do not happen here — the sweeper drains
// pending_orphans after the grace window. This keeps already-issued
// presigned URLs valid for at least 2× PresignTTL.
func (r *FolderRenamer) renameBackend(
	ctx context.Context,
	b model.Book,
	handle *LibraryHandle,
	files []model.File,
	oldFolder, newFolder string,
) RenameOutcome {
	if r.deps.Orphans == nil {
		// Without an orphan queue we cannot defer the source delete
		// safely. Fail closed — sidecar full-mirror still carries the
		// edit per ADR-0001's S3 fallback.
		return renameDeclined("no orphan queue; ADR-0005 rename is fail-closed")
	}

	// backendRoot: an object store has no filesystem root, and the
	// prefix it answers with is already the library-relative location
	// (ADR-0030 §1). No arithmetic, only the probe.
	finalFolder, err := backendRoot().freeDirBackend(ctx, handle.Storage, newFolder)
	if err != nil {
		slog.Warn("folder renamer: resolve backend prefix",
			"book_id", b.ID, "folder", newFolder, "err", err)
		return renameBroke(err)
	}
	oldPrefix := oldFolder + "/"
	newPrefix := finalFolder + "/"

	// The Written/Reclaim report crosses the PrefixMover extension, not
	// the shared interface (#345): only a copy-based backend has one to
	// give, and only this caller — the one holding a transaction — has a
	// use for it. A backend on this path that lacks the extension is a
	// wiring error, not a mode: the compensation below is the whole
	// point of the branch.
	mover, ok := handle.Storage.(storage.PrefixMover)
	if !ok {
		return renameDeclined("backend reports no move details; ADR-0005 rename is fail-closed")
	}
	moved, err := mover.MovePrefixDetailed(ctx, oldPrefix, newPrefix)
	if err != nil {
		slog.Warn("folder renamer: backend move prefix",
			"book_id", b.ID, "from", oldPrefix, "to", newPrefix, "err", err)
		// Written is populated even on error — a copy loop that broke
		// halfway still created objects, and this module owns the
		// decision to reclaim them.
		r.scheduleOrphans(ctx, handle.Library.ID, moved.Written, RenameRollbackGrace, b.ID)
		return renameBroke(err)
	}

	// Reclaim, not the source listing: the adapter says which sources
	// are still there. An atomic backend leaves none and enqueues none.
	orphans := buildOrphanInserts(handle.Library.ID, moved.Reclaim, r.grace(), b.ID)
	updates := movedWithFolder(files, oldFolder, finalFolder, backendRoot())
	if err := r.deps.Files.Move(ctx, updates, orphans); err != nil {
		slog.Warn("folder renamer: record backend move",
			"book_id", b.ID, "err", err)
		r.scheduleOrphans(ctx, handle.Library.ID, moved.Written, RenameRollbackGrace, b.ID)
		return renameBroke(err)
	}

	return renameDone(finalFolder)
}

// grace returns the configured grace duration for old keys after a
// successful rename. Defaults to 1h when unset, matching the ADR-0005
// fallback internal/app applies when building the renamer.
func (r *FolderRenamer) grace() time.Duration {
	if r.deps.Grace > 0 {
		return r.deps.Grace
	}
	return time.Hour
}

// scheduleOrphans is the rollback escape hatch: enqueue the supplied
// (presumably new-prefix) keys with RenameRollbackGrace so the
// sweeper deletes the half-rename garbage on its next pass. Best
// effort — failure to enqueue is logged but does not change the
// caller's error path.
func (r *FolderRenamer) scheduleOrphans(
	ctx context.Context,
	libraryID string,
	keys []string,
	grace time.Duration,
	bookID string,
) {
	if len(keys) == 0 || r.deps.Orphans == nil {
		return
	}
	rows := buildOrphanInserts(libraryID, keys, grace, bookID)
	if err := r.deps.Orphans.Insert(ctx, rows); err != nil {
		slog.Warn("folder renamer: schedule rollback orphans",
			"library_id", libraryID, "count", len(keys), "err", err)
	}
}

// buildOrphanInserts converts a slice of keys into the typed insert
// rows for the pending_orphans table. eligible_at is now+grace.
func buildOrphanInserts(libraryID string, keys []string, grace time.Duration, bookID string) []repo.PendingOrphanInsert {
	if len(keys) == 0 {
		return nil
	}
	now := time.Now().UTC()
	out := make([]repo.PendingOrphanInsert, 0, len(keys))
	bid := bookID
	for _, k := range keys {
		out = append(out, repo.PendingOrphanInsert{
			LibraryID:  libraryID,
			Key:        k,
			EligibleAt: now.Add(grace),
			Reason:     repo.ReasonOrphanRename,
			BookID:     &bid,
		})
	}
	return out
}

// migrateToFolderLayout gives a flat-layout Book its own folder — the
// lazy migration of ADR-0003 §5, not a rename: it builds the first
// folder a Book has ever had, out of files sitting loose at the library
// root beside other Books' files.
//
// Only this Book's files move. Sibling files at the library root belong
// to other flat-layout Books and must not be swept along, which is the
// whole reason this cannot be a prefix move.
func (r *FolderRenamer) migrateToFolderLayout(
	ctx context.Context,
	b model.Book,
	root libRoot,
	files []model.File,
	newFolder string,
) RenameOutcome {
	finalAbs, finalFolder, err := root.freeDir(newFolder)
	if err != nil {
		// Before this, an unusable newFolder probed from the library
		// root itself: it made a sibling of the root, moved the Book's
		// files into it, and wrote the absolute path to folder_path.
		slog.Warn("folder renamer: resolve migration folder",
			"book_id", b.ID, "folder", newFolder, "err", err)
		return renameBroke(err)
	}
	var moved []repo.FileLocationUpdate
	for _, f := range files {
		name := strings.TrimPrefix(f.Location, root.dir+"/")
		if strings.Contains(name, "/") {
			// Already in a folder: a narration or a rendition made before
			// the Book had one of its own. It stays where its row says.
			continue
		}
		if err := moveFile(root.abs(name), filepath.Join(finalAbs, name)); err != nil {
			slog.Warn("folder renamer: move flat file",
				"book_id", b.ID, "file", name, "to", finalAbs, "err", err)
			return renameBroke(err)
		}
		moved = append(moved, repo.FileLocationUpdate{FileID: f.ID, Location: finalFolder + "/" + name})
	}
	if err := r.deps.Files.Move(ctx, moved, nil); err != nil {
		// The files moved and the rows still say otherwise. The next
		// library scan finds them in their new folder by hash.
		slog.Warn("folder renamer: record migration",
			"book_id", b.ID, "folder", finalFolder, "err", err)
		return renameBroke(err)
	}
	// The sidecar was paired with the file at the root. In a folder of the
	// book's own it is the folder's (LibraryHandle.sidecarFor).
	if primary, placed := primaryOf(files, b); placed {
		paired := sidecar.LegacyKeyFor(filepath.Join(root.dir, strings.TrimPrefix(primary.Location, root.dir+"/")))
		if _, err := os.Stat(paired); err == nil {
			if err := moveFile(paired, sidecar.KeyFor(finalAbs+"/")); err != nil {
				slog.Warn("folder renamer: move sidecar", "book_id", b.ID, "file", paired, "err", err)
			}
		}
	}
	return renameDone(finalFolder)
}
