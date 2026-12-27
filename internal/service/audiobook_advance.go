// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/blackforge/embookshelf/internal/model"
)

// AdvanceAfterSegment records a segment's result and applies whatever
// that landing decided.
//
// The write side. The repo takes the run's row lock, writes the segment,
// reads Coverage under that lock and returns the transition, so two
// workers finishing at the same moment cannot each read a snapshot
// missing the other's write and both conclude they were last. This
// applies that verdict rather than deriving its own — re-reading here
// would throw away exactly the serialisation the lock bought.
//
// The enqueue stays outside the transaction because River is a different
// system no transaction spans. A crash in between still loses the
// finalize *job*, but not the *fact*: the segment rows say the run is
// complete, and Advance re-derives the same transition on the next read.
func (s *AudiobookService) AdvanceAfterSegment(
	ctx context.Context,
	bookID string,
	seq, generation int,
	res model.SegmentResult,
) error {
	outcome, err := s.d.Store.RecordSegment(ctx, bookID, seq, generation, res)
	if err != nil {
		// repo.ErrNotFound is the write refusing a result addressed to a
		// plan that is not the one that exists — a seq this run does not
		// have, or a generation a regeneration has moved past, both of
		// them a job left over from the run that was replaced. It is
		// permanent, and there is deliberately no fallback that reads
		// Coverage and advances anyway: that coverage describes a plan
		// this result never entered, so a transition derived from it
		// would be a verdict on somebody else's run. The sentinel is
		// wrapped rather than swallowed so a caller can see it for what
		// it is, and nothing below runs (#220, #253).
		return fmt.Errorf("record segment %d: %w", seq, err)
	}
	// The segment is saved, so a worker told otherwise would only do it
	// again. What follows from it is re-derived by the next status read.
	if _, err := s.applyNext(ctx, bookID, generation, outcome.Next, outcome.Coverage); err != nil {
		slog.Warn("audiobook: advance run", "book", bookID, "next", outcome.Next, "err", err)
	}
	return nil
}

// advance derives the transition and applies it, returning the run state
// as it stands afterwards.
func (s *AudiobookService) advance(
	ctx context.Context,
	run model.Audiobook,
	cov model.AudiobookCoverage,
) (model.AudiobookState, error) {
	return s.applyNext(ctx, run.BookID, run.Generation, model.NextForRun(run.State, cov), cov)
}

// applyNext is the only place in the codebase that switches on
// model.AudiobookNext.
//
// The decision is model.NextForRun's, taken once and purely from
// Coverage. Carrying it out was written three times before this — inside
// the repo's transaction, in the segment worker, and in the status read —
// each covering a different slice of the enum, with "mark the run
// failed" having four writers and two ways of building its message
// (#190).
func (s *AudiobookService) applyNext(
	ctx context.Context,
	bookID string,
	generation int,
	next model.AudiobookNext,
	cov model.AudiobookCoverage,
) (model.AudiobookState, error) {
	switch next {
	case model.AudiobookNextFinalize:
		// The run's state is deliberately not moved here. Finalize sets
		// ready when it has the file; a run marked ready without one is a
		// book the UI offers and the player cannot open.
		if err := s.dispatchFinalize(ctx, bookID, generation); err != nil {
			return "", err
		}
		return "", nil

	case model.AudiobookNextFail:
		// Staging is deliberately untouched. Retry re-enqueues only the
		// segments that never finished, so every paid-for one has to
		// survive the failure that stopped the run (ADR-0028 §6) —
		// failure keeps the work, cancel does not.
		moved, err := s.failRun(ctx, bookID, cov.FailureMessage())
		if err != nil || !moved {
			return "", err
		}
		return model.AudiobookFailed, nil

	case model.AudiobookNextNothing:
		return "", nil
	}
	return "", nil
}

// transition is the only place this service writes a run's state.
//
// One guarded write and one publish. Which states a run may move from is
// model.AudiobookWrite's, so a write that arrives after the run concluded
// moves nothing, and the publish that tells open pages to stop polling
// fires only for the write that actually moved the row.
//
// Moved, refused and failed are three answers, and a caller about to act
// on the move needs to know which it got: a cancel that did not land must
// not delete the audio the run still needs.
func (s *AudiobookService) transition(ctx context.Context, bookID string, t model.Transition) (bool, error) {
	moved, err := s.d.Store.Transition(ctx, bookID, t)
	if err != nil {
		return false, fmt.Errorf("mark audiobook %s %s: %w", bookID, t.To, err)
	}
	if moved {
		s.d.Publish(bookID)
	}
	return moved, nil
}

// NarrationAssembled records that the finalize worker has the file.
//
// The worker reports the fact; this decides the state. It used to call
// SetReady on the repo directly, bypassing the module documented as
// owning transitions — which is why that module carried a comment
// explaining the one transition it must not make (#210).
//
// A run the user cancelled while finalize was assembling stays cancelled
// and is not an error: the worker's job is done either way (ADR-0028 §6).
func (s *AudiobookService) NarrationAssembled(
	ctx context.Context, bookID, fileID string, durationMS int64,
) error {
	ready := model.AudiobookWrite(model.AudiobookReady)
	ready.FileID, ready.DurationMS = &fileID, &durationMS
	_, err := s.transition(ctx, bookID, ready)
	return err
}

// FailRun is the one place a run is marked failed.
//
// Four writers reached this outcome before: the repo inside its
// transaction, the status read's reconcile, the dispatch loop when the
// queue rejected a segment, and the finalize worker when assembly blew
// up. Two derived the message from Coverage and two built it by hand,
// and only some of them published, so an identical failure notified open
// clients or did not depending on which path found it (#190).
//
// The message stays the caller's: "3 of 40 segments failed" and "could
// not queue segment 7" are different facts. What is not the caller's is
// the write, the publish, or whether either happens twice: a run that has
// already concluded, failed or otherwise, is left as it is.
func (s *AudiobookService) FailRun(ctx context.Context, bookID, msg string) error {
	_, err := s.failRun(ctx, bookID, msg)
	return err
}

func (s *AudiobookService) failRun(ctx context.Context, bookID, msg string) (bool, error) {
	failed := model.AudiobookWrite(model.AudiobookFailed)
	failed.Error = msg
	return s.transition(ctx, bookID, failed)
}
