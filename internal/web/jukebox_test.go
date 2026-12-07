package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"musiclub/internal/domain"
)

var jukeboxCookie = &http.Cookie{Name: skinCookie, Value: skinJukebox}

// jukebox sends a request with the jukebox skin chosen.
func (e *env) jukebox(method, path string, as *domain.Player, club domain.Club, form url.Values) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(method, path, as, club, form, jukeboxCookie)
}

// wantJukeboxPage checks a whole jukebox page rendered. Template errors are only
// logged, and cut the page short, so the closing tag is the tell.
func wantJukeboxPage(t *testing.T, rec *httptest.ResponseRecorder, status int) string {
	t.Helper()
	wantStatus(t, rec, status)
	body := rec.Body.String()
	require.Contains(t, body, "/static/jukebox.css")
	require.True(t, strings.HasSuffix(strings.TrimSpace(body), "</html>"), "page was cut short:\n%s", body)
	return body
}

func TestSkinSwitch(t *testing.T) {
	e := newEnv(t)
	c := e.club("friends")

	// The simple view is the default, and offers the jukebox.
	body := e.do("GET", "/c/friends", nil, c, nil).Body.String()
	require.Contains(t, body, "/static/style.css")
	require.Contains(t, body, `<input type="hidden" name="next" value="/c/friends">`)

	// Switching sets a site-wide cookie and goes back.
	rec := e.do("POST", "/view", nil, c, url.Values{"view": {"jukebox"}, "next": {"/c/friends/stats"}})
	wantStatus(t, rec, http.StatusSeeOther)
	require.Equal(t, "/c/friends/stats", rec.Header().Get("Location"))
	var got *http.Cookie
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == skinCookie {
			got = ck
		}
	}
	require.NotNil(t, got)
	require.Equal(t, "jukebox", got.Value)
	require.Equal(t, "/", got.Path)

	wantJukeboxPage(t, e.do("GET", "/c/friends", nil, c, nil, got), http.StatusOK)

	// Only ever back to this site, and unknown skins mean simple.
	for _, next := range []string{"//evil.example", "https://evil.example", `/\evil.example`, ""} {
		rec = e.do("POST", "/view", nil, c, url.Values{"view": {"jukebox"}, "next": {next}})
		require.Equal(t, "/", rec.Header().Get("Location"), "next=%q", next)
	}
	rec = e.do("POST", "/view", nil, c, url.Values{"view": {"nonsense"}, "next": {"/"}})
	require.Contains(t, rec.Header().Get("Set-Cookie"), skinCookie+"=simple")
}

func TestJukeboxRendersEveryPage(t *testing.T) {
	e := newEnv(t)
	other := e.club("other")
	c, sam, kit, _, subs := closedClub(t, e, "friends")
	wantStatus(t, e.do("POST", "/c/friends/admin/rounds", &sam, c, url.Values{"month": {"2026-04"}}), http.StatusSeeOther)

	for _, path := range []string{
		"/c/friends",
		"/c/friends/whoami",
		"/c/friends/admin",
		"/c/friends/stats",
		fmt.Sprintf("/c/friends/stats/players/%d", kit.ID),
		"/c/friends/rounds/2026-03/results",
		"/c/friends/rounds/2026-04", // theme_pending
		"/c/friends/admin/rounds/2026-03/review",
	} {
		t.Run(path, func(t *testing.T) {
			wantJukeboxPage(t, e.jukebox("GET", path, &sam, c, nil), http.StatusOK)
			if !strings.Contains(path, "admin") {
				wantJukeboxPage(t, e.jukebox("GET", path, nil, c, nil), http.StatusOK)
			}
		})
	}
	wantJukeboxPage(t, e.jukebox("GET", "/", nil, other, nil), http.StatusOK)
	wantJukeboxPage(t, e.jukebox("GET", "/c/nope", nil, other, nil), http.StatusNotFound)

	// Results show the winners' tabs: Song 1 and Song 2 tie on favourite votes,
	// Song 3 wins best fit. The sheet keeps the tables but not the song list.
	body := e.jukebox("GET", "/c/friends/rounds/2026-03/results", &sam, c, nil).Body.String()
	require.Equal(t, 2, strings.Count(body, `class="tab best-song"`))
	require.Equal(t, 1, strings.Count(body, `class="tab best-theme"`))
	require.Contains(t, body, subs[2].URL)
	require.Contains(t, body, "Points Breakdown")
	require.NotContains(t, body, "All Songs")
}

func TestJukeboxSubmitting(t *testing.T) {
	e := newEnv(t)
	c, sam, kit := submittingClub(t, e, "friends")
	page := "/c/friends/rounds/2026-03"

	// Your tab holds the title and artist fields, attached to the search form below.
	body := wantJukeboxPage(t, e.jukebox("GET", page, &kit, c, nil), http.StatusOK)
	require.Contains(t, body, `id="my-tab" hx-preserve="true"`)
	require.Contains(t, body, `<input form="song-search" name="title"`)
	require.Contains(t, body, `<input form="song-search" name="artist"`)
	require.Contains(t, body, `<form id="song-search"`)
	require.Contains(t, body, `hx-get="/c/friends/rounds/2026-03/status?phase=submitting"`)

	// Anonymous visitors get no fields.
	body = wantJukeboxPage(t, e.jukebox("GET", page, nil, c, nil), http.StatusOK)
	require.NotContains(t, body, `name="title"`)
	require.Contains(t, body, "Tell us who you are")

	// The search step is the jukebox's, and still pulls the fields off the tab.
	rec := e.jukebox("POST", page+"/submission/search", &kit, c, url.Values{"artist": {"Queen"}, "title": {"Radio Ga Ga"}})
	wantStatus(t, rec, http.StatusOK)
	require.Contains(t, rec.Body.String(), `class="slip paper"`)
	require.Contains(t, rec.Body.String(), `name="url"`)

	// Submitting is the same POST; your tab then shows your song.
	wantStatus(t, e.jukebox("POST", page+"/submission", &sam, c, songValues("Queen", "Radio Ga Ga", "https://example.com/x")), http.StatusSeeOther)
	body = wantJukeboxPage(t, e.jukebox("GET", page, &sam, c, nil), http.StatusOK)
	require.Contains(t, body, "Radio Ga Ga")
	require.NotContains(t, body, `name="title"`)

	// Others see Sam's light, never the song. The polled grid leaves your tab empty for htmx to keep.
	rec = e.jukebox("GET", page+"/status?phase=submitting", &kit, c, nil)
	wantStatus(t, rec, http.StatusOK)
	frag := rec.Body.String()
	require.Contains(t, frag, `aria-label="sam submitted"`)
	require.Contains(t, frag, `aria-label="kit hasn't submitted"`)
	require.Contains(t, frag, `id="my-tab" hx-preserve="true"`)
	require.NotContains(t, frag, "Radio Ga Ga")
	require.NotContains(t, frag, "<html")
}

func TestJukeboxVoting(t *testing.T) {
	e := newEnv(t)
	c, sam, kit, pat, subs := votingClub(t, e, "friends")
	page := "/c/friends/rounds/2026-03"

	// Each song's lights are the ballot's radio buttons, except on your own song.
	body := wantJukeboxPage(t, e.jukebox("GET", page, &kit, c, nil), http.StatusOK)
	require.Equal(t, 2, strings.Count(body, `name="favorite_submission_id"`))
	require.Equal(t, 2, strings.Count(body, `name="best_fit_submission_id"`))
	require.NotContains(t, body, fmt.Sprintf(`name="favorite_submission_id" value="%d"`, subs[1].ID), "Kit's own song")
	require.Contains(t, body, `<form id="ballot"`)

	// Each other song's centre box is a guess, attached to the ballot; the slip has no list of them.
	require.Equal(t, 2, strings.Count(body, `<select class="guess"`))
	require.Contains(t, body, fmt.Sprintf(`<select class="guess" id="guess-%d" name="guess_%d" form="ballot" required`, subs[0].ID, subs[0].ID))
	require.NotContains(t, body, fmt.Sprintf(`name="guess_%d"`, subs[1].ID), "Kit's own song")
	require.NotContains(t, body, "guesses-fieldset")

	// Picking a name refreshes every guess in place, with that name taken on the others.
	rec := e.jukebox("GET", fmt.Sprintf("%s/ballot-guesses?guess_%d=%d&guess_%d=", page, subs[0].ID, sam.ID, subs[2].ID), &kit, c, nil)
	wantStatus(t, rec, http.StatusOK)
	frag := rec.Body.String()
	require.NotContains(t, frag, "<html")
	require.Equal(t, 2, strings.Count(frag, `hx-swap-oob="true"`))
	require.Contains(t, frag, fmt.Sprintf(`<option value="%d" selected>sam</option>`, sam.ID))
	require.Contains(t, frag, fmt.Sprintf(`<option value="%d" disabled>sam</option>`, sam.ID))
	require.NotContains(t, frag, fmt.Sprintf(`<option value="%d"`, kit.ID), "you can't guess yourself")

	// The ballot is the same POST.
	wantStatus(t, e.jukebox("POST", page+"/ballot", &kit, c, url.Values{
		"favorite_submission_id":            {fmt.Sprint(subs[0].ID)},
		"best_fit_submission_id":            {fmt.Sprint(subs[2].ID)},
		fmt.Sprintf("guess_%d", subs[0].ID): {fmt.Sprint(sam.ID)},
		fmt.Sprintf("guess_%d", subs[2].ID): {fmt.Sprint(pat.ID)},
	}), http.StatusSeeOther)

	// Afterwards your picks stay lit, and the form is gone.
	body = wantJukeboxPage(t, e.jukebox("GET", page, &kit, c, nil), http.StatusOK)
	require.NotContains(t, body, `<form id="ballot"`)
	require.Contains(t, body, `aria-label="kit voted"`)
	require.Len(t, regexp.MustCompile(`<span class="light lit">[A-Z][12]</span>`).FindAllString(body, -1), 2, "favourite and best fit")
	require.NotContains(t, body, `<select class="guess"`)
	// Your guesses stay in the centre boxes: Pat's name is on Pat's own tab and on Song 3.
	require.Equal(t, 2, strings.Count(body, `<div class="row player"><span class="fit" style="--chars: 3">pat</span></div>`))

	wantJukeboxPage(t, e.jukebox("GET", page, nil, c, nil), http.StatusOK)
}
