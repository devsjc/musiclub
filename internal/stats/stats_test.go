package stats

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"musiclub/internal/db"
	"musiclub/internal/domain"
	"musiclub/internal/rounds"
	"musiclub/internal/store"
)

func setupClosedRound(t *testing.T) (*Store, *rounds.Service, domain.Club, domain.Round, domain.Player, domain.Player, domain.Player) {
	t.Helper()
	database, err := db.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { database.Close() })

	ctx := context.Background()
	clubs := store.NewClubs(database)
	players := store.NewPlayers(database)
	club, err := clubs.Create(ctx, "friends", "Friends Club")
	require.NoError(t, err)

	sam, err := players.Create(ctx, club.ID, "Sam", true)
	require.NoError(t, err)
	kit, err := players.Create(ctx, club.ID, "Kit", false)
	require.NoError(t, err)
	pat, err := players.Create(ctx, club.ID, "Pat", false)
	require.NoError(t, err)

	svc := rounds.New(database, nil)

	// Round
	r, err := svc.StartRound(ctx, club.ID, "2026-03")
	require.NoError(t, err)
	require.NoError(t, svc.SetTheme(ctx, club.ID, r.ID, r.PickerID, "Rain", ""))

	// Submissions
	sub1, err := svc.SubmitSong(ctx, club.ID, r.ID, sam.ID, rounds.Song{Artist: "Queen", Title: "Song 1", URL: "https://example.com/1"})
	require.NoError(t, err)
	sub2, err := svc.SubmitSong(ctx, club.ID, r.ID, kit.ID, rounds.Song{Artist: "Beatles", Title: "Song 2", URL: "https://example.com/2"})
	require.NoError(t, err)
	sub3, err := svc.SubmitSong(ctx, club.ID, r.ID, pat.ID, rounds.Song{Artist: "Bowie", Title: "Song 3", URL: "https://example.com/3"})
	require.NoError(t, err)

	// Advance to voting
	due := time.Now().AddDate(0, 0, 14).UTC().Format("2006-01-02 15:04:05")
	_, err = database.Exec(`UPDATE rounds SET phase = 'voting', voting_due_at = ? WHERE id = ?`, due, r.ID)
	require.NoError(t, err)

	ballots := store.NewBallots(database)
	// Sam votes: Fav = sub2 (Kit), Fit = sub3 (Pat). Guesses: sub2=Kit, sub3=Pat
	bSam := domain.Ballot{
		RoundID:              r.ID,
		VoterID:              sam.ID,
		FavoriteSubmissionID: sub2.ID,
		FavoriteComment:      "Kit's song is great",
		BestFitSubmissionID:  sub3.ID,
		BestFitComment:       "Pat fits rain",
		Guesses: map[int64]int64{
			sub2.ID: kit.ID,
			sub3.ID: pat.ID,
		},
	}
	require.NoError(t, ballots.Create(ctx, club.ID, bSam, time.Now()))

	// Kit votes: Fav = sub1 (Sam), Fit = sub3 (Pat). Guesses: sub1=Sam, sub3=Pat
	bKit := domain.Ballot{
		RoundID:              r.ID,
		VoterID:              kit.ID,
		FavoriteSubmissionID: sub1.ID,
		FavoriteComment:      "Sam's song is cool",
		BestFitSubmissionID:  sub3.ID,
		BestFitComment:       "Pat's song fits best",
		Guesses: map[int64]int64{
			sub1.ID: sam.ID,
			sub3.ID: pat.ID,
		},
	}
	require.NoError(t, ballots.Create(ctx, club.ID, bKit, time.Now()))

	// Advance to review
	_, err = database.Exec(`UPDATE rounds SET phase = 'review' WHERE id = ?`, r.ID)
	require.NoError(t, err)

	// Feature quote for winning song sub3 (Pat won Best Fit)
	require.NoError(t, svc.AddFeaturedQuote(ctx, club.ID, r.ID, sub3.ID, domain.QuoteCategoryBestFit, nil, "Pat fits rain!"))

	// Publish round (force=true)
	require.NoError(t, svc.Publish(ctx, club.ID, r.ID, true))

	_, err = svc.StartRound(ctx, club.ID, "2026-04") // the next one is open
	require.NoError(t, err)
	r, err = store.NewRounds(database).Get(ctx, club.ID, r.ID)
	require.NoError(t, err)
	require.Equal(t, domain.PhaseClosed, r.Phase)

	statsStore := NewStore(database)
	return statsStore, svc, club, r, sam, kit, pat
}

func TestMonthSummary(t *testing.T) {
	statsStore, _, _, r, sam, _, pat := setupClosedRound(t)

	sum, err := statsStore.MonthSummary(context.Background(), r.ID, false)
	require.NoError(t, err)

	// Kit and Sam tie for best song; Pat wins best fit, and has the most votes overall.
	var winners []string
	for _, w := range sum.Winners {
		winners = append(winners, w.Category+" "+w.Submitter)
	}
	require.ElementsMatch(t, []string{"favorite kit", "favorite sam", "best_fit pat", "overall pat"}, winners)
	require.Equal(t, []Quote{{Text: "Pat fits rain!"}}, sum.Winners[2].Quotes)
	require.Empty(t, sum.Winners[3].Quotes)

	require.Len(t, sum.Songs, 3)
	top := sum.Songs[0]
	require.Equal(t, "Bowie", top.Artist)
	require.Equal(t, 2, top.Votes())
	require.Equal(t, Guesses{Correct: 2, Total: 2}, top.Guesses)
	require.Equal(t, []Review{{"best_fit", "kit", "Pat's song fits best"}, {"best_fit", "sam", "Pat fits rain"}}, top.Reviews)
	require.Equal(t, Guess{Name: "pat", Correct: true}, sum.Guesses[top.ID][sam.ID])

	// Everyone who took part has a score.
	require.Len(t, sum.History.Players, 3)
	p := sum.ByRound()[0]
	require.Equal(t, pat.ID, p.PlayerID)
	require.Equal(t, 1, p.Wins())
	require.Zero(t, p.GuessPlace, "pat made no guesses")
}

func TestClubStats(t *testing.T) {
	statsStore, svc, club, _, sam, kit, pat := setupClosedRound(t)
	ctx := context.Background()
	open, err := store.NewRounds(statsStore.db).Current(ctx, club.ID)
	require.NoError(t, err)
	require.NoError(t, svc.SetTheme(ctx, club.ID, open.ID, open.PickerID, "Sun", ""))
	for _, bonus := range []bool{false, true} {
		_, err = svc.SubmitSong(ctx, club.ID, open.ID, pat.ID, rounds.Song{Artist: "Nina", Title: "Song 4", URL: "https://example.com/4", IsBonus: bonus})
		require.NoError(t, err)
	}

	cs, err := statsStore.ClubStats(ctx, club.ID, 0)
	require.NoError(t, err)

	// Pat leads, with songs in the open round not yet counting.
	require.Len(t, cs.History.Players, 3)
	top := cs.History.Players[0]
	require.Equal(t, pat.ID, top.PlayerID)
	require.Equal(t, 2, top.Points)
	require.Equal(t, 1, top.Played)
	require.Equal(t, Guesses{2, 2}, top.About)
	require.Equal(t, Guesses{1, 1}, cs.Matrix[sam.ID][kit.ID])
	require.Zero(t, cs.Matrix[pat.ID][kit.ID])
	for _, b := range cs.Bonuses {
		require.Empty(t, b.Title, "a bonus track in the open round is secret")
	}
}

func TestPlayerProfile(t *testing.T) {
	statsStore, _, club, _, _, _, pat := setupClosedRound(t)
	ctx := context.Background()

	prof, err := statsStore.PlayerProfile(ctx, club.ID, pat.ID)
	require.NoError(t, err)

	require.Equal(t, pat.ID, prof.PlayerID)
	require.Equal(t, 1, prof.Played)
	require.Equal(t, 1, prof.BestFitWins)
	require.Equal(t, 1, prof.Wins())
	require.Equal(t, 2, prof.Points) // two votes
	require.Len(t, prof.Songs, 1)
	require.Equal(t, "Bowie", prof.Songs[0].Artist)
}
