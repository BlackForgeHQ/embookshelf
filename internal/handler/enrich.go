// SPDX-License-Identifier: AGPL-3.0-or-later

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/provider"
	"github.com/blackforge/embookshelf/internal/service"
)

// enrichMatchDTO mirrors provider.Match for the SPA. camelCase on the wire
// so the React form can render [t, ...authors] directly from the response.
type enrichMatchDTO struct {
	Source      string   `json:"source"`
	SourceID    string   `json:"sourceId"`
	Title       string   `json:"title"`
	Authors     []string `json:"authors"`
	Description string   `json:"description,omitempty"`
	Publisher   string   `json:"publisher,omitempty"`
	Year        int      `json:"year,omitempty"`
	ISBN        string   `json:"isbn,omitempty"`
	Series      string   `json:"series,omitempty"`
	Categories  []string `json:"categories,omitempty"`
	Language    string   `json:"language,omitempty"`
	CoverURL    string   `json:"coverUrl,omitempty"`
	Confidence  int      `json:"confidence"`
}

func toEnrichMatchDTO(m provider.Match) enrichMatchDTO {
	authors := m.Authors
	if authors == nil {
		authors = []string{}
	}
	cats := m.Categories
	if cats == nil {
		cats = []string{}
	}
	return enrichMatchDTO{
		Source:      string(m.Source),
		SourceID:    m.SourceID,
		Title:       m.Title,
		Authors:     authors,
		Description: m.Description,
		Publisher:   m.Publisher,
		Year:        m.Year,
		ISBN:        m.ISBN,
		Series:      m.Series,
		Categories:  cats,
		Language:    m.Language,
		CoverURL:    m.CoverURL,
		Confidence:  m.Confidence,
	}
}

// writeSearchError answers a provider search that has no result to give. A
// round nobody answered is the providers' failure and says so, rather than
// passing for "no match"; a caller who has gone needs no answer.
func writeSearchError(c *gin.Context, op string, err error) {
	switch {
	case errors.Is(err, service.ErrNoProviderAnswered):
		writeError(c, http.StatusBadGateway, err.Error())
	case errors.Is(err, context.Canceled):
		c.Abort()
	default:
		writeServerError(c, op, err)
	}
}

// enrichQuery reads what to search by. A field the request names is taken as
// it is, empty included: the user cleared it. One it leaves out is the book's.
func enrichQuery(c *gin.Context, book model.Book) provider.Query {
	field := func(name, stored string) string {
		if v, sent := c.GetQuery(name); sent {
			return strings.TrimSpace(v)
		}
		return stored
	}
	return provider.Query{
		Title:  field("title", book.Title),
		Author: field("author", book.Author),
		ISBN:   field("isbn", book.ISBN),
	}
}

// EnrichSearch fans a metadata query across every configured provider and
// returns merged, confidence-sorted matches. Query params override the
// book's stored title/author so the user can refine the search from the
// editor form without a PATCH in between.
//
//	?title=<string>
//	?author=<string>
//	?isbn=<string>
func (h *Handler) EnrichSearch(c *gin.Context, s bookScope) {
	q := enrichQuery(c, s.Book)

	result, err := h.enrich.Search(c.Request.Context(), q)
	if err != nil {
		writeSearchError(c, "enrich search", err)
		return
	}

	out := make([]enrichMatchDTO, 0, len(result.Matches))
	for _, m := range result.Matches {
		out = append(out, toEnrichMatchDTO(m))
	}
	providers := make([]string, 0, len(result.QueriedProviders))
	for _, p := range result.QueriedProviders {
		providers = append(providers, string(p))
	}
	c.JSON(http.StatusOK, gin.H{
		"query":     gin.H{"title": q.Title, "author": q.Author, "isbn": q.ISBN},
		"matches":   out,
		"providers": providers,
	})
}

// EnrichStream runs the same fan-out as EnrichSearch but streams each
// match as an SSE frame so the UI can render results progressively
// instead of waiting on the slowest provider. Query params mirror
// EnrichSearch; a single `done` event closes the stream.
//
// Frames:
//
//	event: match    data: <enrichMatchDTO JSON>
//	event: provider-error  data: {"provider":"...","error":"..."}
//	event: done     data: {"providers":["..."]}
//
// Client disconnect cancels the request context, which cancels every
// in-flight provider HTTP call via net/http's context integration.
func (h *Handler) EnrichStream(c *gin.Context, s bookScope) {
	q := enrichQuery(c, s.Book)

	// SSE headers must land before the first write; once Gin buffers
	// anything else the browser won't upgrade the response.
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
	c.Writer.Flush()

	stream := h.enrich.SearchStream(c.Request.Context(), q)
	ctx := c.Request.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-stream:
			if !ok {
				return
			}
			if ev.Done {
				queried := make([]string, 0, len(ev.Queried))
				for _, p := range ev.Queried {
					queried = append(queried, string(p))
				}
				payload, _ := json.Marshal(gin.H{"providers": queried})
				_, _ = fmt.Fprintf(c.Writer, "event: done\ndata: %s\n\n", payload)
				c.Writer.Flush()
				return
			}
			if ev.Err != nil {
				payload, _ := json.Marshal(gin.H{
					"provider": string(ev.Provider),
					"error":    ev.Err.Error(),
				})
				_, _ = fmt.Fprintf(c.Writer, "event: provider-error\ndata: %s\n\n", payload)
				c.Writer.Flush()
				continue
			}
			if ev.Match == nil {
				continue
			}
			dto := toEnrichMatchDTO(*ev.Match)
			payload, err := json.Marshal(dto)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(c.Writer, "event: match\ndata: %s\n\n", payload)
			c.Writer.Flush()
		}
	}
}

// applyMetadataReq is the body for PUT /books/:id/metadata — apply a
// single user-selected match onto the book, respecting per-field locks.
// `source` + `sourceId` identify the candidate (server trusts the
// client for the payload; the alternative of re-fetching adds latency
// and upstream quota cost for no security gain since the user could
// already PATCH the same fields manually).
type applyMetadataReq struct {
	Source          string   `json:"source"`
	SourceID        string   `json:"sourceId"`
	Title           string   `json:"title"`
	Authors         []string `json:"authors"`
	Description     string   `json:"description,omitempty"`
	Publisher       string   `json:"publisher,omitempty"`
	Year            int      `json:"year,omitempty"`
	ISBN            string   `json:"isbn,omitempty"`
	Series          string   `json:"series,omitempty"`
	Categories      []string `json:"categories,omitempty"`
	Language        string   `json:"language,omitempty"`
	CoverURL        string   `json:"coverUrl,omitempty"`
	MergeCategories bool     `json:"mergeCategories,omitempty"`
	ApplyCover      bool     `json:"applyCover,omitempty"`
}

func (r applyMetadataReq) match() provider.Match {
	return provider.Match{
		Source:      provider.Source(r.Source),
		SourceID:    r.SourceID,
		Title:       r.Title,
		Authors:     r.Authors,
		Description: r.Description,
		Publisher:   r.Publisher,
		Year:        r.Year,
		ISBN:        r.ISBN,
		Series:      r.Series,
		Categories:  r.Categories,
		Language:    r.Language,
		CoverURL:    r.CoverURL,
	}
}

func (r applyMetadataReq) options() service.ApplyOptions {
	return service.ApplyOptions{MergeCategories: r.MergeCategories, ApplyCover: r.ApplyCover}
}

// EnrichPreviewMatch says what EnrichApplyMatch would change if it were sent
// the same body, and writes nothing.
func (h *Handler) EnrichPreviewMatch(c *gin.Context, s bookScope) {
	var body applyMetadataReq
	if !bindJSON(c, &body) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"changes": service.PreviewMatch(s.Book, body.match(), body.options()),
	})
}

// EnrichApplyMatch persists a user-selected provider match onto the
// book, respecting per-field locks and optionally unioning categories
// or pulling the cover.
func (h *Handler) EnrichApplyMatch(c *gin.Context, s bookScope) {
	var body applyMetadataReq
	if !bindJSON(c, &body) {
		return
	}

	_, err := h.enrich.ApplyMatch(c.Request.Context(), s.Book.ID,
		body.match(), body.options(), service.TriggerApplyEnrichment)

	// The write's result goes to the seam whole: it maps a fatal error to
	// a status and a degradation to warnings on the 200. The reload it
	// performs is what picks up the cover flags the cover-from-url import
	// set after the metadata was written.
	h.writeBookDetail(c, s.UserID, s.Book.ID, err)
}

// toggleFieldLocksReq flips the lock flag for one or more metadata
// fields on a single book. `locks` is a sparse map — only mentioned
// fields change. Field keys are model.LockField values.
type toggleFieldLocksReq struct {
	Locks map[string]bool `json:"locks"`
}

// EnrichToggleFieldLocks updates per-field lock flags. Unknown keys are
// rejected so a typo doesn't silently vanish.
func (h *Handler) EnrichToggleFieldLocks(c *gin.Context, s bookScope) {
	userID, id := s.UserID, s.Book.ID

	var body toggleFieldLocksReq
	if !bindJSON(c, &body) {
		return
	}

	// Validation and application are the same lookup: a key that
	// passes ParseLockField is a key BookLocks.Set will write. The two
	// used to be separate walks over the vocabulary, which is how a
	// field could be accepted, validated, and then silently ignored.
	parsed := make(map[model.LockField]bool, len(body.Locks))
	for field, v := range body.Locks {
		f, ok := model.ParseLockField(field)
		if !ok {
			writeError(c, http.StatusBadRequest, "unknown lock field: "+field)
			return
		}
		parsed[f] = v
	}

	h.writeBookDetail(c, userID, id, h.lib.UpdateBookMetadata(c.Request.Context(), id, func(b *model.Book) {
		for f, v := range parsed {
			b.Locks.Set(f, v)
		}
	}))
}

// isbnLookupReq drives POST /books/metadata/isbn-lookup. Walks enabled
// providers in catalog order and returns the first hit.
type isbnLookupReq struct {
	ISBN string `json:"isbn"`
}

// EnrichISBNLookup runs the ISBN chain and returns the best candidate
// or 404 if no provider has a hit, 502 if none of them answered. Used by bulk import flows that want
// a one-shot metadata fetch from a bare ISBN.
func (h *Handler) EnrichISBNLookup(c *gin.Context, _ string) {
	var body isbnLookupReq
	if !bindJSON(c, &body) {
		return
	}
	if strings.TrimSpace(body.ISBN) == "" {
		writeError(c, http.StatusBadRequest, "isbn is required")
		return
	}
	match, src, err := h.enrich.LookupByISBN(c.Request.Context(), body.ISBN)
	if err != nil {
		writeSearchError(c, "isbn lookup", err)
		return
	}
	if match == nil {
		writeError(c, http.StatusNotFound, "no provider matched this ISBN")
		return
	}
	dto := toEnrichMatchDTO(*match)
	c.JSON(http.StatusOK, gin.H{"provider": string(src), "match": dto})
}

type coverFromURLReq struct {
	URL string `json:"url"`
}

type coverFromURLResp struct {
	CoverMime string `json:"coverMime"`
}

// EnrichApplyCover downloads a cover from an allow-listed provider URL,
// stores it in the coverstore, and flips has_cover on the book row. The
// service refuses non-HTTPS URLs, non-allow-listed hosts, non-image
// content types, and payloads larger than 10 MB — so this endpoint can't
// be turned into an open proxy.
// The enrich service enforces no ACL of its own; the book-scoped seam is
// what guarantees the id names a real book before the cover pipeline runs.
func (h *Handler) EnrichApplyCover(c *gin.Context, s bookScope) {
	id := s.Book.ID

	var body coverFromURLReq
	if !bindJSON(c, &body) {
		return
	}
	if strings.TrimSpace(body.URL) == "" {
		writeError(c, http.StatusBadRequest, "url is required")
		return
	}

	mime, err := h.enrich.ImportCoverFromURL(c.Request.Context(), id, body.URL)
	if err != nil {
		if errors.Is(err, service.ErrBadCoverURL) {
			writeError(c, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, service.ErrNoCover) {
			writeError(c, http.StatusNotFound, err.Error())
			return
		}
		writeServerError(c, "cover-from-url", err)
		return
	}
	c.JSON(http.StatusOK, coverFromURLResp{CoverMime: mime})
}

// EnrichRemoveCover clears the cover for a book: flips has_cover off,
// nulls cover_mime + cover_hash, and best-effort deletes the legacy
// id-keyed file. Hashed cover bytes are kept (content-addressed; may be
// shared with other books). Idempotent — removing again is a no-op.
func (h *Handler) EnrichRemoveCover(c *gin.Context, s bookScope) {
	id := s.Book.ID
	if err := h.enrich.ClearCover(c.Request.Context(), id); err != nil {
		writeServerError(c, "remove cover", err)
		return
	}
	c.Status(http.StatusNoContent)
}
