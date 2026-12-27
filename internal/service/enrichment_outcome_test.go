// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/provider"
)

// scriptedProvider answers with whatever the test last set.
type scriptedProvider struct {
	id     provider.Source
	calls  int
	answer func(ctx context.Context) ([]provider.Match, error)
}

func (p *scriptedProvider) Name() provider.Source { return p.id }
func (p *scriptedProvider) Search(ctx context.Context, _ provider.Query) ([]provider.Match, error) {
	p.calls++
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
