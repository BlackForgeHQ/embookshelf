// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"fmt"

	"github.com/blackforge/embookshelf/internal/jobs"
	"github.com/blackforge/embookshelf/internal/repo"
)

// guideCandidateLister is the slice of BookReadingGuideRepo the runner
// reads. The exclusion of hand-edited guides lives in that query, not
// here — one place decides what a run may overwrite.
type guideCandidateLister interface {
	ListGuideCandidates(ctx context.Context) ([]repo.GuideCandidate, error)
	CountCoverage(ctx context.Context) (total, done int, err error)
}

// guideRunSettings is what sizes a run. Read per estimate, as the job
// reads it per book, so the number an admin approves is not the one that
// was true at boot.
type guideRunSettings interface {
	GetReadingGuide(ctx context.Context) (repo.ReadingGuideConfig, error)
	GetConverter(ctx context.Context) (repo.ConverterConfig, error)
}

// GuideEstimate is the pre-flight shown before a run starts. ADR-0024 §4
// requires cost to follow visibly from an explicit action, and a number
// nobody sees until the bill arrives does not qualify.
type GuideEstimate struct {
	// Books is how many would be processed.
	Books int
	// FullTextBooks is how many send book text, each up to the cap.
	FullTextBooks int
	// NeedConverter is how many can only be read through the converter
	// while it is not configured. Their jobs fail before the model is
	// asked (ADR-0033 §5), so they cost nothing and get no guide.
	NeedConverter int
	// MaxInputTokens is a ceiling, not a prediction. It assumes every
	// full-text book fills the cap, which most real books do — a
	// 300-page EPUB extracts to roughly nine times it.
	MaxInputTokens int
	// TotalBooks and BooksWithGuide describe the library rather than this
	// run, so a progress bar built from them survives a page reload, a
	// restart, and a run someone started yesterday.
	TotalBooks     int
	BooksWithGuide int
}

// metadataPromptTokens is the rough cost of a metadata-only prompt:
// title, author, blurb, genres and the instructions.
const metadataPromptTokens = 400

// charsPerToken is the usual English approximation. Precision is not the
// point — the estimate exists to tell an admin whether they are about to
// spend cents or hundreds of dollars.
const charsPerToken = 4

// GuideRunner starts and sizes bulk guide generation (ADR-0024 §4). It
// also owns the guide's one RenditionRequests instance: the guide is
// the artifact with no tracking row, so its request degrades to a plain
// enqueue (nil RenditionRequestRows) — and both the per-book button and
// the bulk run ask this instance, so there is one request vocabulary,
// not a module for bulk and a hand enqueue beside it (#336).
type GuideRunner struct {
	candidates guideCandidateLister
	settings   guideRunSettings
	text       *BookText
	requests   *RenditionRequests
}

func NewGuideRunner(c guideCandidateLister, enq jobs.Enqueuer, settings guideRunSettings, text *BookText) *GuideRunner {
	r := &GuideRunner{candidates: c, settings: settings, text: text}
	r.requests = &RenditionRequests{
		enq:  enq,
		args: func(bookID string) jobs.Args { return jobs.ReadingGuideArgs{BookID: bookID} },
		candidates: func(ctx context.Context) ([]string, error) {
			rows, err := c.ListGuideCandidates(ctx)
			if err != nil {
				return nil, fmt.Errorf("list guide candidates: %w", err)
			}
			ids := make([]string, 0, len(rows))
			for _, row := range rows {
				ids = append(ids, row.BookID)
			}
			return ids, nil
		},
	}
	return r
}

// RequestOne queues one book's guide through the shared request module —
// the same instance Start drives, so the button and the bulk run cannot
// drift apart in how a request is made.
func (r *GuideRunner) RequestOne(ctx context.Context, bookID string) error {
	return r.requests.One(ctx, bookID)
}

// Estimate sizes a run without reading a single book.
//
// Counting exactly would mean extracting every EPUB in the library to
// answer "should I start?", which on an S3-backed library is a full
// download of everything. BookText answers from the format alone, so the
// ceiling is free — and since the cap binds for nearly every real book,
// the ceiling is close to the truth for the books that dominate the bill.
func (r *GuideRunner) Estimate(ctx context.Context) (GuideEstimate, error) {
	rows, err := r.candidates.ListGuideCandidates(ctx)
	if err != nil {
		return GuideEstimate{}, fmt.Errorf("list guide candidates: %w", err)
	}
	total, done, err := r.candidates.CountCoverage(ctx)
	if err != nil {
		return GuideEstimate{}, fmt.Errorf("count guide coverage: %w", err)
	}
	guides, err := r.settings.GetReadingGuide(ctx)
	if err != nil {
		return GuideEstimate{}, fmt.Errorf("read guide settings: %w", err)
	}
	converter, err := r.settings.GetConverter(ctx)
	if err != nil {
		return GuideEstimate{}, fmt.Errorf("read converter settings: %w", err)
	}
	if guides.TextCap <= 0 {
		guides.TextCap = DefaultGuideTextCap
	}

	est := GuideEstimate{Books: len(rows), TotalBooks: total, BooksWithGuide: done}
	for _, c := range rows {
		path := r.text.TextPath(c.Format)
		switch {
		case path == NoText:
			est.MaxInputTokens += metadataPromptTokens
		case path == TextConverted && !c.Converted && !converter.Configured():
			est.NeedConverter++
		default:
			est.FullTextBooks++
			est.MaxInputTokens += int(guides.TextCap/charsPerToken) + metadataPromptTokens
		}
	}
	return est, nil
}

// Start queues one job per candidate through the shared request module
// — the partial-count contract lives on Bulk rather than being restated
// here (#317).
func (r *GuideRunner) Start(ctx context.Context) (int, error) {
	return r.requests.Bulk(ctx)
}
