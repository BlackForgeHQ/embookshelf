// SPDX-License-Identifier: AGPL-3.0-or-later

package fileproc

import (
	"context"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/blackforge/embookshelf/internal/storage"
	"github.com/blackforge/embookshelf/internal/textsplit"
)

// DefaultSegmentChars caps one unit of synthesis at roughly 45 minutes of
// audio. The cap is what keeps a chapter job inside River's rescue window
// and keeps the cost of a retry to cents rather than dollars (ADR-0028 §3).
const DefaultSegmentChars = 40_000

// Segment is one unit of synthesis: the text of one job, plus where it
// belongs in the finished audiobook.
//
// ChapterIndex is not Seq. A long chapter is split across several
// segments that share a title and a chapter index, because the reader's
// chapter drawer should show the chapter the author wrote rather than the
// pieces the engine's request cap forced on us.
type Segment struct {
	Seq          int
	ChapterIndex int
	ChapterTitle string
	Text         string
	// CharStart and CharEnd locate this segment in the narrated text:
	// contiguous rune offsets over the prose that actually gets read, not
	// over the EPUB's bytes — skipped front matter and stripped markup
	// have no audio, so counting them would make every later position
	// drift.
	//
	// Computed here rather than by each caller because they are both the
	// alignment map's text side and the run's record of what it planned:
	// a worker re-extracting hours later compares its own range against
	// the stored one, which only means anything if one piece of
	// arithmetic produced both (#189).
	CharStart int
	CharEnd   int
}

// SegmentOptions tunes the split. The zero value is the intended
// configuration; fields exist so a test can force a small cap.
type SegmentOptions struct {
	// MaxChars bounds one segment. Zero means DefaultSegmentChars.
	MaxChars int
	// GapAtEveryTag reads the text as it used to be read, with a space at
	// inline tags too, so a run planned then can still find its segments.
	GapAtEveryTag bool
}

func (o SegmentOptions) maxChars() int {
	if o.MaxChars > 0 {
		return o.MaxChars
	}
	return DefaultSegmentChars
}

// ExtractEPUBSegments splits a book into the units a narration job works
// on: one per spine document, titled from the table of contents, further
// split when a document exceeds the character cap.
//
// Deliberately separate from ExtractEPUBText, which flattens the whole
// book into one string for the reading-guide prompt. That flattening is
// exactly what narration cannot use — the spine boundaries it discards
// are the chapter marks (ADR-0028 §4).
//
// Returns ErrNoReadableText when nothing in the spine yields prose.
func ExtractEPUBSegments(ctx context.Context, src storage.Source, opts SegmentOptions) ([]Segment, error) {
	e, err := openEPUB(src)
	if err != nil {
		return nil, err
	}
	items, err := e.spine()
	if err != nil {
		return nil, err
	}

	var segs []Segment
	chapterIndex := 0
	offset := 0
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Front matter is text for a reading guide and noise for a
		// narrator (ADR-0028 §4).
		if item.frontMatter {
			continue
		}
		payload, rerr := e.read(item.path)
		if rerr != nil {
			// A spine entry pointing at a missing file, or at one past
			// the read cap, is a broken book, not a broken reader —
			// narrate the rest of it.
			continue
		}

		var b strings.Builder
		appendDocumentText(&b, payload, int64(1)<<62, opts.GapAtEveryTag)
		text := strings.TrimSpace(b.String())
		if text == "" {
			continue
		}

		title := item.title
		if title == "" {
			// Plenty of books leave documents out of the table of contents.
			// The drawer still needs a stable label, numbered by position
			// among the documents that made it in rather than by spine
			// index, so skipped front matter does not leave a gap.
			title = fmt.Sprintf("Section %d", chapterIndex+1)
		}

		for _, chunk := range textsplit.OnSentences(text, opts.maxChars()) {
			length := utf8.RuneCountInString(chunk)
			segs = append(segs, Segment{
				Seq:          len(segs),
				ChapterIndex: chapterIndex,
				ChapterTitle: title,
				Text:         chunk,
				CharStart:    offset,
				CharEnd:      offset + length,
			})
			offset += length
		}
		chapterIndex++
	}

	if len(segs) == 0 {
		return nil, ErrNoReadableText
	}
	return segs, nil
}

// frontMatterTypes are the EPUB 2 guide reference types that name a
// document nobody wants read aloud. Deliberately short: a guide also
// names the dedication, the epigraph and the foreword, and those are
// prose the author wrote.
var frontMatterTypes = map[string]bool{
	"cover":          true,
	"toc":            true,
	"copyright-page": true,
	"title-page":     true,
	"titlepage":      true,
	"colophon":       true,
}

// frontMatterNames are filename stems that mean the same thing in books
// with no guide element. A heuristic, and kept conservative — skipping a
// real chapter is a worse failure than narrating a title page.
var frontMatterNames = map[string]bool{
	"cover":      true,
	"toc":        true,
	"nav":        true,
	"contents":   true,
	"copyright":  true,
	"colophon":   true,
	"titlepage":  true,
	"title-page": true,
	"title_page": true,
}

// frontMatterPaths collects the archive paths narration must skip.
//
// Three signals, most reliable first: the nav property (EPUB 3 says this
// document *is* the table of contents), the guide element (EPUB 2 says
// what each document is for), and the filename. Synthesizing a read-aloud
// table of contents is worse than useless and cheap to detect (ADR-0028
// §4).
func frontMatterPaths(base string, doc opfSpineDoc) map[string]bool {
	skip := map[string]bool{}
	for _, it := range doc.Manifest.Items {
		p := path.Join(base, it.Href)
		if hasProperty(it.Properties, "nav") {
			skip[p] = true
			continue
		}
		stem := strings.ToLower(strings.TrimSuffix(path.Base(it.Href), path.Ext(it.Href)))
		if frontMatterNames[stem] {
			skip[p] = true
		}
	}
	for _, ref := range doc.Guide.References {
		if frontMatterTypes[strings.ToLower(strings.TrimSpace(ref.Type))] {
			skip[path.Join(base, stripFragment(ref.Href))] = true
		}
	}
	return skip
}
