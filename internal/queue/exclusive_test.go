// SPDX-License-Identifier: AGPL-3.0-or-later

package queue

import (
	"context"
	"testing"

	"github.com/riverqueue/river/rivertype"

	"github.com/blackforge/embookshelf/internal/jobs"
	"github.com/blackforge/embookshelf/internal/repo/repotest"
)

// queueForTest is a real River client over its own schema, never started:
// what it inserts stays where the test left it.
func queueForTest(t *testing.T) (*RiverClient, func(sql string, args ...any)) {
	t.Helper()
	d := repotest.New(t)
	q, err := newRiver(t.Context(), d, Deps{})
	if err != nil {
		t.Fatalf("newRiver: %v", err)
	}
	return q, func(sql string, args ...any) {
		t.Helper()
		if _, err := d.PG.Exec(context.Background(), sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
}

const failJob = `UPDATE river_job SET state = 'retryable', attempt = 8,
	scheduled_at = now() + interval '1 hour',
	errors = ARRAY[jsonb_build_object('at', now(), 'attempt', 8, 'error', $1::text, 'trace', '')]`

func jobCount(t *testing.T, q *RiverClient, args jobs.Args) int {
	t.Helper()
	res, err := q.c.JobList(t.Context(), nil)
	if err != nil {
		t.Fatalf("list jobs: %v", err)
	}
	n := 0
	for _, j := range res.Jobs {
		if j.Kind == args.Kind() {
			n++
		}
	}
	return n
}

// TestAGuideIsQueuedOnce — each guide job is a paid model call, so asking
// again while one is on its way buys nothing extra. A finished one does
// not stand in the way of the next.
func TestAGuideIsQueuedOnce(t *testing.T) {
	q, exec := queueForTest(t)
	ask := func(args jobs.Args) {
		t.Helper()
		if err := q.Enqueue(t.Context(), args); err != nil {
			t.Fatalf("Enqueue(%+v): %v", args, err)
		}
	}
	one, two := jobs.ReadingGuideArgs{BookID: "b1"}, jobs.ReadingGuideArgs{BookID: "b2"}

	ask(one)
	ask(one)
	if n := jobCount(t, q, one); n != 1 {
		t.Fatalf("%d guide jobs for one book asked for twice, want 1", n)
	}
	ask(two)
	if n := jobCount(t, q, one); n != 2 {
		t.Fatalf("%d guide jobs for two books, want 2", n)
	}

	exec(`UPDATE river_job SET state = 'completed', finalized_at = now()`)
	if st, err := q.Status(t.Context(), one); err != nil || st.Active {
		t.Fatalf("status after finishing = %+v, %v; want none", st, err)
	}
	ask(one)
	if n := jobCount(t, q, one); n != 3 {
		t.Fatalf("%d guide jobs, want a new one after the first finished", n)
	}

	// Only the kinds that say so: a second conversion is just CPU.
	epub := jobs.EpubRenderArgs{BookID: "b1"}
	ask(epub)
	ask(epub)
	if n := jobCount(t, q, epub); n != 2 {
		t.Fatalf("%d epub jobs, want 2", n)
	}
}

// TestAJobIsNotQueuedOverItself — the status read asks for finalize on
// every poll of a finished run, and Retry asks for every segment that is
// not done. Neither may put a second worker on the same audio. Another
// generation is another run. A double click on Send to Kindle must not mail
// the book twice; somebody else's Kindle is another delivery.
func TestAJobIsNotQueuedOverItself(t *testing.T) {
	q, _ := queueForTest(t)
	for _, pair := range [][2]jobs.Args{
		{jobs.AudiobookFinalizeArgs{BookID: "b1", Generation: 1}, jobs.AudiobookFinalizeArgs{BookID: "b1", Generation: 2}},
		{jobs.AudiobookSegmentArgs{BookID: "b1", Seq: 3, Generation: 1}, jobs.AudiobookSegmentArgs{BookID: "b1", Seq: 3, Generation: 2}},
		{jobs.SendToKindleArgs{BookID: "b1", UserID: "u1"}, jobs.SendToKindleArgs{BookID: "b1", UserID: "u2"}},
	} {
		for range 8 {
			if err := q.Enqueue(t.Context(), pair[0]); err != nil {
				t.Fatalf("Enqueue: %v", err)
			}
		}
		if n := jobCount(t, q, pair[0]); n != 1 {
			t.Errorf("%d %s jobs after asking 8 times, want 1", n, pair[0].Kind())
		}
		if err := q.Enqueue(t.Context(), pair[1]); err != nil {
			t.Fatalf("Enqueue: %v", err)
		}
		if n := jobCount(t, q, pair[0]); n != 2 {
			t.Errorf("%d %s jobs for two different asks, want 2", n, pair[0].Kind())
		}
	}
}

// TestAskingAgainRunsASleepingJobNow — a guide that failed on a bad key
// can sleep for an hour. Fixing the key and clicking again has to mean
// now, not "already queued".
func TestAskingAgainRunsASleepingJobNow(t *testing.T) {
	q, exec := queueForTest(t)
	args := jobs.ReadingGuideArgs{BookID: "b1"}
	if err := q.Enqueue(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	if st, err := q.Status(t.Context(), args); err != nil || st != (jobs.Status{Active: true}) {
		t.Fatalf("status when queued = %+v, %v", st, err)
	}

	exec(failJob, "llm: 401 Unauthorized")
	if st, err := q.Status(t.Context(), args); err != nil ||
		st != (jobs.Status{Active: true, LastError: "llm: 401 Unauthorized"}) {
		t.Fatalf("status while sleeping = %+v, %v", st, err)
	}

	if err := q.Enqueue(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	job, err := unfinishedJob(t.Context(), q.c, args)
	if err != nil || job == nil || job.State != rivertype.JobStateAvailable {
		t.Fatalf("job after asking again = %+v, %v; want it available", job, err)
	}
	if st, err := q.Status(t.Context(), args); err != nil || st != (jobs.Status{Active: true}) {
		t.Fatalf("status after asking again = %+v, %v; want no error while it tries", st, err)
	}
}

// TestWakeRunsOnlyWhatIsWaiting — a conversion that ends wakes the jobs
// sleeping on that book's text. One that is running, or another book's, is
// left alone.
func TestWakeRunsOnlyWhatIsWaiting(t *testing.T) {
	q, exec := queueForTest(t)
	guide, epub := jobs.ReadingGuideArgs{BookID: "b1"}, jobs.EpubRenderArgs{BookID: "b1"}
	other := jobs.ReadingGuideArgs{BookID: "b2"}
	for _, a := range []jobs.Args{guide, epub, other} {
		if err := q.Enqueue(t.Context(), a); err != nil {
			t.Fatal(err)
		}
	}
	exec(failJob, "markdown rendition is not ready yet")
	exec(`UPDATE river_job SET state = 'running' WHERE kind = $1`, epub.Kind())

	wake(t.Context(), q.c, guide, epub)

	for _, want := range []struct {
		args  jobs.Args
		state rivertype.JobState
	}{
		{guide, rivertype.JobStateAvailable},
		{epub, rivertype.JobStateRunning},
		{other, rivertype.JobStateRetryable},
	} {
		job, err := unfinishedJob(t.Context(), q.c, want.args)
		if err != nil || job == nil || job.State != want.state {
			t.Errorf("%+v = %+v, %v; want %s", want.args, job, err, want.state)
		}
	}
}
