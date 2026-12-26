// SPDX-License-Identifier: AGPL-3.0-or-later

package task

// What a sidecar says about a dropped file, followed through the real
// pipeline to the books row (bookDropPipeline, bookdrop_pipeline_test.go).
// Each hop used to name the fields it carried, and each named fewer.

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/blackforge/embookshelf/internal/jobs"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/sidecar"
)

// dropped takes a staged file through intake and ingest and returns the
// item as the queue would show it.
func (p bookDropPipeline) dropped(t *testing.T, name string, raw []byte) model.BookDropItem {
	t.Helper()
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(p.staging, name)), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	item, _, err := p.svc.Intake(ctx, p.stage(t, name, raw))
	if err != nil {
		t.Fatalf("Intake: %v", err)
	}
	if err := BookDropIngest(ctx, jobs.BookDropIngestArgs{ItemID: item.ID},
		BookDropDeps{Svc: p.svc, Resolver: p.resolver}); err != nil {
		t.Fatalf("BookDropIngest: %v", err)
	}
	item, err = p.svc.Get(ctx, item.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return item
}

func TestBookDropCarriesTheWholeSidecarOntoTheBook(t *testing.T) {
	p := newBookDropPipeline(t)
	want := model.EditableMetadata{
		Title: "Dune", Subtitle: "Book One", Author: "Frank Herbert", Description: "Spice.",
		Language: "en", Publisher: "Ace", PublishedDate: "1965-08-01", ISBN: "978-0-441-17271-9",
		Series: "Dune Chronicles", SeriesIndex: 1, Tags: []string{"desert"}, Genres: []string{"SF"},
	}
	for v, i := reflect.ValueOf(want), 0; i < v.NumField(); i++ {
		if v.Field(i).IsZero() {
			t.Errorf("the sidecar leaves %s empty, so nothing here proves it survives", v.Type().Field(i).Name)
		}
	}
	raw, err := sidecar.EncodeJSON(want, sidecar.ModeFull, "FB2")
	if err != nil {
		t.Fatalf("EncodeJSON: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(p.staging, "dune"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	p.stage(t, "dune/metadata.embookshelf.json", raw)

	item := p.dropped(t, "dune/dune.fb2", fb2Fixture())
	book, err := p.svc.Approve(context.Background(), item.ID, p.lib.ID)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if got := book.Editable(); !reflect.DeepEqual(got, want) {
		t.Errorf("book.Editable() = %+v, want %+v", got, want)
	}
	if book.Year != 1965 {
		t.Errorf("Year = %d, want 1965", book.Year)
	}
}

// A folder-level sidecar describes the one book in its folder. The drop
// root is nobody's folder: every upload and every loose file lands there.
func TestBookDropRootSidecarNamesNoFile(t *testing.T) {
	p := newBookDropPipeline(t)
	p.stage(t, "metadata.opf", []byte(`<package xmlns="http://www.idpf.org/2007/opf">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Somebody Else's Book</dc:title></metadata></package>`))
	paired, err := sidecar.EncodeJSON(sidecar.Sidecar{Title: "Dune, Paired"}, sidecar.ModeFull, "FB2")
	if err != nil {
		t.Fatalf("EncodeJSON: %v", err)
	}
	p.stage(t, "paired.embookshelf.json", paired)

	if got := p.dropped(t, "dune.fb2", fb2Fixture()).Title; got != "Dune" {
		t.Errorf("loose file: Title = %q, want the file's own %q", got, "Dune")
	}
	if got := p.dropped(t, "paired.fb2", fb2Fixture()).Title; got != "Dune, Paired" {
		t.Errorf("file with a paired sidecar: Title = %q, want %q", got, "Dune, Paired")
	}
}

// A failed item is approvable, and its filename is all there is to call it.
func TestBookDropFailedItemIsApprovedUnderItsFilename(t *testing.T) {
	p := newBookDropPipeline(t)
	item := p.dropped(t, "Neuromancer.fb2", []byte("not xml"))
	if item.State != model.BookDropFailed {
		t.Fatalf("state = %q, want failed", item.State)
	}
	book, err := p.svc.Approve(context.Background(), item.ID, p.lib.ID)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if book.Title != "Neuromancer" {
		t.Errorf("Title = %q, want Neuromancer", book.Title)
	}
}
