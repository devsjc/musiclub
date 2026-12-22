package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"musiclub/internal/store"
)

// The season's last round, from starting it on the admin page to the next season.
func TestFinalFlow(t *testing.T) {
	e := newEnv(t)
	c, sam, kit, pat, subs := closedClub(t, e, "friends") // kit and sam tie for favourite
	ctx := context.Background()
	for _, month := range []string{"2026-04", "2026-05"} { // the other two pick, and nobody plays
		r, err := e.rounds.Create(ctx, c.ID, month, time.Now(), func(ids []int64) int64 { return ids[0] })
		require.NoError(t, err)
		require.NoError(t, e.rounds.SetTheme(ctx, c.ID, r.ID, sam.ID, "Sun", "", time.Now())) // sam is an admin
		require.NoError(t, e.rounds.ForceAdvance(ctx, c.ID, r.ID, time.Now()))
		require.NoError(t, e.rounds.ForceAdvance(ctx, c.ID, r.ID, time.Now()))
		require.NoError(t, e.rounds.Publish(ctx, c.ID, r.ID, time.Now()))
	}

	require.Contains(t, e.do("GET", "/c/friends/admin", &sam, c, nil).Body.String(), "Start the final")
	wantStatus(t, e.do("POST", "/c/friends/admin/rounds", &sam, c, url.Values{"month": {"2026-06"}}), http.StatusSeeOther)
	page := "/c/friends/rounds/2026-06"
	for _, path := range []string{"/c/friends", "/c/friends/admin", page} {
		rec := e.do("GET", path, &sam, c, nil)
		wantStatus(t, rec, http.StatusOK)
		require.Contains(t, rec.Body.String(), "Best of the best", path)
		require.Contains(t, rec.Body.String(), "</html>", "%s rendered fully", path)
	}

	require.Contains(t, e.do("GET", "/c/friends/admin", &sam, c, nil).Body.String(), "Advance to review", "an admin can cut the final short")

	// The favourites are up; you can't choose your own.
	option := func(i int) string { return fmt.Sprintf(`<option value="%d">`, subs[i].ID) }
	require.NoError(t, store.NewAudio(e.db).Save(ctx, store.WantedAudio{SubmissionID: subs[0].ID, URL: subs[0].URL}, []byte("mp3")))
	body := e.do("GET", page, &sam, c, nil).Body.String()
	require.NotContains(t, body, option(0))
	require.Contains(t, body, option(1))
	require.NotContains(t, body, option(2), "pat's song won best fit, not favourite")
	require.Contains(t, body, fmt.Sprintf(`href="%s/songs/%d/audio"`, page, subs[0].ID))
	wantStatus(t, e.do("GET", fmt.Sprintf("%s/songs/%d/audio", page, subs[0].ID), &sam, c, nil), http.StatusOK)

	vote := func(i int) url.Values { return url.Values{"submission_id": {fmt.Sprint(subs[i].ID)}} }
	wantStatus(t, e.do("POST", page+"/ballot", &sam, c, vote(0)), http.StatusUnprocessableEntity)
	wantStatus(t, e.do("POST", page+"/ballot", &sam, c, nil), http.StatusUnprocessableEntity)
	wantStatus(t, e.do("POST", page+"/ballot", &sam, c, vote(1)), http.StatusSeeOther)
	wantStatus(t, e.do("POST", page+"/ballot", &sam, c, vote(1)), http.StatusConflict)
	body = e.do("GET", page, &sam, c, nil).Body.String()
	require.Contains(t, body, "You have cast your vote")
	require.Contains(t, body, "✓ sam")
	wantStatus(t, e.do("POST", page+"/ballot", &kit, c, vote(0)), http.StatusSeeOther)
	wantStatus(t, e.do("POST", page+"/ballot", &pat, c, vote(1)), http.StatusSeeOther)

	// Everyone has voted, so the next page load moves it to review.
	require.Contains(t, e.do("GET", page, &pat, c, nil).Body.String(), "Results are coming soon")
	wantStatus(t, e.do("GET", page+"/results", &pat, c, nil), http.StatusSeeOther)
	body = e.do("GET", "/c/friends/admin/rounds/2026-06/review", &sam, c, nil).Body.String()
	require.Contains(t, body, "Publishing ends season 1")
	require.NotContains(t, body, "Song Keys")
	require.Contains(t, body, "</html>")
	wantStatus(t, e.do("POST", "/c/friends/admin/rounds/2026-06/publish", &sam, c, nil), http.StatusSeeOther)

	body = e.do("GET", page+"/results", &pat, c, nil).Body.String()
	require.Contains(t, body, "Song of the season")
	require.Equal(t, 1, strings.Count(body, `class="tab best-both"`), "one song of the season")
	require.Contains(t, body, `<span class="fit" style="--chars: 6">Song 2</span>`)
	require.Contains(t, body, "2 votes")

	// Stats start again, and the old season is still there.
	body = e.do("GET", "/c/friends/stats", &pat, c, nil).Body.String()
	require.Contains(t, body, "Season 2 Stats")
	require.Contains(t, body, "No rounds have been published yet this season")
	body = e.do("GET", "/c/friends/stats?season=1", &pat, c, nil).Body.String()
	require.Contains(t, body, "Leaderboard")
	require.Contains(t, body, page+"/results")
	require.Contains(t, e.do("GET", "/c/friends/stats?season=all", &pat, c, nil).Body.String(), "All-Time Stats")
	wantStatus(t, e.do("GET", "/c/friends/stats?season=9", &pat, c, nil), http.StatusNotFound)
	require.Contains(t, e.do("GET", "/c/friends/admin", &sam, c, nil).Body.String(), "Season 2. Still to pick a theme: kit, pat, sam")
}
