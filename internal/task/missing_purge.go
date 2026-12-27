// SPDX-License-Identifier: AGPL-3.0-or-later

package task

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/service"
)

// MissingTTL is the grace period before missing files are purged.
// Spec §5.3 sets this at 24h to ride out unmounted drives, S3 region
// blips, and IAM hiccups.
const MissingTTL = 24 * time.Hour

// MissingPurgeDeps is the files table and the libraries its rows are in.
type MissingPurgeDeps struct {
	Files    *repo.FileRepo
	LibStore service.LibraryStore
}

// RunMissingPurge deletes the files rows flagged missing for longer than
// MissingTTL, and returns how many.
//
// The flag is what one scan saw a day or more ago, and scans only run when
// an admin asks, so each file is looked for again first. One that is back
// loses its flag; one that cannot be looked for keeps its row. Nothing ever
// restores a deleted row (ADR-0018).
func RunMissingPurge(ctx context.Context, deps MissingPurgeDeps) (int, error) {
	if deps.Files == nil || deps.LibStore == nil {
		return 0, nil
	}
	rows, err := deps.Files.ListMissingOlderThan(ctx, MissingTTL)
	if err != nil {
		return 0, err
	}
	handles := make(map[string]*service.LibraryHandle)
	purged := 0
	for _, f := range rows {
		handle, seen := handles[f.LibraryID]
		if !seen {
			if handle, err = deps.LibStore.For(ctx, f.LibraryID); err != nil {
				slog.Warn("missing purge: resolve library", "library_id", f.LibraryID, "err", err)
			}
			handles[f.LibraryID] = handle
		}
		if handle == nil {
			continue
		}
		back, err := handle.Exists(ctx, f.Location)
		switch {
		case err != nil:
			slog.Warn("missing purge: look for file; its row stays", "file_id", f.ID, "location", f.Location, "err", err)
			continue
		case back:
			err = deps.Files.ClearMissing(ctx, f.ID)
		default:
			if err = deps.Files.DeleteMissing(ctx, f.ID); err == nil {
				purged++
			}
		}
		if err != nil && !errors.Is(err, repo.ErrNotFound) {
			return purged, err
		}
	}
	return purged, nil
}

// LoopMissingPurge runs RunMissingPurge on a ticker until ctx is
// cancelled. Errors are logged but do not stop the loop.
func LoopMissingPurge(ctx context.Context, deps MissingPurgeDeps, every time.Duration) {
	if every <= 0 {
		every = time.Hour
	}
	if deps.Files == nil {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := RunMissingPurge(ctx, deps)
			if err != nil {
				slog.Warn("missing purge", "err", err)
				continue
			}
			if n > 0 {
				slog.Info("missing purge", "deleted", n)
			}
		}
	}
}
