// SPDX-License-Identifier: AGPL-3.0-or-later

package task_test

import (
	"context"
	"errors"
	"testing"

	"github.com/blackforge/embookshelf/internal/jobs"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/provider"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/repo/repotest"
	"github.com/blackforge/embookshelf/internal/service"
	"github.com/blackforge/embookshelf/internal/task"
)

type downProvider struct{}

func (downProvider) Name() provider.Source { return "down" }
func (downProvider) Search(context.Context, provider.Query) ([]provider.Match, error) {
	return nil, errors.New("503")
}

type downEnabled struct{}

func (downEnabled) List(context.Context) ([]repo.ProviderSetting, error) {
	return []repo.ProviderSetting{{ID: "down", Enabled: true}}, nil
}
func (downEnabled) RecordSuccess(context.Context, string) error       { return nil }
func (downEnabled) RecordError(context.Context, string, string) error { return nil }

// TestAutoEnrichIsRetriedForAWhile — a provider being down fails the job, so
// the queue tries again, but an instance that never reaches one gives up.
func TestAutoEnrichIsRetriedForAWhile(t *testing.T) {
	d := repotest.New(t)
	ctx := context.Background()
	lib, err := repo.NewLibraryRepo(d).CreateLibrary(ctx, "Lib", "library", "/tmp/lib", nil)
	if err != nil {
		t.Fatalf("create library: %v", err)
	}
	books := repo.NewBookRepo(d)
	book, err := books.Create(ctx, model.Book{LibraryID: lib.ID, Title: "Dune", Author: "Herbert", Format: "EPUB"})
	if err != nil {
		t.Fatalf("create book: %v", err)
	}
	deps := task.BookDropAutoEnrichDeps{
		Books:  books,
		Enrich: service.NewEnrichmentService([]provider.Provider{downProvider{}}, downEnabled{}, nil, nil, nil),
	}
	for attempt, last := range map[int]bool{1: false, 7: false, 8: true} {
		err := task.BookDropAutoEnrich(ctx, jobs.BookDropAutoEnrichArgs{BookID: book.ID}, jobs.Attempt{Number: attempt, Max: 25}, deps)
		if !errors.Is(err, service.ErrNoProviderAnswered) {
			t.Errorf("attempt %d: err = %v, want the providers' silence", attempt, err)
		}
		if errors.Is(err, jobs.ErrDoNotRetry) != last {
			t.Errorf("attempt %d: gives up = %v, want %v", attempt, !last, last)
		}
	}
}
