// SPDX-License-Identifier: AGPL-3.0-or-later

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/blackforge/embookshelf/internal/jobs"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/service"
	"github.com/blackforge/embookshelf/internal/service/servicetest"
	"github.com/blackforge/embookshelf/internal/storage/local"
)

// renditionRouteCase adapts one artifact's generate route to the shared
// gate suite: how to build a Handler around the fakes, how to invoke
// the route, and what a success must have enqueued.
type renditionRouteCase struct {
	// build returns a Handler whose artifact store is wired (or nil when
	// withStore is false) plus probes for the started row and the queue.
	build   func(withStore bool, settings *fakeAppSettings, q *captureQueue) (*Handler, func() bool)
	invoke  func(h *Handler, c *gin.Context, s bookScope)
	jobType func(a jobs.Args) bool
	// nonConvertibleRefused is true for the two artifacts whose own gate
	// owns the format axis outright: markdown and the EPUB refuse a
	// non-Convertible book with 415 before any other gate runs. The
	// guide's preflight (#320) does not — a metadata-only guide is
	// offered for every format — so its case (false) asserts the
	// opposite: the book reaches the queue like any other.
	nonConvertibleRefused bool
	// notConfiguredSettings builds the settings row this artifact's own
	// gate refuses on before ever reaching the queue: the converter row
	// alone for markdown and the EPUB. The guide needs its own admin
	// toggle left on too, or its availability gate — not the converter
	// one this subtest means to exercise — would be what answers first;
	// that gate is already pinned on its own by
	// TestBookGuideGenerateIsA503WhenGuidesAreOff.
	notConfiguredSettings func() *fakeAppSettings
}

// TestRenditionGenerateGateChain — the one gate-order suite for every
// generate button (#303, #320): nil store → Convertible → requireConverter
// → requireQueue → Start+Enqueue+202, with the guide's own preflight
// standing in for the middle two steps (#320). Ran per artifact, so the
// routes cannot drift the way the deleted
// TestBookEpubGenerateGatesMatchTheMarkdownButton confessed they could.
func TestRenditionGenerateGateChain(t *testing.T) {
	configured := func() *fakeAppSettings {
		return &fakeAppSettings{
			converter: repo.ConverterConfig{Enabled: true, BaseURL: "http://c"},
			guide:     repo.ReadingGuideConfig{Enabled: true},
		}
	}

	artifacts := map[string]renditionRouteCase{
		"markdown": {
			build: func(withStore bool, settings *fakeAppSettings, q *captureQueue) (*Handler, func() bool) {
				store := &fakeRenditions{missing: true}
				h := &Handler{appSettings: settings, queue: q}
				if withStore {
					h.renditions = store
					h.mdRequests = service.NewMarkdownRequests(store, q)
				}
				return h, func() bool { return store.started }
			},
			invoke:                func(h *Handler, c *gin.Context, s bookScope) { h.BookMarkdownGenerate(c, s) },
			jobType:               func(a jobs.Args) bool { _, ok := a.(jobs.MarkdownRenditionArgs); return ok },
			nonConvertibleRefused: true,
			notConfiguredSettings: func() *fakeAppSettings { return &fakeAppSettings{} },
		},
		"epub": {
			build: func(withStore bool, settings *fakeAppSettings, q *captureQueue) (*Handler, func() bool) {
				store := &fakeEpubRenditions{missing: true}
				h := &Handler{appSettings: settings, queue: q}
				if withStore {
					h.epubRenditions = store
					h.epubRequests = service.NewEpubRequests(store, q)
				}
				return h, func() bool { return store.started }
			},
			invoke:                func(h *Handler, c *gin.Context, s bookScope) { h.BookEpubGenerate(c, s) },
			jobType:               func(a jobs.Args) bool { _, ok := a.(jobs.EpubRenderArgs); return ok },
			nonConvertibleRefused: true,
			notConfiguredSettings: func() *fakeAppSettings { return &fakeAppSettings{} },
		},
		// The reading guide (#320): no tracking row to Start, so "started"
		// collapses onto "reached the queue" — there is no separate
		// pending state for a guide request the way #317 gives markdown
		// and the EPUB one. Its own format preflight
		// (guidePreflightConvertible) stands in for the built-in
		// Convertible→requireConverter pair via renditionRouteSpec's
		// formatGate, which is why h.renditions is wired here too: the
		// preflight only engages the converter gate for a Convertible
		// book when it has a rendition store to consult.
		"guide": {
			build: func(withStore bool, settings *fakeAppSettings, q *captureQueue) (*Handler, func() bool) {
				h := &Handler{
					appSettings: settings,
					queue:       q,
					renditions:  &fakeRenditions{missing: true},
				}
				if withStore {
					h.guides = &fakeReadingGuideStore{missing: true}
				}
				return h, func() bool { return q != nil && len(q.enqueued) > 0 }
			},
			invoke:                func(h *Handler, c *gin.Context, s bookScope) { h.BookGuideGenerate(c, s) },
			jobType:               func(a jobs.Args) bool { _, ok := a.(jobs.ReadingGuideArgs); return ok },
			nonConvertibleRefused: false,
			notConfiguredSettings: func() *fakeAppSettings {
				return &fakeAppSettings{guide: repo.ReadingGuideConfig{Enabled: true}}
			},
		},
	}

	for name, art := range artifacts {
		t.Run(name, func(t *testing.T) {
			t.Run("nil store answers 503", func(t *testing.T) {
				q := &captureQueue{}
				h, _ := art.build(false, configured(), q)
				c, rec := settingsCtx(t, http.MethodPost, "/x", "")
				art.invoke(h, c, pdfScope())
				if httpStatus(c, rec) != http.StatusServiceUnavailable {
					t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
				}
			})

			t.Run("non-convertible book at the format gate", func(t *testing.T) {
				q := &captureQueue{}
				h, started := art.build(true, configured(), q)
				s := pdfScope()
				s.Book.Format = "EPUB"
				c, rec := settingsCtx(t, http.MethodPost, "/x", "")
				art.invoke(h, c, s)

				if art.nonConvertibleRefused {
					if httpStatus(c, rec) != http.StatusUnsupportedMediaType {
						t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
					}
					if started() || len(q.enqueued) != 0 {
						t.Fatal("a non-convertible book reached the row or the queue")
					}
					return
				}
				// The guide's own preflight is permissive on format
				// (#320): a non-Convertible book reaches the queue like
				// any other, since a metadata-only guide asks nothing of
				// the converter.
				if httpStatus(c, rec) != http.StatusAccepted {
					t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
				}
				if !started() || len(q.enqueued) != 1 {
					t.Fatal("a non-convertible guide request never reached the queue")
				}
			})

			t.Run("not configured refused verbatim", func(t *testing.T) {
				q := &captureQueue{}
				h, started := art.build(true, art.notConfiguredSettings(), q)
				c, rec := settingsCtx(t, http.MethodPost, "/x", "")
				art.invoke(h, c, pdfScope())
				if httpStatus(c, rec) != http.StatusServiceUnavailable {
					t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), "converter extension is not configured") {
					t.Fatalf("body = %s", rec.Body.String())
				}
				if started() || len(q.enqueued) != 0 {
					t.Fatal("an unconfigured converter reached the row or the queue")
				}
			})

			t.Run("no queue answers 503 after the converter gate", func(t *testing.T) {
				h, started := art.build(true, configured(), nil)
				h.queue = nil
				c, rec := settingsCtx(t, http.MethodPost, "/x", "")
				art.invoke(h, c, pdfScope())
				if httpStatus(c, rec) != http.StatusServiceUnavailable {
					t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
				}
				if started() {
					t.Fatal("the row went pending with no queue to work it")
				}
			})

			t.Run("happy path starts the row then enqueues", func(t *testing.T) {
				q := &captureQueue{}
				h, started := art.build(true, configured(), q)
				c, rec := settingsCtx(t, http.MethodPost, "/x", "")
				art.invoke(h, c, pdfScope())
				if httpStatus(c, rec) != http.StatusAccepted {
					t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
				}
				if !started() || len(q.enqueued) != 1 || !art.jobType(q.enqueued[0]) {
					t.Fatalf("started = %v, enqueued = %+v", started(), q.enqueued)
				}
			})
		})
	}
}

// TestRenditionGenerateStartsTheConversionItWaitsFor — an artifact built
// from the Markdown rendition has that rendition pending before the 202,
// so a status poll started by the click has something to follow. A failed
// one is converted again: the jobs never retry it on their own, so the
// click is the only per-book way out. A rendition that needs nothing is
// left alone.
func TestRenditionGenerateStartsTheConversionItWaitsFor(t *testing.T) {
	convert := jobs.MarkdownRenditionArgs{}.Kind()
	artifacts := map[string]struct {
		invoke func(h *Handler, c *gin.Context, s bookScope)
		own    string
	}{
		"epub":  {func(h *Handler, c *gin.Context, s bookScope) { h.BookEpubGenerate(c, s) }, jobs.EpubRenderArgs{}.Kind()},
		"guide": {func(h *Handler, c *gin.Context, s bookScope) { h.BookGuideGenerate(c, s) }, jobs.ReadingGuideArgs{}.Kind()},
	}
	renditions := map[string]struct {
		store   fakeRenditions
		convert bool
	}{
		"missing":    {fakeRenditions{missing: true}, true},
		"stale":      {fakeRenditions{row: model.MarkdownRendition{State: model.RenditionReady, SourceContentHash: []byte{0xff}}}, true},
		"failed":     {fakeRenditions{row: model.MarkdownRendition{State: model.RenditionFailed, Error: "converter: connection refused"}}, true},
		"converting": {fakeRenditions{row: model.MarkdownRendition{State: model.RenditionRunning}}, false},
		"ready":      {fakeRenditions{row: model.MarkdownRendition{State: model.RenditionReady, SourceContentHash: []byte{0x01}}}, false},
	}
	for name, art := range artifacts {
		for state, r := range renditions {
			t.Run(name+" "+state, func(t *testing.T) {
				q, store, epubs := &captureQueue{}, r.store, &fakeEpubRenditions{missing: true}
				feed := service.NewMarkdownFeed(&store, service.NewBookOps(nil, nil), q)
				feed.CurrentHash = func(context.Context, model.Book) []byte { return []byte{0x01} }
				feed.Open = func(context.Context, model.Book, string) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("text")), nil
				}
				h := &Handler{
					appSettings: &fakeAppSettings{
						converter: repo.ConverterConfig{Enabled: true, BaseURL: "http://c"},
						guide:     repo.ReadingGuideConfig{Enabled: true},
					},
					queue: q, renditions: &store, markdown: feed,
					epubRenditions: epubs, epubRequests: service.NewEpubRequests(epubs, q),
					guides: &fakeReadingGuideStore{missing: true},
				}
				c, rec := settingsCtx(t, http.MethodPost, "/x", "")
				art.invoke(h, c, pdfScope())
				if httpStatus(c, rec) != http.StatusAccepted {
					t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
				}

				want := []string{art.own}
				if r.convert {
					want = []string{convert, art.own}
				}
				var got []string
				for _, a := range q.enqueued {
					got = append(got, a.Kind())
				}
				if !slices.Equal(got, want) {
					t.Errorf("queued %v, want %v", got, want)
				}
				if store.started != r.convert {
					t.Errorf("markdown row started = %v, want %v", store.started, r.convert)
				}
			})
		}
	}
}

// --- the serve leg (#316) -------------------------------------------------

// renditionServeState names the states the shared serve suite drives
// every artifact through: the seam missing, nothing generated, a run
// that has not finished, a ready row whose artifact pointer leads
// nowhere, and the one state a download is offered for.
type renditionServeState string

const (
	serveNoRow    renditionServeState = "no row"
	serveNotReady renditionServeState = "not ready"
	serveNoBytes  renditionServeState = "ready without bytes"
	serveReady    renditionServeState = "ready"
)

// renditionServeCase adapts one artifact's serve route to the shared
// suite: a Handler for every state the chain must refuse, one whose
// artifact is ready, and how the route is invoked.
type renditionServeCase struct {
	// unwired is the artifact with its seam missing. It answers the same
	// 404 and the same sentence as a book that has none: a ?rendition=
	// arm must not claim a book has an artifact this install cannot
	// serve.
	unwired func(t *testing.T) (*Handler, model.Book)
	// refused are the row states no download is offered for. Every one
	// answers 404 with the artifact's one sentence.
	refused map[renditionServeState]func(t *testing.T) (*Handler, model.Book)
	noneMsg string
	// served is the ready artifact with its bytes in the library.
	served func(t *testing.T) (*Handler, model.Book)
	// query asks that route for an attachment — empty for markdown,
	// whose route is a download route and always answers with one.
	query    string
	mime     string
	filename string
	body     string
	invoke   func(h *Handler, c *gin.Context, book model.Book)
}

// TestRenditionServeGateChain — the one gate-order suite for both
// ?rendition= serve legs (#316): unwired seam → no row → not ready → a
// pointer the library cannot resolve → the bytes, with the artifact's
// own sentence on every refusal and its own download name on the
// answer. Ran per artifact, so the narration and the generated EPUB
// cannot drift apart the way two copied chains could.
//
// The markdown rendition is not here: its route is its own chain, and
// its gates are TestBookMarkdownDownloadGateChain, the same subtests
// against the same fixtures.
func TestRenditionServeGateChain(t *testing.T) {
	artifacts := map[string]renditionServeCase{
		"epub":      epubServeCase(),
		"narration": narrationServeCase(),
	}

	for name, art := range artifacts {
		t.Run(name, func(t *testing.T) {
			t.Run("an unwired seam refuses before any lookup", func(t *testing.T) {
				h, book := art.unwired(t)
				c, rec := renditionServeCtx(t, art.query)
				art.invoke(h, c, book)

				if httpStatus(c, rec) != http.StatusNotFound {
					t.Fatalf("status = %d, want 404 (body %s)", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), art.noneMsg) {
					t.Fatalf("body = %s, want %q", rec.Body.String(), art.noneMsg)
				}
			})

			for state, build := range art.refused {
				t.Run(string(state)+" is not found", func(t *testing.T) {
					h, book := build(t)
					c, rec := renditionServeCtx(t, art.query)
					art.invoke(h, c, book)

					if httpStatus(c, rec) != http.StatusNotFound {
						t.Fatalf("status = %d, want 404 (body %s)", rec.Code, rec.Body.String())
					}
					if !strings.Contains(rec.Body.String(), art.noneMsg) {
						t.Fatalf("body = %s, want %q", rec.Body.String(), art.noneMsg)
					}
				})
			}

			t.Run("ready serves the bytes under its own download name", func(t *testing.T) {
				h, book := art.served(t)
				c, rec := renditionServeCtx(t, art.query)
				art.invoke(h, c, book)

				if httpStatus(c, rec) != http.StatusOK {
					t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
				}
				if got := rec.Body.String(); got != art.body {
					t.Fatalf("body = %q, want %q", got, art.body)
				}
				if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, art.mime) {
					t.Fatalf("Content-Type = %q, want %q", got, art.mime)
				}
				if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, art.filename) {
					t.Fatalf("Content-Disposition = %q, want %q", got, art.filename)
				}
			})
		})
	}
}

// renditionServeCtx drives a serve route the way the file route does
// after bookScoped: a resolved scope and whatever the caller asked for.
func renditionServeCtx(t *testing.T, query string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	return settingsCtx(t, http.MethodGet, "/api/v1/books/b1/file"+query, "")
}

// epubRenditionKey is where a generated EPUB lives, in the vocabulary
// files.location is stored in: relative to the library root.
const epubRenditionKey = "Author/Rendered Book/book.epub"

var epubRenditionBytes = []byte("PK-generated-epub")

// epubServeCase wires the ?rendition=epub arm of the file route.
func epubServeCase() renditionServeCase {
	danglingFileID := "no-such-file"
	// A handle with no files behind it: the row points at a files row
	// the library cannot resolve, which is the locate step's own 404.
	blindStore := fakeLibStore{handle: &service.LibraryHandle{}}
	withLibStore := func(store epubRenditionStore) (*Handler, model.Book) {
		return &Handler{epubRenditions: store, libStore: blindStore},
			model.Book{ID: "b1", Title: "Rendered Book"}
	}
	return renditionServeCase{
		unwired: func(*testing.T) (*Handler, model.Book) {
			return &Handler{libStore: blindStore}, model.Book{ID: "b1", Title: "Rendered Book"}
		},
		noneMsg: "this book has no generated EPUB",
		refused: map[renditionServeState]func(t *testing.T) (*Handler, model.Book){
			serveNoRow: func(*testing.T) (*Handler, model.Book) {
				return withLibStore(&fakeEpubRenditions{missing: true})
			},
			serveNotReady: func(*testing.T) (*Handler, model.Book) {
				return withLibStore(&fakeEpubRenditions{row: model.EpubRendition{
					State: model.RenditionRunning,
				}})
			},
			serveNoBytes: func(*testing.T) (*Handler, model.Book) {
				return withLibStore(&fakeEpubRenditions{row: model.EpubRendition{
					State: model.RenditionReady,
				}})
			},
			"pointing at a file the library lost": func(*testing.T) (*Handler, model.Book) {
				return withLibStore(&fakeEpubRenditions{row: model.EpubRendition{
					State: model.RenditionReady, FileID: &danglingFileID,
				}})
			},
		},
		served:   epubServed,
		query:    "?rendition=epub&download=1",
		mime:     model.MIMEForFormat("EPUB"),
		filename: `filename="Rendered Book.epub"`,
		body:     string(epubRenditionBytes),
		invoke: func(h *Handler, c *gin.Context, book model.Book) {
			h.serveEpubRendition(c, book)
		},
	}
}

// epubServed builds a library holding one book whose generated EPUB is
// a real files row over a real LibraryStore — the files-row lookup and
// the storage key rule are the ones production runs. The tracking row
// stays a fake: what it points at is the subject here, not how it is
// stored.
func epubServed(t *testing.T) (*Handler, model.Book) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, filepath.FromSlash(epubRenditionKey))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, epubRenditionBytes, 0o600); err != nil {
		t.Fatalf("write epub: %v", err)
	}
	rootedAtSlash, err := local.New("/")
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}

	lib := model.Library{ID: "lib-rendered", Name: "Rendered", Root: &root}
	book := model.Book{
		ID:        "book-rendered",
		LibraryID: lib.ID,
		Title:     "Rendered Book",
		Author:    "Author",
		Format:    "PDF",
	}
	// The generated EPUB is an ordinary files row beside the book's own
	// file; what makes it the rendition is the tracking row pointing at
	// it (ADR-0034). servicetest carries the rows in memory — the store
	// and the key rule are still production's (#338).
	renderedID := "file-rendered-epub"
	files := servicetest.NewFiles().Add(book.ID, model.File{
		ID:          renderedID,
		LibraryID:   lib.ID,
		BookID:      book.ID,
		Location:    epubRenditionKey,
		Format:      "EPUB",
		Size:        int64(len(epubRenditionBytes)),
		Mtime:       time.Now(),
		LastScanned: time.Now(),
	})

	return &Handler{
		epubRenditions: &fakeEpubRenditions{row: model.EpubRendition{
			BookID: book.ID, State: model.RenditionReady, FileID: &renderedID,
		}},
		libStore: servicetest.NewStore(servicetest.StoreOptions{
			Libraries: []model.Library{lib},
			Storage:   rootedAtSlash,
			Files:     files,
		}),
	}, book
}

// narrationServeCase wires the ?rendition=audio arm — the third adapter
// of the seam, and the one ADR-0025 is about.
func narrationServeCase() renditionServeCase {
	narration := func(state renditionServeState) func(t *testing.T) (*Handler, model.Book) {
		return func(t *testing.T) (*Handler, model.Book) {
			t.Helper()
			f := narrationServeFixture(t, state)
			return f.h, f.book
		}
	}
	return renditionServeCase{
		unwired: func(*testing.T) (*Handler, model.Book) {
			// No library store: nothing to resolve the audio through.
			return &Handler{}, model.Book{ID: "b1", Title: "Narrated Book"}
		},
		noneMsg: "this book has no generated narration",
		refused: map[renditionServeState]func(t *testing.T) (*Handler, model.Book){
			serveNoRow:    narration(serveNoRow),
			serveNotReady: narration(serveNotReady),
			serveNoBytes:  narration(serveNoBytes),
			"pointing at a file the library lost": func(t *testing.T) (*Handler, model.Book) {
				f := narrationServeFixture(t, serveReady)
				// A ready run over a handle with no files behind it.
				f.h.libStore = fakeLibStore{handle: &service.LibraryHandle{}}
				return f.h, f.book
			},
		},
		served:   narration(serveReady),
		query:    "?rendition=audio&download=1",
		mime:     "audio/mpeg",
		filename: `filename="Narrated Book.mp3"`,
		body:     string(narrationBytes),
		invoke: func(h *Handler, c *gin.Context, book model.Book) {
			h.serveNarrationRendition(c, book)
		},
	}
}

// narrationServeFixture is the local-library narration fixture in a
// chosen state — the same wiring TestNarrationServesALocalLibrary uses.
func narrationServeFixture(t *testing.T, state renditionServeState) narrationFixture {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, filepath.FromSlash(narrationLocationKey))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, narrationBytes, 0o600); err != nil {
		t.Fatalf("write mp3: %v", err)
	}
	fs, err := local.New("/")
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	return newNarrationFixtureIn(t, fs, root, "", state)
}

// TestBookFileWritesTheOneContentDispositionSentence — the book file
// route is the fourth download surface, and the header it writes is the
// same sentence the three renditions write: RFC 6266's bare filename=
// carrying the ASCII degrade for old clients, plus the extended
// UTF-8 form carrying the real name. Pinned whole, because the halves
// are only useful together.
func TestBookFileWritesTheOneContentDispositionSentence(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "book.epub")
	if err := os.WriteFile(path, []byte("epub-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &Handler{libStore: servicetest.NewStore(servicetest.StoreOptions{
		Libraries: []model.Library{{ID: "lib1", Root: &root}},
		Files:     servicetest.NewFiles().Add("b1", model.File{Location: "book.epub", Format: "EPUB"}),
	})}
	book := model.Book{ID: "b1", LibraryID: "lib1", Title: "Sœur", Author: "Élan", Format: "EPUB"}
	scope := bookScope{UserID: "u1", Book: book}

	t.Run("inline until a download is asked for", func(t *testing.T) {
		c, rec := settingsCtx(t, http.MethodGet, "/api/v1/books/b1/file", "")
		h.BookFile(c, scope)

		if httpStatus(c, rec) != http.StatusOK {
			t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Disposition"); got != "" {
			t.Fatalf("Content-Disposition = %q, want none for the in-browser reader", got)
		}
	})

	t.Run("?download names the file both ways", func(t *testing.T) {
		c, rec := settingsCtx(t, http.MethodGet, "/api/v1/books/b1/file?download=1", "")
		h.BookFile(c, scope)

		if httpStatus(c, rec) != http.StatusOK {
			t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
		}
		want := `attachment; filename="_lan - S_ur.epub"; filename*=UTF-8''%C3%89lan%20-%20S%C5%93ur.epub`
		if got := rec.Header().Get("Content-Disposition"); got != want {
			t.Fatalf("Content-Disposition = %q, want %q", got, want)
		}
	})
}
