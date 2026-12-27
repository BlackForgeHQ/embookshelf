// SPDX-License-Identifier: AGPL-3.0-or-later

package task

import (
	"context"
	"errors"
	"fmt"

	"github.com/blackforge/embookshelf/internal/jobs"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/service"
	"github.com/blackforge/embookshelf/internal/sse"
)

// kindleAttempts is how many times a delivery is tried before the user is
// told it failed: about two minutes of the queue's own backoff. The user is
// waiting for an answer, and can ask again.
const kindleAttempts = 4

// SendToKindleDeps groups the seams the worker needs. Notifier owns
// the email build; Books + Users re-validate the row at run time so
// a re-import race or kindle-email change between enqueue and
// dispatch lands the right state.
type SendToKindleDeps struct {
	Notifier interface {
		SendToKindle(ctx context.Context, book model.Book, user model.User) error
	}
	Books bookReader
	Users interface {
		GetByID(ctx context.Context, id string) (model.User, error)
	}
	Hub *sse.Hub
}

// SendToKindle is the worker-side entry point. The user who asked gets one
// answer over SSE: kindle.sent, or kindle.failed once nothing will try
// again. That is at once when another try would fail the same way
// (eligibility, kindle email unset), and after kindleAttempts otherwise.
// ADR-0021.
func SendToKindle(ctx context.Context, args jobs.SendToKindleArgs, attempt jobs.Attempt, deps SendToKindleDeps) error {
	user, err := deps.Users.GetByID(ctx, args.UserID)
	if err != nil {
		return fmt.Errorf("load user: %w", err)
	}
	book, err := deps.Books.GetByID(ctx, user.ID, args.BookID)
	if err != nil {
		err = fmt.Errorf("load book: %w", err)
	} else {
		err = deps.Notifier.SendToKindle(ctx, book, user)
	}
	if err == nil {
		publishKindleResult(deps.Hub, user.ID, args.BookID, "")
		return nil
	}

	permanent := errors.Is(err, repo.ErrNotFound) ||
		errors.Is(err, service.ErrFormatNotSupported) ||
		errors.Is(err, service.ErrFileTooLarge) ||
		errors.Is(err, service.ErrKindleEmailUnset) ||
		errors.Is(err, service.ErrEmailDisabled)
	if !permanent && attempt.Number < kindleAttempts {
		return err
	}
	publishKindleResult(deps.Hub, user.ID, args.BookID, err.Error())
	return fmt.Errorf("%w: %w", jobs.ErrDoNotRetry, err)
}

// publishKindleResult notifies the user who asked for the send. The event
// is routed to that user's subscriptions, so the recipient's id no longer
// travels to every connected browser.
func publishKindleResult(hub *sse.Hub, userID, bookID, errMsg string) {
	if hub == nil {
		return
	}
	if errMsg == "" {
		_ = hub.Publish(sse.KindleSent{UserID: userID, BookID: bookID})
		return
	}
	_ = hub.Publish(sse.KindleFailed{UserID: userID, BookID: bookID, Error: errMsg})
}
