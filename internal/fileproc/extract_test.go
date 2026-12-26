// SPDX-License-Identifier: AGPL-3.0-or-later

package fileproc

import (
	"context"
	"reflect"
	"testing"

	"github.com/blackforge/embookshelf/internal/sidecar"
)

func TestExtractBook_NilSourceReturnsError(t *testing.T) {
	if _, err := ExtractBook(context.Background(), nil, "EPUB", "x.epub", sidecar.Sidecar{}); err == nil {
		t.Fatal("expected error on nil source")
	}
}

// The slug entry point replaces a fake-filename round trip: the caller
// hands over a books.format value and gets the Processor, with no
// synthesized path in between.
func TestDispatchFormat(t *testing.T) {
	cases := []struct {
		format  string
		wantErr bool
	}{
		{format: "EPUB"},
		{format: "epub"},
		{format: " PDF "},
		{format: "CBZ"},
		// The legacy comic tag, whose .cbr bytes a processor opens since
		// #310 — old rows extract rather than refuse.
		{format: "CBR"},
		{format: "MP3"},
		{format: "M4B"},
		{format: "AZW3"},
		{format: "MOBI"},
		{format: "FB2"},
		{format: "", wantErr: true},
		{format: "unknown", wantErr: true},
	}
	for _, c := range cases {
		proc, err := DispatchFormat(c.format)
		if c.wantErr {
			if err == nil {
				t.Errorf("DispatchFormat(%q) = %T, want an error", c.format, proc)
			}
			continue
		}
		if err != nil {
			t.Errorf("DispatchFormat(%q): %v", c.format, err)
			continue
		}
		if proc == nil {
			t.Errorf("DispatchFormat(%q) returned a nil processor", c.format)
		}
	}
}

// The key is what the bytes actually are; the slug is what a row claims
// they are. When they disagree and the key carries a known extension, the
// key wins.
func TestDispatchKeyOrFormat(t *testing.T) {
	cases := []struct {
		name, key, format, wantFormat string
		wantErr                       bool
	}{
		{name: "key wins", key: "books/h.epub", format: "PDF", wantFormat: "EPUB"},
		{name: "key alone", key: "books/h.pdf", wantFormat: "PDF"},
		{name: "slug alone", format: "EPUB", wantFormat: "EPUB"},
		{name: "slug lowercased", format: "mp3", wantFormat: "MP3"},
		{name: "unknown key falls back to slug", key: "books/h.bin", format: "EPUB", wantFormat: "EPUB"},
		{name: "neither", wantErr: true},
		// TXT is the tag with no extractor left: recognised by the table,
		// refused by dispatch.
		{name: "unsupported slug", format: "TXT", wantErr: true},
		// A comic alias resolves through its own processor now (#310) and
		// still stamps the format the table folds it onto.
		{name: "comic alias key", key: "books/h.cbr", wantFormat: "CBZ"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			proc, format, err := dispatchKeyOrFormat(c.key, c.format)
			if c.wantErr {
				if err == nil {
					t.Fatalf("want an error, got %T / %q", proc, format)
				}
				return
			}
			if err != nil {
				t.Fatalf("dispatchKeyOrFormat(%q,%q): %v", c.key, c.format, err)
			}
			if format != c.wantFormat {
				t.Errorf("format = %q, want %q", format, c.wantFormat)
			}
		})
	}
}

// Every editable field a sidecar can carry reaches the result, and an
// empty one leaves what the file said alone. Which fields those are is
// model.MergeEditable's business; this pins that ExtractBook asks it.
func TestExtractBook_SidecarOverlaysEveryField(t *testing.T) {
	side := sidecar.Sidecar{
		Title: "Override", Subtitle: "S", Description: "Synopsis", Publisher: "Ace",
		PublishedDate: "1965-08-01", ISBN: "978-0-441-17271-9", Series: "Dune",
		SeriesIndex: 1, Tags: []string{"desert"}, Genres: []string{"SF"},
	}
	doc := []byte(`<FictionBook><description><title-info>` +
		`<book-title>Original</book-title><author><last-name>Herbert</last-name></author><lang>en</lang>` +
		`</title-info></description></FictionBook>`)

	got, err := ExtractBook(context.Background(), memSourceFromBytes(doc), "FB2", "x.fb2", side)
	if err != nil {
		t.Fatalf("ExtractBook: %v", err)
	}
	want := side
	want.Author, want.Language = "Herbert", "en" // from the file; the sidecar is silent
	if !reflect.DeepEqual(got.EditableMetadata, want) {
		t.Errorf("EditableMetadata = %+v, want %+v", got.EditableMetadata, want)
	}
}
