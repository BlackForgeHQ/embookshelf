// SPDX-License-Identifier: AGPL-3.0-or-later

package service

// A staged item is acted on from two sides at once: a worker reading its
// file and a person deciding about it. These run the interleavings.

import (
	"context"
	"errors"
	"testing"

	"github.com/blackforge/embookshelf/internal/coverstore"
	"github.com/blackforge/embookshelf/internal/fileproc"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
)

// hookPlacer runs a hook in the middle of an Approve, where the item is
// claimed and the file is on its way into the library.
type hookPlacer struct {
	during func() error
	placed int
}

func (p *hookPlacer) Place(ctx context.Context, src PlaceSource) (PlaceResult, error) {
	p.placed++
	if err := p.during(); err != nil {
		return PlaceResult{}, err
	}
	return stubPlacer{location: "Frank Herbert/Dune/dune.epub"}.Place(ctx, src)
}

func (h *approveHarness) placeWith(during func() error) *hookPlacer {
	p := &hookPlacer{during: during}
	h.svc.WithLibraryStore(&fakeLibStore{handle: &LibraryHandle{Library: h.library, Placer: p}})
	return p
}

func (h *approveHarness) state(t *testing.T) model.BookDropState {
	t.Helper()
	item, err := h.svc.Get(t.Context(), h.item.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return item.State
}

func TestRejectDuringIngestIsFinal(t *testing.T) {
	h := newApproveHarness(t, &fakeAutoEnrichPolicy{})
	ctx := t.Context()
	covers := coverstore.New(t.TempDir())
	h.svc.covers = covers
	item, err := h.svc.bdrop.Insert(ctx, "/drop/unwanted.epub", "EPUB", 1)
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	h.item = item

	if mine, err := h.svc.BeginProcessing(ctx, item.ID); err != nil || !mine {
		t.Fatalf("BeginProcessing = %v, %v, want true, nil", mine, err)
	}
	if err := h.svc.Reject(ctx, item.ID); err != nil {
		t.Fatalf("Reject: %v", err)
	}
	if err := h.svc.RecordExtraction(ctx, item.ID, fileproc.Metadata{
		EditableMetadata: model.EditableMetadata{Title: "Back Again"},
		HasCover:         true, CoverBytes: []byte("jpeg"), CoverMime: "image/jpeg",
	}); err != nil {
		t.Fatalf("RecordExtraction: %v", err)
	}
	if got := h.state(t); got != model.BookDropRejected {
		t.Errorf("state = %q, want rejected — the worker finished after the user had decided", got)
	}
	if f, err := covers.OpenBookDrop(item.ID); err == nil {
		_ = f.Close()
		t.Error("the late worker left a cover behind for a rejected item")
	}
	// Rejecting again is the no-op it always was.
	if err := h.svc.Reject(ctx, item.ID); err != nil {
		t.Errorf("second Reject: %v", err)
	}
}

func TestAnImportedItemStaysImported(t *testing.T) {
	h := newApproveHarness(t, &fakeAutoEnrichPolicy{})
	ctx := t.Context()
	if _, err := h.svc.Approve(ctx, h.item.ID, h.library.ID); err != nil {
		t.Fatalf("Approve: %v", err)
	}

	// A second job for the same item, as a restart can leave in the queue.
	if mine, err := h.svc.BeginProcessing(ctx, h.item.ID); err != nil || mine {
		t.Errorf("BeginProcessing = %v, %v, want false, nil", mine, err)
	}
	if err := h.svc.Fail(ctx, h.item.ID, errors.New("no such file")); err != nil {
		t.Errorf("Fail: %v", err)
	}
	if err := h.svc.Reject(ctx, h.item.ID); !errors.Is(err, ErrBookDropNotReviewable) {
		t.Errorf("Reject: err = %v, want ErrBookDropNotReviewable", err)
	}
	if _, err := h.svc.Approve(ctx, h.item.ID, h.library.ID); !errors.Is(err, ErrBookDropNotReviewable) {
		t.Errorf("second Approve: err = %v, want ErrBookDropNotReviewable", err)
	}
	if got := h.state(t); got != model.BookDropImported {
		t.Errorf("state = %q, want imported", got)
	}
}

func TestApproveImportsOnceWhenAskedTwice(t *testing.T) {
	h := newApproveHarness(t, &fakeAutoEnrichPolicy{})
	ctx := t.Context()
	var second error
	placer := h.placeWith(func() error {
		_, second = h.svc.Approve(ctx, h.item.ID, h.library.ID)
		return nil
	})

	if _, err := h.svc.Approve(ctx, h.item.ID, h.library.ID); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if !errors.Is(second, ErrBookDropNotReviewable) {
		t.Errorf("the approval that came second: err = %v, want ErrBookDropNotReviewable", second)
	}
	if placer.placed != 1 {
		t.Errorf("the file was placed %d times, want once", placer.placed)
	}
}

// A reject that lands once the file is on its way cannot stop the book,
// and an item reading "rejected" beside a book that exists would be a lie.
func TestRejectDuringApproveComesTooLate(t *testing.T) {
	h := newApproveHarness(t, &fakeAutoEnrichPolicy{})
	h.placeWith(func() error { return h.svc.Reject(t.Context(), h.item.ID) })

	book, err := h.svc.Approve(t.Context(), h.item.ID, h.library.ID)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	item, err := h.svc.Get(t.Context(), h.item.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if item.State != model.BookDropImported || item.BookID == nil || *item.BookID != book.ID {
		t.Errorf("item = %q for book %v, want imported for %s", item.State, item.BookID, book.ID)
	}
}

func TestAFailedApproveCanBeTriedAgain(t *testing.T) {
	h := newApproveHarness(t, &fakeAutoEnrichPolicy{})
	ctx, hangUp := context.WithCancel(t.Context())
	h.placeWith(func() error {
		hangUp() // the browser tab closes mid-upload
		return errors.New("bucket unreachable")
	})
	if _, err := h.svc.Approve(ctx, h.item.ID, h.library.ID); err == nil {
		t.Fatal("Approve succeeded with a placer that failed")
	}
	if got := h.state(t); got != model.BookDropReady {
		t.Fatalf("state = %q, want ready again", got)
	}

	h.placeWith(func() error { return nil })
	if _, err := h.svc.Approve(t.Context(), h.item.ID, h.library.ID); err != nil {
		t.Errorf("second Approve: %v", err)
	}
}

// Once the bytes are in place the import finishes, whoever has hung up. An
// item handed back beside a book that exists would become a second book.
func TestHangingUpAfterTheFileIsPlacedDoesNotUndoTheImport(t *testing.T) {
	h := newApproveHarness(t, &fakeAutoEnrichPolicy{})
	ctx, hangUp := context.WithCancel(t.Context())
	h.placeWith(func() error {
		hangUp()
		return nil
	})
	book, err := h.svc.Approve(ctx, h.item.ID, h.library.ID)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if book.ID == "" || h.state(t) != model.BookDropImported {
		t.Errorf("book %q, state %q, want a book and imported", book.ID, h.state(t))
	}
}

func TestBookDropIntakeRetriesAJobTheQueueRefused(t *testing.T) {
	h := newIntakeHarness(t)
	p := h.writeStaged(t, "dune.epub", "bytes")
	h.disp.err = errors.New("river down")
	item, _, err := h.svc.Intake(t.Context(), p)
	if err != nil {
		t.Fatalf("Intake: %v", err)
	}

	// The queue is back, and the watcher walks over the same file.
	h.disp.err = nil
	h.svc.intake = existingItem{item}
	for range 3 {
		if _, _, err := h.svc.Intake(t.Context(), p); err != nil {
			t.Fatalf("Intake: %v", err)
		}
	}
	if len(h.disp.ids) != 1 || h.disp.ids[0] != item.ID {
		t.Errorf("dispatched %v, want %s once", h.disp.ids, item.ID)
	}
}

// existingItem is the insert seam for a path that already has a row.
type existingItem struct{ item model.BookDropItem }

func (e existingItem) Insert(context.Context, string, string, int64) (model.BookDropItem, error) {
	return e.item, repo.ErrAlreadyExists
}
