// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/blackforge/embookshelf/internal/jobs"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
)

type fakeCandidates struct {
	rows        []repo.GuideCandidate
	err         error
	total, done int
}

func (f *fakeCandidates) CountCoverage(context.Context) (int, int, error) {
	if f.err != nil {
		return 0, 0, f.err
	}
	return f.total, f.done, nil
}

func (f *fakeCandidates) ListGuideCandidates(context.Context) ([]repo.GuideCandidate, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.rows, nil
}

// fakeDispatch records the book ids Start handed to the worker pool.
type fakeDispatch struct {
	ids []string
	err error
}

func (f *fakeDispatch) Enqueue(_ context.Context, a jobs.Args) error {
	args, ok := a.(jobs.ReadingGuideArgs)
	if !ok {
		return fmt.Errorf("unexpected job args %T", a)
	}
	if f.err != nil {
		return f.err
	}
	f.ids = append(f.ids, args.BookID)
	return nil
}

// fakeRunSettings is an install with the converter on, unless a test
// turns it off.
type fakeRunSettings struct {
	guides    repo.ReadingGuideConfig
	converter repo.ConverterConfig
}

func (f *fakeRunSettings) GetReadingGuide(context.Context) (repo.ReadingGuideConfig, error) {
	return f.guides, nil
}

func (f *fakeRunSettings) GetConverter(context.Context) (repo.ConverterConfig, error) {
	return f.converter, nil
}

func newTestRunner(c guideCandidateLister, enq jobs.Enqueuer) *GuideRunner {
	return NewGuideRunner(c, enq, &fakeRunSettings{
		guides:    repo.ReadingGuideConfig{TextCap: 48_000},
		converter: repo.ConverterConfig{Enabled: true, BaseURL: "http://converter:6070"},
	}, markdownText(""))
}

func runHarness(rows ...repo.GuideCandidate) (*GuideRunner, *fakeDispatch) {
	cands := &fakeCandidates{rows: rows, total: len(rows), done: 0}
	disp := &fakeDispatch{}
	return newTestRunner(cands, disp), disp
}

// --- estimate ------------------------------------------------------------

// TestEstimateMatchesWhatGenerationSends asks both sides about every
// format there is: a book is estimated as read in full exactly when its
// guide is written from the text, and the ceiling covers the prompt that
// was really sent. The estimate once knew only EPUB, and priced a PDF at
// a thirtieth of its cost.
func TestEstimateMatchesWhatGenerationSends(t *testing.T) {
	long := strings.Repeat("Sand and spice. ", 5_000) // past the 48k cap
	for _, converter := range []bool{true, false} {
		for _, spec := range model.FormatSpecs {
			t.Run(fmt.Sprintf("%s/converter=%v", spec.Format, converter), func(t *testing.T) {
				h := newGuideHarness(t, epubWithText(t, long))
				if converter {
					h.svc.text.Markdown = markdownText(long).Markdown
				}
				b := epubBook()
				b.Format = spec.Format
				got, err := h.svc.Generate(context.Background(), b)
				if err != nil {
					t.Fatalf("Generate: %v", err)
				}

				r, _ := runHarness(repo.GuideCandidate{BookID: b.ID, Format: spec.Format})
				r.text = h.svc.text
				est, err := r.Estimate(context.Background())
				if err != nil {
					t.Fatalf("Estimate: %v", err)
				}
				if full := got.SourceKind == model.GuideSourceFullText; full != (est.FullTextBooks == 1) {
					t.Errorf("guide source = %q, but FullTextBooks = %d", got.SourceKind, est.FullTextBooks)
				}
				if sent := len(h.llm.prompt()) / charsPerToken; est.MaxInputTokens < sent {
					t.Errorf("MaxInputTokens = %d, below the %d sent", est.MaxInputTokens, sent)
				}
			})
		}
	}
}

// With the converter off, a PDF's job fails before the model is asked, so
// it is neither priced nor counted as read — unless it was converted
// while the converter was on.
func TestEstimateWithoutTheConverter(t *testing.T) {
	r, _ := runHarness(
		repo.GuideCandidate{BookID: "1", Format: "PDF"},
		repo.GuideCandidate{BookID: "2", Format: "PDF", Converted: true},
	)
	r.settings.(*fakeRunSettings).converter = repo.ConverterConfig{}

	est, err := r.Estimate(context.Background())
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if est.NeedConverter != 1 || est.FullTextBooks != 1 || est.MaxInputTokens != 12_400 {
		t.Fatalf("estimate = %+v, want one PDF priced and one waiting for the converter", est)
	}
}

// The job reads the cap when it runs, so an estimate made from the boot
// value would be wrong until the next restart.
func TestEstimateFollowsTheCap(t *testing.T) {
	r, _ := runHarness(repo.GuideCandidate{BookID: "1", Format: "EPUB"})
	before, err := r.Estimate(context.Background())
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	r.settings.(*fakeRunSettings).guides.TextCap = 480_000

	after, err := r.Estimate(context.Background())
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if before.MaxInputTokens != 12_400 || after.MaxInputTokens != 120_400 {
		t.Fatalf("tokens = %d, then %d; want 12400, then 120400", before.MaxInputTokens, after.MaxInputTokens)
	}
}

func TestEstimateEmptyLibrary(t *testing.T) {
	r, _ := runHarness()

	est, err := r.Estimate(context.Background())
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if est.Books != 0 || est.MaxInputTokens != 0 {
		t.Fatalf("estimate for an empty run = %+v, want zeroes", est)
	}
}

// --- start ---------------------------------------------------------------

func TestStartEnqueuesEveryCandidate(t *testing.T) {
	r, disp := runHarness(
		repo.GuideCandidate{BookID: "1", Format: "EPUB"},
		repo.GuideCandidate{BookID: "2", Format: "PDF"},
	)

	n, err := r.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if n != 2 {
		t.Fatalf("queued = %d, want 2", n)
	}
	if len(disp.ids) != 2 {
		t.Fatalf("dispatched %v, want both books", disp.ids)
	}
}

// TestStartSkipsHandEditedGuides is enforced by the query the runner
// uses; this pins that the runner does not widen it.
func TestStartUsesTheCandidateQuery(t *testing.T) {
	// The fake returns exactly what the query would: hand-edited guides
	// are already excluded upstream, so the runner must not re-list.
	r, disp := runHarness(repo.GuideCandidate{BookID: "only", Format: "EPUB"})

	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if len(disp.ids) != 1 || disp.ids[0] != "only" {
		t.Fatalf("dispatched %v", disp.ids)
	}
}

// TestStartReportsPartialProgress — one book failing to enqueue must not
// discard the rest, and the caller needs to know how many actually went.
func TestStartSurfacesDispatchFailure(t *testing.T) {
	r, disp := runHarness(repo.GuideCandidate{BookID: "1", Format: "EPUB"})
	disp.err = errors.New("queue down")

	if _, err := r.Start(context.Background()); err == nil {
		t.Fatal("Start returned nil despite the queue rejecting the job")
	}
}

func TestStartSurfacesListFailure(t *testing.T) {
	cands := &fakeCandidates{err: errors.New("db down")}
	r := newTestRunner(cands, &jobs.Deferred{})

	if _, err := r.Start(context.Background()); err == nil {
		t.Fatal("Start returned nil despite the candidate query failing")
	}
}

// TestStartWithNothingToDo — an admin pressing the button twice should
// get "nothing to do", not an error and not a second run.
func TestStartWithNothingToDo(t *testing.T) {
	r, disp := runHarness()

	n, err := r.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if n != 0 || len(disp.ids) != 0 {
		t.Fatalf("queued = %d, dispatched = %v", n, disp.ids)
	}
}

// TestEstimateCarriesLibraryCoverage — the progress bar reads these two
// numbers. They describe the library, not a run, so a reload does not
// reset them and a run started before the last restart still shows.
func TestEstimateCarriesLibraryCoverage(t *testing.T) {
	cands := &fakeCandidates{
		rows:  []repo.GuideCandidate{{BookID: "1", Format: "EPUB"}},
		total: 10,
		done:  9,
	}
	r := newTestRunner(cands, &jobs.Deferred{})

	est, err := r.Estimate(context.Background())
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if est.TotalBooks != 10 || est.BooksWithGuide != 9 {
		t.Fatalf("coverage = %d/%d, want 9/10", est.BooksWithGuide, est.TotalBooks)
	}
}

// --- the per-book request ---------------------------------------------

// RequestOne rides the same nil-rows RenditionRequests instance Start
// does: a request for the guide — the artifact with no tracking row —
// is exactly the enqueue, and both entry points make it the same way
// (#336). This is also the pin on the nil-rows arms of One themselves,
// which used to be documented but never driven.
func TestRequestOneEnqueuesThroughTheSharedInstance(t *testing.T) {
	r, disp := runHarness()

	if err := r.RequestOne(context.Background(), "b9"); err != nil {
		t.Fatalf("RequestOne: %v", err)
	}
	if len(disp.ids) != 1 || disp.ids[0] != "b9" {
		t.Fatalf("enqueued %v, want [b9]", disp.ids)
	}
}

// A refused enqueue surfaces as the caller's error and nothing else
// happens: there is no row to compensate on, and the nil-rows arm must
// not invent one — or panic reaching for it.
func TestRequestOneSurfacesARefusedEnqueue(t *testing.T) {
	r, disp := runHarness()
	disp.err = fmt.Errorf("queue is down")

	err := r.RequestOne(context.Background(), "b9")

	if err == nil || !strings.Contains(err.Error(), "queue is down") {
		t.Fatalf("err = %v, want the queue refusal", err)
	}
	if len(disp.ids) != 0 {
		t.Fatalf("enqueued %v for a refused request", disp.ids)
	}
}
