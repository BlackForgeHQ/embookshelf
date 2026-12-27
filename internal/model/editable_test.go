// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"reflect"
	"strings"
	"testing"
)

// The parity test for the editable metadata set. editableFields is the
// declaration; IsZero, MergeEditable, Editable and ApplyEditable are its
// projections. These assertions are what makes "declared once" true
// rather than aspirational.

// TestEditableFieldsCoverStruct ties the declaration to the struct: one
// entry per EditableMetadata field, in order, named by its JSON tag.
func TestEditableFieldsCoverStruct(t *testing.T) {
	typ := reflect.TypeOf(EditableMetadata{})
	if typ.NumField() != len(editableFields) {
		t.Fatalf("EditableMetadata has %d fields but editableFields declares %d: a field with no entry is invisible to IsZero, MergeEditable, Editable and ApplyEditable",
			typ.NumField(), len(editableFields))
	}
	for i := 0; i < typ.NumField(); i++ {
		tag := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		if got := editableFields[i].Name; got != tag {
			t.Errorf("editableFields[%d].Name = %q, want %q (EditableMetadata.%s json tag)",
				i, got, tag, typ.Field(i).Name)
		}
	}
}

// TestEditableIsZeroSeesEveryField is the zero-check projection: setting
// any single field must make IsZero false. A field missing from the
// declaration would leave IsZero true and silently skip the merge.
func TestEditableIsZeroSeesEveryField(t *testing.T) {
	if !(EditableMetadata{}).IsZero() {
		t.Fatal("zero EditableMetadata is not IsZero")
	}
	for _, f := range editableFields {
		em := nonZeroEditable(t, f.Name)
		if em.IsZero() {
			t.Errorf("IsZero() = true with only %q set", f.Name)
		}
	}
}

// TestEditableMergeSeesEveryField is the merge projection: every field
// set on the overlay must win over an empty base, and an empty overlay
// must never clobber the base.
func TestEditableMergeSeesEveryField(t *testing.T) {
	for _, f := range editableFields {
		overlay := nonZeroEditable(t, f.Name)

		got := MergeEditable(EditableMetadata{}, overlay)
		if f.Empty(got) {
			t.Errorf("MergeEditable(zero, %q) did not carry the field through", f.Name)
		}

		// An empty overlay must leave a populated base alone.
		kept := MergeEditable(overlay, EditableMetadata{})
		if f.Empty(kept) {
			t.Errorf("MergeEditable(%q, zero) dropped the field", f.Name)
		}
	}
}

// TestEditableRoundTripsThroughBook is the apply projection: every field
// must come back from Book -> Editable as it went in, so a field that
// cannot be written, or cannot be read back, fails here by name.
func TestEditableRoundTripsThroughBook(t *testing.T) {
	for _, f := range editableFields {
		em := nonZeroEditable(t, f.Name)

		var b Book
		b.ApplyEditable(em)
		if back := b.Editable(); !reflect.DeepEqual(back, em) {
			t.Errorf("field %q: Editable() = %+v after ApplyEditable(%+v)", f.Name, back, em)
		}
	}
}

// TestEditableRoundTripsAnISBN10 — Book has two ISBN columns and the
// editable set has one value, so a book that only has the short form must
// still carry it out to the sidecar.
func TestEditableRoundTripsAnISBN10(t *testing.T) {
	var b Book
	b.ApplyEditable(EditableMetadata{ISBN: "044117271X"})
	if b.ISBN != "" || b.ISBN10 != "044117271X" {
		t.Fatalf("ISBN, ISBN10 = %q, %q, want the value in ISBN10 alone", b.ISBN, b.ISBN10)
	}
	if got := b.Editable().ISBN; got != "044117271X" {
		t.Errorf("Editable().ISBN = %q, want 044117271X", got)
	}
}

func TestApplyEditablePublishedDate(t *testing.T) {
	cases := []struct {
		raw, wantDate string
		wantYear      int
	}{
		{"1965-08-01", "1965-08-01", 1965},
		{"1965-08-01T00:00:00+00:00", "1965-08-01", 1965}, // Calibre's OPF
		// Only the year is kept, and it goes back out: a sidecar written
		// without it would lose the year the next time it is read.
		{"1965-08", "1965", 1965},
		{"1925", "1925", 1925},
		{"August 1965", "", 0},
		{"", "", 0},
	}
	for _, tc := range cases {
		var b Book
		b.ApplyEditable(EditableMetadata{PublishedDate: tc.raw})
		if got := b.Editable().PublishedDate; got != tc.wantDate {
			t.Errorf("published_date %q: date = %q, want %q", tc.raw, got, tc.wantDate)
		}
		if b.Year != tc.wantYear {
			t.Errorf("published_date %q: year = %d, want %d", tc.raw, b.Year, tc.wantYear)
		}
	}
}

// nonZeroEditable returns an EditableMetadata with exactly the named
// field set to a non-zero value, driven by the declaration itself.
func nonZeroEditable(t *testing.T, name string) EditableMetadata {
	t.Helper()
	var em EditableMetadata
	v := reflect.ValueOf(&em).Elem()
	typ := v.Type()
	for i := 0; i < typ.NumField(); i++ {
		if strings.Split(typ.Field(i).Tag.Get("json"), ",")[0] != name {
			continue
		}
		switch fv := v.Field(i); fv.Kind() {
		case reflect.String:
			fv.SetString("v-" + name)
			if name == "published_date" {
				fv.SetString("2001-02-03") // Book holds a real date
			}
		case reflect.Int:
			fv.SetInt(7)
		case reflect.Slice:
			fv.Set(reflect.ValueOf([]string{"v-" + name}))
		default:
			t.Fatalf("nonZeroEditable: unhandled kind %s for %q", fv.Kind(), name)
		}
		return em
	}
	t.Fatalf("nonZeroEditable: no EditableMetadata field tagged %q", name)
	return em
}

// editableToPatchField maps each editable field onto the BookPatch field
// that carries it. BookPatch is the second editable surface — the PATCH
// endpoint's — and it is wider than EditableMetadata (it also carries
// Format, Year, Rating, Palette, ISBN10, SeriesTotal, AgeRating,
// ContentRating, Pages and PublicReviews, none of which the sidecar
// holds). What must not drift is the overlap: a field the sidecar can
// carry that no patch can set is a field the edit UI cannot reach.
var editableToPatchField = map[string]string{
	"title":          "Title",
	"subtitle":       "Subtitle",
	"author":         "Author",
	"description":    "Description",
	"language":       "Language",
	"publisher":      "Publisher",
	"published_date": "PublishDate",
	"isbn":           "ISBN",
	"series":         "Series",
	"series_index":   "SeriesNum",
	"tags":           "Tags",
	"genres":         "Genres",
}

// TestEditableSetReachableViaBookPatch keeps the two editable surfaces in
// step: every field of the sidecar/in-file editable set must be settable
// through a BookPatch, and the mapping must stay exhaustive.
func TestEditableSetReachableViaBookPatch(t *testing.T) {
	if len(editableToPatchField) != len(editableFields) {
		t.Fatalf("editableToPatchField has %d entries, editableFields has %d: map the new field onto its BookPatch field",
			len(editableToPatchField), len(editableFields))
	}
	patch := reflect.TypeOf(BookPatch{})
	for _, f := range editableFields {
		name, ok := editableToPatchField[f.Name]
		if !ok {
			t.Errorf("editable field %q has no BookPatch field mapped", f.Name)
			continue
		}
		pf, ok := patch.FieldByName(name)
		if !ok {
			t.Errorf("editable field %q maps to BookPatch.%s, which does not exist", f.Name, name)
			continue
		}
		if pf.Type.Kind() != reflect.Pointer {
			t.Errorf("BookPatch.%s is %s, want a pointer (nil means \"leave alone\")", name, pf.Type)
		}
	}
}
