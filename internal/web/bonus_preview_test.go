package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

// A preview of a round in review must count bonus tracks: their votes and the
// guesses about them, which sit in their own guessing pool.
func TestPreviewCountsBonusTracks(t *testing.T) {
	e := newEnv(t)
	c, sam, kit := submittingClub(t, e, "friends")
	pat := e.player(c, "Pat", false)
	page := "/c/friends/rounds/2026-03"

	wantStatus(t, e.do("POST", page+"/submission", &sam, c, songValues("Queen", "Song 1", "https://example.com/1")), http.StatusSeeOther)
	bonus := songValues("Abba", "Bonus", "https://example.com/b")
	bonus.Set("bonus", "1")
	wantStatus(t, e.do("POST", page+"/submission", &sam, c, bonus), http.StatusSeeOther)
	wantStatus(t, e.do("POST", page+"/submission", &kit, c, songValues("Beatles", "Song 2", "https://example.com/2")), http.StatusSeeOther)
	wantStatus(t, e.do("POST", page+"/submission", &pat, c, songValues("Bowie", "Song 3", "https://example.com/3")), http.StatusSeeOther)

	round, err := e.rounds.ByMonth(context.Background(), c.ID, "2026-03")
	require.NoError(t, err)
	_, err = e.db.Exec(`UPDATE rounds SET phase = 'voting', voting_due_at = datetime('now', '+14 days') WHERE id = ?`, round.ID)
	require.NoError(t, err)
	subs, err := e.submissions.List(context.Background(), c.ID, round.ID)
	require.NoError(t, err)

	var samMain, samBonus, kitSong, patSong int64
	for _, s := range subs {
		switch {
		case s.PlayerID == sam.ID && s.IsBonus:
			samBonus = s.ID
		case s.PlayerID == sam.ID:
			samMain = s.ID
		case s.PlayerID == kit.ID:
			kitSong = s.ID
		default:
			patSong = s.ID
		}
	}

	// Sam votes for Kit's song (best song) and Pat's (best fit); guesses the other two.
	wantStatus(t, e.do("POST", page+"/ballot", &sam, c, url.Values{
		"favorite_submission_id":         {fmt.Sprint(kitSong)},
		"best_fit_submission_id":         {fmt.Sprint(patSong)},
		fmt.Sprintf("guess_%d", kitSong): {fmt.Sprint(kit.ID)},
		fmt.Sprintf("guess_%d", patSong): {fmt.Sprint(pat.ID)},
	}), http.StatusSeeOther)

	// Kit votes for Sam's bonus track (best song) and Sam's main song (best fit).
	wantStatus(t, e.do("POST", page+"/ballot", &kit, c, url.Values{
		"favorite_submission_id":          {fmt.Sprint(samBonus)},
		"best_fit_submission_id":          {fmt.Sprint(samMain)},
		fmt.Sprintf("guess_%d", samMain):  {fmt.Sprint(sam.ID)},
		fmt.Sprintf("guess_%d", samBonus): {fmt.Sprint(sam.ID)},
		fmt.Sprintf("guess_%d", patSong):  {fmt.Sprint(pat.ID)},
	}), http.StatusSeeOther)

	_, err = e.db.Exec(`UPDATE rounds SET phase = 'review' WHERE id = ?`, round.ID)
	require.NoError(t, err)

	// Only admins see the preview; the bonus track is in it, with Kit's guess about it.
	resultsURL := page + "/results"
	wantStatus(t, e.do("GET", resultsURL, &kit, c, nil), http.StatusSeeOther)
	body := e.do("GET", resultsURL, &sam, c, nil).Body.String()
	require.Contains(t, body, "Preview")
	require.Contains(t, body, `<a href="https://example.com/b" target="_blank" rel="noopener noreferrer nofollow">Bonus</a> <span class="tag">bonus</span>`)
	require.Contains(t, body, `<span class="who">sam</span> <span class="tag">bonus</span>`)
	require.Contains(t, body, `Best bonus track</dt><dd><strong>sam</strong>`)
	require.Contains(t, body, "Who Guessed Whom")
	require.NotContains(t, body, "No points were scored.")
}
