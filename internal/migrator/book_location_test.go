// SPDX-License-Identifier: AGPL-3.0-or-later

package migrator_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/repo/repotest"
)

// 000050 repairs the locations older versions let drift apart. Run here
// over rows in the shapes they left behind.
func TestBookLocationMigrationFollowsTheFilesRow(t *testing.T) {
	d := repotest.New(t)
	ctx := context.Background()
	books, files, renditions := repo.NewBookRepo(d), repo.NewFileRepo(d), repo.NewBookMarkdownRenditionRepo(d)
	lib, err := repo.NewLibraryRepo(d).CreateLibrary(ctx, "Drifted", "drifted", "/lib", nil)
	if err != nil {
		t.Fatalf("CreateLibrary: %v", err)
	}

	tests := map[string]struct {
		folder, location, markdown string
		missing                    bool
		wantFolder, wantMarkdown   string
	}{
		"renamed outside":        {folder: "A/Old", location: "A/New1/b.pdf", markdown: "A/Old/b.md", wantFolder: "A/New1", wantMarkdown: "A/New1/b.md"},
		"rendition left behind":  {folder: "A/New2", location: "A/New2/b.pdf", markdown: "A/Old/b.md", wantFolder: "A/New2", wantMarkdown: "A/New2/b.md"},
		"already right":          {folder: "A/New3", location: "A/New3/b.pdf", markdown: "A/New3/b.md", wantFolder: "A/New3", wantMarkdown: "A/New3/b.md"},
		"flat":                   {location: "b.pdf", markdown: "A/T/b.md", wantMarkdown: "A/T/b.md"},
		"missing":                {folder: "A/Old4", location: "A/New4/b.pdf", missing: true, wantFolder: "A/Old4"},
		"legacy absolute, in it": {folder: "A/New5", location: "/lib/A/New5/b.pdf", wantFolder: "A/New5"},
	}
	ids := map[string]string{}
	for name, tc := range tests {
		b := model.Book{LibraryID: lib.ID, Title: name, Author: "A", Format: "PDF", Path: "stale"}
		if tc.folder != "" {
			b.FolderPath = &tc.folder
		}
		created, err := books.CreatePlaced(ctx, b, model.File{Location: tc.location, Mtime: time.Now()})
		if err != nil {
			t.Fatalf("%s: CreatePlaced: %v", name, err)
		}
		ids[name] = created.ID
		if tc.missing {
			rows, err := files.ListByBook(ctx, created.ID)
			if err != nil {
				t.Fatalf("%s: ListByBook: %v", name, err)
			}
			if err := files.MarkMissing(ctx, rows[0].ID, time.Now()); err != nil {
				t.Fatalf("%s: MarkMissing: %v", name, err)
			}
		}
		if err := renditions.Start(ctx, created.ID); err != nil {
			t.Fatalf("%s: Start: %v", name, err)
		}
		if err := renditions.MarkReady(ctx, created.ID, tc.markdown, 1, model.PageCoverage{}, nil, "v1"); err != nil {
			t.Fatalf("%s: MarkReady: %v", name, err)
		}
	}

	migration, err := os.ReadFile("migrations/postgres/000050_book_location_follows_files.up.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	if _, err := d.SQL.ExecContext(ctx, string(migration)); err != nil {
		t.Fatalf("run migration: %v", err)
	}

	for name, tc := range tests {
		b, err := books.GetByID(ctx, "", ids[name])
		if err != nil {
			t.Fatalf("%s: GetByID: %v", name, err)
		}
		folder := ""
		if b.FolderPath != nil {
			folder = *b.FolderPath
		}
		md, err := renditions.GetByBookID(ctx, ids[name])
		if err != nil {
			t.Fatalf("%s: GetByBookID: %v", name, err)
		}
		if folder != tc.wantFolder || md.Location != tc.wantMarkdown {
			t.Errorf("%s: folder %q, markdown %q; want %q, %q", name, folder, md.Location, tc.wantFolder, tc.wantMarkdown)
		}
	}
}
