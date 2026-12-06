package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"musiclub/internal/domain"
)

// The audio rules live in 0004_media.sql, so these drive rounds the way the app
// does and look at what the database did.

// queued returns the ids of the submissions that have a media row, in order.
func queued(t *testing.T, m *Media) []int64 {
	t.Helper()
	rows, err := m.db.Query(`SELECT submission_id FROM submission_media ORDER BY submission_id`)
	require.NoError(t, err)
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		require.NoError(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	require.NoError(t, rows.Err())
	return ids
}

func trashed(t *testing.T, m *Media) int {
	t.Helper()
	var n int
	require.NoError(t, m.db.QueryRow(`SELECT COUNT(*) FROM media_trash`).Scan(&n))
	return n
}

func nextJob(t *testing.T, m *Media, now time.Time) MediaJob {
	t.Helper()
	j, ok, err := m.Next(context.Background(), now)
	require.NoError(t, err)
	require.True(t, ok, "a download is due")
	return j
}

// downloadAll completes every download that is due.
func downloadAll(t *testing.T, m *Media) {
	t.Helper()
	for {
		j, ok, err := m.Next(context.Background(), t0)
		require.NoError(t, err)
		if !ok {
			return
		}
		require.NoError(t, m.Complete(context.Background(), j, t0))
	}
}

func submit(t *testing.T, e *subsEnv, p domain.Player, key string) domain.Submission {
	t.Helper()
	s, err := e.subs.Create(context.Background(), e.club.ID, e.round.ID, p.ID, song(key), t0)
	require.NoError(t, err)
	return s
}

// vote casts voter's ballot with correct guesses.
func vote(t *testing.T, b *Ballots, clubID int64, voter, favorite, bestFit domain.Submission, subs []domain.Submission) {
	t.Helper()
	require.NoError(t, b.Create(context.Background(), clubID, domain.Ballot{
		RoundID: voter.RoundID, VoterID: voter.PlayerID,
		FavoriteSubmissionID: favorite.ID, BestFitSubmissionID: bestFit.ID,
		Guesses: truth(voter.PlayerID, subs...),
	}, t0))
}

func TestMediaIsQueuedAsSongsArrive(t *testing.T) {
	e := newSubs(t)
	m := NewMedia(e.rounds.db)
	a := submit(t, e, e.sam, "a")
	b := submit(t, e, e.kit, "b")

	require.Equal(t, []int64{a.ID, b.ID}, queued(t, m))
	j := nextJob(t, m, t0)
	require.Equal(t, a.ID, j.SubmissionID, "oldest first")
	require.Equal(t, a.URL, j.URL)
	require.Regexp(t, `^[0-9a-f]{16}\.m4a$`, j.FileName)
}

func TestMediaFailuresAreRetriedOnTheSchedule(t *testing.T) {
	e := newSubs(t)
	ctx := context.Background()
	m := NewMedia(e.rounds.db)
	submit(t, e, e.sam, "a")

	now := t0
	for i, wait := range []time.Duration{2 * time.Minute, 30 * time.Minute, 6 * time.Hour, 24 * time.Hour, 24 * time.Hour} {
		require.NoError(t, m.Fail(ctx, nextJob(t, m, now), "429", false, now))

		_, ok, err := m.Next(ctx, now.Add(wait-time.Second))
		require.NoError(t, err)
		require.False(t, ok, "attempt %d: not due before %s", i+1, wait)
		now = now.Add(wait)
	}
	nextJob(t, m, now)
}

func TestMediaOutcomesEndADownloadOnce(t *testing.T) {
	e := newSubs(t)
	ctx := context.Background()
	m := NewMedia(e.rounds.db)
	submit(t, e, e.sam, "a")
	submit(t, e, e.kit, "b")
	status := func(id int64) (s string) {
		require.NoError(t, m.db.QueryRow(`SELECT status FROM submission_media WHERE submission_id = ?`, id).Scan(&s))
		return s
	}

	j := nextJob(t, m, t0)
	stale := j
	stale.FileName = "0000000000000000.m4a"
	require.NoError(t, m.Complete(ctx, stale, t0))
	require.Equal(t, "pending", status(j.SubmissionID), "a job for another file name changes nothing")

	require.NoError(t, m.Complete(ctx, j, t0))
	require.NoError(t, m.Fail(ctx, j, "late", true, t0))
	require.Equal(t, "ready", status(j.SubmissionID), "a late failure changes nothing")

	// A permanent failure is not retried, and its message is cut to fit.
	k := nextJob(t, m, t0)
	require.NoError(t, m.Fail(ctx, k, strings.Repeat("é", 2000), true, t0))
	require.Equal(t, "failed", status(k.SubmissionID))
	var msg string
	require.NoError(t, m.db.QueryRow(`SELECT error FROM submission_media WHERE submission_id = ?`, k.SubmissionID).Scan(&msg))
	require.Equal(t, maxMediaError, utf8.RuneCountInString(msg))
	_, ok, err := m.Next(ctx, t0.AddDate(1, 0, 0))
	require.NoError(t, err)
	require.False(t, ok)
}

func TestMediaSchemaRefusesWhatWouldBreakTheWorker(t *testing.T) {
	e := newSubs(t)
	m := NewMedia(e.rounds.db)
	a := submit(t, e, e.sam, "a")
	exec := func(q string) error { _, err := m.db.Exec(q+` WHERE submission_id = ?`, a.ID); return err }

	require.ErrorContains(t, exec(`UPDATE submission_media SET file_name = 'other.m4a'`), "media_fixed")
	require.ErrorContains(t, exec(`UPDATE submission_media SET submission_id = 99`), "media_fixed")
	require.NoError(t, exec(`UPDATE submission_media SET status = 'ready'`))
	require.ErrorContains(t, exec(`UPDATE submission_media SET status = 'failed'`), "media_state")
	require.Error(t, exec(`UPDATE submission_media SET next_attempt_at = '2026-03-01 09:00:00'`), "only pending rows wait")
	require.NoError(t, exec(`UPDATE submission_media SET status = 'pending'`), "anything can be queued again")
}

func TestMediaDeletedSongIsListedForRemoval(t *testing.T) {
	e := newSubs(t)
	ctx := context.Background()
	m := NewMedia(e.rounds.db)
	a := submit(t, e, e.sam, "a")
	j := nextJob(t, m, t0)

	require.NoError(t, e.subs.Delete(ctx, e.club.ID, e.round.ID, a.ID))
	require.Empty(t, queued(t, m))
	require.NoError(t, m.Complete(ctx, j, t0))
	require.Empty(t, queued(t, m), "the download in flight resurrects nothing")

	// A failing unlink keeps the name for the next pass.
	boom := errors.New("disk")
	require.ErrorIs(t, m.DrainTrash(ctx, func(string) error { return boom }), boom)
	require.Equal(t, 1, trashed(t, m))

	var removed []string
	require.NoError(t, m.DrainTrash(ctx, func(n string) error { removed = append(removed, n); return nil }))
	require.Equal(t, []string{j.FileName}, removed)
	require.Zero(t, trashed(t, m))
}

func TestMediaReusedSubmissionIdGetsANewFileName(t *testing.T) {
	e := newSubs(t)
	ctx := context.Background()
	m := NewMedia(e.rounds.db)
	old := submit(t, e, e.sam, "a")
	oldJob := nextJob(t, m, t0)

	require.NoError(t, e.subs.Delete(ctx, e.club.ID, e.round.ID, old.ID))
	again := submit(t, e, e.sam, "a2")
	require.Equal(t, old.ID, again.ID, "SQLite reuses the highest rowid; this is the case under test")

	newJob := nextJob(t, m, t0)
	require.NotEqual(t, oldJob.FileName, newJob.FileName)
	require.NoError(t, m.Complete(ctx, oldJob, t0))
	require.Equal(t, newJob, nextJob(t, m, t0), "the stale download did not complete the new row")
}

func TestMediaClosingARoundKeepsOnlyTheFavourites(t *testing.T) {
	// Each ballot is {voter, favourite, best fit}, as indexes into the songs.
	for name, tc := range map[string]struct {
		ballots [][3]int
		keep    []int
	}{
		"one favourite, best fit is not enough": {ballots: [][3]int{{0, 1, 2}, {2, 1, 0}}, keep: []int{1}},
		"ties keep every favourite":             {ballots: [][3]int{{0, 1, 2}, {1, 0, 2}}, keep: []int{0, 1}},
		"no votes keep nothing":                 {},
	} {
		t.Run(name, func(t *testing.T) {
			e, ballots, _, three := newVotingRound(t)
			ctx := context.Background()
			m := NewMedia(e.rounds.db)
			subs := three[:]
			for _, b := range tc.ballots {
				vote(t, ballots, e.club.ID, subs[b[0]], subs[b[1]], subs[b[2]], subs)
			}
			require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.round.ID, t0))
			require.Len(t, queued(t, m), 3, "nothing goes before the round closes")

			require.NoError(t, e.rounds.Publish(ctx, e.club.ID, e.round.ID, t0))
			want := []int64{}
			for _, i := range tc.keep {
				want = append(want, subs[i].ID)
			}
			require.ElementsMatch(t, want, queued(t, m))
			require.Equal(t, 3-len(want), trashed(t, m))
			if len(want) > 0 {
				nextJob(t, m, t0) // a favourite that never finished downloading is still fetched
			}
		})
	}
}

func TestMediaPlaysOnlyWhileVoting(t *testing.T) {
	e := newSubs(t)
	ctx := context.Background()
	m := NewMedia(e.rounds.db)
	a := submit(t, e, e.sam, "a")
	b := submit(t, e, e.kit, "b")
	play := func(s domain.Submission) error {
		_, err := m.PlayableFile(ctx, e.club.ID, e.round.ID, s.ID)
		return err
	}

	require.NoError(t, m.Complete(ctx, nextJob(t, m, t0), t0))
	require.ErrorIs(t, play(a), ErrNotFound, "songs are still coming in")

	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.round.ID, t0))
	require.NoError(t, play(a))
	require.ErrorIs(t, play(b), ErrNotFound, "not downloaded yet")
	_, err := m.PlayableFile(ctx, e.other.ID, e.round.ID, a.ID)
	require.ErrorIs(t, err, ErrNotFound, "another club's id")

	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.round.ID, t0))
	require.ErrorIs(t, play(a), ErrNotFound, "voting is over")
}

// The favourites kept from the season's rounds are what its final plays.
func TestMediaFinalPlaysTheKeptFavourites(t *testing.T) {
	e := newFinal(t) // a's songs win the first two rounds; b's and c's tie in the third
	ctx := context.Background()
	m := NewMedia(e.rounds.db)
	finalists := []int64{e.songs[0][0].ID, e.songs[1][0].ID, e.songs[2][1].ID, e.songs[2][2].ID}
	require.Equal(t, finalists, queued(t, m), "every other song was deleted as its round closed")
	downloadAll(t, m)

	for _, id := range finalists {
		_, err := m.PlayableFile(ctx, e.club.ID, e.final.ID, id)
		require.NoError(t, err)
		_, err = m.PlayableFile(ctx, e.other.ID, e.final.ID, id)
		require.ErrorIs(t, err, ErrNotFound)
	}
	_, err := m.PlayableFile(ctx, e.club.ID, e.final.ID, e.songs[0][1].ID)
	require.ErrorIs(t, err, ErrNotFound, "not a finalist")
	_, err = m.PlayableFile(ctx, e.club.ID, e.normal[0].ID, e.songs[0][0].ID)
	require.ErrorIs(t, err, ErrNotFound, "its own round is closed")

	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.final.ID, t0))
	_, err = m.PlayableFile(ctx, e.club.ID, e.final.ID, finalists[0])
	require.ErrorIs(t, err, ErrNotFound, "voting is over")
	require.NoError(t, e.rounds.Publish(ctx, e.club.ID, e.final.ID, t0))
	require.Equal(t, finalists, queued(t, m), "closing the final deletes nothing")
}

func TestMediaStatusAndRetry(t *testing.T) {
	e := newSubs(t)
	ctx := context.Background()
	m := NewMedia(e.rounds.db)
	a := submit(t, e, e.sam, "a")
	b := submit(t, e, e.kit, "b")
	counts := func(clubID int64) MediaCounts {
		c, err := m.Counts(ctx, clubID, e.round.ID)
		require.NoError(t, err)
		return c
	}

	// a fails for good; b is waiting to be retried.
	require.NoError(t, m.Fail(ctx, nextJob(t, m, t0), "gone", true, t0))
	require.NoError(t, m.Fail(ctx, nextJob(t, m, t0), "429", false, t0))
	states, err := m.States(ctx, e.club.ID, e.round.ID)
	require.NoError(t, err)
	require.Equal(t, map[int64]MediaState{
		a.ID: {Status: "failed", Attempts: 1, Error: "gone"},
		b.ID: {Status: "pending", Attempts: 1, Error: "429"},
	}, states)
	require.Equal(t, MediaCounts{Pending: 1, Failed: 1}, counts(e.club.ID))

	// Another club sees none of it and can change none of it.
	require.Zero(t, counts(e.other.ID))
	require.NoError(t, m.RetryFailed(ctx, e.other.ID, e.round.ID))
	require.ErrorIs(t, m.Retry(ctx, e.other.ID, e.round.ID, a.ID), ErrNotFound)
	require.Equal(t, MediaCounts{Pending: 1, Failed: 1}, counts(e.club.ID))

	require.NoError(t, m.RetryFailed(ctx, e.club.ID, e.round.ID))
	j := nextJob(t, m, t0)
	require.Equal(t, a.ID, j.SubmissionID, "queued again, and due at once")
	require.NoError(t, m.Complete(ctx, j, t0))
	_, ok, err := m.Next(ctx, t0)
	require.NoError(t, err)
	require.False(t, ok, "b was not failed, so it still waits")

	require.NoError(t, m.Retry(ctx, e.club.ID, e.round.ID, b.ID))
	require.Equal(t, b.ID, nextJob(t, m, t0).SubmissionID)
	require.NoError(t, m.Retry(ctx, e.club.ID, e.round.ID, a.ID), "a ready song can be fetched again")
	require.Equal(t, MediaCounts{Pending: 2}, counts(e.club.ID))
	require.ErrorIs(t, m.Retry(ctx, e.club.ID, e.round.ID, 9999), ErrNotFound)
}
