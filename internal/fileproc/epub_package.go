// SPDX-License-Identifier: AGPL-3.0-or-later

package fileproc

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"path"
	"strings"

	"github.com/blackforge/embookshelf/internal/storage"
)

// epubMaxEntryBytes caps one entry read out of an EPUB. The comic cap in
// kind: an entry that expands past it is a decompression bomb as far as
// the reader can tell, and the archive's own size header is the author's
// claim, so the limit sits on the read itself (readCappedEntry). Real
// chapters are kilobytes and a cover this size is already refused on the
// comic side (comicMaxCoverBytes).
const epubMaxEntryBytes int64 = 32 << 20

// openedEPUB is an EPUB's package read once (CONTEXT.md: Opened EPUB):
// the archive, container.xml, the OPF and the directory every href
// resolves against. Metadata, flattened text, the outline, narration
// segments and the in-file embed are each a reading of it, so the open,
// the href rule and the cap have one home instead of four.
type openedEPUB struct {
	zr *zip.Reader
	// entries indexes the archive by cleaned name, first entry winning,
	// so a read is a lookup rather than a scan of the whole listing.
	entries map[string]*zip.File
	// opfPath is the rootfile path as container.xml spells it — the
	// embed rewrites the entry by that exact name.
	opfPath string
	// base is the OPF's directory. Hrefs in the OPF resolve against it,
	// not the archive root: most EPUBs nest their OPF, so resolving
	// against the root makes every chapter unreadable.
	base string
	opf  []byte
}

// openEPUB opens the package. Nothing can be read without container.xml
// and the OPF, so an over-cap or missing one fails the open; every other
// entry is read later, and on its own terms.
func openEPUB(src storage.Source) (*openedEPUB, error) {
	zr, err := zip.NewReader(src, src.Size())
	if err != nil {
		return nil, fmt.Errorf("open epub: %w", err)
	}
	e := &openedEPUB{zr: zr, entries: make(map[string]*zip.File, len(zr.File))}
	for _, f := range zr.File {
		name := path.Clean(f.Name)
		if _, seen := e.entries[name]; !seen {
			e.entries[name] = f
		}
	}

	container, err := e.read("META-INF/container.xml")
	if err != nil {
		return nil, fmt.Errorf("read container.xml: %w", err)
	}
	var c containerXML
	if err := xml.Unmarshal(container, &c); err != nil {
		return nil, fmt.Errorf("parse container.xml: %w", err)
	}
	for _, rf := range c.Rootfiles {
		if strings.HasSuffix(rf.FullPath, ".opf") {
			e.opfPath = rf.FullPath
			break
		}
	}
	if e.opfPath == "" {
		return nil, fmt.Errorf("no .opf rootfile found")
	}
	if e.opf, err = e.read(e.opfPath); err != nil {
		return nil, fmt.Errorf("read opf: %w", err)
	}
	e.base = path.Dir(e.opfPath)
	return e, nil
}

// read returns one archive entry whole, through the cap.
func (e *openedEPUB) read(name string) ([]byte, error) {
	name = path.Clean(name)
	f, ok := e.entries[name]
	if !ok {
		return nil, fmt.Errorf("%s not in archive", name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return readCappedEntry(rc, name, epubMaxEntryBytes)
}

// resolve turns an OPF href into the archive path it names.
func (e *openedEPUB) resolve(href string) string {
	return path.Join(e.base, href)
}

// spineItem is one readable document in reading order.
type spineItem struct {
	path  string
	title string
	// frontMatter marks the cover, the nav document, the copyright page
	// and their kin. Text keeps them — a reading guide or an MCP client
	// is served by a table of contents — and narration drops them, since
	// nobody is served by hearing one read aloud. One marker over one
	// walk, so the difference is a choice each caller makes in the open.
	frontMatter bool
}

// spine returns the textual documents of the reading order, each with
// its table-of-contents title (tocTitles) and its front-matter mark
// (frontMatterPaths). A spine entry naming no manifest item or a
// non-document is left out; one naming a missing file is kept, and the
// read that follows skips it.
func (e *openedEPUB) spine() ([]spineItem, error) {
	var doc opfSpineDoc
	if err := xml.Unmarshal(e.opf, &doc); err != nil {
		return nil, fmt.Errorf("parse opf: %w", err)
	}
	byID := make(map[string]opfItem, len(doc.Manifest.Items))
	for _, it := range doc.Manifest.Items {
		byID[it.ID] = it
	}
	titles := tocTitles(e, doc.Manifest.Items)
	front := frontMatterPaths(e.base, doc)

	items := make([]spineItem, 0, len(doc.Spine.ItemRefs))
	for _, ref := range doc.Spine.ItemRefs {
		item, ok := byID[ref.IDRef]
		if !ok || !textualMediaTypes[item.MediaType] {
			continue
		}
		p := e.resolve(item.Href)
		items = append(items, spineItem{path: p, title: titles[p], frontMatter: front[p]})
	}
	return items, nil
}
