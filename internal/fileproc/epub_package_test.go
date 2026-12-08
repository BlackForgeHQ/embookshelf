// SPDX-License-Identifier: AGPL-3.0-or-later

package fileproc

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// oversized is an entry that expands past the read cap. Zip deflates a
// run of one byte to almost nothing, which is the decompression-bomb
// shape the cap exists for: small on disk, enormous once read.
func oversized() string {
	return xhtml("<p>" + strings.Repeat("a", int(epubMaxEntryBytes)) + "</p>")
}

const twoChapterOPF = `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <manifest>
    <item id="c1" href="one.xhtml" media-type="application/xhtml+xml"/>
    <item id="c2" href="two.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine><itemref idref="c1"/><itemref idref="c2"/></spine>
</package>`

// A spine document past the cap is skipped the way a missing one is: the
// rest of the book still reads. Before the cap, this entry went through an
// uncapped io.ReadAll — and the MCP text tools reach it for any upload.
func TestEPUBSpineDocumentOverTheReadCapIsSkipped(t *testing.T) {
	src := buildEPUB(t, "OEBPS/content.opf", twoChapterOPF,
		epubFile{"OEBPS/one.xhtml", xhtml("<p>First chapter.</p>")},
		epubFile{"OEBPS/two.xhtml", oversized()},
	)

	text, _, err := ExtractEPUBText(context.Background(), src, noLimit)
	if err != nil {
		t.Fatalf("ExtractEPUBText: %v", err)
	}
	if text != "First chapter." {
		t.Errorf("text = %.40q…, want only the chapter under the cap", text)
	}

	segs, err := ExtractEPUBSegments(context.Background(), src, SegmentOptions{})
	if err != nil {
		t.Fatalf("ExtractEPUBSegments: %v", err)
	}
	if len(segs) != 1 || segs[0].Text != "First chapter." {
		t.Errorf("segments = %d, want the one chapter under the cap", len(segs))
	}
}

// Nothing can be read without the OPF, so an OPF past the cap fails the
// open for every reader rather than being skipped.
func TestEPUBOPFOverTheReadCapFailsTheOpen(t *testing.T) {
	opf := strings.Replace(twoChapterOPF, "<manifest>",
		"<metadata><dc:description>"+strings.Repeat("a", int(epubMaxEntryBytes))+"</dc:description></metadata><manifest>", 1)
	src := buildEPUB(t, "OEBPS/content.opf", opf,
		epubFile{"OEBPS/one.xhtml", xhtml("<p>First chapter.</p>")},
	)

	if _, err := (EPUBProcessor{}).Extract(context.Background(), src); err == nil || !strings.Contains(err.Error(), "byte cap") {
		t.Errorf("Extract: err = %v, want the read cap", err)
	}
	if _, _, err := ExtractEPUBText(context.Background(), src, noLimit); err == nil || errors.Is(err, ErrNoReadableText) {
		t.Errorf("ExtractEPUBText: err = %v, want a failed open, not an empty book", err)
	}
}

// A cover past the cap leaves the book cover-less; the rest of the
// metadata still extracts.
func TestEPUBCoverOverTheReadCapIsDropped(t *testing.T) {
	src := buildEPUB(t, "OEBPS/content.opf", `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Bomb</dc:title></metadata>
  <manifest>
    <item id="cover" href="cover.png" media-type="image/png" properties="cover-image"/>
  </manifest>
  <spine/>
</package>`,
		// A real PNG signature, so the cover would be accepted if it
		// were read whole: only the cap can be what drops it.
		epubFile{"OEBPS/cover.png", "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", int(epubMaxEntryBytes))},
	)

	m, err := (EPUBProcessor{}).Extract(context.Background(), src)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if m.Title != "Bomb" {
		t.Errorf("title = %q, want Bomb", m.Title)
	}
	if len(m.CoverBytes) != 0 {
		t.Errorf("cover = %d bytes, want none past the cap", len(m.CoverBytes))
	}
}

// Front matter is one marker over one walk: text keeps the nav document,
// narration drops it. A reading guide or an MCP client is served by a
// table of contents; nobody is served by hearing one read aloud.
func TestEPUBFrontMatterIsTextButNotNarration(t *testing.T) {
	src := buildEPUB(t, "OEBPS/content.opf", `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <manifest>
    <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
    <item id="c1" href="one.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine><itemref idref="nav"/><itemref idref="c1"/></spine>
</package>`,
		epubFile{"OEBPS/nav.xhtml", xhtml(`<nav><ol><li><a href="one.xhtml">Chapter One</a></li></ol></nav>`)},
		epubFile{"OEBPS/one.xhtml", xhtml(`<p>Real prose.</p>`)},
	)

	text, _, err := ExtractEPUBText(context.Background(), src, noLimit)
	if err != nil {
		t.Fatalf("ExtractEPUBText: %v", err)
	}
	if text != "Chapter One Real prose." {
		t.Errorf("text = %q, want the table of contents and the prose", text)
	}

	segs, err := ExtractEPUBSegments(context.Background(), src, SegmentOptions{})
	if err != nil {
		t.Fatalf("ExtractEPUBSegments: %v", err)
	}
	if len(segs) != 1 || segs[0].Text != "Real prose." {
		t.Errorf("segments = %+v, want the prose alone", segs)
	}
}
