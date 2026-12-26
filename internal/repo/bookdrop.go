// SPDX-License-Identifier: AGPL-3.0-or-later

package repo

import (
	"context"
	"encoding/json"
	"errors"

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
// statement (MarkReady). Every other write patches a few columns and names
// them inline.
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
	{name: "duration_seconds", dest: func(i *model.BookDropItem) any { return &i.DurationSeconds }, arg: func(i *model.BookDropItem) any { return i.DurationSeconds }},
	{name: "narrator", dest: func(i *model.BookDropItem) any { return &i.Narrator }, arg: func(i *model.BookDropItem) any { return i.Narrator }},
	{name: "chapters", dest: func(i *model.BookDropItem) any { return chaptersJSON{Dst: &i.Chapters} }, arg: func(i *model.BookDropItem) any { return chaptersArg(i.Chapters) }},
}

// textArg is a TEXT[] argument for a NOT NULL column, where a nil slice
// would bind as NULL.
func textArg(v []string) any {
	if v == nil {
		return []string{}
	}
	return v
}

// chaptersArg writes SQL NULL for nil so the UI can distinguish "no
// chapter metadata" from "empty chapter list".
func chaptersArg(chapters []model.Chapter) any {
	if chapters == nil {
		return nil
	}
	b, _ := json.Marshal(chapters) // a NaN offset leaves "", which the JSONB column refuses
	return string(b)
}

// bookDropExtracted is MarkReady's SET list, after write's own three.
var bookDropExtracted, bookDropExtractedArgs = bookDropProjection.updateSet(4)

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

// Transition moves an item along t if it is still in one of the states t
// leaves from, and reports whether it moved. An id with no row is
// ErrNotFound.
func (r *BookDropRepo) Transition(ctx context.Context, id string, t model.BookDropTransition, progress int, errorMsg string) (bool, error) {
	return r.write(ctx, id, t, `progress = $4, error_msg = $5`, progress, errorMsg)
}

// MarkReady records everything ingest learned about item's file and hands
// it over for review, in one write: a reader that sees 'ready' sees the
// audio fields too. It reports whether the item moved, as Transition does,
// and writes nothing when it did not.
func (r *BookDropRepo) MarkReady(ctx context.Context, item model.BookDropItem) (bool, error) {
	return r.write(ctx, item.ID, model.BookDropExtracted,
		bookDropExtracted+`, progress = 100, error_msg = ''`, bind(bookDropExtractedArgs, &item)...)
}

// MarkImported links the item to the book it became, and reports whether
// the item moved.
func (r *BookDropRepo) MarkImported(ctx context.Context, id, bookID string) (bool, error) {
	return r.write(ctx, id, model.BookDropImport, `progress = 100, book_id = $4`, bookID)
}

// write is the only statement that sets the state column after Insert:
// $1 the item, $2 the destination, $3 the states t may leave from, and
// set's own placeholders from $4.
func (r *BookDropRepo) write(ctx context.Context, id string, t model.BookDropTransition, set string, args ...any) (bool, error) {
	from := make([]string, len(t.From))
	for i, s := range t.From {
		from[i] = string(s)
	}
	res, err := r.db.SQL.ExecContext(ctx, `
		UPDATE bookdrop_items
		SET state = $2, updated_at = now(), `+set+`
		WHERE id = $1 AND state = ANY($3::text[])
	`, append([]any{id, string(t.To), from}, args...)...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n > 0 {
		return n > 0, err
	}
	// Refused, or never there: only the second is an error.
	_, err = r.GetByID(ctx, id)
	return false, err
}

// SetCoverPresence flips has_cover + cover_mime for a row without
// otherwise touching state/progress. Used by the user-driven cover
// upload path (BookDropPutCover); ingest's MarkReady already covers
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

// ListStranded returns the ids of items a worker still owes a conclusion:
// queued or mid-read. All of them, unlike List, whose cap could push old
// ones out of a boot's reach.
func (r *BookDropRepo) ListStranded(ctx context.Context) ([]string, error) {
	rows, err := r.db.SQL.QueryContext(ctx, `
		SELECT id FROM bookdrop_items
		WHERE state IN ('discovered','processing')
		ORDER BY discovered_at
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
