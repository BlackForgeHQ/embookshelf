// SPDX-License-Identifier: AGPL-3.0-or-later

package task

import (
	"context"
	"errors"
	"log/slog"

	"github.com/blackforge/embookshelf/internal/jobs"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/scan"
	"github.com/blackforge/embookshelf/internal/service"
)

// LibraryScanDeps groups the services LibraryScan needs.
type LibraryScanDeps struct {
	Lib *service.LibraryService
	// LibStore turns a libraryID into a ready-to-use {Library, Storage}
	// view. Required — without it LibraryScan returns early.
	LibStore service.LibraryStore
	// Files is the storage_v2 file repo, which is what the worker hands
	// scan.Reconcile as its FileState. Required — nil → scan returns
	// early.
	Files *repo.FileRepo
}

// LibraryScan is the wiring around one library's drift scan (ADR-0018):
// resolve the library's handle, hand scan.Reconcile the walk and the
// files table, then touch the library's scan timestamp and log what
// happened. The policy — what a walk does to the files table, in which
// order, and the promise that it never creates a row — is
// scan.Reconcile's, where it can be tested without a database.
//
// What is decided here is which failures are worth a retry. An
// unconfigured local library and one that lists nothing, as an unmounted
// drive does, are states to report; nothing was written in either case.
//
// Per-file errors are logged and skipped. Returning an error asks the
// caller to retry the whole scan.
func LibraryScan(ctx context.Context, args jobs.LibraryScanArgs, deps LibraryScanDeps) error {
	if deps.LibStore == nil || deps.Files == nil {
		slog.Warn("library scan: not wired (missing LibStore or Files)",
			"library_id", args.LibraryID)
		return nil
	}
	handle, err := deps.LibStore.For(ctx, args.LibraryID)
	if err != nil {
		return err
	}
	lib := handle.Library
	if handle.Storage == nil {
		slog.Warn("library scan: no storage for library, skipping", "library_id", lib.ID)
		return nil
	}

	// The drift policy itself is scan.Reconcile's, over the four-method
	// view of the files table it needs. It snapshots the table, calls the
	// walk below, diffs, and acts; what comes back is counts, because by
	// then it has acted.
	rep, err := scan.Reconcile(ctx, scan.ReconcileInput{
		LibraryID: lib.ID,
		Walk:      handle.Walk,
		Store:     handle.Storage,
		Files:     deps.Files,
	})
	switch {
	case errors.Is(err, service.ErrNoWalkRoot):
		// An unconfigured local Library, which is a state to report and
		// not a job to retry twenty-five times. It aborted the reconcile
		// before anything was written, which is the whole point:
		// falling through with nothing walked would flag every row in
		// the Library missing.
		slog.Warn("library scan: local library has no root configured, skipping",
			"library_id", lib.ID)
		return nil
	case errors.Is(err, scan.ErrNothingListed):
		slog.Warn("library scan: the library is empty but has files on record; is its drive mounted?",
			"library_id", lib.ID)
		return nil
	case err != nil:
		return err
	}

	if err := deps.Lib.TouchScan(ctx, lib.ID, rep.Walked, 0); err != nil {
		slog.Warn("library scan: touch", "id", lib.ID, "err", err)
	}
	slog.Info("library scan done",
		"library", lib.ID,
		"files", rep.Walked,
		"relocated", rep.Relocated,
		"missing", rep.Missing,
	)
	return nil
}
