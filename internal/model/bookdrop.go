// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"slices"
	"time"
)

// BookDropState is the lifecycle of a single file in the ingest pipeline.
type BookDropState string

const (
	BookDropDiscovered BookDropState = "discovered" // queued, not yet processed
	BookDropProcessing BookDropState = "processing" // worker is running
	BookDropReady      BookDropState = "ready"      // metadata extracted, awaiting review
	BookDropFailed     BookDropState = "failed"     // processor returned an error
	BookDropImported   BookDropState = "imported"   // user approved → books row created
	BookDropRejected   BookDropState = "rejected"   // user dismissed
)

// BookDropItem mirrors a row in bookdrop_items.
type BookDropItem struct {
	ID       string
	Path     string
	FileSize int64
	Format   string
	State    BookDropState
	Progress int
	ErrorMsg string
	// EditableMetadata is what ingest read from the file and its sidecar,
	// whole: Approve applies it to the book in one step, so a field added
	// to the editable set cannot be read here and lost there.
	EditableMetadata
	HasCover     bool
	CoverMime    string
	BookID       *string
	DiscoveredAt time.Time
	UpdatedAt    time.Time
	// ContentHash is the SHA-256 digest of the file content, computed
	// during ingest. nil (or empty) until Task 9 fills it.
	ContentHash []byte
	// Audiobook metadata extracted at ingest. Approve carries these
	// straight to the books row, so audio formats no longer need a
	// re-extract pass post-Place. Non-audio formats leave them zero.
	DurationSeconds *int
	Narrator        string
	Chapters        []Chapter
}

// IsTerminal reports whether no further transitions are expected.
func (s BookDropState) IsTerminal() bool {
	return s == BookDropImported || s == BookDropRejected
}

// BookDropTransition is one move of a staged item, with the states it may
// leave from. The worker and the person reviewing act on the same item at
// the same time, and the one that arrives late must not undo what the
// other concluded: an item rejected while it was being read used to come
// back as ready, and a second job on an imported one made it failed, and
// so approvable again.
type BookDropTransition struct {
	To   BookDropState
	From []BookDropState
}

// Admits reports whether an item in this state may make the move. The
// repo asks the same question in SQL, and a parity test holds the two
// together.
func (t BookDropTransition) Admits(s BookDropState) bool {
	return slices.Contains(t.From, s)
}

// The moves an item can make. Every write of bookdrop_items.state is one
// of these, or a release of BookDropClaim.
var (
	// BookDropBegin: a worker starts reading the file. Processing is in the
	// set because a job that is retried, or found stranded at boot, starts
	// again from there.
	BookDropBegin = BookDropTransition{To: BookDropProcessing, From: []BookDropState{BookDropDiscovered, BookDropProcessing}}
	// BookDropExtracted and BookDropFail: the worker's two conclusions.
	BookDropExtracted = BookDropTransition{To: BookDropReady, From: []BookDropState{BookDropProcessing}}
	BookDropFail      = BookDropTransition{To: BookDropFailed, From: []BookDropState{BookDropProcessing}}
	// BookDropClaim: Approve takes the item before it touches the file, so
	// a second Approve has nothing to import and a wipe leaves the file
	// alone. An Approve that then fails puts the item back.
	BookDropClaim = BookDropTransition{To: BookDropProcessing, From: []BookDropState{BookDropReady, BookDropFailed}}
	// BookDropImport: the book exists by the time this is written, so a
	// reject that landed during the Approve came too late to refuse it.
	BookDropImport = BookDropTransition{To: BookDropImported, From: []BookDropState{
		BookDropProcessing, BookDropReady, BookDropFailed, BookDropRejected,
	}}
	// BookDropReject: anything not concluded, mid-read items included.
	BookDropReject = BookDropTransition{To: BookDropRejected, From: []BookDropState{
		BookDropDiscovered, BookDropProcessing, BookDropReady, BookDropFailed,
	}}
)
