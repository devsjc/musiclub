package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"musiclub/internal/domain"
	"musiclub/internal/store"
)

const audioBytes = "0123456789"

type audioEnv struct {
	*env
	dir   string
	media *store.Media
}

func newAudioEnv(t *testing.T) *audioEnv {
	t.Helper()
	dir := t.TempDir()
	e := newEnvWith(t, nil, WithAudioDir(dir))
	return &audioEnv{env: e, dir: dir, media: store.NewMedia(e.db)}
}

// download finishes the next queued download as the worker would, with a real
// file on disk. It returns false when nothing is queued.
func (a *audioEnv) download(t *testing.T) (store.MediaJob, bool) {
	t.Helper()
	ctx := context.Background()
	job, ok, err := a.media.Next(ctx, time.Now())
	require.NoError(t, err)
	if !ok {
		return job, false
	}
	require.NoError(t, os.WriteFile(filepath.Join(a.dir, job.FileName), []byte(audioBytes), 0o600))
	require.NoError(t, a.media.Complete(ctx, job, time.Now()))
	return job, true
}

func (a *audioEnv) downloadAll(t *testing.T) {
	t.Helper()
	for {
		if _, ok := a.download(t); !ok {
			return
		}
	}
}

// advance moves the round of a song on one phase.
func (a *audioEnv) advance(t *testing.T, clubID int64, sub domain.Submission) {
	t.Helper()
	require.NoError(t, a.rounds.ForceAdvance(context.Background(), clubID, sub.RoundID, time.Now()))
}

// withoutAudioDir is the same app on the same database, started with downloads off.
func (a *audioEnv) withoutAudioDir() *env {
	e := *a.env
	e.h = NewServer(a.db, "test-secret", time.UTC, nil).Handler()
	return &e
}

func audioPath(slug, month string, submissionID int64) string {
	return fmt.Sprintf("/c/%s/rounds/%s/submissions/%d/audio", slug, month, submissionID)
}

func TestAudioIsServedWhileVoting(t *testing.T) {
	a := newAudioEnv(t)
	c, sam, _, _, subs := votingClub(t, a.env, "friends")
	a.downloadAll(t)
	path := audioPath("friends", "2026-03", subs[0].ID)

	rec := a.do("GET", path, &sam, c, nil)
	wantStatus(t, rec, http.StatusOK)
	require.Equal(t, audioBytes, rec.Body.String())
	require.Equal(t, "audio/mp4", rec.Header().Get("Content-Type"))
	require.Contains(t, rec.Header().Get("Cache-Control"), "private")

	// Players seek with Range requests.
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Range", "bytes=2-5")
	rec = httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	wantStatus(t, rec, http.StatusPartialContent)
	require.Equal(t, "2345", rec.Body.String())

	// Like the round page itself, listening does not need an identity.
	wantStatus(t, a.do("GET", path, nil, c, nil), http.StatusOK)

	a.advance(t, c.ID, subs[0])
	wantStatus(t, a.do("GET", path, &sam, c, nil), http.StatusNotFound) // voting is over
}

// Nobody may hear another player's song before voting, even though its download
// starts the moment it is submitted.
func TestAudioIsNotServedWhileSubmitting(t *testing.T) {
	a := newAudioEnv(t)
	c, sam, kit := submittingClub(t, a.env, "friends")
	wantStatus(t, a.do("POST", "/c/friends/rounds/2026-03/submission", &sam, c, songValues("Queen", "Song 1", "https://example.com/1")), http.StatusSeeOther)
	job, ok := a.download(t)
	require.True(t, ok, "the download is made while submissions are still open")

	for _, who := range []*domain.Player{&sam, &kit, nil} {
		wantStatus(t, a.do("GET", audioPath("friends", "2026-03", job.SubmissionID), who, c, nil), http.StatusNotFound)
	}
}

func TestAudioIsNotServedWhenUnavailable(t *testing.T) {
	a := newAudioEnv(t)
	c, sam, _, _, subs := votingClub(t, a.env, "friends")
	get := func(path string) int { return a.do("GET", path, &sam, c, nil).Code }
	path := audioPath("friends", "2026-03", subs[0].ID)

	require.Equal(t, http.StatusNotFound, get(path), "not downloaded yet")

	// Downloaded according to the database, but the file has gone.
	job, ok := a.download(t)
	require.True(t, ok)
	require.Equal(t, subs[0].ID, job.SubmissionID)
	require.NoError(t, os.Remove(filepath.Join(a.dir, job.FileName)))
	require.Equal(t, http.StatusNotFound, get(path), "file missing")

	require.Equal(t, http.StatusNotFound, get("/c/friends/rounds/2026-03/submissions/abc/audio"))
	require.Equal(t, http.StatusNotFound, get(audioPath("friends", "2026-03", 99999)))
	require.Equal(t, http.StatusNotFound, get(audioPath("friends", "2031-01", subs[0].ID)))
}

func TestAudioCannotBeReachedThroughAnotherClub(t *testing.T) {
	a := newAudioEnv(t)
	_, _, _, _, friends := votingClub(t, a.env, "friends")
	oc, osam, _, _, others := votingClub(t, a.env, "others")
	a.downloadAll(t)

	wantStatus(t, a.do("GET", audioPath("others", "2026-03", others[0].ID), &osam, oc, nil), http.StatusOK)
	wantStatus(t, a.do("GET", audioPath("others", "2026-03", friends[0].ID), &osam, oc, nil), http.StatusNotFound)
}

func TestVotingPageOffersPlaybackOnlyForReadySongs(t *testing.T) {
	a := newAudioEnv(t)
	c, sam, _, _, subs := votingClub(t, a.env, "friends")
	_, ok := a.download(t) // only the oldest song finishes
	require.True(t, ok)

	body := a.do("GET", "/c/friends/rounds/2026-03", &sam, c, nil).Body.String()
	require.Equal(t, 1, strings.Count(body, "<audio"))
	require.Contains(t, body, `src="`+audioPath("friends", "2026-03", subs[0].ID)+`"`)
	require.Contains(t, body, "Listen", "the link to the original is still offered")
	require.Contains(t, body, "</html>", "rendered fully")

	off := a.withoutAudioDir()
	wantStatus(t, off.do("GET", audioPath("friends", "2026-03", subs[0].ID), &sam, c, nil), http.StatusNotFound)
	require.NotContains(t, off.do("GET", "/c/friends/rounds/2026-03", &sam, c, nil).Body.String(), "<audio")
}

// The season's final plays the favourites kept from its rounds.
func TestAudioPlaysInTheFinal(t *testing.T) {
	a := newAudioEnv(t)
	c, sam, _, _, subs := closedClub(t, a.env, "friends") // kit and sam tie for favourite
	ctx := context.Background()
	for _, month := range []string{"2026-04", "2026-05"} { // the other two pick, and nobody plays
		r, err := a.rounds.Create(ctx, c.ID, month, time.Now(), func(ids []int64) int64 { return ids[0] })
		require.NoError(t, err)
		require.NoError(t, a.rounds.SetTheme(ctx, c.ID, r.ID, sam.ID, "Sun", time.Now()))
		require.NoError(t, a.rounds.ForceAdvance(ctx, c.ID, r.ID, time.Now()))
		require.NoError(t, a.rounds.ForceAdvance(ctx, c.ID, r.ID, time.Now()))
		require.NoError(t, a.rounds.Publish(ctx, c.ID, r.ID, time.Now()))
	}
	wantStatus(t, a.do("POST", "/c/friends/admin/rounds", &sam, c, url.Values{"month": {"2026-06"}}), http.StatusSeeOther)
	a.downloadAll(t)

	body := a.do("GET", "/c/friends/rounds/2026-06", &sam, c, nil).Body.String()
	require.Equal(t, 2, strings.Count(body, "<audio"), "one player per finalist")
	require.Contains(t, body, "</html>", "rendered fully")
	wantStatus(t, a.do("GET", audioPath("friends", "2026-06", subs[0].ID), &sam, c, nil), http.StatusOK)
	wantStatus(t, a.do("GET", audioPath("friends", "2026-06", subs[2].ID), &sam, c, nil), http.StatusNotFound) // not a finalist
	require.Contains(t, a.do("GET", "/c/friends/admin", &sam, c, nil).Body.String(), "Audio downloads: 2 ready")

	// The final's review page covers its finalists too.
	wantStatus(t, a.do("POST", "/c/friends/admin/rounds/2026-06/advance", &sam, c, url.Values{}), http.StatusSeeOther)
	body = a.do("GET", "/c/friends/admin/rounds/2026-06/review", &sam, c, nil).Body.String()
	require.Equal(t, 2, strings.Count(body, "Download again"))
	require.Contains(t, body, "</html>", "rendered fully")
}

// failedAndReady leaves song 0 ready, song 1 failed for good and song 2 queued.
func (a *audioEnv) failedAndReady(t *testing.T, subs []domain.Submission) {
	t.Helper()
	ctx := context.Background()
	_, ok := a.download(t)
	require.True(t, ok)
	job, ok, err := a.media.Next(ctx, time.Now())
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, subs[1].ID, job.SubmissionID)
	require.NoError(t, a.media.Fail(ctx, job, "ERROR: Video unavailable https://example.com/2", true, time.Now()))
}

func (a *audioEnv) counts(t *testing.T, clubID, roundID int64) store.MediaCounts {
	t.Helper()
	c, err := a.media.Counts(context.Background(), clubID, roundID)
	require.NoError(t, err)
	return c
}

func TestAdminPageShowsOnlyDownloadTotalsAndRetries(t *testing.T) {
	a := newAudioEnv(t)
	c, sam, kit, _, subs := votingClub(t, a.env, "friends")
	a.failedAndReady(t, subs)

	body := a.do("GET", "/c/friends/admin", &sam, c, nil).Body.String()
	require.Contains(t, body, "Audio downloads: 1 ready, 1 waiting, 1 failed")
	require.Contains(t, body, "Retry failed downloads")
	require.Contains(t, body, "</html>", "rendered fully")
	// This page lists players, so nothing about an individual song may appear.
	require.NotContains(t, body, "Video unavailable")
	require.NotContains(t, body, "example.com/2")
	require.NotContains(t, body, "Song 2")

	retry := "/c/friends/admin/rounds/2026-03/audio/retry"
	wantStatus(t, a.do("POST", retry, &kit, c, url.Values{}), http.StatusForbidden)
	require.Equal(t, 1, a.counts(t, c.ID, subs[0].RoundID).Failed, "a non-admin changed nothing")
	wantStatus(t, a.do("POST", retry, &sam, c, url.Values{}), http.StatusSeeOther)
	require.Equal(t, store.MediaCounts{Pending: 2, Ready: 1}, a.counts(t, c.ID, subs[0].RoundID))

	off := a.withoutAudioDir()
	require.NotContains(t, off.do("GET", "/c/friends/admin", &sam, c, nil).Body.String(), "Audio downloads")
	wantStatus(t, off.do("POST", retry, &sam, c, url.Values{}), http.StatusNotFound)
}

func TestReviewPageShowsEachSongsDownloadAndRetries(t *testing.T) {
	a := newAudioEnv(t)
	c, sam, kit, _, subs := votingClub(t, a.env, "friends")
	_, _, _, _, others := votingClub(t, a.env, "others")
	a.failedAndReady(t, subs)
	a.advance(t, c.ID, subs[0])
	review := "/c/friends/admin/rounds/2026-03/review"
	retry := func(id int64) string {
		return fmt.Sprintf("/c/friends/admin/rounds/2026-03/submissions/%d/audio/retry", id)
	}

	body := a.do("GET", review, &sam, c, nil).Body.String()
	require.Contains(t, body, "only the favourite")
	require.Contains(t, body, "ERROR: Video unavailable", "song-level detail belongs on this page")
	require.Equal(t, 2, strings.Count(body, `/audio/retry"`), "buttons for the ready and the failed song, none for the untried one")
	require.Contains(t, body, "</html>", "rendered fully")

	wantStatus(t, a.do("POST", retry(subs[1].ID), &kit, c, url.Values{}), http.StatusForbidden)
	rec := a.do("POST", retry(subs[1].ID), &sam, c, url.Values{})
	wantStatus(t, rec, http.StatusSeeOther)
	require.Equal(t, review, rec.Header().Get("Location"))
	require.Equal(t, store.MediaCounts{Pending: 2, Ready: 1}, a.counts(t, c.ID, subs[0].RoundID))

	wantStatus(t, a.do("POST", retry(others[0].ID), &sam, c, url.Values{}), http.StatusNotFound)
	wantStatus(t, a.do("POST", retry(99999), &sam, c, url.Values{}), http.StatusNotFound)
}
