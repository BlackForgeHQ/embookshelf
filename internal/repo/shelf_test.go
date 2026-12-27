// SPDX-License-Identifier: AGPL-3.0-or-later

package repo_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/repo/repotest"
)

// TestUnshelvedFilter exercises the SQL semantics of the "Unshelved"
// virtual view:
//
//   - book on a regular shelf → excluded
//   - book on a smart shelf only → still counts as unshelved (smart-shelf
//     membership is query-time, not stored)
//   - book on the system `reading`/`finished` shelves only → still
//     counts as unshelved (those auto-populate from progress, not curation)
//   - book on no shelves → unshelved
//
// Covers both BookRepo.Search(...Unshelved=true) and
// ShelfRepo.CountUnshelvedForUser, since the count and the list must
// agree on membership.
func TestUnshelvedFilter(t *testing.T) {
	d := repotest.New(t)
	ur := repo.NewUserRepo(d)
	lr := repo.NewLibraryRepo(d)
	br := repo.NewBookRepo(d)
	sr := repo.NewShelfRepo(d)
	ctx := context.Background()

	alice, err := ur.Create(ctx, "alice@example.com", "Alice", "alice-hash", model.RoleUser)
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := ur.Create(ctx, "bob@example.com", "Bob", "bob-hash", model.RoleUser)
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}

	lib, err := lr.CreateLibrary(ctx, "Lib", "lib", "/tmp/lib", nil)
	if err != nil {
		t.Fatalf("create library: %v", err)
	}

	mkBook := func(title string) model.Book {
		b, err := br.Create(ctx, model.Book{
			LibraryID: lib.ID,
			Title:     title,
			Format:    "EPUB",
		})
		if err != nil {
			t.Fatalf("create book %q: %v", title, err)
		}
		return b
	}

	onRegularShelf := mkBook("On Regular Shelf")
	onSmartShelfOnly := mkBook("On Smart Shelf Only")
	onReadingOnly := mkBook("On Reading Only")
	onFinishedOnly := mkBook("On Finished Only")
	completelyUnshelved := mkBook("Completely Unshelved")
	bobOnly := mkBook("Bob Shelved")

	// Alice's regular shelf with one book on it.
	favs, err := sr.Create(ctx, alice.ID, "Favourites", "accent", "library", nil)
	if err != nil {
		t.Fatalf("create favourites: %v", err)
	}
	if err := sr.AddBook(ctx, alice.ID, favs.Slug, onRegularShelf.ID); err != nil {
		t.Fatalf("add to favourites: %v", err)
	}

	// Alice's smart shelf — membership is rule-driven, never stored
	// in shelf_books. Books matching the rule must NOT be considered
	// shelved.
	rule := &model.ShelfRule{
		Match: model.RuleMatchAll,
		Predicates: []model.ShelfPredicate{{
			Field: model.RuleFieldTitle,
			Op:    model.OpEq,
			Value: onSmartShelfOnly.Title,
		}},
	}
	if _, err := sr.Create(ctx, alice.ID, "Smart", "accent", "sparkles", rule); err != nil {
		t.Fatalf("create smart shelf: %v", err)
	}

	// System shelves: insert directly with reserved slugs. These
	// auto-populate from progress and are excluded from the
	// "shelved" test.
	reading, err := sr.Create(ctx, alice.ID, "Reading", "accent", "book-open", nil)
	if err != nil {
		t.Fatalf("create reading: %v", err)
	}
	// The Create helper slugifies "Reading" to "reading", which is
	// exactly what we want.
	if reading.Slug != "reading" {
		t.Fatalf("reading slug = %q, want %q", reading.Slug, "reading")
	}
	if err := sr.AddBook(ctx, alice.ID, "reading", onReadingOnly.ID); err != nil {
		t.Fatalf("add to reading: %v", err)
	}
	finished, err := sr.Create(ctx, alice.ID, "Finished", "accent", "check-circle-2", nil)
	if err != nil {
		t.Fatalf("create finished: %v", err)
	}
	if finished.Slug != "finished" {
		t.Fatalf("finished slug = %q, want %q", finished.Slug, "finished")
	}
	if err := sr.AddBook(ctx, alice.ID, "finished", onFinishedOnly.ID); err != nil {
		t.Fatalf("add to finished: %v", err)
	}

	// Bob shelves bobOnly so we can verify per-user scoping: the
	// same book should still be unshelved for Alice.
	bobShelf, err := sr.Create(ctx, bob.ID, "Bob Shelf", "accent", "library", nil)
	if err != nil {
		t.Fatalf("create bob shelf: %v", err)
	}
	if err := sr.AddBook(ctx, bob.ID, bobShelf.Slug, bobOnly.ID); err != nil {
		t.Fatalf("add to bob shelf: %v", err)
	}

	gotBooks, _, err := br.Search(ctx, alice.ID, "", model.SearchParams{Unshelved: true})
	if err != nil {
		t.Fatalf("Search unshelved: %v", err)
	}

	gotIDs := map[string]bool{}
	for _, b := range gotBooks {
		gotIDs[b.ID] = true
	}

	wantUnshelved := []model.Book{
		onSmartShelfOnly,
		onReadingOnly,
		onFinishedOnly,
		completelyUnshelved,
		bobOnly,
	}
	for _, b := range wantUnshelved {
		if !gotIDs[b.ID] {
			t.Errorf("expected %q (id=%s) in unshelved list, got %d total", b.Title, b.ID, len(gotBooks))
		}
	}
	if gotIDs[onRegularShelf.ID] {
		t.Errorf("book on regular shelf must not appear in unshelved list")
	}

	gotCount, err := sr.CountUnshelvedForUser(ctx, alice.ID)
	if err != nil {
		t.Fatalf("CountUnshelvedForUser: %v", err)
	}
	if gotCount != len(wantUnshelved) {
		t.Errorf("CountUnshelvedForUser = %d, want %d", gotCount, len(wantUnshelved))
	}

	// Per-user scoping: Bob has shelved bobOnly, so Bob's
	// unshelved set must NOT include it.
	bobCount, err := sr.CountUnshelvedForUser(ctx, bob.ID)
	if err != nil {
		t.Fatalf("CountUnshelvedForUser(bob): %v", err)
	}
	// Bob has shelved exactly one of the six books, so the rest
	// (5) are unshelved for him.
	if bobCount != 5 {
		t.Errorf("Bob's unshelved count = %d, want 5", bobCount)
	}
}

// TestShelfUpdateIcon guards against a positional-arg regression in the
// SQLite UPDATE: SET clauses bind earlier `?` than the WHERE, so the
// builder must append the WHERE values last. Postgres uses $N and is
// indifferent to order, but exercising both keeps the behaviour pinned.
func TestShelfUpdateIcon(t *testing.T) {
	d := repotest.New(t)
	ur := repo.NewUserRepo(d)
	sr := repo.NewShelfRepo(d)
	ctx := context.Background()

	alice, err := ur.Create(ctx, "alice@example.com", "Alice", "alice-hash", model.RoleUser)
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	created, err := sr.Create(ctx, alice.ID, "Favourites", "accent", "library", nil)
	if err != nil {
		t.Fatalf("create shelf: %v", err)
	}

	nextIcon := "circle-check"
	updated, err := sr.Update(ctx, alice.ID, created.Slug, nil, nil, &nextIcon, nil, false)
	if err != nil {
		t.Fatalf("update icon: %v", err)
	}
	if updated.Icon != nextIcon {
		t.Errorf("icon after update = %q, want %q", updated.Icon, nextIcon)
	}

	fresh, err := sr.GetBySlugForUser(ctx, alice.ID, created.Slug)
	if err != nil {
		t.Fatalf("re-fetch: %v", err)
	}
	if fresh.Icon != nextIcon {
		t.Errorf("icon persisted = %q, want %q", fresh.Icon, nextIcon)
	}
}

// TestSearchNarrowsByShelf — a shelf is one more filter on the one listing,
// so everything else about the listing holds on it: the other filters, the
// sorts, a stable order on ties, the window and the true total. Each kind of
// shelf used to have its own query, and none of them did all of that.
func TestSearchNarrowsByShelf(t *testing.T) {
	d := repotest.New(t)
	ctx := context.Background()
	br, sr := repo.NewBookRepo(d), repo.NewShelfRepo(d)

	user := func(email string) model.User {
		u, err := repo.NewUserRepo(d).Create(ctx, email, email, "hash", model.RoleUser)
		if err != nil {
			t.Fatalf("create user: %v", err)
		}
		return u
	}
	alice, bob := user("alice@example.com"), user("bob@example.com")

	add := func(lib model.Library, title, format string) model.Book {
		b, err := br.Create(ctx, model.Book{LibraryID: lib.ID, Title: title, Author: "Same", Format: format, Rating: 3})
		if err != nil {
			t.Fatalf("create book: %v", err)
		}
		return b
	}
	library := func(slug string) model.Library {
		l, err := repo.NewLibraryRepo(d).CreateLibrary(ctx, slug, slug, "/tmp/"+slug, nil)
		if err != nil {
			t.Fatalf("create library: %v", err)
		}
		return l
	}
	home, away := library("home"), library("away")
	a, b, c := add(home, "Alpha", "EPUB"), add(home, "Beta", "PDF"), add(away, "Gamma", "EPUB")
	add(home, "Delta", "PDF")

	shelf := func(name string, rule *model.ShelfRule, books ...model.Book) model.Shelf {
		sh, err := sr.Create(ctx, alice.ID, name, "accent", "library", rule)
		if err != nil {
			t.Fatalf("create shelf: %v", err)
		}
		for _, bk := range books {
			if err := sr.AddBook(ctx, alice.ID, sh.Slug, bk.ID); err != nil {
				t.Fatalf("add book: %v", err)
			}
		}
		return sh
	}
	// Shelved in this order, so by when they were added it is c, b, a.
	regular := shelf("Regular", nil, a, b, c)
	smart := shelf("Smart", &model.ShelfRule{Match: model.RuleMatchAny, Predicates: []model.ShelfPredicate{
		{Field: model.RuleFieldTitle, Op: model.OpEq, Value: "Alpha"},
		{Field: model.RuleFieldTitle, Op: model.OpEq, Value: "Beta"},
		{Field: model.RuleFieldTitle, Op: model.OpEq, Value: "Gamma"},
	}})
	empty := shelf("Empty rule", &model.ShelfRule{})

	for _, tc := range []struct {
		name    string
		viewer  string
		library string
		p       model.SearchParams
		want    string
		total   int
	}{
		{"regular, as shelved", alice.ID, "", model.SearchParams{Shelf: &regular}, "Gamma Beta Alpha", 3},
		{"regular, seen by another user", bob.ID, "", model.SearchParams{Shelf: &regular, Sort: "title"}, "Alpha Beta Gamma", 3},
		{"smart, newest first", alice.ID, "", model.SearchParams{Shelf: &smart}, "Gamma Beta Alpha", 3},
		{"smart without a rule", alice.ID, "", model.SearchParams{Shelf: &empty}, "", 0},
		{"format", alice.ID, "", model.SearchParams{Shelf: &regular, Format: []string{"PDF"}}, "Beta", 1},
		{"format on a smart shelf", alice.ID, "", model.SearchParams{Shelf: &smart, Format: []string{"PDF"}}, "Beta", 1},
		{"library", alice.ID, "home", model.SearchParams{Shelf: &regular, Sort: "title"}, "Alpha Beta", 2},
		{"library on a smart shelf", alice.ID, "away", model.SearchParams{Shelf: &smart}, "Gamma", 1},
		{"text", alice.ID, "", model.SearchParams{Shelf: &smart, Query: "gamma"}, "Gamma", 1},
		{"window", alice.ID, "", model.SearchParams{Shelf: &regular, Sort: "title", Limit: 1, Offset: 1}, "Beta", 3},
		{"window on a smart shelf", alice.ID, "", model.SearchParams{Shelf: &smart, Sort: "title", Limit: 2}, "Alpha Beta", 3},
		{"shelf wins over unshelved", alice.ID, "", model.SearchParams{Shelf: &regular, Unshelved: true, Sort: "title"}, "Alpha Beta Gamma", 3},
		{"unshelved", alice.ID, "", model.SearchParams{Unshelved: true}, "Delta", 1},
	} {
		books, total, err := br.Search(ctx, tc.viewer, tc.library, tc.p)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		titles := make([]string, 0, len(books))
		for _, bk := range books {
			titles = append(titles, bk.Title)
		}
		if got := strings.Join(titles, " "); got != tc.want || total != tc.total {
			t.Errorf("%s: got %q of %d, want %q of %d", tc.name, got, total, tc.want, tc.total)
		}
	}
}

// TestEveryAnswerGivesAShelfItsAddress — a shared shelf is `public:<slug>`
// wherever it is named (ADR-0017). The book page and search used to say the
// bare slug, so the book page showed a book as not on the very shelf it was
// on, and a search result opened a shelf the client could not name.
func TestEveryAnswerGivesAShelfItsAddress(t *testing.T) {
	d := repotest.New(t)
	ctx := context.Background()
	sr := repo.NewShelfRepo(d)
	u, err := repo.NewUserRepo(d).Create(ctx, "alice@example.com", "Alice", "hash", model.RoleAdmin)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	lib, err := repo.NewLibraryRepo(d).CreateLibrary(ctx, "Lib", "library", "/tmp/lib", nil)
	if err != nil {
		t.Fatalf("create library: %v", err)
	}
	book, err := repo.NewBookRepo(d).Create(ctx, model.Book{LibraryID: lib.ID, Title: "Dune", Author: "Herbert", Format: "EPUB"})
	if err != nil {
		t.Fatalf("create book: %v", err)
	}
	for _, name := range []string{"Picks private", "Picks shared"} {
		sh, err := sr.Create(ctx, u.ID, name, "accent", "library", nil)
		if err != nil {
			t.Fatalf("create shelf: %v", err)
		}
		if err := sr.AddBook(ctx, u.ID, sh.Slug, book.ID); err != nil {
			t.Fatalf("add book: %v", err)
		}
	}
	if _, err := sr.SetPublic(ctx, u.ID, "picks-shared", true); err != nil {
		t.Fatalf("publish: %v", err)
	}
	want := []string{"picks-private", "public:picks-shared"}

	onBook, err := sr.ShelfSlugsForBook(ctx, u.ID, book.ID)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(onBook)
	if !slices.Equal(onBook, want) {
		t.Errorf("shelves of a book = %v, want %v", onBook, want)
	}
	found, err := sr.SearchSuggest(ctx, u.ID, "picks", 10)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, s := range found {
		got = append(got, s.Slug)
	}
	if !slices.Equal(got, want) {
		t.Errorf("shelves found = %v, want %v", got, want)
	}
}
