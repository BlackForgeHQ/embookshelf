// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/blackforge/embookshelf/internal/sidecar"
)

// The two ways a library's files are deleted with it. Which one applies is
// LibraryService.planPurge's decision. Both keep going past a file that
// will not go, and log it: the library's row is already gone.

// deletePrefix deletes everything under an object-store library's own
// prefix, which its backend is rooted at.
func (h *LibraryHandle) deletePrefix(ctx context.Context) {
	it, err := h.Storage.List(ctx, "")
	if err != nil {
		slog.Warn("library purge: list", "library_id", h.Library.ID, "err", err)
		return
	}
	defer func() { _ = it.Close() }()
	for {
		obj, err := it.Next(ctx)
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			slog.Warn("library purge: iterate", "library_id", h.Library.ID, "err", err)
			return
		}
		if err := h.Storage.Delete(ctx, obj.Key); err != nil {
			slog.Warn("library purge: delete", "key", obj.Key, "err", err)
		}
	}
}

// deleteOwned deletes the files at a local library's recorded locations, the
// sidecars beside them, and the folders that leaves empty. A location
// outside the library's root is not touched, whatever the row says.
func (h *LibraryHandle) deleteOwned(ctx context.Context, locations []string) {
	root := newLibRoot(filepath.Clean(libraryLocalRoot(h.Library)))
	folders := make(map[string]struct{})
	for _, location := range locations {
		file := filepath.Clean(h.StorageKey(location))
		if _, err := root.rel(file); err != nil {
			slog.Warn("library purge: left alone", "location", location, "err", err)
			continue
		}
		for _, key := range []string{file, sidecar.KeyFor(file), sidecar.LegacyKeyFor(file)} {
			if err := h.Storage.Delete(ctx, key); err != nil {
				slog.Warn("library purge: delete", "key", key, "err", err)
			}
		}
		folders[filepath.Dir(file)] = struct{}{}
	}
	for folder := range folders {
		// Remove takes an empty folder and refuses any other.
		for folder != root.dir && os.Remove(folder) == nil {
			folder = filepath.Dir(folder)
		}
	}
}
