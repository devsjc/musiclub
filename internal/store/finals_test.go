package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"musiclub/internal/domain"
)

type finalEnv struct {
	*roundsEnv
	finals  *Finals
	members []domain.Player       // a, b, c: everyone in the club
	songs   [][]domain.Submission // by round, then player
	normal  []domain.Round        // the season's normal rounds
	final   domain.Round
}

// newFinal plays a season of three rounds and starts its final. Player a's songs
// win the first two rounds; b's and c's tie in the third.
func newFinal(t *testing.T) *finalEnv {
	t.Helper()
	ctx := context.Background()
	e := &finalEnv{roundsEnv: newRounds(t)}
	e.finals = NewFinals(e.rounds.db)
	for _, n := range []string{"a", "b", "c"} {
		e.members = append(e.members, e.player(t, e.club, n))
	}
	// For each round, the index of each voter's favourite and best fit; -1 for no ballot.
	votes := [][3][2]int{
		{{-1, -1}, {0, 2}, {0, 1}},
		{{-1, -1}, {0, 2}, {0, 1}},
		{{-1, -1}, {2, 0}, {1, 0}},
	}
	for i, month := range []string{"2026-01", "2026-02", "2026-03"} {
		r, err := e.rounds.Create(ctx, e.club.ID, month, t0, first)
		require.NoError(t, err)
		require.False(t, r.IsFinal)
		require.NoError(t, e.rounds.SetTheme(ctx, e.club.ID, r.ID, r.PickerID, "Theme", t0))
		var subs []domain.Submission
		for _, p := range e.members {
			sub, err := NewSubmissions(e.rounds.db).Create(ctx, e.club.ID, r.ID, p.ID, song(month+p.Name), t0)
			require.NoError(t, err)
			subs = append(subs, sub)
		}
		require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, r.ID, t0))
		for v, pick := range votes[i] {
			if pick[0] >= 0 {
				require.NoError(t, NewBallots(e.rounds.db).Create(ctx, e.club.ID, domain.Ballot{
					RoundID: r.ID, VoterID: e.members[v].ID,
					FavoriteSubmissionID: subs[pick[0]].ID, BestFitSubmissionID: subs[pick[1]].ID,
					Guesses: truth(e.members[v].ID, subs...),
				}, t0))
			}
		}
		require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, r.ID, t0))
		require.NoError(t, e.rounds.Publish(ctx, e.club.ID, r.ID, t0))
		e.songs, e.normal = append(e.songs, subs), append(e.normal, r)
	}
	var err error
	e.final, err = e.rounds.Create(ctx, e.club.ID, "2026-04", t0, first)
	require.NoError(t, err)
	return e
}

func (e *finalEnv) vote(player int, sub domain.Submission) error {
	return e.finals.Vote(context.Background(), e.club.ID, e.final.ID, e.members[player].ID, sub.ID, t0)
}

func (e *finalEnv) phase(t *testing.T) domain.Phase {
	t.Helper()
	r, err := e.rounds.Get(context.Background(), e.club.ID, e.final.ID)
	require.NoError(t, err)
	return r.Phase
}

func TestFinalStartsAtVotingWithTheFavourites(t *testing.T) {
	e := newFinal(t)
	require.True(t, e.final.IsFinal)
	require.Equal(t, domain.PhaseVoting, e.final.Phase)
	require.True(t, e.final.DueAt.Equal(t0.AddDate(0, 0, 14)))

	list, err := e.finals.List(context.Background(), e.club.ID, e.final.ID)
	require.NoError(t, err)
	var ids []int64
	for _, f := range list {
		ids = append(ids, f.SubmissionID)
	}
	require.ElementsMatch(t, []int64{e.songs[0][0].ID, e.songs[1][0].ID, e.songs[2][1].ID, e.songs[2][2].ID}, ids)

	list, err = e.finals.List(context.Background(), e.other.ID, e.final.ID)
	require.NoError(t, err)
	require.Empty(t, list, "another club")
}

func TestFinalVoteRules(t *testing.T) {
	e := newFinal(t)
	ctx := context.Background()
	require.ErrorIs(t, e.vote(0, e.songs[0][0]), ErrInvalidBallot, "own song")
	require.ErrorIs(t, e.vote(0, e.songs[0][1]), ErrInvalidBallot, "not a finalist")
	due := *e.final.DueAt
	require.ErrorIs(t, e.finals.Vote(ctx, e.club.ID, e.final.ID, e.members[1].ID, e.songs[0][0].ID, due), ErrDeadlinePassed)
	bob := e.player(t, e.other, "bob")
	require.ErrorIs(t, e.finals.Vote(ctx, e.club.ID, e.final.ID, bob.ID, e.songs[0][0].ID, t0), ErrInvalidBallot, "another club's player")
	require.ErrorIs(t, e.finals.Vote(ctx, e.club.ID, e.normal[0].ID, e.members[1].ID, e.songs[0][0].ID, t0), ErrWrongPhase, "not a final")

	require.NoError(t, e.vote(1, e.songs[0][0]))
	require.ErrorIs(t, e.vote(1, e.songs[1][0]), ErrAlreadyVoted)
	require.NoError(t, e.players.SetActive(ctx, e.club.ID, e.members[2].ID, false))
	require.ErrorIs(t, e.vote(2, e.songs[0][0]), ErrNotFound, "retired player")

	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.final.ID, t0))
	require.ErrorIs(t, e.vote(0, e.songs[2][1]), ErrWrongPhase, "after voting")
}

func TestFinalAdvancesOnceEveryoneHasVoted(t *testing.T) {
	e := newFinal(t)
	for i, sub := range []domain.Submission{e.songs[2][1], e.songs[0][0], e.songs[0][0]} {
		require.NoError(t, e.rounds.AdvancePhases(context.Background(), t0))
		require.Equal(t, domain.PhaseVoting, e.phase(t))
		require.NoError(t, e.vote(i, sub))
	}
	require.NoError(t, e.rounds.AdvancePhases(context.Background(), t0))
	require.Equal(t, domain.PhaseReview, e.phase(t))
}

func TestFinalDoesNotWaitForAPlayerWithEveryFinalist(t *testing.T) {
	e := newRounds(t)
	ctx := context.Background()
	a, b := e.player(t, e.club, "a"), e.player(t, e.club, "b")
	retired := e.player(t, e.club, "r")
	subs := NewSubmissions(e.rounds.db)
	r, err := e.rounds.Create(ctx, e.club.ID, "2026-01", t0, first)
	require.NoError(t, err)
	require.NoError(t, e.rounds.SetTheme(ctx, e.club.ID, r.ID, r.PickerID, "Rain", t0))
	sa, err := subs.Create(ctx, e.club.ID, r.ID, a.ID, song("a"), t0)
	require.NoError(t, err)
	sr, err := subs.Create(ctx, e.club.ID, r.ID, retired.ID, song("r"), t0)
	require.NoError(t, err)
	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, r.ID, t0))
	require.NoError(t, NewBallots(e.rounds.db).Create(ctx, e.club.ID, domain.Ballot{
		RoundID: r.ID, VoterID: b.ID, FavoriteSubmissionID: sa.ID, BestFitSubmissionID: sr.ID, Guesses: truth(b.ID, sa, sr),
	}, t0))
	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, r.ID, t0))
	require.NoError(t, e.rounds.Publish(ctx, e.club.ID, r.ID, t0))
	require.NoError(t, e.players.SetActive(ctx, e.club.ID, retired.ID, false)) // doesn't hold up the final
	r, err = e.rounds.Create(ctx, e.club.ID, "2026-02", t0, first)
	require.NoError(t, err)
	e.closeRound(t, r) // b's pick

	f, err := e.rounds.Create(ctx, e.club.ID, "2026-03", t0, first)
	require.NoError(t, err)
	require.True(t, f.IsFinal)
	list, err := e.rounds.Checklist(ctx, e.club.ID, f.ID)
	require.NoError(t, err)
	require.Equal(t, []CheckItem{{b.ID, "b", false}}, list, "a owns the only finalist")
	require.NoError(t, NewFinals(e.rounds.db).Vote(ctx, e.club.ID, f.ID, b.ID, sa.ID, t0))
	require.NoError(t, e.rounds.AdvancePhases(ctx, t0))
	f, err = e.rounds.Get(ctx, e.club.ID, f.ID)
	require.NoError(t, err)
	require.Equal(t, domain.PhaseReview, f.Phase)
}

func TestFinalClosesTheSeason(t *testing.T) {
	e := newFinal(t)
	ctx := context.Background()
	total := func(where string) (n int) {
		require.NoError(t, e.rounds.db.QueryRow(`SELECT COALESCE(SUM(total_points), 0) FROM player_totals t JOIN seasons s ON s.id = t.season_id
			WHERE s.club_id = ? AND `+where, e.club.ID).Scan(&n))
		return n
	}
	before := total("number = 1")
	require.Positive(t, before)

	// A two-way tie: joint songs of the season.
	require.NoError(t, e.vote(1, e.songs[0][0]))
	require.NoError(t, e.vote(0, e.songs[2][1]))
	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.final.ID, t0))
	require.Zero(t, total("number = 2"), "no second season yet")
	require.NoError(t, e.rounds.Publish(ctx, e.club.ID, e.final.ID, t0))

	list, err := e.finals.List(ctx, e.club.ID, e.final.ID)
	require.NoError(t, err)
	for _, f := range list {
		won := f.SubmissionID == e.songs[0][0].ID || f.SubmissionID == e.songs[2][1].ID
		require.Equal(t, won, f.Winner)
	}
	var honours int
	require.NoError(t, e.rounds.db.QueryRow(`SELECT COUNT(*) FROM score_events WHERE kind = 'season_winner' AND points = 0`).Scan(&honours))
	require.Equal(t, 2, honours)
	require.Equal(t, before, total("number = 1"), "the final earns no points")

	// A new season is open, from zero, with everyone to pick again.
	p, err := e.rounds.Season(ctx, e.club.ID)
	require.NoError(t, err)
	require.Equal(t, SeasonProgress{Number: 2, ToPick: []string{"a", "b", "c"}}, p)
	require.Zero(t, total("number = 2"))
	r, err := e.rounds.Create(ctx, e.club.ID, "2026-05", t0, first)
	require.NoError(t, err)
	require.Equal(t, 2, r.Season)
	require.False(t, r.IsFinal)
	other, err := e.rounds.Season(ctx, e.other.ID)
	require.NoError(t, err)
	require.Equal(t, 1, other.Number, "other clubs are unaffected")
}

func TestSeasonRules(t *testing.T) {
	e := newRounds(t)
	ctx := context.Background()
	a := e.player(t, e.club, "a")
	insert := func(isFinal bool) error {
		var picker, theme, due any = a.ID, nil, nil
		phase := "theme_pending"
		if isFinal {
			picker, theme, due, phase = nil, finalTheme, t0.Add(time.Hour).Format(sqliteTime), "voting"
		}
		_, err := e.rounds.db.Exec(`INSERT INTO rounds (club_id, month, season_id, is_final, picker_id, theme, voting_due_at, phase)
			SELECT club_id, '2026-12', id, ?, ?, ?, ?, ? FROM seasons WHERE club_id = ? AND number = 1`,
			isFinal, picker, theme, due, phase, e.club.ID)
		return ruleError(err, nil)
	}
	require.ErrorIs(t, insert(true), ErrSeasonIncomplete, "nobody has picked")

	_, err := e.rounds.db.Exec(`UPDATE seasons SET closed_at = '2026-01-01 00:00:00'`)
	require.ErrorIs(t, ruleError(err, nil), ErrWrongPhase, "closing a season without a final")

	r, err := e.rounds.Create(ctx, e.club.ID, "2026-01", t0, first)
	require.NoError(t, err)
	e.closeRound(t, r)
	e.player(t, e.club, "late")
	require.ErrorIs(t, insert(true), ErrSeasonIncomplete, "a late joiner must pick first")
	require.ErrorContains(t, insert(false), "UNIQUE constraint failed: rounds.season_id, rounds.picker_id", "a picks twice")

	r, err = e.rounds.Create(ctx, e.club.ID, "2026-02", t0, first)
	require.NoError(t, err)
	e.closeRound(t, r)
	f, err := e.rounds.Create(ctx, e.club.ID, "2026-03", t0, first)
	require.NoError(t, err)
	require.True(t, f.IsFinal)

	// No song won anything, so there is nobody to wait for; publishing still ends the season.
	require.NoError(t, e.rounds.AdvancePhases(ctx, t0))
	require.NoError(t, e.rounds.Publish(ctx, e.club.ID, f.ID, t0))
	require.ErrorIs(t, insert(false), ErrWrongPhase, "a round in a closed season")
}
