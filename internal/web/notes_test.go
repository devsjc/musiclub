package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResultsPreviewAndNotes(t *testing.T) {
	e := newEnv(t)
	c, sam, kit, _, _ := reviewClub(t, e, "friends")
	resultsURL := "/c/friends/rounds/2026-03/results"
	notesURL := "/c/friends/admin/rounds/2026-03/notes"

	// In review, players can't see the results; the admin sees a preview, with points.
	wantStatus(t, e.do("GET", resultsURL, &kit, c, nil), http.StatusSeeOther)
	body := e.do("GET", resultsURL, &sam, c, nil).Body.String()
	require.Contains(t, body, "Preview")
	require.Contains(t, body, `name="note_winners"`)
	require.NotContains(t, body, "No points were scored.")

	// The preview doesn't leak into season stats.
	var seasonPoints int
	require.NoError(t, e.db.QueryRow(`SELECT COALESCE(SUM(points), 0) FROM player_rounds`).Scan(&seasonPoints))
	require.Zero(t, seasonPoints)

	// Only admins write notes, and not too long ones.
	wantStatus(t, e.do("POST", notesURL, &kit, c, url.Values{"note_intro": {"hi"}}), http.StatusForbidden)
	wantStatus(t, e.do("POST", notesURL, &sam, c, url.Values{"note_intro": {strings.Repeat("a", 2001)}}), http.StatusUnprocessableEntity)

	rec := e.do("POST", notesURL, &sam, c, url.Values{
		"note_intro":   {"What a month.\r\n\r\nSecond <b>paragraph</b>."},
		"note_winners": {"Bowie, again."},
	})
	wantStatus(t, rec, http.StatusSeeOther)
	require.Equal(t, resultsURL, rec.Header().Get("Location"))
	require.Contains(t, e.do("GET", resultsURL, &sam, c, nil).Body.String(), "Bowie, again.")

	// Clearing a note removes it.
	wantStatus(t, e.do("POST", notesURL, &sam, c, url.Values{"note_intro": {"What a month.\n\nSecond <b>paragraph</b>."}}), http.StatusSeeOther)

	wantStatus(t, e.do("POST", "/c/friends/admin/rounds/2026-03/publish", &sam, c, url.Values{"confirm_uncurated": {"1"}}), http.StatusSeeOther)

	// Once published, everyone sees the notes, escaped, with line breaks kept.
	body = e.do("GET", resultsURL, &kit, c, nil).Body.String()
	require.Contains(t, body, "What a month.\n\nSecond &lt;b&gt;paragraph&lt;/b&gt;.")
	require.NotContains(t, body, "Bowie, again.")
	require.NotContains(t, body, "<textarea")

	// And they can no longer change.
	wantStatus(t, e.do("POST", notesURL, &sam, c, url.Values{"note_intro": {"Late edit"}}), http.StatusConflict)
}
