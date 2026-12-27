// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"cmp"
	"fmt"
	"strings"
	"time"
)

// editableField declares one member of the editable metadata set once.
// The four walks that used to state the set separately — IsZero,
// MergeEditable, Book.Editable and Book.ApplyEditable — are derived from
// the list below, so a field added to EditableMetadata cannot reach the
// sidecar while staying invisible to the merge, or survive a round trip
// through Book by accident.
type editableField struct {
	// Name is the JSON name from EditableMetadata's tag. Used by the
	// parity test to tie this list to the struct.
	Name string
	// Empty reports whether em carries nothing for this field. "Nothing"
	// is the zero value: the empty string, zero, or an empty slice.
	Empty func(em EditableMetadata) bool
	// Copy overwrites dst's field with src's.
	Copy func(dst *EditableMetadata, src EditableMetadata)
	// FromBook and ToBook project the field off and onto a Book,
	// converting where Book stores it in another shape (published_date,
	// isbn). Every field has both.
	FromBook func(em *EditableMetadata, b Book)
	ToBook   func(b *Book, em EditableMetadata)
}

// editableStr declares a string-valued editable field that Book stores
// as a plain string.
func editableStr(name string, emPtr func(*EditableMetadata) *string, bookPtr func(*Book) *string) editableField {
	return editableField{
		Name:     name,
		Empty:    func(em EditableMetadata) bool { return *emPtr(&em) == "" },
		Copy:     func(dst *EditableMetadata, src EditableMetadata) { *emPtr(dst) = *emPtr(&src) },
		FromBook: func(em *EditableMetadata, b Book) { *emPtr(em) = *bookPtr(&b) },
		ToBook:   func(b *Book, em EditableMetadata) { *bookPtr(b) = *emPtr(&em) },
	}
}

// editableInt declares an int-valued editable field.
func editableInt(name string, emPtr func(*EditableMetadata) *int, bookPtr func(*Book) *int) editableField {
	return editableField{
		Name:     name,
		Empty:    func(em EditableMetadata) bool { return *emPtr(&em) == 0 },
		Copy:     func(dst *EditableMetadata, src EditableMetadata) { *emPtr(dst) = *emPtr(&src) },
		FromBook: func(em *EditableMetadata, b Book) { *emPtr(em) = *bookPtr(&b) },
		ToBook:   func(b *Book, em EditableMetadata) { *bookPtr(b) = *emPtr(&em) },
	}
}

// editableSlice declares a []string-valued editable field.
func editableSlice(name string, emPtr func(*EditableMetadata) *[]string, bookPtr func(*Book) *[]string) editableField {
	return editableField{
		Name:     name,
		Empty:    func(em EditableMetadata) bool { return len(*emPtr(&em)) == 0 },
		Copy:     func(dst *EditableMetadata, src EditableMetadata) { *emPtr(dst) = *emPtr(&src) },
		FromBook: func(em *EditableMetadata, b Book) { *emPtr(em) = *bookPtr(&b) },
		ToBook:   func(b *Book, em EditableMetadata) { *bookPtr(b) = *emPtr(&em) },
	}
}

// parsePublishedDate reads a published_date as people and tools write
// it. A full date gives the date and its year, Calibre's timestamp form
// included; "1925" and "1925-04" give the year alone. Anything else gives
// neither.
func parsePublishedDate(raw string) (*time.Time, int) {
	raw = strings.TrimSpace(raw)
	if t, err := time.Parse(PublishDateLayout, raw[:min(len(raw), len(PublishDateLayout))]); err == nil {
		return &t, t.Year()
	}
	if t, err := time.Parse("2006", raw[:min(len(raw), 4)]); err == nil {
		return nil, t.Year()
	}
	return nil, 0
}

// editableFields is the editable metadata set — declared once, in
// EditableMetadata's field order.
//
// Adding an editable field is one entry here plus the struct field;
// IsZero, MergeEditable, Editable and ApplyEditable all follow.
var editableFields = []editableField{
	editableStr("title",
		func(e *EditableMetadata) *string { return &e.Title },
		func(b *Book) *string { return &b.Title }),
	editableStr("subtitle",
		func(e *EditableMetadata) *string { return &e.Subtitle },
		func(b *Book) *string { return &b.Subtitle }),
	editableStr("author",
		func(e *EditableMetadata) *string { return &e.Author },
		func(b *Book) *string { return &b.Author }),
	editableStr("description",
		func(e *EditableMetadata) *string { return &e.Description },
		func(b *Book) *string { return &b.Description }),
	editableStr("language",
		func(e *EditableMetadata) *string { return &e.Language },
		func(b *Book) *string { return &b.Language }),
	editableStr("publisher",
		func(e *EditableMetadata) *string { return &e.Publisher },
		func(b *Book) *string { return &b.Publisher }),
	// Text here, a *time.Time and a denormalised Year on Book. A book known
	// only by its year says the year, which reads back as the same thing.
	{
		Name:  "published_date",
		Empty: func(em EditableMetadata) bool { return em.PublishedDate == "" },
		Copy:  func(dst *EditableMetadata, src EditableMetadata) { dst.PublishedDate = src.PublishedDate },
		FromBook: func(em *EditableMetadata, b Book) {
			em.PublishedDate = ""
			switch {
			case b.PublishDate != nil:
				em.PublishedDate = b.PublishDate.Format(PublishDateLayout)
			case b.Year > 0 && b.Year <= 9999:
				em.PublishedDate = fmt.Sprintf("%04d", b.Year)
			}
		},
		ToBook: func(b *Book, em EditableMetadata) { b.PublishDate, b.Year = parsePublishedDate(em.PublishedDate) },
	},
	// One value here, two columns on Book.
	{
		Name:     "isbn",
		Empty:    func(em EditableMetadata) bool { return em.ISBN == "" },
		Copy:     func(dst *EditableMetadata, src EditableMetadata) { dst.ISBN = src.ISBN },
		FromBook: func(em *EditableMetadata, b Book) { em.ISBN = cmp.Or(b.ISBN, b.ISBN10) },
		ToBook:   func(b *Book, em EditableMetadata) { b.ISBN, b.ISBN10 = RouteISBN(em.ISBN) },
	},
	editableStr("series",
		func(e *EditableMetadata) *string { return &e.Series },
		func(b *Book) *string { return &b.Series }),
	editableInt("series_index",
		func(e *EditableMetadata) *int { return &e.SeriesIndex },
		func(b *Book) *int { return &b.SeriesIndex }),
	editableSlice("tags",
		func(e *EditableMetadata) *[]string { return &e.Tags },
		func(b *Book) *[]string { return &b.Tags }),
	editableSlice("genres",
		func(e *EditableMetadata) *[]string { return &e.Genres },
		func(b *Book) *[]string { return &b.Genres }),
}
