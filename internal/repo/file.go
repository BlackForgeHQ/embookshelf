// SPDX-License-Identifier: AGPL-3.0-or-later

package repo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"time"

	"github.com/blackforge/embookshelf/internal/db"
	"github.com/blackforge/embookshelf/internal/db/dberr"
	"github.com/blackforge/embookshelf/internal/model"
)

// ErrFileLocationTaken is returned by Insert when (library_id, location)
// already exists in the files table.
var ErrFileLocationTaken = errors.New("file location already taken in this library")

// fileProjection is the files row, declared once. Its eleven columns
// used to be retyped inline at six query sites plus scanFile's
// destinations; every SELECT and the INSERT's RETURNING render from here.
//
// files queries never alias the table, so the bare form serves both the
// SELECT lists and the RETURNING clause.
var fileProjection = projection[model.File]{
	{name: "id", dest: func(f *model.File) any { return &f.ID }},
	{name: "library_id", dest: func(f *model.File) any { return &f.LibraryID }},
	{name: "book_id", dest: func(f *model.File) any { return nullText{Dst: &f.BookID} }},
	{name: "location", dest: func(f *model.File) any { return &f.Location }},
	{name: "size", dest: func(f *model.File) any { return &f.Size }},
	{name: "mtime", dest: func(f *model.File) any { return &f.Mtime }},
	{name: "etag", dest: func(f *model.File) any { return nullText{Dst: &f.ETag} }},
	{name: "content_hash", dest: func(f *model.File) any { return &f.ContentHash }},
	{name: "format", dest: func(f *model.File) any { return &f.Format }},
	{name: "last_scanned", dest: func(f *model.File) any { return &f.LastScanned }},
	{name: "missing_since", dest: func(f *model.File) any { return &f.MissingSince }},
}

// fileCols is the projection rendered for the unaliased files queries.
var fileCols = fileProjection.returningList("files")

// FileRepo provides access to the files table.
type FileRepo struct {
	db *db.DB
}

// NewFileRepo constructs a FileRepo backed by d.
func NewFileRepo(d *db.DB) *FileRepo {
	return &FileRepo{db: d}
}

// Insert creates a new files row. Returns ErrFileLocationTaken on
// (library_id, location) collision. The id on f is ignored; a fresh
// id is generated app-side and returned on the result.
func (r *FileRepo) Insert(ctx context.Context, f model.File) (model.File, error) {
	id := db.NewID()

	// book_id is nullable — pass nil when empty.
	var bookID any
	if f.BookID != "" {
		bookID = f.BookID
	}
	// etag is nullable — pass nil when empty.
	var etag any
	if f.ETag != "" {
		etag = f.ETag
	}
	// content_hash is nullable — pass nil when not set.
	var contentHash any
	if len(f.ContentHash) > 0 {
		contentHash = f.ContentHash
	}

	q := `
		INSERT INTO files (id, library_id, book_id, location, size, mtime, etag, content_hash, format, last_scanned)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING ` + fileCols + `
	`

	// mtime and last_scanned: passed as time.Time (pgx handles TIMESTAMPTZ).
	row := r.db.SQL.QueryRowContext(ctx,
		q,
		id, f.LibraryID, bookID, f.Location, f.Size,
		f.Mtime, etag, contentHash, f.Format, f.LastScanned,
	)
	result, err := r.scanFile(row)
	if err != nil {
		if ok, _ := dberr.IsUniqueViolation(err); ok {
			return model.File{}, ErrFileLocationTaken
		}
		return model.File{}, err
	}
	return result, nil
}

// GetByLocation returns the file at (library_id, location). Returns
// ErrNotFound when missing.
func (r *FileRepo) GetByLocation(ctx context.Context, libraryID, location string) (model.File, error) {
	q := `
		SELECT ` + fileCols + `
		FROM files
		WHERE library_id = $1 AND location = $2
	`
	row := r.db.SQL.QueryRowContext(ctx, q, libraryID, location)
	f, err := r.scanFile(row)
	if err != nil {
		if dberr.IsNotFound(err) {
			return model.File{}, ErrNotFound
		}
		return model.File{}, err
	}
	return f, nil
}

// ExistsByLocation answers whether there is already a file at this
// (library_id, location) key without fetching the full row.
func (r *FileRepo) ExistsByLocation(ctx context.Context, libraryID, location string) (bool, error) {
	const q = `SELECT count(*) FROM files WHERE library_id = $1 AND location = $2`
	var n int
	err := r.db.SQL.QueryRowContext(ctx,
		q,
		libraryID, location,
	).Scan(&n)
	return n > 0, err
}

// SetContentHash records the hash, size, and mtime of a file that was just
// read or written. It is there, so it is not missing.
func (r *FileRepo) SetContentHash(ctx context.Context, fileID string, hash []byte, size int64, mtime time.Time) error {
	const q = `
		UPDATE files
		SET content_hash  = $2,
		    size          = $3,
		    mtime         = $4,
		    missing_since = NULL
		WHERE id = $1
	`

	return execOne(ctx, r.db.SQL, q, fileID, hash, size, mtime)
}

// RecordRewrite stamps a file whose bytes this application just rewrote
// without touching the text: an edit embedded in the book's own metadata.
//
// from is the hash of the bytes that were there. Everything made from them
// was made from this same text, so the provenance recorded on the book's
// markdown, generated EPUB and narration moves to the new hash in the same
// statement. Anything made from other bytes keeps its hash, and stays
// stale.
func (r *FileRepo) RecordRewrite(
	ctx context.Context, fileID string, from, to []byte, size int64, mtime time.Time,
) error {
	const q = `
		WITH file AS (
			SELECT book_id FROM files WHERE id = $1
		), markdown AS (
			UPDATE book_markdown_renditions d SET source_content_hash = $3
			FROM file WHERE d.book_id = file.book_id AND d.source_content_hash = $2
		), epub AS (
			UPDATE book_epub_renditions d SET source_content_hash = $3
			FROM file WHERE d.book_id = file.book_id AND d.source_content_hash = $2
		), narration AS (
			UPDATE book_audiobooks d SET source_content_hash = $3
			FROM file WHERE d.book_id = file.book_id AND d.source_content_hash = $2
		)
		UPDATE files SET content_hash = $3, size = $4, mtime = $5, missing_since = NULL
		WHERE id = $1
	`
	return execOne(ctx, r.db.SQL, q, fileID, from, to, size, mtime)
}

// ListPendingHash returns up to batchSize files whose content_hash is
// still NULL. Used by the backfill worker to drain the queue.
func (r *FileRepo) ListPendingHash(ctx context.Context, batchSize int) ([]model.File, error) {
	q := `
		SELECT ` + fileCols + `
		FROM files
		WHERE content_hash IS NULL
		ORDER BY id
		LIMIT $1
	`
	rows, err := r.db.SQL.QueryContext(ctx, q, batchSize)
	if err != nil {
		return nil, err
	}
	return collect(rows, nil, r.scanFile)
}

// MarkScanned bumps last_scanned to now without changing the hash. Used
// by the scan worker to record that a file was inspected.
func (r *FileRepo) MarkScanned(ctx context.Context, fileID string) error {
	const q = `UPDATE files SET last_scanned = now() WHERE id = $1`
	return execOne(ctx, r.db.SQL, q, fileID)
}

// MarkMissing records that the file is no longer present in storage.
// Idempotent: re-marking with a later 'when' is allowed (overwrite);
// re-marking with the same 'when' is a no-op.
func (r *FileRepo) MarkMissing(ctx context.Context, fileID string, when time.Time) error {
	const q = `UPDATE files SET missing_since = $2 WHERE id = $1`

	return execOne(ctx, r.db.SQL, q, fileID, when)
}

// ClearMissing flips missing_since back to NULL when a previously
// missing file reappears.
func (r *FileRepo) ClearMissing(ctx context.Context, fileID string) error {
	const q = `UPDATE files SET missing_since = NULL WHERE id = $1`

	return execOne(ctx, r.db.SQL, q, fileID)
}

// Delete removes one files row. Used when the artifact it names is
// deliberately discarded — today only a narration, whose bytes go with
// it (#208).
func (r *FileRepo) Delete(ctx context.Context, fileID string) error {
	_, err := r.db.SQL.ExecContext(ctx, `DELETE FROM files WHERE id = $1`, fileID)
	return err
}

// ListMissingOlderThan returns the rows flagged missing more than ttl ago.
func (r *FileRepo) ListMissingOlderThan(ctx context.Context, ttl time.Duration) ([]model.File, error) {
	q := `
		SELECT ` + fileCols + `
		FROM files
		WHERE missing_since < $1
		ORDER BY library_id, id
	`
	rows, err := r.db.SQL.QueryContext(ctx, q, time.Now().Add(-ttl))
	if err != nil {
		return nil, err
	}
	return collect(rows, nil, r.scanFile)
}

// DeleteMissing removes a row that is still flagged missing. ErrNotFound
// when the flag was lifted, or the row went, since the caller read it.
func (r *FileRepo) DeleteMissing(ctx context.Context, fileID string) error {
	const q = `DELETE FROM files WHERE id = $1 AND missing_since IS NOT NULL`
	return execOne(ctx, r.db.SQL, q, fileID)
}

// ListByLibrary returns every files row for libraryID (including
// missing ones). Used by the scan worker to diff against the live walk.
func (r *FileRepo) ListByLibrary(ctx context.Context, libraryID string) ([]model.File, error) {
	q := `
		SELECT ` + fileCols + `
		FROM files
		WHERE library_id = $1
		ORDER BY location
	`
	rows, err := r.db.SQL.QueryContext(ctx, q, libraryID)
	if err != nil {
		return nil, err
	}
	return collect(rows, nil, r.scanFile)
}

// ListByBook returns all files rows for bookID ordered by id.
// Returns an empty slice (not nil) when no rows match.
func (r *FileRepo) ListByBook(ctx context.Context, bookID string) ([]model.File, error) {
	q := `
		SELECT ` + fileCols + `
		FROM files
		WHERE book_id = $1
		ORDER BY id
	`
	rows, err := r.db.SQL.QueryContext(ctx, q, bookID)
	if err != nil {
		return nil, err
	}
	return collect(rows, []model.File{}, r.scanFile)
}

// FolderShared reports whether a folder holds files that are not bookID's,
// at any depth. A pre-storage-v2 row holds an absolute location (ADR-0030)
// and is matched on the folder inside it.
func (r *FileRepo) FolderShared(ctx context.Context, libraryID, bookID, folder string) (bool, error) {
	const q = `
		SELECT EXISTS (
			SELECT 1 FROM files
			WHERE library_id = $1 AND book_id IS DISTINCT FROM $2::uuid
			  AND (starts_with(location, $3::text)
			       OR (starts_with(location, '/') AND strpos(location, '/' || $3::text) > 0))
		)`
	var shared bool
	err := r.db.SQL.QueryRowContext(ctx, q, libraryID, bookID, folder+"/").Scan(&shared)
	return shared, err
}

// FileLocationUpdate says where one files row's bytes are now,
// library-relative.
type FileLocationUpdate struct {
	FileID   string
	Location string
}

// Move records that files now live somewhere else. It is the one write
// of where a book lives: whoever moved the bytes names the files rows
// and their new locations, and everything derived from those rows
// follows in the same transaction. The primary files row decides
// books.path and books.folder_path, and a Markdown rendition, which has
// no files row of its own (ADR-0033 §4), goes along with the folder.
//
// orphans are the keys an object-store move left behind (ADR-0005).
// They are enqueued in the same commit, so the sweeper either sees them
// with the new locations in place or not at all.
//
// ErrFileLocationTaken when another file in the library holds a new
// location, ErrNotFound when a row is gone. Either way nothing changed.
func (r *FileRepo) Move(ctx context.Context, moved []FileLocationUpdate, orphans []PendingOrphanInsert) error {
	tx, err := r.db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	books := make(map[string]struct{}, 1)
	for _, m := range moved {
		var bookID string
		err := tx.QueryRowContext(ctx,
			`UPDATE files SET location = $2 WHERE id = $1 RETURNING book_id`,
			m.FileID, m.Location).Scan(nullText{Dst: &bookID})
		if taken, _ := dberr.IsUniqueViolation(err); taken {
			return ErrFileLocationTaken
		}
		if dberr.IsNotFound(err) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("move file %s: %w", m.FileID, err)
		}
		if bookID != "" {
			books[bookID] = struct{}{}
		}
	}
	for bookID := range books {
		if err := followPrimaryFile(ctx, tx, bookID); err != nil {
			return fmt.Errorf("move book %s: %w", bookID, err)
		}
	}
	if err := insertPendingOrphansInTx(ctx, tx, orphans); err != nil {
		return fmt.Errorf("enqueue pending_orphans: %w", err)
	}
	return tx.Commit()
}

// followPrimaryFile points a book at the folder its primary file is in.
// The primary row is service.primaryOf's choice: the one in the book's
// own format, else the first.
func followPrimaryFile(ctx context.Context, tx *sql.Tx, bookID string) error {
	var location, oldFolder string
	err := tx.QueryRowContext(ctx, `
		SELECT f.location, b.folder_path
		FROM files f JOIN books b ON b.id = f.book_id
		WHERE b.id = $1
		ORDER BY (f.format = b.format) DESC, f.id
		LIMIT 1
	`, bookID).Scan(&location, nullText{Dst: &oldFolder})
	if err != nil {
		return err
	}
	if path.IsAbs(location) {
		// A pre-storage-v2 row that did not move itself (ADR-0030):
		// folder_path is library-relative and this cannot say what it is.
		return nil
	}

	// A file at the library root is the flat layout, whose folder is NULL.
	var folderArg any
	prefix := ""
	if folder := path.Dir(location); folder != "." {
		folderArg, prefix = folder, folder+"/"
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE books SET folder_path = $2, path = $3, updated_at = now() WHERE id = $1
	`, bookID, folderArg, location); err != nil {
		return err
	}
	if oldFolder == "" {
		return nil
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE book_markdown_renditions
		SET location = $2::text || substr(location, length($3::text) + 1)
		WHERE book_id = $1 AND starts_with(location, $3::text)
	`, bookID, prefix, oldFolder+"/")
	return err
}

// UpdateLocation is Move for a single file with nothing left behind: a
// rename made outside the app, found by the library scan.
func (r *FileRepo) UpdateLocation(ctx context.Context, fileID, newLocation string) error {
	return r.Move(ctx, []FileLocationUpdate{{FileID: fileID, Location: newLocation}}, nil)
}

// scanFile scans a files row into a model.File. s may be a *sql.Row or
// *sql.Rows — both implement the scanner interface.
func (r *FileRepo) scanFile(s scanner) (model.File, error) {
	var f model.File
	if err := fileProjection.scan(s, &f); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return f, sql.ErrNoRows
		}
		return f, err
	}
	return f, nil
}
