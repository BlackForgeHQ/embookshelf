// SPDX-License-Identifier: AGPL-3.0-or-later

package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/blackforge/embookshelf/internal/db"
	"github.com/blackforge/embookshelf/internal/db/dberr"
	"github.com/blackforge/embookshelf/internal/model"
)

type BookDropRepo struct {
	db *db.DB
}

func NewBookDropRepo(d *db.DB) *BookDropRepo {
	return &BookDropRepo{db: d}
}

// bookDropProjection is the bookdrop_items row, declared once. The
// SELECT lists, Insert's RETURNING clause and the Scan destinations all
// render from here.
//
// The table carried the Column-order coupling hazard at its widest:
// twenty-one columns stated twice, with six adjacent TEXT columns in the
// middle — error_msg, title, author, description, language, isbn — so
// swapping any two of them compiled, ran, and crossed those fields on
// every row. discovered_at/updated_at is a second such pair, invisible
// on a freshly inserted row where the two are equal.
//
// Three columns used to be patched up after the Scan. All three are now
// destinations like any other: state scans straight into the named
// string type, duration_seconds into the *int the model already
// declares, and chapters through the same chaptersJSON adapter the books
// projection reads it with. A post-scan fixup is a second positional
// list by another name.
//
// The entries with an `arg` are the ones extraction writes, in one
// statement (SetMetadata): the editable set and the cover flags. Every
// other write patches a few columns and names them inline.
var bookDropProjection = projection[model.BookDropItem]{
	{name: "id", dest: func(i *model.BookDropItem) any { return &i.ID }},
	{name: "path", dest: func(i *model.BookDropItem) any { return &i.Path }},
	{name: "file_size", dest: func(i *model.BookDropItem) any { return &i.FileSize }},
	{name: "format", dest: func(i *model.BookDropItem) any { return &i.Format }},
	{name: "state", dest: func(i *model.BookDropItem) any { return &i.State }},
	{name: "progress", dest: func(i *model.BookDropItem) any { return &i.Progress }},
	{name: "error_msg", dest: func(i *model.BookDropItem) any { return &i.ErrorMsg }},
	{name: "title", dest: func(i *model.BookDropItem) any { return &i.Title }, arg: func(i *model.BookDropItem) any { return i.Title }},
	{name: "subtitle", dest: func(i *model.BookDropItem) any { return &i.Subtitle }, arg: func(i *model.BookDropItem) any { return i.Subtitle }},
	{name: "author", dest: func(i *model.BookDropItem) any { return &i.Author }, arg: func(i *model.BookDropItem) any { return i.Author }},
	{name: "description", dest: func(i *model.BookDropItem) any { return &i.Description }, arg: func(i *model.BookDropItem) any { return i.Description }},
	{name: "language", dest: func(i *model.BookDropItem) any { return &i.Language }, arg: func(i *model.BookDropItem) any { return i.Language }},
	{name: "publisher", dest: func(i *model.BookDropItem) any { return &i.Publisher }, arg: func(i *model.BookDropItem) any { return i.Publisher }},
	{name: "published_date", dest: func(i *model.BookDropItem) any { return &i.PublishedDate }, arg: func(i *model.BookDropItem) any { return i.PublishedDate }},
	{name: "isbn", dest: func(i *model.BookDropItem) any { return &i.ISBN }, arg: func(i *model.BookDropItem) any { return i.ISBN }},
	{name: "series", dest: func(i *model.BookDropItem) any { return &i.Series }, arg: func(i *model.BookDropItem) any { return i.Series }},
	{name: "series_index", dest: func(i *model.BookDropItem) any { return &i.SeriesIndex }, arg: func(i *model.BookDropItem) any { return i.SeriesIndex }},
	{name: "tags", dest: func(i *model.BookDropItem) any { return db.TextArray{Dst: &i.Tags} }, arg: func(i *model.BookDropItem) any { return textArg(i.Tags) }},
	{name: "genres", dest: func(i *model.BookDropItem) any { return db.TextArray{Dst: &i.Genres} }, arg: func(i *model.BookDropItem) any { return textArg(i.Genres) }},
	{name: "has_cover", dest: func(i *model.BookDropItem) any { return &i.HasCover }, arg: func(i *model.BookDropItem) any { return i.HasCover }},
	{name: "cover_mime", dest: func(i *model.BookDropItem) any { return &i.CoverMime }, arg: func(i *model.BookDropItem) any { return i.CoverMime }},
	{name: "book_id", dest: func(i *model.BookDropItem) any { return &i.BookID }},
	{name: "discovered_at", dest: func(i *model.BookDropItem) any { return &i.DiscoveredAt }},
	{name: "updated_at", dest: func(i *model.BookDropItem) any { return &i.UpdatedAt }},
	{name: "content_hash", dest: func(i *model.BookDropItem) any { return &i.ContentHash }},
	{name: "duration_seconds", dest: func(i *model.BookDropItem) any { return &i.DurationSeconds }},
	{name: "narrator", dest: func(i *model.BookDropItem) any { return &i.Narrator }},
	{name: "chapters", dest: func(i *model.BookDropItem) any { return chaptersJSON{Dst: &i.Chapters} }},
}

// textArg is a TEXT[] argument for a NOT NULL column, where a nil slice
// would bind as NULL.
func textArg(v []string) any {
	if v == nil {
		return []string{}
	}
	return v
}

// bookDropExtracted is SetMetadata's SET list, $2 onward.
var bookDropExtracted, bookDropExtractedArgs = bookDropProjection.updateSet(2)

// bdCols is the projection rendered bare. Every bookdrop query either
// selects without aliasing the table or returns from an INSERT, and
// neither has an alias in scope.
var bdCols = bookDropProjection.returningList("bookdrop_items")

// Insert records a newly-discovered file. Returns the inserted row; if a row
// already exists for that path, returns (existing, ErrAlreadyExists).
var ErrAlreadyExists = errors.New("already exists")

func (r *BookDropRepo) Insert(ctx context.Context, path, format string, size int64) (model.BookDropItem, error) {
	id := db.NewID()
	// The INSERT's own column list stays outside the projection: it
	// names the insertable subset, which is a different membership
	// question, and the round-trip test guards it.
	q := `
		INSERT INTO bookdrop_items (id, path, file_size, format)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (path) DO NOTHING
		RETURNING ` + bdCols
	row := r.db.SQL.QueryRowContext(ctx, q, id, path, size, format)
	item, err := r.scanBookDrop(row)
	if errors.Is(err, ErrNotFound) {
		// ON CONFLICT DO NOTHING returned no rows — row already existed, fetch it.
		existing, gerr := r.GetByPath(ctx, path)
		if gerr != nil {
			return existing, gerr
		}
		return existing, ErrAlreadyExists
	}
	return item, err
}

func (r *BookDropRepo) GetByID(ctx context.Context, id string) (model.BookDropItem, error) {
	q := `SELECT ` + bdCols + ` FROM bookdrop_items WHERE id = $1`
	row := r.db.SQL.QueryRowContext(ctx, q, id)
	return r.scanBookDrop(row)
}

func (r *BookDropRepo) GetByPath(ctx context.Context, path string) (model.BookDropItem, error) {
	q := `SELECT ` + bdCols + ` FROM bookdrop_items WHERE path = $1`
	row := r.db.SQL.QueryRowContext(ctx, q, path)
	return r.scanBookDrop(row)
}

func (r *BookDropRepo) List(ctx context.Context) ([]model.BookDropItem, error) {
	rows, err := r.db.SQL.QueryContext(ctx, `
		SELECT `+bdCols+`
		FROM bookdrop_items
		ORDER BY discovered_at DESC
		LIMIT 500
	`)
	if err != nil {
		return nil, err
	}
	return collect(rows, nil, r.scanBookDrop)
}

func (r *BookDropRepo) SetState(ctx context.Context, id string, state model.BookDropState, progress int, errorMsg string) error {
	const q = `
		UPDATE bookdrop_items
		SET state = $2, progress = $3, error_msg = $4, updated_at = now()
		WHERE id = $1
	`
	_, err := r.db.SQL.ExecContext(ctx, q, id, string(state), progress, errorMsg)
	return err
}

// SetMetadata records what the worker read from the file and its sidecar
// and flips the item into 'ready' state. coverMime is empty when no cover
// was extracted.
func (r *BookDropRepo) SetMetadata(ctx context.Context, id string, em model.EditableMetadata, hasCover bool, coverMime string) error {
	q := `
		UPDATE bookdrop_items
		SET ` + bookDropExtracted + `,
		    state = 'ready', progress = 100, error_msg = '',
		    updated_at = now()
		WHERE id = $1
	`
	args := bind(bookDropExtractedArgs, &model.BookDropItem{EditableMetadata: em, HasCover: hasCover, CoverMime: coverMime})
	_, err := r.db.SQL.ExecContext(ctx, q, append([]any{id}, args...)...)
	return err
}

// SetCoverPresence flips has_cover + cover_mime for a row without
// otherwise touching state/progress. Used by the user-driven cover
// upload path (BookDropPutCover); ingest's SetMetadata already covers
// the worker-side path.
func (r *BookDropRepo) SetCoverPresence(ctx context.Context, id string, hasCover bool, coverMime string) error {
	const q = `
		UPDATE bookdrop_items
		SET has_cover = $2, cover_mime = $3, updated_at = now()
		WHERE id = $1
	`
	_, err := r.db.SQL.ExecContext(ctx, q, id, hasCover, coverMime)
	return err
}

// DeleteProcessed removes every bookdrop row in a terminal state
// ('imported' or 'rejected'). Returns the ids of the deleted rows so the
// caller can clean up any lingering cover files off-DB. Active-state rows
// (discovered/processing/ready/failed) are untouched — clearing those
// would drop in-flight work.
func (r *BookDropRepo) DeleteProcessed(ctx context.Context) ([]string, error) {
	rows, err := r.db.SQL.QueryContext(ctx, `
		DELETE FROM bookdrop_items
		WHERE state IN ('imported','rejected')
		RETURNING id
	`)
	if err != nil {
		return nil, err
	}
	return collect(rows, nil, func(s scanner) (string, error) {
		var id string
		err := s.Scan(&id)
		return id, err
	})
}

// ProcessingPaths returns the file paths of every row currently in 'processing'
// state. The wipe op needs this set to skip files an extractor is actively
// reading — deleting them mid-extract leaves a row stuck in 'processing'
// pointing at vanished bytes.
func (r *BookDropRepo) ProcessingPaths(ctx context.Context) ([]string, error) {
	rows, err := r.db.SQL.QueryContext(ctx, `
		SELECT path FROM bookdrop_items WHERE state = 'processing'
	`)
	if err != nil {
		return nil, err
	}
	return collect(rows, nil, func(s scanner) (string, error) {
		var p string
		err := s.Scan(&p)
		return p, err
	})
}

// ListNonProcessing returns id+path for every bookdrop row not in
// 'processing' state. Used by Wipe so the service layer can stat each
// path and decide which rows are now orphaned.
func (r *BookDropRepo) ListNonProcessing(ctx context.Context) ([]struct {
	ID   string
	Path string
}, error) {
	rows, err := r.db.SQL.QueryContext(ctx, `
		SELECT id, path FROM bookdrop_items WHERE state <> 'processing'
	`)
	if err != nil {
		return nil, err
	}
	return collect(rows, nil, func(s scanner) (struct {
		ID   string
		Path string
	}, error) {
		var row struct {
			ID   string
			Path string
		}
		err := s.Scan(&row.ID, &row.Path)
		return row, err
	})
}

// DeleteByID removes a single bookdrop row by id. Used by Wipe's orphan
// sweep — the service layer decides who to delete after stat'ing paths.
func (r *BookDropRepo) DeleteByID(ctx context.Context, id string) error {
	const q = `DELETE FROM bookdrop_items WHERE id = $1`
	_, err := r.db.SQL.ExecContext(ctx, q, id)
	return err
}

// MarkImported links the bookdrop item to the newly-created book row.
func (r *BookDropRepo) MarkImported(ctx context.Context, id, bookID string) error {
	const q = `
		UPDATE bookdrop_items
		SET state = 'imported', progress = 100, book_id = $2, updated_at = now()
		WHERE id = $1
	`
	_, err := r.db.SQL.ExecContext(ctx, q, id, bookID)
	return err
}

// scanBookDrop hydrates a sql row into the model shape. The
// destinations come from the projection, in the order it declares, and
// nothing happens after the Scan.
func (r *BookDropRepo) scanBookDrop(s scanner) (model.BookDropItem, error) {
	var item model.BookDropItem
	if err := bookDropProjection.scan(s, &item); err != nil {
		if dberr.IsNotFound(err) {
			return item, ErrNotFound
		}
		return item, err
	}
	return item, nil
}

// SetAudio writes the audiobook fields extracted at ingest. nil
// chapters writes SQL NULL so the UI can distinguish "no chapter
// metadata" from "empty chapter list". Approve carries these straight
// to the books row, removing the need for a re-extract pass post-Place.
func (r *BookDropRepo) SetAudio(
	ctx context.Context,
	itemID string,
	durationSeconds *int,
	narrator string,
	chapters []model.Chapter,
) error {
	var chaptersVal any
	if chapters != nil {
		b, err := json.Marshal(chapters)
		if err != nil {
			return fmt.Errorf("encode chapters: %w", err)
		}
		chaptersVal = string(b)
	}
	const q = `
		UPDATE bookdrop_items
		SET duration_seconds = $2, narrator = $3, chapters = $4,
		    updated_at = now()
		WHERE id = $1
	`
	return execOne(ctx, r.db.SQL, q, itemID, durationSeconds, narrator, chaptersVal)
}

// SetContentHash records the sha256 computed during ingest.
// []byte binds natively to BYTEA.
func (r *BookDropRepo) SetContentHash(ctx context.Context, itemID string, hash []byte) error {
	const q = `
		UPDATE bookdrop_items
		SET content_hash = $2, updated_at = now()
		WHERE id = $1
	`
	return execOne(ctx, r.db.SQL, q, itemID, hash)
}
