// SPDX-License-Identifier: AGPL-3.0-or-later

package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/blackforge/embookshelf/internal/db"
	"github.com/blackforge/embookshelf/internal/db/dberr"
	"github.com/blackforge/embookshelf/internal/model"
)

// ErrShelfSlugTaken is returned when a user tries to create a second shelf
// with the same slug they already have.
var ErrShelfSlugTaken = errors.New("shelf slug already exists for this user")

type ShelfRepo struct {
	db *db.DB
}

func NewShelfRepo(d *db.DB) *ShelfRepo {
	return &ShelfRepo{db: d}
}

// shelfProjection is the shelves row, declared once. Two entries are
// computed rather than stored: book_count keeps the count cheap for
// regular shelves by pulling it from shelf_books (smart shelves return 0
// and the service fills in the live count via CountForSmartShelf), and
// owner_name is blank by default so own-only queries pay for no join.
var shelfProjection = projection[model.Shelf]{
	{name: "id", dest: func(s *model.Shelf) any { return &s.ID }},
	{name: "user_id", dest: func(s *model.Shelf) any { return &s.UserID }},
	{name: "name", dest: func(s *model.Shelf) any { return &s.Name }},
	{name: "slug", dest: func(s *model.Shelf) any { return &s.Slug }},
	{name: "accent", dest: func(s *model.Shelf) any { return &s.Accent }},
	{name: "icon", dest: func(s *model.Shelf) any { return &s.Icon }},
	{name: "created_at", dest: func(s *model.Shelf) any { return &s.CreatedAt }},
	{name: "is_smart", dest: func(s *model.Shelf) any { return &s.IsSmart }},
	{name: "rule", dest: func(s *model.Shelf) any { return shelfRuleJSON{Dst: &s.Rule} }},
	{name: "is_public", dest: func(s *model.Shelf) any { return &s.IsPublic }},
	{
		name: "book_count",
		expr: `CASE WHEN ` + aliasToken + `.is_smart THEN 0 ` +
			`ELSE (SELECT count(*) FROM shelf_books sb WHERE sb.shelf_id = ` + aliasToken + `.id) END AS book_count`,
		dest: func(s *model.Shelf) any { return &s.BookCount },
	},
	{name: "owner_name", expr: `'' AS owner_name`, dest: func(s *model.Shelf) any { return &s.OwnerName }},
}

// shelfCols is the projection rendered for queries aliasing shelves as s.
var shelfCols = shelfProjection.selectList("s")

// shelfColsReturning is the same projection for INSERT/UPDATE ...
// RETURNING clauses, which have no alias in scope and reference columns
// on the target table directly.
var shelfColsReturning = shelfProjection.returningList("shelves")

func (r *ShelfRepo) ListForUser(ctx context.Context, userID string) ([]model.Shelf, error) {
	q := `
		SELECT ` + shelfCols + `
		FROM shelves s
		WHERE s.user_id = $1
		ORDER BY s.is_smart ASC, s.created_at ASC
	`
	rows, err := r.db.SQL.QueryContext(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	return collect(rows, nil, r.scanShelf)
}

func (r *ShelfRepo) GetBySlugForUser(ctx context.Context, userID, slug string) (model.Shelf, error) {
	q := `
		SELECT ` + shelfCols + `
		FROM shelves s
		WHERE s.user_id = $1 AND s.slug = $2
	`
	row := r.db.SQL.QueryRowContext(ctx, q, userID, slug)
	return r.scanShelf(row)
}

// CountForSmartShelf runs the rule as a COUNT(*) so the sidebar can show
// the live membership size without materializing every matching book.
func (r *ShelfRepo) CountForSmartShelf(ctx context.Context, userID string, rule *model.ShelfRule) (int, error) {
	compiled, err := compileRule(rule, 2) // $1 is userID for the progress join
	if err != nil {
		return 0, err
	}
	args := append([]any{userID}, compiled.args...)
	query := `
		SELECT COUNT(*)
		` + bookFromPG + `
		WHERE b.deleted_at IS NULL
	`
	if compiled.where != "" {
		query += " AND (" + compiled.where + ")"
	}
	var n int
	if err := r.db.SQL.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// Create inserts a new shelf. For regular shelves, rule must be nil; for
// smart shelves it must be non-nil and already validated by the service.
// Generates a URL-safe slug from the name and appends -N on collision
// until unique.
func (r *ShelfRepo) Create(ctx context.Context, userID, name, accent, icon string, rule *model.ShelfRule) (model.Shelf, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return model.Shelf{}, errors.New("name is required")
	}
	if accent == "" {
		accent = "accent"
	}
	if icon == "" {
		icon = "library"
	}
	baseSlug := slugify(name)
	if baseSlug == "" {
		baseSlug = "shelf"
	}

	isSmart := rule != nil
	var ruleJSON []byte
	if isSmart {
		j, err := json.Marshal(rule)
		if err != nil {
			return model.Shelf{}, fmt.Errorf("marshal rule: %w", err)
		}
		ruleJSON = j
	}

	id := db.NewID()
	q := `
		INSERT INTO shelves (id, user_id, name, slug, accent, icon, is_smart, rule)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (user_id, slug) DO NOTHING
		RETURNING ` + shelfColsReturning

	for attempt := 0; attempt < 50; attempt++ {
		slug := baseSlug
		if attempt > 0 {
			slug = fmt.Sprintf("%s-%d", baseSlug, attempt+1)
		}
		row := r.db.SQL.QueryRowContext(ctx, q,
			id, userID, name, slug, accent, icon, isSmart, nullOrJSON(ruleJSON))
		s, err := r.scanShelf(row)
		// scanShelf maps sql.ErrNoRows → repo.ErrNotFound. Empty
		// RETURNING after `ON CONFLICT DO NOTHING` lands here, so
		// match the wrapped sentinel — `dberr.IsNotFound` only sees
		// raw sql.ErrNoRows and would loop-end early.
		if errors.Is(err, ErrNotFound) {
			// Collision on (user_id, slug) — generate a new ID for the next attempt
			id = db.NewID()
			continue
		}
		return s, err
	}
	return model.Shelf{}, ErrShelfSlugTaken
}

// Update edits a shelf's name, accent, or rule. Nil pointers are
// untouched. Converting a regular shelf to smart or vice-versa is
// intentionally not supported — shelf_books membership and smart rules
// don't coexist cleanly, so the right action is delete + re-create.
func (r *ShelfRepo) Update(ctx context.Context, userID, slug string, name, accent, icon *string, rule *model.ShelfRule, ruleChanged bool) (model.Shelf, error) {
	// Pre-check so we can reject name→empty and smart→regular edits
	// before building a dynamic UPDATE.
	cur, err := r.GetBySlugForUser(ctx, userID, slug)
	if err != nil {
		return model.Shelf{}, err
	}

	var (
		sets []string
		args = []any{userID, slug}
	)
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if trimmed == "" {
			return model.Shelf{}, errors.New("name cannot be empty")
		}
		args = append(args, trimmed)
		sets = append(sets, fmt.Sprintf("name = $%d", len(args)))
	}
	if accent != nil {
		args = append(args, strings.TrimSpace(*accent))
		sets = append(sets, fmt.Sprintf("accent = $%d", len(args)))
	}
	if icon != nil {
		trimmed := strings.TrimSpace(*icon)
		if trimmed == "" {
			return model.Shelf{}, errors.New("icon cannot be empty")
		}
		args = append(args, trimmed)
		sets = append(sets, fmt.Sprintf("icon = $%d", len(args)))
	}
	if ruleChanged {
		if !cur.IsSmart {
			return model.Shelf{}, errors.New("cannot assign a rule to a regular shelf")
		}
		if rule == nil {
			return model.Shelf{}, errors.New("smart shelf requires a rule")
		}
		j, err := json.Marshal(rule)
		if err != nil {
			return model.Shelf{}, fmt.Errorf("marshal rule: %w", err)
		}
		args = append(args, string(j))
		sets = append(sets, fmt.Sprintf("rule = $%d::jsonb", len(args)))
	}
	if len(sets) == 0 {
		return cur, nil
	}
	query := `
		UPDATE shelves
		SET ` + strings.Join(sets, ", ") + `
		WHERE user_id = $1 AND slug = $2
	`
	if _, err := r.db.SQL.ExecContext(ctx, query, args...); err != nil {
		return model.Shelf{}, err
	}
	// Re-fetch via GetBySlugForUser so we consistently compute book_count
	// through the same CASE expression. Cheaper than wrestling with a
	// RETURNING list that can't reference the `s` alias shelfCols uses.
	return r.GetBySlugForUser(ctx, userID, slug)
}

func (r *ShelfRepo) Delete(ctx context.Context, userID, slug string) error {
	const q = `DELETE FROM shelves WHERE user_id = $1 AND slug = $2`
	return execOne(ctx, r.db.SQL, q, userID, slug)
}

// AddBook links a book to one of the user's regular shelves. Returns
// ErrSmartShelfImmutable when the target is a smart shelf — membership
// there is derived from the rule.
var ErrSmartShelfImmutable = errors.New("smart shelves do not accept manual book additions")

func (r *ShelfRepo) AddBook(ctx context.Context, userID, slug, bookID string) error {
	sh, err := r.GetBySlugForUser(ctx, userID, slug)
	if err != nil {
		return err
	}
	if sh.IsSmart {
		return ErrSmartShelfImmutable
	}
	const q = `
		INSERT INTO shelf_books (shelf_id, book_id)
		VALUES ($1, $2)
		ON CONFLICT DO NOTHING
	`
	// Deliberately not execOne: ON CONFLICT DO NOTHING makes zero
	// affected rows the success case, not a missing row.
	_, err = r.db.SQL.ExecContext(ctx, q, sh.ID, bookID)
	return err
}

func (r *ShelfRepo) RemoveBook(ctx context.Context, userID, slug, bookID string) error {
	sh, err := r.GetBySlugForUser(ctx, userID, slug)
	if err != nil {
		return err
	}
	if sh.IsSmart {
		return ErrSmartShelfImmutable
	}
	const q = `
		DELETE FROM shelf_books
		WHERE shelf_id = $1 AND book_id = $2
	`
	_, err = r.db.SQL.ExecContext(ctx, q, sh.ID, bookID)
	return err
}

// ShelfSlugsForBook returns the addresses of the user's regular shelves that
// contain a book. Smart shelves are deliberately excluded — a book's
// "is it in this smart shelf" relationship is query-time, not stored.
func (r *ShelfRepo) ShelfSlugsForBook(ctx context.Context, userID, bookID string) ([]string, error) {
	const q = `
		SELECT s.slug, s.is_public
		FROM shelf_books sb
		JOIN shelves s ON s.id = sb.shelf_id
		WHERE s.user_id = $1 AND sb.book_id = $2 AND s.is_smart = false
	`
	rows, err := r.db.SQL.QueryContext(ctx, q, userID, bookID)
	if err != nil {
		return nil, err
	}
	return collect(rows, nil, func(row scanner) (string, error) {
		var s model.Shelf
		err := row.Scan(&s.Slug, &s.IsPublic)
		return s.Address(), err
	})
}

func (r *ShelfRepo) scanShelf(s scanner) (model.Shelf, error) {
	var sh model.Shelf
	if err := shelfProjection.scan(s, &sh); err != nil {
		if dberr.IsNotFound(err) {
			return sh, ErrNotFound
		}
		return sh, err
	}
	return sh, nil
}

// nullOrJSON returns nil for missing rules (so the column stays NULL) and
// the raw JSON bytes otherwise.
func nullOrJSON(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

// slugify turns a shelf name into a URL-safe slug. Keeps a-z0-9, collapses
// whitespace and punctuation to single hyphens, trims leading/trailing '-'.
func slugify(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	b.Grow(len(s))
	prevDash := true
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		default:
			if !prevDash {
				b.WriteRune('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// -----------------------------------------------------------------------------
// Rule compiler — turns a validated model.ShelfRule into a SQL WHERE
// fragment + args. Called by the book listing and by the count query.

type compiledRule struct {
	where string
	args  []any
}

func compileRule(r *model.ShelfRule, startArg int) (compiledRule, error) {
	if r == nil || len(r.Predicates) == 0 {
		// Empty rule → match nothing. `FALSE` is cleaner than dropping the
		// clause (caller wants the rule to behave like a restrictive filter).
		return compiledRule{where: "FALSE"}, nil
	}

	parts := make([]string, 0, len(r.Predicates))
	args := make([]any, 0, len(r.Predicates))
	arg := startArg

	for _, p := range r.Predicates {
		frag, ps, err := compilePredicate(p, arg)
		if err != nil {
			return compiledRule{}, err
		}
		parts = append(parts, frag)
		args = append(args, ps...)
		arg += len(ps)
	}

	combiner := " AND "
	if r.Match == model.RuleMatchAny {
		combiner = " OR "
	}
	return compiledRule{where: strings.Join(parts, combiner), args: args}, nil
}

// compilePredicate maps one predicate to a SQL fragment plus its bound
// args. Column names are hardcoded — user input never reaches an
// identifier slot, so SQL injection is structurally impossible.
func compilePredicate(p model.ShelfPredicate, arg int) (string, []any, error) {
	switch p.Field {
	case model.RuleFieldTitle:
		return compileStringPredicate("b.title", p, arg)
	case model.RuleFieldAuthor:
		return compileStringPredicate("b.author", p, arg)
	case model.RuleFieldFormat:
		return compileStringPredicate("b.format", p, arg)
	case model.RuleFieldSeries:
		return compileStringPredicate("COALESCE(b.series,'')", p, arg)
	case model.RuleFieldYear:
		return compileIntPredicate("b.year", p, arg)
	case model.RuleFieldRating:
		return compileIntPredicate("b.rating", p, arg)
	case model.RuleFieldTags:
		if p.Op != model.OpContains {
			return "", nil, fmt.Errorf("%w: tags supports only contains", model.ErrInvalidRule)
		}
		v, ok := p.Value.(string)
		if !ok {
			return "", nil, fmt.Errorf("%w: tags contains expects a string", model.ErrInvalidRule)
		}
		return fmt.Sprintf("$%d = ANY(b.tags)", arg), []any{v}, nil
	case model.RuleFieldProgress:
		pct, err := p.FloatValue()
		if err != nil {
			return "", nil, err
		}
		// Convert the 0..1 wire value to the 0..100 int the column stores.
		intPct := int(pct*100 + 0.5)
		op, err := sqlOp(p.Op)
		if err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("COALESCE(ubp.progress, 0) %s $%d", op, arg), []any{intPct}, nil
	}
	return "", nil, fmt.Errorf("%w: unknown field %q", model.ErrInvalidRule, p.Field)
}

// likeText escapes what somebody typed so that LIKE and ILIKE look for
// those characters: %, _ and \ are pattern syntax there.
func likeText(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func compileStringPredicate(column string, p model.ShelfPredicate, arg int) (string, []any, error) {
	v, ok := p.Value.(string)
	if !ok {
		return "", nil, fmt.Errorf("%w: %q expects a string", model.ErrInvalidRule, p.Field)
	}
	switch p.Op {
	case model.OpEq:
		return fmt.Sprintf("%s = $%d", column, arg), []any{v}, nil
	case model.OpNe:
		return fmt.Sprintf("%s <> $%d", column, arg), []any{v}, nil
	case model.OpContains:
		return fmt.Sprintf("%s ILIKE $%d", column, arg), []any{"%" + likeText(v) + "%"}, nil
	case model.OpStartsWith:
		return fmt.Sprintf("%s ILIKE $%d", column, arg), []any{likeText(v) + "%"}, nil
	}
	return "", nil, fmt.Errorf("%w: op %q not valid for %q", model.ErrInvalidRule, p.Op, p.Field)
}

func compileIntPredicate(column string, p model.ShelfPredicate, arg int) (string, []any, error) {
	n, err := p.IntValue()
	if err != nil {
		return "", nil, err
	}
	op, err := sqlOp(p.Op)
	if err != nil {
		return "", nil, err
	}
	return fmt.Sprintf("%s %s $%d", column, op, arg), []any{n}, nil
}

func sqlOp(op model.RuleOp) (string, error) {
	switch op {
	case model.OpEq:
		return "=", nil
	case model.OpNe:
		return "<>", nil
	case model.OpLt:
		return "<", nil
	case model.OpLte:
		return "<=", nil
	case model.OpGt:
		return ">", nil
	case model.OpGte:
		return ">=", nil
	}
	return "", fmt.Errorf("%w: op %q not a comparison operator", model.ErrInvalidRule, op)
}

// unshelvedBy is the Unshelved test over books b: on none of the regular
// non-system shelves of the user bound to $arg. Smart shelves are ignored
// (membership is query-time, not stored), and `reading`/`finished` are
// excluded — they auto-populate from progress, not curation. Hits
// idx_shelf_books_book.
func unshelvedBy(arg int) string {
	return fmt.Sprintf(`NOT EXISTS (
		SELECT 1 FROM shelf_books sb
		JOIN shelves s ON s.id = sb.shelf_id
		WHERE sb.book_id = b.id
		  AND s.user_id = $%d
		  AND s.is_smart = false
		  AND s.slug NOT IN ('reading','finished')
	)`, arg)
}

// CountUnshelvedForUser counts the user's books that pass unshelvedBy.
func (r *ShelfRepo) CountUnshelvedForUser(ctx context.Context, userID string) (int, error) {
	q := `
		SELECT COUNT(*)
		FROM books b
		WHERE b.deleted_at IS NULL AND ` + unshelvedBy(1)
	var n int
	if err := r.db.SQL.QueryRowContext(ctx, q, userID).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// shelfColsVisible is the same projection with owner_name filled in for
// public shelves the viewer doesn't own (LEFT JOIN users so private rows
// still match without paying the join cost). $1 is bound to userID. Only
// the one entry changes, so scanShelf reads rows from either form.
var shelfColsVisible = shelfProjection.with("owner_name",
	`CASE WHEN `+aliasToken+`.user_id = $1 THEN '' `+
		`ELSE COALESCE(NULLIF(u.name, ''), u.email, '') END AS owner_name`,
).selectList("s")

// ListVisibleToUser returns the user's own shelves plus every public
// shelf in the system. Own shelves come first; public ones land after,
// ordered by creation date — same shape sidebar UI expects.
func (r *ShelfRepo) ListVisibleToUser(ctx context.Context, userID string) ([]model.Shelf, error) {
	q := `
		SELECT ` + shelfColsVisible + `
		FROM shelves s
		LEFT JOIN users u ON u.id = s.user_id
		WHERE s.user_id = $1 OR s.is_public = true
		ORDER BY (s.user_id = $1) DESC, s.is_smart ASC, s.created_at ASC
	`
	rows, err := r.db.SQL.QueryContext(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	return collect(rows, nil, r.scanShelf)
}

// GetPublicBySlug looks up a shelf by its public-namespace slug. Used by
// the read-only viewer paths that resolve `public:<slug>`. Returns
// ErrNotFound when the slug doesn't exist or the shelf is not public.
func (r *ShelfRepo) GetPublicBySlug(ctx context.Context, slug string) (model.Shelf, error) {
	q := `
		SELECT ` + shelfCols + `
		FROM shelves s
		WHERE s.slug = $1 AND s.is_public = true
	`
	row := r.db.SQL.QueryRowContext(ctx, q, slug)
	return r.scanShelf(row)
}

// SetPublic flips a shelf's is_public flag, scoped to the owner. Returns
// ErrNotFound when the slug doesn't belong to userID. The caller is
// responsible for the role check (admin-only); the repo enforces
// ownership only. Smart shelves are rejected by a CHECK constraint at
// the SQL layer, and explicitly here so the caller gets a clear error.
func (r *ShelfRepo) SetPublic(ctx context.Context, userID, slug string, public bool) (model.Shelf, error) {
	cur, err := r.GetBySlugForUser(ctx, userID, slug)
	if err != nil {
		return model.Shelf{}, err
	}
	if public && cur.IsSmart {
		return model.Shelf{}, errors.New("smart shelves cannot be public")
	}
	if cur.IsPublic == public {
		return cur, nil // idempotent
	}
	const q = `
		UPDATE shelves SET is_public = $3
		WHERE user_id = $1 AND slug = $2
	`
	if _, err := r.db.SQL.ExecContext(ctx, q, userID, slug, public); err != nil {
		return model.Shelf{}, err
	}
	return r.GetBySlugForUser(ctx, userID, slug)
}

// UnpublishAllForOwner flips every is_public shelf belonging to userID
// back to private. Returns the slugs that were affected so callers can
// emit one removed-broadcast per shelf. Used when an admin is demoted
// to a regular user — they lose authority to keep shelves shared.
func (r *ShelfRepo) UnpublishAllForOwner(ctx context.Context, userID string) ([]string, error) {
	const q = `
		UPDATE shelves SET is_public = false
		WHERE user_id = $1 AND is_public = true
		RETURNING slug
	`
	rows, err := r.db.SQL.QueryContext(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	return collect(rows, nil, func(row scanner) (string, error) {
		var s string
		err := row.Scan(&s)
		return s, err
	})
}

// SuggestShelf is the slim shape returned by SearchSuggest for the
// autocomplete surfaces. Slug is the shelf's address.
type SuggestShelf struct {
	Slug   string
	Name   string
	Accent string
}

// SearchSuggest returns the user's shelves whose name matches `q`. Used by
// the global command palette; per-user scoping is enforced via the
// user_id WHERE clause.
func (r *ShelfRepo) SearchSuggest(ctx context.Context, userID, q string, limit int) ([]SuggestShelf, error) {
	const query = `
		SELECT s.slug, s.is_public, s.name, s.accent
		FROM shelves s
		WHERE s.user_id = $1
		  AND s.name ILIKE '%' || $2 || '%'
		ORDER BY s.name ASC
		LIMIT $3
	`
	rows, err := r.db.SQL.QueryContext(ctx, query, userID, likeText(q), limit)
	if err != nil {
		return nil, err
	}
	return collect(rows, nil, func(row scanner) (SuggestShelf, error) {
		var s model.Shelf
		err := row.Scan(&s.Slug, &s.IsPublic, &s.Name, &s.Accent)
		return SuggestShelf{Slug: s.Address(), Name: s.Name, Accent: s.Accent}, err
	})
}

// ensure *sql.Rows satisfies scanner at compile time (collect relies on it).
var _ scanner = (*sql.Rows)(nil)
