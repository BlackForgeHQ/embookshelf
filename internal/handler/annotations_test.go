// SPDX-License-Identifier: AGPL-3.0-or-later

package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/repo/repotest"
	"github.com/blackforge/embookshelf/internal/service"
)

// The Notebook answer names the books its notes are on. The page used to
// look them up in the first 500 books of the library, and said of any
// other that it was no longer there.
func TestAnnotationsRecentBringsTheirBooks(t *testing.T) {
	ctx := t.Context()
	d := repotest.New(t)
	books := repo.NewBookRepo(d)
	user, err := repo.NewUserRepo(d).Create(ctx, "reader@example.com", "", "", model.RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	lib, err := repo.NewLibraryRepo(d).CreateLibrary(ctx, "Main", "main", "", nil)
	if err != nil {
		t.Fatalf("create library: %v", err)
	}
	h := &Handler{books: books, annotations: service.NewAnnotationService(repo.NewAnnotationRepo(d))}

	recent := func() (notes int, titles []string) {
		c, rec := settingsCtx(t, http.MethodGet, "/api/v1/annotations", "")
		h.AnnotationsRecent(c, user.ID)
		var out struct {
			Annotations []annotationDTO `json:"annotations"`
			Books       []bookDTO       `json:"books"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", rec.Body, err)
		}
		for _, b := range out.Books {
			titles = append(titles, b.Title)
		}
		return len(out.Annotations), titles
	}

	for _, title := range []string{"Noted", "Never opened"} {
		b, err := books.Create(ctx, model.Book{LibraryID: lib.ID, Title: title, Format: "EPUB"})
		if err != nil {
			t.Fatalf("create book: %v", err)
		}
		if title != "Noted" {
			continue
		}
		// No notes yet: no books either, rather than all of them.
		if notes, titles := recent(); notes != 0 || len(titles) != 0 {
			t.Errorf("an empty notebook answered %d notes and books %q", notes, titles)
		}
		for range 2 {
			if _, err := h.annotations.Create(ctx, model.Annotation{UserID: user.ID, BookID: b.ID, Note: "n"}); err != nil {
				t.Fatalf("create note: %v", err)
			}
		}
	}

	if notes, titles := recent(); notes != 2 || len(titles) != 1 || titles[0] != "Noted" {
		t.Errorf("got %d notes and books %q, want 2 notes and their one book", notes, titles)
	}
}
