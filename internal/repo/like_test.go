// SPDX-License-Identifier: AGPL-3.0-or-later

package repo_test

import (
	"context"
	"testing"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/repo/repotest"
)

// What somebody types into a rule or a search box is text. LIKE reads %, _
// and \ as pattern syntax, so "100%" used to match every title with "100"
// in it, and "_" matched everything.
func TestTypedTextIsNeverAPattern(t *testing.T) {
	d := repotest.New(t)
	ctx := context.Background()
	books, shelves, libraries := repo.NewBookRepo(d), repo.NewShelfRepo(d), repo.NewLibraryRepo(d)
	alice, err := repo.NewUserRepo(d).Create(ctx, "alice@example.com", "", "", model.RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	lib, err := libraries.CreateLibrary(ctx, "Main", "main", t.TempDir(), nil)
	if err != nil {
		t.Fatalf("create library: %v", err)
	}
	for _, title := range []string{"100% Wool", "100 Years", `C:\dos`, "snake_case", "snakes"} {
		if _, err := books.Create(ctx, model.Book{LibraryID: lib.ID, Title: title, Format: "EPUB"}); err != nil {
			t.Fatalf("create %q: %v", title, err)
		}
	}

	for _, tc := range []struct {
		op    model.RuleOp
		value string
		want  int
	}{
		{model.OpContains, "100%", 1},
		{model.OpContains, "%", 1},
		{model.OpContains, "_", 1},
		{model.OpContains, `\`, 1},
		{model.OpStartsWith, "snake_", 1},
		{model.OpStartsWith, "SNAKE", 2},
		{model.OpContains, "100", 2},
	} {
		shelf := model.Shelf{IsSmart: true, Rule: &model.ShelfRule{
			Match:      model.RuleMatchAll,
			Predicates: []model.ShelfPredicate{{Field: model.RuleFieldTitle, Op: tc.op, Value: tc.value}},
		}}
		if _, n, err := books.Search(ctx, alice.ID, "", model.SearchParams{Shelf: &shelf}); err != nil || n != tc.want {
			t.Errorf("title %s %q matched %d books (%v), want %d", tc.op, tc.value, n, err, tc.want)
		}
	}

	if _, err := shelves.Create(ctx, alice.ID, "Plain", "accent", "star", nil); err != nil {
		t.Fatalf("create shelf: %v", err)
	}
	if got, err := shelves.SearchSuggest(ctx, alice.ID, "%", 10); err != nil || len(got) != 0 {
		t.Errorf("shelves named like %%: %v (%v), want none", got, err)
	}
	if got, err := libraries.SearchSuggest(ctx, "_", 10); err != nil || len(got) != 0 {
		t.Errorf("libraries named like _: %v (%v), want none", got, err)
	}
}
