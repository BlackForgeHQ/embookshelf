// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/gif"
	"image/png"
	"testing"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/provider"
)

// scriptedProvider answers with whatever the test last set.
type scriptedProvider struct {
	id     provider.Source
	calls  int
	asked  provider.Query // the last query
	answer func(ctx context.Context) ([]provider.Match, error)
}

func (p *scriptedProvider) Name() provider.Source { return p.id }
func (p *scriptedProvider) Search(ctx context.Context, q provider.Query) ([]provider.Match, error) {
	p.calls++
	p.asked = q
	return p.answer(ctx)
}

func says(ms ...provider.Match) func(context.Context) ([]provider.Match, error) {
	return func(context.Context) ([]provider.Match, error) { return ms, nil }
}
func fails(err error) func(context.Context) ([]provider.Match, error) {
	return func(context.Context) ([]provider.Match, error) { return nil, err }
}

func outcomeHarness(t *testing.T, ps ...*scriptedProvider) (*EnrichmentService, *fakeProviderSettings, *fakeBookStore) {
	t.Helper()
	settings, books := newFakeProviderSettings(), &fakeBookStore{}
	all := make([]provider.Provider, len(ps))
	for i, p := range ps {
		settings.enabled[string(p.id)] = true
		all[i] = p
	}
	writer, _ := newPipelineWriter(t, books, &recordingSidecarWriter{}, nil)
	return NewEnrichmentService(all, settings, books, &fakeCoverStore{}, writer), settings, books
}

var errUpstream = errors.New("503")

// TestNobodyAnsweredIsNotNoMatch — the two used to be the same empty result,
// so an outage was cached as "no such book" and the auto-enrich job, which
// exists to be retried, reported success.
func TestNobodyAnsweredIsNotNoMatch(t *testing.T) {
	ctx := context.Background()
	dune := provider.Query{Title: "Dune", ISBN: "9780441013593"}

	for _, tc := range []struct {
		name string
		ps   []*scriptedProvider
		want error
	}{
		{"every provider failed", []*scriptedProvider{{id: "a", answer: fails(errUpstream)}, {id: "b", answer: fails(errUpstream)}}, ErrNoProviderAnswered},
		{"one answered, with nothing", []*scriptedProvider{{id: "a", answer: fails(errUpstream)}, {id: "b", answer: says()}}, nil},
		{"one failed, the other had nothing to ask", []*scriptedProvider{{id: "a", answer: fails(errUpstream)}, {id: "b", answer: fails(provider.ErrNotAsked)}}, ErrNoProviderAnswered},
		{"none had anything to ask", []*scriptedProvider{{id: "a", answer: fails(provider.ErrNotAsked)}}, nil},
		{"none enabled", nil, nil},
	} {
		svc, _, _ := outcomeHarness(t, tc.ps...)
		if _, err := svc.Search(ctx, dune); !errors.Is(err, tc.want) {
			t.Errorf("%s: Search = %v, want %v", tc.name, err, tc.want)
		}
		if _, _, err := svc.LookupByISBN(ctx, dune.ISBN); !errors.Is(err, tc.want) {
			t.Errorf("%s: LookupByISBN = %v, want %v", tc.name, err, tc.want)
		}
		if _, err := svc.AutoEnrich(ctx, model.Book{ID: "b1", Title: "Dune", ISBN: dune.ISBN}); !errors.Is(err, tc.want) {
			t.Errorf("%s: AutoEnrich = %v, want %v", tc.name, err, tc.want)
		}
	}
}

// TestAutoEnrichWorksOnceTheProviderIsBack is the retry the job is queued
// for, minutes after the first try and so well inside the cache's lifetime.
func TestAutoEnrichWorksOnceTheProviderIsBack(t *testing.T) {
	p := &scriptedProvider{id: "a", answer: fails(errUpstream)}
	svc, _, books := outcomeHarness(t, p)
	book := model.Book{ID: "b1", Title: "Local Title"}

	if _, err := svc.AutoEnrich(context.Background(), book); err == nil {
		t.Fatal("AutoEnrich reported success while its only provider was down")
	}
	p.answer = says(withConfidence(fullMatch, 95))
	applied, err := svc.AutoEnrich(context.Background(), book)
	if err != nil || !applied {
		t.Fatalf("second try: applied %v, err %v", applied, err)
	}
	if got := sole(t, books); got.Publisher != "Provider Publisher" {
		t.Errorf("Publisher = %q, want the provider's", got.Publisher)
	}
}

// TestACancelledSearchSaysNothingAboutTheProviders — closing the page used to
// mark every provider still working as failing, and to cache whatever had
// arrived by then as the whole answer.
func TestACancelledSearchSaysNothingAboutTheProviders(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	p := &scriptedProvider{id: "a", answer: func(ctx context.Context) ([]provider.Match, error) {
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	svc, settings, _ := outcomeHarness(t, p)
	q := provider.Query{Title: "Dune"}

	if _, err := svc.Search(ctx, q); !errors.Is(err, context.Canceled) {
		t.Errorf("Search = %v, want the cancellation", err)
	}
	for ev := range svc.SearchStream(ctx, q) {
		if ev.Err != nil {
			t.Errorf("stream blamed %q: %v", ev.Provider, ev.Err)
		}
	}
	if _, _, err := svc.LookupByISBN(ctx, "9780441013593"); !errors.Is(err, context.Canceled) {
		t.Errorf("LookupByISBN = %v, want the cancellation", err)
	}
	svc.awaitHealthWrites()
	if len(settings.errs) != 0 {
		t.Errorf("recorded failures for %v", settings.errs)
	}

	p.answer = says(withConfidence(fullMatch, 95))
	res, err := svc.Search(context.Background(), q)
	if err != nil || len(res.Matches) != 1 {
		t.Errorf("the next search got %d matches, err %v; want a fresh one", len(res.Matches), err)
	}
}

// TestAProviderNotAskedHasNoHealth — a provider without a token used to be
// shown as healthy for every search it sat out.
func TestAProviderNotAskedHasNoHealth(t *testing.T) {
	svc, settings, _ := outcomeHarness(t,
		&scriptedProvider{id: "a", answer: fails(provider.ErrNotAsked)},
		&scriptedProvider{id: "b", answer: says()})
	for ev := range svc.SearchStream(context.Background(), provider.Query{Title: "Dune"}) {
		if ev.Err != nil {
			t.Errorf("stream reported %q as failed: %v", ev.Provider, ev.Err)
		}
	}
	svc.awaitHealthWrites()
	if len(settings.errs) != 0 || len(settings.successes) != 1 || settings.successes[0] != "b" {
		t.Errorf("health: successes %v, errors %v; want only b's success", settings.successes, settings.errs)
	}
}

// TestAGuessIsNotAnAnswer — Amazon makes a cover address out of any ISBN
// without asking anybody. That ended the chain for books it had never heard
// of, before a provider that had, and told the auto-enrich job that all was
// well while every real provider was down.
func TestAGuessIsNotAnAnswer(t *testing.T) {
	ctx := context.Background()
	const isbn = "9780441013593"
	const address = "https://images-na.ssl-images-amazon.com/images/P/0441013597.01.LZZZZZZZ.jpg"
	guess := func(context.Context) ([]provider.Match, error) {
		return []provider.Match{{Source: "guesser", CoverURL: address, Confidence: 30}}, provider.ErrNotAsked
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 200, 300))); err != nil {
		t.Fatal(err)
	}
	setup := func(other func(context.Context) ([]provider.Match, error)) (*EnrichmentService, *scriptedProvider, *fakeProviderSettings, *fakeCoverStore, *stubHTTP) {
		b := &scriptedProvider{id: "b", answer: other}
		svc, settings, _ := outcomeHarness(t, &scriptedProvider{id: "guesser", answer: guess}, b)
		covers, web := &fakeCoverStore{}, &stubHTTP{status: 200, ctype: "image/png", body: picture.Bytes()}
		svc.covers = covers
		return svc.WithHTTPClient(web), b, settings, covers, web
	}
	book := model.Book{ID: "b1", Title: "Dune", Author: "Frank Herbert", ISBN: isbn}

	t.Run("the chain goes on past it", func(t *testing.T) {
		svc, _, settings, _, web := setup(says(withConfidence(fullMatch, 95)))
		m, src, err := svc.LookupByISBN(ctx, isbn)
		if err != nil || src != "b" || m == nil || m.Publisher != "Provider Publisher" {
			t.Errorf("LookupByISBN = %+v from %q, %v; want b's answer", m, src, err)
		}
		if web.calls != 0 {
			t.Errorf("the guess was tried %d times", web.calls)
		}
		svc.awaitHealthWrites()
		if len(settings.successes) != 1 || settings.successes[0] != "b" {
			t.Errorf("healthy: %v, want only b", settings.successes)
		}
	})
	t.Run("everybody else is down", func(t *testing.T) {
		svc, _, _, covers, _ := setup(fails(errUpstream))
		if _, _, err := svc.LookupByISBN(ctx, isbn); !errors.Is(err, ErrNoProviderAnswered) {
			t.Errorf("LookupByISBN = %v, want ErrNoProviderAnswered", err)
		}
		if _, err := svc.AutoEnrich(ctx, book); !errors.Is(err, ErrNoProviderAnswered) {
			t.Errorf("AutoEnrich = %v, want ErrNoProviderAnswered, to be tried again", err)
		}
		if covers.saved != nil {
			t.Error("AutoEnrich settled for the guess during an outage")
		}
	})
	t.Run("nobody has the book", func(t *testing.T) {
		svc, b, _, covers, _ := setup(says())
		if m, _, err := svc.LookupByISBN(ctx, isbn); m != nil || err != nil {
			t.Errorf("LookupByISBN = %+v, %v; want no match", m, err)
		}
		if _, err := svc.AutoEnrich(ctx, book); err != nil {
			t.Fatalf("AutoEnrich: %v", err)
		}
		if want := (provider.Query{Title: "Dune", Author: "Frank Herbert"}); b.asked != want {
			t.Errorf("then asked for %+v, want %+v: the ISBN had been asked about", b.asked, want)
		}
		if covers.saved == nil {
			t.Error("the guessed cover was not tried for a book without one")
		}
	})
	t.Run("a person searching sees it", func(t *testing.T) {
		svc, _, _, _, _ := setup(fails(errUpstream))
		var got []provider.Source
		for ev := range svc.SearchStream(ctx, provider.Query{ISBN: isbn}) {
			if ev.Match != nil {
				got = append(got, ev.Provider)
			}
		}
		if len(got) != 1 || got[0] != "guesser" {
			t.Errorf("matches from %v, want the guess", got)
		}
	})
}

// TestAPixelIsNotACover — what Amazon sends for a book it does not have.
func TestAPixelIsNotACover(t *testing.T) {
	var pixel bytes.Buffer
	if err := gif.Encode(&pixel, image.NewGray(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	svc, _, covers := newEnrichForTest(t)
	svc.WithHTTPClient(&stubHTTP{status: 200, ctype: "image/gif", body: pixel.Bytes()})

	_, err := svc.ImportCoverFromURL(context.Background(), "b1", "https://images-na.ssl-images-amazon.com/images/P/0.jpg")
	if !errors.Is(err, ErrNoCover) || covers.saved != nil {
		t.Errorf("err = %v, saved %d bytes; want ErrNoCover and nothing saved", err, len(covers.saved))
	}
}
