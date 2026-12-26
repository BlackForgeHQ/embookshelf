// SPDX-License-Identifier: AGPL-3.0-or-later

package scan

import (
	"context"
	"log/slog"

	"github.com/blackforge/embookshelf/internal/fileproc"
	"github.com/blackforge/embookshelf/internal/hashing"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/storage"
)

// Relocated is the set of files rows a relocate pass pointed at a new
// location, by row id.
//
// It exists because the missing pass has to read it: the location a
// relocated row used to live at also comes back from this scan as
// Missing, and flagging it would undo the relocate one line later. That
// coupling is the reason the two used to be written as one block of
// inline worker code, and it is exactly what the return value has to
// carry for the extraction to be real rather than cosmetic.
type Relocated map[string]struct{}

// Has reports whether this scan already moved the row.
func (r Relocated) Has(fileID string) bool {
	_, ok := r[fileID]
	return ok
}

// RelocateByHash is the external-rename safety net under ADR-0018: for
// each walked entry the differ classified as New, hash the bytes and
// look for the same content among the rows this scan found Missing. A
// hit means the file was renamed outside the app, and the row moves to
// the new location, taking the book's folder with it when the file is
// the book's primary one (FileState.UpdateLocation). A miss means
// nothing: no book is materialised and no bookdrop item is staged,
// because scan is never an ingest path.
//
// Only Missing rows are candidates. A row whose own file still walks has
// not been renamed; the new entry is a copy of it, and following the
// copy would move the book into whatever folder the copy is in.
//
// Locations must already be library-relative — what the row's location
// column stores — and each entry's Key is what the backend is asked for
// the bytes. service.LibraryHandle.Walk produces both; this function
// derives neither, which is the point.
//
// Per-entry failures are logged and skipped: one unreadable file must
// not cost the rest of the library its rename detection.
func RelocateByHash(
	ctx context.Context,
	store storage.Storage,
	files FileState,
	entries []WalkEntry,
	missing []model.File,
) Relocated {
	relocated := make(Relocated)
	byHash := make(map[string][]model.File, len(missing))
	for _, f := range missing {
		if len(f.ContentHash) > 0 {
			byHash[string(f.ContentHash)] = append(byHash[string(f.ContentHash)], f)
		}
	}
	if store == nil || len(byHash) == 0 {
		return relocated
	}
	for _, w := range entries {
		if !fileproc.IsSupported(w.Location) {
			continue
		}
		hash, _, err := hashing.HashFile(ctx, store, w.Key)
		if err != nil {
			slog.Warn("relocate by hash: hash new entry", "loc", w.Location, "err", err)
			continue
		}
		matches := byHash[string(hash)]
		if len(matches) == 0 {
			continue
		}
		f := matches[0]
		if err := files.UpdateLocation(ctx, f.ID, w.Location); err != nil {
			slog.Warn("relocate by hash: update location",
				"id", f.ID, "loc", w.Location, "err", err)
			continue
		}
		// One row per file: two books holding the same bytes, both moved,
		// must not end up on the same entry.
		byHash[string(hash)] = matches[1:]
		relocated[f.ID] = struct{}{}
		// An earlier scan may have flagged it, and the purge sweeper
		// deletes a flagged row whether or not its file is back.
		clearMissing(ctx, files, f)
	}
	return relocated
}
