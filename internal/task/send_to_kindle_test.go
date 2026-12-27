// SPDX-License-Identifier: AGPL-3.0-or-later

package task

import (
	"context"
	"errors"
	"testing"

	"github.com/blackforge/embookshelf/internal/jobs"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/service"
	"github.com/blackforge/embookshelf/internal/sse"
)

type fakeKindle struct{ err error }

func (f fakeKindle) SendToKindle(context.Context, model.Book, model.User) error { return f.err }

type fakeUserReader struct{}

func (fakeUserReader) GetByID(_ context.Context, id string) (model.User, error) {
	return model.User{ID: id, KindleEmail: "me@kindle.com"}, nil
}

// One click gets one answer. A mail server that was down used to be
// announced as a failure on every retry, for as long as the queue went on
// trying, which is weeks.
func TestSendToKindleAnswersOnce(t *testing.T) {
	down := errors.New("connection refused")

	for _, tc := range []struct {
		name    string
		err     error
		attempt int
		event   string // "" for none
		retried bool
	}{
		{"sent", nil, 1, "kindle.sent", false},
		{"mail server down, more tries to come", down, 1, "", true},
		{"mail server down, last try", down, kindleAttempts, "kindle.failed", false},
		{"can never work", service.ErrFileTooLarge, 1, "kindle.failed", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub := sse.NewHub()
			events, stop := hub.Subscribe("u1", 4)
			defer stop()

			err := SendToKindle(context.Background(), jobs.SendToKindleArgs{BookID: "b1", UserID: "u1"},
				jobs.Attempt{Number: tc.attempt, Max: 25}, SendToKindleDeps{
					Notifier: fakeKindle{tc.err},
					Books:    fakeBookReader{book: pdfBook()},
					Users:    fakeUserReader{},
					Hub:      hub,
				})

			if retried := err != nil && !errors.Is(err, jobs.ErrDoNotRetry); retried != tc.retried {
				t.Errorf("err = %v, want retried = %v", err, tc.retried)
			}
			got := ""
			select {
			case ev := <-events:
				got = ev.Name
			default:
			}
			if got != tc.event {
				t.Errorf("announced %q, want %q", got, tc.event)
			}
		})
	}
}
