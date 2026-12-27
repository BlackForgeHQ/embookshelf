// SPDX-License-Identifier: AGPL-3.0-or-later

package queue

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/blackforge/embookshelf/internal/jobs"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/service"
	"github.com/blackforge/embookshelf/internal/sse"
	"github.com/blackforge/embookshelf/internal/task"
)

// registration is one job type, expressed once. It still earns its keep
// with a single backend: the kind, the args type, and the work function
// are declared together in one place, and River's typed-worker plumbing
// is derived rather than hand-written per job.
type registration struct {
	kind string
	// queue is where jobs of this kind run, read off the args type so it
	// cannot disagree with what Enqueue routes to.
	queue string
	// addToRiver registers the typed worker with River's registry.
	addToRiver func(*river.Workers) error
}

// riverWorker adapts a plain work function to River's typed worker
// interface, so task packages never import river.
type riverWorker[T jobs.Args] struct {
	river.WorkerDefaults[T]
	work func(context.Context, T, jobs.Attempt) error
}

func (w *riverWorker[T]) Work(ctx context.Context, job *river.Job[T]) error {
	// Where the one fact a worker sometimes needs from River crosses into
	// the task tier: the attempt, as two ints rather than as the job. A
	// worker whose durable record depends on whether anything will run
	// again — the audiobook segment worker, recording a transient failure
	// as retrying or as failed (ADR-0032) — cannot ask River itself, and
	// giving it the *river.Job would put River in internal/task's imports
	// to answer a question about a number.
	err := w.work(ctx, job.Args, jobs.Attempt{Number: job.Attempt, Max: job.MaxAttempts})
	// A work function saying its failure is closed is the only place the
	// task tier can express that — it does not import River. Honouring it
	// here is what makes the claim true rather than a comment (#185).
	if err != nil && errors.Is(err, jobs.ErrDoNotRetry) {
		return river.JobCancel(err)
	}
	return err
}

// register builds a registration from a job's args type and the
// function that works it. The args type supplies its own kind, so a
// registration cannot disagree with the payload it names.
func register[T jobs.Args](work func(context.Context, T, jobs.Attempt) error) registration {
	var zero T
	return registration{
		kind:  zero.Kind(),
		queue: queueOf(zero),
		addToRiver: func(w *river.Workers) error {
			return river.AddWorkerSafely(w, &riverWorker[T]{work: work})
		},
	}
}

// registry is the single list of job types this binary knows. Adding a
// job means adding one line here — no interface change, no per-backend
// enqueue method, no second registration site.
func registry(deps Deps) []registration {
	bookdrop := task.BookDropDeps{
		Svc:      deps.BookDropSvc,
		Resolver: deps.Resolver,
	}
	// Auto-enrich is requested by BookDropService.Approve, which has
	// already read the enable setting — the worker only does the fan-out.
	autoEnrich := task.BookDropAutoEnrichDeps{
		Books:  deps.Books,
		Enrich: deps.Enrich,
	}
	libraryScan := task.LibraryScanDeps{
		Lib:      deps.LibSvc,
		LibStore: deps.LibStore,
		Files:    deps.FileRepo,
	}
	// Notifier is always non-nil — its runtime state gates whether the
	// send actually fires. Registering unconditionally lets admins
	// hot-enable email without a restart and have queued jobs picked up.
	sendToKindle := task.SendToKindleDeps{
		Notifier: deps.Notifier,
		Books:    deps.Books,
		Users:    deps.Users,
		Hub:      deps.Hub,
	}

	// The one collaborator the guide and audiobook jobs share (spec §3):
	// wired once here rather than constructed per job.
	openBook := service.NewLibraryBookOpener(deps.LibStore).Open

	// bookOps is the book-operations seam every derived-artifact job
	// shares (#299): open the book, read its provenance hash, open its
	// markdown, place a derived file. The registry declares which job
	// gets which operation; the library plumbing lives in the module.
	bookOps := service.NewBookOps(deps.LibStore, deps.FileRepo)

	// Settings is read per job so an admin can change model, language or
	// cap without a restart. Registered unconditionally, like the email
	// jobs: the worker itself refuses when the feature is disabled.
	readingGuide := task.ReadingGuideDeps{
		Config: deps.AppSettings.GetReadingGuide,
		Completer: func(c repo.ReadingGuideConfig) (service.GuideCompleter, error) {
			// Explicit rather than returning c.Client() directly: on
			// error that would box a nil *llm.Client into a non-nil
			// interface, and the caller's nil check would miss it.
			cl, err := c.Client()
			if err != nil {
				return nil, err
			}
			return cl, nil
		},
		Guides: deps.Guides,
		Books:  deps.Books,
		Open:   openBook,
	}
	if deps.Hub != nil {
		readingGuide.Publish = func(bookID string) {
			_ = deps.Hub.Publish(sse.ReadingGuideUpdated{BookID: bookID})
		}
	}
	// The markdown feed is the shared consumer seam (ADR-0033): the
	// guide reads through it, and the EPUB render chains through it
	// (ADR-0034 §5). Built once when the pieces are wired; nil
	// otherwise — consumers then behave as before the converter existed.
	var markdownFeed *service.MarkdownFeed
	if deps.Renditions != nil && deps.Enqueuer != nil {
		// The pairings live in service.NewMarkdownFeed (#356); this
		// site keeps only the degrade gate.
		markdownFeed = service.NewMarkdownFeed(deps.Renditions, bookOps, deps.Enqueuer)
	}
	readingGuide.Markdown = markdownFeed

	// Markdown renditions (ADR-0033). Config per job for the same
	// hot-reload reason as the guide; the library-touching steps come
	// from bookOps and the shared book opener so the worker holds no
	// LibraryStore.
	markdownRendition := task.MarkdownRenditionDeps{
		Config:     deps.AppSettings.GetConverter,
		Renditions: deps.Renditions,
		Books:      deps.Books,
		Open:       openBook,
		SourceHash: bookOps.PrimaryHash,
		Convert:    (&service.ConverterClient{}).Convert,
		Record:     bookOps.Recorder(service.DerivedMarkdown),
	}

	// Generated EPUBs (ADR-0034): the second converter stage, chained
	// through the same markdown feed the guide consumes.
	epubRender := task.EpubRenderDeps{
		Config:     deps.AppSettings.GetConverter,
		Renditions: deps.EpubRenditions,
		Books:      deps.Books,
		Markdown:   markdownFeed,
		SourceHash: bookOps.PrimaryHash,
		Render:     (&service.ConverterClient{}).RenderEPUB,
		Record:     bookOps.Recorder(service.DerivedEPUB),
	}

	// publishAudiobook is the segment worker's SSE side. Finalize
	// deliberately publishes through AudiobookService instead (its own
	// file says why), so this closure has exactly one consumer (#356 —
	// the comment used to claim both).
	publishAudiobook := func(bookID string) {
		_ = deps.Hub.Publish(sse.AudiobookUpdated{BookID: bookID})
	}

	// Audiobook generation runs on its own queue, declared by its args
	// types.
	segment := task.SegmentDeps{
		Config:  deps.AppSettings.GetAudiobook,
		Engine:  repo.AudiobookConfig.SelectEngine,
		Runs:    deps.Audiobooks,
		Advance: deps.AudiobookSvc,
		Books:   deps.Books,
		Open:    openBook,
		Staging: deps.Staging,
	}
	if deps.Hub != nil {
		segment.Publish = publishAudiobook
	}

	finalize := task.FinalizeDeps{
		Runs:    deps.Audiobooks,
		Report:  deps.AudiobookSvc,
		Fail:    deps.AudiobookSvc.FailRun,
		Books:   deps.Books,
		Staging: deps.Staging,
		// Deliberately the derived recording rather than the generic
		// Placer: the book's folder already exists, and Placer would
		// answer that with a "Title (2)" sibling — a second leaf that
		// scan reads as a second book.
		Record: bookOps.Recorder(service.DerivedNarration),
	}
	if deps.Covers != nil {
		finalize.Cover = deps.Covers.Open
	}

	// The attempt is passed to the workers that decide something by it
	// and ignored by the rest, rather than plumbed only where it is
	// wanted: the adapter that fills it in is generic over every job type,
	// so a second worker that needs it needs no new seam.
	return []registration{
		register(func(ctx context.Context, a jobs.BookDropIngestArgs, _ jobs.Attempt) error {
			return task.BookDropIngest(ctx, a, bookdrop)
		}),
		register(func(ctx context.Context, a jobs.BookDropAutoEnrichArgs, attempt jobs.Attempt) error {
			return task.BookDropAutoEnrich(ctx, a, attempt, autoEnrich)
		}),
		register(func(ctx context.Context, a jobs.LibraryScanArgs, _ jobs.Attempt) error {
			return task.LibraryScan(ctx, a, libraryScan)
		}),
		register(func(ctx context.Context, a jobs.SendToKindleArgs, at jobs.Attempt) error {
			return task.SendToKindle(ctx, a, at, sendToKindle)
		}),
		register(func(ctx context.Context, a jobs.ReadingGuideArgs, _ jobs.Attempt) error {
			return task.ReadingGuide(ctx, a, readingGuide)
		}),
		register(func(ctx context.Context, a jobs.MarkdownRenditionArgs, _ jobs.Attempt) error {
			err := task.MarkdownRendition(ctx, a, markdownRendition)
			if err == nil || errors.Is(err, jobs.ErrDoNotRetry) {
				// The guide and the EPUB waiting for this text sleep on a
				// backoff that grew with the conversion: minutes, after a
				// long one. The outcome is known now, so run them now.
				wake(ctx, river.ClientFromContext[pgx.Tx](ctx),
					jobs.ReadingGuideArgs(a), jobs.EpubRenderArgs(a))
			}
			return err
		}),
		register(func(ctx context.Context, a jobs.EpubRenderArgs, _ jobs.Attempt) error {
			return task.EpubRender(ctx, a, epubRender)
		}),
		register(func(ctx context.Context, a jobs.AudiobookSegmentArgs, at jobs.Attempt) error {
			return task.AudiobookSegment(ctx, a, at, segment)
		}),
		register(func(ctx context.Context, a jobs.AudiobookFinalizeArgs, _ jobs.Attempt) error {
			return task.AudiobookFinalize(ctx, a, finalize)
		}),
	}
}
