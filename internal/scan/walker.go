// SPDX-License-Identifier: AGPL-3.0-or-later

// Package scan is library drift detection: diff a listing of a
// library's storage against the files table and act on the difference.
// It is never an ingest path (ADR-0018) — Reconcile's seam, FileState,
// has no way to create a row.
//
// The listing itself is not here. Where a library's walk starts and how
// its keys become library-relative are questions about the Library's
// Backend, and service.LibraryHandle.Walk answers them; what arrives
// here is the answer, as a slice of WalkEntry.
package scan

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/blackforge/embookshelf/internal/model"
)

// WalkEntry is one observation from a storage backend during the
// cheap walk phase. Hashes are NOT computed here.
type WalkEntry struct {
	// Location is what the files table stores: a location relative to
	// the library root (CONTEXT, "Files row"). Producing it is
	// service.LibraryHandle.Walk's job — it is the only thing that knows
	// the root the listing ran under.
	Location string
	// Key is what the backend answers to for these bytes: the key it
	// listed the object under, carried through untouched. A caller that
	// needs to read an entry uses this rather than re-deriving a key
	// from Location, which on a "/"-rooted local backend means a round
	// trip back through the key shim on every single entry (ADR-0030 §2).
	Key   string
	Size  int64
	Mtime time.Time
	ETag  string
}

// ErrNothingListed says the walk found no file at all in a library that has
// files rows. An empty mount point answers exactly like that, so it is not
// evidence that anything was deleted.
var ErrNothingListed = errors.New("walk listed nothing in a library that has files")

// PartialWalk is the error of a walk that is whole but for the folders it
// names: what it listed is there, and nothing can be said about what those
// folders hold.
type PartialWalk struct {
	// Unread are the folders, named both ways an entry is. An empty
	// Location is the library itself.
	Unread []WalkEntry
	Err    error
}

func (e *PartialWalk) Error() string {
	return fmt.Sprintf("walk could not read %d folder(s): %v", len(e.Unread), e.Err)
}

func (e *PartialWalk) Unwrap() error { return e.Err }

// hides reports whether a row's file is somewhere the walk could not look.
func (e *PartialWalk) hides(f model.File) bool {
	location := objectKey(f.Location)
	for _, u := range e.Unread {
		if u.Location == "" ||
			strings.HasPrefix(location, objectKey(u.Location)+"/") ||
			strings.HasPrefix(location, objectKey(u.Key)+"/") {
			return true
		}
	}
	return false
}
