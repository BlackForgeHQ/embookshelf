// SPDX-License-Identifier: AGPL-3.0-or-later

package task_test

import (
	"context"
	"testing"
	"time"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/repo/repotest"
	"github.com/blackforge/embookshelf/internal/service"
	"github.com/blackforge/embookshelf/internal/storage"
	"github.com/blackforge/embookshelf/internal/storage/local"
	"github.com/blackforge/embookshelf/internal/task"
)

// newPurgeTestRepo creates the purge's deps over a fresh database and the
// real local filesystem.
func newPurgeTestRepo(t *testing.T) (task.MissingPurgeDeps, *repo.LibraryRepo) {
	t.Helper()
	d := repotest.New(t)
	fs, err := local.New("/")
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	files, libs := repo.NewFileRepo(d), repo.NewLibraryRepo(d)
	return task.MissingPurgeDeps{
		Files: files,
		LibStore: service.NewLibraryStore(service.LibraryStoreDeps{
			Libs: libs, Files: files, Resolver: storage.ConstantResolver{S: fs},
		}),
	}, libs
}

// insertMissingFile inserts a file row with missing_since set to `when`.
func insertMissingFile(t *testing.T, fr *repo.FileRepo, libID string, when time.Time) model.File {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f, err := fr.Insert(ctx, model.File{
		LibraryID:   libID,
		Location:    "book-" + when.Format("20060102150405.999999999") + ".epub",
		Size:        100,
		Mtime:       now,
		Format:      "EPUB",
		LastScanned: now,
	})
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if err := fr.MarkMissing(ctx, f.ID, when); err != nil {
		t.Fatalf("MarkMissing: %v", err)
	}
	return f
}

// TestRunMissingPurge_nilFiles ensures nil FileRepo returns (0, nil).
func TestRunMissingPurge_nilFiles(t *testing.T) {
	n, err := task.RunMissingPurge(context.Background(), task.MissingPurgeDeps{})
	if err != nil {
		t.Fatalf("nil files: got err %v, want nil", err)
	}
	if n != 0 {
		t.Fatalf("nil files: got n=%d, want 0", n)
	}
}

// TestRunMissingPurge_noMissingRows returns (0, nil) when no rows are missing.
func TestRunMissingPurge_noMissingRows(t *testing.T) {
	deps, lr := newPurgeTestRepo(t)
	fr := deps.Files
	ctx := context.Background()
	lib, err := lr.CreateLibrary(ctx, "Purge Test", "purge-test", t.TempDir(), nil)
	if err != nil {
		t.Fatalf("CreateLibrary: %v", err)
	}

	// Insert a normal (non-missing) file.
	now := time.Now().UTC().Truncate(time.Millisecond)
	_, err = fr.Insert(ctx, model.File{
		LibraryID:   lib.ID,
		Location:    "present.epub",
		Size:        100,
		Mtime:       now,
		Format:      "EPUB",
		LastScanned: now,
	})
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}

	n, err := task.RunMissingPurge(ctx, deps)
	if err != nil {
		t.Fatalf("got err %v, want nil", err)
	}
	if n != 0 {
		t.Fatalf("got n=%d, want 0 (no missing rows)", n)
	}
}

// TestRunMissingPurge_withinTTL verifies a row missing < 24h is not deleted.
func TestRunMissingPurge_withinTTL(t *testing.T) {
	deps, lr := newPurgeTestRepo(t)
	fr := deps.Files
	ctx := context.Background()
	lib, err := lr.CreateLibrary(ctx, "Purge Test TTL", "purge-ttl", t.TempDir(), nil)
	if err != nil {
		t.Fatalf("CreateLibrary: %v", err)
	}

	// Mark missing 1 hour ago — well within the 24h TTL.
	insertMissingFile(t, fr, lib.ID, time.Now().Add(-1*time.Hour))

	n, err := task.RunMissingPurge(ctx, deps)
	if err != nil {
		t.Fatalf("got err %v, want nil", err)
	}
	if n != 0 {
		t.Fatalf("got n=%d, want 0 (row within TTL should be kept)", n)
	}

	// Row should still exist.
	rows, err := fr.ListByLibrary(ctx, lib.ID)
	if err != nil {
		t.Fatalf("ListByLibrary: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1 (row kept)", len(rows))
	}
}

// TestRunMissingPurge_beyondTTL verifies a row missing > 24h is deleted.
func TestRunMissingPurge_beyondTTL(t *testing.T) {
	deps, lr := newPurgeTestRepo(t)
	fr := deps.Files
	ctx := context.Background()
	lib, err := lr.CreateLibrary(ctx, "Purge Test Old", "purge-old", t.TempDir(), nil)
	if err != nil {
		t.Fatalf("CreateLibrary: %v", err)
	}

	// Mark missing 25 hours ago — past the 24h TTL.
	insertMissingFile(t, fr, lib.ID, time.Now().Add(-25*time.Hour))

	n, err := task.RunMissingPurge(ctx, deps)
	if err != nil {
		t.Fatalf("got err %v, want nil", err)
	}
	if n != 1 {
		t.Fatalf("got n=%d, want 1 (row past TTL should be deleted)", n)
	}

	// Row should be gone.
	rows, err := fr.ListByLibrary(ctx, lib.ID)
	if err != nil {
		t.Fatalf("ListByLibrary: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("got %d rows, want 0 (row deleted)", len(rows))
	}
}

// TestRunMissingPurge_mixed verifies only rows past TTL are deleted while
// rows within TTL are preserved.
func TestRunMissingPurge_mixed(t *testing.T) {
	deps, lr := newPurgeTestRepo(t)
	fr := deps.Files
	ctx := context.Background()
	lib, err := lr.CreateLibrary(ctx, "Purge Test Mix", "purge-mix", t.TempDir(), nil)
	if err != nil {
		t.Fatalf("CreateLibrary: %v", err)
	}

	// One row within TTL, one beyond.
	insertMissingFile(t, fr, lib.ID, time.Now().Add(-1*time.Hour))  // keep
	insertMissingFile(t, fr, lib.ID, time.Now().Add(-25*time.Hour)) // delete

	n, err := task.RunMissingPurge(ctx, deps)
	if err != nil {
		t.Fatalf("got err %v, want nil", err)
	}
	if n != 1 {
		t.Fatalf("got n=%d, want 1 (only the old row deleted)", n)
	}

	rows, err := fr.ListByLibrary(ctx, lib.ID)
	if err != nil {
		t.Fatalf("ListByLibrary: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1 (new-missing row kept)", len(rows))
	}
}

// The flag is a day old by the time the purge acts on it. A file that is
// back keeps its row, and so does one that cannot be looked for.
func TestRunMissingPurgeLooksForTheFileAgain(t *testing.T) {
	deps, lr := newPurgeTestRepo(t)
	ctx := context.Background()
	root := t.TempDir()
	lib, err := lr.CreateLibrary(ctx, "Back", "back", root, nil)
	if err != nil {
		t.Fatalf("CreateLibrary: %v", err)
	}
	rootless, err := lr.CreateLibrary(ctx, "Rootless", "rootless", "", nil)
	if err != nil {
		t.Fatalf("CreateLibrary: %v", err)
	}
	expired := time.Now().Add(-25 * time.Hour)
	back := insertMissingFile(t, deps.Files, lib.ID, expired)
	writeBook(t, root, back.Location, "bytes")
	insertMissingFile(t, deps.Files, rootless.ID, expired)

	n, err := task.RunMissingPurge(ctx, deps)
	if err != nil || n != 0 {
		t.Fatalf("RunMissingPurge = %d, %v, want 0, nil", n, err)
	}
	got, err := deps.Files.GetByLocation(ctx, lib.ID, back.Location)
	if err != nil {
		t.Fatalf("the row of a file that is on disk was purged: %v", err)
	}
	if got.MissingSince != nil {
		t.Error("a file that is on disk is still flagged missing")
	}
	if rows, err := deps.Files.ListByLibrary(ctx, rootless.ID); err != nil || len(rows) != 1 {
		t.Errorf("rows of a library nobody could look in = %d, %v, want 1", len(rows), err)
	}
}

// TestLoopMissingPurge_nilFiles returns immediately when files is nil.
func TestLoopMissingPurge_nilFiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	done := make(chan struct{})
	go func() {
		task.LoopMissingPurge(ctx, task.MissingPurgeDeps{}, 50*time.Millisecond)
		close(done)
	}()

	select {
	case <-done:
		// Expected: nil files → immediate return.
	case <-time.After(500 * time.Millisecond):
		t.Fatal("LoopMissingPurge with nil files did not return promptly")
	}
}

// TestLoopMissingPurge_cancellation verifies the loop exits cleanly when
// ctx is cancelled, without leaking goroutines.
func TestLoopMissingPurge_cancellation(t *testing.T) {
	deps, lr := newPurgeTestRepo(t)
	fr := deps.Files
	ctx := context.Background()
	lib, err := lr.CreateLibrary(ctx, "Loop Test", "loop-test", t.TempDir(), nil)
	if err != nil {
		t.Fatalf("CreateLibrary: %v", err)
	}
	// Insert a row past TTL so the loop has work to do on its ticks.
	insertMissingFile(t, fr, lib.ID, time.Now().Add(-25*time.Hour))

	loopCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	done := make(chan struct{})
	go func() {
		task.LoopMissingPurge(loopCtx, deps, 50*time.Millisecond)
		close(done)
	}()

	select {
	case <-done:
		// Loop exited after cancellation — clean.
	case <-time.After(1 * time.Second):
		t.Fatal("LoopMissingPurge did not exit after context cancellation")
	}
}
